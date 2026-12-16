//go:build windows

// Package win is everything that talks to Windows itself.
package win

import (
	"math"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"pcremote/host/core"
)

var (
	user32            = windows.NewLazySystemDLL("user32.dll")
	procSendInput     = user32.NewProc("SendInput")
	procMapVirtualKey = user32.NewProc("MapVirtualKeyW")
	procMetrics       = user32.NewProc("GetSystemMetrics")
)

const (
	moveEvent   = 0x0001
	leftDown    = 0x0002
	leftUp      = 0x0004
	rightDown   = 0x0008
	rightUp     = 0x0010
	middleDown  = 0x0020
	middleUp    = 0x0040
	wheelEvent  = 0x0800
	hwheelEvent = 0x1000
	virtualDesk = 0x4000
	absolute    = 0x8000

	keyExtended = 0x0001
	keyUp       = 0x0002
	keyUnicode  = 0x0004
	keyScan     = 0x0008
)

// These match the Windows INPUT structure on 64-bit PCs, which is 40 bytes.
type mouseInput struct {
	typ   uint32
	_     uint32
	dx    int32
	dy    int32
	data  uint32
	flags uint32
	time  uint32
	extra uintptr
}

type keyInput struct {
	typ   uint32
	_     uint32
	vk    uint16
	scan  uint16
	flags uint32
	time  uint32
	extra uintptr
	_     [8]byte
}

func sendMouse(m ...mouseInput) {
	if len(m) > 0 {
		procSendInput.Call(uintptr(len(m)), uintptr(unsafe.Pointer(&m[0])), unsafe.Sizeof(m[0]))
	}
}

func sendKeys(k ...keyInput) {
	for i := range k {
		k[i].typ = 1
	}
	if len(k) > 0 {
		procSendInput.Call(uintptr(len(k)), uintptr(unsafe.Pointer(&k[0])), unsafe.Sizeof(k[0]))
	}
}

func metric(i uintptr) int32 {
	r, _, _ := procMetrics.Call(i)
	return int32(r)
}

// Hands moves the real mouse and presses real keys.
type Hands struct{}

var _ core.Hands = Hands{}

func (Hands) Move(m core.Monitor, x, y float64) {
	// Windows wants 0..65535 across every screen put together.
	left, top := float64(metric(76)), float64(metric(77))
	w, h := float64(metric(78)), float64(metric(79))
	if w < 2 || h < 2 {
		return
	}
	px := float64(m.X) + math.Min(math.Floor(x*float64(m.W)), float64(m.W-1))
	py := float64(m.Y) + math.Min(math.Floor(y*float64(m.H)), float64(m.H-1))
	sendMouse(mouseInput{
		dx:    int32(math.Ceil((px - left) * 65536 / w)),
		dy:    int32(math.Ceil((py - top) * 65536 / h)),
		flags: moveEvent | absolute | virtualDesk,
	})
}

func (Hands) Nudge(dx, dy int) {
	if dx != 0 || dy != 0 {
		sendMouse(mouseInput{dx: int32(dx), dy: int32(dy), flags: moveEvent})
	}
}

func (Hands) Button(name string, down bool) {
	f := map[string][2]uint32{"left": {leftDown, leftUp}, "right": {rightDown, rightUp}, "middle": {middleDown, middleUp}}[name]
	if down {
		sendMouse(mouseInput{flags: f[0]})
	} else {
		sendMouse(mouseInput{flags: f[1]})
	}
}

func (Hands) Wheel(dx, dy int) {
	if dy != 0 {
		sendMouse(mouseInput{data: uint32(int32(dy)), flags: wheelEvent})
	}
	if dx != 0 {
		sendMouse(mouseInput{data: uint32(int32(dx)), flags: hwheelEvent})
	}
}

func (Hands) Key(code string, down bool) bool {
	vk, ok := keys[code]
	if !ok {
		return false
	}
	// Games read the physical key position (the scan code), so send that.
	r, _, _ := procMapVirtualKey.Call(uintptr(vk), 4)
	k := keyInput{vk: vk, scan: uint16(r & 0xff), flags: keyScan}
	if r>>8 == 0xe0 || extended[code] {
		k.flags |= keyExtended
	}
	if k.scan == 0 {
		k.flags &^= keyScan
	}
	if !down {
		k.flags |= keyUp
	}
	sendKeys(k)
	return true
}

func (h Hands) Text(s string) {
	for _, r := range s {
		switch r {
		case '\r':
		case '\n':
			h.Key("Enter", true)
			h.Key("Enter", false)
		case '\t':
			h.Key("Tab", true)
			h.Key("Tab", false)
		default:
			var ks []keyInput
			units := utf16.Encode([]rune{r})
			for _, u := range units {
				ks = append(ks, keyInput{scan: u, flags: keyUnicode})
			}
			for _, u := range units {
				ks = append(ks, keyInput{scan: u, flags: keyUnicode | keyUp})
			}
			sendKeys(ks...)
		}
	}
}

// Names are the standard web ones (KeyW, Space, ArrowUp) so both sides agree.
var keys = map[string]uint16{
	"Backspace": 0x08, "Tab": 0x09, "Enter": 0x0D, "Pause": 0x13, "CapsLock": 0x14, "Escape": 0x1B, "Space": 0x20,
	"PageUp": 0x21, "PageDown": 0x22, "End": 0x23, "Home": 0x24,
	"ArrowLeft": 0x25, "ArrowUp": 0x26, "ArrowRight": 0x27, "ArrowDown": 0x28,
	"PrintScreen": 0x2C, "Insert": 0x2D, "Delete": 0x2E, "MetaLeft": 0x5B,
	"ShiftLeft": 0xA0, "ShiftRight": 0xA1, "ControlLeft": 0xA2, "ControlRight": 0xA3, "AltLeft": 0xA4, "AltRight": 0xA5,
	"Semicolon": 0xBA, "Equal": 0xBB, "Comma": 0xBC, "Minus": 0xBD, "Period": 0xBE, "Slash": 0xBF, "Backquote": 0xC0,
	"BracketLeft": 0xDB, "Backslash": 0xDC, "BracketRight": 0xDD, "Quote": 0xDE,
	"VolumeMute": 0xAD, "VolumeDown": 0xAE, "VolumeUp": 0xAF, "MediaPlayPause": 0xB3,
}

var extended = map[string]bool{
	"PageUp": true, "PageDown": true, "End": true, "Home": true, "ArrowLeft": true, "ArrowUp": true, "ArrowRight": true, "ArrowDown": true,
	"Insert": true, "Delete": true, "MetaLeft": true, "ControlRight": true, "AltRight": true,
	"VolumeMute": true, "VolumeDown": true, "VolumeUp": true, "MediaPlayPause": true,
}

func init() {
	for c := 'A'; c <= 'Z'; c++ {
		keys["Key"+string(c)] = uint16(c)
	}
	for c := '0'; c <= '9'; c++ {
		keys["Digit"+string(c)] = uint16(c)
	}
	for i, n := range []string{"F1", "F2", "F3", "F4", "F5", "F6", "F7", "F8", "F9", "F10", "F11", "F12"} {
		keys[n] = uint16(0x70 + i)
	}
}
