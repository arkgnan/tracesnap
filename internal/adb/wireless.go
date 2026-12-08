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
	"strconv"
	"strings"
	"sync"
	"time"

	"tracesnap/internal/sysbin"

	qrcode "github.com/skip2/go-qrcode"
	"golang.org/x/net/ipv4"
)

const mdnsMulticastAddr = "224.0.0.251:5353"

type PairingSession struct {
	ServiceName string `json:"serviceName"`
	Passcode    string `json:"passcode"`
	QRBase64    string `json:"qrBase64"`
}

type WirelessManager struct {
	adbPath string
	mu      sync.Mutex
	conn    *net.UDPConn
	cancel  context.CancelFunc
	active  bool
}

type mdnsCandidate struct {
	IP          string
	PairPort    int
	ConnectPort int
	Source      string
}

type mdnsServiceEntry struct {
	Instance    string
	ServiceType string
	Endpoint    string
	IP          string
	Port        int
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

func (w *WirelessManager) getADBPath() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.adbPath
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

	// Buka listener mDNS :5353 yang join ke semua interface IPv4 multicast aktif (Wi-Fi/Ethernet, bukan nil/virtual NIC)
	// Jika port 5353 terkunci eksklusif oleh service OS, lanjutkan dengan query QU ephemeral + adb mdns services.
	mconn, _ := openMultiInterfaceMDNSConn()

	ctx, cancel := context.WithCancel(context.Background())
	w.mu.Lock()
	w.conn = mconn
	w.cancel = cancel
	w.active = true
	w.mu.Unlock()

	go w.runPairingDiscovery(ctx, mconn, serviceName, passcode, onPaired)

	return PairingSession{
		ServiceName: serviceName,
		Passcode:    passcode,
		QRBase64:    base64.StdEncoding.EncodeToString(pngBytes),
	}, nil
}

func (w *WirelessManager) StopPairing() {
	w.mu.Lock()
	w.active = false
	cancel := w.cancel
	w.cancel = nil
	conn := w.conn
	w.conn = nil
	w.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}
}

