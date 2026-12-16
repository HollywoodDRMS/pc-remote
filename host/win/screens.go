//go:build windows

package win

import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"pcremote/host/core"
)

var (
	dxgi              = windows.NewLazySystemDLL("dxgi.dll")
	procCreateFactory = dxgi.NewProc("CreateDXGIFactory1")
	iidFactory1       = windows.GUID{Data1: 0x770aae78, Data2: 0xf26f, Data3: 0x4dba, Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}
)

// com is a Windows COM object: a pointer to a table of functions.
type com struct{ table *[64]uintptr }

func (c *com) call(i int, a ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(c.table[i], append([]uintptr{uintptr(unsafe.Pointer(c))}, a...)...)
	return r
}

func (c *com) release() { c.call(2) }

type outputDesc struct {
	name                     [32]uint16
	left, top, right, bottom int32
	attached                 int32
	rotation                 uint32
	monitor                  uintptr
}

// Screens lists the monitors in the same order the screen recorder counts them.
func Screens() []core.Monitor {
	var out []core.Monitor
	if procCreateFactory.Find() == nil {
		var f *com
		procCreateFactory.Call(uintptr(unsafe.Pointer(&iidFactory1)), uintptr(unsafe.Pointer(&f)))
		if f != nil {
			defer f.release()
			for ai := 0; ai < 16; ai++ {
				var a *com
				if f.call(12, uintptr(ai), uintptr(unsafe.Pointer(&a))) != 0 || a == nil { // EnumAdapters1
					break
				}
				for oi := 0; oi < 16; oi++ {
					var o *com
					if a.call(7, uintptr(oi), uintptr(unsafe.Pointer(&o))) != 0 || o == nil { // EnumOutputs
						break
					}
					var d outputDesc
					if o.call(7, uintptr(unsafe.Pointer(&d))) == 0 && d.attached != 0 { // GetDesc
						out = append(out, core.Monitor{X: int(d.left), Y: int(d.top), W: int(d.right - d.left), H: int(d.bottom - d.top),
							Primary: d.left == 0 && d.top == 0, Adapter: ai, Output: oi})
					}
					o.release()
				}
				a.release()
			}
		}
	}
	if len(out) == 0 {
		out = []core.Monitor{{W: int(metric(0)), H: int(metric(1)), Primary: true}}
	}
	// The main screen goes first.
	for i := range out {
		if out[i].Primary {
			out[0], out[i] = out[i], out[0]
			break
		}
	}
	for i := range out {
		out[i].Index = i
		out[i].Name = fmt.Sprintf("Screen %d", i+1)
		if out[i].Primary {
			out[i].Name = "Main screen"
		}
	}
	return out
}
