package media

import (
	"encoding/base64"
	"math"
	"strings"
	"testing"
)

func seg(start, end, speed float64) EditSegment {
	return EditSegment{ID: "s", SrcStart: start, SrcEnd: end, Speed: speed}
}

func TestOutputDuration(t *testing.T) {
	e := EditDecisionList{Segments: []EditSegment{seg(0, 20, 2), seg(30, 60, 1)}}
	if got := e.OutputDuration(); math.Abs(got-40) > 1e-9 {
		t.Fatalf("OutputDuration = %v, want 40", got)
	}
}

func TestValidate(t *testing.T) {
	png := testOverlayPNG(t)
	ok := EditDecisionList{
		Segments: []EditSegment{seg(0, 20, 2), seg(30, 60, 1)},
		Overlays: []TextOverlay{{ID: "t", Start: 1, End: 4, X: 0.1, Y: 0.2, PNGBase64: png}},
	}
	if err := ok.Validate(60); err != nil {
		t.Fatalf("valid EDL rejected: %v", err)
	}

	cases := map[string]EditDecisionList{
		"no segments":       {},
		"negative start":    {Segments: []EditSegment{seg(-1, 5, 1)}},
		"beyond source":     {Segments: []EditSegment{seg(0, 61, 1)}},
		"too short":         {Segments: []EditSegment{seg(5, 5.05, 1)}},
		"slow motion":       {Segments: []EditSegment{seg(0, 5, 0.5)}},
		"too fast":          {Segments: []EditSegment{seg(0, 5, 8)}},
		"nan":               {Segments: []EditSegment{seg(math.NaN(), 5, 1)}},
		"overlay inverted":  {Segments: []EditSegment{seg(0, 10, 1)}, Overlays: []TextOverlay{{Start: 4, End: 2, PNGBase64: png}}},
		"overlay after end": {Segments: []EditSegment{seg(0, 10, 1)}, Overlays: []TextOverlay{{Start: 10, End: 12, PNGBase64: png}}},
		"overlay x":         {Segments: []EditSegment{seg(0, 10, 1)}, Overlays: []TextOverlay{{Start: 0, End: 2, X: 1.5, PNGBase64: png}}},
		"overlay not png":   {Segments: []EditSegment{seg(0, 10, 1)}, Overlays: []TextOverlay{{Start: 0, End: 2, PNGBase64: base64.StdEncoding.EncodeToString([]byte("hello"))}}},
	}
	for name, e := range cases {
		if err := e.Validate(60); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}

	many := EditDecisionList{}
	for i := 0; i < MaxEditSegments+1; i++ {
		many.Segments = append(many.Segments, seg(0, 1, 1))
	}
	if err := many.Validate(60); err == nil || !strings.Contains(err.Error(), "too many") {
		t.Fatalf("expected too many segments error, got %v", err)
	}
}

func TestDecodeOverlayPNGAcceptsDataURL(t *testing.T) {
	raw, err := decodeOverlayPNG("data:image/png;base64," + testOverlayPNG(t))
	if err != nil || len(raw) == 0 {
		t.Fatalf("decodeOverlayPNG: %v", err)
	}
}

func TestChooseExportMode(t *testing.T) {
	probe := VideoProbe{DurationSec: 60, Keyframes: []float64{0, 2, 4, 20, 30, 58}}
	png := testOverlayPNG(t)
	cases := []struct {
		name string
		edl  EditDecisionList
		want ExportMode
	}{
		{"untouched", EditDecisionList{Segments: []EditSegment{seg(0, 60, 1)}}, ExportIdentity},
		{"untouched within tolerance", EditDecisionList{Segments: []EditSegment{seg(0.01, 59.97, 1)}}, ExportIdentity},
		{"keyframe aligned cut", EditDecisionList{Segments: []EditSegment{seg(0, 20, 1), seg(30, 60, 1)}}, ExportCopy},
		{"trim end only", EditDecisionList{Segments: []EditSegment{seg(0, 45, 1)}}, ExportCopy},
		{"unaligned start", EditDecisionList{Segments: []EditSegment{seg(0, 20, 1), seg(31, 60, 1)}}, ExportReencode},
		{"speed", EditDecisionList{Segments: []EditSegment{seg(0, 20, 2), seg(30, 60, 1)}}, ExportReencode},
		{"text", EditDecisionList{Segments: []EditSegment{seg(0, 60, 1)}, Overlays: []TextOverlay{{Start: 0, End: 1, PNGBase64: png}}}, ExportReencode},
	}
	for _, c := range cases {
		if got := ChooseExportMode(c.edl, probe); got != c.want {
			t.Errorf("%s: mode = %s, want %s", c.name, got, c.want)
		}
	}
}
