package adb

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type CACertInfo struct {
	Found      bool   `json:"found"`
	Subject    string `json:"subject"`
	Issuer     string `json:"issuer"`
	SourcePath string `json:"sourcePath"`
	CertPEM    []byte `json:"-"`
}

func FindMatchingLocalCA(rawTargetURL string, dial dialFunc) (CACertInfo, error) {
	rawTargetURL = strings.TrimSpace(rawTargetURL)
	if rawTargetURL == "" {
		return CACertInfo{}, fmt.Errorf("URL domain kosong")
	}
	lower := strings.ToLower(rawTargetURL)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		rawTargetURL = "https://" + rawTargetURL
	}
	parsed, err := url.Parse(rawTargetURL)
	if err != nil || parsed.Host == "" {
		return CACertInfo{}, fmt.Errorf("URL tidak valid: %s", rawTargetURL)
	}

	hostname := parsed.Hostname()
	port := parsed.Port()
	if port == "" {
		port = "443"
	}
	addr := net.JoinHostPort(stripBrackets(hostname), port)

	if dial == nil {
		base := &net.Dialer{Timeout: 2 * time.Second}
		dial = base.DialContext
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	rawConn, err := dial(ctx, "tcp", addr)
	cancel()
	if err != nil {
		return CACertInfo{}, fmt.Errorf("gagal koneksi TLS ke %s: %w", addr, err)
	}

	tlsConn := tls.Client(rawConn, &tls.Config{
		InsecureSkipVerify: true,
		ServerName:         hostname,
	})
	_ = tlsConn.SetDeadline(time.Now().Add(2 * time.Second))
	if err := tlsConn.Handshake(); err != nil {
		_ = tlsConn.Close()
		return CACertInfo{}, fmt.Errorf("TLS handshake ke %s gagal: %w", addr, err)
	}
	state := tlsConn.ConnectionState()
	_ = tlsConn.Close()

	if len(state.PeerCertificates) == 0 {
		return CACertInfo{}, fmt.Errorf("server %s tidak mengirim sertifikat TLS", addr)
	}

	leaf := state.PeerCertificates[0]

	// 1. Cek jika server sudah mengirim root/intermediate CA di chain
	for i := len(state.PeerCertificates) - 1; i >= 1; i-- {
		cand := state.PeerCertificates[i]
		if cand.IsCA && bytes.Equal(cand.RawSubject, leaf.RawIssuer) && leaf.CheckSignatureFrom(cand) == nil {
			return CACertInfo{
				Found:      true,
				Subject:    cand.Subject.CommonName,
				Issuer:     leaf.Issuer.CommonName,
				SourcePath: "tls-chain",
				CertPEM:    encodeCertPEM(cand.Raw),
			}, nil
		}
	}

	// 2. Cek sertifikat self-signed (mis. Apache/Laragon localhost self-signed)
	if bytes.Equal(leaf.RawSubject, leaf.RawIssuer) && leaf.CheckSignatureFrom(leaf) == nil {
		return CACertInfo{
			Found:      true,
			Subject:    leaf.Subject.CommonName,
			Issuer:     leaf.Issuer.CommonName,
			SourcePath: "self-signed",
			CertPEM:    encodeCertPEM(leaf.Raw),
		}, nil
	}

	// 3. Cari di direktori CA lokal standar (Herd, Valet, mkcert, Caddy, Laragon, LocalWP)
	for _, dir := range collectCandidateCADirs() {
		if info, ok := searchCACertInDir(dir, leaf); ok {
			return info, nil
		}
	}

	// 4. Fallback ke OS Root Store (Windows ROOT store)
	if caCert, src, ok := findIssuerInSystemStore(leaf); ok {
		return CACertInfo{
			Found:      true,
			Subject:    caCert.Subject.CommonName,
			Issuer:     leaf.Issuer.CommonName,
			SourcePath: src,
			CertPEM:    encodeCertPEM(caCert.Raw),
		}, nil
	}

	return CACertInfo{
		Found:  false,
		Issuer: leaf.Issuer.String(),
	}, fmt.Errorf("Root CA lokal untuk penerbit %q tidak ditemukan otomatis di PC", leaf.Issuer.String())
}

