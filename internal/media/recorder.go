package media

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type RecordingMode string

const (
	RecordDesktop RecordingMode = "desktop"
	RecordMobile  RecordingMode = "mobile"
)

type QualityPreset string

const (
	PresetCompact720p30   QualityPreset = "compact_720p30"
	PresetCompact720p60   QualityPreset = "compact_720p60"
	PresetStandard1080p30 QualityPreset = "standard_1080p30"
	PresetFullHD1080p60   QualityPreset = "fullhd_1080p60"
)

type presetSpec struct {
	Height  int
	FPS     int
	Bitrate string
	MaxRate string
	BufSize string
	CRF     string
}

var presetCatalog = map[QualityPreset]presetSpec{
	PresetCompact720p30: {
		Height:  720,
		FPS:     30,
		Bitrate: "1800k",
		MaxRate: "2500k",
		BufSize: "5000k",
		CRF:     "26",
	},
	PresetCompact720p60: {
		Height:  720,
		FPS:     60,
		Bitrate: "2800k",
		MaxRate: "3800k",
		BufSize: "7600k",
		CRF:     "25",
	},
	PresetStandard1080p30: {
		Height:  1080,
		FPS:     30,
		Bitrate: "3200k",
		MaxRate: "4500k",
		BufSize: "9000k",
		CRF:     "24",
	},
	PresetFullHD1080p60: {
		Height:  1080,
		FPS:     60,
		Bitrate: "4800k",
		MaxRate: "6500k",
		BufSize: "13000k",
		CRF:     "23",
	},
}

type EncoderInfo struct {
	Codec       string `json:"codec"`
	Label       string `json:"label"`
	IsHardware  bool   `json:"isHardware"`
	VAAPIDevice string `json:"vaapiDevice,omitempty"`
}

type RecordingStatus struct {
	Active       bool          `json:"active"`
	Mode         RecordingMode `json:"mode"`
	Preset       QualityPreset `json:"preset"`
	EncoderLabel string        `json:"encoderLabel"`
	OutputPath   string        `json:"outputPath"`
	StartedAt    int64         `json:"startedAt"`
}

type VideoPreviewData struct {
	DurationSec float64  `json:"durationSec"`
	FPS         float64  `json:"fps"`
	Frames      []string `json:"frames"`
}

type VideoPreviewInfo struct {
	DurationSec float64 `json:"durationSec"`
	StreamURL   string  `json:"streamURL"`
}

type RecorderManager struct {
	mu            sync.Mutex
	cmd           *exec.Cmd
	stdin         io.WriteCloser
	stderrBuf     *bytes.Buffer
	cancel        context.CancelFunc
	portalSession *PortalScreenCastSession
	status        RecordingStatus
	ffmpegPath    string
	scrcpyPath    string
	adbPath       string
	activeMobile  string
	usedADBPlain  bool
	cachedEnc     *EncoderInfo

	previewAddr string
	previewOnce sync.Once
	previewFile string
	previewMu   sync.RWMutex
}

func NewRecorderManager(ffmpegPath, scrcpyPath, adbPath string) *RecorderManager {
	rm := &RecorderManager{
		ffmpegPath: ffmpegPath,
		scrcpyPath: scrcpyPath,
		adbPath:    adbPath,
	}
	if ffmpegPath != "" {
		enc := rm.DetectBestEncoder()
		rm.cachedEnc = &enc
	}
	return rm
}

func isWaylandSession() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		return true
	}
	return strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland")
}

