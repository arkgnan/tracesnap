package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// AppVersion dapat di-override saat rilis via -ldflags "-X tracesnap/internal/config.AppVersion=..."
var AppVersion = "0.1.6"

// CustomBrowserEntry menyimpan path browser kustom yang ditambahkan pengguna
type CustomBrowserEntry struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Path   string `json:"path"`
	Engine string `json:"engine"` // "chromium" atau "gecko"
}

func normalizeBrowserEngine(entry CustomBrowserEntry) string {
	eng := strings.ToLower(strings.TrimSpace(entry.Engine))
	if eng == "chromium" || eng == "gecko" {
		return eng
	}
	combined := strings.ToLower(entry.Name + " " + filepath.Base(entry.Path))
	if strings.Contains(combined, "firefox") || strings.Contains(combined, "zen") || strings.Contains(combined, "gecko") {
		return "gecko"
	}
	return "chromium"
}

// AppConfig merepresentasikan seluruh konfigurasi aplikasi TraceSnap
type AppConfig struct {
	CustomBrowsers       []CustomBrowserEntry `json:"customBrowsers"`
	DefaultSaveDir       string               `json:"defaultSaveDir"`
	DefaultRecordingDir  string               `json:"defaultRecordingDir"`
	DefaultScreenshotDir string               `json:"defaultScreenshotDir"`
	DefaultLogDir        string               `json:"defaultLogDir"`
	DefaultPreset        string               `json:"defaultPreset"`
	ShowcaseAlwaysOnTop  bool                 `json:"showcaseAlwaysOnTop"`
	LastSeenVersion      string               `json:"lastSeenVersion"`
	VotedFeatureIDs      []string             `json:"votedFeatureIds"`
	ManagedMobileProxies map[string]int       `json:"managedMobileProxies,omitempty"`
}

// StoreInfo memberikan informasi lokasi konfigurasi & status mode portable ke UI
type StoreInfo struct {
	ConfigPath   string `json:"configPath"`
	DataDir      string `json:"dataDir"`
	IsPortable   bool   `json:"isPortable"`
	AppVersion   string `json:"appVersion"`
	ShowWhatsNew bool   `json:"showWhatsNew"`
}

type Store struct {
	mu         sync.RWMutex
	configPath string
	dataDir    string
	isPortable bool
	cfg        AppConfig
}

func NewStore() (*Store, error) {
	cfgPath, dataDir, portable := resolveConfigLocation()

	s := &Store{
		configPath: cfgPath,
		dataDir:    dataDir,
		isPortable: portable,
		cfg:        defaultConfig(dataDir, portable),
	}

	if err := s.load(); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			// Backup file konfigurasi yang rusak sebelum membuat konfigurasi default baru
			if raw, readErr := os.ReadFile(s.configPath); readErr == nil && len(raw) > 0 {
				_ = os.WriteFile(s.configPath+".bak", raw, 0o644)
			}
		}
		// First-run tidak menampilkan modal/drawer penghalang (Zero Splash Spec 5.1);
		// What's New hanya tampil otomatis saat versi binary naik di masa depan.
		s.cfg.LastSeenVersion = AppVersion
		_ = s.saveLocked()
	}

	return s, nil
}

func resolvePortableHostDir() (string, error) {
	if runtime.GOOS == "linux" {
		if appImage := strings.TrimSpace(os.Getenv("APPIMAGE")); appImage != "" {
			return filepath.Dir(appImage), nil
		}
	}
	exePath, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, symErr := filepath.EvalSymlinks(exePath); symErr == nil && resolved != "" {
		exePath = resolved
	}
	if runtime.GOOS == "darwin" {
		if idx := strings.Index(exePath, ".app/Contents/MacOS/"); idx != -1 {
			return filepath.Dir(exePath[:idx+len(".app")]), nil
		}
	}
	return filepath.Dir(exePath), nil
}

// resolveConfigLocation memeriksa apakah folder ./data berada di sebelah executable / AppImage / .app (Mode Portable)
func resolveConfigLocation() (configPath string, dataDir string, isPortable bool) {
	if hostDir, err := resolvePortableHostDir(); err == nil && hostDir != "" {
		portableDataDir := filepath.Join(hostDir, "data")
		if info, statErr := os.Stat(portableDataDir); statErr == nil && info.IsDir() {
			return filepath.Join(portableDataDir, "config.json"), portableDataDir, true
		}
	}

	userCfgDir, err := os.UserConfigDir()
	if err != nil || userCfgDir == "" {
		home, _ := os.UserHomeDir()
		userCfgDir = filepath.Join(home, ".config")
	}
	appDir := filepath.Join(userCfgDir, "tracesnap")
	_ = os.MkdirAll(appDir, 0o755)
	return filepath.Join(appDir, "config.json"), appDir, false
}

