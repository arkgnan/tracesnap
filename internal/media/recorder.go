package media

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"image/jpeg"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"tracesnap/internal/protocol"
	"tracesnap/internal/sysbin"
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
	Height        int
	FPS           int
	Bitrate       string
	MobileBitrate string
	MaxRate       string
	BufSize       string
	CRF           string
}

var presetCatalog = map[QualityPreset]presetSpec{
	PresetCompact720p30: {
		Height:        720,
		FPS:           30,
		Bitrate:       "1800k",
		MobileBitrate: "1600k",
		MaxRate:       "2500k",
		BufSize:       "5000k",
		CRF:           "26",
	},
	PresetCompact720p60: {
		Height:        720,
		FPS:           60,
		Bitrate:       "2800k",
		MobileBitrate: "2400k",
		MaxRate:       "3800k",
		BufSize:       "7600k",
		CRF:           "25",
	},
	PresetStandard1080p30: {
		Height:        1080,
		FPS:           30,
		Bitrate:       "3200k",
		MobileBitrate: "3000k",
		MaxRate:       "4500k",
		BufSize:       "9000k",
		CRF:           "24",
	},
	PresetFullHD1080p60: {
		Height:        1080,
		FPS:           60,
		Bitrate:       "4800k",
		MobileBitrate: "4500k",
		MaxRate:       "6500k",
		BufSize:       "13000k",
		CRF:           "23",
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

type VideoPreviewInfo struct {
	DurationSec float64    `json:"durationSec"`
	StreamURL   string     `json:"streamURL"`
	VideoURL    string     `json:"videoURL"`
	PreferMJPEG bool       `json:"preferMJPEG"`
	Probe       VideoProbe `json:"probe"`
}

type ScreencastSource interface {
	ActiveEngine() string
	StartScreencast(opts protocol.ScreencastOptions, onFrame func(jpegData []byte)) error
	StopScreencast() error
}

type RecorderManager struct {
	mu             sync.Mutex
	starting       bool
	cmd            *exec.Cmd
	procDone       chan struct{}
	stdin          io.WriteCloser
	stderrBuf      *bytes.Buffer
	cancel         context.CancelFunc
	portalSession  *PortalScreenCastSession
	screencast     ScreencastSource
	usedScreencast bool
	stopPacerFn    func()
	pacerDone      chan struct{}
	status         RecordingStatus
	ffmpegPath     string
	scrcpyPath     string
	adbPath          string
	activeMobile     string
	usedADBPlain     bool
	usedScrcpyMKV    bool
	cachedEnc        *EncoderInfo
	onUnexpectedStop func(reason string)

	previewAddr   string
	previewToken  string
	previewSrv    *http.Server
	previewOnce   sync.Once
	previewFile   string
	previewMu     sync.RWMutex
	frameCancelMu sync.Mutex
	frameCancel   context.CancelFunc
}

func randomPreviewToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("ts-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

func (r *RecorderManager) SetScreencastSource(src ScreencastSource) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.screencast = src
}

func (r *RecorderManager) SetUnexpectedStopHandler(fn func(reason string)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onUnexpectedStop = fn
}

func NewRecorderManager(ffmpegPath, scrcpyPath, adbPath string) *RecorderManager {
	go sweepStaleRecordings(filepath.Join(os.TempDir(), "tracesnap-recordings"), 12*time.Hour)
	// Deteksi encoder dijalankan secara lazy (saat GetActiveEncoder / StartRecording)
	// agar startup jendela utama tetap instan (< 800 ms).
	return &RecorderManager{
		ffmpegPath:   ffmpegPath,
		scrcpyPath:   scrcpyPath,
		adbPath:      adbPath,
		previewToken: randomPreviewToken(),
	}
}

func sweepStaleRecordings(dir string, maxAge time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

func (r *RecorderManager) UpdatePaths(ffmpegPath, scrcpyPath, adbPath string) {
	r.mu.Lock()
	if ffmpegPath != "" && ffmpegPath != r.ffmpegPath {
		r.ffmpegPath = ffmpegPath
		r.cachedEnc = nil
	}
	if scrcpyPath != "" {
		r.scrcpyPath = scrcpyPath
	}
	if adbPath != "" {
		r.adbPath = adbPath
	}
	r.mu.Unlock()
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
		cands := softwareEncoderCandidates(runtime.GOOS)
		return cands[0]
	}

	encList := r.listEncoders()
	if encList == "" {
		cands := softwareEncoderCandidates(runtime.GOOS)
		return cands[0]
	}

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
		if !strings.Contains(encList, " "+cand.Codec+" ") {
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
		chosen = r.pickSoftwareEncoder(encList, r.probeEncoder)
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
	sysbin.HideConsoleWindow(cmd)
	return cmd.Run() == nil
}

func (r *RecorderManager) Status() RecordingStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}

func (r *RecorderManager) StartRecording(mode RecordingMode, preset QualityPreset, mobileSerial string) (RecordingStatus, error) {
	r.mu.Lock()
	if r.status.Active || r.starting {
		st := r.status
		r.mu.Unlock()
		return st, fmt.Errorf("perekaman sedang berjalan")
	}
	r.starting = true
	scSource := r.screencast
	r.mu.Unlock()

	clearStarting := true
	defer func() {
		if clearStarting {
			r.mu.Lock()
			r.starting = false
			r.mu.Unlock()
		}
	}()

	spec, ok := presetCatalog[preset]
	if !ok {
		preset = PresetStandard1080p30
		spec = presetCatalog[preset]
	}

	outDir := filepath.Join(os.TempDir(), "tracesnap-recordings")
	_ = os.MkdirAll(outDir, 0o700)
	outFile := filepath.Join(outDir, fmt.Sprintf("tracesnap-%s-%s-%s.mp4", mode, preset, time.Now().Format("20060102-150405")))

	ctx, cancel := context.WithCancel(context.Background())

	var cmd *exec.Cmd
	var encLabel string
	var portalSess *PortalScreenCastSession
	var stdinPipe io.WriteCloser
	var stderrBufPtr *bytes.Buffer
	var stopPacerFn func()
	var pacerDone chan struct{}
	usedADB := false
	usedSC := false
	usedMKV := false

	switch mode {
	case RecordMobile:
		if mobileSerial == "" {
			cancel()
			return RecordingStatus{}, fmt.Errorf("perangkat Android belum dipilih")
		}
		mobBitrate := spec.MobileBitrate
		if mobBitrate == "" {
			mobBitrate = spec.Bitrate
		}
		if r.scrcpyPath != "" {
			curW, curH, _, _ := detectMobileDisplay(ctx, r.adbPath, mobileSerial)
			scrcpyMaxSize, _ := computeMobileRecordSizing(curW, curH, spec.Height)
			maxFPS := fmt.Sprintf("%d", spec.FPS)
			recTarget := outFile
			if r.ffmpegPath != "" {
				// Rekam ke kontainer Matroska (.mkv) agar tahan terhadap penghentian paksa (mis. di Windows)
				// lalu di-remux instan (0% CPU copy) menjadi MP4 +faststart saat StopRecording.
				recTarget = outFile + ".raw.mkv"
				usedMKV = true
			}
			args := []string{
				"-s", mobileSerial,
				"--no-window",
				"--no-audio",
			}
			if scrcpyMaxSize > 0 {
				args = append(args, "--max-size="+strconv.Itoa(scrcpyMaxSize))
			}
			args = append(args,
				"--max-fps="+maxFPS,
				"--video-bit-rate="+mobBitrate,
				"--record="+recTarget,
			)
			cmd = exec.CommandContext(ctx, r.scrcpyPath, args...)
			if r.adbPath != "" {
				cmd.Env = append(os.Environ(), "ADB="+r.adbPath)
			}
			encLabel = "Zero-Copy H.264 Remux (scrcpy)"
		} else if r.adbPath != "" {
			usedADB = true
			curW, curH, _, _ := detectMobileDisplay(ctx, r.adbPath, mobileSerial)
			_, srSize := computeMobileRecordSizing(curW, curH, spec.Height)
			bpsStr := "3000000"
			if kbps, parseErr := strconv.Atoi(strings.TrimSuffix(mobBitrate, "k")); parseErr == nil && kbps > 0 {
				bpsStr = strconv.Itoa(kbps * 1000)
			}
			args := []string{"-s", mobileSerial, "shell", "screenrecord"}
			if srSize != "" {
				args = append(args, "--size", srSize)
			}
			args = append(args, "--bit-rate", bpsStr, "/sdcard/tracesnap_tmp.mp4")
			cmd = exec.CommandContext(ctx, r.adbPath, args...)
			encLabel = "Android Hardware screenrecord"
		} else {
			cancel()
			return RecordingStatus{}, fmt.Errorf("scrcpy maupun adb tidak tersedia untuk merekam layar HP")
		}

	case RecordDesktop:
		enc := r.DetectBestEncoder()

		// Gunakan CDP Page.startScreencast untuk sesi Chromium (termasuk di Linux Wayland)
		// agar bebas dari ketergantungan wl-screenrec / gst-launch-1.0 / izin portal OS.
		if scSource != nil && scSource.ActiveEngine() == "chromium" {
			if r.ffmpegPath == "" {
				cancel()
				return RecordingStatus{}, fmt.Errorf("FFmpeg tidak ditemukan di sistem")
			}
			scCmd, scStdin, scStderr, scStopFn, scDone, err := r.startCDPScreencast(ctx, scSource, enc, spec, outFile)
			if err != nil {
				cancel()
				return RecordingStatus{}, err
			}
			cmd = scCmd
			stdinPipe = scStdin
			stderrBufPtr = scStderr
			stopPacerFn = scStopFn
			pacerDone = scDone
			usedSC = true
			encLabel = "CDP Screencast • " + enc.Label
		} else if isWaylandSession() {
			// Metode fallback khusus Linux Wayland ketika sesi aktif bukan Chromium (misal Firefox/Zen Desktop)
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

	if !usedSC {
		sysbin.HideConsoleWindow(cmd)
		var stderrBuf bytes.Buffer
		cmd.Stderr = &stderrBuf
		stderrBufPtr = &stderrBuf

		pipe, err := cmd.StdinPipe()
		if err != nil {
			if portalSess != nil {
				portalSess.Close()
			}
			cancel()
			return RecordingStatus{}, fmt.Errorf("gagal membuat stdin pipe: %w", err)
		}
		stdinPipe = pipe

		if err := cmd.Start(); err != nil {
			if portalSess != nil {
				portalSess.Close()
			}
			cancel()
			return RecordingStatus{}, fmt.Errorf("gagal memulai perekaman: %w", err)
		}
	}

	procDone := make(chan struct{})

	r.mu.Lock()
	clearStarting = false
	r.starting = false
	r.cmd = cmd
	r.procDone = procDone
	r.stdin = stdinPipe
	r.stderrBuf = stderrBufPtr
	r.cancel = cancel
	r.portalSession = portalSess
	r.usedScreencast = usedSC
	r.usedScrcpyMKV = usedMKV
	r.stopPacerFn = stopPacerFn
	r.pacerDone = pacerDone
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

	go func(c *exec.Cmd, ps *PortalScreenCastSession, doneCh chan struct{}, isSC bool, stopFn func(), sc SrcStopper, errBuf *bytes.Buffer) {
		waitErr := c.Wait()
		close(doneCh)
		if isSC {
			if stopFn != nil {
				stopFn()
			}
			if sc != nil {
				_ = sc.StopScreencast()
			}
		}
		if ps != nil {
			ps.Close()
		}
		var unexpectedCb func(string)
		var unexpectedReason string
		r.mu.Lock()
		if r.cmd == c {
			r.status.Active = false
			r.cmd = nil
			r.procDone = nil
			r.stdin = nil
			r.cancel = nil
			r.portalSession = nil
			r.usedScreencast = false
			r.usedScrcpyMKV = false
			r.stopPacerFn = nil
			r.pacerDone = nil
			unexpectedCb = r.onUnexpectedStop
			unexpectedReason = "Proses perekaman berhenti mendadak"
			if errBuf != nil {
				if detail := lastStderrLines(errBuf.String(), 2); detail != "" {
					unexpectedReason += ": " + detail
				}
			} else if waitErr != nil {
				unexpectedReason += ": " + waitErr.Error()
			}
		}
		r.mu.Unlock()
		if unexpectedCb != nil {
			unexpectedCb(unexpectedReason)
		}
	}(cmd, portalSess, procDone, usedSC, stopPacerFn, scSource, stderrBufPtr)

	return st, nil
}

func lastStderrLines(raw string, maxLines int) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	lines := strings.Split(trimmed, "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, " | ")
}

type SrcStopper interface {
	StopScreencast() error
}

func (r *RecorderManager) startCDPScreencast(
	ctx context.Context,
	scSource ScreencastSource,
	enc EncoderInfo,
	spec presetSpec,
	outFile string,
) (*exec.Cmd, io.WriteCloser, *bytes.Buffer, func(), chan struct{}, error) {
	maxW, maxH, quality := 1920, 1080, 86
	if spec.Height <= 720 {
		maxW, maxH, quality = 1280, 720, 82
	}

	var frameMu sync.RWMutex
	var latestFrame []byte
	firstFrameCh := make(chan []byte, 1)
	var gotFirst atomic.Bool

	err := scSource.StartScreencast(protocol.ScreencastOptions{
		Format:        "jpeg",
		Quality:       quality,
		MaxWidth:      maxW,
		MaxHeight:     maxH,
		EveryNthFrame: 1,
	}, func(jpegData []byte) {
		copied := make([]byte, len(jpegData))
		copy(copied, jpegData)
		frameMu.Lock()
		latestFrame = copied
		frameMu.Unlock()

		if gotFirst.CompareAndSwap(false, true) {
			firstFrameCh <- copied
		}
	})
	if err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("gagal memulai CDP Page.startScreencast: %w", err)
	}

	var firstFrame []byte
	select {
	case firstFrame = <-firstFrameCh:
	case <-time.After(3 * time.Second):
		_ = scSource.StopScreencast()
		return nil, nil, nil, nil, nil, fmt.Errorf("timeout menunggu frame pertama dari CDP Page.startScreencast")
	case <-ctx.Done():
		_ = scSource.StopScreencast()
		return nil, nil, nil, nil, nil, ctx.Err()
	}

	outW, outH := maxW, maxH
	if cfg, decErr := jpeg.DecodeConfig(bytes.NewReader(firstFrame)); decErr == nil && cfg.Width > 0 && cfg.Height > 0 {
		outW, outH = cfg.Width, cfg.Height
		if outH > spec.Height {
			outW = int(math.Round(float64(outW) * float64(spec.Height) / float64(outH)))
			outH = spec.Height
		}
	}
	outW = max(2, (outW/2)*2)
	outH = max(2, (outH/2)*2)

	cmd := r.buildScreencastFFmpegCmd(ctx, enc, spec, outW, outH, outFile)
	setProcessGroup(cmd)
	sysbin.HideConsoleWindow(cmd)

	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		_ = scSource.StopScreencast()
		return nil, nil, nil, nil, nil, fmt.Errorf("gagal membuat stdin pipe FFmpeg: %w", err)
	}

	if err := cmd.Start(); err != nil {
		_ = scSource.StopScreencast()
		return nil, nil, nil, nil, nil, fmt.Errorf("gagal menjalankan FFmpeg screencast: %w", err)
	}

	stopCh := make(chan struct{})
	var stopOnce sync.Once
	stopFn := func() {
		stopOnce.Do(func() {
			close(stopCh)
		})
	}
	pacerDone := make(chan struct{})

	go func() {
		defer close(pacerDone)
		fps := spec.FPS
		if fps <= 0 {
			fps = 30
		}
		ticker := time.NewTicker(time.Second / time.Duration(fps))
		defer ticker.Stop()

		if _, writeErr := stdinPipe.Write(firstFrame); writeErr != nil {
			return
		}

		for {
			select {
			case <-stopCh:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				frameMu.RLock()
				frame := latestFrame
				frameMu.RUnlock()
				if len(frame) > 0 {
					if _, writeErr := stdinPipe.Write(frame); writeErr != nil {
						return
					}
				}
			}
		}
	}()

	return cmd, stdinPipe, &stderrBuf, stopFn, pacerDone, nil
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

	evenH := max(2, (spec.Height/2)*2)
	var encoderChain string
	var label string

	switch {
	case enc.IsHardware && hasPlugin("vah264enc"):
		encoderChain = fmt.Sprintf(
			"videoconvert ! videoscale ! video/x-raw,width=(int)[2,4096,2],height=%d ! vah264enc bitrate=%s key-int-max=%d ! h264parse ! video/x-h264,stream-format=byte-stream",
			evenH, bitrateKbps, spec.FPS*2,
		)
		label = "PipeWire Portal + VA-H264 (HW)"

	case enc.IsHardware && hasPlugin("vaapih264enc"):
		encoderChain = fmt.Sprintf(
			"videoconvert ! videoscale ! video/x-raw,width=(int)[2,4096,2],height=%d ! vaapipostproc ! vaapih264enc bitrate=%s rate-control=cbr keyframe-period=%d ! h264parse ! video/x-h264,stream-format=byte-stream",
			evenH, bitrateKbps, spec.FPS*2,
		)
		label = "PipeWire Portal + VAAPI (HW)"

	case hasPlugin("x264enc"):
		encoderChain = fmt.Sprintf(
			"videoconvert ! videoscale ! video/x-raw,format=I420,width=(int)[2,4096,2],height=%d ! x264enc speed-preset=veryfast tune=zerolatency bitrate=%s key-int-max=%d ! h264parse ! video/x-h264,stream-format=byte-stream",
			evenH, bitrateKbps, spec.FPS*2,
		)
		label = "PipeWire Portal + x264"

	default:
		return nil, "", fmt.Errorf("tidak ada encoder H.264 GStreamer (vah264enc / vaapih264enc / x264enc) yang tersedia")
	}

	// Subshell ffmpeg mengabaikan SIGINT (trap '' INT) agar gst-launch -e mengirim EOS bersih ke pipe:0
	// sehingga FFmpeg sempat menulis atom moov (+faststart) sebelum keluar.
	gstCmdStr := fmt.Sprintf(
		`%s -q -e pipewiresrc fd=%d path=%d do-timestamp=true keepalive-time=1000 ! queue max-size-buffers=2 leaky=downstream ! videorate ! video/x-raw,framerate=%d/1 ! %s ! fdsink fd=1 | (trap '' INT; exec %s -y -hide_banner -loglevel error -use_wallclock_as_timestamps 1 -f h264 -i pipe:0 -c:v copy -movflags +faststart %q)`,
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
	setProcessGroup(cmd)
	return cmd, label, nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func (r *RecorderManager) StopRecording() (string, error) {
	r.mu.Lock()
	cmd := r.cmd
	procDone := r.procDone
	stdin := r.stdin
	cancel := r.cancel
	portalSess := r.portalSession
	scSource := r.screencast
	usedSC := r.usedScreencast
	usedMKV := r.usedScrcpyMKV
	stopPacerFn := r.stopPacerFn
	pacerDone := r.pacerDone
	outPath := r.status.OutputPath
	usedADB := r.usedADBPlain
	serial := r.activeMobile
	stderrBuf := r.stderrBuf
	active := r.status.Active
	r.status.Active = false
	r.cmd = nil
	r.procDone = nil
	r.stdin = nil
	r.cancel = nil
	r.portalSession = nil
	r.usedScreencast = false
	r.usedScrcpyMKV = false
	r.stopPacerFn = nil
	r.pacerDone = nil
	r.mu.Unlock()

	if active && cmd != nil {
		if usedSC {
			if stopPacerFn != nil {
				stopPacerFn()
			}
			if pacerDone != nil {
				<-pacerDone
			}
			if scSource != nil {
				_ = scSource.StopScreencast()
			}
			if stdin != nil {
				_ = stdin.Close()
			}
			if procDone != nil {
				select {
				case <-procDone:
				case <-time.After(4 * time.Second):
					killProcessGroup(cmd)
					if cancel != nil {
						cancel()
					}
					<-procDone
				}
			}
		} else {
			if stdin != nil {
				_, _ = stdin.Write([]byte("q\n"))
				_ = stdin.Close()
			}
			if cmd.Process != nil {
				// Kirim SIGINT ke seluruh process group (gst-launch-1.0) agar cepat EOS tanpa menunggu 5 detik
				killProcessGroup(cmd)
				_ = cmd.Process.Signal(os.Interrupt)
			}

			// Tutup portal setelah 150ms agar gst-launch segera menerima EOF dan FFmpeg menulis moov atom
			if portalSess != nil {
				go func(ps *PortalScreenCastSession) {
					time.Sleep(150 * time.Millisecond)
					ps.Close()
				}(portalSess)
			}

			if procDone != nil {
				select {
				case <-procDone:
				case <-time.After(2500 * time.Millisecond):
					if cancel != nil {
						cancel()
					}
					<-procDone
				}
			}
		}
	} else if portalSess != nil {
		portalSess.Close()
	}

	if usedMKV && r.ffmpegPath != "" && outPath != "" {
		rawMKV := outPath + ".raw.mkv"
		if stInfo, stErr := os.Stat(rawMKV); stErr == nil && stInfo.Size() > 0 {
			remuxCmd := exec.Command(r.ffmpegPath, "-y", "-hide_banner", "-loglevel", "error", "-i", rawMKV, "-c:v", "copy", "-movflags", "+faststart", outPath)
			sysbin.HideConsoleWindow(remuxCmd)
			if err := remuxCmd.Run(); err == nil {
				_ = os.Remove(rawMKV)
			} else {
				_ = os.Rename(rawMKV, outPath)
			}
		}
	}

	if usedADB && r.adbPath != "" && serial != "" {
		rawPull := outPath + ".raw.mp4"
		pullCmd := exec.Command(r.adbPath, "-s", serial, "pull", "/sdcard/tracesnap_tmp.mp4", rawPull)
		sysbin.HideConsoleWindow(pullCmd)
		_ = pullCmd.Run()
		rmCmd := exec.Command(r.adbPath, "-s", serial, "shell", "rm", "-f", "/sdcard/tracesnap_tmp.mp4")
		sysbin.HideConsoleWindow(rmCmd)
		_ = rmCmd.Run()
		if r.ffmpegPath != "" {
			remuxCmd := exec.Command(r.ffmpegPath, "-y", "-i", rawPull, "-c:v", "copy", "-movflags", "+faststart", outPath)
			sysbin.HideConsoleWindow(remuxCmd)
			_ = remuxCmd.Run()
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

// PrepareVideoPreview menyiapkan URL <video> (HTTP Range) + URL MJPEG fallback, serta metadata probe
// (durasi, resolusi, fps, keyframe) untuk editor timeline.
func (r *RecorderManager) PrepareVideoPreview(videoPath string) (VideoPreviewInfo, error) {
	if r.ffmpegPath == "" {
		return VideoPreviewInfo{}, fmt.Errorf("FFmpeg tidak tersedia")
	}
	if _, err := os.Stat(videoPath); err != nil {
		return VideoPreviewInfo{}, fmt.Errorf("file video tidak ditemukan: %w", err)
	}

	probe, err := r.ProbeVideo(videoPath)
	if err != nil {
		probe = VideoProbe{DurationSec: 1.0}
	}

	r.previewMu.Lock()
	r.previewFile = videoPath
	r.previewMu.Unlock()

	r.ensurePreviewServer()

	base := fmt.Sprintf("http://%s/p/%s", r.previewAddr, r.previewToken)
	return VideoPreviewInfo{
		DurationSec: probe.DurationSec,
		StreamURL:   base + "/stream",
		VideoURL:    fmt.Sprintf("%s/video?v=%d", base, time.Now().UnixNano()),
		PreferMJPEG: runtime.GOOS == "linux",
		Probe:       probe,
	}, nil
}

func (r *RecorderManager) ensurePreviewServer() {
	r.previewOnce.Do(func() {
		if r.previewToken == "" {
			r.previewToken = randomPreviewToken()
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return
		}
		r.previewAddr = ln.Addr().String()

		prefix := "/p/" + r.previewToken
		mux := http.NewServeMux()
		mux.HandleFunc(prefix+"/stream", r.handleMJPEGStream)
		mux.HandleFunc(prefix+"/frame", r.handleSingleFrame)
		mux.HandleFunc(prefix+"/video", r.handleVideoFile)

		srv := &http.Server{Handler: mux}
		r.previewMu.Lock()
		r.previewSrv = srv
		r.previewMu.Unlock()
		go func() {
			_ = srv.Serve(ln)
		}()
	})
}

func (r *RecorderManager) ClosePreviewServer() {
	r.frameCancelMu.Lock()
	if r.frameCancel != nil {
		r.frameCancel()
		r.frameCancel = nil
	}
	r.frameCancelMu.Unlock()

	r.previewMu.Lock()
	srv := r.previewSrv
	r.previewSrv = nil
	r.previewMu.Unlock()

	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}

// handleVideoFile menyajikan MP4 asli dengan HTTP Range agar <video> bisa seek instan tanpa render ulang
// dan tanpa memuat file ke memori JS.
func (r *RecorderManager) handleVideoFile(w http.ResponseWriter, req *http.Request) {
	r.previewMu.RLock()
	videoPath := r.previewFile
	r.previewMu.RUnlock()
	if videoPath == "" {
		http.Error(w, "no video", http.StatusNotFound)
		return
	}
	f, err := os.Open(videoPath)
	if err != nil {
		http.Error(w, "no video", http.StatusNotFound)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		http.Error(w, "no video", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, req, filepath.Base(videoPath), info.ModTime(), f)
}

// buildMJPEGStreamArgs: -t membatasi stream ke akhir segmen; setpts mempercepat; pacing 15 fps di Go.
func buildMJPEGStreamArgs(videoPath string, startSec, endSec, speed float64) []string {
	args := []string{"-hide_banner", "-loglevel", "error", "-ss", fmt.Sprintf("%.3f", startSec)}
	if endSec > startSec {
		args = append(args, "-t", fmt.Sprintf("%.3f", endSec-startSec))
	}
	vf := "fps=15,scale=960:-2"
	if speed > 1 {
		vf = fmt.Sprintf("setpts=PTS/%.4f,%s", speed, vf)
	}
	return append(args,
		"-i", videoPath,
		"-vf", vf,
		"-q:v", "6",
		"-f", "image2pipe",
		"-vcodec", "mjpeg",
		"pipe:1",
	)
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

	q := req.URL.Query()
	startSec := 0.0
	if parsed, err := strconv.ParseFloat(q.Get("start"), 64); err == nil && parsed >= 0 {
		startSec = parsed
	}
	endSec := 0.0
	if parsed, err := strconv.ParseFloat(q.Get("end"), 64); err == nil && parsed > startSec {
		endSec = parsed
	}
	speed := 1.0
	if parsed, err := strconv.ParseFloat(q.Get("speed"), 64); err == nil && parsed >= MinSpeed && parsed <= MaxSpeed {
		speed = parsed
	}

	const boundary = "tracesnapmjpegboundary"
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary="+boundary)
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Connection", "close")

	ctx := req.Context()
	cmd := exec.CommandContext(ctx, r.ffmpegPath, buildMJPEGStreamArgs(videoPath, startSec, endSec, speed)...)
	sysbin.HideConsoleWindow(cmd)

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
	// Pacing 15 fps di Go (menggantikan -re) agar speed > 1x tetap real-time dan tidak bergantung -readrate.
	const frameInterval = time.Second / 15
	nextAt := time.Now()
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

				if wait := time.Until(nextAt); wait > 0 {
					select {
					case <-ctx.Done():
						return
					case <-time.After(wait):
					}
				}
				nextAt = nextAt.Add(frameInterval)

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

	// Batalkan proses ekstraksi frame scrub sebelumnya agar geseran slider cepat tidak menumpuk proses ffmpeg
	frameCtx, cancelFrame := context.WithTimeout(req.Context(), 4*time.Second)
	r.frameCancelMu.Lock()
	if r.frameCancel != nil {
		r.frameCancel()
	}
	r.frameCancel = cancelFrame
	r.frameCancelMu.Unlock()
	defer cancelFrame()

	cmd := exec.CommandContext(frameCtx, r.ffmpegPath,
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
	sysbin.HideConsoleWindow(cmd)
	jpegBytes, err := cmd.Output()
	if frameCtx.Err() != nil {
		return
	}

	// Jika atSec tepat di EOF sehingga 0 frame terbaca, ambil frame terakhir (-sseof -0.1)
	if err != nil || len(jpegBytes) == 0 {
		fallbackCmd := exec.CommandContext(frameCtx, r.ffmpegPath,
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
		sysbin.HideConsoleWindow(fallbackCmd)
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
		vf := fmt.Sprintf("scale=-2:'min(ih,%d)':flags=lanczos,format=yuv420p", spec.Height)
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
		vf := fmt.Sprintf("scale=-2:'min(ih,%d)',format=nv12", spec.Height)
		args = append(args,
			"-init_hw_device", "qsv=hw",
			"-filter_hw_device", "hw",
		)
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
		vf := fmt.Sprintf("scale=-2:'min(ih,%d)':flags=lanczos,format=yuv420p", spec.Height)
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
		vf := fmt.Sprintf("scale=-2:'min(ih,%d)':flags=lanczos,format=yuv420p", spec.Height)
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

	case "libx264":
		vf := fmt.Sprintf("scale=-2:'trunc(min(ih,%d)/2)*2':flags=lanczos,format=yuv420p", spec.Height)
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

	default:
		codec := enc.Codec
		if codec == "" {
			codec = "mpeg4"
		}
		vf := fmt.Sprintf("scale=-2:'trunc(min(ih,%d)/2)*2':flags=lanczos,format=yuv420p", spec.Height)
		args = append(args, inputArgs...)
		args = append(args,
			"-vf", vf,
			"-c:v", codec,
			"-b:v", spec.Bitrate,
			"-maxrate", spec.MaxRate,
			"-bufsize", spec.BufSize,
			"-g", gopStr,
			"-movflags", "+faststart",
			outFile,
		)
	}

	return exec.CommandContext(ctx, r.ffmpegPath, args...)
}

func (r *RecorderManager) buildScreencastFFmpegCmd(ctx context.Context, enc EncoderInfo, spec presetSpec, outW, outH int, outFile string) *exec.Cmd {
	fpsStr := fmt.Sprintf("%d", spec.FPS)
	gopStr := fmt.Sprintf("%d", spec.FPS*2)

	inputArgs := []string{
		"-hide_banner", "-loglevel", "error",
		"-f", "image2pipe",
		"-vcodec", "mjpeg",
		"-framerate", fpsStr,
		"-i", "pipe:0",
	}

	scalePad := fmt.Sprintf(
		"scale=%d:%d:force_original_aspect_ratio=decrease:flags=lanczos,pad=%d:%d:(ow-iw)/2:(oh-ih)/2",
		outW, outH, outW, outH,
	)

	args := []string{"-y"}

	switch enc.Codec {
	case "h264_vaapi":
		args = append(args,
			"-init_hw_device", "vaapi=va:"+enc.VAAPIDevice,
			"-filter_hw_device", "va",
		)
		args = append(args, inputArgs...)
		args = append(args,
			"-vf", scalePad+",format=nv12,hwupload",
			"-c:v", "h264_vaapi",
			"-b:v", spec.Bitrate,
			"-maxrate", spec.MaxRate,
			"-bufsize", spec.BufSize,
			"-g", gopStr,
			"-movflags", "+faststart",
			outFile,
		)

	case "h264_nvenc":
		args = append(args, inputArgs...)
		args = append(args,
			"-vf", scalePad+",format=yuv420p",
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
		args = append(args,
			"-init_hw_device", "qsv=hw",
			"-filter_hw_device", "hw",
		)
		args = append(args, inputArgs...)
		args = append(args,
			"-vf", scalePad+",format=nv12",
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
		args = append(args, inputArgs...)
		args = append(args,
			"-vf", scalePad+",format=yuv420p",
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
		args = append(args, inputArgs...)
		args = append(args,
			"-vf", scalePad+",format=yuv420p",
			"-c:v", "h264_videotoolbox",
			"-b:v", spec.Bitrate,
			"-maxrate", spec.MaxRate,
			"-bufsize", spec.BufSize,
			"-g", gopStr,
			"-movflags", "+faststart",
			outFile,
		)

	case "libx264":
		args = append(args, inputArgs...)
		args = append(args,
			"-vf", scalePad+",format=yuv420p",
			"-c:v", "libx264",
			"-preset", "veryfast",
			"-crf", spec.CRF,
			"-maxrate", spec.MaxRate,
			"-bufsize", spec.BufSize,
			"-g", gopStr,
			"-movflags", "+faststart",
			outFile,
		)

	default:
		codec := enc.Codec
		if codec == "" {
			codec = "mpeg4"
		}
		args = append(args, inputArgs...)
		args = append(args,
			"-vf", scalePad+",format=yuv420p",
			"-c:v", codec,
			"-b:v", spec.Bitrate,
			"-maxrate", spec.MaxRate,
			"-bufsize", spec.BufSize,
			"-g", gopStr,
			"-movflags", "+faststart",
			outFile,
		)
	}

	return exec.CommandContext(ctx, r.ffmpegPath, args...)
}

func roundTo8(v int) int {
	if v <= 0 {
		return 16
	}
	r := ((v + 4) / 8) * 8
	if r < 16 {
		return 16
	}
	return r
}

func parseSizeToken(val string) (w, h int, ok bool) {
	val = strings.TrimSpace(val)
	xIdx := strings.IndexAny(val, "xX")
	if xIdx <= 0 {
		return 0, 0, false
	}
	wStr := strings.TrimSpace(val[:xIdx])
	rest := strings.TrimSpace(val[xIdx+1:])
	if sp := strings.IndexAny(rest, " \t\r\n"); sp >= 0 {
		rest = rest[:sp]
	}
	pw, errW := strconv.Atoi(wStr)
	ph, errH := strconv.Atoi(rest)
	if errW != nil || errH != nil || pw <= 0 || ph <= 0 {
		return 0, 0, false
	}
	return pw, ph, true
}

func parseLeadingRotation(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return -1, false
	}
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == 0 {
		return -1, false
	}
	r, err := strconv.Atoi(s[:end])
	if err != nil || r < 0 || r > 3 {
		return -1, false
	}
	return r, true
}

func parseMobileDisplayOutput(out string) (curW, curH int, isLandscape bool, ok bool) {
	var physW, physH int
	var ovrW, ovrH int
	rot := -1

	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if idx := strings.Index(line, "Override size:"); idx >= 0 {
			if w, h, parsed := parseSizeToken(line[idx+len("Override size:"):]); parsed {
				ovrW, ovrH = w, h
			}
		} else if idx := strings.Index(line, "Physical size:"); idx >= 0 {
			if w, h, parsed := parseSizeToken(line[idx+len("Physical size:"):]); parsed {
				physW, physH = w, h
			}
		}
		if rot < 0 {
			if idx := strings.Index(line, "mCurrentOrientation="); idx >= 0 {
				if r, parsed := parseLeadingRotation(line[idx+len("mCurrentOrientation="):]); parsed {
					rot = r
				}
			}
		}
		if rot < 0 {
			if idx := strings.Index(line, "SurfaceOrientation:"); idx >= 0 {
				if r, parsed := parseLeadingRotation(line[idx+len("SurfaceOrientation:"):]); parsed {
					rot = r
				}
			}
		}
	}

	baseW, baseH := physW, physH
	if ovrW > 0 && ovrH > 0 {
		baseW, baseH = ovrW, ovrH
	}
	if baseW <= 0 || baseH <= 0 {
		return 0, 0, false, false
	}

	if rot == 1 || rot == 3 {
		curW, curH = baseH, baseW
	} else {
		curW, curH = baseW, baseH
	}
	return curW, curH, curW > curH, true
}

func detectMobileDisplay(ctx context.Context, adbPath, serial string) (curW, curH int, isLandscape bool, ok bool) {
	if adbPath == "" || serial == "" {
		return 0, 0, false, false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	cmd := exec.CommandContext(
		probeCtx,
		adbPath,
		"-s", serial,
		"shell",
		"wm size; dumpsys display | grep -m1 'mCurrentOrientation='; dumpsys input | grep -m1 'SurfaceOrientation:'",
	)
	sysbin.HideConsoleWindow(cmd)
	out, err := cmd.Output()
	if len(out) == 0 && err != nil {
		return 0, 0, false, false
	}
	return parseMobileDisplayOutput(string(out))
}

func computeMobileRecordSizing(curW, curH, targetShort int) (scrcpyMaxSize int, screenrecordSize string) {
	if targetShort <= 0 {
		return 0, ""
	}
	if curW <= 0 || curH <= 0 {
		return roundTo8(targetShort * 16 / 9), ""
	}
	if curW <= curH {
		// Portrait: cap width ("bagian depan") to targetShort so long side preserves aspect ratio.
		if curW <= targetShort {
			return 0, ""
		}
		outW := roundTo8(targetShort)
		outH := roundTo8(curH * targetShort / curW)
		return outH, fmt.Sprintf("%dx%d", outW, outH)
	}
	// Landscape: match desktop height rule.
	if curH <= targetShort {
		return 0, ""
	}
	outH := roundTo8(targetShort)
	outW := roundTo8(curW * targetShort / curH)
	return outW, fmt.Sprintf("%dx%d", outW, outH)
}

func SaveRecordingTo(srcPath, destPath string) error {
	if strings.TrimSpace(srcPath) == "" || strings.TrimSpace(destPath) == "" {
		return fmt.Errorf("path sumber atau tujuan kosong")
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}
	inFile, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer inFile.Close()

	tmpDest := destPath + ".tmp"
	outFile, err := os.OpenFile(tmpDest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(outFile, inFile); err != nil {
		_ = outFile.Close()
		_ = os.Remove(tmpDest)
		return err
	}
	if err := outFile.Sync(); err != nil {
		_ = outFile.Close()
		_ = os.Remove(tmpDest)
		return err
	}
	if err := outFile.Close(); err != nil {
		_ = os.Remove(tmpDest)
		return err
	}
	return os.Rename(tmpDest, destPath)
}
