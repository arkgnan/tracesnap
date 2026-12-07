package media

import (
	"bufio"
	"io"
	"math"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	"tracesnap/internal/sysbin"
)

// ExportProgress dikirim ke frontend lewat event "editor:render_progress".
type ExportProgress struct {
	Percent float64 `json:"percent"`
	Stage   string  `json:"stage"`
	Mode    string  `json:"mode"`
	Encoder string  `json:"encoder"`
}

// scanProgress membaca output `-progress pipe:1` dan memanggil onPercent (0..100) setiap naik >= 1%.
func scanProgress(rd io.Reader, totalSec float64, onPercent func(float64)) {
	sc := bufio.NewScanner(rd)
	last := -1.0
	for sc.Scan() {
		key, val, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok {
			continue
		}
		pct := -1.0
		switch key {
		case "out_time_us":
			us, err := strconv.ParseFloat(val, 64)
			if err != nil || us < 0 || totalSec <= 0 {
				continue
			}
			pct = math.Min(99, us/1e6/totalSec*100)
		case "progress":
			if val == "end" {
				pct = 100
			}
		}
		if pct < 0 {
			continue
		}
		if pct-last >= 1 || (pct == 100 && last != 100) {
			last = pct
			onPercent(math.Round(pct*10) / 10)
		}
	}
}

func (r *RecorderManager) listEncoders() string {
	cmd := exec.Command(r.ffmpegPath, "-hide_banner", "-encoders")
	sysbin.HideConsoleWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// softwareExportEncoder memilih encoder fallback pertama yang ada di build FFmpeg aktif dan lolos probe.
func (r *RecorderManager) softwareExportEncoder() EncoderInfo {
	list := r.listEncoders()
	for _, c := range softwareEncoderCandidates(runtime.GOOS) {
		if strings.Contains(list, " "+c.Codec+" ") && r.probeEncoder(c) {
			return c
		}
	}
	// Last resort: selalu ada di FFmpeg; terputar di VLC/QuickTime walau tidak di semua browser.
	return EncoderInfo{Codec: "mpeg4", Label: "MPEG-4 Part 2 (fallback)"}
}

// resolveExportEncoder memakai encoder hardware hasil deteksi recorder; bila tidak ada hardware,
// jangan percaya label "libx264" dari DetectBestEncoder (tidak ada di build LGPL) dan pilih ulang.
func (r *RecorderManager) resolveExportEncoder() EncoderInfo {
	if enc := r.DetectBestEncoder(); enc.IsHardware {
		return enc
	}
	return r.softwareExportEncoder()
}
