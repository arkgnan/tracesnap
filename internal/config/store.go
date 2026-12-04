package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const AppVersion = "0.1.0"

// CustomBrowserEntry menyimpan path browser kustom yang ditambahkan pengguna
type CustomBrowserEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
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
		// Jika file belum ada, simpan konfigurasi awal
		_ = s.saveLocked()
	}

	return s, nil
}

// resolveConfigLocation memeriksa apakah folder ./data berada di sebelah executable (Mode Portable)
func resolveConfigLocation() (configPath string, dataDir string, isPortable bool) {
	exePath, err := os.Executable()
	if err == nil {
		exeDir := filepath.Dir(exePath)
		portableDataDir := filepath.Join(exeDir, "data")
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
	if loaded.VotedFeatureIDs == nil {
		loaded.VotedFeatureIDs = []string{}
	}
	if loaded.DefaultPreset == "" {
		loaded.DefaultPreset = "standard_1080p30"
	}
	s.cfg = loaded
	return nil
}

func (s *Store) saveLocked() error {
	_ = os.MkdirAll(filepath.Dir(s.configPath), 0o755)
	raw, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.configPath, raw, 0o644)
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
	if next.VotedFeatureIDs == nil {
		next.VotedFeatureIDs = []string{}
	}
	if strings.TrimSpace(next.DefaultPreset) == "" {
		next.DefaultPreset = "standard_1080p30"
	}
	s.cfg = next
	if err := s.saveLocked(); err != nil {
		return s.cfg, err
	}
	return s.cfg, nil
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

	exePath, err := os.Executable()
	if err != nil {
		return StoreInfo{}, err
	}
	portableDataDir := filepath.Join(filepath.Dir(exePath), "data")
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
