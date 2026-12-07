package adb

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"tracesnap/internal/sysbin"
)

type Client struct {
	mu      sync.RWMutex
	addr    string
	adbPath string
}

func NewClient(adbPath string) *Client {
	if adbPath == "" {
		adbPath = "adb"
	}
	return &Client{
		addr:    "127.0.0.1:5037",
		adbPath: adbPath,
	}
}

func (c *Client) SetADBPath(adbPath string) {
	if strings.TrimSpace(adbPath) == "" {
		return
	}
	c.mu.Lock()
	c.adbPath = adbPath
	c.mu.Unlock()
}

func (c *Client) getADBPath() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.adbPath
}

func (c *Client) dial() (net.Conn, error) {
	conn, err := net.DialTimeout("tcp", c.addr, 1500*time.Millisecond)
	if err == nil {
		return conn, nil
	}

	adbBin := c.getADBPath()
	if _, lookErr := exec.LookPath(adbBin); lookErr != nil {
		return nil, fmt.Errorf("adb binary not found: %w", lookErr)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	startCmd := exec.CommandContext(ctx, adbBin, "start-server")
	sysbin.HideConsoleWindow(startCmd)
	_ = startCmd.Run()
	return net.DialTimeout("tcp", c.addr, 2*time.Second)
}

func sendPacket(conn net.Conn, payload string) error {
	packet := fmt.Sprintf("%04x%s", len(payload), payload)
	_, err := conn.Write([]byte(packet))
	return err
}

func expectOKAY(conn net.Conn) error {
	status := make([]byte, 4)
	if _, err := io.ReadFull(conn, status); err != nil {
		return err
	}
	switch string(status) {
	case "OKAY":
		return nil
	case "FAIL":
		msg, err := readLengthPrefixed(conn)
		if err != nil {
			return fmt.Errorf("adb fail: %w", err)
		}
		return fmt.Errorf("adb error: %s", msg)
	default:
		return fmt.Errorf("unexpected adb status: %s", string(status))
	}
}

func readLengthPrefixed(r io.Reader) (string, error) {
	lenBuf := make([]byte, 4)
	if _, err := io.ReadFull(r, lenBuf); err != nil {
		return "", err
	}
	n, err := strconv.ParseInt(string(lenBuf), 16, 32)
	if err != nil {
		return "", err
	}
	if n == 0 {
		return "", nil
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return "", err
	}
	return string(buf), nil
}

func (c *Client) HostCommand(cmd string) (string, error) {
	conn, err := c.dial()
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	if err := sendPacket(conn, cmd); err != nil {
		return "", err
	}
	if err := expectOKAY(conn); err != nil {
		return "", err
	}
	return readLengthPrefixed(conn)
}

// WatchDevices menjaga 1 koneksi TCP persisten (host:track-devices) ke 127.0.0.1:5037
// untuk memantau perubahan status perangkat USB/Wi-Fi secara real-time tanpa polling.
func (c *Client) WatchDevices(ctx context.Context, onChange func()) {
	if onChange == nil {
		return
	}

	var debounceMu sync.Mutex
	var debounceTimer *time.Timer
	trigger := func() {
		debounceMu.Lock()
		if debounceTimer != nil {
			debounceTimer.Stop()
		}
		debounceTimer = time.AfterFunc(350*time.Millisecond, func() {
			if ctx.Err() == nil {
				onChange()
			}
		})
		debounceMu.Unlock()
	}

	sleepCtx := func(d time.Duration) bool {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			return true
		}
	}

	for ctx.Err() == nil {
		adbBin := c.getADBPath()
		if _, err := exec.LookPath(adbBin); err != nil {
			if !sleepCtx(4 * time.Second) {
				return
			}
			continue
		}

		conn, err := c.dial()
		if err != nil {
			if !sleepCtx(3 * time.Second) {
				return
			}
			continue
		}

		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		if err := sendPacket(conn, "host:track-devices"); err != nil {
			_ = conn.Close()
			if !sleepCtx(2 * time.Second) {
				return
			}
			continue
		}
		if err := expectOKAY(conn); err != nil {
			_ = conn.Close()
			if !sleepCtx(2 * time.Second) {
				return
			}
			continue
		}
		// Koneksi track-devices bersifat long-lived stream tanpa batas waktu baca
		_ = conn.SetDeadline(time.Time{})

		stopClose := make(chan struct{})
		go func(nc net.Conn, done <-chan struct{}) {
			select {
			case <-ctx.Done():
				_ = nc.Close()
			case <-done:
			}
		}(conn, stopClose)

		firstSnapshot := true
		var lastPayload string
		for {
			payload, readErr := readLengthPrefixed(conn)
			if readErr != nil {
				break
			}
			if firstSnapshot {
				firstSnapshot = false
				lastPayload = payload
				continue
			}
			if payload != lastPayload {
				lastPayload = payload
				trigger()
			}
		}

		close(stopClose)
		_ = conn.Close()
		if !sleepCtx(2 * time.Second) {
			return
		}
	}
}

