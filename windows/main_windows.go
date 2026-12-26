package main

import (
	_ "embed"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"fyne.io/systray"
	"github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
)

//go:embed icon.ico
var icon []byte

func box(text string) {
	t, _ := windows.UTF16PtrFromString(text)
	c, _ := windows.UTF16PtrFromString(title)
	windows.MessageBox(0, t, c, windows.MB_OK|windows.MB_ICONINFORMATION)
}

func yes(text string) bool {
	t, _ := windows.UTF16PtrFromString(text)
	c, _ := windows.UTF16PtrFromString(title)
	r, _ := windows.MessageBox(0, t, c, windows.MB_YESNO|windows.MB_ICONQUESTION)
	return r == 6
}

type running struct{ Open, Quit string }

// only allows one of these at a time. Returns nil when there is another one.
func only(wait time.Duration) (release func()) {
	name, _ := windows.UTF16PtrFromString(`Local\DBNCAllInOneApp`)
	for end := time.Now().Add(wait); ; time.Sleep(300 * time.Millisecond) {
		h, err := windows.CreateMutex(nil, false, name)
		if err == nil {
			return func() { windows.CloseHandle(h) }
		}
		if h != 0 {
			windows.CloseHandle(h)
		}
		if time.Now().After(end) {
			return nil
		}
	}
}

func readRunning(dir string) (r running, ok bool) {
	raw, err := os.ReadFile(filepath.Join(dir, "running.dat"))
	if err != nil {
		return r, false
	}
	plain, err := unprotect(raw)
	return r, err == nil && json.Unmarshal(plain, &r) == nil
}

func knockOn(url string) bool {
	if url == "" {
		return false
	}
	resp, err := local.Post(url, "text/plain", nil)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

// listen lets a second start (or a new setup) reach this one.
func listen(dir string, open, quit func()) {
	a, b := "/open/"+random(16), "/quit/"+random(16)
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+a, func(w http.ResponseWriter, r *http.Request) { go open() })
	mux.HandleFunc("POST "+b, func(w http.ResponseWriter, r *http.Request) { go quit() })
	ln, err := listenLocal()
	if err != nil {
		return
	}
	go http.Serve(ln, mux)
	raw, _ := json.Marshal(running{Open: "http://" + ln.Addr().String() + a, Quit: "http://" + ln.Addr().String() + b})
	if enc, err := protect(raw); err == nil {
		os.WriteFile(filepath.Join(dir, "running.dat"), enc, 0o600)
	}
}

func has(arg string) bool { return len(os.Args) > 1 && os.Args[1] == arg }

func main() {
	exe, _ := os.Executable()
	dir := dataHome()
	switch {
	case has("--window"):
		window(os.Getenv("AIO_URL"), dir)
		return
	case has("--engine"):
		runEngine(dir)
		return
	}
	background := has("--background")
	wait := time.Duration(0)
	if has("--again") { // the installer, right after it closed the old one
		wait = 60 * time.Second
	}
	free := only(wait)
	if free == nil { // a second start only opens the window of the first
		r, _ := readRunning(dir)
		if has("--quit") {
			knockOn(r.Quit)
			if free := only(4 * time.Minute); free != nil { // the installer waits for this
				free()
			}
			return
		}
		if background || knockOn(r.Open) {
			return
		}
		box(title + " is already running. Look for its icon next to the clock.")
		return
	}
	if has("--quit") {
		return
	}
	if has("--uninstall") { // what the uninstaller can't do itself
		setStartup(false)
		return
	}
	os.MkdirAll(dir, 0o700)
	logPath := filepath.Join(dir, "log.txt")
	if st, err := os.Stat(logPath); err == nil && st.Size() > 1<<20 {
		os.Rename(logPath, filepath.Join(dir, "log.old.txt"))
	}
	if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		log.SetOutput(f)
	}
	log.Printf("%s %s", title, Version)
	a, err := newApp(dir)
	if err == nil {
		err = a.ServeUI()
	}
	if err != nil {
		log.Print(err)
		box(title + " can't start: " + err.Error())
		return
	}
	if network != "main" { // a test build
		log.Print(a.uiURL())
	}
	a.Begin()
	var mu sync.Mutex
	var win *exec.Cmd
	open := func() {
		mu.Lock()
		defer mu.Unlock()
		if win != nil {
			raise()
			return
		}
		c := exec.Command(exe, "--window")
		c.Env = append(os.Environ(), "AIO_URL="+a.uiURL())
		if err := c.Start(); err != nil {
			log.Print(err)
			return
		}
		win = c
		go func() {
			c.Wait()
			a.LockUI() // the PIN again the next time it's opened
			mu.Lock()
			win = nil
			mu.Unlock()
		}()
	}
	listen(dir, open, systray.Quit)
	if !background {
		open()
	}
	var once sync.Once
	leave := func() {
		once.Do(func() {
			log.Print("closing")
			mu.Lock()
			if win != nil && win.Process != nil {
				win.Process.Kill()
			}
			mu.Unlock()
			a.End()
			os.Remove(filepath.Join(dir, "running.dat"))
			log.Print("closed")
		})
	}
	systray.Run(func() {
		systray.SetIcon(icon)
		systray.SetTooltip(title + " " + Version)
		systray.SetOnTapped(open)
		o := systray.AddMenuItem("Open "+title, "")
		l := systray.AddMenuItem("Lock", "Ask for the PIN again")
		systray.AddSeparator()
		q := systray.AddMenuItem("Quit (stops mining and the node)", "")
		go func() {
			for {
				select {
				case <-o.ClickedCh:
					open()
				case <-l.ClickedCh:
					a.LockUI()
				case <-q.ClickedCh:
					systray.SetTooltip("Closing…")
					systray.Quit()
				}
			}
		}()
	}, leave)
	leave() // when Windows' tray didn't do it
}

func raise() {
	t, _ := windows.UTF16PtrFromString(title)
	h, _, _ := user32.NewProc("FindWindowW").Call(0, uintptr(ptr(t)))
	if h != 0 {
		user32.NewProc("ShowWindow").Call(h, 9)
		user32.NewProc("SetForegroundWindow").Call(h)
	}
}

func window(url, dir string) {
	if !strings.HasPrefix(url, "http://127.0.0.1:") {
		box("Start DBNC All In One normally, without --window.")
		return
	}
	w := webview2.NewWithOptions(webview2.WebViewOptions{AutoFocus: true, DataPath: filepath.Join(dir, "window"),
		WindowOptions: webview2.WindowOptions{Title: title, Width: 1180, Height: 860, IconId: 1, Center: true}})
	if w == nil {
		// No WebView2 on this PC: an Edge window without the browser bars does the same.
		edge := filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`)
		c := exec.Command(edge, "--app="+url, "--user-data-dir="+filepath.Join(dir, "edge"), "--no-first-run")
		c.SysProcAttr = &syscall.SysProcAttr{}
		if err := c.Run(); err != nil {
			box("DBNC All In One needs Microsoft Edge or its WebView2 to show its window.")
		}
		time.Sleep(time.Second)
		return
	}
	defer w.Destroy()
	w.SetSize(420, 560, webview2.HintMin)
	w.Navigate(url)
	w.Run()
}
