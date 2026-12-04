package adb

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"sync"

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

	go w.listenMDNS(conn, passcode, onPaired)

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

func (w *WirelessManager) listenMDNS(conn *net.UDPConn, passcode string, onPaired func(string, error)) {
	buf := make([]byte, 4096)
	for {
		n, srcAddr, err := conn.ReadFromUDP(buf)
		if err != nil {
			return
		}

		pkt := buf[:n]
		if !bytes.Contains(pkt, []byte("_adb-tls-pairing")) {
			continue
		}

		ip, port := extractMDNSEndpoint(pkt, srcAddr.IP.String())
		if port == 0 {
			continue
		}

		endpoint := fmt.Sprintf("%s:%d", ip, port)
		out, pairErr := exec.Command(w.adbPath, "pair", endpoint, passcode).CombinedOutput()
		if pairErr != nil {
			if onPaired != nil {
				onPaired(endpoint, fmt.Errorf("%s: %w", strings.TrimSpace(string(out)), pairErr))
			}
			continue
		}

		w.StopPairing()
		if onPaired != nil {
			onPaired(endpoint, nil)
		}
		return
	}
}

// extractMDNSEndpoint mengekstrak port SRV (dan IP A-record jika ada) dari paket mDNS
func extractMDNSEndpoint(pkt []byte, fallbackIP string) (string, int) {
	if len(pkt) < 12 {
		return fallbackIP, 0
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

	var port int
	ip := fallbackIP
	totalRR := anCount + nsCount + arCount

	for i := 0; i < totalRR && offset+10 <= len(pkt); i++ {
		offset = skipDNSName(pkt, offset)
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
					port = p
				}
			}
		case 1: // A record
			if rdLen == 4 {
				ip = net.IP(pkt[offset : offset+4]).String()
			}
		}
		offset += rdLen
	}

	return ip, port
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
