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
	"sync"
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
	ctx        context.Context
	watchStop  context.CancelFunc
	adbClient  *adb.Client
	forwarder  *adb.Forwarder
	wireless   *adb.WirelessManager
	launcher   *desktop.Launcher
	scrcpy     *media.ScrcpyManager
	session    *protocol.SessionManager
	recorder   *media.RecorderManager
	cfgStore   *config.Store

	renderMu     sync.Mutex
	renderCancel context.CancelFunc
	recoverMu    sync.Mutex
	recoverBusy  map[string]bool
}

func NewApp() *App {
	cfgStore, _ := config.NewStore()
	binDir := ""
	if cfgStore != nil {
		binDir = sysbin.ManagedBinDir(cfgStore.GetInfo().DataDir)
	} else {
		binDir = sysbin.ManagedBinDir("")
	}
	env := sysbin.CheckEnvironmentIn(binDir)
	adbCli := adb.NewClient(env.ADB.Path)

	sm := protocol.NewSessionManager()
	sm.RegisterEngine("chromium", cdp.NewAdapter)
	sm.RegisterEngine("gecko", firefox.NewAdapter)
	rec := media.NewRecorderManager(env.FFmpeg.Path, env.Scrcpy.Path, env.ADB.Path)
	rec.SetScreencastSource(sm)

	fwd := adb.NewForwarder(adbCli)
	if cfgStore != nil {
		fwd.SetProxyStateCallback(func(serial string, port int) {
			cfgStore.SetManagedMobileProxy(serial, port)
		})
	}

	app := &App{
		adbClient:   adbCli,
		forwarder:   fwd,
		wireless:    adb.NewWirelessManager(env.ADB.Path),
		launcher:    desktop.NewLauncher(),
		scrcpy:      media.NewScrcpyManager(env.Scrcpy.Path, env.ADB.Path),
		session:     sm,
		recorder:    rec,
		cfgStore:    cfgStore,
		recoverBusy: make(map[string]bool),
	}
	rec.SetUnexpectedStopHandler(func(reason string) {
		if app.ctx != nil {
			wailsRuntime.EventsEmit(app.ctx, "recording:stopped", reason)
		}
	})
	return app
}

func (a *App) managedBinDir() string {
	if a.cfgStore != nil {
		return sysbin.ManagedBinDir(a.cfgStore.GetInfo().DataDir)
	}
	return sysbin.ManagedBinDir("")
}

func (a *App) applyEnvironmentPaths(env sysbin.EnvironmentStatus) {
	if env.ADB.Available {
		a.adbClient.SetADBPath(env.ADB.Path)
		a.wireless.SetADBPath(env.ADB.Path)
		a.scrcpy.SetADBPath(env.ADB.Path)
	}
	if env.Scrcpy.Available {
		a.scrcpy.SetScrcpyPath(env.Scrcpy.Path)
	}
	a.recorder.UpdatePaths(env.FFmpeg.Path, env.Scrcpy.Path, env.ADB.Path)
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	watchCtx, cancel := context.WithCancel(ctx)
	a.watchStop = cancel
	go a.adbClient.WatchDevices(watchCtx, func() {
		if a.ctx != nil {
			wailsRuntime.EventsEmit(a.ctx, "adb:devices_changed")
		}
	})
}

