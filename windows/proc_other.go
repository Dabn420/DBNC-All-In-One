//go:build !windows

package main

import (
	"bufio"
	"errors"
	"io"
	"os/exec"
	"syscall"
	"time"
)

type proc struct {
	cmd  *exec.Cmd
	done chan struct{}
	err  error
}

func startProc(exe, sum, dir string, args, env []string, line func(string)) (*proc, error) {
	if sum != "" {
		if err := checkSum(exe, sum); err != nil {
			return nil, err
		}
	}
	c := exec.Command(exe, args...)
	c.Dir, c.Env = dir, env
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	r, w := io.Pipe()
	c.Stdout, c.Stderr = w, w
	if err := c.Start(); err != nil {
		return nil, err
	}
	p := &proc{cmd: c, done: make(chan struct{})}
	go readLines(bufio.NewReader(r), line)
	go func() { p.err = c.Wait(); w.Close(); close(p.done) }()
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

func (p *proc) stop(bool) {
	syscall.Kill(-p.cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
		<-p.done
	}
}

func isAdmin() bool                   { return false }
func keepAwake()                      {}
func oneEngine(time.Duration) bool    { return true }
func runAdmin(exe, args string) error { return errors.New("not here") }

func askCard(what string) string { return fakeCard }

var fakeCard = ""
