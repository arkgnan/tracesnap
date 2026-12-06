package adb

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

var tabProbeHTTPClient = &http.Client{
	Timeout: 750 * time.Millisecond,
	Transport: &http.Transport{
		DisableKeepAlives: true,
	},
}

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
			unixDump := ""
			// Ambil seluruh properti perangkat + daftar soket /proc/net/unix dalam 1 koneksi shell
			if propOut, pErr := c.shellDirect(dev.Serial, `getprop ro.serialno; echo "__TS__"; getprop ro.product.model; echo "__TS__"; getprop ro.build.version.release; echo "__TS__"; cat /proc/net/unix 2>/dev/null`); pErr == nil {
				parts := strings.SplitN(propOut, "__TS__", 4)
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
				if len(parts) >= 4 {
					unixDump = parts[3]
				}
			}
			dev.Tabs = c.discoverTabs(dev.Serial, unixDump)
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

func (c *Client) discoverTabs(serial, unixDump string) []BrowserTab {
	chromiumSockets := []string{
		"chrome_devtools_remote",
		"chromium_devtools_remote",
		"msedge_devtools_remote",
		"brave_devtools_remote",
		"opera_devtools_remote",
		"sbrowser_devtools_remote",
	}
	firefoxSockets := []string{
		"org.mozilla.firefox/firefox-debugger-socket",
		"org.mozilla.fenix/firefox-debugger-socket",
		"org.mozilla.firefox_beta/firefox-debugger-socket",
		"org.mozilla.fennec_aurora/firefox-debugger-socket",
	}

	// Jika /proc/net/unix dapat dibaca pada perangkat ini, hanya probe soket yang benar-benar aktif!
	activeUnixSockets := make(map[string]bool)
	for _, line := range strings.Split(unixDump, "\n") {
		if idx := strings.Index(line, "@"); idx != -1 {
			sock := strings.TrimSpace(line[idx+1:])
			if sock != "" {
				activeUnixSockets[sock] = true
			}
		}
	}

	var candChromium []string
	var candFirefox []string

	if len(activeUnixSockets) > 0 {
		seen := make(map[string]bool)
		for _, s := range chromiumSockets {
			if activeUnixSockets[s] {
				seen[s] = true
				candChromium = append(candChromium, s)
			}
		}
		for s := range activeUnixSockets {
			if !seen[s] && strings.HasSuffix(s, "_devtools_remote") {
				seen[s] = true
				candChromium = append(candChromium, s)
			}
		}
		sort.Strings(candChromium)
		for _, s := range firefoxSockets {
			if activeUnixSockets[s] {
				candFirefox = append(candFirefox, s)
			}
		}
	} else {
		// Android 11+ SELinux membatasi /proc/net/unix -> probe seluruh kandidat secara paralel
		candChromium = chromiumSockets
		candFirefox = firefoxSockets
	}

	existingForwards := c.listForwardMap(serial)

	type indexedGroup struct {
		order int
		tabs  []BrowserTab
	}
	var mu sync.Mutex
	var groups []indexedGroup
	var wg sync.WaitGroup

	for i, sock := range candChromium {
		wg.Add(1)
		go func(order int, s string) {
			defer wg.Done()
			if found := c.fetchChromiumTabsDirect(serial, s, existingForwards); len(found) > 0 {
				mu.Lock()
				groups = append(groups, indexedGroup{order: order, tabs: found})
				mu.Unlock()
			}
		}(i, sock)
	}

	baseFF := len(candChromium)
	for i, sock := range candFirefox {
		wg.Add(1)
		go func(order int, s string) {
			defer wg.Done()
			if c.isAbstractSocketActiveDirect(serial, s, existingForwards) {
				mu.Lock()
				groups = append(groups, indexedGroup{
					order: order,
					tabs: []BrowserTab{{
						ID:         s,
						Title:      "Firefox Active Session",
						URL:        "about:remote-debugging",
						Browser:    "Firefox Android",
						Engine:     "gecko",
						IsBeta:     true,
						SocketName: s,
					}},
				})
				mu.Unlock()
			}
		}(baseFF+i, sock)
	}

	wg.Wait()
	sort.Slice(groups, func(i, j int) bool { return groups[i].order < groups[j].order })

	tabs := make([]BrowserTab, 0)
	for _, g := range groups {
		tabs = append(tabs, g.tabs...)
	}
	return tabs
}

func (c *Client) isAbstractSocketActiveDirect(serial, socketName string, existing map[string]int) bool {
	localPort, err := c.forwardAbstractSocketDirect(serial, socketName, existing)
	if err != nil || localPort == 0 {
		return false
	}

	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", localPort), 250*time.Millisecond)
	if err != nil {
		_, _ = c.HostCommand(fmt.Sprintf("host-serial:%s:killforward:tcp:%d", serial, localPort))
		return false
	}
	defer conn.Close()

	_ = conn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
	buf := make([]byte, 1)
	n, err := conn.Read(buf)
	if err != nil || n == 0 {
		_, _ = c.HostCommand(fmt.Sprintf("host-serial:%s:killforward:tcp:%d", serial, localPort))
		return false
	}
	return true
}

func (c *Client) fetchChromiumTabsDirect(serial, socketName string, existing map[string]int) []BrowserTab {
	localPort, err := c.forwardAbstractSocketDirect(serial, socketName, existing)
	if err != nil {
		return nil
	}

	resp, err := tabProbeHTTPClient.Get(fmt.Sprintf("http://127.0.0.1:%d/json", localPort))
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
