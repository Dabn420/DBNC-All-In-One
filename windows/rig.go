package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// RigRun keeps the miners doing what the settings say. Both mine DBNC through the gateway in this
// program, and every block pays its whole reward straight to the chosen address.
type RigRun struct {
	app   *App
	gw    *Gateway
	files *MinerFiles
	cpu   *cpuMiner
	gpu   *engine

	mu      sync.Mutex
	paused  int
	closing bool
	kick    chan struct{}
	card    *Card
	looked  bool
	stats   string
	statsAt time.Time

	cpuState         engineState
	cpuWait, gpuWait time.Time
	cpuErr, gpuErr   string
	gpuFail, cpuFail int
	redoCPU, redoGPU bool // new settings, so start again
	gpuSeq           int
	gwErr            string
	out              Ring
}

func newRigRun(a *App, dir string) *RigRun {
	r := &RigRun{app: a, kick: make(chan struct{}, 1), files: &MinerFiles{dir: filepath.Join(dir, "miner")}}
	r.out.max = 200
	r.cpu = &cpuMiner{exe: a.exe, data: dir, own: &engine{dir: r.files.dir}}
	r.gpu = &engine{dir: r.files.dir}
	var rx hasher
	dll := filepath.Join(dir, "randomx.dll")
	if fileOK := checkSum(dll, sha(string(randomxDLL))) == nil; !fileOK {
		os.WriteFile(dll, randomxDLL, 0o600)
	}
	if checkSum(dll, sha(string(randomxDLL))) == nil {
		if h, err := openRandomX(dll); err == nil {
			rx = h
		} else {
			log.Printf("shares can't be checked: %v", err)
		}
	}
	r.gw = newGateway(a.rpc, rx, filepath.Join(dir, "gateway-"+network+".json"), network)
	r.gw.onBlock = func(b foundBlock) {
		a.log.add(fmt.Sprintf("BLOCK FOUND! Number %d by %s: %s DBNC", b.Height, b.Worker, strconv.FormatFloat(b.Reward, 'f', -1, 64)))
	}
	return r
}

func (r *RigRun) poke() {
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

func (r *RigRun) edit(f func(*Config)) error {
	err := r.app.store.Edit(f)
	r.poke()
	return err
}

// redo starts the miners again with new settings.
func (r *RigRun) redo(cpu, gpu bool) {
	r.mu.Lock()
	r.redoCPU, r.redoGPU = r.redoCPU || cpu, r.redoGPU || gpu
	r.mu.Unlock()
}

func (r *RigRun) again() { // forget old trouble and try now
	r.mu.Lock()
	r.cpuWait, r.gpuWait, r.cpuErr, r.gpuErr, r.cpuFail, r.gpuFail = time.Time{}, time.Time{}, "", "", 0, 0
	r.mu.Unlock()
	r.poke()
}

func (r *RigRun) pause() {
	r.mu.Lock()
	r.paused++
	r.mu.Unlock()
	r.cpu.stop()
	r.gpu.stop()
}

func (r *RigRun) resume() {
	r.mu.Lock()
	r.paused--
	r.cpuState.Running = false
	r.mu.Unlock()
	r.again()
}

func (r *RigRun) stopped() (paused, closing bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.paused > 0, r.closing
}

// payTo is where the coins go: the address someone typed, or the wallet made here.
func payTo(c Config) string {
	if c.Payout != "" {
		return c.Payout
	}
	return c.MineTo
}

// Run is the loop. Nothing else starts a miner.
func (r *RigRun) Run() {
	for {
		paused, closing := r.stopped()
		if closing {
			return
		}
		c := r.app.store.Get()
		if !paused {
			r.gateway(c)
			r.processor(c)
			r.graphics(c)
			if s := r.gpu.state(1 << 30); s.Running || r.cpuRunning() {
				keepAwake()
			}
		}
		select {
		case <-r.kick:
		case <-time.After(4 * time.Second):
		}
	}
}

func (r *RigRun) Close() {
	r.mu.Lock()
	r.closing = true
	r.mu.Unlock()
	r.gpu.stop()
	r.cpu.quit()
	r.gw.Stop()
}

// gateway is only open while someone here mines, or while other devices may.
func (r *RigRun) gateway(c Config) {
	want := c.Risk && (c.CPU || c.GPU || c.LAN)
	e := ""
	switch {
	case !want:
		r.gw.Stop()
	case r.gw.Running():
	case !r.app.nodeUp():
		e = "waiting for the node"
	default:
		if err := r.gw.Start(c.LAN, r.app.stratum, r.app.gwPort); err != nil {
			if e = err.Error(); strings.Contains(e, "not connected") {
				e = "waiting for the node to find the network"
			} else if strings.Contains(e, "initial sync") || strings.Contains(e, "downloading blocks") {
				e = "waiting for the node to catch up"
			}
		}
	}
	r.mu.Lock()
	r.gwErr = e
	r.mu.Unlock()
}

func (r *RigRun) cpuRunning() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.cpuState.Running }