func (r *RecorderManager) DetectBestEncoder() EncoderInfo {
	r.mu.Lock()
	if r.cachedEnc != nil {
		enc := *r.cachedEnc
		r.mu.Unlock()
		return enc
	}
	r.mu.Unlock()

	if r.ffmpegPath == "" {
		return EncoderInfo{Codec: "libx264", Label: "Software (libx264 veryfast)", IsHardware: false}
	}

	out, err := exec.Command(r.ffmpegPath, "-hide_banner", "-encoders").Output()
	if err != nil {
		return EncoderInfo{Codec: "libx264", Label: "Software (libx264 veryfast)", IsHardware: false}
	}
	encList := string(out)

	var candidates []EncoderInfo
	switch runtime.GOOS {
	case "darwin":
		candidates = []EncoderInfo{
			{Codec: "h264_videotoolbox", Label: "Apple VideoToolbox (HW)", IsHardware: true},
		}
	case "windows":
		candidates = []EncoderInfo{
			{Codec: "h264_nvenc", Label: "NVIDIA NVENC (HW)", IsHardware: true},
			{Codec: "h264_qsv", Label: "Intel QuickSync QSV (HW)", IsHardware: true},
			{Codec: "h264_amf", Label: "AMD AMF (HW)", IsHardware: true},
		}
	default:
		vaapiDev := findRenderNode()
		candidates = []EncoderInfo{
			{Codec: "h264_nvenc", Label: "NVIDIA NVENC (HW)", IsHardware: true},
			{Codec: "h264_vaapi", Label: "Intel/AMD VAAPI (HW)", IsHardware: true, VAAPIDevice: vaapiDev},
			{Codec: "h264_qsv", Label: "Intel QuickSync QSV (HW)", IsHardware: true, VAAPIDevice: vaapiDev},
			{Codec: "h264_amf", Label: "AMD AMF (HW)", IsHardware: true},
		}
	}

	var chosen EncoderInfo
	found := false
	for _, cand := range candidates {
		if !strings.Contains(encList, cand.Codec) {
			continue
		}
		if (cand.Codec == "h264_vaapi" || cand.Codec == "h264_qsv") && cand.VAAPIDevice == "" {
			continue
		}
		if r.probeEncoder(cand) {
			chosen = cand
			found = true
			break
		}
	}

	if !found {
		chosen = EncoderInfo{
			Codec:      "libx264",
			Label:      "Software (libx264 veryfast)",
			IsHardware: false,
		}
	}

	r.mu.Lock()
	r.cachedEnc = &chosen
	r.mu.Unlock()
	return chosen
}

func findRenderNode() string {
	matches, _ := filepath.Glob("/dev/dri/renderD*")
	if len(matches) > 0 {
		return matches[0]
	}
	return ""
}

func (r *RecorderManager) probeEncoder(enc EncoderInfo) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	var args []string
	switch enc.Codec {
	case "h264_vaapi":
		args = []string{
			"-hide_banner", "-loglevel", "error",
			"-init_hw_device", "vaapi=va:" + enc.VAAPIDevice,
			"-filter_hw_device", "va",
			"-f", "lavfi", "-i", "color=black:s=256x256:d=0.1",
			"-vf", "format=nv12,hwupload",
			"-c:v", "h264_vaapi",
			"-f", "null", "-",
		}
	case "h264_qsv":
		args = []string{
			"-hide_banner", "-loglevel", "error",
			"-init_hw_device", "qsv=hw",
			"-filter_hw_device", "hw",
			"-f", "lavfi", "-i", "color=black:s=256x256:d=0.1",
			"-vf", "format=nv12",
			"-c:v", "h264_qsv",
			"-f", "null", "-",
		}
	default:
		args = []string{
			"-hide_banner", "-loglevel", "error",
			"-f", "lavfi", "-i", "color=black:s=256x256:d=0.1",
			"-c:v", enc.Codec,
			"-f", "null", "-",
		}
	}

	cmd := exec.CommandContext(ctx, r.ffmpegPath, args...)
	return cmd.Run() == nil
}

func (r *RecorderManager) Status() RecordingStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}

