package adb

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"
)

type TunnelInfo struct {
	ID         string `json:"id"`
	Serial     string `json:"serial"`
	TargetURL  string `json:"targetUrl"`
	MobileURL  string `json:"mobileUrl"`
	LocalPort  int    `json:"localPort"`
	TunnelType string `json:"tunnelType"` // "port" atau "domain"
}

type activeTunnel struct {
	info TunnelInfo
}

type Forwarder struct {
	client         forwardProxyBackend
	dial           dialFunc
	mu             sync.Mutex
	seq            int
	tunnels        map[string]*activeTunnel
	domainProxies  map[string]*sharedDomainProxy
	onProxyChanged func(serial string, port int)
}

func NewForwarder(client *Client) *Forwarder {
	return newForwarderWithBackend(client, nil)
}

func newForwarderWithBackend(backend forwardProxyBackend, dial dialFunc) *Forwarder {
	return &Forwarder{
		client:        backend,
		dial:          dial,
		tunnels:       make(map[string]*activeTunnel),
		domainProxies: make(map[string]*sharedDomainProxy),
	}
}

func (f *Forwarder) SetProxyStateCallback(cb func(serial string, port int)) {
	f.mu.Lock()
	f.onProxyChanged = cb
	f.mu.Unlock()
}

// ScanLocalDevPorts mendeteksi port dev server yang sedang aktif di laptop (IPv4 127.0.0.1 & IPv6 ::1 secara paralel)
func (f *Forwarder) ScanLocalDevPorts() []int {
	candidates := []int{8000, 5173, 3000, 8080, 4200, 8888, 9000}
	alive := make([]bool, len(candidates))
	var wg sync.WaitGroup

	for i, port := range candidates {
		wg.Add(1)
		go func(idx, p int) {
			defer wg.Done()
			for _, host := range []string{"127.0.0.1", "[::1]"} {
				conn, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", host, p), 120*time.Millisecond)
				if err == nil {
					_ = conn.Close()
					alive[idx] = true
					return
				}
			}
		}(i, port)
	}
	wg.Wait()

	active := make([]int, 0, len(candidates))
	for i, ok := range alive {
		if ok {
			active = append(active, candidates[i])
		}
	}
	return active
}

// ForwardPort meneruskan port lokal standar (misal localhost:8000) ke perangkat Android
func (f *Forwarder) ForwardPort(serial string, port int, targetBrowser string) (TunnelInfo, error) {
	activeSerial, err := f.client.EnsureConnected(serial)
	if err != nil {
		return TunnelInfo{}, err
	}
	if err := f.client.ReversePort(activeSerial, port, port); err != nil {
		return TunnelInfo{}, fmt.Errorf("gagal reverse port %d: %w", port, err)
	}

	mobileURL := fmt.Sprintf("http://localhost:%d", port)
	id := fmt.Sprintf("%s-port-%d", activeSerial, port)
	info := TunnelInfo{
		ID:         id,
		Serial:     activeSerial,
		TargetURL:  mobileURL,
		MobileURL:  mobileURL,
		LocalPort:  port,
		TunnelType: "port",
	}

	f.mu.Lock()
	f.tunnels[id] = &activeTunnel{info: info}
	f.mu.Unlock()

	f.openURLOnDevice(activeSerial, mobileURL, targetBrowser)
	return info, nil
}

