package adb

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"sync"
	"time"

	"tracesnap/internal/sysbin"

	qrcode "github.com/skip2/go-qrcode"
)

type PairingSession struct {
	ServiceName string `json:"serviceName"`
	Passcode    string `json:"passcode"`
	QRBase64    string `json:"qrBase64"`
}

type WirelessManager struct {
	adbPath string
	mu      sync.Mutex
	conn    *net.UDPConn
	active  bool
}

func NewWirelessManager(adbPath string) *WirelessManager {
	if adbPath == "" {
		adbPath = "adb"
	}
	return &WirelessManager{adbPath: adbPath}
}

func (w *WirelessManager) SetADBPath(adbPath string) {
	if strings.TrimSpace(adbPath) == "" {
		return
	}
	w.mu.Lock()
	w.adbPath = adbPath
	w.mu.Unlock()
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (w *WirelessManager) StartPairing(onPaired func(endpoint string, err error)) (PairingSession, error) {
	w.StopPairing()

	serviceName := "TraceSnap-" + randomHex(4)
	passcode := randomHex(6)
	payload := fmt.Sprintf("WIFI:T:ADB;S:%s;P:%s;;", serviceName, passcode)

	pngBytes, err := qrcode.Encode(payload, qrcode.Medium, 240)
	if err != nil {
		return PairingSession{}, fmt.Errorf("gagal membuat QR code: %w", err)
	}

	maddr, err := net.ResolveUDPAddr("udp4", "224.0.0.251:5353")
	if err != nil {
		return PairingSession{}, err
	}

	conn, err := net.ListenMulticastUDP("udp4", nil, maddr)
	if err != nil {
		return PairingSession{}, fmt.Errorf("gagal membuka listener mDNS (UDP 5353): %w", err)
	}

	w.mu.Lock()
	w.conn = conn
	w.active = true
	w.mu.Unlock()

	go w.listenMDNS(conn, serviceName, passcode, onPaired)

	return PairingSession{
		ServiceName: serviceName,
		Passcode:    passcode,
		QRBase64:    base64.StdEncoding.EncodeToString(pngBytes),
	}, nil
}

func (w *WirelessManager) StopPairing() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.active = false
	if w.conn != nil {
		_ = w.conn.Close()
		w.conn = nil
	}
}

func (w *WirelessManager) listenMDNS(conn *net.UDPConn, serviceName, passcode string, onPaired func(string, error)) {
	buf := make([]byte, 4096)
	var lastConnectPort int
	var lastConnectIP string

	for {
		n, srcAddr, err := conn.ReadFromUDP(buf)
		if err != nil {
			return
		}

		pkt := buf[:n]
		hasPairing := bytes.Contains(pkt, []byte("_adb-tls-pairing"))
		hasConnect := bytes.Contains(pkt, []byte("_adb-tls-connect"))
		if !hasPairing && !hasConnect {
			continue
		}

		ip, pairPort, connectPort := extractMDNSEndpoints(pkt, srcAddr.IP.String(), serviceName)
		if connectPort > 0 {
			lastConnectIP = ip
			lastConnectPort = connectPort
		}
		if pairPort == 0 {
			continue
		}

		endpoint := fmt.Sprintf("%s:%d", ip, pairPort)
		w.mu.Lock()
		adbBin := w.adbPath
		w.mu.Unlock()

		pairCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		pairCmd := exec.CommandContext(pairCtx, adbBin, "pair", endpoint, passcode)
		sysbin.HideConsoleWindow(pairCmd)
		out, pairErr := pairCmd.CombinedOutput()
		cancel()
		if pairErr != nil {
			if onPaired != nil {
				onPaired(endpoint, fmt.Errorf("%s: %w", strings.TrimSpace(string(out)), pairErr))
			}
			continue
		}

		// Setelah adb pair berhasil, picu rekoneksi transport _adb-tls-connect yang sempat offline
		// dan tunggu hingga handshake TLS selesai (status "device") sebelum memberi tahu UI.
		finalEndpoint := w.activatePairedTransport(conn, adbBin, ip, lastConnectIP, lastConnectPort, endpoint)

		w.StopPairing()
		if onPaired != nil {
			onPaired(finalEndpoint, nil)
		}
		return
	}
}

