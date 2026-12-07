package adb

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type stubForwardProxyBackend struct {
	mu           sync.Mutex
	reversed     map[int]int
	removed      []int
	globalProxy  string
	proxyHistory []string
	openedURLs   []string
	pushedFiles  map[string][]byte
	setProxyErr  error
	shellCmds    []string
}

func newStubForwardProxyBackend() *stubForwardProxyBackend {
	return &stubForwardProxyBackend{
		reversed:    make(map[int]int),
		pushedFiles: make(map[string][]byte),
	}
}

func (s *stubForwardProxyBackend) EnsureConnected(serial string) (string, error) {
	if serial == "" {
		return "emulator-5554", nil
	}
	return serial, nil
}

func (s *stubForwardProxyBackend) ReversePort(serial string, localPort, remotePort int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reversed[remotePort] = localPort
	return nil
}

func (s *stubForwardProxyBackend) RemoveReversePort(serial string, remotePort int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.reversed, remotePort)
	s.removed = append(s.removed, remotePort)
}

func (s *stubForwardProxyBackend) Shell(serial, command string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shellCmds = append(s.shellCmds, command)
	if strings.Contains(command, "am start") {
		s.openedURLs = append(s.openedURLs, command)
	}
	return "", nil
}

func (s *stubForwardProxyBackend) SetGlobalHTTPProxy(serial, hostPort string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.setProxyErr != nil {
		return s.setProxyErr
	}
	s.globalProxy = hostPort
	s.proxyHistory = append(s.proxyHistory, hostPort)
	return nil
}

func (s *stubForwardProxyBackend) ClearGlobalHTTPProxy(serial string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.globalProxy = ""
	s.proxyHistory = append(s.proxyHistory, "")
	return nil
}

func (s *stubForwardProxyBackend) GetGlobalHTTPProxy(serial string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.globalProxy, nil
}

func (s *stubForwardProxyBackend) PushFile(serial, localPath, remotePath string) error {
	raw, err := os.ReadFile(localPath)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pushedFiles[remotePath] = raw
	return nil
}

func (s *stubForwardProxyBackend) currentProxy() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.globalProxy
}

func (s *stubForwardProxyBackend) activePorts() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]int, 0, len(s.reversed))
	for p := range s.reversed {
		out = append(out, p)
	}
	return out
}

func dialWithConnectProxy(ctx context.Context, proxyAddr, targetAddr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 3 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, err
	}
	req := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", targetAddr, targetAddr)
	if _, err := io.WriteString(conn, req); err != nil {
		_ = conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_ = conn.Close()
		return nil, fmt.Errorf("CONNECT status %d", resp.StatusCode)
	}
	return conn, nil
}

