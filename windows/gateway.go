package main

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"math/big"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The Dabn Coin mining gateway: XMRig connects here, the node gets the finished blocks.
// A port of mining/gateway/dbnc-gateway.py in the Dabn Coin repository, with the same jobs, rules and
// /api/stats answers.
// Every block pays its whole reward straight to the address the miner logged in with.

const (
	shareWindow = 600.0 // seconds of shares behind a speed estimate
	jobKeep     = 180 * time.Second
	shareEvery  = 15.0
	startDiff   = 5000.0
	minDiff     = 500.0
	keepBlocks  = 2000
)

type hasher interface {
	Hash(key, blob []byte) ([]byte, error)
}

type template struct {
	height, txs              int
	version, bits, mintime   uint32
	prev, commitment, txData []byte
	prevHex                  string
	target                   *big.Int
	value, fees              int64
	branch                   [][]byte
	made                     time.Time
}

type job struct {
	id                  string
	t                   *template
	ntime               uint32
	root, coinbase, key []byte
	blob                []byte
	target              uint64
	diff                float64
	made                time.Time
	nonces              map[uint32]bool
}

func now() float64 { return float64(time.Now().UnixNano()) / 1e9 }

func newJob(t *template, script, extra []byte, diff float64) *job {
	j := &job{id: random(8), t: t, ntime: max(t.mintime, uint32(time.Now().Unix())), made: time.Now(), nonces: map[uint32]bool{}}
	sig := append(append(heightScript(t.height), push(extra)...), push([]byte("/DBNC gateway/"))...)
	outs := binary.LittleEndian.AppendUint64(nil, uint64(t.value))
	outs = append(append(outs, varint(len(script))...), script...)
	n := 1
	if len(t.commitment) > 0 {
		outs = binary.LittleEndian.AppendUint64(outs, 0)
		outs = append(append(outs, varint(len(t.commitment))...), t.commitment...)
		n = 2
	}
	body := append([]byte{1}, make([]byte, 32)...)
	body = append(body, 0xff, 0xff, 0xff, 0xff)
	body = append(append(body, varint(len(sig))...), sig...)
	body = append(body, 0xff, 0xff, 0xff, 0xff)
	body = append(append(body, varint(n)...), outs...)
	ver, lock := []byte{2, 0, 0, 0}, []byte{0, 0, 0, 0}
	plain := append(append(append([]byte{}, ver...), body...), lock...)
	j.root = dsha(plain)
	if len(t.commitment) > 0 {
		j.coinbase = append(append(append([]byte{}, ver...), 0, 1), body...)
		j.coinbase = append(append(append(j.coinbase, 1, 0x20), make([]byte, 32)...), lock...)
	} else {
		j.coinbase = plain
	}
	for _, s := range t.branch {
		j.root = dsha(append(append([]byte{}, j.root...), s...))
	}
	j.key = powKey(j.ntime)
	j.blob = powBlob(t.version, t.prev, j.root, j.ntime, t.bits, 0)
	// Never ask for shares harder than a block, or hashes that solve one would be kept back.
	block := new(big.Int).Rsh(t.target, 192)
	want := uint64(math.MaxUint64)
	if diff > 1 {
		want = uint64(math.MaxUint64 / uint64(diff))
	}
	if block.IsUint64() && block.Uint64() < math.MaxUint64 {
		want = max(want, block.Uint64()+1)
	} else {
		want = math.MaxUint64
	}
	j.target = want
	j.diff = math.Pow(2, 64) / float64(want)
	return j
}

func (j *job) header(nonce uint32) []byte {
	return blockHeader(j.t.version, j.t.prev, j.root, j.ntime, j.t.bits, nonce)
}

func (j *job) block(nonce uint32) string {
	b := append(j.header(nonce), varint(1+j.t.txs)...)
	return hex.EncodeToString(append(append(b, j.coinbase...), j.t.txData...))
}

func (j *job) wire() obj {
	return obj{"blob": hex.EncodeToString(j.blob), "job_id": j.id, "target": hex.EncodeToString(binary.LittleEndian.AppendUint64(nil, j.target)),
		"algo": "rx/0", "height": j.t.height, "seed_hash": hex.EncodeToString(j.key)}
}

type share struct{ at, diff float64 }

