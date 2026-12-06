// Smart Binary Resolver
// This module automatically detects ADB, Scrcpy, and FFmpeg from system PATH,
// managed TraceSnap bin directory, and standard OS SDK locations.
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

// ManagedBinDir mengembalikan direktori penyimpanan binary yang diunduh otomatis.
func ManagedBinDir(dataDir string) string {
	if dataDir != "" {
		return filepath.Join(dataDir, "bin")
	}

	if runtime.GOOS == "linux" {
		if appImg := os.Getenv("APPIMAGE"); appImg != "" {
			portableDir := filepath.Join(filepath.Dir(appImg), "data")
			if info, err := os.Stat(portableDir); err == nil && info.IsDir() {
				return filepath.Join(portableDir, "bin")
			}
		}
	}

	if exePath, err := os.Executable(); err == nil {
		portableDir := filepath.Join(filepath.Dir(exePath), "data")
		if info, statErr := os.Stat(portableDir); statErr == nil && info.IsDir() {
			return filepath.Join(portableDir, "bin")
		}
	}

	userCfgDir, err := os.UserConfigDir()
	if err != nil || userCfgDir == "" {
		home, _ := os.UserHomeDir()
		userCfgDir = filepath.Join(home, ".config")
	}
	return filepath.Join(userCfgDir, "tracesnap", "bin")
}

func isExecutableFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

func Resolve(binName string) BinaryStatus {
	return ResolveIn(binName, ManagedBinDir(""))
}

func ResolveIn(baseName, binRoot string) BinaryStatus {
	binName := baseName
	if runtime.GOOS == "windows" && filepath.Ext(binName) == "" {
		binName += ".exe"
	}

	// 1. Prioritas utama: binary di PATH sistem pengguna
	if path, err := exec.LookPath(binName); err == nil {
		return BinaryStatus{
			Name:      binName,
			Path:      path,
			Available: true,
		}
	}

	// 2. Direktori managed TraceSnap (hasil first-run auto-download)
	if binRoot != "" {
		directCandidates := []string{
			filepath.Join(binRoot, binName),
			filepath.Join(binRoot, "platform-tools", binName),
			filepath.Join(binRoot, "scrcpy", binName),
			filepath.Join(binRoot, "ffmpeg", binName),
			filepath.Join(binRoot, "ffmpeg", "bin", binName),
		}
		for _, cand := range directCandidates {
			if isExecutableFile(cand) {
				return BinaryStatus{Name: binName, Path: cand, Available: true}
			}
		}

		globPatterns := []string{
			filepath.Join(binRoot, "scrcpy", "*", binName),
			filepath.Join(binRoot, "ffmpeg", "*", "bin", binName),
			filepath.Join(binRoot, "ffmpeg", "*", binName),
		}
		for _, pat := range globPatterns {
			if matches, err := filepath.Glob(pat); err == nil {
				for _, m := range matches {
					if isExecutableFile(m) {
						return BinaryStatus{Name: binName, Path: m, Available: true}
					}
				}
			}
		}
	}

	// 3. Lokasi standar Android SDK untuk adb
	if baseName == "adb" {
		var sdkCandidates []string
		for _, envKey := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
			if v := os.Getenv(envKey); v != "" {
				sdkCandidates = append(sdkCandidates, filepath.Join(v, "platform-tools", binName))
			}
		}
		home, _ := os.UserHomeDir()
		switch runtime.GOOS {
		case "windows":
			if localApp := os.Getenv("LOCALAPPDATA"); localApp != "" {
				sdkCandidates = append(sdkCandidates, filepath.Join(localApp, "Android", "Sdk", "platform-tools", binName))
			}
		case "darwin":
			if home != "" {
				sdkCandidates = append(sdkCandidates, filepath.Join(home, "Library", "Android", "sdk", "platform-tools", binName))
			}
		default:
			if home != "" {
				sdkCandidates = append(sdkCandidates, filepath.Join(home, "Android", "Sdk", "platform-tools", binName))
			}
		}
		for _, cand := range sdkCandidates {
			if isExecutableFile(cand) {
				return BinaryStatus{Name: binName, Path: cand, Available: true}
			}
		}
	}

	// 4. Fallback lokasi umum pada macOS (Homebrew Intel & Apple Silicon)
	if runtime.GOOS == "darwin" {
		for _, dir := range []string{
			"/opt/homebrew/bin",
			"/usr/local/bin",
			"/opt/homebrew/sbin",
			"/usr/local/sbin",
		} {
			candidate := filepath.Join(dir, binName)
			if isExecutableFile(candidate) {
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
	return CheckEnvironmentIn(ManagedBinDir(""))
}

func CheckEnvironmentIn(binRoot string) EnvironmentStatus {
	return EnvironmentStatus{
		OS:     runtime.GOOS,
		Arch:   runtime.GOARCH,
		ADB:    ResolveIn("adb", binRoot),
		Scrcpy: ResolveIn("scrcpy", binRoot),
		FFmpeg: ResolveIn("ffmpeg", binRoot),
	}
}
