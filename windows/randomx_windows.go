package main

import (
	"errors"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// randomX checks shares with randomx.dll in light mode (256 MB). One hash at a time.
type randomX struct {
	mu                               sync.Mutex
	flags                            uintptr
	cache, vm                        uintptr
	key                              string
	alloc, initC, create, kill, calc *windows.LazyProc
}

func openRandomX(path string) (hasher, error) {
	d := windows.NewLazyDLL(path)
	if err := d.Load(); err != nil {
		return nil, err
	}
	r := &randomX{alloc: d.NewProc("randomx_alloc_cache"), initC: d.NewProc("randomx_init_cache"), create: d.NewProc("randomx_create_vm"),
		kill: d.NewProc("randomx_destroy_vm"), calc: d.NewProc("randomx_calculate_hash")}
	f := d.NewProc("randomx_get_flags")
	for _, p := range []*windows.LazyProc{f, r.alloc, r.initC, r.create, r.kill, r.calc} {
		if err := p.Find(); err != nil {
			return nil, err
		}
	}
	v, _, _ := f.Call()
	r.flags = v & 0xffffffff
	return r, nil
}

func (r *randomX) Hash(key, blob []byte) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r.cache == 0 {
		if r.cache, _, _ = r.alloc.Call(r.flags); r.cache == 0 {
			return nil, errors.New("not enough memory to check shares")
		}
	}
	if r.key != string(key) {
		if r.vm != 0 {
			r.kill.Call(r.vm)
			r.vm = 0
		}
		r.initC.Call(r.cache, uintptr(unsafe.Pointer(&key[0])), uintptr(len(key)))
		r.key = string(key)
	}
	if r.vm == 0 {
		if r.vm, _, _ = r.create.Call(r.flags, r.cache, 0); r.vm == 0 {
			return nil, errors.New("not enough memory to check shares")
		}
	}
	out := make([]byte, 32)
	r.calc.Call(r.vm, uintptr(unsafe.Pointer(&blob[0])), uintptr(len(blob)), uintptr(unsafe.Pointer(&out[0])))
	return out, nil
}