func (w *WirelessManager) activatePairedTransport(conn *net.UDPConn, adbBin, pairIP, cachedIP string, cachedConnectPort int, fallbackEndpoint string) string {
	runADB := func(timeout time.Duration, args ...string) string {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, adbBin, args...)
		sysbin.HideConsoleWindow(cmd)
		out, _ := cmd.CombinedOutput()
		return string(out)
	}

	// Paksa ADB server mengulang handshake TLS pada transport _adb-tls-connect._tcp yang berstatus offline
	_ = runADB(3*time.Second, "reconnect", "offline")

	connectPort := cachedConnectPort
	connectIP := cachedIP
	if connectIP == "" {
		connectIP = pairIP
	}

	// Jika port _adb-tls-connect belum tertangkap, kirim query mDNS PTR aktif agar ponsel segera membalas
	if connectPort == 0 && conn != nil {
		sendMDNSConnectQuery()
		_ = conn.SetReadDeadline(time.Now().Add(900 * time.Millisecond))
		buf := make([]byte, 4096)
		for {
			n, srcAddr, err := conn.ReadFromUDP(buf)
			if err != nil {
				break
			}
			pkt := buf[:n]
			if !bytes.Contains(pkt, []byte("_adb-tls-connect")) {
				continue
			}
			ip, _, cPort := extractMDNSEndpoints(pkt, srcAddr.IP.String(), "")
			if cPort > 0 && (pairIP == "" || ip == pairIP) {
				connectIP = ip
				connectPort = cPort
				break
			}
		}
		_ = conn.SetReadDeadline(time.Time{})
	}

	activeEndpoint := fallbackEndpoint
	if connectPort > 0 && connectIP != "" {
		activeEndpoint = fmt.Sprintf("%s:%d", connectIP, connectPort)
		_ = runADB(4*time.Second, "connect", activeEndpoint)
	}

	// Tunggu maksimal ~3 detik sampai transport berpindah dari "offline" ke "device"
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		devsOut := runADB(2*time.Second, "devices")
		if hasOnlineWirelessDevice(devsOut, connectIP) {
			return activeEndpoint
		}
		_ = runADB(2*time.Second, "reconnect", "offline")
		time.Sleep(300 * time.Millisecond)
	}

	return activeEndpoint
}

func hasOnlineWirelessDevice(adbDevicesOut, targetIP string) bool {
	for _, line := range strings.Split(adbDevicesOut, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[1] != "device" {
			continue
		}
		id := fields[0]
		if strings.Contains(id, "_adb-tls-connect._tcp") ||
			(targetIP != "" && strings.HasPrefix(id, targetIP+":")) ||
			strings.Contains(id, ":") {
			return true
		}
	}
	return false
}

func sendMDNSConnectQuery() {
	maddr, err := net.ResolveUDPAddr("udp4", "224.0.0.251:5353")
	if err != nil {
		return
	}
	uconn, err := net.DialUDP("udp4", nil, maddr)
	if err != nil {
		return
	}
	defer uconn.Close()

	_, _ = uconn.Write(buildMDNSConnectQueryPacket(false))
}

func buildMDNSConnectQueryPacket(unicastResponse bool) []byte {
	qclassHi := byte(0x00)
	if unicastResponse {
		qclassHi = 0x80 // QU bit (RFC 6762 §5.4): minta balasan unicast langsung ke port pengirim
	}
	return []byte{
		0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		16, '_', 'a', 'd', 'b', '-', 't', 'l', 's', '-', 'c', 'o', 'n', 'n', 'e', 'c', 't',
		4, '_', 't', 'c', 'p',
		5, 'l', 'o', 'c', 'a', 'l',
		0x00,
		0x00, 0x0c, // QTYPE = PTR
		qclassHi, 0x01, // QCLASS = IN (+ QU jika diminta)
	}
}

// DiscoverWirelessConnectEndpoints mengirim query mDNS aktif (QU unicast + multicast)
// untuk menemukan endpoint IP:Port layanan _adb-tls-connect._tcp yang sedang aktif di LAN.
func DiscoverWirelessConnectEndpoints(timeout time.Duration, filterHWSerial string) []string {
	maddr, err := net.ResolveUDPAddr("udp4", "224.0.0.251:5353")
	if err != nil {
		return nil
	}

	seen := make(map[string]bool)
	var endpoints []string
	var mu sync.Mutex

	collectPacket := func(pkt []byte, srcIP string) {
		if !bytes.Contains(pkt, []byte("_adb-tls-connect")) {
			return
		}
		if filterHWSerial != "" && !bytes.Contains(pkt, []byte(filterHWSerial)) {
			// Tetap izinkan jika paket tidak memuat serial di SRV, tapi utamakan yang cocok
		}
		ip, _, cPort := extractMDNSEndpoints(pkt, srcIP, "")
		if ip == "" || cPort <= 0 {
			return
		}
		ep := fmt.Sprintf("%s:%d", ip, cPort)
		mu.Lock()
		if !seen[ep] {
			seen[ep] = true
			endpoints = append(endpoints, ep)
		}
		mu.Unlock()
	}

	var wg sync.WaitGroup

	// 1. Socket UDP ephemeral dengan bit QU (bekerja meski port 5353 dipakai avahi/systemd-resolved)
	if uconn, uErr := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0}); uErr == nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer uconn.Close()
			_ = uconn.SetReadDeadline(time.Now().Add(timeout))
			_, _ = uconn.WriteToUDP(buildMDNSConnectQueryPacket(true), maddr)
			_, _ = uconn.WriteToUDP(buildMDNSConnectQueryPacket(false), maddr)

			buf := make([]byte, 4096)
			for {
				n, src, rErr := uconn.ReadFromUDP(buf)
				if rErr != nil {
					return
				}
				collectPacket(buf[:n], src.IP.String())
			}
		}()
	}

	// 2. Listener Multicast UDP 5353 untuk menangkap balasan multicast standar
	if mconn, mErr := net.ListenMulticastUDP("udp4", nil, maddr); mErr == nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer mconn.Close()
			_ = mconn.SetReadDeadline(time.Now().Add(timeout))
			buf := make([]byte, 4096)
			for {
				n, src, rErr := mconn.ReadFromUDP(buf)
				if rErr != nil {
					return
				}
				collectPacket(buf[:n], src.IP.String())
			}
		}()
	}

	wg.Wait()
	return endpoints
}