// ForwardDomain membuat HTTP/CONNECT forward proxy lewat adb reverse + global http_proxy Android
// sehingga browser HP membuka domain kustom asli (Herd, Valet, Laragon, DDEV, Lando, LocalWP, dll.) secara langsung.
func (f *Forwarder) ForwardDomain(serial, rawTargetURL string, targetBrowser string) (TunnelInfo, error) {
	rawTargetURL = strings.TrimSpace(rawTargetURL)
	lowerRaw := strings.ToLower(rawTargetURL)
	hasScheme := strings.HasPrefix(lowerRaw, "http://") || strings.HasPrefix(lowerRaw, "https://")
	if !hasScheme {
		hostCand := strings.SplitN(rawTargetURL, "/", 2)[0]
		if portOf(hostCand) == "" && probeHTTPSReachable(hostCand, f.dial) {
			rawTargetURL = "https://" + rawTargetURL
		} else {
			rawTargetURL = "http://" + rawTargetURL
		}
	}

	parsed, err := url.Parse(rawTargetURL)
	if err != nil || parsed.Host == "" || parsed.Hostname() == "" {
		return TunnelInfo{}, fmt.Errorf("URL lokal tidak valid: %s", rawTargetURL)
	}

	activeSerial, err := f.client.EnsureConnected(serial)
	if err != nil {
		return TunnelInfo{}, err
	}

	f.mu.Lock()
	proxy := f.domainProxies[activeSerial]
	cb := f.onProxyChanged
	f.mu.Unlock()

	newlyCreated := false
	if proxy == nil {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return TunnelInfo{}, fmt.Errorf("gagal membuka port proxy lokal: %w", err)
		}
		localPort := listener.Addr().(*net.TCPAddr).Port
		proxy = newSharedDomainProxy(activeSerial, localPort, f.dial)

		go func() {
			_ = proxy.server.Serve(listener)
		}()

		if err := f.client.ReversePort(activeSerial, localPort, localPort); err != nil {
			_ = proxy.server.Close()
			proxy.transport.CloseIdleConnections()
			return TunnelInfo{}, fmt.Errorf("gagal adb reverse untuk domain bridge: %w", err)
		}

		proxyAddr := fmt.Sprintf("127.0.0.1:%d", localPort)
		if err := f.client.SetGlobalHTTPProxy(activeSerial, proxyAddr); err != nil {
			_ = proxy.server.Close()
			proxy.transport.CloseIdleConnections()
			f.client.RemoveReversePort(activeSerial, localPort)
			return TunnelInfo{}, err
		}

		newlyCreated = true
		f.mu.Lock()
		// Tangani race jika request paralel sudah membuat proxy di serial yang sama
		if existing := f.domainProxies[activeSerial]; existing != nil {
			f.mu.Unlock()
			_ = proxy.server.Close()
			proxy.transport.CloseIdleConnections()
			f.client.RemoveReversePort(activeSerial, localPort)
			proxy = existing
			newlyCreated = false
		} else {
			f.domainProxies[activeSerial] = proxy
			f.mu.Unlock()
		}
	}

	if newlyCreated {
		if cb != nil {
			cb(activeSerial, proxy.localPort)
		}
		// Beri jeda singkat agar ConnectivityService menyebarkan broadcast proxy ke browser sebelum URL dibuka
		time.Sleep(150 * time.Millisecond)
	}

	proxy.addBridgedHostname(parsed.Hostname())

	f.mu.Lock()
	f.seq++
	id := fmt.Sprintf("%s-domain-%d-%d", activeSerial, proxy.localPort, f.seq)
	proxy.refCount++
	info := TunnelInfo{
		ID:         id,
		Serial:     activeSerial,
		TargetURL:  rawTargetURL,
		MobileURL:  rawTargetURL,
		LocalPort:  proxy.localPort,
		TunnelType: "domain",
	}
	f.tunnels[id] = &activeTunnel{info: info}
	f.mu.Unlock()

	if strings.EqualFold(parsed.Scheme, "https") {
		go func(target string, p *sharedDomainProxy) {
			if caInfo, caErr := FindMatchingLocalCA(target, f.dial); caErr == nil && caInfo.Found {
				p.setCachedCA(caInfo.CertPEM, sanitizeCAFileName(caInfo.Subject))
			}
		}(rawTargetURL, proxy)
	}

	f.openURLOnDevice(activeSerial, rawTargetURL, targetBrowser)
	return info, nil
}

func (f *Forwarder) PushLocalCACert(serial, rawTargetURL string) (CACertInfo, string, error) {
	info, remotePath, err := PushCACertToDevice(f.client, serial, rawTargetURL, f.dial)
	if err != nil {
		return info, "", err
	}
	f.mu.Lock()
	if proxy := f.domainProxies[serial]; proxy != nil && len(info.CertPEM) > 0 {
		proxy.setCachedCA(info.CertPEM, sanitizeCAFileName(info.Subject))
	}
	f.mu.Unlock()
	return info, remotePath, nil
}

func (f *Forwarder) ListTunnels() []TunnelInfo {
	f.mu.Lock()
	defer f.mu.Unlock()

	list := make([]TunnelInfo, 0, len(f.tunnels))
	for _, t := range f.tunnels {
		list = append(list, t.info)
	}
	return list
}

