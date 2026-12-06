package adb

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

type BrowserTab struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	URL          string `json:"url"`
	Browser      string `json:"browser"`
	Engine       string `json:"engine"` // "chromium" atau "gecko"
	IsBeta       bool   `json:"isBeta"`
	WebSocketURL string `json:"webSocketUrl"`
	SocketName   string `json:"socketName"`
}

type MobileDevice struct {
	Serial         string       `json:"serial"`
	State          string       `json:"state"`
	Model          string       `json:"model"`
	AndroidVersion string       `json:"androidVersion"`
	Tabs           []BrowserTab `json:"tabs"`
}

func extractMDNSHardwareSerial(transportID string) string {
	// Format instance Android Wireless ADB: adb-<ro.serialno>-<6chars>._adb-tls-connect._tcp
	if strings.HasPrefix(transportID, "adb-") && strings.Contains(transportID, "._adb-tls-connect._tcp") {
		trimmed := strings.TrimPrefix(transportID, "adb-")
		if idx := strings.Index(trimmed, "._adb-tls-connect._tcp"); idx > 0 {
			trimmed = trimmed[:idx]
		}
		if dashIdx := strings.LastIndex(trimmed, "-"); dashIdx > 0 {
			return trimmed[:dashIdx]
		}
	}
	return transportID
}

func hasOfflineWirelessTransport(raw string) bool {
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[1] == "offline" {
			if strings.Contains(fields[0], "_adb-tls-connect._tcp") || strings.Contains(fields[0], ":") {
				return true
			}
		}
	}
	return false
}

func (c *Client) ListDevices() ([]MobileDevice, error) {
	raw, err := c.HostCommand("host:devices-l")
	if err != nil {
		if strings.Contains(err.Error(), "adb binary not found") {
			return []MobileDevice{}, nil
		}
		return nil, err
	}

	// Pulihkan otomatis transport Wireless ADB yang masih berstatus "offline" akibat transisi TLS handshake
	if hasOfflineWirelessTransport(raw) {
		_, _ = c.HostCommand("host:reconnect-offline")
		time.Sleep(400 * time.Millisecond)
		if refreshed, retryErr := c.HostCommand("host:devices-l"); retryErr == nil {
			raw = refreshed
		}
	}

	devices := make([]MobileDevice, 0)
	seenTransport := make(map[string]bool)
	hardwareIndex := make(map[string]int) // key: ro.serialno -> index di slice devices

	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}

		transportID := fields[0]
		state := fields[1]

		// 1. Cegah baris transport yang persis sama diproses dua kali
		if seenTransport[transportID] {
			continue
		}
		seenTransport[transportID] = true

		dev := MobileDevice{
			Serial: transportID,
			State:  state,
			Tabs:   make([]BrowserTab, 0),
		}

		hwSerial := extractMDNSHardwareSerial(transportID)
		if dev.State == "device" {
			// Ambil seluruh properti perangkat dalam 1 koneksi shell untuk memangkas latensi ADB 3x lipat
			if propOut, pErr := c.shellDirect(dev.Serial, `getprop ro.serialno; echo "__TS__"; getprop ro.product.model; echo "__TS__"; getprop ro.build.version.release`); pErr == nil {
				parts := strings.Split(propOut, "__TS__")
				if len(parts) >= 1 {
					if s := strings.TrimSpace(parts[0]); s != "" {
						hwSerial = s
					}
				}
				if len(parts) >= 2 {
					dev.Model = strings.TrimSpace(parts[1])
				}
				if len(parts) >= 3 {
					dev.AndroidVersion = strings.TrimSpace(parts[2])
				}
			}
			dev.Tabs = c.discoverTabs(dev.Serial)
		}

		// 2. Cegah perangkat fisik yang sama muncul ganda (misal USB + Wi-Fi aktif bersamaan)
		if idx, exists := hardwareIndex[hwSerial]; exists {
			existing := devices[idx]
			isNewUSB := !strings.Contains(dev.Serial, ":") && !strings.HasPrefix(dev.Serial, "adb-")
			isExistingUSB := !strings.Contains(existing.Serial, ":") && !strings.HasPrefix(existing.Serial, "adb-")

			// Timpa entri lama jika yang baru sudah berstatus "device" (dan prioritas USB)
			if dev.State == "device" && (existing.State != "device" || (isNewUSB && !isExistingUSB)) {
				devices[idx] = dev
			}
			continue
		}

		hardwareIndex[hwSerial] = len(devices)
		devices = append(devices, dev)
	}

	return devices, nil
}