func (c *Client) Shell(serial, command string) (string, error) {
	resolved, err := c.EnsureConnected(serial)
	if err == nil && resolved != "" {
		serial = resolved
	}
	return c.shellDirect(serial, command)
}

func (c *Client) shellDirect(serial, command string) (string, error) {
	conn, err := c.dial()
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(8 * time.Second))

	if err := sendPacket(conn, "host:transport:"+serial); err != nil {
		return "", err
	}
	if err := expectOKAY(conn); err != nil {
		return "", err
	}
	if err := sendPacket(conn, "shell:"+command); err != nil {
		return "", err
	}
	if err := expectOKAY(conn); err != nil {
		return "", err
	}
	out, err := io.ReadAll(conn)
	return string(out), err
}

func (c *Client) listForwardMap(serial string) map[string]int {
	out := make(map[string]int)
	existing, err := c.HostCommand(fmt.Sprintf("host-serial:%s:list-forward", serial))
	if err != nil {
		return out
	}
	for _, line := range strings.Split(existing, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 3 && strings.HasPrefix(fields[1], "tcp:") && strings.HasPrefix(fields[2], "localabstract:") {
			if port, err := strconv.Atoi(strings.TrimPrefix(fields[1], "tcp:")); err == nil && port > 0 {
				sock := strings.TrimPrefix(fields[2], "localabstract:")
				out[sock] = port
			}
		}
	}
	return out
}

func (c *Client) forwardAbstractSocketDirect(serial, abstractName string, existing map[string]int) (int, error) {
	if existing != nil {
		if port, ok := existing[abstractName]; ok && port > 0 {
			return port, nil
		}
	}

	conn, err := c.dial()
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	cmd := fmt.Sprintf("host-serial:%s:forward:tcp:0;localabstract:%s", serial, abstractName)
	if err := sendPacket(conn, cmd); err != nil {
		return 0, err
	}
	if err := expectOKAY(conn); err != nil {
		return 0, err
	}
	if err := expectOKAY(conn); err != nil {
		return 0, err
	}
	portStr, err := readLengthPrefixed(conn)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(portStr))
}

func (c *Client) ForwardAbstractSocket(serial, abstractName string) (int, error) {
	activeSerial, err := c.EnsureConnected(serial)
	if err != nil {
		return 0, err
	}
	return c.forwardAbstractSocketDirect(activeSerial, abstractName, c.listForwardMap(activeSerial))
}

func isSafeAndroidPackage(pkg string) bool {
	if len(pkg) < 3 || len(pkg) > 128 || !strings.Contains(pkg, ".") {
		return false
	}
	for _, r := range pkg {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_') {
			return false
		}
	}
	return true
}

func packagesForBrowserSocket(socketName, engine string) []string {
	sock := strings.TrimSpace(socketName)
	lower := strings.ToLower(sock)

	if engine == "gecko" || strings.Contains(lower, "firefox-debugger-socket") {
		var pkgs []string
		if idx := strings.Index(sock, "/"); idx > 0 {
			cand := sock[:idx]
			if isSafeAndroidPackage(cand) {
				pkgs = append(pkgs, cand)
			}
		}
		for _, def := range []string{"org.mozilla.firefox", "org.mozilla.fenix", "org.mozilla.firefox_beta"} {
			if len(pkgs) == 0 || pkgs[0] != def {
				pkgs = append(pkgs, def)
			}
		}
		return pkgs
	}

	switch {
	case strings.Contains(lower, "sbrowser"):
		return []string{"com.sec.android.app.sbrowser", "com.sec.android.app.sbrowser.beta"}
	case strings.Contains(lower, "brave"):
		return []string{"com.brave.browser", "com.brave.browser_beta", "com.brave.browser_nightly"}
	case strings.Contains(lower, "msedge") || strings.Contains(lower, "edge"):
		return []string{"com.microsoft.emmx", "com.microsoft.emmx.beta", "com.microsoft.emmx.dev", "com.microsoft.emmx.canary"}
	case strings.Contains(lower, "opera"):
		return []string{"com.opera.browser", "com.opera.browser.beta", "com.opera.mini.native"}
	case strings.HasPrefix(lower, "chromium"):
		return []string{"org.chromium.chrome"}
	case strings.HasPrefix(lower, "webview_devtools_remote_"):
		return nil
	default:
		return []string{"com.android.chrome", "com.chrome.beta", "com.chrome.dev", "com.chrome.canary"}
	}
}

