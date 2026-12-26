//go:build !windows

package main

import (
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
)

// Stand-ins, so the tests run on Linux.

var (
	fakeNode atomic.Bool
	fakeHome = os.TempDir()
	started  = false
)

func protect(b []byte) ([]byte, error)   { return b, nil }
func unprotect(b []byte) ([]byte, error) { return b, nil }
func defaultDataDir() string             { return fakeHome + "/chain" }
func openFolder(string)                  {}
func processRunning(exe string) bool     { return exe == nodeExe && fakeNode.Load() }
func processPath(exe string) string {
	if processRunning(exe) {
		return fakeHome[:len(fakeHome)-len("home")] + "node/" + exe
	}
	return ""
}
func closeWindow(string) bool         { return false }
func browse(string) error             { return nil }
func startupOn() bool                 { return started }
func setStartup(on bool) error        { started = on; return nil }
func ruleOK(string) bool              { return true }
func allowIn(_, _, _, _ string) error { return nil }
func safeDir() string                 { return "" }
func dataHome() string                { return fakeHome + "/data" }

const fwMine, fwNode = "", ""

func launchQuiet(exe, dir string, args ...string) error {
	c := exec.Command(strings.TrimSuffix(exe, ".exe"), args...)
	if err := c.Start(); err != nil {
		return err
	}
	fakeNode.Store(true)
	go func() { c.Wait(); fakeNode.Store(false) }()
	return nil
}

func openRandomX(string) (hasher, error) { return nil, os.ErrNotExist }
