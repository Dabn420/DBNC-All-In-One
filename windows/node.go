package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// The Dabn Coin node. This program starts dabncoind itself. If the classic Dabn Coin wallet is open on
// the same folder, its node is used instead: the two can't share their files.

type obj = map[string]any

var local = &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}

func pathEscape(s string) string { return url.PathEscape(s) }

func (a *App) dataDir() string {
	if d := a.store.Get().DataDir; d != "" {
		return d
	}
	return defaultDataDir()
}

func (a *App) netDir() string {
	if network == "main" {
		return a.dataDir()
	}
	return filepath.Join(a.dataDir(), network)
}

type rpcError struct {
	Code    int
	Message string
}

func (e *rpcError) Error() string { return e.Message }

func (a *App) rpc(path, method string, params ...any) (json.RawMessage, error) {
	if params == nil {
		params = []any{}
	}
	return a.call(local, path, method, params)
}

// long is for the few calls that may take minutes, like looking through the whole chain.
var long = &http.Client{Timeout: time.Hour, Transport: local.Transport}

func (a *App) call(c *http.Client, path, method string, params any) (json.RawMessage, error) {
	cookie, err := os.ReadFile(filepath.Join(a.netDir(), ".cookie"))
	if err != nil {
		return nil, errors.New("the node isn't running")
	}
	body, _ := json.Marshal(obj{"jsonrpc": "1.0", "id": "aio", "method": method, "params": params})
	r, _ := http.NewRequest("POST", "http://127.0.0.1:"+a.rpcPort+path, bytes.NewReader(body))
	user, pass, _ := strings.Cut(strings.TrimSpace(string(cookie)), ":")
	r.SetBasicAuth(user, pass)
	resp, err := c.Do(r)
	if err != nil {
		return nil, errors.New("the node doesn't answer")
	}
	defer resp.Body.Close()
	var out struct {
		Result json.RawMessage
		Error  *rpcError
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("the node said %s", resp.Status)
	}
	if out.Error != nil {
		return nil, out.Error
	}
	return out.Result, nil
}

func (a *App) rpcInto(v any, path, method string, params ...any) error {
	raw, err := a.rpc(path, method, params...)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

func (a *App) nodeUp() bool { _, err := a.rpc("/", "getblockcount"); return err == nil }

func nodeRunning() bool { return processRunning(walletExe) || processRunning(nodeExe) }

// ownNode says if the node that runs is the one this program came with.
func (a *App) ownNode() bool { return strings.EqualFold(processPath(nodeExe), a.node) }

func (a *App) nodeArgs() []string {
	c := a.store.Get()
	p := []string{"-datadir=" + a.dataDir(), "-server=1", "-rpcbind=127.0.0.1", "-rpcallowip=127.0.0.1", "-rpcport=" + a.rpcPort, "-listenonion=0", "-printtoconsole=0", "-fallbackfee=0.00002"}
	if c.Listen {
		p = append(p, "-listen=1", "-port="+p2pPort)
	} else {
		p = append(p, "-listen=0")
	}
	for _, n := range strings.Fields(c.Extra) {
		p = append(p, "-addnode="+n)
	}
	if network != "main" {
		p = append(p, "-"+network)
	}
	return p
}

func (a *App) startNode() (string, error) {
	a.store.Edit(func(c *Config) { c.Node = true })
	if a.nodeUp() {
		return "The node is running.", nil
	}
	a.setBusy("Starting the node…")
	if processRunning(walletExe) {
		return "", errors.New("the classic Dabn Coin wallet is open and doesn't share its node. Close it, then try again")
	}
	if !nodeRunning() {
		if _, err := os.Stat(a.node); err != nil {
			return "", errors.New("dabncoind.exe is missing. Install DBNC All In One again")
		}
		if err := os.MkdirAll(a.dataDir(), 0o700); err != nil {
			return "", errors.New("this folder can't be used: " + a.dataDir())
		}
		os.Remove(filepath.Join(a.netDir(), ".cookie")) // an old one would only confuse
		a.healSettings()
		if err := launchQuiet(a.node, filepath.Dir(a.node), a.nodeArgs()...); err != nil {
			return "", blocked(err)
		}
		a.log.add("Starting the node")
	}
	began := time.Now()
	if !waitFor(10*time.Minute, func() bool {
		return a.nodeUp() || !nodeRunning() && time.Since(began) > 15*time.Second
	}) || !a.nodeUp() {
		return "", errors.New("the node didn't start: " + a.nodeLastWords())
	}
	a.log.add("The node is running")
	a.wallets.load()
	a.rig.poke()
	return "The node is running.", nil
}

// healSettings puts the node's settings.json aside when a power cut left it damaged, because the node
// refuses to start with it. It only holds which wallets to open; the own wallet is opened by load.
func (a *App) healSettings() {
	f := filepath.Join(a.netDir(), "settings.json")
	if raw, err := os.ReadFile(f); err == nil && !json.Valid(raw) {
		os.Remove(f + ".damaged")
		if os.Rename(f, f+".damaged") == nil {
			a.log.add("The node's settings file was damaged, so it starts with a new one")
		}
	}
}

// nodeLastWords is the newest error in the node's own log.
func (a *App) nodeLastWords() string {
	f, err := os.Open(filepath.Join(a.netDir(), "debug.log"))
	if err != nil {
		return "it left no message"
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > 64<<10 {
		f.Seek(-64<<10, io.SeekEnd)
	}
	b, _ := io.ReadAll(io.LimitReader(f, 64<<10))
	last := ""
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if strings.Contains(l, "Unable to bind to") {
			return "another program already uses the node's port on this PC. Is a second Dabn Coin node open, like DBNC Miner or Dabn Coin Node? Close it, then try again"
		}
		if strings.Contains(l, "Dabn Coin version v") {
			last = "" // only this start counts
		}
		if l != "" && (last == "" || strings.Contains(strings.ToLower(l), "error")) {
			last = l
		}
	}
	if last == "" {
		return "it left no message"
	}
	return last[:min(len(last), 220)]
}

// stopNode stops the node the clean way, so its files are saved.
func (a *App) stopNode() error {
	if !nodeRunning() {
		return nil
	}
	if !a.ownNode() && !processRunning(walletExe) {
		return errors.New("another program started this node, like DBNC Miner. Stop it there")
	}
	a.setBusy("Stopping the node…")
	if _, err := a.rpc("/", "stop"); err != nil {
		closeWindow(walletExe)
	}
	if !waitFor(180*time.Second, func() bool { return !nodeRunning() }) {
		return errors.New("the node didn't stop within 3 minutes")
	}
	return nil
}

func (a *App) restartNode() (string, error) {
	a.rig.pause()
	defer a.rig.resume()
	if err := a.stopNode(); err != nil {
		return "", err
	}
	return a.startNode()
}

func waitFor(d time.Duration, ok func() bool) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
		if ok() {
			return true
		}
	}
	return ok()
}