type miner struct {
	g               *Gateway
	n               uint32
	c               net.Conn
	out             sync.Mutex
	id, ip          string
	mu              sync.Mutex
	address, worker string
	script          []byte
	diff            float64
	fixed           bool
	jobs            map[string]*job
	count           uint32
	times           []float64
	retarget, since float64
	last            float64
	ok, bad, found  int
	log             []share
}

type foundBlock struct {
	Height  int     `json:"height"`
	Hash    string  `json:"hash"`
	Address string  `json:"address"`
	Worker  string  `json:"worker"`
	Time    int64   `json:"time"`
	Reward  float64 `json:"reward"`
}

type gwState struct {
	Found   int          `json:"found"`
	Rewards float64      `json:"rewards"`
	Blocks  []foundBlock `json:"blocks"`
}

type Gateway struct {
	rpc      func(path, method string, params ...any) (json.RawMessage, error)
	rx       hasher
	file     string
	sched    rewards
	chain    string
	mainAddr string
	onBlock  func(foundBlock)

	mu      sync.Mutex
	t       *template
	miners  map[*miner]bool
	next    uint32
	scripts map[string][]byte
	info    struct {
		Blocks        int
		Difficulty    float64
		Networkhashps float64
		Pooledtx      int
		Chain         string
	}
	st      gwState
	started time.Time
	lns     []net.Listener
	stop    chan struct{}
	web     *http.Server
	lastErr string
	port    string
	refresh sync.Mutex
}

func newGateway(rpc func(string, string, ...any) (json.RawMessage, error), rx hasher, file, network string) *Gateway {
	g := &Gateway{rpc: rpc, rx: rx, file: file, sched: schedules[network], chain: network, miners: map[*miner]bool{}, scripts: map[string][]byte{}}
	if raw, err := os.ReadFile(file); err == nil {
		if json.Unmarshal(raw, &g.st) != nil {
			log.Print("the list of found blocks couldn't be read")
		}
		g.st.Found = max(g.st.Found, len(g.st.Blocks))
	}
	return g
}

func (g *Gateway) Running() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stop != nil
}

// Start opens the miners' port and the stats page. lan lets other PCs on this network mine here.
func (g *Gateway) Start(lan bool, port, webPort string) error {
	if g.Running() {
		return nil
	}
	if err := g.newTemplate("start"); err != nil {
		return err
	}
	host := "127.0.0.1"
	if lan {
		host = "0.0.0.0"
	}
	ln, err := net.Listen("tcp4", host+":"+port)
	if err != nil {
		return errors.New("port " + port + " is taken, most likely by another DBNC miner. Close it first")
	}
	wl, err := net.Listen("tcp4", host+":"+webPort)
	if err != nil {
		ln.Close()
		return errors.New("port " + webPort + " is taken, most likely by another DBNC miner. Close it first")
	}
	g.mu.Lock()
	g.stop, g.started, g.lns, g.port = make(chan struct{}), time.Now(), []net.Listener{ln, wl}, port
	stop := g.stop
	g.mu.Unlock()
	g.web = &http.Server{Handler: http.HandlerFunc(g.page), ReadHeaderTimeout: 8 * time.Second, WriteTimeout: 15 * time.Second, MaxHeaderBytes: 8 << 10}
	go g.web.Serve(wl)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go g.serve(c)
		}
	}()
	go g.watch(stop)
	log.Printf("gateway open on port %s", port)
	return nil
}

func (g *Gateway) Stop() {
	g.mu.Lock()
	if g.stop == nil {
		g.mu.Unlock()
		return
	}
	close(g.stop)
	g.stop = nil
	lns, web := g.lns, g.web
	var cs []net.Conn
	for m := range g.miners {
		cs = append(cs, m.c)
	}
	g.mu.Unlock()
	for _, l := range lns {
		l.Close()
	}
	web.Close()
	for _, c := range cs {
		c.Close()
	}
	log.Print("gateway closed")
}

func (g *Gateway) page(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" || r.URL.Path != "/api/stats" && r.URL.Path != "/" {
		nothing(w)
		return
	}
	if r.URL.Path == "/" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintf(w, "Dabn Coin mining gateway. Point XMRig at this address, port %s, algorithm rx/0, with your DBNC address as the user.\n", g.port)
		return
	}
	reply(w, 200, g.Stats())
}

