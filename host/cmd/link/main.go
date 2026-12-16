//go:build darwin || ios || linklocal

// link is the private tunnel, packed as a library the iPhone app can call.
package main

// #include <stdlib.h>
import "C"

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"strconv"
	"sync"
	"time"

	"pcremote/host/tunnel"
)

var (
	mu     sync.Mutex
	tun    *tunnel.Tunnel
	failed string
	target string
	door   net.Listener
)

//export LinkStart
func LinkStart(dir, name *C.char) {
	d, n := C.GoString(dir), C.GoString(name)
	mu.Lock()
	defer mu.Unlock()
	if tun != nil {
		return
	}
	t, err := tunnel.Start(d, n, func(string, ...any) {})
	if err != nil {
		failed = err.Error()
		return
	}
	tun, failed = t, ""
}

// LinkStatus returns JSON. The caller frees it.
//
//export LinkStatus
func LinkStatus() *C.char {
	mu.Lock()
	t, f := tun, failed
	mu.Unlock()
	s := tunnel.State{Phase: "starting"}
	if t != nil {
		s = t.State()
	} else if f != "" {
		s = tunnel.State{Phase: "problem", Problem: f}
	}
	b, _ := json.Marshal(s)
	return C.CString(string(b))
}

//export LinkWake
func LinkWake() {
	mu.Lock()
	t := tun
	mu.Unlock()
	if t != nil {
		t.Wake()
	}
}

//export LinkSignOut
func LinkSignOut() {
	mu.Lock()
	t := tun
	mu.Unlock()
	if t != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		t.SignOut(ctx)
	}
}

// LinkDoor returns a port on this phone that leads through the tunnel to the
// PC, or 0. Everything through it is still encrypted and checked by the app.
//
//export LinkDoor
func LinkDoor(host *C.char, port C.int) C.int {
	mu.Lock()
	defer mu.Unlock()
	target = net.JoinHostPort(C.GoString(host), strconv.Itoa(int(port)))
	if door != nil {
		// iOS can close this while the app sleeps, so check it still answers.
		if c, err := net.DialTimeout("tcp", door.Addr().String(), time.Second); err == nil {
			c.Close()
			return C.int(door.Addr().(*net.TCPAddr).Port)
		}
		door.Close()
		door = nil
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0
	}
	door = l
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go carry(c)
		}
	}()
	return C.int(l.Addr().(*net.TCPAddr).Port)
}

func carry(c net.Conn) {
	defer c.Close()
	// Wait for something to be said, so a mere check doesn't call the PC.
	first := make([]byte, 4096)
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	n, err := c.Read(first)
	if err != nil {
		return
	}
	c.SetReadDeadline(time.Time{})
	mu.Lock()
	t, to := tun, target
	mu.Unlock()
	if t == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pc, err := t.Dial(ctx, to)
	if err != nil {
		return
	}
	defer pc.Close()
	if _, err := pc.Write(first[:n]); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() { io.Copy(pc, c); done <- struct{}{} }()
	go func() { io.Copy(c, pc); done <- struct{}{} }()
	<-done
}

func main() {}