func (c *Client) discoverTabs(serial string) []BrowserTab {
	tabs := make([]BrowserTab, 0)
	seenSockets := make(map[string]bool)

	// 1. Direct Abstract Socket Probing (kompatibel penuh dengan Android 10-14)
	chromiumSockets := []string{
		"chrome_devtools_remote",
		"chromium_devtools_remote",
		"msedge_devtools_remote",
		"brave_devtools_remote",
		"opera_devtools_remote",
		"sbrowser_devtools_remote",
	}
	for _, sock := range chromiumSockets {
		if found := c.fetchChromiumTabs(serial, sock); len(found) > 0 {
			seenSockets[sock] = true
			tabs = append(tabs, found...)
		}
	}

	firefoxSockets := []string{
		"org.mozilla.firefox/firefox-debugger-socket",
		"org.mozilla.fenix/firefox-debugger-socket",
		"org.mozilla.firefox_beta/firefox-debugger-socket",
		"org.mozilla.fennec_aurora/firefox-debugger-socket",
	}
	for _, sock := range firefoxSockets {
		if c.isAbstractSocketActive(serial, sock) {
			seenSockets[sock] = true
			tabs = append(tabs, BrowserTab{
				ID:         sock,
				Title:      "Firefox Active Session",
				URL:        "about:remote-debugging",
				Browser:    "Firefox Android",
				Engine:     "gecko",
				IsBeta:     true,
				SocketName: sock,
			})
		}
	}

	// 2. Fallback /proc/net/unix untuk WebView atau Android versi lama
	if unixOut, err := c.Shell(serial, "cat /proc/net/unix 2>/dev/null"); err == nil {
		for _, line := range strings.Split(unixOut, "\n") {
			idx := strings.Index(line, "@")
			if idx == -1 {
				continue
			}
			sock := strings.TrimSpace(line[idx+1:])
			if seenSockets[sock] {
				continue
			}
			if strings.HasSuffix(sock, "_devtools_remote") {
				seenSockets[sock] = true
				tabs = append(tabs, c.fetchChromiumTabs(serial, sock)...)
			}
		}
	}

	return tabs
}

func (c *Client) isAbstractSocketActive(serial, socketName string) bool {
	localPort, err := c.ForwardAbstractSocket(serial, socketName)
	if err != nil || localPort == 0 {
		return false
	}

	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", localPort), 300*time.Millisecond)
	if err != nil {
		_, _ = c.HostCommand(fmt.Sprintf("host-serial:%s:killforward:tcp:%d", serial, localPort))
		return false
	}
	defer conn.Close()

	_ = conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	buf := make([]byte, 1)
	n, err := conn.Read(buf)
	if err != nil || n == 0 {
		_, _ = c.HostCommand(fmt.Sprintf("host-serial:%s:killforward:tcp:%d", serial, localPort))
		return false
	}
	return true
}

func (c *Client) fetchChromiumTabs(serial, socketName string) []BrowserTab {
	localPort, err := c.ForwardAbstractSocket(serial, socketName)
	if err != nil {
		return nil
	}

	httpClient := &http.Client{Timeout: 800 * time.Millisecond}
	resp, err := httpClient.Get(fmt.Sprintf("http://127.0.0.1:%d/json", localPort))
	if err != nil {
		_, _ = c.HostCommand(fmt.Sprintf("host-serial:%s:killforward:tcp:%d", serial, localPort))
		return nil
	}
	defer resp.Body.Close()

	var rawTargets []struct {
		ID                   string `json:"id"`
		Type                 string `json:"type"`
		Title                string `json:"title"`
		URL                  string `json:"url"`
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rawTargets); err != nil {
		return nil
	}

	browserLabel := "Chrome Mobile"
	switch {
	case strings.Contains(socketName, "sbrowser"):
		browserLabel = "Samsung Internet"
	case strings.Contains(socketName, "edge"):
		browserLabel = "Edge Mobile"
	case strings.Contains(socketName, "brave"):
		browserLabel = "Brave Mobile"
	case strings.Contains(socketName, "opera"):
		browserLabel = "Opera Mobile"
	}

	tabs := make([]BrowserTab, 0)
	for _, t := range rawTargets {
		if t.Type != "page" {
			continue
		}
		tabs = append(tabs, BrowserTab{
			ID:           t.ID,
			Title:        t.Title,
			URL:          t.URL,
			Browser:      browserLabel,
			Engine:       "chromium",
			IsBeta:       false,
			WebSocketURL: fmt.Sprintf("ws://127.0.0.1:%d/devtools/page/%s", localPort, t.ID),
			SocketName:   socketName,
		})
	}
	return tabs
}
