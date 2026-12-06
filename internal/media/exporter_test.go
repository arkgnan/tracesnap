package media

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildBugReportMarkdownAndZip(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	b64PNG := base64.StdEncoding.EncodeToString(pngBuf.Bytes())

	bundle := BugReportBundle{
		Title:            "500 Internal Server Error on Checkout",
		Steps:            "1. Open checkout\n2. Click Pay Now",
		SessionLabel:     "Pixel 7 (Chrome Mobile)",
		SessionURL:       "https://shop.example.test/checkout",
		DeviceOS:         "Pixel 7 — Android 14",
		BrowserInfo:      "Chrome Mobile 126.0",
		Viewport:         "412×915px (DPR 2.625)",
		NetworkProfile:   "fast-3g",
		IncludeMetadata:  true,
		IncludeNetwork:   true,
		IncludeConsole:   true,
		IncludeDOMDiff:   true,
		ScreenshotBase64: b64PNG,
		NetworkTraceJSON: `[{"id":"n1","method":"POST","url":"https://shop.example.test/api/pay","status":500,"statusText":"Internal Server Error","durationMs":482,"requestHeaders":{"Authorization":"Bearer secret-jwt","Content-Type":"application/json"},"requestPayload":"{\"amount\":250000}","responseBody":"{\"error\":\"lock_timeout\"}","timestamp":1700000000000}]`,
		ConsoleLogsJSON:  `[{"id":"c1","level":"error","message":"Uncaught TypeError: redirect_url undefined","source":"checkout.js","line":142,"timestamp":1700000000100}]`,
		DOMPatchText:     "--- Original <button>\n+++ Modified <button>\n@@ <button> @@\n- attr class=\"opacity-50\"\n+ attr class=\"bg-emerald-600\"",
		ReplaySummary:    "- Replayed `POST https://shop.example.test/api/pay` -> `200 OK` (`118 ms`)",
		AppVersion:       "0.1.1",
	}

	md := BuildBugReportMarkdown(bundle)
	for _, want := range []string{
		"# [TraceSnap Bug] 500 Internal Server Error on Checkout",
		"Pixel 7 — Android 14",
		"POST https://shop.example.test/api/pay",
		"Uncaught TypeError: redirect_url undefined",
		"@@ <button> @@",
		"API Replay Verification",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown missing %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "secret-jwt") {
		t.Fatalf("markdown leaked Authorization secret")
	}

	zipPath := filepath.Join(t.TempDir(), "bug-bundle.zip")
	if err := WriteBugReportZip(zipPath, bundle); err != nil {
		t.Fatalf("WriteBugReportZip failed: %v", err)
	}

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	defer zr.Close()

	files := make(map[string]string)
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open entry %s: %v", f.Name, err)
		}
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		files[f.Name] = string(b)
	}

	for _, required := range []string{"report.md", "screenshot_annotated.png", "network_trace.json", "dom_patch.diff"} {
		if _, ok := files[required]; !ok {
			t.Fatalf("missing archive entry %q (got %v)", required, files)
		}
	}
	if strings.Contains(files["network_trace.json"], "secret-jwt") {
		t.Fatalf("network_trace.json leaked Authorization secret:\n%s", files["network_trace.json"])
	}
	if !strings.Contains(files["network_trace.json"], "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in network_trace.json:\n%s", files["network_trace.json"])
	}
}
