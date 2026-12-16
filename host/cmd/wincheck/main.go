//go:build windows

// wincheck tests the real mouse, keyboard and screen recorder on a Windows PC
// by connecting to itself the way the iPhone app does.
package main

import (
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"pcremote/host/core"
	"pcremote/host/phone"
	"pcremote/host/win"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	getPos = user32.NewProc("GetCursorPos")
)

func cursor() (int, int) {
	var p struct{ x, y int32 }
	getPos.Call(uintptr(unsafe.Pointer(&p)))
	return int(p.x), int(p.y)
}

func must(err error) {
	if err != nil {
		log.Fatal("FAIL ", err)
	}
}

func main() {
	log.SetFlags(log.Ltime)
	win.RealPixels()
	dir, err := os.MkdirTemp("", "wincheck")
	must(err)
	st, err := core.OpenStore(dir)
	must(err)
	screens := win.Screens()
	log.Printf("screens: %+v", screens)
	places, downloads := win.Places()
	log.Printf("folders: %v, downloads %s", places, downloads)
	s := &core.Server{Name: "CHECK", Store: st, Hands: win.Hands{}, Monitors: win.Screens, Logf: log.Printf, Places: places, InboxDir: dir,
		Recorder: &core.Recorder{FFmpeg: os.Args[1], Encoders: core.WindowsEncoders(), Logf: log.Printf}}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(err)
	go s.Serve(l)
	tok, _, _ := s.OpenPairing()
	p := &phone.Phone{Addr: l.Addr().String(), FP: st.Fingerprint()}
	must(p.Pair(tok))
	w, ready, err := p.Open("screen")
	must(err)
	log.Printf("ready: %v", ready)

	bad := 0
	check := func(ok bool, f string, a ...any) {
		word := "PASS "
		if !ok {
			word = "FAIL "
			bad++
		}
		log.Print(word + fmt.Sprintf(f, a...))
	}
	m := screens[0]
	// The text typed here lands in the Notepad that the build opened.
	w.WriteJSON(phone.M{"t": "start", "monitor": 0, "height": 0, "fps": 30, "kbps": 8000})
	time.Sleep(300 * time.Millisecond)
	for _, at := range [][2]float64{{0, 0}, {0.25, 0.75}, {0.5, 0.5}, {1, 1}} {
		w.WriteJSON(phone.M{"t": "move", "x": at[0], "y": at[1]})
		time.Sleep(150 * time.Millisecond)
		x, y := cursor()
		wx, wy := min(int(at[0]*float64(m.W)), m.W-1), min(int(at[1]*float64(m.H)), m.H-1)
		check(abs(x-wx) <= 1 && abs(y-wy) <= 1, "mouse to %v: wanted %d,%d got %d,%d", at, wx, wy, x, y)
	}
	w.WriteJSON(phone.M{"t": "move", "x": 0.5, "y": 0.5})
	time.Sleep(100 * time.Millisecond)
	x0, y0 := cursor()
	w.WriteJSON(phone.M{"t": "rel", "x": -40, "y": 30})
	time.Sleep(150 * time.Millisecond)
	x1, y1 := cursor()
	check(x1 < x0 && y1 > y0, "nudge moved from %d,%d to %d,%d", x0, y0, x1, y1)

	if len(os.Args) > 2 { // a text file open in Notepad
		w.WriteJSON(phone.M{"t": "move", "x": 0.5, "y": 0.5})
		for _, d := range []bool{true, false} {
			w.WriteJSON(phone.M{"t": "btn", "b": "left", "down": d})
		}
		time.Sleep(400 * time.Millisecond)
		tap := func(ks ...string) {
			for _, k := range ks {
				w.WriteJSON(phone.M{"t": "key", "k": k, "down": true})
			}
			for i := len(ks) - 1; i >= 0; i-- {
				w.WriteJSON(phone.M{"t": "key", "k": ks[i], "down": false})
			}
			time.Sleep(150 * time.Millisecond)
		}
		w.WriteJSON(phone.M{"t": "text", "s": "Hello from the phone: é ñ 😀\nline 2 "})
		time.Sleep(700 * time.Millisecond)
		tap("KeyW")
		tap("ShiftLeft", "KeyA")
		tap("Digit7")
		tap("ControlLeft", "KeyS")
		time.Sleep(1500 * time.Millisecond)
		b, _ := os.ReadFile(os.Args[2])
		got := strings.ReplaceAll(string(b), "\r\n", "\n")
		check(strings.Contains(got, "Hello from the phone: é ñ 😀\nline 2 wA7"), "typed and saved in Notepad: %q", got)
	}
	v, err := phone.Watch(w, phone.M{"t": "start", "monitor": 0, "height": 0, "fps": 30, "kbps": 8000}, 12*time.Second)
	must(err)
	check(v.Frames > 60 && len(v.Config) > 0, "video: %d pictures, first after %v, notes %v", v.Frames, v.First, v.Notes)
	must(os.WriteFile("screen.h264", v.H264, 0o644))
	if bad > 0 {
		os.Exit(1)
	}
}

func abs(n int) int { return max(n, -n) }
