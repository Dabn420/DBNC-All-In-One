package main

import (
	"bufio"
	"io"
	"os/exec"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// One mining program. Windows ends it when this program ends, whatever happens (a job object).
type proc struct {
	cmd  *exec.Cmd
	job  windows.Handle
	done chan struct{}
	err  error
}

func startProc(exe, sum, dir string, args, env []string, line func(string)) (*proc, error) {
	// Held open so nobody can swap the file between the check and the start.
	p16, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return nil, err
	}
	if h, err := windows.CreateFile(p16, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0); err == nil {
		defer windows.CloseHandle(h)
	}
	if sum != "" {
		if err := checkSum(exe, sum); err != nil {
			return nil, err
		}
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	c := exec.Command(exe, args...)
	c.Dir, c.Env = dir, env
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	r, w := io.Pipe()
	c.Stdout, c.Stderr = w, w
	c.WaitDelay = 3 * time.Second
	if err := c.Start(); err != nil {
		windows.CloseHandle(job)
		return nil, blocked(err)
	}
	if h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(c.Process.Pid)); err == nil {
		windows.AssignProcessToJobObject(job, h)
		windows.CloseHandle(h)
	}
	p := &proc{cmd: c, job: job, done: make(chan struct{})}
	go readLines(bufio.NewReaderSize(r, 64<<10), line)
	go func() {
		p.err = c.Wait()
		w.Close()
		close(p.done)
	}()
	return p, nil
}

func (p *proc) alive() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

var ctrlMu sync.Mutex

// stop presses Ctrl-C first when asked to, so XMRig can put the processor's settings back.
func (p *proc) stop(gentle bool) {
	if gentle && p.alive() {
		ctrlMu.Lock()
		if r, _, _ := kernel32.NewProc("AttachConsole").Call(uintptr(p.cmd.Process.Pid)); r != 0 {
			kernel32.NewProc("SetConsoleCtrlHandler").Call(0, 1)
			kernel32.NewProc("GenerateConsoleCtrlEvent").Call(0, 0)
			select {
			case <-p.done:
			case <-time.After(8 * time.Second):
			}
			kernel32.NewProc("FreeConsole").Call()
			kernel32.NewProc("SetConsoleCtrlHandler").Call(0, 0)
		}
		ctrlMu.Unlock()
	}
	windows.TerminateJobObject(p.job, 1)
	if p.alive() {
		p.cmd.Process.Kill()
	}
	select {
	case <-p.done:
	case <-time.After(10 * time.Second):
	}
	windows.CloseHandle(p.job)
}

func isAdmin() bool { return windows.GetCurrentProcessToken().IsElevated() }

func keepAwake() { kernel32.NewProc("SetThreadExecutionState").Call(1) }

func oneEngine(wait time.Duration) bool {
	name, _ := windows.UTF16PtrFromString(`Local\DBNCAllInOneEngine`)
	for end := time.Now().Add(wait); ; time.Sleep(500 * time.Millisecond) {
		h, err := windows.CreateMutex(nil, false, name)
		if err == nil {
			return true // kept until this process ends
		}
		if h != 0 {
			windows.CloseHandle(h)
		}
		if time.Now().After(end) {
			return false
		}
	}
}

// runAdmin starts this same program with admin rights; Windows asks first.
func runAdmin(exe, args string) error {
	v, _ := windows.UTF16PtrFromString("runas")
	f, _ := windows.UTF16PtrFromString(exe)
	a, _ := windows.UTF16PtrFromString(args)
	return windows.ShellExecute(0, v, f, a, nil, windows.SW_SHOWNORMAL)
}

// askCard asks NVIDIA's own tool, which comes with the driver, about the graphics card.
func askCard(what string) string {
	out, err := hidden("nvidia-smi.exe", "--query-gpu="+what, "--format=csv,noheader,nounits").Output()
	if err != nil {
		return ""
	}
	return string(out)
}