func worth(l string) bool {
	l = strings.ToLower(l)
	return !strings.Contains(l, " new job ") && !strings.Contains(l, "accepted (")
}

func (r *RigRun) note(who string, lines []string) {
	for _, l := range lines {
		r.out.add(who + l)
	}
}

func (r *RigRun) processor(c Config) {
	s := r.cpu.poll()
	r.note("", keep(s.Lines))
	r.mu.Lock()
	was, redo := r.cpuState.Running, r.redoCPU
	r.cpuState, r.redoCPU = s, false
	wait := time.Now().Before(r.cpuWait)
	r.mu.Unlock()
	if redo && s.Running {
		r.cpu.stop()
		s.Running, was = false, false
	}
	if was && !s.Running && c.CPU {
		r.app.log.add("The processor miner stopped by itself; starting it again")
		r.mu.Lock()
		r.cpuFail++
		r.cpuWait = time.Now().Add(min(time.Duration(r.cpuFail)*10*time.Second, 5*time.Minute))
		r.mu.Unlock()
		return
	}
	switch {
	case s.Running && (!c.CPU || !c.Risk):
		r.cpu.stop()
		r.app.log.add("The processor stopped mining")
	case !s.Running && c.CPU && c.Risk && r.gw.Running() && !wait:
		err := r.cpu.start(Job{Percent: c.Percent, Address: payTo(c), Worker: c.Worker, Pool: r.app.stratum}, c.Fast)
		if err == errNoFast {
			r.app.store.Edit(func(c *Config) { c.Fast = false }) // or Windows would ask again and again
			r.app.log.add(err.Error())
			r.app.finish("Fast mode is off: "+err.Error()+".", false)
			err = nil
		}
		r.mu.Lock()
		r.cpuErr = ""
		if err != nil {
			r.cpuErr, r.cpuWait = err.Error(), time.Now().Add(time.Minute)
		} else {
			r.cpuState.Running = true
		}
		r.mu.Unlock()
		if err != nil {
			r.app.log.add("The processor can't mine: " + err.Error())
		} else {
			r.app.log.add(fmt.Sprintf("The processor is mining with %d%%", c.Percent))
		}
	}
}

func keep(l []string) []string {
	out := []string{}
	for _, x := range l {
		if worth(x) {
			out = append(out, x)
		}
	}
	return out
}

func (r *RigRun) graphics(c Config) {
	r.mu.Lock()
	since, wait, redo := r.gpuSeq, time.Now().Before(r.gpuWait), r.redoGPU
	r.redoGPU = false
	r.mu.Unlock()
	if redo {
		r.gpu.stop()
	}
	s := r.gpu.state(since)
	r.note("Card: ", keep(s.Lines))
	r.gpu.mu.Lock()
	had := r.gpu.p != nil
	r.gpu.mu.Unlock()
	r.mu.Lock()
	r.gpuSeq = s.Seq
	r.mu.Unlock()
	switch {
	case had && (!c.GPU || !c.Risk):
		r.gpu.stop()
		r.app.log.add("The graphics card stopped mining")
	case had && !s.Running:
		r.gpu.stop()
		r.gpuFailed(errors.New("it stopped by itself" + r.cardTrouble()))
	case !had && c.GPU && c.Risk && r.gw.Running() && !wait:
		t, err := pickCUDA(r.Card(false))
		if err == nil && !r.files.gpuReady(t) {
			err = errors.New("the graphics card tools aren't here yet. Set up mining again")
		}
		if err == nil {
			err = checkSum(r.files.dll(), t.DLL)
		}
		if err == nil {
			err = r.gpu.start(Job{Card: true, Address: payTo(c), Worker: cut(c.Worker, 28) + "-GPU", Pool: r.app.stratum})
		}
		if err != nil {
			r.gpuFailed(err)
			return
		}
		r.app.log.add("The graphics card is mining")
	}
}

func cut(s string, n int) string { return s[:min(len(s), n)] }