func (w *WirelessManager) runPairingDiscovery(
	ctx context.Context,
	mconn *net.UDPConn,
	serviceName, passcode string,
	onPaired func(string, error),
) {
	candCh := make(chan mdnsCandidate, 32)
	var wg sync.WaitGroup

	emitPacket := func(pkt []byte, srcIP, source string) {
		hasPairing := bytes.Contains(pkt, []byte("_adb-tls-pairing"))
		hasConnect := bytes.Contains(pkt, []byte("_adb-tls-connect"))
		if !hasPairing && !hasConnect {
			return
		}
		ip, pairPort, connectPort := extractMDNSEndpoints(pkt, srcIP, serviceName)
		if ip == "" || (pairPort == 0 && connectPort == 0) {
			return
		}
		select {
		case candCh <- mdnsCandidate{IP: ip, PairPort: pairPort, ConnectPort: connectPort, Source: source}:
		case <-ctx.Done():
		}
	}

	// 1. Listener multicast UDP 5353 multi-interface
	if mconn != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			readMDNSLoop(ctx, mconn, func(pkt []byte, srcIP string) {
				emitPacket(pkt, srcIP, "mdns-5353")
			})
		}()
	}

	// 2. Socket UDP ephemeral (QU unicast + multicast PTR) per IPv4 interface aktif:
	// menembus firewall Windows dan tetap bekerja meski port 5353 dikunci proses lain.
	ifaces, localIPs := activeIPv4MulticastInterfaces()
	if len(ifaces) > 0 {
		for i := range ifaces {
			ifi := ifaces[i]
			ipCopy := localIPs[i]
			wg.Add(1)
			go func() {
				defer wg.Done()
				runActivePairingQueryLoop(ctx, &ifi, ipCopy, func(pkt []byte, srcIP string) {
					emitPacket(pkt, srcIP, "mdns-qu")
				})
			}()
		}
	} else {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runActivePairingQueryLoop(ctx, nil, net.IPv4zero, func(pkt []byte, srcIP string) {
				emitPacket(pkt, srcIP, "mdns-qu")
			})
		}()
	}

	// Kirim juga query multicast pairing lewat setiap interface aktif
	if len(ifaces) > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticker := time.NewTicker(1200 * time.Millisecond)
			defer ticker.Stop()
			sendMDNSQueryOnInterfaces(ifaces, "_adb-tls-pairing._tcp.local", false)
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					sendMDNSQueryOnInterfaces(ifaces, "_adb-tls-pairing._tcp.local", false)
				}
			}
		}()
	}

	// 3. Fallback polling `adb mdns services` (memanfaatkan engine mDNS internal adb.exe di Windows)
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(900 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				adbBin := w.getADBPath()
				if adbBin == "" {
					continue
				}
				cmdCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
				cmd := exec.CommandContext(cmdCtx, adbBin, "mdns", "services")
				sysbin.HideConsoleWindow(cmd)
				out, err := cmd.Output()
				cancel()
				if err != nil {
					continue
				}
				for _, entry := range parseADBMdnsServices(string(out)) {
					if strings.Contains(strings.ToLower(entry.ServiceType), "_adb-tls-pairing") {
						if matchesPairingService(entry.Instance, serviceName) {
							select {
							case candCh <- mdnsCandidate{IP: entry.IP, PairPort: entry.Port, Source: "adb-mdns"}:
							case <-ctx.Done():
								return
							}
						}
					} else if strings.Contains(strings.ToLower(entry.ServiceType), "_adb-tls-connect") {
						select {
						case candCh <- mdnsCandidate{IP: entry.IP, ConnectPort: entry.Port, Source: "adb-mdns"}:
						case <-ctx.Done():
							return
						}
					}
				}
			}
		}
	}()

	var lastConnectIP string
	var lastConnectPort int
	lastAttemptAt := make(map[string]time.Time)

	defer func() {
		wg.Wait()
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case cand := <-candCh:
			if cand.ConnectPort > 0 && cand.IP != "" {
				lastConnectIP = cand.IP
				lastConnectPort = cand.ConnectPort
			}
			if cand.PairPort <= 0 || cand.IP == "" {
				continue
			}

			endpoint := fmt.Sprintf("%s:%d", cand.IP, cand.PairPort)
			if prev, ok := lastAttemptAt[endpoint]; ok && time.Since(prev) < 3*time.Second {
				continue
			}
			lastAttemptAt[endpoint] = time.Now()

			adbBin := w.getADBPath()
			pairCtx, pairCancel := context.WithTimeout(ctx, 15*time.Second)
			pairCmd := exec.CommandContext(pairCtx, adbBin, "pair", endpoint, passcode)
			sysbin.HideConsoleWindow(pairCmd)
			out, pairErr := pairCmd.CombinedOutput()
			pairCancel()
			if ctx.Err() != nil {
				return
			}
			if pairErr != nil {
				if onPaired != nil {
					onPaired(endpoint, fmt.Errorf("%s: %w", strings.TrimSpace(string(out)), pairErr))
				}
				continue
			}

			// Setelah adb pair berhasil, picu rekoneksi transport _adb-tls-connect dan tunggu hingga status "device"
			finalEndpoint := w.activatePairedTransport(adbBin, cand.IP, lastConnectIP, lastConnectPort, endpoint)

			w.StopPairing()
			if onPaired != nil {
				onPaired(finalEndpoint, nil)
			}
			return
		}
	}
}

func readMDNSLoop(ctx context.Context, conn *net.UDPConn, onPkt func(pkt []byte, srcIP string)) {
	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()
	buf := make([]byte, 4096)
	for {
		n, srcAddr, err := conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		pkt := make([]byte, n)
		copy(pkt, buf[:n])
		srcIP := ""
		if srcAddr != nil && srcAddr.IP != nil {
			srcIP = srcAddr.IP.String()
		}
		onPkt(pkt, srcIP)
	}
}