func defaultConfig(dataDir string, portable bool) AppConfig {
	baseOut := ""
	if portable {
		baseOut = filepath.Join(dataDir, "captures")
	} else {
		home, _ := os.UserHomeDir()
		if home != "" {
			baseOut = filepath.Join(home, "TraceSnap")
		}
	}

	return AppConfig{
		CustomBrowsers:       []CustomBrowserEntry{},
		DefaultSaveDir:       baseOut,
		DefaultRecordingDir:  filepath.Join(baseOut, "recordings"),
		DefaultScreenshotDir: filepath.Join(baseOut, "screenshots"),
		DefaultLogDir:        filepath.Join(baseOut, "logs"),
		DefaultPreset:        "standard_1080p30",
		ShowcaseAlwaysOnTop:  true,
		LastSeenVersion:      "",
		VotedFeatureIDs:      []string{},
		ManagedMobileProxies: map[string]int{},
	}
}

func (s *Store) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	raw, err := os.ReadFile(s.configPath)
	if err != nil {
		return err
	}
	var loaded AppConfig
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return err
	}
	if loaded.CustomBrowsers == nil {
		loaded.CustomBrowsers = []CustomBrowserEntry{}
	}
	for i := range loaded.CustomBrowsers {
		loaded.CustomBrowsers[i].Engine = normalizeBrowserEngine(loaded.CustomBrowsers[i])
	}
	if loaded.VotedFeatureIDs == nil {
		loaded.VotedFeatureIDs = []string{}
	}
	if loaded.ManagedMobileProxies == nil {
		loaded.ManagedMobileProxies = map[string]int{}
	}
	if loaded.DefaultPreset == "" {
		loaded.DefaultPreset = "standard_1080p30"
	}
	s.cfg = loaded
	return nil
}

func (s *Store) saveLocked() error {
	dir := filepath.Dir(s.configPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	tmpPath := s.configPath + ".tmp"
	if err := os.WriteFile(tmpPath, raw, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, s.configPath); err != nil {
		_ = os.Remove(tmpPath)
		return os.WriteFile(s.configPath, raw, 0o644)
	}
	return nil
}

func (s *Store) GetConfig() AppConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *Store) GetInfo() StoreInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return StoreInfo{
		ConfigPath:   s.configPath,
		DataDir:      s.dataDir,
		IsPortable:   s.isPortable,
		AppVersion:   AppVersion,
		ShowWhatsNew: s.cfg.LastSeenVersion != AppVersion,
	}
}

func (s *Store) UpdateConfig(next AppConfig) (AppConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if next.CustomBrowsers == nil {
		next.CustomBrowsers = []CustomBrowserEntry{}
	}
	for i := range next.CustomBrowsers {
		next.CustomBrowsers[i].Engine = normalizeBrowserEngine(next.CustomBrowsers[i])
	}
	if strings.TrimSpace(next.DefaultPreset) == "" {
		next.DefaultPreset = "standard_1080p30"
	}

	// Pertahankan state komunitas/versi dari store aktif agar draft lama modal Settings
	// tidak menimpa votedFeatureIds, lastSeenVersion, atau managedMobileProxies.
	s.cfg.CustomBrowsers = next.CustomBrowsers
	s.cfg.DefaultSaveDir = next.DefaultSaveDir
	s.cfg.DefaultRecordingDir = next.DefaultRecordingDir
	s.cfg.DefaultScreenshotDir = next.DefaultScreenshotDir
	s.cfg.DefaultLogDir = next.DefaultLogDir
	s.cfg.DefaultPreset = next.DefaultPreset
	s.cfg.ShowcaseAlwaysOnTop = next.ShowcaseAlwaysOnTop

	if err := s.saveLocked(); err != nil {
		return s.cfg, err
	}
	return s.cfg, nil
}

func (s *Store) SetManagedMobileProxy(serial string, port int) {
	if strings.TrimSpace(serial) == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.ManagedMobileProxies == nil {
		s.cfg.ManagedMobileProxies = map[string]int{}
	}
	if port <= 0 {
		if _, ok := s.cfg.ManagedMobileProxies[serial]; !ok {
			return
		}
		delete(s.cfg.ManagedMobileProxies, serial)
	} else {
		if s.cfg.ManagedMobileProxies[serial] == port {
			return
		}
		s.cfg.ManagedMobileProxies[serial] = port
	}
	_ = s.saveLocked()
}

func (s *Store) GetManagedMobileProxies() map[string]int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]int, len(s.cfg.ManagedMobileProxies))
	for k, v := range s.cfg.ManagedMobileProxies {
		out[k] = v
	}
	return out
}

func (s *Store) MarkWhatsNewSeen() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.LastSeenVersion = AppVersion
	return s.saveLocked()
}

