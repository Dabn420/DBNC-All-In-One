package main

import (
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

//go:embed ui
var uiFiles embed.FS

// App is the part that keeps running in the background. The window is only its picture.
type App struct {
	store   *Store
	exe     string
	node    string // dabncoind
	rpcPort string
	stratum string
	gwPort  string
	log     Ring
	rig     *RigRun
	wallets *Wallets

	mu      sync.Mutex
	busy    string
	last    obj
	leaving bool
	words   []string // new words, until they've been written down and checked

	uiMu   sync.Mutex
	token  string // only the window knows it
	open   bool   // unlocked with the PIN
	touch  time.Time
	uiAddr string
}

func newApp(dir string) (*App, error) {
	st, err := openStore(dir)
	if err != nil {
		return nil, err
	}
	a := &App{store: st, rpcPort: map[string]string{"main": "24199", "regtest": "44199"}[network], stratum: "3333", gwPort: "8420", token: random(24)}
	a.exe, _ = os.Executable()
	a.node = filepath.Join(filepath.Dir(a.exe), "node", nodeExe)
	a.log.max = 200
	a.wallets = &Wallets{app: a}
	a.rig = newRigRun(a, dir)
	if !st.Get().Resume { // mine by itself only when asked to
		st.Edit(func(c *Config) { c.CPU, c.GPU = false, false })
	}
	return a, nil
}

func (a *App) Begin() {
	go a.watchNode()
	go a.rig.Run()
}

// End stops the miners first, then the node, the clean way.
func (a *App) End() {
	a.mu.Lock()
	a.leaving = true
	a.mu.Unlock()
	a.rig.Close()
	if a.ownNode() { // another program's node, or the classic wallet, is not ours to close
		if err := a.stopNode(); err != nil {
			log.Print(err)
		}
	}
}

func (a *App) LockUI() {
	a.uiMu.Lock()
	a.open = false
	a.uiMu.Unlock()
	a.mu.Lock()
	a.words = nil
	a.mu.Unlock()
}

func (a *App) unlocked() bool {
	m := a.store.Get().LockMin
	a.uiMu.Lock()
	defer a.uiMu.Unlock()
	if a.open && m > 0 && time.Since(a.touch) > time.Duration(m)*time.Minute {
		a.open = false
	}
	return a.open
}

func (a *App) unlock() {
	a.uiMu.Lock()
	a.open, a.touch = true, time.Now()
	a.uiMu.Unlock()
}

func (a *App) setBusy(s string) {
	a.mu.Lock()
	a.busy = s
	a.mu.Unlock()
}

func (a *App) finish(text string, ok bool) {
	a.mu.Lock()
	a.busy, a.last = "", obj{"text": text, "ok": ok, "time": time.Now().UnixMilli()}
	a.mu.Unlock()
}

// job runs something slow in the background; the window shows how it's going.
func (a *App) job(what string, f func() (string, error)) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.busy != "" {
		return errors.New("It's still busy with the last thing.")
	}
	a.busy = what
	go func() {
		text, err := f()
		if err != nil {
			log.Print(err)
			a.finish("It didn't work: "+strings.TrimSuffix(err.Error(), ".")+".", false)
			return
		}
		a.finish(text, true)
	}()
	return nil
}

func (a *App) Status() obj {
	c := a.store.Get()
	n := obj{"ok": false}
	var b struct {
		Blocks, Headers      int
		Initialblockdownload bool
	}
	peers := 0
	if a.rpcInto(&b, "/", "getblockchaininfo") == nil {
		a.rpcInto(&peers, "/", "getconnectioncount")
		n = obj{"ok": true, "height": b.Blocks, "headers": b.Headers, "syncing": b.Initialblockdownload || b.Headers > b.Blocks, "peers": peers}
	}
	s := obj{"version": Version, "node": n, "wallet": c.Wallet != "", "log": a.log.tail(8), "time": time.Now().UnixMilli()}
	a.mu.Lock()
	s["busy"], s["last"] = a.busy, a.last
	a.mu.Unlock()
	return s
}

// ServeUI answers the window on this PC only (127.0.0.1), and only with the window's token.
func (a *App) ServeUI() error {
	ln, err := listenLocal()
	if err != nil {
		return err
	}
	a.uiAddr = ln.Addr().String()
	files, _ := fs.Sub(uiFiles, "ui")
	static := http.FileServerFS(files)
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != a.uiAddr {
			http.Error(w, "no", 403)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			static.ServeHTTP(w, r)
			return
		}
		if !same(r.Header.Get("X-Token"), a.token) {
			http.Error(w, "no", 403)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		a.api(w, r)
	})}
	go srv.Serve(ln)
	return nil
}

