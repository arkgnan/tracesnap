package media

import (
	"archive/zip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"tracesnap/internal/protocol"
)

// BugReportBundle menyimpan data datar (tanpa slice struct bersarang) agar Wails bindings tetap ringan.
type BugReportBundle struct {
	Title            string `json:"title"`
	Steps            string `json:"steps"`
	SessionLabel     string `json:"sessionLabel"`
	SessionURL       string `json:"sessionUrl"`
	DeviceOS         string `json:"deviceOs"`
	BrowserInfo      string `json:"browserInfo"`
	Viewport         string `json:"viewport"`
	NetworkProfile   string `json:"networkProfile"`
	IncludeMetadata  bool   `json:"includeMetadata"`
	IncludeNetwork   bool   `json:"includeNetwork"`
	IncludeConsole   bool   `json:"includeConsole"`
	IncludeDOMDiff   bool   `json:"includeDOMDiff"`
	ScreenshotBase64 string `json:"screenshotBase64"`
	RecordingPath    string `json:"recordingPath"`
	NetworkTraceJSON string `json:"networkTraceJson"`
	ConsoleLogsJSON  string `json:"consoleLogsJson"`
	DOMPatchText     string `json:"domPatchText"`
	ReplaySummary    string `json:"replaySummary"`
	AppVersion       string `json:"appVersion"`
}

var sensitiveHeaderNames = map[string]struct{}{
	"authorization":       {},
	"proxy-authorization": {},
	"cookie":              {},
	"set-cookie":          {},
	"x-api-key":           {},
}

func redactHeaderMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		if _, secret := sensitiveHeaderNames[strings.ToLower(strings.TrimSpace(k))]; secret {
			out[k] = "[REDACTED]"
		} else {
			out[k] = v
		}
	}
	return out
}

func parseSanitizedNetworkErrors(rawJSON string) []protocol.NetworkError {
	if strings.TrimSpace(rawJSON) == "" {
		return nil
	}
	var list []protocol.NetworkError
	if err := json.Unmarshal([]byte(rawJSON), &list); err != nil {
		return nil
	}
	for i := range list {
		list[i].RequestHeaders = redactHeaderMap(list[i].RequestHeaders)
		list[i].ResponseHeaders = redactHeaderMap(list[i].ResponseHeaders)
	}
	return list
}

func parseConsoleEntries(rawJSON string) []protocol.ConsoleEntry {
	if strings.TrimSpace(rawJSON) == "" {
		return nil
	}
	var list []protocol.ConsoleEntry
	if err := json.Unmarshal([]byte(rawJSON), &list); err != nil {
		return nil
	}
	return list
}

func truncateSnippet(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "… [truncated]"
}