func (r *RecorderManager) StartRecording(mode RecordingMode, preset QualityPreset, mobileSerial string) (RecordingStatus, error) {
	r.mu.Lock()
	if r.status.Active {
		st := r.status
		r.mu.Unlock()
		return st, fmt.Errorf("perekaman sedang berjalan")
	}
	r.mu.Unlock()

	spec, ok := presetCatalog[preset]
	if !ok {
		preset = PresetStandard1080p30
		spec = presetCatalog[preset]
	}

	outDir := filepath.Join(os.TempDir(), "tracesnap-recordings")
	_ = os.MkdirAll(outDir, 0o755)
	outFile := filepath.Join(outDir, fmt.Sprintf("tracesnap-%s-%s-%s.mp4", mode, preset, time.Now().Format("20060102-150405")))

	ctx, cancel := context.WithCancel(context.Background())

	var cmd *exec.Cmd
	var encLabel string
	var portalSess *PortalScreenCastSession
	usedADB := false

	switch mode {
	case RecordMobile:
		if mobileSerial == "" {
			cancel()
			return RecordingStatus{}, fmt.Errorf("perangkat Android belum dipilih")
		}
		if r.scrcpyPath != "" {
			maxSize := fmt.Sprintf("%d", spec.Height)
			maxFPS := fmt.Sprintf("%d", spec.FPS)
			cmd = exec.CommandContext(ctx, r.scrcpyPath,
				"-s", mobileSerial,
				"--no-window",
				"--no-audio",
				"--max-size="+maxSize,
				"--max-fps="+maxFPS,
				"--video-bit-rate="+spec.Bitrate,
				"--record="+outFile,
			)
			encLabel = "Zero-Copy H.264 Remux (scrcpy)"
		} else if r.adbPath != "" {
			usedADB = true
			cmd = exec.CommandContext(ctx, r.adbPath,
				"-s", mobileSerial,
				"shell", "screenrecord",
				"--bit-rate", "4000000",
				"/sdcard/tracesnap_tmp.mp4",
			)
			encLabel = "Android Hardware screenrecord"
		} else {
			cancel()
			return RecordingStatus{}, fmt.Errorf("scrcpy maupun adb tidak tersedia untuk merekam layar HP")
		}

	case RecordDesktop:
		enc := r.DetectBestEncoder()

		if isWaylandSession() {
			ps, err := OpenWaylandScreenCast()
			if err != nil {
				cancel()
				return RecordingStatus{}, err
			}
			portalSess = ps

			pwCmd, pwLabel, err := r.buildPipeWirePortalCmd(ctx, ps, enc, spec, outFile)
			if err != nil {
				ps.Close()
				cancel()
				return RecordingStatus{}, err
			}
			cmd = pwCmd
			encLabel = pwLabel
		} else {
			if r.ffmpegPath == "" {
				cancel()
				return RecordingStatus{}, fmt.Errorf("FFmpeg tidak ditemukan di sistem")
			}
			cmd = r.buildDesktopFFmpegCmd(ctx, enc, spec, outFile)
			encLabel = enc.Label
		}

	default:
		cancel()
		return RecordingStatus{}, fmt.Errorf("mode perekaman tidak dikenal: %s", mode)
	}

	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		if portalSess != nil {
			portalSess.Close()
		}
		cancel()
		return RecordingStatus{}, fmt.Errorf("gagal membuat stdin pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		if portalSess != nil {
			portalSess.Close()
		}
		cancel()
		return RecordingStatus{}, fmt.Errorf("gagal memulai perekaman: %w", err)
	}

	r.mu.Lock()
	r.cmd = cmd
	r.stdin = stdinPipe
	r.stderrBuf = &stderrBuf
	r.cancel = cancel
	r.portalSession = portalSess
	r.usedADBPlain = usedADB
	r.activeMobile = mobileSerial
	r.status = RecordingStatus{
		Active:       true,
		Mode:         mode,
		Preset:       preset,
		EncoderLabel: encLabel,
		OutputPath:   outFile,
		StartedAt:    time.Now().UnixMilli(),
	}
	st := r.status
	r.mu.Unlock()

	go func(c *exec.Cmd, ps *PortalScreenCastSession) {
		_ = c.Wait()
		if ps != nil {
			ps.Close()
		}
		r.mu.Lock()
		if r.cmd == c {
			r.status.Active = false
			r.cmd = nil
			r.stdin = nil
			r.cancel = nil
			r.portalSession = nil
		}
		r.mu.Unlock()
	}(cmd, portalSess)

	return st, nil
}

