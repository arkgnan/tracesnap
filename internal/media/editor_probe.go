package media

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"tracesnap/internal/sysbin"
)

// VideoProbe adalah metadata ringan rekaman untuk timeline editor.
type VideoProbe struct {
	DurationSec float64   `json:"durationSec"`
	Width       int       `json:"width"`
	Height      int       `json:"height"`
	FPS         float64   `json:"fps"`
	BitrateKbps int       `json:"bitrateKbps"`
	Keyframes   []float64 `json:"keyframes"`
}

var (
	reVideoSize = regexp.MustCompile(`, (\d{2,5})x(\d{2,5})`)
	reVideoFPS  = regexp.MustCompile(`, ([\d.]+) fps`)
	reBitrate   = regexp.MustCompile(`bitrate: (\d+) kb/s`)
	rePTSTime   = regexp.MustCompile(`pts_time:(-?[\d.]+)`)
)

// parseProbeOutput membaca stderr `ffmpeg -skip_frame nokey -i in -vf showinfo -f null -`.
// Header input dibaca hanya sebelum "Stream mapping:" agar baris stream output tidak ikut terbaca.
func parseProbeOutput(stderr string) VideoProbe {
	header := stderr
	if idx := strings.Index(header, "Stream mapping:"); idx >= 0 {
		header = header[:idx]
	}
	p := VideoProbe{DurationSec: parseFFmpegDuration(header)}
	for _, line := range strings.Split(header, "\n") {
		if strings.Contains(line, "Duration:") {
			if m := reBitrate.FindStringSubmatch(line); m != nil {
				p.BitrateKbps, _ = strconv.Atoi(m[1])
			}
		}
		if p.Width == 0 && strings.Contains(line, "Video:") {
			if m := reVideoSize.FindStringSubmatch(line); m != nil {
				p.Width, _ = strconv.Atoi(m[1])
				p.Height, _ = strconv.Atoi(m[2])
			}
			if m := reVideoFPS.FindStringSubmatch(line); m != nil {
				p.FPS, _ = strconv.ParseFloat(m[1], 64)
			}
		}
	}
	seen := make(map[float64]struct{})
	for _, m := range rePTSTime.FindAllStringSubmatch(stderr, -1) {
		v, err := strconv.ParseFloat(m[1], 64)
		if err != nil || v < 0 {
			continue
		}
		v = math.Round(v*1000) / 1000
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		p.Keyframes = append(p.Keyframes, v)
	}
	sort.Float64s(p.Keyframes)
	return p
}

// ProbeVideo membaca durasi, resolusi, fps, bitrate, dan daftar keyframe dalam satu pass FFmpeg
// (hanya keyframe yang di-decode via -skip_frame nokey, jadi cepat untuk rekaman panjang).
func (r *RecorderManager) ProbeVideo(videoPath string) (VideoProbe, error) {
	if r.ffmpegPath == "" {
		return VideoProbe{}, fmt.Errorf("FFmpeg is not available")
	}
	if _, err := os.Stat(videoPath); err != nil {
		return VideoProbe{}, fmt.Errorf("video file not found: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.ffmpegPath,
		"-hide_banner", "-nostats",
		"-skip_frame", "nokey",
		"-i", videoPath,
		"-an", "-vf", "showinfo",
		"-f", "null", "-",
	)
	sysbin.HideConsoleWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	_ = cmd.Run() // exit code tidak relevan; validasi lewat hasil parse

	p := parseProbeOutput(stderr.String())
	if p.DurationSec <= 0 {
		return VideoProbe{}, fmt.Errorf("failed to read video duration: %s", lastStderrLines(stderr.String(), 2))
	}
	return p, nil
}
