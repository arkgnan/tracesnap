package adb

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

type forwardProxyBackend interface {
	EnsureConnected(serial string) (string, error)
	ReversePort(serial string, localPort, remotePort int) error
	RemoveReversePort(serial string, remotePort int)
	Shell(serial, command string) (string, error)
	SetGlobalHTTPProxy(serial, hostPort string) error
	ClearGlobalHTTPProxy(serial string) error
	GetGlobalHTTPProxy(serial string) (string, error)
	PushFile(serial, localPath, remotePath string) error
}

type sharedDomainProxy struct {
	serial    string
	localPort int
	server    *http.Server
	transport *http.Transport
	dial      dialFunc
	refCount  int

	hostMu           sync.RWMutex
	bridgedHostnames map[string]bool

	caMu   sync.RWMutex
	caPEM  []byte
	caName string
}

func newSharedDomainProxy(serial string, localPort int, dial dialFunc) *sharedDomainProxy {
	if dial == nil {
		base := &net.Dialer{Timeout: 8 * time.Second}
		dial = base.DialContext
	}
	p := &sharedDomainProxy{
		serial:           serial,
		localPort:        localPort,
		dial:             dial,
		bridgedHostnames: make(map[string]bool),
	}
	p.transport = &http.Transport{
		DialContext:        p.dialTarget,
		DisableCompression: true,
		ForceAttemptHTTP2:  false,
	}
	p.server = &http.Server{
		Handler: p,
	}
	return p
}

func (p *sharedDomainProxy) addBridgedHostname(hostname string) {
	h := strings.ToLower(stripBrackets(strings.TrimSpace(hostname)))
	if h == "" {
		return
	}
	p.hostMu.Lock()
	p.bridgedHostnames[h] = true
	p.hostMu.Unlock()
}

func (p *sharedDomainProxy) hasBridgedHostname(hostname string) bool {
	h := strings.ToLower(stripBrackets(strings.TrimSpace(hostname)))
	p.hostMu.RLock()
	ok := p.bridgedHostnames[h]
	p.hostMu.RUnlock()
	return ok
}

func (p *sharedDomainProxy) setCachedCA(pemBytes []byte, name string) {
	if len(pemBytes) == 0 {
		return
	}
	p.caMu.Lock()
	p.caPEM = append([]byte(nil), pemBytes...)
	p.caName = name
	p.caMu.Unlock()
}

func (p *sharedDomainProxy) getCachedCA() ([]byte, string) {
	p.caMu.RLock()
	defer p.caMu.RUnlock()
	return p.caPEM, p.caName
}

func (p *sharedDomainProxy) dialTarget(ctx context.Context, network, addr string) (net.Conn, error) {
	conn, err := p.dial(ctx, network, addr)
	if err == nil {
		return conn, nil
	}

	host, port, splitErr := net.SplitHostPort(addr)
	if splitErr != nil {
		return nil, err
	}
	lowerHost := strings.ToLower(stripBrackets(host))
	if isLoopbackHost(lowerHost) || isLocalDevDomain(lowerHost) || p.hasBridgedHostname(lowerHost) {
		for _, fb := range []string{net.JoinHostPort("127.0.0.1", port), net.JoinHostPort("::1", port)} {
			if fb == addr {
				continue
			}
			if fbConn, fbErr := p.dial(ctx, network, fb); fbErr == nil {
				return fbConn, nil
			}
		}
	}
	return nil, err
}

func (p *sharedDomainProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.handleConnect(w, r)
		return
	}

	reqHost := strings.ToLower(hostnameOf(r.Host))
	if reqHost == "" && r.URL != nil {
		reqHost = strings.ToLower(hostnameOf(r.URL.Host))
	}
	if reqHost == "ca.tracesnap" || reqHost == "tracesnap.ca" {
		p.handleCAPage(w, r)
		return
	}

	p.handleHTTP(w, r)
}

func (p *sharedDomainProxy) handleCAPage(w http.ResponseWriter, r *http.Request) {
	pemBytes, caName := p.getCachedCA()
	if strings.HasSuffix(r.URL.Path, ".crt") || strings.HasSuffix(r.URL.Path, ".pem") {
		if len(pemBytes) == 0 {
			http.Error(w, "No cached local CA certificate found for active HTTPS domain.", http.StatusNotFound)
			return
		}
		if caName == "" {
			caName = "tracesnap-local-ca.crt"
		}
		w.Header().Set("Content-Type", "application/x-x509-ca-cert")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, caName))
		_, _ = w.Write(pemBytes)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if len(pemBytes) == 0 {
		_, _ = io.WriteString(w, `<!doctype html><html><body style="font-family:sans-serif;padding:20px"><h3>TraceSnap Local CA</h3><p>Belum ada CA lokal yang terdeteksi. Gunakan tombol <b>Trust HTTPS CA</b> di aplikasi desktop TraceSnap.</p></body></html>`)
		return
	}
	_, _ = fmt.Fprintf(w, `<!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1"></head><body style="font-family:sans-serif;padding:24px;line-height:1.5"><h2>TraceSnap HTTPS Local CA</h2><p><a href="/tracesnap-local-ca.crt" style="display:inline-block;padding:12px 18px;background:#0ea5e9;color:#fff;text-decoration:none;border-radius:8px;font-weight:bold">Download CA Certificate (.crt)</a></p><p>Setelah unduh, buka <b>Settings → Security and privacy → More security settings → Install from device storage → CA certificate → Install anyway</b> lalu pilih file di folder <b>Download</b> (bukan VPN/Wi-Fi certificate).</p></body></html>`)
}

