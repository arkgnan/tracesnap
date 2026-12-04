// Smart Binary Resolver
// This module automatically detect ADB, Scrcpy, and FFmpeg location
package sysbin

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

type BinaryStatus struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Available bool   `json:"available"`
}

type EnvironmentStatus struct {
	OS     string       `json:"os"`
	Arch   string       `json:"arch"`
	ADB    BinaryStatus `json:"adb"`
	Scrcpy BinaryStatus `json:"scrcpy"`
	FFmpeg BinaryStatus `json:"ffmpeg"`
}

func Resolve(binName string) BinaryStatus {
	if runtime.GOOS == "windows" && filepath.Ext(binName) == "" {
		binName += ".exe"
	}

	if path, err := exec.LookPath(binName); err == nil {
		return BinaryStatus{
			Name:      binName,
			Path:      path,
			Available: true,
		}
	}

	// Fallback lokasi umum pada macOS (Homebrew Intel & Apple Silicon)
	if runtime.GOOS == "darwin" {
		for _, dir := range []string{
			"/opt/homebrew/bin",
			"/usr/local/bin",
			"/opt/homebrew/sbin",
			"/usr/local/sbin",
		} {
			candidate := filepath.Join(dir, binName)
			if _, err := os.Stat(candidate); err == nil {
				return BinaryStatus{
					Name:      binName,
					Path:      candidate,
					Available: true,
				}
			}
		}
	}

	return BinaryStatus{
		Name:      binName,
		Available: false,
	}
}

func CheckEnvironment() EnvironmentStatus {
	return EnvironmentStatus{
		OS:     runtime.GOOS,
		Arch:   runtime.GOARCH,
		ADB:    Resolve("adb"),
		Scrcpy: Resolve("scrcpy"),
		FFmpeg: Resolve("ffmpeg"),
	}
}