func (g *Gateway) watch(stop chan struct{}) {
	var at time.Time
	tick, info := time.NewTicker(time.Second), time.Time{}
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
		}
		raw, err := g.rpc("/", "getbestblockhash")
		if err != nil {
			g.note(err.Error())
			time.Sleep(4 * time.Second)
			continue
		}
		var best string
		json.Unmarshal(raw, &best)
		g.mu.Lock()
		same := g.t != nil && g.t.prevHex == best
		g.mu.Unlock()
		if !same || time.Since(at) > 30*time.Second {
			if err := g.newTemplate("new block"); err != nil {
				g.note(err.Error())
			} else {
				g.note("")
				at = time.Now()
			}
		}
		if time.Since(info) > 10*time.Second {
			info = time.Now()
			if raw, err := g.rpc("/", "getmininginfo"); err == nil {
				g.mu.Lock()
				json.Unmarshal(raw, &g.info)
				g.mu.Unlock()
			}
			for _, m := range g.list() {
				m.adjust(true)
			}
		}
	}
}

func (g *Gateway) note(s string) {
	g.mu.Lock()
	if s != g.lastErr && s != "" {
		log.Print("gateway: " + s)
	}
	g.lastErr = s
	g.mu.Unlock()
}

func (g *Gateway) list() []*miner {
	g.mu.Lock()
	defer g.mu.Unlock()
	var l []*miner
	for m := range g.miners {
		l = append(l, m)
	}
	return l
}

func (g *Gateway) newTemplate(why string) error {
	g.refresh.Lock()
	defer g.refresh.Unlock()
	raw, err := g.rpc("/", "getblocktemplate", obj{"rules": []string{"segwit"}})
	if err != nil {
		return err
	}
	var b struct {
		Height                          int
		Previousblockhash, Bits, Target string
		Version                         int32
		Mintime                         uint32
		Coinbasevalue                   int64
		Default_witness_commitment      string
		Transactions                    []struct {
			Data, Txid string
			Fee        int64
		}
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		return err
	}
	prev, e1 := hex.DecodeString(b.Previousblockhash)
	bits, e2 := strconv.ParseUint(b.Bits, 16, 32)
	target, ok := new(big.Int).SetString(b.Target, 16)
	com, e3 := hex.DecodeString(b.Default_witness_commitment)
	if e1 != nil || e2 != nil || e3 != nil || !ok || len(prev) != 32 {
		return errors.New("the node gave an odd block template")
	}
	t := &template{height: b.Height, version: uint32(b.Version), bits: uint32(bits), mintime: b.Mintime, prev: reversed(prev), prevHex: b.Previousblockhash,
		target: target, value: b.Coinbasevalue, commitment: com, txs: len(b.Transactions), made: time.Now()}
	var ids [][]byte
	for _, x := range b.Transactions {
		d, e1 := hex.DecodeString(x.Data)
		id, e2 := hex.DecodeString(x.Txid)
		if e1 != nil || e2 != nil {
			return errors.New("the node gave an odd transaction")
		}
		t.txData, t.fees = append(t.txData, d...), t.fees+x.Fee
		ids = append(ids, reversed(id))
	}
	t.branch = merkleBranch(ids)
	g.mu.Lock()
	fresh := g.t == nil || g.t.prevHex != t.prevHex
	g.t = t
	g.mu.Unlock()
	_ = fresh
	for _, m := range g.list() {
		m.pushJob()
	}
	return nil
}

func (g *Gateway) script(address string) []byte {
	if !validAddress(address) {
		return nil
	}
	g.mu.Lock()
	s := g.scripts[address]
	g.mu.Unlock()
	if s != nil {
		return s
	}
	raw, err := g.rpc("/", "validateaddress", address)
	if err != nil {
		return nil
	}
	var v struct {
		Isvalid      bool
		ScriptPubKey string
	}
	json.Unmarshal(raw, &v)
	b, err := hex.DecodeString(v.ScriptPubKey)
	if !v.Isvalid || err != nil || len(b) == 0 {
		return nil
	}
	g.mu.Lock()
	g.scripts[address] = b
	g.mu.Unlock()
	return b
}

