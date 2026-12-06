//go:build linux

package media

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	portalBusName       = "org.freedesktop.portal.Desktop"
	portalObjectPath    = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	screenCastInterface = "org.freedesktop.portal.ScreenCast"
	requestInterface    = "org.freedesktop.portal.Request"
	sessionInterface    = "org.freedesktop.portal.Session"
)

// PortalScreenCastSession menyimpan hasil negosiasi D-Bus XDG Desktop Portal
type PortalScreenCastSession struct {
	closeOnce     sync.Once
	conn          *dbus.Conn
	sessionHandle dbus.ObjectPath
	NodeID        uint32
	PipeWireFD    int
	fdFile        *os.File
}

// OpenWaylandScreenCast membuka dialog native KDE/GNOME ScreenCast Portal dan mengembalikan PipeWire FD + Node ID
func OpenWaylandScreenCast() (*PortalScreenCastSession, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("gagal terhubung ke D-Bus session bus: %w", err)
	}
	names := conn.Names()
	if len(names) == 0 {
		_ = conn.Close()
		return nil, fmt.Errorf("nama koneksi D-Bus kosong")
	}

	sender := strings.ReplaceAll(strings.TrimPrefix(names[0], ":"), ".", "_")
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))

	nextToken := func(prefix string) string {
		return fmt.Sprintf("tracesnap_%s_%d", prefix, rng.Intn(1_000_000))
	}

	portalObj := conn.Object(portalBusName, portalObjectPath)

	// 1. CreateSession
	createReqToken := nextToken("req")
	sessionToken := nextToken("sess")
	createOpts := map[string]dbus.Variant{
		"handle_token":         dbus.MakeVariant(createReqToken),
		"session_handle_token": dbus.MakeVariant(sessionToken),
	}

	respResults, err := callPortalMethod(conn, sender, createReqToken, 15*time.Second, func(callCtx context.Context) error {
		return portalObj.CallWithContext(callCtx, screenCastInterface+".CreateSession", 0, createOpts).Err
	})
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("CreateSession portal gagal: %w", err)
	}

	sessHandleStr, ok := respResults["session_handle"].Value().(string)
	if !ok || sessHandleStr == "" {
		_ = conn.Close()
		return nil, fmt.Errorf("portal tidak mengembalikan session_handle")
	}
	sessHandle := dbus.ObjectPath(sessHandleStr)

	cleanupSession := func() {
		closeCtx, cancelClose := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancelClose()
		_ = conn.Object(portalBusName, sessHandle).CallWithContext(closeCtx, sessionInterface+".Close", 0).Err
		_ = conn.Close()
	}

	// 2. SelectSources (types: 1=Monitor, 2=Window, 3=Monitor+Window; cursor_mode: 2=Embedded)
	selectReqToken := nextToken("req")
	selectOpts := map[string]dbus.Variant{
		"handle_token": dbus.MakeVariant(selectReqToken),
		"types":        dbus.MakeVariant(uint32(3)), // Izinkan pilih Monitor penuh atau Jendela spesifik
		"multiple":     dbus.MakeVariant(false),
		"cursor_mode":  dbus.MakeVariant(uint32(2)), // Embedded cursor di dalam frame video
	}

	_, err = callPortalMethod(conn, sender, selectReqToken, 15*time.Second, func(callCtx context.Context) error {
		return portalObj.CallWithContext(callCtx, screenCastInterface+".SelectSources", 0, sessHandle, selectOpts).Err
	})
	if err != nil {
		cleanupSession()
		return nil, fmt.Errorf("SelectSources portal gagal: %w", err)
	}

	// 3. Start (Memunculkan dialog native KDE/GNOME untuk memilih layar/jendela; timeout 60 detik)
	startReqToken := nextToken("req")
	startOpts := map[string]dbus.Variant{
		"handle_token": dbus.MakeVariant(startReqToken),
	}

	startResults, err := callPortalMethod(conn, sender, startReqToken, 60*time.Second, func(callCtx context.Context) error {
		return portalObj.CallWithContext(callCtx, screenCastInterface+".Start", 0, sessHandle, "", startOpts).Err
	})
	if err != nil {
		cleanupSession()
		return nil, fmt.Errorf("perekaman dibatalkan atau gagal saat memilih sumber layar: %w", err)
	}

	nodeID, err := extractNodeIDFromStreams(startResults["streams"])
	if err != nil {
		cleanupSession()
		return nil, err
	}

	// 4. OpenPipeWireRemote -> Mendapatkan UnixFD PipeWire
	var unixFD dbus.UnixFD
	fdCtx, cancelFD := context.WithTimeout(context.Background(), 10*time.Second)
	err = portalObj.CallWithContext(fdCtx, screenCastInterface+".OpenPipeWireRemote", 0, sessHandle, map[string]dbus.Variant{}).Store(&unixFD)
	cancelFD()
	if err != nil {
		cleanupSession()
		return nil, fmt.Errorf("OpenPipeWireRemote gagal: %w", err)
	}

	fdFile := os.NewFile(uintptr(unixFD), "pipewire-screencast")
	if fdFile == nil {
		cleanupSession()
		return nil, fmt.Errorf("file descriptor PipeWire tidak valid")
	}

	return &PortalScreenCastSession{
		conn:          conn,
		sessionHandle: sessHandle,
		NodeID:        nodeID,
		PipeWireFD:    int(fdFile.Fd()),
		fdFile:        fdFile,
	}, nil
}

