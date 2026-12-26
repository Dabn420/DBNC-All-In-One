package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// engine runs XMRig. For the processor there are two ways:
//
//   - normally, as a child of this program, with no special rights;
//   - "fast mode": this same program started a second time with admin rights, after Windows asked. XMRig
//     needs them for large memory pages, which RandomX mines a good deal faster with. All that part can
//     do is start and stop XMRig on the processor through this PC's own gateway. It listens on this PC
//     only, to the one key made for it, and ends when this program does.

type Job struct {
	Card    bool   `json:"card"`
	Percent int    `json:"percent"`
	Address string `json:"address"`
	Worker  string `json:"worker"`
	Pool    string `json:"pool"` // the gateway's port on this PC
}

func (j Job) ok() bool {
	p, err := strconv.Atoi(j.Pool)
	return err == nil && p > 0 && p < 65536 && (j.Card || j.Percent >= 10 && j.Percent <= 100) && validAddress(j.Address) && reWorker.MatchString(j.Worker)
}

type engineState struct {
	Admin   bool     `json:"admin"`
	Running bool     `json:"running"`
	Huge    string   `json:"huge"`
	Port    int      `json:"port"` // XMRig's own numbers, on this PC only
	Seq     int      `json:"seq"`
	Lines   []string `json:"lines"`
}

type engine struct {
	op    sync.Mutex // one start or stop at a time
	mu    sync.Mutex
	dir   string // where XMRig is
	safe  string // fast mode: a folder only admins can change; XMRig is copied there first
	p     *proc
	lines []string
	seq   int
	huge  string
	port  int
}

func readLines(r *bufio.Reader, f func(string)) {
	for {
		s, err := r.ReadString('\n')
		if s = cleanLine(s); s != "" {
			f(s)
		}
		if err != nil {
			return
		}
	}
}

var (
	reAnsi = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]")
	reHuge = regexp.MustCompile(`huge pages (\d+)%`)
)

func cleanLine(s string) string {
	s = strings.TrimSpace(strings.ToValidUTF8(reAnsi.ReplaceAllString(s, ""), ""))
	return s[:min(len(s), 400)]
}

func (e *engine) line(s string) {
	if i := strings.Index(s, "]"); strings.HasPrefix(s, "[") && i > 0 {
		s = strings.TrimSpace(s[i+1:])
	}
	l := strings.ToLower(s)
	e.mu.Lock()
	defer e.mu.Unlock()
	if m := reHuge.FindStringSubmatch(l); m != nil {
		e.huge = m[1]
	}
	e.seq++
	e.lines = append(e.lines, s)
	e.lines = e.lines[max(0, len(e.lines)-200):]
}

func (e *engine) stop() {
	e.op.Lock()
	defer e.op.Unlock()
	e.end()
}

func (e *engine) end() {
	e.mu.Lock()
	p := e.p
	e.p = nil
	e.mu.Unlock()
	if p != nil {
		p.stop(true)
	}
	if e.safe != "" {
		os.RemoveAll(e.safe)
	}
}

func freePort() int {
	ln, err := listenLocal()
	if err != nil {
		return 0
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func (e *engine) start(j Job) error {
	if !j.ok() {
		return errors.New("bad settings")
	}
	e.op.Lock()
	defer e.op.Unlock()
	e.end()
	exe, dir := filepath.Join(e.dir, "xmrig.exe"), e.dir
	if e.safe != "" {
		if err := checkSum(exe, xmrigSum); err != nil {
			return err
		}
		if err := os.MkdirAll(e.safe, 0o755); err != nil {
			return err
		}
		raw, err := os.ReadFile(exe)
		if err != nil {
			return blocked(err)
		}
		exe, dir = filepath.Join(e.safe, "xmrig.exe"), e.safe
		if err := os.WriteFile(exe, raw, 0o755); err != nil {
			return blocked(err)
		}
	}
	port := freePort()
	// Everything on the command line, so no settings file can change what it does.
	a := []string{"--url", "127.0.0.1:" + j.Pool, "--algo", "rx/0", "--user", j.Address + "." + j.Worker, "--pass", "x", "--keepalive", "--no-color", "--no-title",
		"--print-time", "30", "--donate-level", "1", "--http-host", "127.0.0.1", "--http-port", strconv.Itoa(port), "--randomx-wrmsr", "-1", "--randomx-no-rdmsr"}
	if j.Card {
		a = append(a, "--no-cpu", "--cuda", "--cuda-loader", filepath.Join(e.dir, "xmrig-cuda.dll"))
	} else {
		a = append(a, "--cpu-max-threads-hint", strconv.Itoa(j.Percent))
	}
	e.mu.Lock()
	e.huge, e.port = "", port
	e.mu.Unlock()
	p, err := startProc(exe, xmrigSum, dir, a, nil, e.line)
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.p = p
	e.mu.Unlock()
	return nil
}

func (e *engine) state(since int) engineState {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := engineState{Admin: isAdmin(), Running: e.p != nil && e.p.alive(), Huge: e.huge, Port: e.port, Seq: e.seq, Lines: []string{}}
	if n := e.seq - since; n > 0 {
		s.Lines = append(s.Lines, e.lines[max(0, len(e.lines)-n):]...)
	}
	return s
}

// ---- fast mode: the part with admin rights -----------------------------------------------------------------

type hello struct{ Key, Addr string }

func runEngine(data string) {
	if !isAdmin() || !oneEngine(70*time.Second) {
		return
	}
	var h hello
	keyFile := filepath.Join(data, "engine-key.dat")
	if st, err := os.Stat(keyFile); err != nil || time.Since(st.ModTime()) > 3*time.Minute || !readSecret(keyFile, &h) || len(h.Key) != 64 {
		return // only the main part starts it
	}
	os.Remove(keyFile)
	e := &engine{dir: filepath.Join(data, "miner"), safe: safeDir()}
	ln, err := listenLocal()
	if err != nil {
		return
	}
	var mu sync.Mutex
	seen := time.Now()
	quit := make(chan struct{})
	var once sync.Once
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != ln.Addr().String() || r.Method != "POST" || !same(r.Header.Get("X-Key"), h.Key) {
			nothing(w)
			return
		}
		mu.Lock()
		seen = time.Now()
		mu.Unlock()
		body := json.NewDecoder(io.LimitReader(r.Body, 4<<10))
		switch r.URL.Path {
		case "/status":
			var in struct{ Since int }
			body.Decode(&in)
			reply(w, 200, e.state(in.Since))
		case "/start":
			var j Job
			if body.Decode(&j); j.Card {
				nothing(w)
			} else if err := e.start(j); err != nil {
				fail(w, 409, err.Error())
			} else {
				reply(w, 200, obj{})
			}
		case "/stop":
			e.stop()
			reply(w, 200, obj{})
		case "/quit":
			e.stop()
			reply(w, 200, obj{})
			once.Do(func() { close(quit) })
		default:
			nothing(w)
		}
	}))
	if writeSecret(filepath.Join(data, "engine.dat"), hello{Key: sha(h.Key), Addr: ln.Addr().String()}) != nil {
		return
	}
	for {
		select {
		case <-quit:
			time.Sleep(300 * time.Millisecond)
			return
		case <-time.After(3 * time.Second):
			mu.Lock()
			gone := time.Since(seen) > 45*time.Second
			mu.Unlock()
			if gone {
				e.stop()
				return
			}
		}
	}
}

