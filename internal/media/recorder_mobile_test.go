package media

import "testing"

func TestParseMobileDisplayOutput(t *testing.T) {
	tests := []struct {
		name      string
		raw       string
		wantW     int
		wantH     int
		wantLand  bool
		wantOK    bool
	}{
		{
			name: "portrait rot 0",
			raw: `Physical size: 1080x2408
mCurrentOrientation=0
SurfaceOrientation: 0`,
			wantW: 1080, wantH: 2408, wantLand: false, wantOK: true,
		},
		{
			name: "landscape rot 1",
			raw: `Physical size: 1080x2408
mCurrentOrientation=1`,
			wantW: 2408, wantH: 1080, wantLand: true, wantOK: true,
		},
		{
			name: "landscape rot 3 via SurfaceOrientation",
			raw: `Physical size: 1080x2408
  SurfaceOrientation: 3`,
			wantW: 2408, wantH: 1080, wantLand: true, wantOK: true,
		},
		{
			name: "override size beats physical size",
			raw: `Physical size: 1440x3120
Override size: 1080x2340
mCurrentOrientation=2`,
			wantW: 1080, wantH: 2340, wantLand: false, wantOK: true,
		},
		{
			name: "tablet natural landscape rot 0 and rotated portrait rot 1",
			raw: `Physical size: 2560x1600
mCurrentOrientation=0`,
			wantW: 2560, wantH: 1600, wantLand: true, wantOK: true,
		},
		{
			name: "tablet natural landscape rotated rot 1",
			raw: `Physical size: 2560x1600
mCurrentOrientation=1`,
			wantW: 1600, wantH: 2560, wantLand: false, wantOK: true,
		},
		{
			name:   "empty or invalid",
			raw:    "error: no devices/emulators found",
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w, h, land, ok := parseMobileDisplayOutput(tc.raw)
			if ok != tc.wantOK {
				t.Fatalf("ok=%v want %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if w != tc.wantW || h != tc.wantH || land != tc.wantLand {
				t.Fatalf("got (%d, %d, land=%v) want (%d, %d, land=%v)", w, h, land, tc.wantW, tc.wantH, tc.wantLand)
			}
		})
	}
}

func TestComputeMobileRecordSizing(t *testing.T) {
	tests := []struct {
		name       string
		curW, curH int
		target     int
		wantMax    int
		wantSR     string
	}{
		{
			name:    "portrait 1080x2408 at 1080p stays native",
			curW:    1080,
			curH:    2408,
			target:  1080,
			wantMax: 0,
			wantSR:  "",
		},
		{
			name:    "portrait 1080x2408 at 720p caps width 720",
			curW:    1080,
			curH:    2408,
			target:  720,
			wantMax: 1608,
			wantSR:  "720x1608",
		},
		{
			name:    "landscape 2408x1080 at 1080p stays native",
			curW:    2408,
			curH:    1080,
			target:  1080,
			wantMax: 0,
			wantSR:  "",
		},
		{
			name:    "landscape 2408x1080 at 720p caps height 720",
			curW:    2408,
			curH:    1080,
			target:  720,
			wantMax: 1608,
			wantSR:  "1608x720",
		},
		{
			name:    "portrait QHD 1440x3120 at 1080p",
			curW:    1440,
			curH:    3120,
			target:  1080,
			wantMax: 2344,
			wantSR:  "1080x2344",
		},
		{
			name:    "portrait QHD 1440x3120 at 720p",
			curW:    1440,
			curH:    3120,
			target:  720,
			wantMax: 1560,
			wantSR:  "720x1560",
		},
		{
			name:    "portrait 720x1600 at 720p stays native",
			curW:    720,
			curH:    1600,
			target:  720,
			wantMax: 0,
			wantSR:  "",
		},
		{
			name:    "portrait 720x1600 at 1080p stays native",
			curW:    720,
			curH:    1600,
			target:  1080,
			wantMax: 0,
			wantSR:  "",
		},
		{
			name:    "unknown display 0x0 fallback 1080p",
			curW:    0,
			curH:    0,
			target:  1080,
			wantMax: 1920,
			wantSR:  "",
		},
		{
			name:    "unknown display 0x0 fallback 720p",
			curW:    0,
			curH:    0,
			target:  720,
			wantMax: 1280,
			wantSR:  "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotMax, gotSR := computeMobileRecordSizing(tc.curW, tc.curH, tc.target)
			if gotMax != tc.wantMax || gotSR != tc.wantSR {
				t.Fatalf("got (max=%d, sr=%q) want (max=%d, sr=%q)", gotMax, gotSR, tc.wantMax, tc.wantSR)
			}
		})
	}
}