// watchNode starts the node when the program opens, and again if it goes away.
func (a *App) watchNode() {
	var gone time.Time
	first := true
	for ; ; time.Sleep(3 * time.Second) {
		a.mu.Lock()
		busy := a.busy != "" || a.leaving
		a.mu.Unlock()
		c := a.store.Get()
		if busy || !c.Node || c.PinHash == "" || a.nodeUp() || nodeRunning() && !first {
			if !busy && a.nodeUp() {
				first = false
			}
			gone = time.Time{}
			continue
		}
		if !first {
			if gone.IsZero() {
				gone = time.Now()
			}
			if time.Since(gone) < 12*time.Second {
				continue
			}
		}
		first = false
		if _, err := a.startNode(); err != nil {
			a.finish("The node: "+strings.TrimSuffix(err.Error(), ".")+".", false)
			a.log.add("Node: " + err.Error())
			time.Sleep(time.Minute)
		} else {
			a.setBusy("")
		}
	}
}

var (
	reVersion = regexp.MustCompile(`\d+(\.\d+)+`)
	reNode    = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,250}[A-Za-z0-9])?(:\d{1,5})?$`)
)

// tidyNodes checks typed nodes: "192.168.1.23:24200", one per line.
func tidyNodes(text string) (string, error) {
	var out []string
	for _, n := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(" \t\r\n,;", r) }) {
		n = strings.TrimPrefix(n, "addnode=")
		if !reNode.MatchString(n) || len(out) >= 20 {
			return "", fmt.Errorf("%q should look like 192.168.1.23:24200.", n)
		}
		if !strings.Contains(n, ":") {
			n += ":" + p2pPort
		}
		out = append(out, n)
	}
	return strings.Join(out, " "), nil
}

func (a *App) nodePage() obj {
	c := a.store.Get()
	o := obj{"on": false, "running": nodeRunning(), "classic": processRunning(walletExe), "other": processRunning(nodeExe) && !a.ownNode(), "want": c.Node, "folder": a.dataDir(), "listen": c.Listen, "extra": strings.Fields(c.Extra), "port": p2pPort}
	var b struct {
		Blocks, Headers      int
		Difficulty           float64
		Verificationprogress float64
		Size_on_disk         float64
		Initialblockdownload bool
		Time                 int64
	}
	if a.rpcInto(&b, "/", "getblockchaininfo") != nil {
		return o
	}
	var n struct {
		Connections_in, Connections_out int
		Subversion                      string
	}
	a.rpcInto(&n, "/", "getnetworkinfo")
	var m struct{ Size int }
	a.rpcInto(&m, "/", "getmempoolinfo")
	up := 0
	a.rpcInto(&up, "/", "uptime")
	speed := 0.0
	a.rpcInto(&speed, "/", "getnetworkhashps", 30)
	var ps []struct {
		Addr, Subver string
		Inbound      bool
		Pingtime     float64
	}
	a.rpcInto(&ps, "/", "getpeerinfo")
	peers := []obj{}
	for _, p := range ps {
		peers = append(peers, obj{"addr": p.Addr, "ver": reVersion.FindString(p.Subver), "in": p.Inbound, "ms": int(p.Pingtime * 1000)})
	}
	more := obj{"on": true, "height": b.Blocks, "headers": b.Headers, "difficulty": b.Difficulty, "progress": b.Verificationprogress, "size": b.Size_on_disk, "syncing": b.Initialblockdownload || b.Headers > b.Blocks,
		"time": b.Time, "in": n.Connections_in, "out": n.Connections_out, "version": reVersion.FindString(n.Subversion), "pool": m.Size, "uptime": up, "speed": speed, "peers": peers}
	for k, v := range more {
		o[k] = v
	}
	return o
}
