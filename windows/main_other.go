//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
)

// Only for tests on Linux: no window, no tray.
func main() {
	exe, _ := os.Executable()
	fakeHome = filepath.Join(filepath.Dir(exe), "home")
	dir := dataHome()
	fakeCard = os.Getenv("FAKE_CARD")
	if x := os.Getenv("FAKE_XMRIG"); x != "" { // the Linux program, for tests
		xmrigSum, _ = fileSum(x)
	}
	a, err := newApp(dir)
	if err == nil {
		err = a.ServeUI()
	}
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	a.Begin()
	fmt.Println(a.uiURL())
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt)
	<-c
	a.End()
}
