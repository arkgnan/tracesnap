package adb

import (
	"encoding/binary"
	"testing"
)

func TestExtractMDNSHardwareSerial(t *testing.T) {
	got := extractMDNSHardwareSerial("adb-RRCT400KYVD-58cqP4._adb-tls-connect._tcp")
	if got != "RRCT400KYVD" {
		t.Fatalf("expected RRCT400KYVD, got %q", got)
	}
	if plain := extractMDNSHardwareSerial("192.168.1.2:41823"); plain != "192.168.1.2:41823" {
		t.Fatalf("expected unchanged IP:port, got %q", plain)
	}
}

func encodeLabels(parts ...string) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, byte(len(p)))
		out = append(out, []byte(p)...)
	}
	out = append(out, 0)
	return out
}

func appendSRVRecord(pkt []byte, owner []byte, port uint16) []byte {
	pkt = append(pkt, owner...)
	hdr := make([]byte, 10)
	binary.BigEndian.PutUint16(hdr[0:2], 33) // SRV
	binary.BigEndian.PutUint16(hdr[2:4], 1)  // IN
	binary.BigEndian.PutUint32(hdr[4:8], 120)
	rdata := make([]byte, 7) // priority(2) + weight(2) + port(2) + root target(1)
	binary.BigEndian.PutUint16(rdata[4:6], port)
	binary.BigEndian.PutUint16(hdr[8:10], uint16(len(rdata)))
	pkt = append(pkt, hdr...)
	pkt = append(pkt, rdata...)
	return pkt
}

func TestExtractMDNSEndpointsSeparatesPairAndConnectPorts(t *testing.T) {
	// Paket mDNS gabungan berisi record _adb-tls-connect (port 41823) DAN _adb-tls-pairing (port 36295)
	pkt := make([]byte, 12)
	binary.BigEndian.PutUint16(pkt[6:8], 2) // ANCOUNT = 2

	pkt = appendSRVRecord(pkt, encodeLabels("adb-RRCT400KYVD-58cqP4", "_adb-tls-connect", "_tcp", "local"), 41823)
	pkt = appendSRVRecord(pkt, encodeLabels("TraceSnap-a1b2", "_adb-tls-pairing", "_tcp", "local"), 36295)

	ip, pairPort, connectPort := extractMDNSEndpoints(pkt, "192.168.1.2", "TraceSnap-a1b2")
	if ip != "192.168.1.2" {
		t.Fatalf("expected ip 192.168.1.2, got %q", ip)
	}
	if pairPort != 36295 {
		t.Fatalf("expected pairPort 36295, got %d", pairPort)
	}
	if connectPort != 41823 {
		t.Fatalf("expected connectPort 41823, got %d", connectPort)
	}
}

func TestPackagesForBrowserSocket(t *testing.T) {
	chromePkgs := packagesForBrowserSocket("chrome_devtools_remote", "chromium")
	if len(chromePkgs) == 0 || chromePkgs[0] != "com.android.chrome" {
		t.Fatalf("expected com.android.chrome first, got %v", chromePkgs)
	}

	samsungPkgs := packagesForBrowserSocket("sbrowser_devtools_remote", "chromium")
	if len(samsungPkgs) == 0 || samsungPkgs[0] != "com.sec.android.app.sbrowser" {
		t.Fatalf("expected com.sec.android.app.sbrowser, got %v", samsungPkgs)
	}

	fenixPkgs := packagesForBrowserSocket("org.mozilla.fenix/firefox-debugger-socket", "gecko")
	if len(fenixPkgs) == 0 || fenixPkgs[0] != "org.mozilla.fenix" {
		t.Fatalf("expected org.mozilla.fenix first, got %v", fenixPkgs)
	}

	if unsafePkgs := packagesForBrowserSocket("bad;rm -rf/firefox-debugger-socket", "gecko"); unsafePkgs[0] != "org.mozilla.firefox" {
		t.Fatalf("expected unsafe package prefix to be rejected, got %v", unsafePkgs)
	}
}

