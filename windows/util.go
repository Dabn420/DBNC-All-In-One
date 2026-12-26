package main

import (
	"net"
	"time"
	"unsafe"
)

func listenLocal() (net.Listener, error) { return net.Listen("tcp4", "127.0.0.1:0") }

func dialer(d time.Duration) *net.Dialer { return &net.Dialer{Timeout: d} }

func ptr(p *uint16) unsafe.Pointer { return unsafe.Pointer(p) }