func validAddress(a string) bool {
	if len(a) < 20 || len(a) > 100 {
		return false
	}
	for _, r := range a {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

// ---- one miner's connection --------------------------------------------------------------------------

func (g *Gateway) serve(c net.Conn) {
	ip, _, _ := net.SplitHostPort(c.RemoteAddr().String())
	g.mu.Lock()
	if g.stop == nil || len(g.miners) >= 200 {
		g.mu.Unlock()
		c.Close()
		return
	}
	g.next++
	m := &miner{g: g, n: g.next, c: c, ip: ip, id: random(8), worker: "default", diff: startDiff, jobs: map[string]*job{}, retarget: now(), since: now()}
	g.miners[m] = true
	g.mu.Unlock()
	defer func() {
		c.Close()
		g.mu.Lock()
		delete(g.miners, m)
		g.mu.Unlock()
		if m.address != "" {
			log.Printf("miner left: %s", m.worker)
		}
	}()
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 8<<10), 64<<10)
	for {
		c.SetReadDeadline(time.Now().Add(10 * time.Minute))
		if !sc.Scan() {
			return
		}
		var in struct {
			Id     json.RawMessage
			Method string
			Params json.RawMessage
		}
		if json.Unmarshal(sc.Bytes(), &in) != nil {
			return
		}
		m.handle(in.Id, in.Method, in.Params)
	}
}

func (m *miner) send(v any) {
	raw, _ := json.Marshal(v)
	m.out.Lock()
	defer m.out.Unlock()
	m.c.SetWriteDeadline(time.Now().Add(20 * time.Second))
	if _, err := m.c.Write(append(raw, '\n')); err != nil {
		m.c.Close()
	}
}

func (m *miner) answer(id json.RawMessage, result any, e string) {
	o := obj{"id": id, "jsonrpc": "2.0", "error": nil, "result": result}
	if e != "" {
		o["error"], o["result"] = obj{"code": -1, "message": e}, nil
	}
	m.send(o)
}

func (m *miner) handle(id json.RawMessage, method string, raw json.RawMessage) {
	switch method {
	case "login":
		m.login(id, raw)
	case "submit":
		m.submit(id, raw)
	case "keepalived":
		m.answer(id, obj{"status": "KEEPALIVED"}, "")
	case "getjob":
		if j := m.newJob(); j != nil {
			m.answer(id, j.wire(), "")
		} else {
			m.answer(id, nil, "No work yet")
		}
	default:
		m.answer(id, nil, "Unknown method")
	}
}

func (m *miner) login(id, raw json.RawMessage) {
	var p struct{ Login, Pass, Rigid, Agent string }
	json.Unmarshal(raw, &p)
	login, diff, plus := strings.Cut(strings.TrimSpace(p.Login), "+")
	address, worker, _ := strings.Cut(login, ".")
	for _, w := range []string{p.Rigid, p.Pass} {
		if worker == "" {
			worker = w
		}
	}
	s := m.g.script(address)
	if s == nil {
		m.answer(id, nil, "Login must be your DBNC address (dbnc1...), optionally followed by .workername")
		return
	}
	worker = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return -1
	}, worker)
	if worker = worker[:min(len(worker), 32)]; worker == "" {
		worker = "default"
	}
	m.mu.Lock()
	if n, err := strconv.ParseUint(diff, 10, 40); plus && err == nil && n > 0 {
		m.diff, m.fixed = float64(n), true
	}
	m.address, m.worker, m.script = address, worker, s
	m.mu.Unlock()
	j := m.newJob()
	if j == nil {
		m.answer(id, nil, "No work yet; is the node in sync?")
		return
	}
	log.Printf("miner joined: %s from %s", worker, m.ip)
	m.answer(id, obj{"id": m.id, "job": j.wire(), "extensions": []string{"algo", "keepalive"}, "status": "OK"}, "")
}

func (m *miner) newJob() *job {
	m.g.mu.Lock()
	t := m.g.t
	m.g.mu.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	if t == nil || m.script == nil {
		return nil
	}
	m.count++
	extra := binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(nil, m.n), m.count)
	j := newJob(t, m.script, extra, m.diff)
	for k, o := range m.jobs {
		if time.Since(o.made) > jobKeep {
			delete(m.jobs, k)
		}
	}
	m.jobs[j.id] = j
	return j
}

func (m *miner) pushJob() {
	if j := m.newJob(); j != nil {
		m.send(obj{"jsonrpc": "2.0", "method": "job", "params": j.wire()})
	}
}