// Close menutup sesi ScreenCast Portal dan membebaskan file descriptor PipeWire
func (s *PortalScreenCastSession) Close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		if s.fdFile != nil {
			_ = s.fdFile.Close()
			s.fdFile = nil
		}
		if s.conn != nil {
			if s.sessionHandle != "" {
				_ = s.conn.Object(portalBusName, s.sessionHandle).Call(sessionInterface+".Close", 0).Err
			}
			_ = s.conn.Close()
			s.conn = nil
		}
	})
}

func callPortalMethod(
	conn *dbus.Conn,
	sender string,
	reqToken string,
	timeout time.Duration,
	invoke func(callCtx context.Context) error,
) (map[string]dbus.Variant, error) {
	reqPath := dbus.ObjectPath(fmt.Sprintf("/org/freedesktop/portal/desktop/request/%s/%s", sender, reqToken))

	if err := conn.AddMatchSignal(
		dbus.WithMatchObjectPath(reqPath),
		dbus.WithMatchInterface(requestInterface),
		dbus.WithMatchMember("Response"),
	); err != nil {
		return nil, err
	}
	defer func() {
		_ = conn.RemoveMatchSignal(
			dbus.WithMatchObjectPath(reqPath),
			dbus.WithMatchInterface(requestInterface),
			dbus.WithMatchMember("Response"),
		)
	}()

	sigCh := make(chan *dbus.Signal, 4)
	conn.Signal(sigCh)
	defer conn.RemoveSignal(sigCh)

	callCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	if err := invoke(callCtx); err != nil {
		return nil, err
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	for {
		select {
		case sig, ok := <-sigCh:
			if !ok {
				return nil, fmt.Errorf("koneksi D-Bus terputus saat menunggu portal")
			}
			if sig.Path != reqPath || sig.Name != requestInterface+".Response" {
				continue
			}
			if len(sig.Body) < 2 {
				return nil, fmt.Errorf("respons portal tidak lengkap")
			}
			code, ok := sig.Body[0].(uint32)
			if !ok {
				return nil, fmt.Errorf("kode respons portal tidak valid")
			}
			if code != 0 {
				return nil, fmt.Errorf("izin ditolak atau dibatalkan pengguna (code=%d)", code)
			}
			results, _ := sig.Body[1].(map[string]dbus.Variant)
			return results, nil

		case <-timer.C:
			return nil, fmt.Errorf("timeout menunggu respons XDG ScreenCast Portal")
		}
	}
}

func extractNodeIDFromStreams(streamsVar dbus.Variant) (uint32, error) {
	if streamsVar.Value() == nil {
		return 0, fmt.Errorf("portal tidak mengembalikan stream video")
	}

	// Signature D-Bus streams adalah a(ua{sv})
	if arr, ok := streamsVar.Value().([][]interface{}); ok && len(arr) > 0 && len(arr[0]) > 0 {
		if id, ok := arr[0][0].(uint32); ok && id > 0 {
			return id, nil
		}
	}

	return 0, fmt.Errorf("node ID PipeWire tidak ditemukan dalam respons portal")
}
