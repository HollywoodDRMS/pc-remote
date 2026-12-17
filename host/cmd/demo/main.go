// demo pretends to be a PC, so the iPhone app can be tested without one. It
// shows a picture as its screen and writes down what the phone does to it.
package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"time"

	"pcremote/host/core"
)

type scribe struct{}

func (scribe) Move(_ core.Monitor, x, y float64) { fmt.Printf("DID move %.3f %.3f\n", x, y) }
func (scribe) Nudge(x, y int)                    { fmt.Printf("DID nudge %d %d\n", x, y) }
func (scribe) Button(b string, d bool)           { fmt.Printf("DID button %s %v\n", b, d) }
func (scribe) Wheel(x, y int)                    { fmt.Printf("DID wheel %d %d\n", x, y) }
func (scribe) Key(k string, d bool) bool         { fmt.Printf("DID key %s %v\n", k, d); return true }
func (scribe) Text(s string)                     { fmt.Printf("DID text %q\n", s) }

func main() {
	pic := flag.String("picture", "", "picture to show as the screen")
	dir := flag.String("dir", "", "folder to keep things in")
	share := flag.String("share", "", "folder the phone can see")
	w := flag.Int("w", 1920, "")
	h := flag.Int("h", 1080, "")
	flag.Parse()
	st, err := core.OpenStore(*dir)
	if err != nil {
		panic(err)
	}
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		panic(err)
	}
	logf := func(f string, a ...any) { fmt.Printf(f+"\n", a...) }
	s := &core.Server{Name: "DEMO-PC", Store: st, Hands: scribe{}, Logf: logf,
		Recorder: &core.Recorder{FFmpeg: ff, Encoders: []core.Encoder{core.PictureEncoder(*pic)}, Logf: logf},
		Monitors: func() []core.Monitor {
			return []core.Monitor{{Index: 0, Name: "Main screen", W: *w, H: *h, Primary: true}, {Index: 1, Name: "Screen 2", W: *w, H: *h}}
		},
		Places: []core.Place{{Name: "Downloads", Dir: *share}, {Name: "Desktop", Dir: *share}}, InboxDir: *share + "/PC Remote"}
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", core.Port))
	if err != nil {
		panic(err)
	}
	go func() {
		for len(st.Phones()) == 0 { // a fresh code whenever the last one runs out
			if !s.PairingOpen() {
				_, code, _ := s.OpenPairing()
				fmt.Println("CODE", code)
				if err := os.WriteFile(*dir+"/code.txt", []byte(code), 0o600); err != nil {
					panic(err)
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
	panic(s.Serve(l))
}
