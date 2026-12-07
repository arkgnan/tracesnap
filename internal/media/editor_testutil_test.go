package media

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// requireFFmpeg mengembalikan path ffmpeg dari env TRACESNAP_FFMPEG atau PATH, atau skip test.
func requireFFmpeg(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("TRACESNAP_FFMPEG"); p != "" {
		return p
	}
	p, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not available (set TRACESNAP_FFMPEG)")
	}
	return p
}

// makeTestClip membuat klip sintetis 640x360 30fps MPEG-4 part 2 dengan keyframe tiap 1 detik.
// mpeg4 dipakai karena selalu ada di build FFmpeg mana pun (LGPL tidak punya libx264).
func makeTestClip(t *testing.T, ffmpeg string, durationSec int) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "src.mp4")
	cmd := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", fmt.Sprintf("testsrc=size=640x360:rate=30:duration=%d", durationSec),
		"-c:v", "mpeg4", "-q:v", "5", "-g", "30", "-movflags", "+faststart", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("make test clip: %v: %s", err, b)
	}
	return out
}

// testOverlayPNG membuat PNG RGBA 120x40 semi transparan dalam base64.
func testOverlayPNG(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 120, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 120; x++ {
			img.Set(x, y, color.RGBA{R: 240, G: 60, B: 90, A: 200})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}