// FocusBrowserOnDevice membangunkan layar ponsel dan membawa aplikasi browser ke foreground
// menggunakan intent MAIN/LAUNCHER (FLAG_ACTIVITY_NEW_TASK | FLAG_ACTIVITY_RESET_TASK_IF_NEEDED)
// tanpa membuat tab duplikat baru atau me-reload halaman.
func (c *Client) FocusBrowserOnDevice(serial, socketName, engine string) {
	pkgs := packagesForBrowserSocket(socketName, engine)

	if len(pkgs) == 0 && strings.HasPrefix(socketName, "webview_devtools_remote_") {
		pidStr := strings.TrimPrefix(socketName, "webview_devtools_remote_")
		if _, err := strconv.Atoi(pidStr); err == nil {
			if out, sErr := c.shellDirect(serial, fmt.Sprintf("tr '\\0' '\\n' < /proc/%s/cmdline 2>/dev/null | head -n 1", pidStr)); sErr == nil {
				cand := strings.TrimSpace(out)
				if idx := strings.Index(cand, ":"); idx > 0 {
					cand = cand[:idx]
				}
				if isSafeAndroidPackage(cand) {
					pkgs = []string{cand}
				}
			}
		}
	}

	if len(pkgs) == 0 {
		return
	}

	pkgList := strings.Join(pkgs, " ")
	script := fmt.Sprintf(
		`input keyevent 224 >/dev/null 2>&1; for p in %s; do comp=$(cmd package resolve-activity --brief -c android.intent.category.LAUNCHER "$p" 2>/dev/null | tail -n 1 | tr -d '\r'); case "$comp" in */*) am start -a android.intent.action.MAIN -c android.intent.category.LAUNCHER -f 0x10200000 -n "$comp" >/dev/null 2>&1 && break ;; esac; done`,
		pkgList,
	)

	conn, err := c.dial()
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2500 * time.Millisecond))

	if sendPacket(conn, "host:transport:"+serial) != nil || expectOKAY(conn) != nil {
		return
	}
	if sendPacket(conn, "shell:"+script) != nil || expectOKAY(conn) != nil {
		return
	}
	_, _ = io.ReadAll(conn)
}

func activateChromiumTargetHTTP(httpClient *http.Client, port int, targetID string) {
	if port <= 0 || strings.TrimSpace(targetID) == "" {
		return
	}
	resp, err := httpClient.Get(fmt.Sprintf("http://127.0.0.1:%d/json/activate/%s", port, targetID))
	if err == nil && resp != nil {
		_ = resp.Body.Close()
	}
}

// ResolveChromiumTabWebSocket memastikan port forward abstract socket ke browser mobile masih hidup,
// membawa aplikasi browser ke depan layar HP, mengaktifkan tab target, dan mengembalikan WebSocket URL.
func (c *Client) ResolveChromiumTabWebSocket(serial, socketName, tabID, tabURL string) (wsURL string, activeSerial string, err error) {
	activeSerial, err = c.EnsureConnected(serial)
	if err != nil {
		return "", "", err
	}
	if strings.TrimSpace(socketName) == "" {
		socketName = "chrome_devtools_remote"
	}

	// Bawa aplikasi browser mobile ke layar depan secara paralel agar perpindahan tab tetap instan
	go c.FocusBrowserOnDevice(activeSerial, socketName, "chromium")

	port, err := c.ForwardAbstractSocket(activeSerial, socketName)
	if err != nil {
		return "", activeSerial, err
	}

	// Cocokkan ulang ke /json; jika forward lama ternyata mati di sisi HP, buat ulang forward baru satu kali
	httpClient := &http.Client{Timeout: 1200 * time.Millisecond}
	resp, reqErr := httpClient.Get(fmt.Sprintf("http://127.0.0.1:%d/json", port))
	if reqErr != nil {
		_, _ = c.HostCommand(fmt.Sprintf("host-serial:%s:killforward:tcp:%d", activeSerial, port))
		if freshPort, fErr := c.ForwardAbstractSocket(activeSerial, socketName); fErr == nil && freshPort > 0 {
			port = freshPort
			resp, reqErr = httpClient.Get(fmt.Sprintf("http://127.0.0.1:%d/json", port))
		}
	}

	matchedID := tabID
	if reqErr == nil {
		var targets []struct {
			ID   string `json:"id"`
			Type string `json:"type"`
			URL  string `json:"url"`
		}
		decodeErr := json.NewDecoder(resp.Body).Decode(&targets)
		_ = resp.Body.Close()
		if decodeErr == nil {
			found := false
			for _, t := range targets {
				if t.Type == "page" && t.ID == tabID {
					matchedID = t.ID
					found = true
					break
				}
			}
			if !found && tabURL != "" {
				for _, t := range targets {
					if t.Type == "page" && t.URL == tabURL {
						matchedID = t.ID
						break
					}
				}
			}
		}
	}

	// Aktifkan tab spesifik di dalam Chrome/Chromium Mobile agar langsung tampil di layar HP
	activateChromiumTargetHTTP(httpClient, port, matchedID)

	return fmt.Sprintf("ws://127.0.0.1:%d/devtools/page/%s", port, matchedID), activeSerial, nil
}