// BuildBugReportMarkdown menyusun dokumen laporan bug terstruktur sesuai Spesifikasi 4.7.
func BuildBugReportMarkdown(b BugReportBundle) string {
	var sb strings.Builder

	title := strings.TrimSpace(b.Title)
	if title == "" {
		if b.SessionLabel != "" {
			title = fmt.Sprintf("Issue on %s", b.SessionLabel)
		} else {
			title = "Visual & Telemetry Bug Report"
		}
	}
	sb.WriteString(fmt.Sprintf("# [TraceSnap Bug] %s\n\n", title))

	if b.IncludeMetadata {
		sb.WriteString("## Test Environment Specification\n")
		if b.DeviceOS != "" {
			sb.WriteString(fmt.Sprintf("- **Target OS / Device:** %s\n", b.DeviceOS))
		} else if b.SessionLabel != "" {
			sb.WriteString(fmt.Sprintf("- **Target Session:** %s\n", b.SessionLabel))
		}
		if b.BrowserInfo != "" {
			sb.WriteString(fmt.Sprintf("- **Browser:** %s\n", b.BrowserInfo))
		}
		if b.SessionURL != "" {
			sb.WriteString(fmt.Sprintf("- **URL:** `%s`\n", b.SessionURL))
		}
		if b.Viewport != "" {
			sb.WriteString(fmt.Sprintf("- **Viewport:** %s\n", b.Viewport))
		}
		netProf := strings.TrimSpace(b.NetworkProfile)
		if netProf == "" {
			netProf = "online"
		}
		sb.WriteString(fmt.Sprintf("- **Network Condition:** %s\n\n", netProf))
	}

	sb.WriteString("## Summary & Reproduction Steps\n")
	if steps := strings.TrimSpace(b.Steps); steps != "" {
		sb.WriteString(steps + "\n\n")
	} else {
		sb.WriteString("_(Visual capture attached in clipboard / bundle archive)_\n\n")
	}

	if b.IncludeNetwork {
		netErrs := parseSanitizedNetworkErrors(b.NetworkTraceJSON)
		if len(netErrs) > 0 {
			sb.WriteString("## Failed Network Requests\n")
			limit := len(netErrs)
			if limit > 15 {
				limit = 15
			}
			for _, ne := range netErrs[:limit] {
				statusLabel := fmt.Sprintf("%d %s", ne.Status, strings.TrimSpace(ne.StatusText))
				if ne.Status == 0 {
					statusLabel = strings.TrimSpace(ne.StatusText)
					if statusLabel == "" {
						statusLabel = "Network Error"
					}
				}
				sb.WriteString(fmt.Sprintf("- **`%s %s`**\n", ne.Method, ne.URL))
				sb.WriteString(fmt.Sprintf("  - Status: `%s` (Duration: `%d ms`)\n", strings.TrimSpace(statusLabel), ne.DurationMs))
				if payload := truncateSnippet(ne.RequestPayload, 600); payload != "" {
					sb.WriteString(fmt.Sprintf("  - Payload: `%s`\n", payload))
				}
				if resp := truncateSnippet(ne.ResponseBody, 600); resp != "" {
					sb.WriteString(fmt.Sprintf("  - Response: `%s`\n", resp))
				}
			}
			if len(netErrs) > limit {
				sb.WriteString(fmt.Sprintf("- _(+%d more failed requests in `network_trace.json`)_\n", len(netErrs)-limit))
			}
			sb.WriteString("\n")
		}
	}

	if strings.TrimSpace(b.ReplaySummary) != "" {
		sb.WriteString("## API Replay Verification\n")
		sb.WriteString(strings.TrimSpace(b.ReplaySummary) + "\n\n")
	}

	if b.IncludeConsole {
		logs := parseConsoleEntries(b.ConsoleLogsJSON)
		var important []protocol.ConsoleEntry
		for _, item := range logs {
			if item.Level == "error" || item.Level == "warning" {
				important = append(important, item)
			}
		}
		if len(important) == 0 && len(logs) > 0 {
			important = logs
		}
		if len(important) > 0 {
			sb.WriteString("## Console Exceptions & Warnings\n")
			limit := len(important)
			if limit > 20 {
				limit = 20
			}
			for _, entry := range important[:limit] {
				loc := ""
				if entry.Source != "" {
					if entry.Line > 0 {
						loc = fmt.Sprintf(" (`%s:%d`)", entry.Source, entry.Line)
					} else {
						loc = fmt.Sprintf(" (`%s`)", entry.Source)
					}
				}
				sb.WriteString(fmt.Sprintf("- **[%s]** %s%s\n", strings.ToUpper(entry.Level), truncateSnippet(entry.Message, 500), loc))
			}
			sb.WriteString("\n")
		}
	}

	if b.IncludeDOMDiff && strings.TrimSpace(b.DOMPatchText) != "" {
		sb.WriteString("## Suggested DOM / CSS Fix\n```diff\n")
		sb.WriteString(strings.TrimSpace(b.DOMPatchText) + "\n```\n\n")
	}

	ver := strings.TrimSpace(b.AppVersion)
	if ver == "" {
		ver = "1.0"
	}
	sb.WriteString(fmt.Sprintf("---\n*Generated automatically by TraceSnap v%s*\n", ver))
	return sb.String()
}

type harNameValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

func mapToHARHeaders(m map[string]string) []harNameValue {
	if len(m) == 0 {
		return []harNameValue{}
	}
	out := make([]harNameValue, 0, len(m))
	for k, v := range m {
		out = append(out, harNameValue{Name: k, Value: v})
	}
	return out
}

func buildCompactHARJSON(netErrs []protocol.NetworkError, version string) ([]byte, error) {
	if version == "" {
		version = "1.0"
	}
	type harEntry struct {
		StartedDateTime string      `json:"startedDateTime"`
		Time            int64       `json:"time"`
		Request         interface{} `json:"request"`
		Response        interface{} `json:"response"`
	}

	entries := make([]harEntry, 0, len(netErrs))
	for _, ne := range netErrs {
		ts := time.Now().UTC()
		if ne.Timestamp > 0 {
			ts = time.UnixMilli(ne.Timestamp).UTC()
		}
		entries = append(entries, harEntry{
			StartedDateTime: ts.Format(time.RFC3339Nano),
			Time:            ne.DurationMs,
			Request: map[string]interface{}{
				"method":   ne.Method,
				"url":      ne.URL,
				"headers":  mapToHARHeaders(ne.RequestHeaders),
				"bodySize": len(ne.RequestPayload),
				"postData": map[string]string{"text": ne.RequestPayload},
			},
			Response: map[string]interface{}{
				"status":     ne.Status,
				"statusText": ne.StatusText,
				"headers":    mapToHARHeaders(ne.ResponseHeaders),
				"bodySize":   len(ne.ResponseBody),
				"content":    map[string]interface{}{"size": len(ne.ResponseBody), "text": ne.ResponseBody},
			},
		})
	}

	doc := map[string]interface{}{
		"log": map[string]interface{}{
			"version": "1.2",
			"creator": map[string]string{
				"name":    "TraceSnap",
				"version": version,
			},
			"entries": entries,
		},
	}
	return json.MarshalIndent(doc, "", "  ")
}

