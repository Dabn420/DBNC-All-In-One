package main

import (
	"strings"
	"sync"
	"time"
)

// Ring keeps the latest lines worth reading, for the window and the phone.
type Ring struct {
	mu    sync.Mutex
	lines []string
	max   int
}

func (r *Ring) add(s string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, time.Now().Format("15:04")+" "+s)
	if len(r.lines) > r.max {
		r.lines = r.lines[len(r.lines)-r.max:]
	}
}

func (r *Ring) tail(n int) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string{}, r.lines[max(0, len(r.lines)-n):]...)
}