func (r *RecorderManager) buildPipeWirePortalCmd(
	ctx context.Context,
	ps *PortalScreenCastSession,
	enc EncoderInfo,
	spec presetSpec,
	outFile string,
) (*exec.Cmd, string, error) {
	if r.ffmpegPath == "" {
		return nil, "", fmt.Errorf("FFmpeg tidak ditemukan di sistem")
	}

	gstLaunch, err := exec.LookPath("gst-launch-1.0")
	if err != nil {
		return nil, "", fmt.Errorf("gst-launch-1.0 tidak ditemukan di sistem")
	}

	gstInspect, _ := exec.LookPath("gst-inspect-1.0")
	hasPlugin := func(name string) bool {
		if gstInspect == "" {
			return false
		}
		return exec.Command(gstInspect, name).Run() == nil
	}

	if !hasPlugin("pipewiresrc") {
		return nil, "", fmt.Errorf("plugin GStreamer 'pipewiresrc' tidak tersedia")
	}

	bitrateKbps := strings.TrimSuffix(spec.Bitrate, "k")
	if bitrateKbps == "" {
		bitrateKbps = "3200"
	}

	childFD := 3

	var encoderChain string
	var label string

	switch {
	case enc.IsHardware && hasPlugin("vah264enc"):
		encoderChain = fmt.Sprintf(
			"videoconvert ! videoscale ! video/x-raw,height=%d ! vah264enc bitrate=%s key-int-max=%d ! h264parse ! video/x-h264,stream-format=byte-stream",
			spec.Height, bitrateKbps, spec.FPS*2,
		)
		label = "PipeWire Portal + VA-H264 (HW)"

	case enc.IsHardware && hasPlugin("vaapih264enc"):
		encoderChain = fmt.Sprintf(
			"videoconvert ! videoscale ! video/x-raw,height=%d ! vaapipostproc ! vaapih264enc bitrate=%s rate-control=cbr keyframe-period=%d ! h264parse ! video/x-h264,stream-format=byte-stream",
			spec.Height, bitrateKbps, spec.FPS*2,
		)
		label = "PipeWire Portal + VAAPI (HW)"

	case hasPlugin("x264enc"):
		encoderChain = fmt.Sprintf(
			"videoconvert ! videoscale ! video/x-raw,format=I420,height=%d ! x264enc speed-preset=veryfast tune=zerolatency bitrate=%s key-int-max=%d ! h264parse ! video/x-h264,stream-format=byte-stream",
			spec.Height, bitrateKbps, spec.FPS*2,
		)
		label = "PipeWire Portal + x264"

	default:
		return nil, "", fmt.Errorf("tidak ada encoder H.264 GStreamer (vah264enc / vaapih264enc / x264enc) yang tersedia")
	}

	// -use_wallclock_as_timestamps 1 menjaga durasi video akurat sesuai waktu rekaman nyata
	gstCmdStr := fmt.Sprintf(
		`%s -q -e pipewiresrc fd=%d path=%d do-timestamp=true keepalive-time=1000 ! queue max-size-buffers=2 leaky=downstream ! videorate ! video/x-raw,framerate=%d/1 ! %s ! fdsink fd=1 | %s -y -hide_banner -loglevel error -use_wallclock_as_timestamps 1 -f h264 -i pipe:0 -c:v copy -movflags +faststart %q`,
		shellQuote(gstLaunch),
		childFD,
		ps.NodeID,
		spec.FPS,
		encoderChain,
		shellQuote(r.ffmpegPath),
		outFile,
	)

	cmd := exec.CommandContext(ctx, "sh", "-c", gstCmdStr)
	cmd.ExtraFiles = []*os.File{ps.fdFile}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd, label, nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func (r *RecorderManager) StopRecording() (string, error) {
	r.mu.Lock()
	cmd := r.cmd
	stdin := r.stdin
	cancel := r.cancel
	portalSess := r.portalSession
	outPath := r.status.OutputPath
	usedADB := r.usedADBPlain
	serial := r.activeMobile
	stderrBuf := r.stderrBuf
	active := r.status.Active
	r.status.Active = false
	r.cmd = nil
	r.stdin = nil
	r.cancel = nil
	r.portalSession = nil
	r.mu.Unlock()

	if active && cmd != nil {
		if stdin != nil {
			_, _ = stdin.Write([]byte("q\n"))
			_ = stdin.Close()
		}
		if cmd.Process != nil {
			// Kirim SIGINT ke seluruh process group (gst-launch-1.0) agar cepat EOS tanpa menunggu 5 detik
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
			_ = cmd.Process.Signal(os.Interrupt)
		}

		// Tutup portal setelah 150ms agar gst-launch segera menerima EOF dan FFmpeg menulis moov atom
		if portalSess != nil {
			go func(ps *PortalScreenCastSession) {
				time.Sleep(150 * time.Millisecond)
				ps.Close()
			}(portalSess)
		}

		done := make(chan struct{})
		go func() {
			_, _ = cmd.Process.Wait()
			close(done)
		}()

		select {
		case <-done:
		case <-time.After(2500 * time.Millisecond):
			if cancel != nil {
				cancel()
			}
			<-done
		}
	} else if portalSess != nil {
		portalSess.Close()
	}

	if usedADB && r.adbPath != "" && serial != "" {
		rawPull := outPath + ".raw.mp4"
		_ = exec.Command(r.adbPath, "-s", serial, "pull", "/sdcard/tracesnap_tmp.mp4", rawPull).Run()
		_ = exec.Command(r.adbPath, "-s", serial, "shell", "rm", "-f", "/sdcard/tracesnap_tmp.mp4").Run()
		if r.ffmpegPath != "" {
			_ = exec.Command(r.ffmpegPath, "-y", "-i", rawPull, "-c:v", "copy", "-movflags", "+faststart", outPath).Run()
			_ = os.Remove(rawPull)
		} else {
			_ = os.Rename(rawPull, outPath)
		}
	}

	info, err := os.Stat(outPath)
	if err != nil || info.Size() == 0 {
		errDetail := ""
		if stderrBuf != nil {
			lines := strings.Split(strings.TrimSpace(stderrBuf.String()), "\n")
			if len(lines) > 3 {
				lines = lines[len(lines)-3:]
			}
			errDetail = strings.Join(lines, " | ")
		}
		return "", fmt.Errorf("video gagal direkam: %s", errDetail)
	}

	return outPath, nil
}

// PrepareVideoPreview menyiapkan URL HTTP MJPEG stream 15 FPS dan mengembalikan durasi video
func (r *RecorderManager) PrepareVideoPreview(videoPath string) (VideoPreviewInfo, error) {
	if r.ffmpegPath == "" {
		return VideoPreviewInfo{}, fmt.Errorf("FFmpeg tidak tersedia")
	}
	if _, err := os.Stat(videoPath); err != nil {
		return VideoPreviewInfo{}, fmt.Errorf("file video tidak ditemukan: %w", err)
	}

	probeCmd := exec.Command(r.ffmpegPath, "-hide_banner", "-i", videoPath)
	var probeOut bytes.Buffer
	probeCmd.Stderr = &probeOut
	_ = probeCmd.Run()

	durationSec := parseFFmpegDuration(probeOut.String())
	if durationSec <= 0 {
		durationSec = 1.0
	}

	r.previewMu.Lock()
	r.previewFile = videoPath
	r.previewMu.Unlock()

	r.ensurePreviewServer()

	return VideoPreviewInfo{
		DurationSec: durationSec,
		StreamURL:   fmt.Sprintf("http://%s/stream", r.previewAddr),
	}, nil
}

func (r *RecorderManager) ensurePreviewServer() {
	r.previewOnce.Do(func() {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return
		}
		r.previewAddr = ln.Addr().String()

		mux := http.NewServeMux()
		mux.HandleFunc("/stream", r.handleMJPEGStream)
		mux.HandleFunc("/frame", r.handleSingleFrame)

		srv := &http.Server{Handler: mux}
		go func() {
			_ = srv.Serve(ln)
		}()
	})
}