func TestForwardDomain_DirectCustomDomainHTTPConnectAndWebSocket(t *testing.T) {
	// 1. Upstream HTTP (Laragon/Valet plain HTTP)
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redir" {
			w.Header().Set("Location", "http://portal.local/dashboard")
			w.WriteHeader(http.StatusFound)
			return
		}
		_, _ = fmt.Fprintf(w, "host=%s path=%s", r.Host, r.URL.Path)
	}))
	defer httpSrv.Close()

	// 2. Upstream HTTPS + Vite :5173 WebSocket HMR
	httpsMain := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<link rel="stylesheet" href="https://customer-portal.test:5173/resources/css/main.css">`)
	}))
	defer httpsMain.Close()

	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	viteTLS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if websocket.IsWebSocketUpgrade(r) {
			c, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer c.Close()
			mt, msg, err := c.ReadMessage()
			if err == nil {
				_ = c.WriteMessage(mt, append([]byte("vite:"), msg...))
			}
			return
		}
		w.Header().Set("Content-Type", "text/css")
		_, _ = io.WriteString(w, "body{color:red}")
	}))
	defer viteTLS.Close()

	baseDialer := &net.Dialer{Timeout: 2 * time.Second}
	routes := map[string]string{
		"portal.local:80":           strings.TrimPrefix(httpSrv.URL, "http://"),
		"customer-portal.test:443":  strings.TrimPrefix(httpsMain.URL, "https://"),
		"customer-portal.test:5173": strings.TrimPrefix(viteTLS.URL, "https://"),
	}
	customDial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if mapped, ok := routes[strings.ToLower(addr)]; ok {
			return baseDialer.DialContext(ctx, network, mapped)
		}
		return nil, fmt.Errorf("dial blocked: %s", addr)
	}

	backend := newStubForwardProxyBackend()
	fwd := newForwarderWithBackend(backend, customDial)

	var recordedPorts []int
	fwd.SetProxyStateCallback(func(serial string, port int) {
		recordedPorts = append(recordedPorts, port)
	})

	// Bridge domain HTTPS tanpa menuliskan scheme -> auto-deteksi https://
	info1, err := fwd.ForwardDomain("dev-1", "customer-portal.test", "chrome")
	if err != nil {
		t.Fatalf("ForwardDomain https failed: %v", err)
	}
	if info1.TargetURL != "https://customer-portal.test" || info1.MobileURL != "https://customer-portal.test" {
		t.Fatalf("expected custom domain preserved, got target=%q mobile=%q", info1.TargetURL, info1.MobileURL)
	}
	expectedProxyAddr := fmt.Sprintf("127.0.0.1:%d", info1.LocalPort)
	if backend.currentProxy() != expectedProxyAddr {
		t.Fatalf("expected global proxy %q, got %q", expectedProxyAddr, backend.currentProxy())
	}

	// Bridge domain kedua di device yang sama -> harus reuse proxy port yang sama
	info2, err := fwd.ForwardDomain("dev-1", "http://portal.local", "none")
	if err != nil {
		t.Fatalf("ForwardDomain second domain failed: %v", err)
	}
	if info2.LocalPort != info1.LocalPort {
		t.Fatalf("expected shared proxy port %d, got %d", info1.LocalPort, info2.LocalPort)
	}

	proxyURL, _ := url.Parse("http://" + expectedProxyAddr)

	// Uji request HTTP lewat forward proxy
	httpClient := &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := httpClient.Get("http://portal.local/hello")
	if err != nil {
		t.Fatalf("proxied HTTP GET failed: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(bodyBytes) != "host=portal.local path=/hello" {
		t.Fatalf("unexpected HTTP body: %q", string(bodyBytes))
	}

	// Uji 302 Location tidak diubah-ubah (tetap domain asli!)
	redirResp, err := httpClient.Get("http://portal.local/redir")
	if err != nil {
		t.Fatalf("proxied HTTP redirect failed: %v", err)
	}
	_ = redirResp.Body.Close()
	if loc := redirResp.Header.Get("Location"); loc != "http://portal.local/dashboard" {
		t.Fatalf("expected original Location preserved, got %q", loc)
	}

	// Uji CONNECT HTTPS ke domain utama (:443) dan Vite (:5173)
	httpsClient := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
	mainRes, err := httpsClient.Get("https://customer-portal.test/login")
	if err != nil {
		t.Fatalf("proxied HTTPS GET main failed: %v", err)
	}
	mainHTML, _ := io.ReadAll(mainRes.Body)
	_ = mainRes.Body.Close()
	if !strings.Contains(string(mainHTML), "https://customer-portal.test:5173/resources/css/main.css") {
		t.Fatalf("unexpected HTTPS main body: %s", string(mainHTML))
	}

	viteRes, err := httpsClient.Get("https://customer-portal.test:5173/resources/css/main.css")
	if err != nil {
		t.Fatalf("proxied HTTPS GET vite :5173 failed: %v", err)
	}
	viteCSS, _ := io.ReadAll(viteRes.Body)
	_ = viteRes.Body.Close()
	if string(viteCSS) != "body{color:red}" {
		t.Fatalf("unexpected Vite CSS: %q", string(viteCSS))
	}

	// Uji WebSocket WSS lewat CONNECT proxy
	wsDialer := websocket.Dialer{
		NetDialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dialWithConnectProxy(ctx, expectedProxyAddr, addr)
		},
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}
	wsConn, _, err := wsDialer.Dial("wss://customer-portal.test:5173/", nil)
	if err != nil {
		t.Fatalf("WSS dial through CONNECT proxy failed: %v", err)
	}
	_ = wsConn.WriteMessage(websocket.TextMessage, []byte("hmr"))
	_, wsReply, err := wsConn.ReadMessage()
	_ = wsConn.Close()
	if err != nil || string(wsReply) != "vite:hmr" {
		t.Fatalf("unexpected WSS reply: %q (err=%v)", string(wsReply), err)
	}

	// Stop tunnel pertama -> proxy harus TETAP aktif karena info2 masih hidup
	if err := fwd.StopTunnel(info1.ID); err != nil {
		t.Fatalf("StopTunnel info1 failed: %v", err)
	}
	if backend.currentProxy() != expectedProxyAddr {
		t.Fatalf("proxy should stay active while info2 remains, got %q", backend.currentProxy())
	}

	// Stop tunnel kedua -> proxy dan adb reverse harus dibersihkan
	if err := fwd.StopTunnel(info2.ID); err != nil {
		t.Fatalf("StopTunnel info2 failed: %v", err)
	}
	if backend.currentProxy() != "" {
		t.Fatalf("expected global proxy cleared after last tunnel stopped, got %q", backend.currentProxy())
	}
	if len(backend.activePorts()) != 0 {
		t.Fatalf("expected reversed ports cleared, got %v", backend.activePorts())
	}
	if len(recordedPorts) < 2 || recordedPorts[len(recordedPorts)-1] != 0 {
		t.Fatalf("expected proxy callback cleared to 0, got %v", recordedPorts)
	}
}

func TestForwardDomain_RollbackOnSetProxyPermissionErrorAndRecoverStale(t *testing.T) {
	backend := newStubForwardProxyBackend()
	backend.setProxyErr = fmt.Errorf("SecurityException: permission denied")
	fwd := newForwarderWithBackend(backend, nil)

	if _, err := fwd.ForwardDomain("dev-sec", "http://myapp.test", "none"); err == nil {
		t.Fatalf("expected error when SetGlobalHTTPProxy fails")
	}
	if len(backend.activePorts()) != 0 {
		t.Fatalf("expected reverse port rolled back on SetGlobalHTTPProxy failure, got %v", backend.activePorts())
	}

	// Uji stale proxy recovery: cocok dengan port lama -> dibersihkan
	backend.setProxyErr = nil
	backend.globalProxy = "127.0.0.1:54321"
	if !fwd.RecoverStaleProxy("dev-sec", 54321) {
		t.Fatalf("expected RecoverStaleProxy to handle matching port")
	}
	if backend.currentProxy() != "" {
		t.Fatalf("expected stale proxy cleared, got %q", backend.currentProxy())
	}

	// Jangan hapus proxy milik tool lain (mis. Charles :8888)
	backend.globalProxy = "127.0.0.1:8888"
	fwd.RecoverStaleProxy("dev-sec", 54321)
	if backend.currentProxy() != "127.0.0.1:8888" {
		t.Fatalf("should NOT clear third-party proxy, got %q", backend.currentProxy())
	}
}

func TestFindMatchingLocalCAAndPushToDevice(t *testing.T) {
	// Buat Root CA uji + Leaf cert untuk customer-portal.test
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test Herd Local CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "customer-portal.test"},
		DNSNames:     []string{"customer-portal.test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}

	tmpDir := t.TempDir()
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	if err := os.WriteFile(filepath.Join(tmpDir, "herd-ca.pem"), caPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CAROOT", tmpDir)

	tlsSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	tlsSrv.TLS = &tls.Config{
		Certificates: []tls.Certificate{{
			Certificate: [][]byte{leafDER}, // Hanya leaf, uji pencarian CA di CAROOT!
			PrivateKey:  leafKey,
		}},
	}
	tlsSrv.StartTLS()
	defer tlsSrv.Close()

	srvAddr := strings.TrimPrefix(tlsSrv.URL, "https://")
	baseDialer := &net.Dialer{Timeout: 2 * time.Second}
	customDial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if strings.EqualFold(addr, "customer-portal.test:443") {
			return baseDialer.DialContext(ctx, network, srvAddr)
		}
		return nil, fmt.Errorf("unexpected addr %s", addr)
	}

	backend := newStubForwardProxyBackend()
	info, remotePath, err := PushCACertToDevice(backend, "dev-ca", "https://customer-portal.test", customDial)
	if err != nil {
		t.Fatalf("PushCACertToDevice failed: %v", err)
	}
	if !info.Found || info.Subject != "Test Herd Local CA" {
		t.Fatalf("unexpected CA info: %+v", info)
	}
	if !strings.HasPrefix(remotePath, "/sdcard/Download/") || !strings.HasSuffix(remotePath, ".crt") {
		t.Fatalf("unexpected remote path: %q", remotePath)
	}
	if len(backend.pushedFiles[remotePath]) == 0 {
		t.Fatalf("expected pushed cert bytes at %s", remotePath)
	}
	joinedCmds := strings.Join(backend.shellCmds, "\n")
	if !strings.Contains(joinedCmds, "MEDIA_SCANNER_SCAN_FILE") {
		t.Fatalf("expected MediaScanner broadcast after push, got cmds: %v", backend.shellCmds)
	}
	if !strings.Contains(joinedCmds, "android.credentials.INSTALL") {
		t.Fatalf("expected Android credential installer launched, got cmds: %v", backend.shellCmds)
	}
}

func TestLoopbackFallbackInDialTarget(t *testing.T) {
	// Vite listen di 127.0.0.1:<port> sementara domain lokal diarahkan fallback saat ::1 gagal
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok-fallback")
	})}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	baseDialer := &net.Dialer{Timeout: 2 * time.Second}
	customDial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr == net.JoinHostPort("customer-portal.test", strconv.Itoa(port)) {
			return nil, fmt.Errorf("simulated ipv4/dns miss")
		}
		return baseDialer.DialContext(ctx, network, addr)
	}

	p := newSharedDomainProxy("dev-fb", 0, customDial)
	p.addBridgedHostname("customer-portal.test")
	conn, err := p.dialTarget(context.Background(), "tcp", net.JoinHostPort("customer-portal.test", strconv.Itoa(port)))
	if err != nil {
		t.Fatalf("expected loopback fallback to succeed, got %v", err)
	}
	_ = conn.Close()
}
