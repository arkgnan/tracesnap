package media

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestHandleVideoFileSupportsRange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clip.mp4")
	if err := os.WriteFile(path, []byte("0123456789abcdefghij"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &RecorderManager{previewFile: path}

	req := httptest.NewRequest(http.MethodGet, "/video", nil)
	req.Header.Set("Range", "bytes=0-9")
	rec := httptest.NewRecorder()
	r.handleVideoFile(rec, req)

	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "video/mp4" {
		t.Fatalf("content-type = %q", ct)
	}
	body, _ := io.ReadAll(rec.Body)
	if string(body) != "0123456789" {
		t.Fatalf("body = %q", body)
	}
}

func TestHandleVideoFileWithoutPreview(t *testing.T) {
	rec := httptest.NewRecorder()
	(&RecorderManager{}).handleVideoFile(rec, httptest.NewRequest(http.MethodGet, "/video", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestBuildMJPEGStreamArgs(t *testing.T) {
	plain := strings.Join(buildMJPEGStreamArgs("in.mp4", 2, 0, 1), " ")
	if !strings.Contains(plain, "-ss 2.000 -i in.mp4") || strings.Contains(plain, "-t ") || strings.Contains(plain, "setpts") {
		t.Fatalf("plain args wrong: %s", plain)
	}
	if strings.Contains(plain, "-re") {
		t.Fatalf("pacing is done in Go, -re must not be used: %s", plain)
	}
	fast := strings.Join(buildMJPEGStreamArgs("in.mp4", 2, 6, 2), " ")
	if !strings.Contains(fast, "-ss 2.000 -t 4.000 -i in.mp4") || !strings.Contains(fast, "-vf setpts=PTS/2.0000,fps=15,scale=960:-2") {
		t.Fatalf("speed args wrong: %s", fast)
	}
}

func TestPrepareVideoPreviewReturnsVideoURLAndProbe(t *testing.T) {
	ff := requireFFmpeg(t)
	src := makeTestClip(t, ff, 3)
	r := &RecorderManager{ffmpegPath: ff, previewToken: "tok"}
	t.Cleanup(r.ClosePreviewServer)

	info, err := r.PrepareVideoPreview(src)
	if err != nil {
		t.Fatalf("PrepareVideoPreview: %v", err)
	}
	if info.Probe.Width != 640 || len(info.Probe.Keyframes) == 0 {
		t.Fatalf("probe missing: %+v", info.Probe)
	}
	if info.PreferMJPEG != (runtime.GOOS == "linux") {
		t.Fatalf("PreferMJPEG = %v, want %v", info.PreferMJPEG, runtime.GOOS == "linux")
	}
	if !strings.Contains(info.VideoURL, "/p/tok/video?v=") || !strings.HasSuffix(info.StreamURL, "/p/tok/stream") {
		t.Fatalf("urls wrong: %+v", info)
	}
	req, _ := http.NewRequest(http.MethodGet, info.VideoURL, nil)
	req.Header.Set("Range", "bytes=0-99")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET video: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206", resp.StatusCode)
	}
}
