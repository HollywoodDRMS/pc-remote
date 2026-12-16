// PC Remote for Windows.
package main

import (
	"context"
	_ "embed"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"fyne.io/systray"
	"github.com/jchv/go-webview2"

	"pcremote/host/app"
	"pcremote/host/core"
	"pcremote/host/tunnel"
	"pcremote/host/win"
)

//go:embed winres/idle.ico
var idleIcon []byte

//go:embed winres/live.ico
var liveIcon []byte

func main() {
	hidden := flag.Bool("hidden", false, "start without opening the window")
	flag.Parse()
	runtime.LockOSThread()
	win.RealPixels()

	show := make(chan struct{}, 1)
	ask := func() {
		select {
		case show <- struct{}{}:
		default:
		}
	}
	var current atomic.Pointer[webview2.WebView]
	open := func() {
		if w := current.Load(); w != nil {
			v := *w
			v.Dispatch(func() { win.BringForward(v.Window()) })
			return
		}
		ask()
	}
	if !win.OnlyOne(open) {
		return
	}

	dir := filepath.Join(os.Getenv("LOCALAPPDATA"), "PC Remote")
	os.MkdirAll(dir, 0o700)
	if f, err := os.Create(filepath.Join(dir, "log.txt")); err == nil {
		log.SetOutput(f)
	}
	a, t := setUp(dir)

	quit := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		systray.Run(func() {
			systray.SetIcon(idleIcon)
			systray.SetTooltip("PC Remote")
			systray.SetOnTapped(open)
			o := systray.AddMenuItem("Open PC Remote", "")
			d := systray.AddMenuItem("Disconnect phone", "")
			d.Disable()
			systray.AddSeparator()
			q := systray.AddMenuItem("Quit", "")
			for {
				select {
				case <-o.ClickedCh:
					open()
				case <-d.ClickedCh:
					if a.Server != nil {
						a.Server.Kick("")
					}
				case on := <-watching:
					if on {
						systray.SetIcon(liveIcon)
						systray.SetTooltip("PC Remote: a phone is connected")
						d.Enable()
					} else {
						systray.SetIcon(idleIcon)
						systray.SetTooltip("PC Remote")
						d.Disable()
					}
				case <-q.ClickedCh:
					close(quit)
					return
				}
			}
		}, nil)
	}()
	go func() {
		<-quit
		if a.Server != nil {
			a.Server.Kick("") // lets go of any keys it was holding
		}
		time.Sleep(300 * time.Millisecond)
		if t != nil {
			t.Close()
		}
		os.Exit(0)
	}()

	if !*hidden {
		ask()
	}
	// Closing the window leaves PC Remote running by the clock. Opening it
	// again makes a fresh window.
	for range show {
		k := win.Scale()
		w := webview2.NewWithOptions(webview2.WebViewOptions{
			DataPath: filepath.Join(dir, "window"), AutoFocus: true,
			WindowOptions: webview2.WindowOptions{Title: "PC Remote", Width: uint(600 * k), Height: uint(640 * k), IconId: 1, Center: true},
		})
		if w == nil {
			win.Alert("PC Remote needs Microsoft Edge WebView2, which normally comes with Windows 11. You can get it from Microsoft's website.")
			os.Exit(1)
		}
		w.SetSize(int(480*k), int(420*k), webview2.HintMin)
		win.TitleBar(w.Window(), 0x1a1715, 0xe4eaec)
		w.Bind("pcState", a.State)
		w.Bind("pcAct", a.Act)
		w.SetHtml(app.Page)
		current.Store(&w)
		w.Run()
		current.Store(nil)
	}
}

// watching carries connect and disconnect news to the icon by the clock.
var watching = make(chan bool, 8)

func setUp(dir string) (*app.App, *tunnel.Tunnel) {
	a := &app.App{
		Tunnel:    func() app.Tunnel { return app.Tunnel{Phase: "problem"} },
		AutoStart: win.StartsWithWindows, SetAutoStart: func(on bool) {
			if err := win.SetStartsWithWindows(on); err != nil {
				log.Print(err)
			}
		},
		OpenLink: win.OpenLink, SignOut: func() {}, SetAwake: func(bool) {}, OpenFolder: func() {},
	}
	exe, _ := os.Executable()
	ffmpeg := filepath.Join(filepath.Dir(exe), "ffmpeg.exe")
	if _, err := os.Stat(ffmpeg); err != nil {
		a.Problem = "ffmpeg.exe is missing. Unzip the whole download into one folder and open PC Remote from there."
		return a, nil
	}
	store, err := core.OpenStore(dir)
	if err != nil {
		a.Problem = fmt.Sprintf("Its settings couldn't be opened (%v).", err)
		return a, nil
	}
	name, _ := os.Hostname()
	places, downloads := win.Places()
	inbox := filepath.Join(downloads, "PC Remote")
	awake := win.NewAwake()
	s := &core.Server{
		Name: name, Store: store, Hands: win.Hands{}, Monitors: win.Screens, Places: places, InboxDir: inbox, Logf: log.Printf,
		Recorder: &core.Recorder{FFmpeg: ffmpeg, Encoders: core.WindowsEncoders(), Logf: log.Printf},
	}
	s.OnWatch = func(on bool) {
		awake.Set(store.Settings().KeepAwake, on)
		if on {
			win.Hands{}.Nudge(1, 0) // wakes the screen if it had gone dark
			win.Hands{}.Nudge(-1, 0)
		}
		watching <- on
	}
	awake.Set(store.Settings().KeepAwake, false)
	a.Server = s
	a.SetAwake = func(on bool) {
		_, _, _, live := s.Watching()
		awake.Set(on, live)
	}
	a.OpenFolder = func() { win.OpenFolder(inbox) }

	t, err := tunnel.Start(filepath.Join(dir, "tunnel"), "pc-remote-"+plain(name), func(string, ...any) {})
	if err != nil {
		a.Problem = fmt.Sprintf("The private link couldn't start (%v).", err)
		return a, nil
	}
	a.Tunnel = func() app.Tunnel {
		v := t.State()
		return app.Tunnel{Phase: v.Phase, SignIn: v.SignIn, IP: v.IP, Account: v.Account, Problem: v.Problem}
	}
	a.SignOut = func() { go signOut(t) }
	s.Allow = t.Mine // only devices signed in to the same account
	go func() {
		// Test the video encoders now, so the first connection is quick.
		for _, m := range win.Screens() {
			s.Recorder.Pick(context.Background(), m)
		}
	}()
	go func() {
		for {
			l, err := t.Listen(fmt.Sprintf(":%d", core.Port))
			if err == nil {
				err = s.Serve(l)
				l.Close()
			}
			log.Printf("listening stopped: %v", err)
			time.Sleep(3 * time.Second)
		}
	}()
	return a, t
}

func signOut(t *tunnel.Tunnel) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := t.SignOut(ctx); err != nil {
		log.Print(err)
	}
}

func plain(s string) string {
	return strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(s), "-"), "-")
}
