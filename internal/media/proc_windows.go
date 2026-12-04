//go:build windows

package media

import "os/exec"

func setProcessGroup(cmd *exec.Cmd) {
	// Windows tidak menggunakan Setpgid POSIX
}

func killProcessGroup(cmd *exec.Cmd) {
	// Tidak digunakan karena Wayland PipeWire hanya berjalan di Linux
}
