package media

import (
	"context"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestPickSoftwareEncoder_LGPLFallback(t *testing.T) {
	rm := NewRecorderManager("ffmpeg", "", "")
	alwaysOK := func(EncoderInfo) bool { return true }

	// Build GPL dengan libx264 + h264_mf -> prioritaskan libx264
	gplWithMFList := " V....D libx264              libx264 H.264\n V..... h264_mf              H.264 via MediaFoundation\n V..... mpeg4                MPEG-4 part 2\n"
	gotGPL := rm.pickSoftwareEncoder(gplWithMFList, alwaysOK)
	if gotGPL.Codec != "libx264" {
		t.Fatalf("expected libx264 prioritized over h264_mf, got %+v", gotGPL)
	}

	if runtime.GOOS == "windows" {
		// Simulasikan BtbN win64-lgpl lama: ada h264_mf & libopenh264 & mpeg4, tidak ada libx264
		lgplList := " V..... h264_mf              H.264 via MediaFoundation\n V..... libopenh264          OpenH264\n V..... mpeg4                MPEG-4 part 2\n"
		got := rm.pickSoftwareEncoder(lgplList, alwaysOK)
		if got.Codec != "h264_mf" {
			t.Fatalf("expected h264_mf on Windows LGPL build, got %+v", got)
		}

		// Bila h264_mf gagal probe, jatuh ke libopenh264
		got = rm.pickSoftwareEncoder(lgplList, func(e EncoderInfo) bool { return e.Codec != "h264_mf" })
		if got.Codec != "libopenh264" {
			t.Fatalf("expected libopenh264 when h264_mf probe fails, got %+v", got)
		}
	}

	// Build tanpa libx264/h264_mf/libopenh264 -> fallback mpeg4 (bukan libx264)
	bareList := " V..... mpeg4                MPEG-4 part 2\n"
	gotBare := rm.pickSoftwareEncoder(bareList, alwaysOK)
	if gotBare.Codec != "mpeg4" {
		t.Fatalf("expected mpeg4 fallback when no H.264 SW encoder available, got %+v", gotBare)
	}
}

func TestBuildFFmpegCmds_NonX264SoftwareEncoders(t *testing.T) {
	rm := NewRecorderManager("ffmpeg", "", "")
	spec := presetCatalog[PresetStandard1080p30]

	for _, codec := range []string{"h264_mf", "libopenh264", "mpeg4"} {
		enc := EncoderInfo{Codec: codec, Label: codec}

		desktopArgs := rm.buildDesktopFFmpegCmd(context.Background(), enc, spec, "out.mp4").Args
		assertContainsPair(t, desktopArgs, "-c:v", codec)
		assertAbsent(t, desktopArgs, "libx264")
		assertAbsent(t, desktopArgs, "-preset")
		assertAbsent(t, desktopArgs, "-tune")
		assertAbsent(t, desktopArgs, "-crf")
		assertArgSubstring(t, desktopArgs, "trunc(min(ih,")

		scArgs := rm.buildScreencastFFmpegCmd(context.Background(), enc, spec, 1280, 720, "out.mp4").Args
		assertContainsPair(t, scArgs, "-c:v", codec)
		assertAbsent(t, scArgs, "libx264")
		assertAbsent(t, scArgs, "-preset")
		assertAbsent(t, scArgs, "-crf")
	}

	x264 := EncoderInfo{Codec: "libx264", Label: "Software (libx264 veryfast)"}
	x264Desktop := rm.buildDesktopFFmpegCmd(context.Background(), x264, spec, "out.mp4").Args
	assertContainsPair(t, x264Desktop, "-c:v", "libx264")
	assertContainsPair(t, x264Desktop, "-preset", "veryfast")
	assertContainsPair(t, x264Desktop, "-crf", spec.CRF)

	x264SC := rm.buildScreencastFFmpegCmd(context.Background(), x264, spec, 1280, 720, "out.mp4").Args
	assertContainsPair(t, x264SC, "-c:v", "libx264")
	assertContainsPair(t, x264SC, "-preset", "veryfast")
	assertContainsPair(t, x264SC, "-crf", spec.CRF)
}

func assertContainsPair(t *testing.T, args []string, flag, val string) {
	t.Helper()
	for i := 0; i < len(args)-1; i++ {
		if args[i] == flag && args[i+1] == val {
			return
		}
	}
	t.Fatalf("expected pair (%q, %q) in args %v", flag, val, args)
}

func assertAbsent(t *testing.T, args []string, forbidden string) {
	t.Helper()
	if slices.Contains(args, forbidden) {
		t.Fatalf("did not expect %q in args %v", forbidden, args)
	}
}

func assertArgSubstring(t *testing.T, args []string, sub string) {
	t.Helper()
	for _, a := range args {
		if strings.Contains(a, sub) {
			return
		}
	}
	t.Fatalf("expected substring %q in args %v", sub, args)
}
