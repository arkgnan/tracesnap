package media

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestScanProgress(t *testing.T) {
	in := "frame=1\nout_time_us=N/A\nprogress=continue\n" +
		"out_time_us=1000000\nprogress=continue\n" +
		"out_time_us=2000000\nout_time_us=2005000\nprogress=end\n"
	var got []float64
	scanProgress(strings.NewReader(in), 4, func(p float64) { got = append(got, p) })
	if want := []float64{25, 50, 100}; !reflect.DeepEqual(got, want) {
		t.Fatalf("progress = %v, want %v", got, want)
	}
}

func TestSoftwareExportEncoderExistsInBuild(t *testing.T) {
	ff := requireFFmpeg(t)
	r := &RecorderManager{ffmpegPath: ff}
	enc := r.softwareExportEncoder()
	if !strings.Contains(r.listEncoders(), " "+enc.Codec+" ") {
		t.Fatalf("software encoder %q is not in `ffmpeg -encoders`", enc.Codec)
	}
}

func renderedDuration(t *testing.T, r *RecorderManager, path string) float64 {
	t.Helper()
	p, err := r.ProbeVideo(path)
	if err != nil {
		t.Fatalf("probe rendered file: %v", err)
	}
	return p.DurationSec
}

func TestRenderEditIdentityReturnsSource(t *testing.T) {
	ff := requireFFmpeg(t)
	src := makeTestClip(t, ff, 3)
	r := &RecorderManager{ffmpegPath: ff}
	out, err := r.RenderEdit(context.Background(), src, EditDecisionList{Segments: []EditSegment{seg(0, 3, 1)}}, nil)
	if err != nil || out != src {
		t.Fatalf("identity render = %q, %v; want source path", out, err)
	}
}

func TestRenderEditCopyMode(t *testing.T) {
	ff := requireFFmpeg(t)
	src := makeTestClip(t, ff, 6)
	r := &RecorderManager{ffmpegPath: ff}
	var modes []string
	out, err := r.RenderEdit(context.Background(), src, EditDecisionList{
		Segments: []EditSegment{seg(0, 2, 1), seg(4, 6, 1)},
	}, func(p ExportProgress) { modes = append(modes, p.Mode) })
	if err != nil {
		t.Fatalf("copy render: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(out) })
	if filepath.Dir(out) != filepath.Join(os.TempDir(), "tracesnap-recordings") {
		t.Fatalf("output should live in tracesnap-recordings temp dir, got %s", out)
	}
	if d := renderedDuration(t, r, out); math.Abs(d-4) > 0.15 {
		t.Fatalf("copy duration = %.2f, want ~4", d)
	}
	if len(modes) == 0 || modes[0] != string(ExportCopy) {
		t.Fatalf("expected copy mode first, got %v", modes)
	}
}

func TestRenderEditReencodeWithSpeedAndText(t *testing.T) {
	ff := requireFFmpeg(t)
	src := makeTestClip(t, ff, 6)
	r := &RecorderManager{ffmpegPath: ff}
	last := ExportProgress{}
	out, err := r.RenderEdit(context.Background(), src, EditDecisionList{
		Segments: []EditSegment{seg(0, 2, 2), seg(3, 6, 1)},
		Overlays: []TextOverlay{{ID: "t", Start: 0.5, End: 2, X: 0.1, Y: 0.1, PNGBase64: testOverlayPNG(t)}},
	}, func(p ExportProgress) { last = p })
	if err != nil {
		t.Fatalf("reencode render: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(out) })
	if d := renderedDuration(t, r, out); math.Abs(d-4) > 0.15 {
		t.Fatalf("reencode duration = %.2f, want ~4 (2s@2x + 3s)", d)
	}
	if last.Stage != "done" || last.Percent != 100 {
		t.Fatalf("last progress = %+v, want done/100", last)
	}
	if _, err := os.Stat(out + ".part"); !os.IsNotExist(err) {
		t.Fatalf(".part file must be renamed away")
	}
}

func TestRenderEditCancelled(t *testing.T) {
	ff := requireFFmpeg(t)
	src := makeTestClip(t, ff, 6)
	r := &RecorderManager{ffmpegPath: ff}
	ctx, cancel := context.WithCancel(context.Background())
	_, err := r.RenderEdit(ctx, src, EditDecisionList{
		Segments: []EditSegment{seg(0, 6, 2)},
	}, func(p ExportProgress) { cancel() }) // batal tepat sebelum ffmpeg dijalankan
	if !errors.Is(err, ErrRenderCancelled) {
		t.Fatalf("err = %v, want ErrRenderCancelled", err)
	}
}

func TestRenderEditRejectsInvalidEDL(t *testing.T) {
	ff := requireFFmpeg(t)
	src := makeTestClip(t, ff, 3)
	r := &RecorderManager{ffmpegPath: ff}
	if _, err := r.RenderEdit(context.Background(), src, EditDecisionList{Segments: []EditSegment{seg(0, 30, 1)}}, nil); err == nil {
		t.Fatalf("expected validation error for segment beyond source")
	}
}

func TestExtractFilmstrip(t *testing.T) {
	ff := requireFFmpeg(t)
	src := makeTestClip(t, ff, 6)
	r := &RecorderManager{ffmpegPath: ff}
	frames, err := r.ExtractFilmstrip(src, 6, 8)
	if err != nil {
		t.Fatalf("ExtractFilmstrip: %v", err)
	}
	// fps filter boleh menghasilkan 1 frame lebih sedikit di ujung; frontend memakai panjang aktual.
	if len(frames) < 6 || len(frames) > 8 {
		t.Fatalf("frames = %d, want 6..8", len(frames))
	}
	raw, err := base64.StdEncoding.DecodeString(frames[0])
	if err != nil {
		t.Fatalf("decode base64: %v", err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width != 160 {
		t.Fatalf("thumbnail must be 160px JPEG, got %+v %v", cfg, err)
	}
}

func TestBuildFilmstripArgs(t *testing.T) {
	fullArgs := buildFilmstripArgs("clip.mp4", 8.6, 21, false)
	for _, a := range fullArgs {
		if a == "-skip_frame" || a == "nokey" {
			t.Fatalf("full decode pass should not include -skip_frame nokey: %v", fullArgs)
		}
	}
	assertContainsPair(t, fullArgs, "-frames:v", "21")

	kfArgs := buildFilmstripArgs("long.mp4", 60, 12, true)
	assertContainsPair(t, kfArgs, "-skip_frame", "nokey")
	assertContainsPair(t, kfArgs, "-frames:v", "12")
}
