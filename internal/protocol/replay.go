package protocol

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type ReplayRequest struct {
	Method             string            `json:"method"`
	URL                string            `json:"url"`
	QueryParams        map[string]string `json:"queryParams"`
	Headers            map[string]string `json:"headers"`
	Body               string            `json:"body"`
	Mode               string            `json:"mode"` // "backend" atau "browser"
	IncludeCredentials bool              `json:"includeCredentials,omitempty"`
}

type ReplayResponse struct {
	Status     int               `json:"status"`
	StatusText string            `json:"statusText"`
	DurationMs int64             `json:"durationMs"`
	Headers    map[string]string `json:"headers"`
	Body       string            `json:"body"`
	ModeUsed   string            `json:"modeUsed"`
	Error      string            `json:"error,omitempty"`
}

func BuildURLWithQuery(rawURL string, queryParams map[string]string) (string, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("URL tidak valid: %w", err)
	}
	if len(queryParams) > 0 {
		q := parsed.Query()
		for k, v := range queryParams {
			if strings.TrimSpace(k) == "" {
				continue
			}
			q.Set(k, v)
		}
		parsed.RawQuery = q.Encode()
	}
	return parsed.String(), nil
}

var replayHTTPClient = &http.Client{
	Timeout: 15 * time.Second,
	Transport: &http.Transport{
		DisableKeepAlives: true,
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
	},
}

func ExecuteReplayBackend(req ReplayRequest) ReplayResponse {
	start := time.Now()
	finalURL, err := BuildURLWithQuery(req.URL, req.QueryParams)
	if err != nil {
		return ReplayResponse{ModeUsed: "backend", Error: err.Error()}
	}

	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}

	var bodyReader io.Reader
	if method != http.MethodGet && method != http.MethodHead && req.Body != "" {
		bodyReader = bytes.NewBufferString(req.Body)
	}

	httpReq, err := http.NewRequest(method, finalURL, bodyReader)
	if err != nil {
		return ReplayResponse{ModeUsed: "backend", Error: err.Error()}
	}

	for k, v := range req.Headers {
		trimmed := strings.TrimSpace(k)
		if trimmed == "" || strings.HasPrefix(trimmed, ":") {
			continue
		}
		// Hindari konflik Host header saat di-set manual oleh client
		if strings.EqualFold(trimmed, "Host") {
			httpReq.Host = v
			continue
		}
		// Jangan teruskan Accept-Encoding manual agar Go tetap mendekompresi gzip secara transparan
		if strings.EqualFold(trimmed, "Accept-Encoding") {
			continue
		}
		httpReq.Header.Set(trimmed, v)
	}

	resp, err := replayHTTPClient.Do(httpReq)
	duration := time.Since(start).Milliseconds()
	if err != nil {
		return ReplayResponse{
			DurationMs: duration,
			ModeUsed:   "backend",
			Error:      err.Error(),
		}
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	respHeaders := make(map[string]string)
	for k, vals := range resp.Header {
		respHeaders[k] = strings.Join(vals, ", ")
	}

	return ReplayResponse{
		Status:     resp.StatusCode,
		StatusText: http.StatusText(resp.StatusCode),
		DurationMs: duration,
		Headers:    respHeaders,
		Body:       string(respBytes),
		ModeUsed:   "backend",
	}
}

func BuildBrowserFetchScript(req ReplayRequest) (string, error) {
	finalURL, err := BuildURLWithQuery(req.URL, req.QueryParams)
	if err != nil {
		return "", err
	}

	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}

	cleanHeaders := make(map[string]string)
	for k, v := range req.Headers {
		key := strings.TrimSpace(k)
		if key == "" || strings.HasPrefix(strings.ToLower(key), "sec-") || strings.EqualFold(key, "content-length") {
			continue
		}
		cleanHeaders[key] = v
	}

	creds := "same-origin"
	if req.IncludeCredentials {
		creds = "include"
	}
	opts := map[string]interface{}{
		"method":      method,
		"headers":     cleanHeaders,
		"credentials": creds,
	}
	if method != http.MethodGet && method != http.MethodHead && req.Body != "" {
		opts["body"] = req.Body
	}

	urlJSON, _ := json.Marshal(finalURL)
	optsJSON, _ := json.Marshal(opts)

	return fmt.Sprintf(`(async () => {
		const t0 = performance.now();
		const ctrl = new AbortController();
		const timer = setTimeout(() => ctrl.abort(), 20000);
		try {
			const init = Object.assign({}, %s, { signal: ctrl.signal });
			const res = await fetch(%s, init);
			const text = await res.text();
			const capped = text.length > 262144 ? text.slice(0, 262144) + "\n...[truncated at 256 KB]" : text;
			const hdrs = {};
			res.headers.forEach((v, k) => { hdrs[k] = v; });
			return JSON.stringify({
				status: res.status,
				statusText: res.statusText,
				durationMs: Math.round(performance.now() - t0),
				headers: hdrs,
				body: capped,
				modeUsed: "browser"
			});
		} catch (e) {
			return JSON.stringify({
				status: 0,
				statusText: "Fetch Error",
				durationMs: Math.round(performance.now() - t0),
				headers: {},
				body: "",
				modeUsed: "browser",
				error: String(e)
			});
		} finally {
			clearTimeout(timer);
		}
	})()`, string(optsJSON), string(urlJSON)), nil
}
