package media

import (
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"
)

func fmtSec(v float64) string { return strconv.FormatFloat(v, 'f', 3, 64) }

// buildConcatList membuat skrip concat demuxer (ffconcat) untuk jalur stream-copy.
func buildConcatList(srcPath string, segs []EditSegment) string {
	var sb strings.Builder
	sb.WriteString("ffconcat version 1.0\n")
	p := strings.ReplaceAll(filepath.ToSlash(srcPath), "'", `'\''`)
	for _, s := range segs {
		fmt.Fprintf(&sb, "file '%s'\ninpoint %.6f\noutpoint %.6f\n", p, s.SrcStart, s.SrcEnd)
	}
	return sb.String()
}

func buildCopyArgs(listPath, outPath string) []string {
	return []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "concat", "-safe", "0", "-i", listPath,
		"-map", "0:v:0", "-c", "copy", "-an",
		"-movflags", "+faststart",
		"-progress", "pipe:1", "-nostats",
		"-f", "mp4", outPath,
	}
}

// buildFilterGraph: input ke-i (0..n-1) = segmen ke-i, input n+j = PNG overlay ke-j.
func buildFilterGraph(e EditDecisionList, overlayXY [][2]int, fps float64, enc EncoderInfo) string {
	n := len(e.Segments)
	parts := make([]string, 0, n+len(e.Overlays)+2)
	var catIn strings.Builder
	for i, s := range e.Segments {
		pts := "PTS-STARTPTS"
		if s.Speed != 1 {
			pts = fmt.Sprintf("(PTS-STARTPTS)/%.6f", s.Speed)
		}
		parts = append(parts, fmt.Sprintf("[%d:v]setpts=%s[s%d]", i, pts, i))
		fmt.Fprintf(&catIn, "[s%d]", i)
	}
	parts = append(parts, fmt.Sprintf("%sconcat=n=%d:v=1:a=0[cat]", catIn.String(), n))

	last := "cat"
	for j, o := range e.Overlays {
		label := fmt.Sprintf("o%d", j)
		parts = append(parts, fmt.Sprintf("[%s][%d:v]overlay=x=%d:y=%d:enable='between(t,%.3f,%.3f)'[%s]",
			last, n+j, overlayXY[j][0], overlayXY[j][1], o.Start, o.End, label))
		last = label
	}

	if fps <= 0 {
		fps = 30
	}
	tail := "format=yuv420p"
	switch enc.Codec {
	case "h264_vaapi":
		tail = "format=nv12,hwupload"
	case "h264_qsv":
		tail = "format=nv12"
	}
	parts = append(parts, fmt.Sprintf("[%s]fps=%.3f,%s[vout]", last, fps, tail))
	return strings.Join(parts, ";")
}

func overlayPixelPos(o TextOverlay, probe VideoProbe) [2]int {
	x := int(math.Round(o.X * float64(probe.Width)))
	y := int(math.Round(o.Y * float64(probe.Height)))
	x = min(max(x, 0), max(probe.Width-1, 0))
	y = min(max(y, 0), max(probe.Height-1, 0))
	return [2]int{x, y}
}

func exportBitrateKbps(p VideoProbe) int {
	kbps := p.BitrateKbps
	if kbps <= 0 {
		kbps = 3200
	}
	return min(max(kbps, 1500), 8000)
}

func exportEncoderArgs(enc EncoderInfo, kbps int, fps float64) []string {
	if fps <= 0 {
		fps = 30
	}
	b := fmt.Sprintf("%dk", kbps)
	maxRate := fmt.Sprintf("%dk", kbps*3/2)
	bufSize := fmt.Sprintf("%dk", kbps*3)
	gop := strconv.Itoa(int(math.Round(fps * 2)))
	switch enc.Codec {
	case "h264_nvenc":
		return []string{"-c:v", "h264_nvenc", "-preset", "p4", "-rc", "vbr", "-b:v", b, "-maxrate", maxRate, "-bufsize", bufSize, "-g", gop}
	case "h264_qsv":
		return []string{"-c:v", "h264_qsv", "-preset", "veryfast", "-b:v", b, "-maxrate", maxRate, "-bufsize", bufSize, "-g", gop}
	case "h264_amf":
		return []string{"-c:v", "h264_amf", "-quality", "speed", "-rc", "vbr_latency", "-b:v", b, "-maxrate", maxRate, "-bufsize", bufSize, "-g", gop}
	case "libx264":
		return []string{"-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-maxrate", maxRate, "-bufsize", bufSize, "-g", gop}
	default: // h264_vaapi, h264_videotoolbox, h264_mf, libopenh264, mpeg4
		return []string{"-c:v", enc.Codec, "-b:v", b, "-maxrate", maxRate, "-bufsize", bufSize, "-g", gop}
	}
}

// buildReencodeArgs: setiap segmen jadi input terpisah dengan -ss/-t (seek cepat & frame-accurate saat re-encode).
func buildReencodeArgs(srcPath string, e EditDecisionList, overlayPaths []string, probe VideoProbe, enc EncoderInfo, outPath string) []string {
	args := []string{"-hide_banner", "-loglevel", "error", "-y"}
	switch enc.Codec {
	case "h264_vaapi":
		args = append(args, "-init_hw_device", "vaapi=va:"+enc.VAAPIDevice, "-filter_hw_device", "va")
	case "h264_qsv":
		args = append(args, "-init_hw_device", "qsv=hw", "-filter_hw_device", "hw")
	}
	for _, s := range e.Segments {
		args = append(args, "-ss", fmtSec(s.SrcStart), "-t", fmtSec(s.SrcEnd-s.SrcStart), "-i", srcPath)
	}
	for _, p := range overlayPaths {
		args = append(args, "-i", p)
	}
	xy := make([][2]int, len(e.Overlays))
	for j, o := range e.Overlays {
		xy[j] = overlayPixelPos(o, probe)
	}
	args = append(args, "-filter_complex", buildFilterGraph(e, xy, probe.FPS, enc), "-map", "[vout]", "-an")
	args = append(args, exportEncoderArgs(enc, exportBitrateKbps(probe), probe.FPS)...)
	return append(args, "-movflags", "+faststart", "-progress", "pipe:1", "-nostats", "-f", "mp4", outPath)
}

// softwareEncoderCandidates: urutan fallback encoder H.264 non-GPU-spesifik per OS.
// Prioritaskan libx264 (build GPL); fallback ke h264_mf (Windows) & libopenh264 bila build LGPL dipakai.
func softwareEncoderCandidates(goos string) []EncoderInfo {
	x264 := EncoderInfo{Codec: "libx264", Label: "Software (libx264 veryfast)"}
	openh264 := EncoderInfo{Codec: "libopenh264", Label: "Software (OpenH264)"}
	if goos == "windows" {
		return []EncoderInfo{x264, {Codec: "h264_mf", Label: "Windows Media Foundation H.264"}, openh264}
	}
	return []EncoderInfo{x264, openh264}
}