func (c *Client) ReversePort(serial string, localPort, remotePort int) error {
	activeSerial, err := c.EnsureConnected(serial)
	if err != nil {
		return err
	}
	serial = activeSerial

	conn, err := c.dial()
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	if err := sendPacket(conn, "host:transport:"+serial); err != nil {
		return err
	}
	if err := expectOKAY(conn); err != nil {
		return err
	}
	cmd := fmt.Sprintf("reverse:forward:tcp:%d;tcp:%d", remotePort, localPort)
	if err := sendPacket(conn, cmd); err != nil {
		return err
	}
	if err := expectOKAY(conn); err != nil {
		return err
	}
	return expectOKAY(conn)
}

func (c *Client) RemoveReversePort(serial string, remotePort int) {
	activeSerial := c.resolveActiveSerial(serial)
	conn, err := c.dial()
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))

	if sendPacket(conn, "host:transport:"+activeSerial) != nil || expectOKAY(conn) != nil {
		return
	}
	_ = sendPacket(conn, fmt.Sprintf("reverse:killforward:tcp:%d", remotePort))
	_ = expectOKAY(conn)
}

func isWirelessSerial(serial string) bool {
	return strings.Contains(serial, "_adb-tls-connect._tcp") || strings.Contains(serial, ":")
}

func (c *Client) findOnlineTransport(serial string) (string, bool) {
	raw, err := c.HostCommand("host:devices")
	if err != nil {
		return "", false
	}

	targetHW := extractMDNSHardwareSerial(serial)
	var onlineIDs []string

	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[1] != "device" {
			continue
		}
		id := fields[0]
		if id == serial {
			return id, true
		}
		onlineIDs = append(onlineIDs, id)
	}

	if targetHW != "" && targetHW != serial {
		for _, id := range onlineIDs {
			if id == targetHW || extractMDNSHardwareSerial(id) == targetHW {
				return id, true
			}
		}
		for _, id := range onlineIDs {
			if hwOut, sErr := c.shellDirect(id, "getprop ro.serialno"); sErr == nil {
				if strings.TrimSpace(hwOut) == targetHW {
					return id, true
				}
			}
		}
	}

	if len(onlineIDs) == 1 && isWirelessSerial(serial) {
		return onlineIDs[0], true
	}

	return "", false
}

// EnsureConnected memastikan transport perangkat (khususnya Wireless ADB yang sering berganti port/suffix
// atau masuk mode hemat daya) dipulihkan otomatis sebelum menjalankan perintah forward/reverse/connect.
func (c *Client) EnsureConnected(serial string) (string, error) {
	if active, ok := c.findOnlineTransport(serial); ok {
		return active, nil
	}

	// Pulihkan transport offline & temukan ulang endpoint _adb-tls-connect._tcp via mDNS aktif
	_, _ = c.HostCommand("host:reconnect-offline")

	adbBin := c.getADBPath()
	runADB := func(timeout time.Duration, args ...string) {
		if _, err := exec.LookPath(adbBin); err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, adbBin, args...)
		sysbin.HideConsoleWindow(cmd)
		_ = cmd.Run()
	}

	runADB(2*time.Second, "reconnect", "offline")

	if isWirelessSerial(serial) {
		targetHW := extractMDNSHardwareSerial(serial)
		if targetHW == serial {
			targetHW = ""
		}
		if host, _, splitErr := net.SplitHostPort(serial); splitErr == nil && host != "" {
			// Coba konek ulang ke IP terakhir bila formatnya IP:Port
			runADB(2*time.Second, "connect", serial)
		}
		endpoints := DiscoverWirelessConnectEndpoints(750*time.Millisecond, targetHW)
		for _, ep := range endpoints {
			runADB(3*time.Second, "connect", ep)
		}
	}

	deadline := time.Now().Add(2200 * time.Millisecond)
	for time.Now().Before(deadline) {
		if active, ok := c.findOnlineTransport(serial); ok {
			return active, nil
		}
		_, _ = c.HostCommand("host:reconnect-offline")
		time.Sleep(250 * time.Millisecond)
	}

	return "", fmt.Errorf("perangkat '%s' terputus dari Wireless ADB (buka layar HP / periksa menu Wireless Debugging lalu coba lagi)", serial)
}