func (m *miner) no(id json.RawMessage, why string) {
	m.mu.Lock()
	m.bad++
	m.mu.Unlock()
	m.answer(id, nil, why)
}

func (m *miner) submit(id, raw json.RawMessage) {
	var p struct{ Id, Job_id, Nonce, Result string }
	json.Unmarshal(raw, &p)
	m.mu.Lock()
	j, in := m.jobs[p.Job_id], m.address != ""
	m.mu.Unlock()
	if p.Id != m.id || !in {
		m.answer(id, nil, "Unauthenticated")
		return
	}
	if j == nil {
		m.no(id, "Block expired")
		return
	}
	nb, e1 := hex.DecodeString(p.Nonce)
	res, e2 := hex.DecodeString(p.Result)
	if e1 != nil || e2 != nil || len(nb) != 4 || len(res) != 32 {
		m.no(id, "Malformed share")
		return
	}
	nonce := binary.LittleEndian.Uint32(nb)
	m.mu.Lock()
	dup := j.nonces[nonce]
	j.nonces[nonce] = true
	m.mu.Unlock()
	if dup {
		m.no(id, "Duplicate share")
		return
	}
	if m.g.rx != nil {
		blob := append([]byte{}, j.blob...)
		copy(blob[powNonceAt:], nb)
		h, err := m.g.rx.Hash(j.key, blob)
		if err == nil && string(h) != string(res) {
			log.Printf("wrong share from %s", m.worker)
			m.no(id, "Invalid result")
			return
		}
	}
	if binary.LittleEndian.Uint64(res[24:]) >= j.target {
		m.no(id, "Low difficulty share")
		return
	}
	t := now()
	m.mu.Lock()
	m.ok++
	m.last = t
	m.times = append(m.times, t)
	m.times = m.times[max(0, len(m.times)-24):]
	m.log = append(m.log, share{t, j.diff})
	m.trim(t)
	m.mu.Unlock()
	m.answer(id, obj{"status": "OK"}, "")
	if leInt(res).Cmp(j.t.target) <= 0 {
		m.g.submit(m, j, nonce)
	}
	m.adjust(false)
}

func (m *miner) trim(t float64) {
	i := 0
	for i < len(m.log) && m.log[i].at < t-shareWindow {
		i++
	}
	m.log = m.log[i:]
}

// speed: hashes a second behind the shares of the last ten minutes. Call with m.mu held.
func (m *miner) speed() float64 {
	t, sum := now(), 0.0
	m.trim(t)
	for _, s := range m.log {
		sum += s.diff
	}
	return sum / min(shareWindow, max(t-m.since, 30))
}

// adjust aims for one share every 15 seconds.
func (m *miner) adjust(idle bool) {
	m.mu.Lock()
	if m.fixed || m.address == "" {
		m.mu.Unlock()
		return
	}
	t, d := now(), 0.0
	if idle {
		if t-max(m.last, m.since) < 4*shareEvery || t-m.retarget < 2*shareEvery {
			m.mu.Unlock()
			return
		}
		d = m.diff / 2
	} else {
		if len(m.times) < 6 || t-m.retarget < 2*shareEvery {
			m.mu.Unlock()
			return
		}
		avg := (m.times[len(m.times)-1] - m.times[0]) / float64(len(m.times)-1)
		d = m.diff * shareEvery / max(avg, .1)
		if r := d / m.diff; r > .75 && r < 1.33 {
			m.mu.Unlock()
			return
		}
	}
	m.diff = max(minDiff, min(d, m.diff*8))
	m.retarget, m.times = t, nil
	m.mu.Unlock()
	m.pushJob()
}

