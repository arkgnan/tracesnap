package media

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

const (
	MaxEditSegments = 64
	MaxTextOverlays = 32
	MinSegmentSec   = 0.1
	MinSpeed        = 1.0
	MaxSpeed        = 4.0

	maxOverlayPNGBase64  = 4 << 20 // 4 MiB per overlay
	keyframeToleranceS   = 0.02    // HARUS sama dengan KEYFRAME_TOLERANCE di frontend edl.ts
	identityEndTolerance = 0.05
)

// ErrRenderCancelled dikembalikan saat user membatalkan export.
var ErrRenderCancelled = errors.New("render cancelled")

var pngMagic = []byte("\x89PNG\r\n\x1a\n")

// EditSegment adalah satu potongan file sumber; urutan slice = urutan di video hasil.
type EditSegment struct {
	ID       string  `json:"id"`
	SrcStart float64 `json:"srcStart"`
	SrcEnd   float64 `json:"srcEnd"`
	Speed    float64 `json:"speed"`
}

// TextOverlay adalah label teks yang sudah dirasterisasi frontend menjadi PNG transparan.
// Start/End memakai waktu timeline output; X/Y = pojok kiri-atas relatif frame (0..1).
type TextOverlay struct {
	ID        string  `json:"id"`
	Start     float64 `json:"start"`
	End       float64 `json:"end"`
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
	PNGBase64 string  `json:"pngBase64"`
}

// EditDecisionList adalah seluruh keputusan edit non-destruktif dari timeline editor.
type EditDecisionList struct {
	Segments []EditSegment `json:"segments"`
	Overlays []TextOverlay `json:"overlays"`
}

type ExportMode string

const (
	ExportIdentity ExportMode = "identity"
	ExportCopy     ExportMode = "copy"
	ExportReencode ExportMode = "reencode"
)

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// OutputDuration adalah durasi video hasil (setelah speed).
func (e EditDecisionList) OutputDuration() float64 {
	total := 0.0
	for _, s := range e.Segments {
		if s.Speed > 0 {
			total += (s.SrcEnd - s.SrcStart) / s.Speed
		}
	}
	return total
}

// Validate memastikan EDL dari frontend aman dirender (trust boundary).
func (e EditDecisionList) Validate(sourceDuration float64) error {
	if len(e.Segments) == 0 {
		return fmt.Errorf("edit list has no segments")
	}
	if len(e.Segments) > MaxEditSegments {
		return fmt.Errorf("too many segments (max %d)", MaxEditSegments)
	}
	if len(e.Overlays) > MaxTextOverlays {
		return fmt.Errorf("too many text overlays (max %d)", MaxTextOverlays)
	}
	for i, s := range e.Segments {
		if !finite(s.SrcStart) || !finite(s.SrcEnd) || !finite(s.Speed) {
			return fmt.Errorf("segment %d has invalid numbers", i)
		}
		if s.SrcStart < 0 || s.SrcEnd > sourceDuration+identityEndTolerance {
			return fmt.Errorf("segment %d is outside the source video", i)
		}
		if s.SrcEnd-s.SrcStart < MinSegmentSec-1e-9 {
			return fmt.Errorf("segment %d is shorter than %.1fs", i, MinSegmentSec)
		}
		if s.Speed < MinSpeed || s.Speed > MaxSpeed {
			return fmt.Errorf("segment %d speed %.2fx is out of range", i, s.Speed)
		}
	}
	out := e.OutputDuration()
	for i, o := range e.Overlays {
		if !finite(o.Start) || !finite(o.End) || !finite(o.X) || !finite(o.Y) {
			return fmt.Errorf("text overlay %d has invalid numbers", i)
		}
		if o.Start < 0 || o.End <= o.Start || o.Start >= out {
			return fmt.Errorf("text overlay %d has an invalid time range", i)
		}
		if o.X < 0 || o.X > 1 || o.Y < 0 || o.Y > 1 {
			return fmt.Errorf("text overlay %d position is out of frame", i)
		}
		if len(o.PNGBase64) > maxOverlayPNGBase64 {
			return fmt.Errorf("text overlay %d image is too large", i)
		}
		if _, err := decodeOverlayPNG(o.PNGBase64); err != nil {
			return fmt.Errorf("text overlay %d: %w", i, err)
		}
	}
	return nil
}

// decodeOverlayPNG menerima base64 polos atau data URL dan memastikan isinya PNG.
func decodeOverlayPNG(b64 string) ([]byte, error) {
	b64 = strings.TrimPrefix(strings.TrimSpace(b64), "data:image/png;base64,")
	if b64 == "" {
		return nil, fmt.Errorf("overlay image is empty")
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("overlay image is not valid base64: %w", err)
	}
	if !bytes.HasPrefix(raw, pngMagic) {
		return nil, fmt.Errorf("overlay image is not a PNG")
	}
	return raw, nil
}

func isKeyframeAligned(t float64, keyframes []float64) bool {
	if t <= keyframeToleranceS {
		return true
	}
	i := sort.SearchFloat64s(keyframes, t-keyframeToleranceS)
	return i < len(keyframes) && math.Abs(keyframes[i]-t) <= keyframeToleranceS
}

// ChooseExportMode memilih jalur export tercepat yang tetap frame-accurate.
// HARUS identik dengan predictExportMode di frontend/src/lib/editor/edl.ts.
func ChooseExportMode(e EditDecisionList, probe VideoProbe) ExportMode {
	if len(e.Overlays) == 0 && len(e.Segments) == 1 {
		s := e.Segments[0]
		if s.Speed == 1 && s.SrcStart <= keyframeToleranceS && s.SrcEnd >= probe.DurationSec-identityEndTolerance {
			return ExportIdentity
		}
	}
	if len(e.Overlays) > 0 {
		return ExportReencode
	}
	for _, s := range e.Segments {
		if s.Speed != 1 || !isKeyframeAligned(s.SrcStart, probe.Keyframes) {
			return ExportReencode
		}
	}
	return ExportCopy
}