// handleMJPEGStream men-stream video MP4 menjadi MJPEG 15 FPS langsung ke tag <img> tanpa beban RAM Base64
func (r *RecorderManager) handleMJPEGStream(w http.ResponseWriter, req *http.Request) {
	r.previewMu.RLock()
	videoPath := r.previewFile
	r.previewMu.RUnlock()

	if videoPath == "" || r.ffmpegPath == "" {
		http.Error(w, "no video", http.StatusNotFound)
		return
	}

	startSec := 0.0
	if s := req.URL.Query().Get("start"); s != "" {
		if parsed, err := strconv.ParseFloat(s, 64); err == nil && parsed >= 0 {
			startSec = parsed
		}
	}

	const boundary = "tracesnapmjpegboundary"
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary="+boundary)
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Connection", "close")

	ctx := req.Context()
	// -re memastikan FFmpeg memancarkan frame sesuai kecepatan waktu nyata (15 FPS)
	cmd := exec.CommandContext(ctx, r.ffmpegPath,
		"-hide_banner", "-loglevel", "error",
		"-re",
		"-ss", fmt.Sprintf("%.3f", startSec),
		"-i", videoPath,
		"-vf", "fps=15,scale=960:-2",
		"-q:v", "6",
		"-f", "image2pipe",
		"-vcodec", "mjpeg",
		"pipe:1",
	)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	if err := cmd.Start(); err != nil {
		return
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 32*1024)
	var acc []byte

	for {
		n, readErr := stdout.Read(buf)
		if n > 0 {
			acc = append(acc, buf[:n]...)
			for {
				soi := bytes.Index(acc, []byte{0xFF, 0xD8})
				if soi == -1 {
					acc = nil
					break
				}
				if soi > 0 {
					acc = acc[soi:]
				}
				eoi := bytes.Index(acc[2:], []byte{0xFF, 0xD9})
				if eoi == -1 {
					break
				}
				frameEnd := eoi + 4
				frame := acc[:frameEnd]

				header := fmt.Sprintf("--%s\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", boundary, len(frame))
				if _, err := io.WriteString(w, header); err != nil {
					return
				}
				if _, err := w.Write(frame); err != nil {
					return
				}
				if _, err := io.WriteString(w, "\r\n"); err != nil {
					return
				}
				if flusher != nil {
					flusher.Flush()
				}

				acc = acc[frameEnd:]
			}
		}
		if readErr != nil {
			break
		}
	}
}

