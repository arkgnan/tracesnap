package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"tracesnap/internal/adb"
	"tracesnap/internal/community"
	"tracesnap/internal/config"
	"tracesnap/internal/desktop"
	"tracesnap/internal/media"
	"tracesnap/internal/protocol"
	"tracesnap/internal/protocol/cdp"
	"tracesnap/internal/protocol/firefox"
	"tracesnap/internal/sysbin"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

type App struct {
	ctx       context.Context
	adbClient *adb.Client
	forwarder *adb.Forwarder
	wireless  *adb.WirelessManager
	launcher  *desktop.Launcher
	scrcpy    *media.ScrcpyManager
	session   *protocol.SessionManager
	recorder  *media.RecorderManager
	cfgStore  *config.Store
}

func NewApp() *App {
	env := sysbin.CheckEnvironment()
	adbCli := adb.NewClient(env.ADB.Path)

	sm := protocol.NewSessionManager()
	sm.RegisterEngine("chromium", cdp.NewAdapter)
	sm.RegisterEngine("gecko", firefox.NewAdapter)
	cfgStore, _ := config.NewStore()

	return &App{
		adbClient: adbCli,
		forwarder: adb.NewForwarder(adbCli),
		wireless:  adb.NewWirelessManager(env.ADB.Path),
		launcher:  desktop.NewLauncher(),
		scrcpy:    media.NewScrcpyManager(env.Scrcpy.Path),
		session:   sm,
		recorder:  media.NewRecorderManager(env.FFmpeg.Path, env.Scrcpy.Path, env.ADB.Path),
		cfgStore:  cfgStore,
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
}

func (a *App) shutdown(ctx context.Context) {
	_ = a.session.Disconnect()
	a.launcher.Stop()
	a.scrcpy.StopAll()
	a.wireless.StopPairing()
	if a.recorder != nil {
		_, _ = a.recorder.StopRecording()
	}
}

func (a *App) buildEventHandlers() protocol.EventHandlers {
	return protocol.EventHandlers{
		OnConsole: func(entry protocol.ConsoleEntry) {
			wailsRuntime.EventsEmit(a.ctx, "telemetry:console", entry)
		},
		OnNetworkError: func(netErr protocol.NetworkError) {
			wailsRuntime.EventsEmit(a.ctx, "telemetry:network_error", netErr)
		},
		OnMetadata: func(meta protocol.ViewportMetrics) {
			wailsRuntime.EventsEmit(a.ctx, "telemetry:metadata", meta)
		},
		OnDisconnect: func(reason string) {
			wailsRuntime.EventsEmit(a.ctx, "telemetry:disconnected", reason)
		},
	}
}

// --- Diagnostik & Perangkat ---

func (a *App) GetSystemStatus() sysbin.EnvironmentStatus {
	return sysbin.CheckEnvironment()
}

func (a *App) GetDesktopBrowsers() []desktop.BrowserInfo {
	detected := desktop.DetectInstalledBrowsers()
	cfg := a.cfgStore.GetConfig()
	for _, cb := range cfg.CustomBrowsers {
		if strings.TrimSpace(cb.Path) == "" {
			continue
		}
		detected = append(detected, desktop.BrowserInfo{
			ID:   cb.ID,
			Name: cb.Name,
			Path: cb.Path,
		})
	}
	return detected
}

func (a *App) GetMobileDevices() ([]adb.MobileDevice, error) {
	return a.adbClient.ListDevices()
}

// --- ADB Shell ---

func (a *App) RestartADBServer() ([]adb.MobileDevice, error) {
	if err := a.adbClient.RestartServer(a.ctx); err != nil {
		return nil, err
	}
	return a.GetMobileDevices()
}

// --- Port & .test Domain Forwarder ---

func (a *App) ScanLocalDevPorts() []int {
	return a.forwarder.ScanLocalDevPorts()
}

func (a *App) ForwardLocalPort(serial string, port int, targetBrowser string) (adb.TunnelInfo, error) {
	return a.forwarder.ForwardPort(serial, port, targetBrowser)
}

func (a *App) ForwardLocalDomain(serial, targetURL, targetBrowser string) (adb.TunnelInfo, error) {
	return a.forwarder.ForwardDomain(serial, targetURL, targetBrowser)
}

func (a *App) GetActiveTunnels() []adb.TunnelInfo {
	return a.forwarder.ListTunnels()
}

func (a *App) StopTunnel(id string) error {
	return a.forwarder.StopTunnel(id)
}

// --- Wireless ADB QR Pairing ---

func (a *App) StartWirelessPairing() (adb.PairingSession, error) {
	return a.wireless.StartPairing(func(endpoint string, err error) {
		if err != nil {
			wailsRuntime.EventsEmit(a.ctx, "adb:pairing_error", err.Error())
			return
		}
		wailsRuntime.EventsEmit(a.ctx, "adb:paired", endpoint)
	})
}

func (a *App) StopWirelessPairing() {
	a.wireless.StopPairing()
}

// --- Showcase Mode (scrcpy) ---

func (a *App) StartShowcaseMode(opts media.ShowcaseOptions) error {
	return a.scrcpy.StartShowcase(opts, func(serial string) {
		wailsRuntime.EventsEmit(a.ctx, "showcase:closed", serial)
	})
}

func (a *App) StopShowcaseMode(serial string) {
	a.scrcpy.StopShowcase(serial)
}

// --- Screen Recording ---

func (a *App) GetActiveEncoder() media.EncoderInfo {
	return a.recorder.DetectBestEncoder()
}

func (a *App) StartScreenRecording(mode string, preset string, mobileSerial string) (media.RecordingStatus, error) {
	return a.recorder.StartRecording(media.RecordingMode(mode), media.QualityPreset(preset), mobileSerial)
}

func (a *App) StopScreenRecording() (string, error) {
	return a.recorder.StopRecording()
}

func (a *App) GetRecordingStatus() media.RecordingStatus {
	return a.recorder.Status()
}

func (a *App) GetVideoPreview(tempPath string) (media.VideoPreviewInfo, error) {
	return a.recorder.PrepareVideoPreview(tempPath)
}

func (a *App) SaveRecordingFile(tempPath string) (string, error) {
	cfg := a.cfgStore.GetConfig()
	defaultDir := cfg.DefaultRecordingDir
	if defaultDir != "" {
		_ = os.MkdirAll(defaultDir, 0o755)
	}

	dest, err := wailsRuntime.SaveFileDialog(a.ctx, wailsRuntime.SaveDialogOptions{
		Title:            "Simpan Rekaman Layar TraceSnap",
		DefaultDirectory: defaultDir,
		DefaultFilename:  filepath.Base(tempPath),
		Filters: []wailsRuntime.FileFilter{
			{DisplayName: "MP4 Video (*.mp4)", Pattern: "*.mp4"},
		},
	})
	if err != nil || dest == "" {
		return "", err
	}
	if err := media.SaveRecordingTo(tempPath, dest); err != nil {
		return "", err
	}
	return dest, nil
}

// --- Sesi Inspeksi Mobile & Desktop ---

func (a *App) ConnectMobileTab(serial string, tab adb.BrowserTab) error {
	target := protocol.TargetInfo{
		ID:           tab.ID,
		Title:        tab.Title,
		URL:          tab.URL,
		Browser:      tab.Browser,
		Engine:       tab.Engine,
		IsBeta:       tab.IsBeta,
		WebSocketURL: tab.WebSocketURL,
	}

	if tab.Engine == "gecko" && tab.SocketName != "" {
		port, err := a.adbClient.ForwardAbstractSocket(serial, tab.SocketName)
		if err != nil {
			return err
		}
		target.TCPAddr = fmt.Sprintf("127.0.0.1:%d", port)
	}

	return a.session.Connect(target, a.buildEventHandlers())
}

func (a *App) LaunchDesktopSession(browser desktop.BrowserInfo, startURL string) (protocol.TargetInfo, error) {
	target, err := a.launcher.Launch(browser, startURL)
	if err != nil {
		return protocol.TargetInfo{}, err
	}
	if err := a.session.Connect(target, a.buildEventHandlers()); err != nil {
		a.launcher.Stop()
		return protocol.TargetInfo{}, err
	}
	return target, nil
}

func (a *App) DisconnectSession() error {
	err := a.session.Disconnect()
	a.launcher.Stop()
	return err
}

func (a *App) SetNetworkCondition(profile string) error {
	return a.session.SetNetworkCondition(profile)
}

func (a *App) ClearSiteData() error {
	return a.session.ClearSiteData()
}

func (a *App) CaptureScreenshot() (string, error) {
	return a.session.CaptureScreenshot()
}

func (a *App) SaveScreenshot(base64PNG string) (string, error) {
	if base64PNG == "" {
		return "", fmt.Errorf("data screenshot kosong")
	}
	raw, err := base64.StdEncoding.DecodeString(base64PNG)
	if err != nil {
		return "", fmt.Errorf("gagal decode gambar PNG: %w", err)
	}

	cfg := a.cfgStore.GetConfig()
	defaultDir := cfg.DefaultScreenshotDir
	if defaultDir != "" {
		_ = os.MkdirAll(defaultDir, 0o755)
	}

	defaultName := fmt.Sprintf("tracesnap-%s.png", time.Now().Format("20060102-150405"))
	savePath, err := wailsRuntime.SaveFileDialog(a.ctx, wailsRuntime.SaveDialogOptions{
		Title:            "Simpan Screenshot TraceSnap",
		DefaultDirectory: defaultDir,
		DefaultFilename:  defaultName,
		Filters: []wailsRuntime.FileFilter{
			{DisplayName: "PNG Image (*.png)", Pattern: "*.png"},
		},
	})
	if err != nil || savePath == "" {
		return "", err
	}

	if err := os.WriteFile(savePath, raw, 0644); err != nil {
		return "", fmt.Errorf("gagal menyimpan file: %w", err)
	}
	return savePath, nil
}

func (a *App) CopyScreenshotToClipboard(base64PNG string) error {
	if base64PNG == "" {
		return fmt.Errorf("data screenshot kosong")
	}
	raw, err := base64.StdEncoding.DecodeString(base64PNG)
	if err != nil {
		return fmt.Errorf("gagal decode gambar PNG: %w", err)
	}

	switch runtime.GOOS {
	case "linux":
		return sysbin.CopyPNGToClipboardNative(raw)
	case "darwin":
		tmpFile, err := os.CreateTemp("", "tracesnap-clip-*.png")
		if err != nil {
			return err
		}
		defer os.Remove(tmpFile.Name())
		_, _ = tmpFile.Write(raw)
		_ = tmpFile.Close()
		script := fmt.Sprintf(`set the clipboard to (read (POSIX file "%s") as «class PNGf»)`, tmpFile.Name())
		return exec.Command("osascript", "-e", script).Run()
	case "windows":
		tmpFile, err := os.CreateTemp("", "tracesnap-clip-*.png")
		if err != nil {
			return err
		}
		defer os.Remove(tmpFile.Name())
		_, _ = tmpFile.Write(raw)
		_ = tmpFile.Close()
		psCmd := fmt.Sprintf(`Add-Type -AssemblyName System.Windows.Forms; [System.Windows.Forms.Clipboard]::SetImage([System.Drawing.Image]::FromFile('%s'))`, strings.ReplaceAll(tmpFile.Name(), `'`, `''`))
		return exec.Command("powershell", "-NoProfile", "-Command", psCmd).Run()
	default:
		return fmt.Errorf("OS %s belum didukung untuk clipboard gambar", runtime.GOOS)
	}
}

func (a *App) ReplayFailedRequest(req protocol.ReplayRequest) protocol.ReplayResponse {
	if strings.EqualFold(req.Mode, "browser") {
		resp, err := a.session.ReplayInBrowser(req)
		if err != nil {
			return protocol.ReplayResponse{ModeUsed: "browser", Error: err.Error()}
		}
		return resp
	}
	return protocol.ExecuteReplayBackend(req)
}

func (a *App) StartDOMPicker() error {
	return a.session.StartElementPicker(func(state protocol.DOMElementState, err error) {
		if err != nil {
			wailsRuntime.EventsEmit(a.ctx, "dom:picker_error", err.Error())
			return
		}
		wailsRuntime.EventsEmit(a.ctx, "dom:element_picked", state)
	})
}

func (a *App) CancelDOMPicker() error {
	return a.session.CancelElementPicker()
}

func (a *App) UpdateDOMAttribute(key, value string) (protocol.DOMElementState, error) {
	return a.session.UpdateElementAttribute(key, value)
}

func (a *App) RemoveDOMAttribute(key string) (protocol.DOMElementState, error) {
	return a.session.RemoveElementAttribute(key)
}

func (a *App) UpdateDOMText(text string) (protocol.DOMElementState, error) {
	return a.session.UpdateElementText(text)
}

func (a *App) UpdateDOMHTML(html string) (protocol.DOMElementState, error) {
	return a.session.UpdateElementHTML(html)
}

func (a *App) ResetDOMElement() (protocol.DOMElementState, error) {
	return a.session.ResetElement()
}

func (a *App) GetDOMDiff() (protocol.DOMPatch, error) {
	return a.session.GetDOMDiff()
}

// --- Konfigurasi, Mode Portable & Komunitas ---

func (a *App) GetAppConfig() config.AppConfig {
	return a.cfgStore.GetConfig()
}

func (a *App) GetConfigStoreInfo() config.StoreInfo {
	return a.cfgStore.GetInfo()
}

func (a *App) SaveAppConfig(cfg config.AppConfig) (config.AppConfig, error) {
	return a.cfgStore.UpdateConfig(cfg)
}

func (a *App) EnablePortableMode() (config.StoreInfo, error) {
	return a.cfgStore.EnablePortableMode()
}

func (a *App) DisablePortableMode() (config.StoreInfo, error) {
	return a.cfgStore.DisablePortableMode()
}

func (a *App) MarkWhatsNewSeen() error {
	return a.cfgStore.MarkWhatsNewSeen()
}

func (a *App) ToggleRoadmapVote(featureID string) ([]string, error) {
	return a.cfgStore.ToggleFeatureVote(featureID)
}

func (a *App) ChooseDirectoryDialog(title string) (string, error) {
	return wailsRuntime.OpenDirectoryDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: title,
	})
}

func (a *App) ChooseExecutableDialog() (string, error) {
	return wailsRuntime.OpenFileDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: "Pilih Binary / Executable Browser",
	})
}

func (a *App) ExportTelemetryLogs(jsonContent string) (string, error) {
	cfg := a.cfgStore.GetConfig()
	defaultDir := cfg.DefaultLogDir
	if defaultDir != "" {
		_ = os.MkdirAll(defaultDir, 0o755)
	}
	dest, err := wailsRuntime.SaveFileDialog(a.ctx, wailsRuntime.SaveDialogOptions{
		Title:            "Export Telemetry Logs",
		DefaultDirectory: defaultDir,
		DefaultFilename:  fmt.Sprintf("tracesnap-logs-%s.json", time.Now().Format("20060102-150405")),
		Filters: []wailsRuntime.FileFilter{
			{DisplayName: "JSON Log (*.json)", Pattern: "*.json"},
		},
	})
	if err != nil || dest == "" {
		return "", err
	}
	if err := os.WriteFile(dest, []byte(jsonContent), 0o644); err != nil {
		return "", err
	}
	return dest, nil
}

func (a *App) FetchGitHubRoadmap(repo string) ([]community.RoadmapItem, error) {
	return community.FetchGitHubRoadmap(repo)
}
