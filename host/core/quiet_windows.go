package core

import (
	"os/exec"
	"syscall"
)

// quiet stops a black console window flashing up for every ffmpeg start.
func quiet(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