func (a *App) shutdown(ctx context.Context) {
	if a.watchStop != nil {
		a.watchStop()
	}
	_ = a.session.Disconnect()
	if a.forwarder != nil {
		a.forwarder.StopAll()
	}
	a.launcher.Stop()
	a.scrcpy.StopAll()
	a.wireless.StopPairing()
	a.CancelEditedRender()
	if a.recorder != nil {
		_, _ = a.recorder.StopRecording()
		a.recorder.ClosePreviewServer()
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
	env := sysbin.CheckEnvironmentIn(a.managedBinDir())
	a.applyEnvironmentPaths(env)
	return env
}

func (a *App) EnsureSystemBinaries() (sysbin.EnvironmentStatus, error) {
	env, err := sysbin.EnsureBinaries(a.ctx, a.managedBinDir(), func(p sysbin.DownloadProgress) {
		if a.ctx != nil {
			wailsRuntime.EventsEmit(a.ctx, "sysbin:progress", p)
		}
	})
	a.applyEnvironmentPaths(env)
	return env, err
}

func (a *App) GetDesktopBrowsers() []desktop.BrowserInfo {
	detected := desktop.DetectInstalledBrowsers()
	cfg := a.cfgStore.GetConfig()
	for _, cb := range cfg.CustomBrowsers {
		if strings.TrimSpace(cb.Path) == "" {
			continue
		}
		eng := strings.ToLower(strings.TrimSpace(cb.Engine))
		if eng != "gecko" {
			eng = "chromium"
		}
		detected = append(detected, desktop.BrowserInfo{
			ID:     cb.ID,
			Name:   cb.Name,
			Engine: eng,
			Path:   cb.Path,
			IsBeta: eng == "gecko",
		})
	}
	return detected
}

func (a *App) GetMobileDevices() ([]adb.MobileDevice, error) {
	devs, err := a.adbClient.ListDevices()
	if err == nil && len(devs) > 0 {
		a.recoverStaleProxiesForDevices(devs)
	}
	return devs, err
}

func (a *App) recoverStaleProxiesForDevices(devs []adb.MobileDevice) {
	if a.cfgStore == nil || a.forwarder == nil {
		return
	}
	managed := a.cfgStore.GetManagedMobileProxies()
	if len(managed) == 0 {
		return
	}
	for _, dev := range devs {
		if dev.State != "device" {
			continue
		}
		port, ok := managed[dev.Serial]
		if !ok || port <= 0 {
			continue
		}
		a.recoverMu.Lock()
		if a.recoverBusy[dev.Serial] {
			a.recoverMu.Unlock()
			continue
		}
		a.recoverBusy[dev.Serial] = true
		a.recoverMu.Unlock()

		go func(serial string, p int) {
			defer func() {
				a.recoverMu.Lock()
				delete(a.recoverBusy, serial)
				a.recoverMu.Unlock()
			}()
			if a.forwarder.RecoverStaleProxy(serial, p) {
				a.cfgStore.SetManagedMobileProxy(serial, 0)
			}
		}(dev.Serial, port)
	}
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

func (a *App) PushLocalCACert(serial, targetURL string) (string, error) {
	info, remotePath, err := a.forwarder.PushLocalCACert(serial, targetURL)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s (%s)", remotePath, info.Subject), nil
}

func (a *App) ClearDeviceProxy(serial string) error {
	return a.forwarder.ClearDeviceProxy(serial)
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
	origSerial := opts.Serial
	if opts.Serial != "" {
		if activeSerial, err := a.adbClient.EnsureConnected(opts.Serial); err == nil && activeSerial != "" {
			opts.Serial = activeSerial
		}
	}
	return a.scrcpy.StartShowcase(opts, func(closedSerial string) {
		wailsRuntime.EventsEmit(a.ctx, "showcase:closed", closedSerial)
		if origSerial != "" && origSerial != closedSerial {
			wailsRuntime.EventsEmit(a.ctx, "showcase:closed", origSerial)
		}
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
	if media.RecordingMode(mode) == media.RecordMobile && mobileSerial != "" {
		activeSerial, err := a.adbClient.EnsureConnected(mobileSerial)
		if err != nil {
			return media.RecordingStatus{}, err
		}
		mobileSerial = activeSerial
	}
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

// --- In-App Video Editor ---

func (a *App) GetVideoFilmstrip(videoPath string, durationSec float64, count int) ([]string, error) {
	return a.recorder.ExtractFilmstrip(videoPath, durationSec, count)
}

// RenderEditedRecording merender EDL dari timeline editor dan mengembalikan path MP4 hasil (atau path
// asli bila tidak ada perubahan). Progress dikirim via event "editor:render_progress".
func (a *App) RenderEditedRecording(srcPath string, edl media.EditDecisionList) (string, error) {
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	a.renderMu.Lock()
	if a.renderCancel != nil {
		a.renderMu.Unlock()
		return "", fmt.Errorf("another export is already running")
	}
	ctx, cancel := context.WithCancel(parent)
	a.renderCancel = cancel
	a.renderMu.Unlock()

	defer func() {
		a.renderMu.Lock()
		a.renderCancel = nil
		a.renderMu.Unlock()
		cancel()
	}()

	return a.recorder.RenderEdit(ctx, srcPath, edl, func(p media.ExportProgress) {
		if a.ctx != nil {
			wailsRuntime.EventsEmit(a.ctx, "editor:render_progress", p)
		}
	})
}

func (a *App) CancelEditedRender() {
	a.renderMu.Lock()
	cancel := a.renderCancel
	a.renderMu.Unlock()
	if cancel != nil {
		cancel()
	}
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

	if tab.Engine == "gecko" {
		sockName := tab.SocketName
		if sockName == "" {
			sockName = "org.mozilla.firefox/firefox-debugger-socket"
		}
		activeSerial, err := a.adbClient.EnsureConnected(serial)
		if err != nil {
			return err
		}
		go a.adbClient.FocusBrowserOnDevice(activeSerial, sockName, "gecko")
		port, err := a.adbClient.ForwardAbstractSocket(activeSerial, sockName)
		if err != nil {
			return err
		}
		target.TCPAddr = fmt.Sprintf("127.0.0.1:%d", port)
	} else {
		// Pastikan port forward lokal untuk Chromium dibuat ulang jika sempat putus pada Wireless ADB
		wsURL, _, err := a.adbClient.ResolveChromiumTabWebSocket(serial, tab.SocketName, tab.ID, tab.URL)
		if err != nil {
			return err
		}
		target.WebSocketURL = wsURL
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

func (a *App) SetDesktopViewport(width int, height int, dpr float64, mobile bool) (protocol.ViewportMetrics, error) {
	meta, err := a.session.SetViewportOverride(width, height, dpr, mobile)
	if err == nil && a.ctx != nil {
		wailsRuntime.EventsEmit(a.ctx, "telemetry:metadata", meta)
	}
	return meta, err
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
		psExec := exec.Command("powershell", "-NoProfile", "-Command", psCmd)
		sysbin.HideConsoleWindow(psExec)
		return psExec.Run()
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

func (a *App) SelectDOMElementBySelector(selector string) (protocol.DOMElementState, error) {
	return a.session.SelectElementBySelector(selector)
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

func (a *App) CopyBugReportToClipboard(bundle media.BugReportBundle, includeImage bool) (string, error) {
	if strings.TrimSpace(bundle.AppVersion) == "" && a.cfgStore != nil {
		bundle.AppVersion = a.cfgStore.GetInfo().AppVersion
	}
	md := media.BuildBugReportMarkdown(bundle)
	imgB64 := strings.TrimPrefix(strings.TrimSpace(bundle.ScreenshotBase64), "data:image/png;base64,")

	if !includeImage || imgB64 == "" {
		if a.ctx != nil {
			_ = wailsRuntime.ClipboardSetText(a.ctx, md)
		}
		return md, nil
	}

	rawPNG, err := base64.StdEncoding.DecodeString(imgB64)
	if err != nil {
		return "", fmt.Errorf("failed to decode screenshot PNG: %w", err)
	}

	switch runtime.GOOS {
	case "linux":
		if err := sysbin.CopyPNGAndTextToClipboardNative(rawPNG, md); err != nil {
			if a.ctx != nil {
				_ = wailsRuntime.ClipboardSetText(a.ctx, md)
			}
			return md, err
		}
		return md, nil

	case "darwin":
		imgFile, err := os.CreateTemp("", "tracesnap-clip-*.png")
		if err != nil {
			return "", err
		}
		defer os.Remove(imgFile.Name())
		_, _ = imgFile.Write(rawPNG)
		_ = imgFile.Close()

		txtFile, err := os.CreateTemp("", "tracesnap-clip-*.txt")
		if err != nil {
			return "", err
		}
		defer os.Remove(txtFile.Name())
		_, _ = txtFile.WriteString(md)
		_ = txtFile.Close()

		script := fmt.Sprintf(
			`set the clipboard to {«class PNGf»:(read (POSIX file "%s") as «class PNGf»), Unicode text:(read (POSIX file "%s") as «class utf8»)}`,
			imgFile.Name(),
			txtFile.Name(),
		)
		if err := exec.Command("osascript", "-e", script).Run(); err != nil {
			if a.ctx != nil {
				_ = wailsRuntime.ClipboardSetText(a.ctx, md)
			}
			return md, err
		}
		return md, nil

	case "windows":
		imgFile, err := os.CreateTemp("", "tracesnap-clip-*.png")
		if err != nil {
			return "", err
		}
		defer os.Remove(imgFile.Name())
		_, _ = imgFile.Write(rawPNG)
		_ = imgFile.Close()

		txtFile, err := os.CreateTemp("", "tracesnap-clip-*.txt")
		if err != nil {
			return "", err
		}
		defer os.Remove(txtFile.Name())
		_, _ = txtFile.WriteString(md)
		_ = txtFile.Close()

		escImg := strings.ReplaceAll(imgFile.Name(), `'`, `''`)
		escTxt := strings.ReplaceAll(txtFile.Name(), `'`, `''`)
		psCmd := fmt.Sprintf(
			`Add-Type -AssemblyName System.Windows.Forms,System.Drawing; $d = New-Object System.Windows.Forms.DataObject; $img = [System.Drawing.Image]::FromFile('%s'); $d.SetImage($img); $txt = [System.IO.File]::ReadAllText('%s', [System.Text.Encoding]::UTF8); $d.SetText($txt); [System.Windows.Forms.Clipboard]::SetDataObject($d, $true); $img.Dispose()`,
			escImg,
			escTxt,
		)
		psExec := exec.Command("powershell", "-NoProfile", "-Command", psCmd)
		sysbin.HideConsoleWindow(psExec)
		if err := psExec.Run(); err != nil {
			if a.ctx != nil {
				_ = wailsRuntime.ClipboardSetText(a.ctx, md)
			}
			return md, err
		}
		return md, nil

	default:
		if a.ctx != nil {
			_ = wailsRuntime.ClipboardSetText(a.ctx, md)
		}
		return md, nil
	}
}

func (a *App) SaveBugReportBundle(bundle media.BugReportBundle) (string, error) {
	if strings.TrimSpace(bundle.AppVersion) == "" && a.cfgStore != nil {
		bundle.AppVersion = a.cfgStore.GetInfo().AppVersion
	}
	cfg := a.cfgStore.GetConfig()
	defaultDir := cfg.DefaultLogDir
	if defaultDir == "" {
		defaultDir = cfg.DefaultScreenshotDir
	}
	if defaultDir != "" {
		_ = os.MkdirAll(defaultDir, 0o755)
	}
	dest, err := wailsRuntime.SaveFileDialog(a.ctx, wailsRuntime.SaveDialogOptions{
		Title:            "Save TraceSnap Bug Report Bundle (.zip)",
		DefaultDirectory: defaultDir,
		DefaultFilename:  fmt.Sprintf("tracesnap-bug-report-%s.zip", time.Now().Format("20060102-150405")),
		Filters: []wailsRuntime.FileFilter{
			{DisplayName: "Bug Report Archive (*.zip)", Pattern: "*.zip"},
		},
	})
	if err != nil || dest == "" {
		return "", err
	}
	if err := media.WriteBugReportZip(dest, bundle); err != nil {
		return "", err
	}
	return dest, nil
}

func (a *App) FetchGitHubRoadmap(repo string) ([]community.RoadmapItem, error) {
	return community.FetchGitHubRoadmap(repo)
}