func PushCACertToDevice(backend forwardProxyBackend, serial, rawTargetURL string, dial dialFunc) (CACertInfo, string, error) {
	info, err := FindMatchingLocalCA(rawTargetURL, dial)
	if err != nil {
		return info, "", err
	}

	activeSerial, err := backend.EnsureConnected(serial)
	if err != nil {
		return info, "", err
	}

	tmpFile, err := os.CreateTemp("", "tracesnap-ca-*.crt")
	if err != nil {
		return info, "", fmt.Errorf("gagal membuat file sementara CA: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if _, err := tmpFile.Write(info.CertPEM); err != nil {
		_ = tmpFile.Close()
		return info, "", err
	}
	_ = tmpFile.Close()

	safeName := sanitizeCAFileName(info.Subject)
	remotePath := "/sdcard/Download/" + safeName
	if err := backend.PushFile(activeSerial, tmpPath, remotePath); err != nil {
		return info, "", err
	}

	// Trigger MediaStore scan agar file hasil adb push langsung muncul di file picker Android 11-15
	_, _ = backend.Shell(activeSerial, fmt.Sprintf("am broadcast -a android.intent.action.MEDIA_SCANNER_SCAN_FILE -d file://%s", remotePath))

	// Buka layar installer sertifikat di Android (user tinggal pilih file .crt dari Download)
	out, sErr := backend.Shell(activeSerial, "am start -a android.credentials.INSTALL")
	if sErr != nil || strings.Contains(out, "Error:") {
		_, _ = backend.Shell(activeSerial, "am start -a android.settings.SECURITY_SETTINGS")
	}

	return info, remotePath, nil
}

func sanitizeCAFileName(cn string) string {
	cn = strings.ToLower(strings.TrimSpace(cn))
	if cn == "" {
		return "tracesnap-local-ca.crt"
	}
	var b strings.Builder
	for _, r := range cn {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if r == ' ' || r == '-' || r == '_' || r == '.' {
			b.WriteByte('-')
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		slug = "tracesnap-local-ca"
	}
	if len(slug) > 40 {
		slug = slug[:40]
	}
	return slug + ".crt"
}

func encodeCertPEM(rawDER []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rawDER})
}

func collectCandidateCADirs() []string {
	seen := make(map[string]bool)
	var dirs []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		dirs = append(dirs, p)
	}

	if caRoot := strings.TrimSpace(os.Getenv("CAROOT")); caRoot != "" {
		add(caRoot)
	}
	if mkcertBin, err := exec.LookPath("mkcert"); err == nil && mkcertBin != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
		if out, mErr := exec.CommandContext(ctx, mkcertBin, "-CAROOT").Output(); mErr == nil {
			add(strings.TrimSpace(string(out)))
		}
		cancel()
	}

	home, _ := os.UserHomeDir()
	cfgDir, _ := os.UserConfigDir()
	cacheDir, _ := os.UserCacheDir()

	if home != "" {
		add(filepath.Join(home, ".config", "herd", "config", "valet", "CA"))
		add(filepath.Join(home, ".config", "herd-lite", "config", "valet", "CA"))
		add(filepath.Join(home, ".config", "valet", "CA"))
		add(filepath.Join(home, "Library", "Application Support", "mkcert"))
		add(filepath.Join(home, "Library", "Application Support", "Caddy", "pki", "authorities", "local"))
		add(filepath.Join(home, ".local", "share", "mkcert"))
		add(filepath.Join(home, ".local", "share", "caddy", "pki", "authorities", "local"))
	}
	if localApp := os.Getenv("LOCALAPPDATA"); localApp != "" {
		add(filepath.Join(localApp, "mkcert"))
	}
	if cfgDir != "" {
		add(filepath.Join(cfgDir, "mkcert"))
		add(filepath.Join(cfgDir, "Caddy", "pki", "authorities", "local"))
		add(filepath.Join(cfgDir, "Local", "run", "router", "nginx", "certs"))
	}
	if cacheDir != "" {
		add(filepath.Join(cacheDir, "mkcert"))
	}
	if runtime.GOOS == "windows" {
		add(`C:\laragon\etc\ssl`)
	}
	return dirs
}

func searchCACertInDir(dir string, leaf *x509.Certificate) (CACertInfo, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return CACertInfo{}, false
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		lower := strings.ToLower(entry.Name())
		if !strings.HasSuffix(lower, ".pem") && !strings.HasSuffix(lower, ".crt") && !strings.HasSuffix(lower, ".cer") {
			continue
		}
		fullPath := filepath.Join(dir, entry.Name())
		raw, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}
		if cert, ok := matchCertBytesForLeaf(raw, leaf); ok {
			return CACertInfo{
				Found:      true,
				Subject:    cert.Subject.CommonName,
				Issuer:     leaf.Issuer.CommonName,
				SourcePath: fullPath,
				CertPEM:    encodeCertPEM(cert.Raw),
			}, true
		}
	}
	return CACertInfo{}, false
}

func matchCertBytesForLeaf(raw []byte, leaf *x509.Certificate) (*x509.Certificate, bool) {
	rest := raw
	matchedAnyPEM := false
	for {
		var blk *pem.Block
		blk, rest = pem.Decode(rest)
		if blk == nil {
			break
		}
		matchedAnyPEM = true
		if blk.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(blk.Bytes)
		if err != nil {
			continue
		}
		if cert.IsCA && bytes.Equal(cert.RawSubject, leaf.RawIssuer) && leaf.CheckSignatureFrom(cert) == nil {
			return cert, true
		}
	}
	if !matchedAnyPEM {
		if cert, err := x509.ParseCertificate(raw); err == nil {
			if cert.IsCA && bytes.Equal(cert.RawSubject, leaf.RawIssuer) && leaf.CheckSignatureFrom(cert) == nil {
				return cert, true
			}
		}
	}
	return nil, false
}
