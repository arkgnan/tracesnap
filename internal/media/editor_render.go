package media

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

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

// pickSoftwareEncoder memilih encoder software/OS pertama yang tersedia di encList dan lolos probe.
func (r *RecorderManager) pickSoftwareEncoder(encList string, probe func(EncoderInfo) bool) EncoderInfo {
	for _, c := range softwareEncoderCandidates(runtime.GOOS) {
		if strings.Contains(encList, " "+c.Codec+" ") && probe(c) {
			return c
		}
	}
	// Last resort: selalu ada di FFmpeg; terputar di VLC/QuickTime walau tidak di semua browser.
	return EncoderInfo{Codec: "mpeg4", Label: "MPEG-4 Part 2 (fallback)"}
}

// softwareExportEncoder memilih encoder fallback pertama yang ada di build FFmpeg aktif dan lolos probe.
func (r *RecorderManager) softwareExportEncoder() EncoderInfo {
	return r.pickSoftwareEncoder(r.listEncoders(), r.probeEncoder)
}

// resolveExportEncoder memakai encoder hardware hasil deteksi recorder,
// atau memilih ulang software fallback yang terverifikasi tersedia di build FFmpeg aktif.
func (r *RecorderManager) resolveExportEncoder() EncoderInfo {
	if enc := r.DetectBestEncoder(); enc.IsHardware {
		return enc
	}
	return r.softwareExportEncoder()
}

// writeOverlayPNGs menulis PNG overlay ke folder kerja sementara dan mengembalikan path-nya (urut sama).
func writeOverlayPNGs(dir string, overlays []TextOverlay) ([]string, error) {
	paths := make([]string, 0, len(overlays))
	for i, o := range overlays {
		raw, err := decodeOverlayPNG(o.PNGBase64)
		if err != nil {
			return nil, err
		}
		p := filepath.Join(dir, fmt.Sprintf("overlay-%02d.png", i))
		if err := os.WriteFile(p, raw, 0o600); err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return paths, nil
}

func (r *RecorderManager) runFFmpegWithProgress(ctx context.Context, args []string, totalSec float64, onPercent func(float64)) error {
	cmd := exec.CommandContext(ctx, r.ffmpegPath, args...)
	sysbin.HideConsoleWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			return ErrRenderCancelled
		}
		return fmt.Errorf("failed to start ffmpeg: %w", err)
	}
	scanProgress(stdout, totalSec, onPercent)
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return ErrRenderCancelled
		}
		return fmt.Errorf("ffmpeg export failed: %s", lastStderrLines(stderr.String(), 3))
	}
	return nil
}