// extractMDNSEndpoints memisahkan port SRV pairing (_adb-tls-pairing) dan connect (_adb-tls-connect)
// berdasarkan nama pemilik record DNS agar kedua layanan dalam satu paket mDNS tidak tertukar.
func extractMDNSEndpoints(pkt []byte, fallbackIP, expectedPairService string) (ip string, pairPort int, connectPort int) {
	ip = fallbackIP
	if len(pkt) < 12 {
		return ip, 0, 0
	}

	qdCount := int(binary.BigEndian.Uint16(pkt[4:6]))
	anCount := int(binary.BigEndian.Uint16(pkt[6:8]))
	nsCount := int(binary.BigEndian.Uint16(pkt[8:10]))
	arCount := int(binary.BigEndian.Uint16(pkt[10:12]))

	offset := 12
	for i := 0; i < qdCount && offset < len(pkt); i++ {
		offset = skipDNSName(pkt, offset)
		offset += 4 // QTYPE + QCLASS
	}

	totalRR := anCount + nsCount + arCount
	for i := 0; i < totalRR && offset < len(pkt); i++ {
		rrName, nextOff := readDNSName(pkt, offset)
		offset = nextOff
		if offset+10 > len(pkt) {
			break
		}
		rrType := binary.BigEndian.Uint16(pkt[offset : offset+2])
		rdLen := int(binary.BigEndian.Uint16(pkt[offset+8 : offset+10]))
		offset += 10
		if offset+rdLen > len(pkt) {
			break
		}

		switch rrType {
		case 33: // SRV record
			if rdLen >= 6 {
				p := int(binary.BigEndian.Uint16(pkt[offset+4 : offset+6]))
				if p > 0 {
					lowerName := strings.ToLower(rrName)
					switch {
					case strings.Contains(lowerName, "_adb-tls-pairing"):
						if expectedPairService == "" || strings.Contains(lowerName, strings.ToLower(expectedPairService)) || pairPort == 0 {
							pairPort = p
						}
					case strings.Contains(lowerName, "_adb-tls-connect"):
						connectPort = p
					default:
						if pairPort == 0 && bytes.Contains(pkt, []byte("_adb-tls-pairing")) {
							pairPort = p
						}
					}
				}
			}
		case 1: // A record (IPv4)
			if rdLen == 4 {
				ip = net.IP(pkt[offset : offset+4]).String()
			}
		}
		offset += rdLen
	}

	return ip, pairPort, connectPort
}

func readDNSName(pkt []byte, offset int) (string, int) {
	var labels []string
	cur := offset
	nextOffset := -1
	visited := 0

	for cur < len(pkt) && visited < 64 {
		visited++
		length := int(pkt[cur])
		if length == 0 {
			if nextOffset == -1 {
				nextOffset = cur + 1
			}
			break
		}
		if length&0xC0 == 0xC0 {
			if cur+1 >= len(pkt) {
				if nextOffset == -1 {
					nextOffset = len(pkt)
				}
				break
			}
			if nextOffset == -1 {
				nextOffset = cur + 2
			}
			ptr := ((length & 0x3F) << 8) | int(pkt[cur+1])
			cur = ptr
			continue
		}
		cur++
		if cur+length > len(pkt) {
			if nextOffset == -1 {
				nextOffset = len(pkt)
			}
			break
		}
		labels = append(labels, string(pkt[cur:cur+length]))
		cur += length
	}

	if nextOffset == -1 {
		nextOffset = cur
	}
	return strings.Join(labels, "."), nextOffset
}

func skipDNSName(pkt []byte, offset int) int {
	for offset < len(pkt) {
		length := int(pkt[offset])
		if length == 0 {
			return offset + 1
		}
		if length&0xC0 == 0xC0 {
			return offset + 2
		}
		offset += 1 + length
	}
	return offset
}