func (a *App) uiURL() string { return "http://" + a.uiAddr + "/#" + a.token }

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func nothing(w http.ResponseWriter) { reply(w, 404, obj{"error": "not found"}) }

func fail(w http.ResponseWriter, code int, s string) { reply(w, code, obj{"error": s}) }

type request struct {
	Pin, New, Id, Name, Wallet, To, Amount, Pass, Address, Label, Words, Where, Folder, Worker, Nodes string
	Percent                                                                                           int
	All, Card                                                                                         bool
	Cpu, Gpu, Fast, Lan, Resume, Listen, Startup, Risk                                                *bool
	LockMin                                                                                           *int
	Answers                                                                                           map[string]string
}

// links are the only pages the window can open, besides one payment or address in the explorer.
var links = map[string]string{
	"site": site, "explorer": site + "explorer/", "shop": site + "shop/", "download": site + "#download", "node": site + "#node", "mine": site + "#mine",
	"github": source, "releases": source + "/releases/latest", "windows": source + "/blob/main/doc/dbnc/WINDOWS.md", "problem": source + "/issues",
	"xmrig": "https://github.com/xmrig/xmrig", "driver": "https://www.nvidia.com/drivers",
	"defender": "https://support.microsoft.com/windows/virus-and-threat-protection-in-the-windows-security-app-1362f4cd-d71a-b52a-0b66-c2820032b65e",
	"security": "windowsdefender://threat",
}

