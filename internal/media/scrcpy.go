package media

import (
	"fmt"
	"os"
	"os/exec"
	"sync"

	"tracesnap/internal/sysbin"
)

type ShowcaseOptions struct {
	Serial      string `json:"serial"`
	DeviceModel string `json:"deviceModel"`
	AlwaysOnTop bool   `json:"alwaysOnTop"`
	MaxSize     int    `json:"maxSize"` // Misal 1024 atau 1280
	BitRate     string `json:"bitRate"` // Misal "8M"
	StayAwake   bool   `json:"stayAwake"`
}

type ScrcpyManager struct {
	scrcpyPath string
	adbPath    string
	mu         sync.Mutex
	sessions   map[string]*exec.Cmd
}

func NewScrcpyManager(scrcpyPath, adbPath string) *ScrcpyManager {
	if scrcpyPath == "" {
		scrcpyPath = "scrcpy"
	}
	return &ScrcpyManager{
		scrcpyPath: scrcpyPath,
		adbPath:    adbPath,
		sessions:   make(map[string]*exec.Cmd),
	}
}

func (m *ScrcpyManager) SetScrcpyPath(scrcpyPath string) {
	if scrcpyPath == "" {
		return
	}
	m.mu.Lock()
	m.scrcpyPath = scrcpyPath
	m.mu.Unlock()
}

func (m *ScrcpyManager) SetADBPath(adbPath string) {
	if adbPath == "" {
		return
	}
	m.mu.Lock()
	m.adbPath = adbPath
	m.mu.Unlock()
}

func (m *ScrcpyManager) StartShowcase(opts ShowcaseOptions, onClosed func(serial string)) error {
	if opts.Serial == "" {
		return fmt.Errorf("serial perangkat Android kosong")
	}

	m.StopShowcase(opts.Serial)

	maxSize := opts.MaxSize
	if maxSize <= 0 {
		maxSize = 1024
	}
	bitRate := opts.BitRate
	if bitRate == "" {
		bitRate = "8M"
	}
	title := "TraceSnap Showcase"
	if opts.DeviceModel != "" {
		title = fmt.Sprintf("TraceSnap Showcase — %s", opts.DeviceModel)
	}

	args := []string{
		"-s", opts.Serial,
		"-m", fmt.Sprintf("%d", maxSize),
		"-b", bitRate,
		"--window-title", title,
	}
	if opts.AlwaysOnTop {
		args = append(args, "--always-on-top")
	}
	if opts.StayAwake {
		args = append(args, "--stay-awake")
	}

	m.mu.Lock()
	binPath := m.scrcpyPath
	adbBin := m.adbPath
	m.mu.Unlock()

	cmd := exec.Command(binPath, args...)
	sysbin.HideConsoleWindow(cmd)
	if adbBin != "" {
		cmd.Env = append(os.Environ(), "ADB="+adbBin)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("gagal menjalankan scrcpy: %w", err)
	}

	m.mu.Lock()
	m.sessions[opts.Serial] = cmd
	m.mu.Unlock()

	go func(serial string, c *exec.Cmd) {
		_ = c.Wait()
		m.mu.Lock()
		if cur, ok := m.sessions[serial]; ok && cur == c {
			delete(m.sessions, serial)
		}
		m.mu.Unlock()
		if onClosed != nil {
			onClosed(serial)
		}
	}(opts.Serial, cmd)

	return nil
}

func (m *ScrcpyManager) StopShowcase(serial string) {
	m.mu.Lock()
	cmd, ok := m.sessions[serial]
	if ok {
		delete(m.sessions, serial)
	}
	m.mu.Unlock()

	if ok && cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func (m *ScrcpyManager) IsRunning(serial string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.sessions[serial]
	return ok
}

func (m *ScrcpyManager) StopAll() {
	m.mu.Lock()
	cmds := make([]*exec.Cmd, 0, len(m.sessions))
	for k, c := range m.sessions {
		cmds = append(cmds, c)
		delete(m.sessions, k)
	}
	m.mu.Unlock()

	for _, c := range cmds {
		if c != nil && c.Process != nil {
			_ = c.Process.Kill()
		}
	}
}