func (p *sharedDomainProxy) handleConnect(w http.ResponseWriter, r *http.Request) {
	target := strings.TrimSpace(r.Host)
	if target == "" && r.URL != nil {
		target = strings.TrimSpace(r.URL.Host)
	}
	if target == "" {
		http.Error(w, "missing CONNECT target", http.StatusBadRequest)
		return
	}
	if portOf(target) == "" {
		target = net.JoinHostPort(stripBrackets(target), "443")
	}

	dialCtx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	targetConn, err := p.dialTarget(dialCtx, "tcp", target)
	cancel()
	if err != nil {
		http.Error(w, fmt.Sprintf("proxy dial failed for %s: %v", target, err), http.StatusBadGateway)
		return
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = targetConn.Close()
		http.Error(w, "hijacking not supported", http.StatusInternalServerError)
		return
	}
	clientConn, brw, err := hj.Hijack()
	if err != nil {
		_ = targetConn.Close()
		return
	}

	if _, err := io.WriteString(clientConn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		_ = clientConn.Close()
		_ = targetConn.Close()
		return
	}

	if brw != nil && brw.Reader != nil && brw.Reader.Buffered() > 0 {
		if _, err := io.CopyN(targetConn, brw.Reader, int64(brw.Reader.Buffered())); err != nil {
			_ = clientConn.Close()
			_ = targetConn.Close()
			return
		}
	}

	tunnelBidirectional(clientConn, targetConn)
}

func tunnelBidirectional(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)

	pipe := func(dst, src net.Conn) {
		defer wg.Done()
		_, _ = io.Copy(dst, src)
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		} else {
			_ = dst.Close()
		}
	}

	go pipe(b, a)
	go pipe(a, b)
	wg.Wait()

	_ = a.Close()
	_ = b.Close()
}

func (p *sharedDomainProxy) handleHTTP(w http.ResponseWriter, r *http.Request) {
	outReq := r.Clone(r.Context())
	outReq.RequestURI = ""
	if outReq.URL.Scheme == "" {
		outReq.URL.Scheme = "http"
	}
	if outReq.URL.Host == "" {
		outReq.URL.Host = r.Host
	}
	if outReq.Host == "" {
		outReq.Host = outReq.URL.Host
	}

	stripHopByHopHeaders(outReq.Header)

	resp, err := p.transport.RoundTrip(outReq)
	if err != nil {
		http.Error(w, fmt.Sprintf("proxy upstream error: %v", err), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	copyHeadersWithoutHopByHop(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func stripHopByHopHeaders(h http.Header) {
	if connHdr := h.Get("Connection"); connHdr != "" {
		for _, f := range strings.Split(connHdr, ",") {
			if name := strings.TrimSpace(f); name != "" {
				h.Del(name)
			}
		}
	}
	for _, key := range []string{
		"Connection",
		"Proxy-Connection",
		"Keep-Alive",
		"Proxy-Authenticate",
		"Proxy-Authorization",
		"TE",
		"Trailers",
		"Transfer-Encoding",
		"Upgrade",
	} {
		h.Del(key)
	}
}

func copyHeadersWithoutHopByHop(dst, src http.Header) {
	for k, vals := range src {
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
	stripHopByHopHeaders(dst)
}

func probeHTTPSReachable(hostPort string, dial dialFunc) bool {
	host := hostnameOf(hostPort)
	port := portOf(hostPort)
	if port == "" {
		port = "443"
	}
	addr := net.JoinHostPort(stripBrackets(host), port)
	if dial == nil {
		base := &net.Dialer{Timeout: 250 * time.Millisecond}
		dial = base.DialContext
	}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	rawConn, err := dial(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	tlsConn := tls.Client(rawConn, &tls.Config{
		InsecureSkipVerify: true,
		ServerName:         host,
	})
	_ = tlsConn.SetDeadline(time.Now().Add(250 * time.Millisecond))
	if err := tlsConn.Handshake(); err != nil {
		_ = tlsConn.Close()
		return false
	}
	_ = tlsConn.Close()
	return true
}

func hostnameOf(hostPort string) string {
	if h, _, err := net.SplitHostPort(hostPort); err == nil {
		return stripBrackets(h)
	}
	return stripBrackets(hostPort)
}

func portOf(hostPort string) string {
	if _, p, err := net.SplitHostPort(hostPort); err == nil {
		return p
	}
	return ""
}

func stripBrackets(h string) string {
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		return h[1 : len(h)-1]
	}
	return h
}

func isLocalDevDomain(hostname string) bool {
	h := strings.ToLower(stripBrackets(hostname))
	for _, suffix := range []string{
		".test",
		".local",
		".localhost",
		".ddev.site",
		".lndo.site",
		".internal",
		".wip",
		".invalid",
		".example",
	} {
		if strings.HasSuffix(h, suffix) {
			return true
		}
	}
	return false
}

func isLoopbackHost(hostname string) bool {
	switch strings.ToLower(stripBrackets(hostname)) {
	case "localhost", "127.0.0.1", "::1":
		return true
	default:
		return false
	}
}