func (g *Gateway) submit(m *miner, j *job, nonce uint32) {
	hash := hex.EncodeToString(reversed(dsha(j.header(nonce))))
	raw, err := g.rpc("/", "submitblock", j.block(nonce))
	why := ""
	if err != nil {
		why = err.Error()
	} else {
		json.Unmarshal(raw, &why)
	}
	switch why {
	case "inconclusive": // someone else's block for this height was a moment sooner
		log.Printf("block %d by %s came second, so it pays nothing", j.t.height, m.worker)
	case "", "duplicate":
		m.mu.Lock()
		m.found++
		b := foundBlock{j.t.height, hash, m.address, m.worker, time.Now().Unix(), float64(j.t.value) / coin}
		m.mu.Unlock()
		log.Printf("BLOCK FOUND at height %d by %s (%g DBNC)", b.Height, b.Worker, b.Reward)
		g.mu.Lock()
		g.st.Blocks = append([]foundBlock{b}, g.st.Blocks[:min(len(g.st.Blocks), keepBlocks-1)]...)
		g.st.Found++
		g.st.Rewards = math.Round((g.st.Rewards+b.Reward)*coin) / coin
		if raw, err := json.Marshal(g.st); err == nil {
			if os.WriteFile(g.file+".tmp", raw, 0o644) == nil {
				os.Rename(g.file+".tmp", g.file)
			}
		}
		g.mu.Unlock()
		if g.onBlock != nil {
			g.onBlock(b)
		}
	default:
		log.Printf("the node said no to block %d: %s", j.t.height, why)
	}
	if err := g.newTemplate("found"); err != nil {
		g.note(err.Error())
	}
}

// Today counts the blocks found since midnight here.
func (g *Gateway) Today() int {
	y, mo, d := time.Now().Date()
	from := time.Date(y, mo, d, 0, 0, 0, 0, time.Local).Unix()
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, b := range g.st.Blocks {
		if b.Time >= from {
			n++
		}
	}
	return n
}

// Stats has the same shape as DBNC Miner's /api/stats.
func (g *Gateway) Stats() obj {
	type group struct {
		Address  string   `json:"address"`
		Workers  []obj    `json:"workers"`
		Hashrate float64  `json:"hashrate"`
		Accepted int      `json:"accepted"`
		Rejected int      `json:"rejected"`
		Blocks   int      `json:"blocks"`
		Last     *float64 `json:"last_share"`
	}
	per, order := map[string]*group{}, []*group{}
	workers, total := 0, 0.0
	for _, m := range g.list() {
		m.mu.Lock()
		if m.address != "" {
			p := per[m.address]
			if p == nil {
				p = &group{Address: m.address}
				per[m.address] = p
				order = append(order, p)
			}
			s := m.speed()
			var last *float64
			if m.last > 0 {
				l := m.last
				last = &l
				if p.Last == nil || *p.Last < l {
					p.Last = &l
				}
			}
			p.Workers = append(p.Workers, obj{"name": m.worker, "hashrate": s, "difficulty": math.Round(m.diff), "accepted": m.ok, "rejected": m.bad, "last_share": last, "connected": m.since, "ip": m.ip})
			p.Hashrate, p.Accepted, p.Rejected, p.Blocks = p.Hashrate+s, p.Accepted+m.ok, p.Rejected+m.bad, p.Blocks+m.found
			workers, total = workers+1, total+s
		}
		m.mu.Unlock()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	h := g.info.Blocks
	if h == 0 && g.t != nil {
		h = g.t.height - 1
	}
	n := obj{"height": h, "difficulty": g.info.Difficulty, "hashrate": g.info.Networkhashps, "reward": float64(g.sched.at(h+1)) / coin, "supply": float64(g.sched.supply(h)) / coin,
		"seed_hash": hex.EncodeToString(powKey(uint32(time.Now().Unix()))), "pooled_tx": g.info.Pooledtx, "fees": 0.0}
	end := g.sched.last
	if end == 0 {
		end = g.sched.halving * 64
	}
	n["max_supply"] = float64(g.sched.supply(end)) / coin
	if c, r := g.sched.change(h); c > 0 {
		n["next_change"], n["next_reward"], n["blocks_to_change"] = c, float64(r)/coin, c-h
	}
	port, _ := strconv.Atoi(g.port)
	o := obj{"stratum_port": port, "miners": len(order), "workers": workers, "hashrate": total, "blocks_found": g.st.Found, "rewards_found": g.st.Rewards,
		"uptime": time.Since(g.started).Seconds(), "verifying_shares": g.rx != nil}
	if g.t != nil {
		n["fees"], o["template_age"] = float64(g.t.fees)/coin, time.Since(g.t.made).Seconds()
	}
	bs := append([]foundBlock{}, g.st.Blocks[:min(25, len(g.st.Blocks))]...)
	chain := g.info.Chain
	if chain == "" {
		chain = g.chain
	}
	return obj{"chain": chain, "network": n, "gateway": o, "miners": order, "blocks": bs, "now": now(), "error": g.lastErr}
}