// handleSingleFrame merender 1 frame JPEG spesifik saat video di-pause atau slider digeser
func (r *RecorderManager) handleSingleFrame(w http.ResponseWriter, req *http.Request) {
	r.previewMu.RLock()
	videoPath := r.previewFile
	r.previewMu.RUnlock()

	if videoPath == "" || r.ffmpegPath == "" {
		http.Error(w, "no video", http.StatusNotFound)
		return
	}

	atSec := 0.0
	if s := req.URL.Query().Get("at"); s != "" {
		if parsed, err := strconv.ParseFloat(s, 64); err == nil && parsed >= 0 {
			atSec = parsed
		}
	}

	cmd := exec.CommandContext(req.Context(), r.ffmpegPath,
		"-hide_banner", "-loglevel", "error",
		"-ss", fmt.Sprintf("%.3f", atSec),
		"-i", videoPath,
		"-frames:v", "1",
		"-vf", "scale=960:-2",
		"-q:v", "5",
		"-f", "image2pipe",
		"-vcodec", "mjpeg",
		"pipe:1",
	)
	jpegBytes, err := cmd.Output()

	// Jika atSec tepat di EOF sehingga 0 frame terbaca, ambil frame terakhir (-sseof -0.1)
	if err != nil || len(jpegBytes) == 0 {
		fallbackCmd := exec.CommandContext(req.Context(), r.ffmpegPath,
			"-hide_banner", "-loglevel", "error",
			"-sseof", "-0.1",
			"-i", videoPath,
			"-frames:v", "1",
			"-vf", "scale=960:-2",
			"-q:v", "5",
			"-f", "image2pipe",
			"-vcodec", "mjpeg",
			"pipe:1",
		)
		jpegBytes, err = fallbackCmd.Output()
		if err != nil || len(jpegBytes) == 0 {
			http.Error(w, "frame error", http.StatusInternalServerError)
			return
		}
	}

	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(jpegBytes)
}

