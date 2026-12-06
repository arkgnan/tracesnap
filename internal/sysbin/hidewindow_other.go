//go:build !windows

package sysbin

import "os/exec"

// HideConsoleWindow adalah no-op pada sistem operasi non-Windows.
func HideConsoleWindow(cmd *exec.Cmd) {}