func runActivePairingQueryLoop(ctx context.Context, ifi *net.Interface, localIP net.IP, onPkt func(pkt []byte, srcIP string)) {
	maddr, err := net.ResolveUDPAddr("udp4", mdnsMulticastAddr)
	if err != nil {
		return
	}
	uconn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: localIP, Port: 0})
	if err != nil {
		return
	}
	defer uconn.Close()

	if ifi != nil {
		_ = ipv4.NewPacketConn(uconn).SetMulticastInterface(ifi)
	}

	go func() {
		<-ctx.Done()
		_ = uconn.Close()
	}()

	go func() {
		ticker := time.NewTicker(1100 * time.Millisecond)
		defer ticker.Stop()
		sendBoth := func() {
			_, _ = uconn.WriteToUDP(buildMDNSQueryPacket("_adb-tls-pairing._tcp.local", true), maddr)
			_, _ = uconn.WriteToUDP(buildMDNSQueryPacket("_adb-tls-pairing._tcp.local", false), maddr)
		}
		sendBoth()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sendBoth()
			}
		}
	}()

	buf := make([]byte, 4096)
	for {
		n, src, rErr := uconn.ReadFromUDP(buf)
		if rErr != nil {
			return
		}
		pkt := make([]byte, n)
		copy(pkt, buf[:n])
		srcIP := ""
		if src != nil && src.IP != nil {
			srcIP = src.IP.String()
		}
		onPkt(pkt, srcIP)
	}
}

func (w *WirelessManager) activatePairedTransport(adbBin, pairIP, cachedIP string, cachedConnectPort int, fallbackEndpoint string) string {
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

	// Jika port _adb-tls-connect belum tertangkap, cari aktif via multi-NIC mDNS + adb mdns services
	if connectPort == 0 {
		for _, ep := range DiscoverWirelessConnectEndpoints(1200*time.Millisecond, "") {
			h, pStr, splitErr := net.SplitHostPort(ep)
			if splitErr != nil {
				continue
			}
			p, pErr := strconv.Atoi(pStr)
			if pErr != nil || p <= 0 {
				continue
			}
			if pairIP == "" || h == pairIP {
				connectIP = h
				connectPort = p
				break
			}
		}
	}

	if connectPort == 0 {
		out := runADB(1500*time.Millisecond, "mdns", "services")
		for _, entry := range parseADBMdnsServices(out) {
			if strings.Contains(strings.ToLower(entry.ServiceType), "_adb-tls-connect") {
				if pairIP == "" || entry.IP == pairIP {
					connectIP = entry.IP
					connectPort = entry.Port
					break
				}
			}
		}
	}

	activeEndpoint := fallbackEndpoint
	if connectPort > 0 && connectIP != "" {
		activeEndpoint = fmt.Sprintf("%s:%d", connectIP, connectPort)
		_ = runADB(4*time.Second, "connect", activeEndpoint)
	}

	// Tunggu maksimal ~3.5 detik sampai transport berpindah dari "offline" ke "device"
	deadline := time.Now().Add(3500 * time.Millisecond)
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
		if targetIP != "" {
			if strings.HasPrefix(id, targetIP+":") || strings.Contains(id, "_adb-tls-connect._tcp") {
				return true
			}
			continue
		}
		if strings.Contains(id, "_adb-tls-connect._tcp") || strings.Contains(id, ":") {
			return true
		}
	}
	return false
}