// RenderEdit merender EDL menjadi MP4 baru di os.TempDir()/tracesnap-recordings (dibersihkan otomatis
// oleh sweepStaleRecordings). Mengembalikan srcPath apa adanya bila EDL tidak mengubah apa pun.
func (r *RecorderManager) RenderEdit(ctx context.Context, srcPath string, edl EditDecisionList, onProgress func(ExportProgress)) (string, error) {
	if ctx.Err() != nil {
		return "", ErrRenderCancelled
	}
	probe, err := r.ProbeVideo(srcPath)
	if err != nil {
		return "", err
	}
	if err := edl.Validate(probe.DurationSec); err != nil {
		return "", err
	}
	mode := ChooseExportMode(edl, probe)
	if mode == ExportIdentity {
		return srcPath, nil
	}

	work, err := os.MkdirTemp("", "tracesnap-edit-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)

	overlayPaths, err := writeOverlayPNGs(work, edl.Overlays)
	if err != nil {
		return "", err
	}
	listPath := filepath.Join(work, "segments.ffconcat")
	if mode == ExportCopy {
		if err := os.WriteFile(listPath, []byte(buildConcatList(srcPath, edl.Segments)), 0o600); err != nil {
			return "", err
		}
	}

	outDir := filepath.Join(os.TempDir(), "tracesnap-recordings")
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return "", err
	}
	base := strings.TrimSuffix(filepath.Base(srcPath), filepath.Ext(srcPath))
	outPath := filepath.Join(outDir, fmt.Sprintf("%s-edited-%s.mp4", base, time.Now().Format("150405")))
	partPath := outPath + ".part"
	total := edl.OutputDuration()

	emit := func(p ExportProgress) {
		if onProgress != nil {
			onProgress(p)
		}
	}
	run := func(m ExportMode, enc EncoderInfo, stage string) error {
		label := "Stream copy (no re-encode)"
		var args []string
		if m == ExportCopy {
			args = buildCopyArgs(listPath, partPath)
		} else {
			label = enc.Label
			args = buildReencodeArgs(srcPath, edl, overlayPaths, probe, enc, partPath)
		}
		emit(ExportProgress{Stage: stage, Mode: string(m), Encoder: label})
		return r.runFFmpegWithProgress(ctx, args, total, func(pct float64) {
			emit(ExportProgress{Percent: pct, Stage: "rendering", Mode: string(m), Encoder: label})
		})
	}

	if mode == ExportCopy {
		err = run(ExportCopy, EncoderInfo{}, "rendering")
	}
	if mode == ExportReencode || (err != nil && ctx.Err() == nil) {
		enc := r.resolveExportEncoder()
		stage := "rendering"
		if mode == ExportCopy {
			stage = "fallback"
		}
		err = run(ExportReencode, enc, stage)
		if err != nil && ctx.Err() == nil && enc.IsHardware {
			err = run(ExportReencode, r.softwareExportEncoder(), "fallback")
		}
	}

	if ctx.Err() != nil {
		_ = os.Remove(partPath)
		return "", ErrRenderCancelled
	}
	if err != nil {
		_ = os.Remove(partPath)
		return "", err
	}
	if err := os.Rename(partPath, outPath); err != nil {
		_ = os.Remove(partPath)
		return "", err
	}
	emit(ExportProgress{Percent: 100, Stage: "done", Mode: string(mode)})
	return outPath, nil
}

func buildFilmstripArgs(videoPath string, durationSec float64, count int, keyframeOnly bool) []string {
	args := []string{"-hide_banner", "-loglevel", "error"}
	if keyframeOnly {
		args = append(args, "-skip_frame", "nokey")
	}
	return append(args,
		"-i", videoPath,
		"-vf", fmt.Sprintf("fps=%.6f,scale=160:-2", float64(count)/durationSec),
		"-frames:v", strconv.Itoa(count),
		"-q:v", "5",
		"-f", "image2pipe", "-vcodec", "mjpeg", "pipe:1",
	)
}

func (r *RecorderManager) runFilmstripPass(videoPath string, durationSec float64, count int, keyframeOnly bool) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.ffmpegPath, buildFilmstripArgs(videoPath, durationSec, count, keyframeOnly)...)
	sysbin.HideConsoleWindow(cmd)
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		return nil, fmt.Errorf("failed to extract filmstrip: %v", err)
	}
	frames := splitMJPEGFrames(out)
	if len(frames) == 0 {
		return nil, fmt.Errorf("no filmstrip frames decoded")
	}
	return frames, nil
}

// ExtractFilmstrip mengambil ~count thumbnail 160px dalam satu pass FFmpeg.
// Untuk klip pendek (<= 25s) atau video ber-keyframe jarang (mis. scrcpy), decode penuh
// menghindari kasus hanya 1 frame keluar akibat -skip_frame nokey. Hasil: base64 JPEG.
func (r *RecorderManager) ExtractFilmstrip(videoPath string, durationSec float64, count int) ([]string, error) {
	if r.ffmpegPath == "" {
		return nil, fmt.Errorf("FFmpeg is not available")
	}
	count = min(max(count, 4), 36)
	if durationSec <= 0 {
		durationSec = 1
	}

	if durationSec <= 25 {
		return r.runFilmstripPass(videoPath, durationSec, count, false)
	}

	frames, err := r.runFilmstripPass(videoPath, durationSec, count, true)
	if err != nil || len(frames) < max(4, count/2) {
		if fullFrames, fullErr := r.runFilmstripPass(videoPath, durationSec, count, false); fullErr == nil {
			return fullFrames, nil
		}
		if err != nil {
			return nil, err
		}
	}
	return frames, nil
}
