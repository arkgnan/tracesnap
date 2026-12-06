package media

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"tracesnap/internal/protocol"
)

type mockScreencastSource struct {
	engine  string
	frame   []byte
	started atomic.Bool
	stopped atomic.Bool
}

func (m *mockScreencastSource) ActiveEngine() string {
	return m.engine
}

func (m *mockScreencastSource) StartScreencast(opts protocol.ScreencastOptions, onFrame func(jpegData []byte)) error {
	m.started.Store(true)
	go func() {
		onFrame(m.frame)
	}()
	return nil
}

func (m *mockScreencastSource) StopScreencast() error {
	m.stopped.Store(true)
	return nil
}

func encodeOddJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y % 255), B: 90, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 82}); err != nil {
		t.Fatalf("jpeg encode: %v", err)
	}
	return buf.Bytes()
}

func TestRecordDesktopWaylandUsesCDPScreencastWithoutPortal(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed in test environment")
	}

	// Simulasikan sesi Linux Wayland aktif
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	t.Setenv("XDG_SESSION_TYPE", "wayland")

	rm := NewRecorderManager(ffmpegPath, "", "")
	// Paksa software encoder agar deterministik di sandbox tanpa akses /dev/dri
	swEnc := EncoderInfo{Codec: "libx264", Label: "Software (libx264 veryfast)", IsHardware: false}
	rm.cachedEnc = &swEnc

	// Gunakan ukuran ganjil (959x557) seperti viewport browser nyata di Wayland
	mockSrc := &mockScreencastSource{
		engine: "chromium",
		frame:  encodeOddJPEG(t, 959, 557),
	}
	rm.SetScreencastSource(mockSrc)

	st, err := rm.StartRecording(RecordDesktop, PresetCompact720p30, "")
	if err != nil {
		t.Fatalf("StartRecording on Wayland failed: %v", err)
	}
	defer func() {
		if st.OutputPath != "" {
			_ = os.Remove(st.OutputPath)
		}
	}()

	if !strings.HasPrefix(st.EncoderLabel, "CDP Screencast") {
		t.Fatalf("expected CDP Screencast encoder label, got %q", st.EncoderLabel)
	}
	if !mockSrc.started.Load() {
		t.Fatalf("expected StartScreencast to be called")
	}

	time.Sleep(350 * time.Millisecond)

	outPath, err := rm.StopRecording()
	if err != nil {
		t.Fatalf("StopRecording failed: %v", err)
	}
	if !mockSrc.stopped.Load() {
		t.Fatalf("expected StopScreencast to be called")
	}

	raw, err := os.ReadFile(outPath)
	if err != nil || len(raw) == 0 {
		t.Fatalf("expected non-empty mp4 at %s, err=%v", outPath, err)
	}

	// Pastikan +faststart menempatkan atom moov sebelum mdat
	moovIdx := bytes.Index(raw, []byte("moov"))
	mdatIdx := bytes.Index(raw, []byte("mdat"))
	if moovIdx == -1 || mdatIdx == -1 || moovIdx > mdatIdx {
		t.Fatalf("expected faststart MP4 (moov before mdat), got moov=%d mdat=%d", moovIdx, mdatIdx)
	}
}