var reTx = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (a *App) api(w http.ResponseWriter, r *http.Request) {
	st := a.store
	var in request
	if r.Method == "POST" {
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(w, 400, "bad request")
			return
		}
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/")
	c := st.Get()
	wait := func() int { return int(st.PinWait().Seconds() + .99) }
	switch path { // these work before the PIN
	case "state":
		reply(w, 200, obj{"version": Version, "pin_set": c.PinHash != "", "open": a.unlocked(), "wait": wait()})
		return
	case "create":
		if c.PinHash != "" {
			fail(w, 409, "There is a PIN already.")
		} else if !pinOK(in.Pin) {
			fail(w, 400, "The PIN needs 4 to 12 digits.")
		} else if err := st.SetPin(in.Pin); err != nil {
			fail(w, 500, "The PIN couldn't be saved: "+err.Error())
		} else {
			a.unlock()
			reply(w, 200, obj{})
		}
		return
	case "unlock":
		if !st.CheckPin(in.Pin) {
			reply(w, 403, obj{"error": "That's not the PIN.", "wait": wait()})
			return
		}
		a.unlock()
		reply(w, 200, obj{})
		return
	}
	if !a.unlocked() {
		fail(w, 401, "locked")
		return
	}
	do := func(what string, f func() (string, error)) {
		if err := a.job(what, f); err != nil {
			fail(w, 409, err.Error())
			return
		}
		reply(w, 200, obj{})
	}
	done := func(err error) {
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		reply(w, 200, obj{})
	}
	switch path {
	case "touch":
		a.uiMu.Lock()
		a.touch = time.Now()
		a.uiMu.Unlock()
		reply(w, 200, obj{})
	case "lock":
		a.LockUI()
		reply(w, 200, obj{})
	case "status":
		reply(w, 200, a.Status())
	case "log":
		reply(w, 200, obj{"lines": a.log.tail(200)})
	case "link":
		u := links[in.Where]
		if in.Where == "tx" && reTx.MatchString(in.Id) {
			u = links["explorer"] + "#/tx/" + in.Id
		} else if in.Where == "address" && validAddress(in.Id) {
			u = links["explorer"] + "#/address/" + in.Id
		}
		if u == "" {
			fail(w, 400, "bad request")
			return
		}
		done(browse(u))
	case "folder":
		openFolder(map[string]string{"chain": a.dataDir(), "miner": a.rig.files.dir, "backups": a.backups()}[in.Where])
		reply(w, 200, obj{})

	// ---- node
	case "node":
		reply(w, 200, a.nodePage())
	case "node/start":
		do("Starting the node…", a.startNode)
	case "node/stop":
		do("Stopping the node…", func() (string, error) {
			st.Edit(func(c *Config) { c.Node = false })
			return "The node is stopped.", a.stopNode()
		})
	case "node/set":
		x, err := tidyNodes(in.Nodes)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		listen := in.Listen != nil && *in.Listen
		if listen {
			if err := allowIn(fwNode, a.node, p2pPort, "any"); err != nil {
				fail(w, 409, err.Error())
				return
			}
		}
		if err := st.Edit(func(c *Config) { c.Extra, c.Listen = x, listen }); err != nil {
			fail(w, 500, err.Error())
			return
		}
		if c.Listen == listen && c.Extra == x || !a.ownNode() {
			reply(w, 200, obj{})
			return
		}
		do("Restarting the node…", a.restartNode)
	case "node/folder":
		d := filepath.Clean(strings.TrimSpace(in.Folder))
		if !filepath.IsAbs(d) {
			fail(w, 400, `Give the whole path, like D:\DabnCoin.`)
			return
		}
		if c.Wallet != "" && !exists(filepath.Join(d, "wallets")) {
			fail(w, 409, "Your wallet is in the folder you have now. Quit this program, move the whole folder there yourself, then set it here.")
			return
		}
		if err := os.MkdirAll(d, 0o700); err != nil {
			fail(w, 409, "That folder can't be used.")
			return
		}
		do("Moving to the other folder…", func() (string, error) {
			a.rig.pause()
			defer a.rig.resume()
			if err := a.stopNode(); err != nil {
				return "", err
			}
			if err := st.Edit(func(c *Config) { c.DataDir = d }); err != nil {
				return "", err
			}
			return a.startNode()
		})

	// ---- wallet
	case "wallet":
		o, err := a.wallets.page(in.Wallet)
		if err != nil {
			fail(w, 409, "The wallet can't be shown yet: "+err.Error()+".")
			return
		}
		o["made"] = c.Wallet != ""
		reply(w, 200, o)
	case "wallet/words": // new words, kept only in memory until they're checked
		if c.Wallet != "" {
			fail(w, 409, "There is a wallet already.")
			return
		}
		a.mu.Lock()
		if a.words == nil {
			a.words = newWords()
		}
		x := a.words
		a.mu.Unlock()
		reply(w, 200, obj{"words": x})
	case "wallet/create":
		a.mu.Lock()
		x := a.words
		a.mu.Unlock()
		if len(x) != 12 || len(in.Answers) < 3 {
			fail(w, 409, "Look at the words again first.")
			return
		}
		for k, v := range in.Answers {
			i := int(number(k))
			if i < 1 || i > 12 || strings.ToLower(strings.TrimSpace(v)) != x[i-1] {
				fail(w, 409, "Word "+k+" isn't right. Look at your paper again.")
				return
			}
		}
		do("Making your wallet…", func() (string, error) {
			if err := a.wallets.create(x, false); err != nil {
				return "", err
			}
			a.mu.Lock()
			a.words = nil
			a.mu.Unlock()
			return "Your wallet is ready.", nil
		})
	case "wallet/restore":
		x, err := checkWords(in.Words)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		do("Restoring your wallet and looking for its payments…", func() (string, error) {
			return "Your wallet is back.", a.wallets.create(x, true)
		})
	case "wallet/show":
		if !st.CheckPin(in.Pin) {
			reply(w, 409, obj{"error": "That's not the PIN.", "wait": wait()})
			return
		}
		reply(w, 200, obj{"words": strings.Fields(c.Words)})
	case "wallet/qr":
		if !validAddress(in.Address) {
			fail(w, 400, "bad request")
			return
		}
		reply(w, 200, obj{"rows": qrRows(in.Address)})
	case "wallet/new":
		s, err := a.wallets.newAddress(in.Wallet, in.Label)
		if err != nil {
			fail(w, 409, tidyErr(err).Error())
			return
		}
		reply(w, 200, obj{"address": s})
	case "wallet/preview":
		o, err := a.wallets.preview(in.Wallet, in.To, in.Amount, in.All)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		reply(w, 200, o)
	case "wallet/send":
		id, err := a.wallets.send(in.Id, in.Pin, in.Pass)
		if err != nil {
			reply(w, 409, obj{"error": err.Error(), "wait": wait()})
			return
		}
		reply(w, 200, obj{"txid": id})

	// ---- miner
	case "rig":
		reply(w, 200, a.rig.State())
	case "rig/card":
		a.rig.Card(true)
		reply(w, 200, a.rig.State())
	case "rig/risk":
		done(a.rig.edit(func(c *Config) { c.Risk = in.Risk != nil && *in.Risk }))
	case "rig/get":
		if !c.Risk {
			fail(w, 409, "Read and accept the mining warning first.")
			return
		}
		var t *cudaTool
		if in.Card {
			x, err := pickCUDA(a.rig.Card(true))
			if err != nil {
				fail(w, 409, err.Error())
				return
			}
			t = x
			if a.rig.gpu.state(0).Running {
				fail(w, 409, "Stop the graphics card first.")
				return
			}
		}
		a.rig.files.get(t, func(err error) {
			if err == nil {
				a.rig.again()
			}
		})
		reply(w, 200, obj{})
	case "rig/set":
		if in.Percent != 0 && (in.Percent < 10 || in.Percent > 100) {
			fail(w, 400, "The percent goes from 10 to 100.")
			return
		}
		if in.Worker != "" && !reWorker.MatchString(in.Worker) {
			fail(w, 400, "The name can have letters, numbers, - and _ (up to 32).")
			return
		}
		if in.Lan != nil && *in.Lan {
			if err := allowIn(fwMine, a.exe, a.stratum+","+a.gwPort, "LocalSubnet"); err != nil {
				fail(w, 409, err.Error())
				return
			}
		}
		on := in.Cpu != nil && *in.Cpu || in.Gpu != nil && *in.Gpu
		if on && (!c.Risk || payTo(c) == "") {
			fail(w, 409, "Accept the warning and choose where the coins go first.")
			return
		}
		err := a.rig.edit(func(c *Config) {
			for _, x := range []struct{ to, from *bool }{{&c.CPU, in.Cpu}, {&c.GPU, in.Gpu}, {&c.Fast, in.Fast}, {&c.LAN, in.Lan}, {&c.Resume, in.Resume}} {
				if x.from != nil {
					*x.to = *x.from
				}
			}
			if in.Percent != 0 {
				c.Percent = in.Percent
			}
			if in.Worker != "" {
				c.Worker = in.Worker
			}
		})
		n := st.Get()
		a.rig.redo(n.Percent != c.Percent || n.Fast != c.Fast || n.Worker != c.Worker, n.Worker != c.Worker)
		if n.LAN != c.LAN {
			a.rig.gw.Stop()
		}
		a.rig.again()
		done(err)
	case "rig/payout":
		to := strings.TrimSpace(in.Address)
		if to != "" {
			var v struct{ Isvalid bool }
			if !validAddress(to) || a.rpcInto(&v, "/", "validateaddress", to) != nil || !v.Isvalid {
				fail(w, 400, "That isn't a Dabn Coin address (or the node isn't running yet).")
				return
			}
			if to == c.MineTo {
				to = ""
			}
		} else if c.MineTo == "" {
			fail(w, 400, "Make a wallet first, or type an address.")
			return
		}
		err := a.rig.edit(func(c *Config) { c.Payout = to })
		a.rig.redo(true, true)
		a.rig.again()
		done(err)

	// ---- settings
	case "settings":
		if r.Method == "POST" {
			err := st.Edit(func(c *Config) {
				if in.LockMin != nil {
					c.LockMin = max(0, min(240, *in.LockMin))
				}
				if in.Resume != nil {
					c.Resume = *in.Resume
				}
			})
			if err == nil && in.Startup != nil {
				err = setStartup(*in.Startup)
			}
			if err != nil {
				fail(w, 500, "That couldn't be saved: "+err.Error())
				return
			}
			c = st.Get()
		}
		reply(w, 200, obj{"lock_min": c.LockMin, "startup": startupOn(), "resume": c.Resume, "folder": a.dataDir(), "wallet": c.Wallet != ""})
	case "pin":
		if !pinOK(in.New) {
			fail(w, 400, "The new PIN needs 4 to 12 digits.")
		} else if !st.CheckPin(in.Pin) {
			reply(w, 409, obj{"error": "That's not the PIN you have now.", "wait": wait()})
		} else {
			done(st.SetPin(in.New))
		}
	case "wallet/backup":
		do("Backing up…", a.backup)
	default:
		nothing(w)
	}
}

func (a *App) backups() string { return filepath.Join(a.dataDir(), "backups") }

// backup copies every open wallet, still encrypted, next to the block chain. The 12 words stay the
// real backup: these files are for labels and older wallets.
func (a *App) backup() (string, error) {
	var names []string
	if err := a.rpcInto(&names, "/", "listwallets"); err != nil {
		return "", err
	}
	if len(names) == 0 {
		return "", errors.New("no wallet is open")
	}
	if err := os.MkdirAll(a.backups(), 0o700); err != nil {
		return "", err
	}
	for _, n := range names {
		f := strings.Map(func(r rune) rune {
			if r < ' ' || strings.ContainsRune(`\/:*?"<>|`, r) {
				return '-'
			}
			return r
		}, n)
		if f == "" {
			f = "wallet"
		}
		if _, err := a.rpc("/wallet/"+pathEscape(n), "backupwallet", filepath.Join(a.backups(), f+" "+time.Now().Format("2006-01-02 1504")+".dat")); err != nil {
			return "", err
		}
	}
	return "Backed up to " + a.backups() + ".", nil
}