// ExtractVideoPreview membaca durasi MP4 dan mengekstrak maksimal 24 frame ringan agar WebKitGTK tidak hang
func (r *RecorderManager) ExtractVideoPreview(videoPath string) (VideoPreviewData, error) {
	if r.ffmpegPath == "" {
		return VideoPreviewData{}, fmt.Errorf("FFmpeg tidak tersedia")
	}
	if _, err := os.Stat(videoPath); err != nil {
		return VideoPreviewData{}, fmt.Errorf("file video tidak ditemukan: %w", err)
	}

	probeCmd := exec.Command(r.ffmpegPath, "-hide_banner", "-i", videoPath)
	var probeOut bytes.Buffer
	probeCmd.Stderr = &probeOut
	_ = probeCmd.Run()

	durationSec := parseFFmpegDuration(probeOut.String())
	if durationSec <= 0 {
		durationSec = 1.0
	}

	// Batasi maksimal 24 frame beresolusi 640px lebar agar IPC & WebKitGTK tetap ringan dan responsif
	maxFrames := 24.0
	sampleFPS := 2.0
	if durationSec*sampleFPS > maxFrames {
		sampleFPS = maxFrames / durationSec
	}
	if sampleFPS < 0.25 {
		sampleFPS = 0.25
	}

	vf := fmt.Sprintf("fps=%.4f,scale=640:-2", sampleFPS)
	cmd := exec.Command(r.ffmpegPath,
		"-hide_banner", "-loglevel", "error",
		"-i", videoPath,
		"-vf", vf,
		"-frames:v", "24",
		"-q:v", "8",
		"-f", "image2pipe",
		"-vcodec", "mjpeg",
		"pipe:1",
	)
	rawMJPEG, err := cmd.Output()
	if err != nil || len(rawMJPEG) == 0 {
		return VideoPreviewData{}, fmt.Errorf("gagal mengekstrak frame pratinjau: %w", err)
	}

	frames := splitMJPEGFrames(rawMJPEG)
	if len(frames) == 0 {
		return VideoPreviewData{}, fmt.Errorf("tidak ada frame terbaca dari hasil rekaman")
	}

	return VideoPreviewData{
		DurationSec: durationSec,
		FPS:         sampleFPS,
		Frames:      frames,
	}, nil
}

func parseFFmpegDuration(stderrText string) float64 {
	idx := strings.Index(stderrText, "Duration:")
	if idx == -1 {
		return 0
	}
	sub := stderrText[idx+len("Duration:"):]
	commaIdx := strings.Index(sub, ",")
	if commaIdx != -1 {
		sub = sub[:commaIdx]
	}
	parts := strings.Split(strings.TrimSpace(sub), ":")
	if len(parts) != 3 {
		return 0
	}
	h, _ := strconv.ParseFloat(parts[0], 64)
	m, _ := strconv.ParseFloat(parts[1], 64)
	s, _ := strconv.ParseFloat(parts[2], 64)
	return h*3600 + m*60 + s
}

func splitMJPEGFrames(data []byte) []string {
	var frames []string
	start := -1
	for i := 0; i < len(data)-1; i++ {
		if data[i] == 0xFF && data[i+1] == 0xD8 {
			start = i
		} else if data[i] == 0xFF && data[i+1] == 0xD9 && start != -1 {
			chunk := data[start : i+2]
			frames = append(frames, base64.StdEncoding.EncodeToString(chunk))
			start = -1
		}
	}
	return frames
}