// cardTrouble is the last thing XMRig said that sounds like a problem.
func (r *RigRun) cardTrouble() string {
	l := r.out.tail(40)
	for i := len(l) - 1; i >= 0; i-- {
		if x := strings.ToLower(l[i]); strings.Contains(x, "card: ") && (strings.Contains(x, "error") || strings.Contains(x, "fail") || strings.Contains(x, "disabled")) {
			_, s, _ := strings.Cut(l[i], "Card: ")
			return ": " + s
		}
	}
	return ""
}

func (r *RigRun) gpuFailed(err error) {
	r.mu.Lock()
	r.gpuFail++
	n := r.gpuFail
	r.gpuErr, r.gpuWait = err.Error(), time.Now().Add(min(time.Duration(n)*20*time.Second, 10*time.Minute))
	r.mu.Unlock()
	if n < 4 {
		r.app.log.add("The graphics card: " + err.Error())
	}
}

// Card looks for the graphics card once, and again when asked to.
func (r *RigRun) Card(again bool) *Card {
	r.mu.Lock()
	if r.looked && !again {
		defer r.mu.Unlock()
		return r.card
	}
	r.mu.Unlock()
	c := findCard()
	r.mu.Lock()
	r.card, r.looked = c, true
	r.mu.Unlock()
	return c
}

func number(s string) float64 {
	f, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return f
}

var quick = &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}

// xmrigSpeed asks XMRig itself.
func xmrigSpeed(port int) (hs float64, good, bad int) {
	var s struct {
		Hashrate struct{ Total []*float64 }
		Results  struct {
			Good  int `json:"shares_good"`
			Total int `json:"shares_total"`
		}
	}
	if port == 0 {
		return
	}
	resp, err := quick.Get(fmt.Sprintf("http://127.0.0.1:%d/2/summary", port))
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if json.NewDecoder(resp.Body).Decode(&s) != nil {
		return
	}
	for _, i := range []int{1, 0} {
		if i < len(s.Hashrate.Total) && s.Hashrate.Total[i] != nil {
			hs = *s.Hashrate.Total[i]
			break
		}
	}
	return hs, s.Results.Good, s.Results.Total - s.Results.Good
}

var reSpace = regexp.MustCompile(`\s*,\s*`)

// cardNow is the card's heat and power, asked at most every 10 seconds.
func (r *RigRun) cardNow() obj {
	r.mu.Lock()
	if r.card != nil && time.Since(r.statsAt) > 10*time.Second {
		r.statsAt = time.Now()
		go func() {
			s := firstLine(askCard("temperature.gpu,fan.speed,power.draw"))
			r.mu.Lock()
			r.stats = s
			r.mu.Unlock()
		}()
	}
	f := reSpace.Split(r.stats, -1)
	r.mu.Unlock()
	if len(f) < 3 {
		return nil
	}
	return obj{"temp": number(f[0]), "fan": number(f[1]), "watts": number(f[2])}
}

func (r *RigRun) State() obj {
	c := r.app.store.Get()
	card := r.Card(false)
	tool, why := pickCUDA(card)
	r.mu.Lock()
	s, ce, ge, gwe := r.cpuState, r.cpuErr, r.gpuErr, r.gwErr
	r.mu.Unlock()
	g := r.gpu.state(1 << 30)
	hs, ok, no := 0.0, 0, 0
	if s.Running {
		hs, ok, no = xmrigSpeed(s.Port)
	}
	p := obj{"want": c.CPU, "on": s.Running, "hs": hs, "ok": ok, "no": no, "percent": c.Percent, "fast": c.Fast, "admin": s.Admin && s.Running, "huge": s.Huge, "error": ce, "ready": r.files.cpuReady()}
	x := obj{"want": c.GPU, "on": g.Running, "error": ge, "hs": 0.0, "ready": r.files.cpuReady() && r.files.gpuReady(tool)}
	if g.Running {
		x["hs"], x["ok"], x["no"] = xmrigSpeed(g.Port)
	}
	if card != nil {
		x["card"], x["driver"], x["now"] = card.Name, card.Driver, r.cardNow()
	}
	if why != nil {
		x["why"] = why.Error()
	} else {
		x["tool"], x["size"] = tool.ID, tool.Zip.Size
	}
	st := r.gw.Stats()
	return obj{"risk": c.Risk, "cpu": p, "gpu": x, "gateway": st, "gateway_on": r.gw.Running(), "gateway_error": gwe, "today": r.gw.Today(), "lan": c.LAN, "worker": c.Worker,
		"address": payTo(c), "own_address": c.MineTo, "payout": c.Payout, "resume": c.Resume, "setup": r.files.state(), "out": r.out.tail(80), "xmrig": xmrigName, "tuned": c.Fast}
}
