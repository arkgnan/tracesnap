package adb

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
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
	info      TunnelInfo
	server    *http.Server
	transport *http.Transport
}

type Forwarder struct {
	client  *Client
	mu      sync.Mutex
	tunnels map[string]*activeTunnel
}

func NewForwarder(client *Client) *Forwarder {
	return &Forwarder{
		client:  client,
		tunnels: make(map[string]*activeTunnel),
	}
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

// ForwardDomain membuat reverse proxy lokal untuk virtual host (misal https://customerportal.test)
func (f *Forwarder) ForwardDomain(serial, rawTargetURL string, targetBrowser string) (TunnelInfo, error) {
	rawTargetURL = strings.TrimSpace(rawTargetURL)
	if !strings.HasPrefix(rawTargetURL, "http://") && !strings.HasPrefix(rawTargetURL, "https://") {
		rawTargetURL = "http://" + rawTargetURL
	}

	parsed, err := url.Parse(rawTargetURL)
	if err != nil || parsed.Host == "" {
		return TunnelInfo{}, fmt.Errorf("URL lokal tidak valid: %s", rawTargetURL)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return TunnelInfo{}, fmt.Errorf("gagal membuka port proxy lokal: %w", err)
	}
	localPort := listener.Addr().(*net.TCPAddr).Port
	mobileHost := fmt.Sprintf("localhost:%d", localPort)
	mobileURL := fmt.Sprintf("http://%s", mobileHost)

	transport := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}
	proxy := httputil.NewSingleHostReverseProxy(parsed)
	proxy.Transport = transport

	origDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		origDirector(req)
		req.Host = parsed.Host
		req.Header.Set("X-Forwarded-Host", mobileHost)
		req.Header.Set("X-Forwarded-Proto", "http")
	}

	proxy.ModifyResponse = func(resp *http.Response) error {
		// Tulis ulang redirect Location agar tetap mengarah ke localhost:<localPort> di HP
		if loc := resp.Header.Get("Location"); loc != "" {
			loc = strings.ReplaceAll(loc, "https://"+parsed.Host, mobileURL)
			loc = strings.ReplaceAll(loc, "http://"+parsed.Host, mobileURL)
			resp.Header.Set("Location", loc)
		}
		// Hapus atribut Domain & Secure serta ubah SameSite=None -> Lax agar sesi login tetap jalan di HTTP localhost
		if cookies := resp.Header.Values("Set-Cookie"); len(cookies) > 0 {
			resp.Header.Del("Set-Cookie")
			for _, c := range cookies {
				resp.Header.Add("Set-Cookie", sanitizeSetCookieForLocalhost(c))
			}
		}
		return nil
	}

	srv := &http.Server{Handler: proxy}
	go func() {
		_ = srv.Serve(listener)
	}()

	activeSerial, err := f.client.EnsureConnected(serial)
	if err != nil {
		_ = srv.Close()
		return TunnelInfo{}, err
	}

	if err := f.client.ReversePort(activeSerial, localPort, localPort); err != nil {
		_ = srv.Close()
		return TunnelInfo{}, fmt.Errorf("gagal adb reverse untuk domain bridge: %w", err)
	}

	id := fmt.Sprintf("%s-domain-%d", activeSerial, localPort)
	info := TunnelInfo{
		ID:         id,
		Serial:     activeSerial,
		TargetURL:  rawTargetURL,
		MobileURL:  mobileURL,
		LocalPort:  localPort,
		TunnelType: "domain",
	}

	f.mu.Lock()
	f.tunnels[id] = &activeTunnel{info: info, server: srv, transport: transport}
	f.mu.Unlock()

	f.openURLOnDevice(activeSerial, mobileURL, targetBrowser)
	return info, nil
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
	if ok {
		delete(f.tunnels, id)
	}
	f.mu.Unlock()

	if !ok {
		return nil
	}
	if t.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = t.server.Shutdown(ctx)
	}
	if t.transport != nil {
		t.transport.CloseIdleConnections()
	}
	f.client.RemoveReversePort(t.info.Serial, t.info.LocalPort)
	return nil
}

func sanitizeSetCookieForLocalhost(raw string) string {
	parts := strings.Split(raw, ";")
	if len(parts) == 0 {
		return raw
	}
	kept := make([]string, 0, len(parts))
	kept = append(kept, strings.TrimSpace(parts[0]))
	for _, attr := range parts[1:] {
		trimmed := strings.TrimSpace(attr)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		if lower == "secure" || strings.HasPrefix(lower, "domain=") {
			continue
		}
		if strings.HasPrefix(lower, "samesite=") {
			val := strings.TrimSpace(lower[len("samesite="):])
			if val == "none" {
				kept = append(kept, "SameSite=Lax")
				continue
			}
		}
		kept = append(kept, trimmed)
	}
	return strings.Join(kept, "; ")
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