// ---- the main part's side ------------------------------------------------------------------------------------

type cpuMiner struct {
	mu   sync.Mutex
	exe  string
	data string
	own  *engine // without admin rights
	key  string
	addr string // fast mode's part, when it's there
	last engineState
	bye  bool
}

func (l *cpuMiner) call(path string, body any, v any) error {
	raw, _ := json.Marshal(body)
	r, _ := http.NewRequest("POST", "http://"+l.addr+path, strings.NewReader(string(raw)))
	r.Header.Set("X-Key", l.key)
	resp, err := local.Do(r)
	if err != nil {
		return errors.New("fast mode doesn't answer")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		var e struct{ Error string }
		json.NewDecoder(resp.Body).Decode(&e)
		if e.Error == "" {
			e.Error = "fast mode said no"
		}
		return errors.New(e.Error)
	}
	if v != nil {
		return json.NewDecoder(resp.Body).Decode(v)
	}
	return nil
}

// poll asks how it's going, which also tells fast mode that this part is alive.
func (l *cpuMiner) poll() engineState {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.addr != "" {
		var s engineState
		if l.call("/status", obj{"since": l.last.Seq}, &s) == nil {
			l.last = s
			return s
		}
		l.addr, l.last = "", engineState{}
	}
	s := l.own.state(l.last.Seq)
	l.last = s
	return s
}

var errNoFast = errors.New("Windows wasn't allowed to start fast mode, so it's mining the normal way")

// start mines on the processor. Fast mode falls back to the normal way, and says so.
func (l *cpuMiner) start(j Job, fast bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	var note error
	if fast {
		if err := l.ready(); err == nil {
			l.own.stop()
			return l.call("/start", j, nil)
		}
		note = errNoFast
	} else if l.addr != "" {
		l.call("/quit", obj{}, nil)
		l.addr, l.last = "", engineState{}
	}
	if err := l.own.start(j); err != nil {
		return err
	}
	return note
}

func (l *cpuMiner) ready() error {
	if l.addr != "" && l.call("/status", obj{"since": 1 << 30}, nil) == nil {
		return nil
	}
	l.addr, l.last, l.key = "", engineState{}, random(32)
	out := filepath.Join(l.data, "engine.dat")
	os.Remove(out)
	key := filepath.Join(l.data, "engine-key.dat")
	if err := writeSecret(key, hello{Key: l.key}); err != nil {
		return err
	}
	defer os.Remove(key)
	if err := runAdmin(l.exe, "--engine"); err != nil {
		return err
	}
	if waitFor(75*time.Second, func() bool {
		var h hello
		if readSecret(out, &h) && same(h.Key, sha(l.key)) {
			l.addr = h.Addr
		}
		return l.addr != ""
	}) {
		return nil
	}
	return errors.New("it didn't start")
}

func (l *cpuMiner) stop() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.addr != "" {
		l.call("/stop", obj{}, nil)
	}
	l.own.stop()
}

func (l *cpuMiner) quit() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.addr != "" {
		l.call("/quit", obj{}, nil)
		l.addr = ""
	}
	l.own.stop()
}