func (c *Client) resolveActiveSerial(serial string) string {
	if active, ok := c.findOnlineTransport(serial); ok {
		return active
	}
	return serial
}

// RestartServer menjalankan adb kill-server lalu adb start-server untuk memicu ulang dialog izin USB Debugging di ponsel
func (c *Client) RestartServer(ctx context.Context) error {
	adbBin := c.getADBPath()
	if adbBin == "" {
		return fmt.Errorf("binary adb tidak ditemukan")
	}

	killCmd := exec.CommandContext(ctx, adbBin, "kill-server")
	sysbin.HideConsoleWindow(killCmd)
	_ = killCmd.Run()

	time.Sleep(400 * time.Millisecond)

	startCmd := exec.CommandContext(ctx, adbBin, "start-server")
	sysbin.HideConsoleWindow(startCmd)
	if out, err := startCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("gagal menjalankan adb start-server: %v (%s)", err, strings.TrimSpace(string(out)))
	}

	return nil
}

// SetGlobalHTTPProxy mengarahkan global HTTP proxy Android ke endpoint lokal (mis. 127.0.0.1:8888) lewat adb shell
func (c *Client) SetGlobalHTTPProxy(serial, hostPort string) error {
	hostPort = strings.TrimSpace(hostPort)
	if hostPort == "" || strings.ContainsAny(hostPort, " \t\r\n;&|`$") {
		return fmt.Errorf("alamat proxy tidak valid: %q", hostPort)
	}
	out, err := c.Shell(serial, fmt.Sprintf("settings put global http_proxy %s", hostPort))
	if err != nil {
		return fmt.Errorf("gagal set global http_proxy di perangkat: %w", err)
	}
	trimmed := strings.TrimSpace(out)
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "securityexception") || strings.Contains(lower, "permission denial") || strings.Contains(lower, "exception") {
		return fmt.Errorf("perangkat menolak ubah global http_proxy (%s) — aktifkan 'USB debugging (Security settings)' di Developer Options bila memakai Xiaomi/MIUI/OEM tertentu", trimmed)
	}
	return nil
}

// ClearGlobalHTTPProxy menghapus konfigurasi global HTTP proxy di perangkat Android
func (c *Client) ClearGlobalHTTPProxy(serial string) error {
	cmd := "settings put global http_proxy :0; settings delete global http_proxy; settings delete global global_http_proxy_host; settings delete global global_http_proxy_port; settings delete global global_http_proxy_exclusion_list"
	out, err := c.Shell(serial, cmd)
	if err != nil {
		return fmt.Errorf("gagal reset global http_proxy: %w", err)
	}
	lower := strings.ToLower(strings.TrimSpace(out))
	if strings.Contains(lower, "securityexception") || strings.Contains(lower, "permission denial") {
		return fmt.Errorf("perangkat menolak reset global http_proxy (%s)", strings.TrimSpace(out))
	}
	return nil
}

// GetGlobalHTTPProxy membaca nilai setting global http_proxy perangkat saat ini
func (c *Client) GetGlobalHTTPProxy(serial string) (string, error) {
	out, err := c.Shell(serial, "settings get global http_proxy")
	if err != nil {
		return "", err
	}
	val := strings.TrimSpace(out)
	if val == "" || val == "null" || val == ":0" {
		return "", nil
	}
	return val, nil
}

// PushFile menyalin file lokal PC ke perangkat Android menggunakan adb push
func (c *Client) PushFile(serial, localPath, remotePath string) error {
	activeSerial, err := c.EnsureConnected(serial)
	if err != nil {
		return err
	}
	adbBin := c.getADBPath()
	if _, lookErr := exec.LookPath(adbBin); lookErr != nil {
		return fmt.Errorf("binary adb tidak ditemukan: %w", lookErr)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, adbBin, "-s", activeSerial, "push", localPath, remotePath)
	sysbin.HideConsoleWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("gagal adb push ke %s: %v (%s)", remotePath, err, strings.TrimSpace(string(out)))
	}
	return nil
}