func (r *RecorderManager) buildDesktopFFmpegCmd(ctx context.Context, enc EncoderInfo, spec presetSpec, outFile string) *exec.Cmd {
	fpsStr := fmt.Sprintf("%d", spec.FPS)
	gopStr := fmt.Sprintf("%d", spec.FPS*2)

	var inputArgs []string
	switch runtime.GOOS {
	case "linux":
		display := os.Getenv("DISPLAY")
		if display == "" {
			display = ":0"
		}
		inputArgs = []string{"-f", "x11grab", "-framerate", fpsStr, "-i", display}
	case "windows":
		inputArgs = []string{"-f", "gdigrab", "-framerate", fpsStr, "-i", "desktop"}
	default:
		inputArgs = []string{"-f", "avfoundation", "-framerate", fpsStr, "-i", "1:none"}
	}

	var args []string
	args = append(args, "-y")

	switch enc.Codec {
	case "h264_vaapi":
		vf := fmt.Sprintf("format=nv12,hwupload,scale_vaapi=w=-2:h=%d", spec.Height)
		args = append(args,
			"-init_hw_device", "vaapi=va:"+enc.VAAPIDevice,
			"-filter_hw_device", "va",
		)
		args = append(args, inputArgs...)
		args = append(args,
			"-vf", vf,
			"-c:v", "h264_vaapi",
			"-b:v", spec.Bitrate,
			"-maxrate", spec.MaxRate,
			"-bufsize", spec.BufSize,
			"-g", gopStr,
			"-movflags", "+faststart",
			outFile,
		)

	case "h264_nvenc":
		vf := fmt.Sprintf("scale=-2:%d:flags=lanczos,format=yuv420p", spec.Height)
		args = append(args, inputArgs...)
		args = append(args,
			"-vf", vf,
			"-c:v", "h264_nvenc",
			"-preset", "p4",
			"-rc", "vbr",
			"-cq", spec.CRF,
			"-b:v", spec.Bitrate,
			"-maxrate", spec.MaxRate,
			"-bufsize", spec.BufSize,
			"-g", gopStr,
			"-movflags", "+faststart",
			outFile,
		)

	case "h264_qsv":
		vf := fmt.Sprintf("scale=-2:%d,format=nv12", spec.Height)
		args = append(args, inputArgs...)
		args = append(args,
			"-vf", vf,
			"-c:v", "h264_qsv",
			"-preset", "veryfast",
			"-global_quality", spec.CRF,
			"-b:v", spec.Bitrate,
			"-maxrate", spec.MaxRate,
			"-bufsize", spec.BufSize,
			"-g", gopStr,
			"-movflags", "+faststart",
			outFile,
		)

	case "h264_amf":
		vf := fmt.Sprintf("scale=-2:%d:flags=lanczos,format=yuv420p", spec.Height)
		args = append(args, inputArgs...)
		args = append(args,
			"-vf", vf,
			"-c:v", "h264_amf",
			"-quality", "speed",
			"-rc", "vbr_latency",
			"-b:v", spec.Bitrate,
			"-maxrate", spec.MaxRate,
			"-bufsize", spec.BufSize,
			"-g", gopStr,
			"-movflags", "+faststart",
			outFile,
		)

	case "h264_videotoolbox":
		vf := fmt.Sprintf("scale=-2:%d:flags=lanczos,format=yuv420p", spec.Height)
		args = append(args, inputArgs...)
		args = append(args,
			"-vf", vf,
			"-c:v", "h264_videotoolbox",
			"-b:v", spec.Bitrate,
			"-maxrate", spec.MaxRate,
			"-bufsize", spec.BufSize,
			"-g", gopStr,
			"-movflags", "+faststart",
			outFile,
		)

	default:
		vf := fmt.Sprintf("scale=-2:%d:flags=lanczos,format=yuv420p", spec.Height)
		args = append(args, inputArgs...)
		args = append(args,
			"-vf", vf,
			"-c:v", "libx264",
			"-preset", "veryfast",
			"-tune", "zerolatency",
			"-crf", spec.CRF,
			"-maxrate", spec.MaxRate,
			"-bufsize", spec.BufSize,
			"-g", gopStr,
			"-movflags", "+faststart",
			outFile,
		)
	}

	return exec.CommandContext(ctx, r.ffmpegPath, args...)
}

func SaveRecordingTo(srcPath, destPath string) error {
	if strings.TrimSpace(srcPath) == "" || strings.TrimSpace(destPath) == "" {
		return fmt.Errorf("path sumber atau tujuan kosong")
	}
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return err
	}
	return os.WriteFile(destPath, data, 0o644)
}
