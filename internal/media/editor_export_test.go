package media

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// containsSeq true bila seq muncul berurutan & bersebelahan di args.
func containsSeq(args []string, seq ...string) bool {
	for i := 0; i+len(seq) <= len(args); i++ {
		if reflect.DeepEqual(args[i:i+len(seq)], seq) {
			return true
		}
	}
	return false
}

func TestBuildConcatList(t *testing.T) {
	// filepath.Join agar test sama di Windows (\ -> /) maupun Linux/macOS.
	got := buildConcatList(filepath.Join("tmp", "it's.mp4"), []EditSegment{seg(0, 20, 1), seg(30, 60, 1)})
	want := "ffconcat version 1.0\n" +
		"file 'tmp/it'\\''s.mp4'\ninpoint 0.000000\noutpoint 20.000000\n" +
		"file 'tmp/it'\\''s.mp4'\ninpoint 30.000000\noutpoint 60.000000\n"
	if got != want {
		t.Fatalf("concat list mismatch\n got: %q\nwant: %q", got, want)
	}
}

func TestBuildCopyArgs(t *testing.T) {
	args := buildCopyArgs("list.ffconcat", "out.part")
	for _, seq := range [][]string{
		{"-f", "concat", "-safe", "0", "-i", "list.ffconcat"},
		{"-c", "copy"},
		{"-movflags", "+faststart"},
		{"-progress", "pipe:1"},
		{"-f", "mp4", "out.part"},
	} {
		if !containsSeq(args, seq...) {
			t.Fatalf("copy args %v missing %v", args, seq)
		}
	}
}

func TestBuildFilterGraph(t *testing.T) {
	e := EditDecisionList{
		Segments: []EditSegment{seg(0, 20, 2), seg(30, 60, 1)},
		Overlays: []TextOverlay{{Start: 1, End: 4, X: 0.05, Y: 0.1}},
	}
	got := buildFilterGraph(e, [][2]int{{96, 108}}, 30, EncoderInfo{Codec: "h264_nvenc"})
	want := "[0:v]setpts=(PTS-STARTPTS)/2.000000[s0];" +
		"[1:v]setpts=PTS-STARTPTS[s1];" +
		"[s0][s1]concat=n=2:v=1:a=0[cat];" +
		"[cat][2:v]overlay=x=96:y=108:enable='between(t,1.000,4.000)'[o0];" +
		"[o0]fps=30.000,format=yuv420p[vout]"
	if got != want {
		t.Fatalf("filter graph mismatch\n got: %s\nwant: %s", got, want)
	}

	vaapi := buildFilterGraph(EditDecisionList{Segments: []EditSegment{seg(0, 5, 1)}}, nil, 0, EncoderInfo{Codec: "h264_vaapi"})
	if !strings.HasSuffix(vaapi, "[cat]fps=30.000,format=nv12,hwupload[vout]") {
		t.Fatalf("vaapi tail wrong: %s", vaapi)
	}
}

func TestOverlayPixelPos(t *testing.T) {
	probe := VideoProbe{Width: 1920, Height: 1080}
	if got := overlayPixelPos(TextOverlay{X: 0.05, Y: 0.1}, probe); got != [2]int{96, 108} {
		t.Fatalf("pos = %v", got)
	}
	if got := overlayPixelPos(TextOverlay{X: 1, Y: 1}, probe); got != [2]int{1919, 1079} {
		t.Fatalf("pos must stay inside frame, got %v", got)
	}
}

func TestBuildReencodeArgs(t *testing.T) {
	e := EditDecisionList{
		Segments: []EditSegment{seg(0, 20, 2), seg(30, 60, 1)},
		Overlays: []TextOverlay{{Start: 1, End: 4, X: 0.05, Y: 0.1}},
	}
	probe := VideoProbe{DurationSec: 60, Width: 1920, Height: 1080, FPS: 30, BitrateKbps: 3000}
	args := buildReencodeArgs("src.mp4", e, []string{"ov0.png"}, probe, EncoderInfo{Codec: "h264_nvenc"}, "out.part")
	for _, seq := range [][]string{
		{"-ss", "0.000", "-t", "20.000", "-i", "src.mp4"},
		{"-ss", "30.000", "-t", "30.000", "-i", "src.mp4"},
		{"-i", "ov0.png"},
		{"-map", "[vout]", "-an"},
		{"-c:v", "h264_nvenc"},
		{"-b:v", "3000k"},
		{"-g", "60"},
		{"-movflags", "+faststart"},
		{"-progress", "pipe:1", "-nostats"},
		{"-f", "mp4", "out.part"},
	} {
		if !containsSeq(args, seq...) {
			t.Fatalf("reencode args %v missing %v", args, seq)
		}
	}

	vaapiArgs := buildReencodeArgs("src.mp4", e, []string{"ov0.png"}, probe, EncoderInfo{Codec: "h264_vaapi", VAAPIDevice: "/dev/dri/renderD128"}, "out.part")
	if !containsSeq(vaapiArgs, "-init_hw_device", "vaapi=va:/dev/dri/renderD128", "-filter_hw_device", "va") {
		t.Fatalf("vaapi args missing hw device init: %v", vaapiArgs)
	}
}

func TestExportBitrateKbps(t *testing.T) {
	cases := map[int]int{0: 3200, 500: 1500, 3000: 3000, 20000: 8000}
	for in, want := range cases {
		if got := exportBitrateKbps(VideoProbe{BitrateKbps: in}); got != want {
			t.Errorf("bitrate(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestSoftwareEncoderCandidates(t *testing.T) {
	codecs := func(list []EncoderInfo) []string {
		var out []string
		for _, e := range list {
			out = append(out, e.Codec)
		}
		return out
	}
	if got := codecs(softwareEncoderCandidates("windows")); !reflect.DeepEqual(got, []string{"libx264", "h264_mf", "libopenh264"}) {
		t.Fatalf("windows candidates = %v", got)
	}
	if got := codecs(softwareEncoderCandidates("linux")); !reflect.DeepEqual(got, []string{"libx264", "libopenh264"}) {
		t.Fatalf("linux candidates = %v", got)
	}
}
