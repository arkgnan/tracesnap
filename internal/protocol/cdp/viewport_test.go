package cdp

import (
	"math"
	"testing"
)

func TestDeriveBrowserVersionURL(t *testing.T) {
	tests := []struct {
		name        string
		wsURL       string
		wantVerURL  string
		wantTarget  string
		wantOK      bool
	}{
		{
			name:       "standard ws page url",
			wsURL:      "ws://127.0.0.1:9222/devtools/page/ABC123DEF",
			wantVerURL: "http://127.0.0.1:9222/json/version",
			wantTarget: "ABC123DEF",
			wantOK:     true,
		},
		{
			name:       "wss page url",
			wsURL:      "wss://localhost:9333/devtools/page/TARGET-99",
			wantVerURL: "https://localhost:9333/json/version",
			wantTarget: "TARGET-99",
			wantOK:     true,
		},
		{
			name:       "missing page prefix still builds version url",
			wsURL:      "ws://127.0.0.1:9222/devtools/browser/ROOT1",
			wantVerURL: "http://127.0.0.1:9222/json/version",
			wantTarget: "",
			wantOK:     true,
		},
		{
			name:   "invalid scheme",
			wsURL:  "http://127.0.0.1:9222/devtools/page/ABC",
			wantOK: false,
		},
		{
			name:   "empty url",
			wsURL:  "",
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			verURL, tid, ok := deriveBrowserVersionURL(tc.wsURL)
			if ok != tc.wantOK {
				t.Fatalf("ok=%v want %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if verURL != tc.wantVerURL || tid != tc.wantTarget {
				t.Fatalf("got (%q, %q) want (%q, %q)", verURL, tid, tc.wantVerURL, tc.wantTarget)
			}
		})
	}
}

func TestComputeFitWindowBounds(t *testing.T) {
	tests := []struct {
		name                             string
		vpW, vpH, chromeW, chromeH       int
		availW, availH, wantW, wantH     int
	}{
		{
			name:   "mobile 390x844 on 1920x1080 display",
			vpW:    390,
			vpH:    844,
			chromeW: 16,
			chromeH: 88,
			availW: 1920,
			availH: 1040,
			wantW:  406,
			wantH:  932,
		},
		{
			name:    "tall tablet 768x1024 clamped to 1366x768 laptop",
			vpW:     768,
			vpH:     1024,
			chromeW: 16,
			chromeH: 88,
			availW:  1366,
			availH:  728,
			wantW:   784,
			wantH:   728,
		},
		{
			name:    "desktop 1440x900 clamped to 1366x768 laptop",
			vpW:     1440,
			vpH:     900,
			chromeW: 16,
			chromeH: 88,
			availW:  1366,
			availH:  728,
			wantW:   1366,
			wantH:   728,
		},
		{
			name:    "avail zero disables clamping",
			vpW:     390,
			vpH:     844,
			chromeW: 16,
			chromeH: 88,
			availW:  0,
			availH:  0,
			wantW:   406,
			wantH:   932,
		},
		{
			name:    "negative chrome floored to zero",
			vpW:     360,
			vpH:     800,
			chromeW: -10,
			chromeH: -20,
			availW:  1920,
			availH:  1080,
			wantW:   360,
			wantH:   800,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotW, gotH := computeFitWindowBounds(tc.vpW, tc.vpH, tc.chromeW, tc.chromeH, tc.availW, tc.availH)
			if gotW != tc.wantW || gotH != tc.wantH {
				t.Fatalf("got (%d, %d) want (%d, %d)", gotW, gotH, tc.wantW, tc.wantH)
			}
		})
	}
}

func TestComputeViewportScaleAndHeight(t *testing.T) {
	tests := []struct {
		name                   string
		vpW, vpH, innerW, innerH int
		wantScale              float64
		wantH                  int
	}{
		{
			name:      "mobile 390x844 keeps 1.0 scale in 500x844 OS-min window",
			vpW:       390,
			vpH:       844,
			innerW:    500,
			innerH:    844,
			wantScale: 1.0,
			wantH:     844,
		},
		{
			name:      "android 360x800 keeps 1.0 scale in 500x800 OS-min window",
			vpW:       360,
			vpH:       800,
			innerW:    500,
			innerH:    800,
			wantScale: 1.0,
			wantH:     800,
		},
		{
			name:      "tablet 768x1024 in 768x952 avoids cut-off",
			vpW:       768,
			vpH:       1024,
			innerW:    768,
			innerH:    952,
			wantScale: 1.0,
			wantH:     952,
		},
		{
			name:      "laptop 1366x768 exact fit",
			vpW:       1366,
			vpH:       768,
			innerW:    1366,
			innerH:    768,
			wantScale: 1.0,
			wantH:     768,
		},
		{
			name:      "desktop 1440x900 scaled to fit 1350x640",
			vpW:       1440,
			vpH:       900,
			innerW:    1350,
			innerH:    640,
			wantScale: 0.938,
			wantH:     682,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotScale, gotH := computeViewportScaleAndHeight(tc.vpW, tc.vpH, tc.innerW, tc.innerH)
			if math.Abs(gotScale-tc.wantScale) > 0.001 || gotH != tc.wantH {
				t.Fatalf("got (scale=%v, h=%d) want (scale=%v, h=%d)", gotScale, gotH, tc.wantScale, tc.wantH)
			}
		})
	}
}