func (s *Store) ToggleFeatureVote(featureID string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	found := false
	updated := make([]string, 0, len(s.cfg.VotedFeatureIDs)+1)
	for _, id := range s.cfg.VotedFeatureIDs {
		if id == featureID {
			found = true
			continue
		}
		updated = append(updated, id)
	}
	if !found {
		updated = append(updated, featureID)
	}
	s.cfg.VotedFeatureIDs = updated
	if err := s.saveLocked(); err != nil {
		return s.cfg.VotedFeatureIDs, err
	}
	return s.cfg.VotedFeatureIDs, nil
}

// EnablePortableMode membuat folder ./data di sebelah executable dan memindahkan config.json ke sana
func (s *Store) EnablePortableMode() (StoreInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	hostDir, err := resolvePortableHostDir()
	if err != nil {
		return StoreInfo{}, err
	}
	portableDataDir := filepath.Join(hostDir, "data")
	if err := os.MkdirAll(portableDataDir, 0o755); err != nil {
		return StoreInfo{}, err
	}

	s.dataDir = portableDataDir
	s.configPath = filepath.Join(portableDataDir, "config.json")
	s.isPortable = true

	home, _ := os.UserHomeDir()
	stdOut := filepath.Join(home, "TraceSnap")
	if s.cfg.DefaultRecordingDir == "" || strings.HasPrefix(s.cfg.DefaultRecordingDir, stdOut) {
		s.cfg.DefaultRecordingDir = filepath.Join(portableDataDir, "captures", "recordings")
	}
	if s.cfg.DefaultScreenshotDir == "" || strings.HasPrefix(s.cfg.DefaultScreenshotDir, stdOut) {
		s.cfg.DefaultScreenshotDir = filepath.Join(portableDataDir, "captures", "screenshots")
	}
	if s.cfg.DefaultLogDir == "" || strings.HasPrefix(s.cfg.DefaultLogDir, stdOut) {
		s.cfg.DefaultLogDir = filepath.Join(portableDataDir, "captures", "logs")
	}

	if err := s.saveLocked(); err != nil {
		return StoreInfo{}, err
	}

	return StoreInfo{
		ConfigPath:   s.configPath,
		DataDir:      s.dataDir,
		IsPortable:   true,
		AppVersion:   AppVersion,
		ShowWhatsNew: s.cfg.LastSeenVersion != AppVersion,
	}, nil
}

// DisablePortableMode mengembalikan penyimpanan konfigurasi ke direktori standar OS
func (s *Store) DisablePortableMode() (StoreInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	userCfgDir, err := os.UserConfigDir()
	if err != nil || userCfgDir == "" {
		home, _ := os.UserHomeDir()
		userCfgDir = filepath.Join(home, ".config")
	}
	stdDir := filepath.Join(userCfgDir, "tracesnap")
	if err := os.MkdirAll(stdDir, 0o755); err != nil {
		return StoreInfo{}, err
	}

	oldConfigPath := s.configPath
	oldDataDir := s.dataDir

	s.dataDir = stdDir
	s.configPath = filepath.Join(stdDir, "config.json")
	s.isPortable = false

	// Kembalikan path default ke ~/TraceSnap jika sebelumnya mengarah ke ./data/captures
	home, _ := os.UserHomeDir()
	if home != "" {
		stdOut := filepath.Join(home, "TraceSnap")
		portableCapPrefix := filepath.Join(oldDataDir, "captures")
		if strings.HasPrefix(s.cfg.DefaultRecordingDir, portableCapPrefix) {
			s.cfg.DefaultRecordingDir = filepath.Join(stdOut, "recordings")
		}
		if strings.HasPrefix(s.cfg.DefaultScreenshotDir, portableCapPrefix) {
			s.cfg.DefaultScreenshotDir = filepath.Join(stdOut, "screenshots")
		}
		if strings.HasPrefix(s.cfg.DefaultLogDir, portableCapPrefix) {
			s.cfg.DefaultLogDir = filepath.Join(stdOut, "logs")
		}
	}

	if err := s.saveLocked(); err != nil {
		return StoreInfo{}, err
	}

	// Hapus config.json di folder ./data agar saat restart tidak terdeteksi portable lagi
	if oldConfigPath != "" && oldConfigPath != s.configPath {
		_ = os.Remove(oldConfigPath)
		// Hapus folder ./data jika sudah kosong (os.Remove aman: gagal jika masih ada file user)
		_ = os.Remove(oldDataDir)
	}

	return StoreInfo{
		ConfigPath:   s.configPath,
		DataDir:      s.dataDir,
		IsPortable:   false,
		AppVersion:   AppVersion,
		ShowWhatsNew: s.cfg.LastSeenVersion != AppVersion,
	}, nil
}