// WriteBugReportZip membuat arsip .zip secara atomik berisi report.md, media, network_trace.json & dom_patch.diff.
func WriteBugReportZip(destZipPath string, b BugReportBundle) error {
	if strings.TrimSpace(destZipPath) == "" {
		return fmt.Errorf("destination zip path is empty")
	}
	if err := os.MkdirAll(filepath.Dir(destZipPath), 0o755); err != nil {
		return err
	}

	tmpPath := destZipPath + ".tmp"
	outFile, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}

	zw := zip.NewWriter(outFile)

	writeBytes := func(name string, data []byte) error {
		hdr := &zip.FileHeader{
			Name:     name,
			Method:   zip.Deflate,
			Modified: time.Now(),
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}

	// 1. report.md
	reportMD := BuildBugReportMarkdown(b)
	if err := writeBytes("report.md", []byte(reportMD)); err != nil {
		_ = zw.Close()
		_ = outFile.Close()
		_ = os.Remove(tmpPath)
		return err
	}

	// 2. screenshot_annotated.png (jika ada)
	if strings.TrimSpace(b.ScreenshotBase64) != "" {
		rawPNG, decErr := base64.StdEncoding.DecodeString(strings.TrimPrefix(b.ScreenshotBase64, "data:image/png;base64,"))
		if decErr != nil {
			_ = zw.Close()
			_ = outFile.Close()
			_ = os.Remove(tmpPath)
			return fmt.Errorf("failed to decode annotated screenshot PNG: %w", decErr)
		}
		// PNG sudah terkompresi -> Store lebih cepat & ringan CPU
		hdr := &zip.FileHeader{
			Name:     "screenshot_annotated.png",
			Method:   zip.Store,
			Modified: time.Now(),
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			_ = zw.Close()
			_ = outFile.Close()
			_ = os.Remove(tmpPath)
			return err
		}
		if _, err := w.Write(rawPNG); err != nil {
			_ = zw.Close()
			_ = outFile.Close()
			_ = os.Remove(tmpPath)
			return err
		}
	}

	// 3. recording.mp4 (streaming io.Copy tanpa membebani RAM)
	if recPath := strings.TrimSpace(b.RecordingPath); recPath != "" {
		if recFile, openErr := os.Open(recPath); openErr == nil {
			hdr := &zip.FileHeader{
				Name:     "recording.mp4",
				Method:   zip.Store,
				Modified: time.Now(),
			}
			w, createErr := zw.CreateHeader(hdr)
			if createErr == nil {
				_, _ = io.Copy(w, recFile)
			}
			_ = recFile.Close()
		}
	}

	// 4. network_trace.json (selalu disertakan bila IncludeNetwork aktif)
	if b.IncludeNetwork {
		netErrs := parseSanitizedNetworkErrors(b.NetworkTraceJSON)
		harBytes, harErr := buildCompactHARJSON(netErrs, b.AppVersion)
		if harErr == nil {
			if err := writeBytes("network_trace.json", harBytes); err != nil {
				_ = zw.Close()
				_ = outFile.Close()
				_ = os.Remove(tmpPath)
				return err
			}
		}
	}

	// 5. dom_patch.diff (jika ada perubahan DOM)
	if b.IncludeDOMDiff && strings.TrimSpace(b.DOMPatchText) != "" {
		if err := writeBytes("dom_patch.diff", []byte(strings.TrimSpace(b.DOMPatchText)+"\n")); err != nil {
			_ = zw.Close()
			_ = outFile.Close()
			_ = os.Remove(tmpPath)
			return err
		}
	}

	if err := zw.Close(); err != nil {
		_ = outFile.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := outFile.Sync(); err != nil {
		_ = outFile.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := outFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}

	return os.Rename(tmpPath, destZipPath)
}
