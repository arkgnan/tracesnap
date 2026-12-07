package media

import (
	"math"
	"testing"
)

const sampleProbeStderr = `Input #0, mov,mp4,m4a,3gp,3g2,mj2, from 'src.mp4':
  Metadata:
    major_brand     : isom
  Duration: 00:01:00.03, start: 0.000000, bitrate: 3025 kb/s
  Stream #0:0[0x1](und): Video: h264 (High) (avc1 / 0x31637661), yuv420p(tv, bt709, progressive), 1920x1080 [SAR 1:1 DAR 16:9], 3021 kb/s, 29.97 fps, 30 tbr, 15360 tbn (default)
Stream mapping:
  Stream #0:0 -> #0:0 (h264 (native) -> wrapped_avframe (native))
[Parsed_showinfo_0 @ 000001] n:   0 pts:      0 pts_time:0       duration:512
Output #0, null, to 'pipe:':
  Stream #0:0(und): Video: wrapped_avframe, yuv420p(progressive), 640x360 [SAR 1:1 DAR 16:9], q=2-31, 200 kb/s, 30 fps, 30 tbn (default)
[Parsed_showinfo_0 @ 000001] n:   1 pts:  30720 pts_time:2       duration:512
[Parsed_showinfo_0 @ 000001] n:   2 pts:  61952 pts_time:4.0333  duration:512
[Parsed_showinfo_0 @ 000001] n:   3 pts:  61952 pts_time:4.0333  duration:512
`

func TestParseProbeOutput(t *testing.T) {
	p := parseProbeOutput(sampleProbeStderr)
	if math.Abs(p.DurationSec-60.03) > 0.001 {
		t.Fatalf("duration = %v, want 60.03", p.DurationSec)
	}
	if p.Width != 1920 || p.Height != 1080 {
		t.Fatalf("size = %dx%d, want 1920x1080 (must ignore output stream line)", p.Width, p.Height)
	}
	if p.FPS != 29.97 {
		t.Fatalf("fps = %v, want 29.97", p.FPS)
	}
	if p.BitrateKbps != 3025 {
		t.Fatalf("bitrate = %d, want 3025", p.BitrateKbps)
	}
	want := []float64{0, 2, 4.033}
	if len(p.Keyframes) != len(want) {
		t.Fatalf("keyframes = %v, want %v", p.Keyframes, want)
	}
	for i := range want {
		if p.Keyframes[i] != want[i] {
			t.Fatalf("keyframes = %v, want %v", p.Keyframes, want)
		}
	}
}

func TestProbeVideoRealClip(t *testing.T) {
	ff := requireFFmpeg(t)
	src := makeTestClip(t, ff, 6)
	r := &RecorderManager{ffmpegPath: ff}

	p, err := r.ProbeVideo(src)
	if err != nil {
		t.Fatalf("ProbeVideo: %v", err)
	}
	if math.Abs(p.DurationSec-6) > 0.1 || p.Width != 640 || p.Height != 360 || p.FPS != 30 {
		t.Fatalf("unexpected probe: %+v", p)
	}
	if len(p.Keyframes) != 6 || p.Keyframes[0] != 0 || p.Keyframes[5] != 5 {
		t.Fatalf("keyframes = %v, want [0..5]", p.Keyframes)
	}
}