func (f *Forwarder) StopTunnel(id string) error {
	f.mu.Lock()
	t, ok := f.tunnels[id]
	if !ok {
		f.mu.Unlock()
		return nil
	}
	delete(f.tunnels, id)

	var proxyToClose *sharedDomainProxy
	cb := f.onProxyChanged
	if t.info.TunnelType == "domain" {
		if proxy := f.domainProxies[t.info.Serial]; proxy != nil {
			proxy.refCount--
			if proxy.refCount <= 0 {
				delete(f.domainProxies, t.info.Serial)
				proxyToClose = proxy
			}
		}
	}
	f.mu.Unlock()

	if t.info.TunnelType == "port" {
		f.client.RemoveReversePort(t.info.Serial, t.info.LocalPort)
		return nil
	}

	if proxyToClose != nil {
		var clearErr error
		clearErr = f.client.ClearGlobalHTTPProxy(t.info.Serial)
		if cb != nil {
			cb(t.info.Serial, 0)
		}
		if proxyToClose.server != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = proxyToClose.server.Shutdown(ctx)
			cancel()
		}
		if proxyToClose.transport != nil {
			proxyToClose.transport.CloseIdleConnections()
		}
		f.client.RemoveReversePort(t.info.Serial, proxyToClose.localPort)
		return clearErr
	}
	return nil
}

// ClearDeviceProxy menghentikan semua domain tunnel di perangkat dan mereset setting global http_proxy
func (f *Forwarder) ClearDeviceProxy(serial string) error {
	f.mu.Lock()
	var domainIDs []string
	for id, t := range f.tunnels {
		if t.info.TunnelType == "domain" && (serial == "" || t.info.Serial == serial) {
			domainIDs = append(domainIDs, id)
		}
	}
	cb := f.onProxyChanged
	f.mu.Unlock()

	for _, id := range domainIDs {
		_ = f.StopTunnel(id)
	}

	activeSerial, err := f.client.EnsureConnected(serial)
	if err != nil {
		return err
	}
	if err := f.client.ClearGlobalHTTPProxy(activeSerial); err != nil {
		return err
	}
	if cb != nil {
		cb(activeSerial, 0)
	}
	return nil
}

// RecoverStaleProxy membersihkan global http_proxy sisa sesi sebelumnya jika port cocok dan tidak ada domain tunnel aktif
func (f *Forwarder) RecoverStaleProxy(serial string, recordedPort int) bool {
	if recordedPort <= 0 {
		return false
	}
	f.mu.Lock()
	_, active := f.domainProxies[serial]
	f.mu.Unlock()
	if active {
		return false
	}

	cur, err := f.client.GetGlobalHTTPProxy(serial)
	if err != nil {
		return false
	}
	expected := fmt.Sprintf("127.0.0.1:%d", recordedPort)
	if cur == expected {
		_ = f.client.ClearGlobalHTTPProxy(serial)
		f.client.RemoveReversePort(serial, recordedPort)
	}
	return true
}

func (f *Forwarder) StopAll() {
	f.mu.Lock()
	ids := make([]string, 0, len(f.tunnels))
	for id := range f.tunnels {
		ids = append(ids, id)
	}
	f.mu.Unlock()

	for _, id := range ids {
		_ = f.StopTunnel(id)
	}
}

func (f *Forwarder) openURLOnDevice(serial, targetURL, targetBrowser string) {
	if targetBrowser == "" || targetBrowser == "none" {
		return
	}

	var cmd string
	switch targetBrowser {
	case "chrome":
		cmd = fmt.Sprintf("am start -a android.intent.action.VIEW -p com.android.chrome -d %q", targetURL)
	case "firefox":
		cmd = fmt.Sprintf("am start -a android.intent.action.VIEW -p org.mozilla.firefox -d %q", targetURL)
	default:
		cmd = fmt.Sprintf("am start -a android.intent.action.VIEW -d %q", targetURL)
	}

	out, err := f.client.Shell(serial, cmd)
	// Fallback ke browser default jika package spesifik tidak terpasang di HP
	if err != nil || strings.Contains(out, "Error:") {
		_, _ = f.client.Shell(serial, fmt.Sprintf("am start -a android.intent.action.VIEW -d %q", targetURL))
	}
}
