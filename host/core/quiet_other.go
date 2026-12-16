//go:build !windows

package core

import "os/exec"

func quiet(*exec.Cmd) {}
