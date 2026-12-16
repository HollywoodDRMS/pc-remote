//go:build windows

package win

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"pcremote/host/core"
)

var (
	procDPI     = user32.NewProc("SetProcessDpiAwarenessContext")
	kernel32    = windows.NewLazySystemDLL("kernel32.dll")
	procAwake   = kernel32.NewProc("SetThreadExecutionState")
	procShow    = user32.NewProc("ShowWindow")
	procFront   = user32.NewProc("SetForegroundWindow")
	dwm         = windows.NewLazySystemDLL("dwmapi.dll")
	procDwmAttr = dwm.NewProc("DwmSetWindowAttribute")
	procSysDPI  = user32.NewProc("GetDpiForSystem")
)

// RealPixels makes Windows report true screen sizes instead of scaled ones.
func RealPixels() {
	procDPI.Call(^uintptr(3)) // per-monitor aware, version 2
}

func Scale() float64 {
	r, _, _ := procSysDPI.Call()
	if r == 0 {
		return 1
	}
	return float64(r) / 96
}

// Awake stops the PC falling asleep. It needs a thread of its own, because
// Windows ties the request to the thread that made it.
type Awake struct{ ch chan [2]bool }

func NewAwake() *Awake {
	a := &Awake{make(chan [2]bool, 8)}
	go func() {
		runtime.LockOSThread()
		for v := range a.ch {
			f := uintptr(0x80000000)
			if v[0] {
				f |= 1 // don't sleep
			}
			if v[1] {
				f |= 1 | 2 // and keep the screen on while someone is watching
			}
			procAwake.Call(f)
		}
	}()
	return a
}

func (a *Awake) Set(pc, screen bool) { a.ch <- [2]bool{pc, screen} }

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func StartsWithWindows() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue("PC Remote")
	exe, _ := os.Executable()
	return err == nil && strings.Contains(strings.ToLower(v), strings.ToLower(exe))
}

func SetStartsWithWindows(on bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		if err := k.DeleteValue("PC Remote"); err != nil && err != registry.ErrNotExist {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue("PC Remote", `"`+exe+`" -hidden`)
}

// Places are the folders the phone can look in, wherever Windows put them
// (OneDrive often moves Desktop and Documents).
func Places() (places []core.Place, downloads string) {
	for _, f := range []struct {
		name string
		id   *windows.KNOWNFOLDERID
	}{
		{"Downloads", windows.FOLDERID_Downloads}, {"Desktop", windows.FOLDERID_Desktop}, {"Documents", windows.FOLDERID_Documents},
		{"Pictures", windows.FOLDERID_Pictures}, {"Videos", windows.FOLDERID_Videos},
	} {
		dir, err := windows.KnownFolderPath(f.id, 0)
		if err != nil {
			continue
		}
		if f.name == "Downloads" {
			downloads = dir
		}
		places = append(places, core.Place{Name: f.name, Dir: dir})
	}
	if downloads == "" {
		home, _ := os.UserHomeDir()
		downloads = filepath.Join(home, "Downloads")
	}
	return
}

// OnlyOne returns false if PC Remote is already open, after asking that copy
// to show its window. Otherwise show is called whenever another copy asks.
func OnlyOne(show func()) bool {
	name, _ := windows.UTF16PtrFromString(`Local\PCRemoteShow`)
	ev, err := windows.CreateEvent(nil, 0, 0, name)
	if err == windows.ERROR_ALREADY_EXISTS {
		windows.SetEvent(ev)
		return false
	}
	if err != nil {
		return true
	}
	go func() {
		for {
			if r, err := windows.WaitForSingleObject(ev, windows.INFINITE); err != nil || r != 0 {
				return
			}
			show()
		}
	}()
	return true
}

func OpenLink(url string) {
	if !strings.HasPrefix(url, "https://") {
		return
	}
	open(url)
}

func OpenFolder(dir string) {
	os.MkdirAll(dir, 0o755)
	open(dir)
}

func open(what string) {
	verb, _ := windows.UTF16PtrFromString("open")
	p, err := windows.UTF16PtrFromString(what)
	if err == nil {
		windows.ShellExecute(0, verb, p, nil, nil, windows.SW_SHOWNORMAL)
	}
}

func BringForward(hwnd unsafe.Pointer) {
	procShow.Call(uintptr(hwnd), 9)
	procFront.Call(uintptr(hwnd))
}

// TitleBar colours the window's title bar to match the page (Windows 11).
func TitleBar(hwnd unsafe.Pointer, bg, text uint32) {
	procDwmAttr.Call(uintptr(hwnd), 35, uintptr(unsafe.Pointer(&bg)), 4)
	procDwmAttr.Call(uintptr(hwnd), 36, uintptr(unsafe.Pointer(&text)), 4)
}

func Alert(msg string) {
	t, _ := windows.UTF16PtrFromString("PC Remote")
	m, _ := windows.UTF16PtrFromString(msg)
	windows.MessageBox(0, m, t, 0x10)
}