func openMultiInterfaceMDNSConn() (*net.UDPConn, error) {
	maddr, err := net.ResolveUDPAddr("udp4", mdnsMulticastAddr)
	if err != nil {
		return nil, err
	}

	lc := net.ListenConfig{Control: reuseAddrControl}
	pc, err := lc.ListenPacket(context.Background(), "udp4", "0.0.0.0:5353")
	if err != nil {
		return net.ListenMulticastUDP("udp4", nil, maddr)
	}
	uconn, ok := pc.(*net.UDPConn)
	if !ok {
		_ = pc.Close()
		return net.ListenMulticastUDP("udp4", nil, maddr)
	}

	pconn := ipv4.NewPacketConn(uconn)
	_ = pconn.SetMulticastLoopback(true)

	ifaces, _ := activeIPv4MulticastInterfaces()
	joined := 0
	for i := range ifaces {
		if jErr := pconn.JoinGroup(&ifaces[i], maddr); jErr == nil {
			joined++
		}
	}
	if joined == 0 {
		if jErr := pconn.JoinGroup(nil, maddr); jErr != nil {
			_ = uconn.Close()
			return nil, fmt.Errorf("gagal join grup mDNS 224.0.0.251: %w", jErr)
		}
	}
	return uconn, nil
}

func activeIPv4MulticastInterfaces() ([]net.Interface, []net.IP) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, nil
	}

	var matchedIfaces []net.Interface
	var matchedIPs []net.IP
	seenIP := make(map[string]bool)

	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 || ifi.Flags&net.FlagMulticast == 0 {
			continue
		}
		addrs, addrErr := ifi.Addrs()
		if addrErr != nil {
			continue
		}
		var chosenIP net.IP
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			ip4 := ip.To4()
			if ip4 == nil || ip4.IsLoopback() {
				continue
			}
			if !ip4.IsLinkLocalUnicast() {
				chosenIP = ip4
				break
			}
			if chosenIP == nil {
				chosenIP = ip4
			}
		}
		if chosenIP == nil {
			continue
		}
		matchedIfaces = append(matchedIfaces, ifi)
		if !seenIP[chosenIP.String()] {
			seenIP[chosenIP.String()] = true
			matchedIPs = append(matchedIPs, chosenIP)
		}
	}
	return matchedIfaces, matchedIPs
}

func sendMDNSQueryOnInterfaces(ifaces []net.Interface, servicePtr string, unicastResponse bool) {
	maddr, err := net.ResolveUDPAddr("udp4", mdnsMulticastAddr)
	if err != nil {
		return
	}
	pkt := buildMDNSQueryPacket(servicePtr, unicastResponse)
	c, err := net.ListenPacket("udp4", "0.0.0.0:0")
	if err != nil {
		return
	}
	defer c.Close()

	p := ipv4.NewPacketConn(c)
	for i := range ifaces {
		_ = p.SetMulticastInterface(&ifaces[i])
		_, _ = p.WriteTo(pkt, nil, maddr)
	}
}

func buildMDNSConnectQueryPacket(unicastResponse bool) []byte {
	return buildMDNSQueryPacket("_adb-tls-connect._tcp.local", unicastResponse)
}

func buildMDNSQueryPacket(servicePtr string, unicastResponse bool) []byte {
	qclassHi := byte(0x00)
	if unicastResponse {
		qclassHi = 0x80 // QU bit (RFC 6762 §5.4): minta balasan unicast langsung ke port pengirim
	}
	var pkt []byte
	pkt = append(pkt,
		0x00, 0x00, // Transaction ID
		0x00, 0x00, // Flags
		0x00, 0x01, // QDCOUNT = 1
		0x00, 0x00, // ANCOUNT
		0x00, 0x00, // NSCOUNT
		0x00, 0x00, // ARCOUNT
	)
	for _, label := range strings.Split(strings.TrimSuffix(servicePtr, "."), ".") {
		if label == "" || len(label) > 63 {
			continue
		}
		pkt = append(pkt, byte(len(label)))
		pkt = append(pkt, []byte(label)...)
	}
	pkt = append(pkt,
		0x00,           // Root label
		0x00, 0x0c,     // QTYPE = PTR
		qclassHi, 0x01, // QCLASS = IN (+ QU jika diminta)
	)
	return pkt
}

