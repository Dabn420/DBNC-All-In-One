package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	pPost    = user32.NewProc("PostMessageW")
	pVisible = user32.NewProc("IsWindowVisible")
	pText    = user32.NewProc("GetWindowTextW")
)

// ---- settings file: only this Windows user can read it ----------------------------------------------

func blob(b []byte) *windows.DataBlob {
	if len(b) == 0 {
		return &windows.DataBlob{}
	}
	return &windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
}

func unblob(d windows.DataBlob) []byte {
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(d.Data)))
	return append([]byte(nil), unsafe.Slice(d.Data, d.Size)...)
}

func protect(b []byte) ([]byte, error) {
	var out windows.DataBlob
	if err := windows.CryptProtectData(blob(b), nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	return unblob(out), nil
}

func unprotect(b []byte) ([]byte, error) {
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(blob(b), nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, errors.New("the settings belong to another Windows user or PC")
	}
	return unblob(out), nil
}

// ---- programs and windows ------------------------------------------------------------------------------

func pids(exe string) map[uint32]bool {
	out := map[uint32]bool{}
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return out
	}
	defer windows.CloseHandle(h)
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(h, &e); err == nil; err = windows.Process32Next(h, &e) {
		if strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), exe) {
			out[e.ProcessID] = true
		}
	}
	return out
}

// processPath is where a running program's file is.
func processPath(exe string) string {
	for pid := range pids(exe) {
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if err != nil {
			continue
		}
		buf := make([]uint16, 1024)
		n := uint32(len(buf))
		err = windows.QueryFullProcessImageName(h, 0, &buf[0], &n)
		windows.CloseHandle(h)
		if err == nil {
			return windows.UTF16ToString(buf[:n])
		}
	}
	return ""
}

// defaultDataDir is the folder the classic Dabn Coin wallet uses, otherwise the usual one.
func defaultDataDir() string {
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		k, err := registry.OpenKey(root, `Software\DabnCoin\DabnCoin-Qt`, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		v, _, err := k.GetStringValue("strDataDir")
		k.Close()
		if st, e := os.Stat(v); err == nil && e == nil && st.IsDir() {
			return v
		}
	}
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "DabnCoin")
}

func openFolder(dir string) { browse(dir) }

func processRunning(exe string) bool { return len(pids(exe)) > 0 }

var (
	enumMu    sync.Mutex
	enumPids  map[uint32]bool
	enumFound []windows.HWND
	enumFunc  = syscall.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
		var pid uint32
		windows.GetWindowThreadProcessId(h, &pid)
		if enumPids[pid] {
			if v, _, _ := pVisible.Call(uintptr(h)); v != 0 {
				buf := make([]uint16, 200)
				pText.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), 200)
				if windows.UTF16ToString(buf) != "" {
					enumFound = append(enumFound, h)
				}
			}
		}
		return 1
	})
)

// closeWindow sends "close" to a program's windows, like pressing their X.
func closeWindow(exe string) bool {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumPids, enumFound = pids(exe), nil
	windows.EnumWindows(enumFunc, nil)
	for _, h := range enumFound {
		pPost.Call(uintptr(h), 0x0010, 0, 0) // WM_CLOSE
	}
	return len(enumFound) > 0
}

func launch(exe, dir string, args ...string) error {
	c := exec.Command(exe, args...)
	c.Dir = dir
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS}
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}

func hidden(name string, args ...string) *exec.Cmd {
	c := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", name), args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	return c
}

func browse(u string) error {
	p, _ := windows.UTF16PtrFromString(u)
	v, _ := windows.UTF16PtrFromString("open")
	return windows.ShellExecute(0, v, p, nil, nil, windows.SW_SHOWNORMAL)
}

// ---- firewall and starting with Windows ---------------------------------------------------------------------

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func startupOn() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue("DBNC All In One")
	exe, _ := os.Executable()
	return err == nil && strings.Contains(strings.ToLower(v), strings.ToLower(exe))
}

func setStartup(on bool) error {
	exe, _ := os.Executable()
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		if err := k.DeleteValue("DBNC All In One"); err != nil && err != registry.ErrNotExist {
			return err
		}
		return nil
	}
	return k.SetStringValue("DBNC All In One", `"`+exe+`" --background`)
}

// launchQuiet starts a program without any window; it keeps running on its own.
func launchQuiet(exe, dir string, args ...string) error {
	c := exec.Command(exe, args...)
	c.Dir = dir
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW}
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}

const (
	fwMine = "DBNC All In One mining on this network"
	fwNode = "DBNC All In One node"
)

func ruleOK(name string) bool {
	return hidden("netsh.exe", "advfirewall", "firewall", "show", "rule", "name="+name).Run() == nil
}

// allowIn adds one inbound firewall rule. Windows asks for permission first.
func allowIn(name, exe, ports, from string) error {
	if ruleOK(name) {
		return nil
	}
	v, _ := windows.UTF16PtrFromString("runas")
	f, _ := windows.UTF16PtrFromString(filepath.Join(os.Getenv("SystemRoot"), "System32", "netsh.exe"))
	args, _ := windows.UTF16PtrFromString(`advfirewall firewall add rule name="` + name + `" dir=in action=allow protocol=TCP localport=` + ports + ` remoteip=` + from + ` profile=any program="` + exe + `"`)
	if windows.ShellExecute(0, v, f, args, nil, windows.SW_HIDE) == nil && waitFor(10*time.Second, func() bool { return ruleOK(name) }) {
		return nil
	}
	return errors.New("Windows Firewall wasn't changed, so others can't reach this PC yet.")
}

// safeDir can only be changed by admins. Fast mode runs XMRig from there and empties it again.
func safeDir() string {
	p, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		p = os.Getenv("ProgramFiles")
	}
	return filepath.Join(p, "DBNC All In One fast mode")
}

func dataHome() string {
	p, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		p = os.Getenv("LOCALAPPDATA")
	}
	return filepath.Join(p, "DBNC All In One")
}