// DiscoverWirelessConnectEndpoints mengirim query mDNS aktif (QU unicast + multicast di semua interface IPv4)
// untuk menemukan endpoint IP:Port layanan _adb-tls-connect._tcp yang sedang aktif di LAN.
func DiscoverWirelessConnectEndpoints(timeout time.Duration, filterHWSerial string) []string {
	seen := make(map[string]bool)
	var preferred []string
	var others []string
	var mu sync.Mutex

	collectPacket := func(pkt []byte, srcIP string) {
		if !bytes.Contains(pkt, []byte("_adb-tls-connect")) {
			return
		}
		ip, _, cPort := extractMDNSEndpoints(pkt, srcIP, "")
		if ip == "" || cPort <= 0 {
			return
		}
		ep := fmt.Sprintf("%s:%d", ip, cPort)
		matchesSerial := filterHWSerial != "" && bytes.Contains(pkt, []byte(filterHWSerial))
		mu.Lock()
		if !seen[ep] {
			seen[ep] = true
			if matchesSerial {
				preferred = append(preferred, ep)
			} else {
				others = append(others, ep)
			}
		}
		mu.Unlock()
	}

	var wg sync.WaitGroup
	maddr, err := net.ResolveUDPAddr("udp4", mdnsMulticastAddr)
	if err != nil {
		return nil
	}
	ifaces, localIPs := activeIPv4MulticastInterfaces()
	if len(localIPs) == 0 {
		localIPs = []net.IP{net.IPv4zero}
	}

	// 1. Socket UDP ephemeral dengan bit QU per interface IPv4 aktif
	for _, localIP := range localIPs {
		ipCopy := localIP
		if uconn, uErr := net.ListenUDP("udp4", &net.UDPAddr{IP: ipCopy, Port: 0}); uErr == nil {
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer uconn.Close()
				_ = uconn.SetReadDeadline(time.Now().Add(timeout))
				_, _ = uconn.WriteToUDP(buildMDNSQueryPacket("_adb-tls-connect._tcp.local", true), maddr)
				_, _ = uconn.WriteToUDP(buildMDNSQueryPacket("_adb-tls-connect._tcp.local", false), maddr)

				buf := make([]byte, 4096)
				for {
					n, src, rErr := uconn.ReadFromUDP(buf)
					if rErr != nil {
						return
					}
					srcIP := ""
					if src != nil && src.IP != nil {
						srcIP = src.IP.String()
					}
					collectPacket(buf[:n], srcIP)
				}
			}()
		}
	}

	if len(ifaces) > 0 {
		sendMDNSQueryOnInterfaces(ifaces, "_adb-tls-connect._tcp.local", false)
	}

	// 2. Listener Multicast UDP 5353 multi-interface untuk menangkap balasan multicast standar
	if mconn, mErr := openMultiInterfaceMDNSConn(); mErr == nil {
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
				srcIP := ""
				if src != nil && src.IP != nil {
					srcIP = src.IP.String()
				}
				collectPacket(buf[:n], srcIP)
			}
		}()
	}

	wg.Wait()
	return append(preferred, others...)
}

func matchesPairingService(instance, expectedService string) bool {
	inst := strings.ToLower(strings.TrimSpace(instance))
	exp := strings.ToLower(strings.TrimSpace(expectedService))
	if inst == "" || exp == "" {
		return false
	}
	return inst == exp || strings.HasPrefix(inst, exp+".")
}

func parseADBMdnsServices(raw string) []mdnsServiceEntry {
	var out []mdnsServiceEntry
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 3 {
			continue
		}
		serviceType := fields[len(fields)-2]
		if !strings.Contains(serviceType, "_adb-tls-") {
			continue
		}
		ep := fields[len(fields)-1]
		host, portStr, err := net.SplitHostPort(ep)
		if err != nil {
			continue
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port <= 0 {
			continue
		}
		instance := strings.Join(fields[:len(fields)-2], " ")
		out = append(out, mdnsServiceEntry{
			Instance:    instance,
			ServiceType: serviceType,
			Endpoint:    ep,
			IP:          stripBrackets(host),
			Port:        port,
		})
	}
	return out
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
