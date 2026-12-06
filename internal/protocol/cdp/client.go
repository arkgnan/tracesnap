package cdp

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"tracesnap/internal/protocol"

	"github.com/gorilla/websocket"
)

type cdpEnvelope struct {
	ID     int64           `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type cachedRequest struct {
	Method    string
	URL       string
	Headers   map[string]string
	PostData  string
	StartTime time.Time
}

const maxCapturedResponseBodyBytes = 256 * 1024

type Client struct {
	conn          *websocket.Conn
	urlMu         sync.RWMutex
	targetURL     string
	writeMu       sync.Mutex
	pendMu        sync.Mutex
	pending       map[int64]chan cdpEnvelope
	reqMu         sync.Mutex
	requests      map[string]cachedRequest
	pendingErrors map[string]protocol.NetworkError
	seq           atomic.Int64
	eventSeq      atomic.Int64
	handlers      protocol.EventHandlers
	closed        atomic.Bool
	dom           protocol.DOMInspector
	screencastMu  sync.RWMutex
	screencastCb  func([]byte)
	ackCh         chan int
}

func NewAdapter() protocol.Adapter {
	return &Client{
		pending:       make(map[int64]chan cdpEnvelope),
		requests:      make(map[string]cachedRequest),
		pendingErrors: make(map[string]protocol.NetworkError),
	}
}

func (c *Client) Connect(target protocol.TargetInfo, handlers protocol.EventHandlers) error {
	if target.WebSocketURL == "" {
		return fmt.Errorf("webSocketUrl kosong untuk target %s", target.Title)
	}

	dialer := websocket.Dialer{HandshakeTimeout: 4 * time.Second}
	conn, _, err := dialer.Dial(target.WebSocketURL, nil)
	if err != nil {
		// Tab background Android yang baru diaktifkan terkadang butuh ~150ms menyiapkan DevTools agent
		time.Sleep(180 * time.Millisecond)
		conn, _, err = dialer.Dial(target.WebSocketURL, nil)
	}
	if err != nil {
		return fmt.Errorf("gagal terhubung ke CDP WebSocket: %w", err)
	}

	c.conn = conn
	c.urlMu.Lock()
	c.targetURL = target.URL
	c.urlMu.Unlock()
	c.handlers = handlers
	c.closed.Store(false)

	go c.readLoop()

	if _, err := c.sendCommand("Runtime.enable", nil); err != nil {
		return err
	}
	if _, err := c.sendCommand("Network.enable", map[string]interface{}{
		"maxPostDataSize": 65536,
	}); err != nil {
		return err
	}
	_, _ = c.sendCommand("Page.enable", nil)
	_, _ = c.sendCommand("Log.enable", nil)
	_ = c.sendFireAndForget("Page.bringToFront", nil)

	return nil
}

func (c *Client) Close() error {
	_ = c.StopScreencast()
	_ = c.CancelElementPicker()
	if c.closed.Swap(true) {
		return nil
	}
	if c.conn != nil {
		return c.conn.Close()
	}
	return nil
}

func (c *Client) sendFireAndForget(method string, params interface{}) error {
	if c.closed.Load() || c.conn == nil {
		return fmt.Errorf("koneksi CDP sudah ditutup")
	}
	id := c.seq.Add(1)
	payload := map[string]interface{}{
		"id":     id,
		"method": method,
	}
	if params != nil {
		payload["params"] = params
	}
	c.writeMu.Lock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	err := c.conn.WriteJSON(payload)
	_ = c.conn.SetWriteDeadline(time.Time{})
	c.writeMu.Unlock()
	return err
}

func (c *Client) sendCommand(method string, params interface{}) (json.RawMessage, error) {
	return c.sendCommandTimeout(method, params, 6*time.Second)
}

func (c *Client) sendCommandTimeout(method string, params interface{}, timeout time.Duration) (json.RawMessage, error) {
	if c.closed.Load() || c.conn == nil {
		return nil, fmt.Errorf("koneksi CDP sudah ditutup")
	}

	id := c.seq.Add(1)
	respCh := make(chan cdpEnvelope, 1)

	c.pendMu.Lock()
	c.pending[id] = respCh
	c.pendMu.Unlock()

	defer func() {
		c.pendMu.Lock()
		delete(c.pending, id)
		c.pendMu.Unlock()
	}()

	payload := map[string]interface{}{
		"id":     id,
		"method": method,
	}
	if params != nil {
		payload["params"] = params
	}

	c.writeMu.Lock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(4 * time.Second))
	err := c.conn.WriteJSON(payload)
	_ = c.conn.SetWriteDeadline(time.Time{})
	c.writeMu.Unlock()
	if err != nil {
		return nil, err
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case env := <-respCh:
		if env.Error != nil {
			return nil, fmt.Errorf("CDP %s error (%d): %s", method, env.Error.Code, env.Error.Message)
		}
		return env.Result, nil
	case <-timer.C:
		return nil, fmt.Errorf("CDP timeout menunggu respons %s", method)
	}
}

func (c *Client) readLoop() {
	for {
		_, msg, err := c.conn.ReadMessage()
		if err != nil {
			if !c.closed.Load() && c.handlers.OnDisconnect != nil {
				c.handlers.OnDisconnect(err.Error())
			}
			return
		}

		var env cdpEnvelope
		if err := json.Unmarshal(msg, &env); err != nil {
			continue
		}

		if env.ID > 0 {
			c.pendMu.Lock()
			ch, ok := c.pending[env.ID]
			c.pendMu.Unlock()
			if ok {
				ch <- env
			}
			continue
		}

		c.handleEvent(env.Method, env.Params)
	}
}

func (c *Client) handleEvent(method string, rawParams json.RawMessage) {
	switch method {
	case "Runtime.consoleAPICalled":
		var p struct {
			Type string `json:"type"`
			Args []struct {
				Type        string          `json:"type"`
				Value       interface{}     `json:"value"`
				Description string          `json:"description"`
				Preview     json.RawMessage `json:"preview"`
			} `json:"args"`
			StackTrace *struct {
				CallFrames []struct {
					URL        string `json:"url"`
					LineNumber int    `json:"lineNumber"`
				} `json:"callFrames"`
			} `json:"stackTrace"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil || c.handlers.OnConsole == nil {
			return
		}

		parts := make([]string, 0, len(p.Args))
		for _, arg := range p.Args {
			switch {
			case arg.Description != "":
				parts = append(parts, arg.Description)
			case arg.Value != nil:
				parts = append(parts, fmt.Sprintf("%v", arg.Value))
			default:
				parts = append(parts, arg.Type)
			}
		}

		src, line := "", 0
		if p.StackTrace != nil && len(p.StackTrace.CallFrames) > 0 {
			src = p.StackTrace.CallFrames[0].URL
			line = p.StackTrace.CallFrames[0].LineNumber + 1
		}

		c.handlers.OnConsole(protocol.ConsoleEntry{
			ID:        fmt.Sprintf("c-%d-%d", time.Now().UnixMilli(), c.eventSeq.Add(1)),
			Level:     p.Type,
			Message:   strings.Join(parts, " "),
			Source:    src,
			Line:      line,
			Timestamp: time.Now().UnixMilli(),
		})

	case "Runtime.exceptionThrown":
		var p struct {
			ExceptionDetails struct {
				Text       string `json:"text"`
				URL        string `json:"url"`
				LineNumber int    `json:"lineNumber"`
				Exception  *struct {
					Description string `json:"description"`
				} `json:"exception"`
			} `json:"exceptionDetails"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil || c.handlers.OnConsole == nil {
			return
		}
		msg := p.ExceptionDetails.Text
		if p.ExceptionDetails.Exception != nil && p.ExceptionDetails.Exception.Description != "" {
			msg = p.ExceptionDetails.Exception.Description
		}
		c.handlers.OnConsole(protocol.ConsoleEntry{
			ID:        fmt.Sprintf("ex-%d-%d", time.Now().UnixMilli(), c.eventSeq.Add(1)),
			Level:     "error",
			Message:   msg,
			Source:    p.ExceptionDetails.URL,
			Line:      p.ExceptionDetails.LineNumber + 1,
			Timestamp: time.Now().UnixMilli(),
		})

	case "Network.requestWillBeSent":
		var p struct {
			RequestID string `json:"requestId"`
			Request   struct {
				URL      string            `json:"url"`
				Method   string            `json:"method"`
				Headers  map[string]string `json:"headers"`
				PostData string            `json:"postData"`
			} `json:"request"`
		}
		if err := json.Unmarshal(rawParams, &p); err == nil {
			c.reqMu.Lock()
			if len(c.requests) > 600 {
				cutoff := time.Now().Add(-2 * time.Minute)
				for k, v := range c.requests {
					if v.StartTime.Before(cutoff) {
						delete(c.requests, k)
					}
				}
			}
			c.requests[p.RequestID] = cachedRequest{
				Method:    p.Request.Method,
				URL:       p.Request.URL,
				Headers:   p.Request.Headers,
				PostData:  p.Request.PostData,
				StartTime: time.Now(),
			}
			c.reqMu.Unlock()
		}

	case "Network.responseReceived":
		var p struct {
			RequestID string `json:"requestId"`
			Response  struct {
				URL        string            `json:"url"`
				Status     int               `json:"status"`
				StatusText string            `json:"statusText"`
				Headers    map[string]string `json:"headers"`
			} `json:"response"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return
		}
		if p.Response.Status < 400 || c.handlers.OnNetworkError == nil {
			if p.Response.Status > 0 && p.Response.Status < 400 {
				c.reqMu.Lock()
				delete(c.requests, p.RequestID)
				c.reqMu.Unlock()
			}
			return
		}

		c.reqMu.Lock()
		req, ok := c.requests[p.RequestID]
		delete(c.requests, p.RequestID)
		methodName := "GET"
		var dur int64
		if ok {
			methodName = req.Method
			dur = time.Since(req.StartTime).Milliseconds()
		}
		c.pendingErrors[p.RequestID] = protocol.NetworkError{
			ID:              p.RequestID,
			Method:          methodName,
			URL:             p.Response.URL,
			Status:          p.Response.Status,
			StatusText:      p.Response.StatusText,
			DurationMs:      dur,
			RequestHeaders:  req.Headers,
			RequestPayload:  req.PostData,
			ResponseHeaders: p.Response.Headers,
			Timestamp:       time.Now().UnixMilli(),
		}
		c.reqMu.Unlock()

	case "Network.loadingFinished":
		var p struct {
			RequestID string `json:"requestId"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return
		}
		c.reqMu.Lock()
		delete(c.requests, p.RequestID)
		netErr, hasErr := c.pendingErrors[p.RequestID]
		if hasErr {
			delete(c.pendingErrors, p.RequestID)
		}
		c.reqMu.Unlock()

		if hasErr && c.handlers.OnNetworkError != nil {
			go c.fetchErrorBodyAndEmit(netErr)
		}

	case "Network.loadingFailed":
		var p struct {
			RequestID       string `json:"requestId"`
			ErrorText       string `json:"errorText"`
			Canceled        bool   `json:"canceled"`
			BlockedReason   string `json:"blockedReason"`
			CorsErrorStatus *struct {
				CorsError string `json:"corsError"`
			} `json:"corsErrorStatus"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil || c.handlers.OnNetworkError == nil {
			return
		}

		c.reqMu.Lock()
		req, ok := c.requests[p.RequestID]
		delete(c.requests, p.RequestID)
		pendingNetErr, hadPending := c.pendingErrors[p.RequestID]
		delete(c.pendingErrors, p.RequestID)
		c.reqMu.Unlock()

		if hadPending {
			c.handlers.OnNetworkError(pendingNetErr)
			return
		}
		if !ok || (p.Canceled && strings.Contains(p.ErrorText, "ERR_ABORTED") && p.BlockedReason == "" && p.CorsErrorStatus == nil) {
			return
		}

		statusLabel := p.ErrorText
		if p.CorsErrorStatus != nil && p.CorsErrorStatus.CorsError != "" {
			statusLabel = fmt.Sprintf("CORS: %s (%s)", p.CorsErrorStatus.CorsError, p.ErrorText)
		} else if p.BlockedReason != "" {
			statusLabel = fmt.Sprintf("Blocked: %s (%s)", p.BlockedReason, p.ErrorText)
		}

		c.handlers.OnNetworkError(protocol.NetworkError{
			ID:             p.RequestID,
			Method:         req.Method,
			URL:            req.URL,
			Status:         0,
			StatusText:     statusLabel,
			DurationMs:     time.Since(req.StartTime).Milliseconds(),
			RequestHeaders: req.Headers,
			RequestPayload: req.PostData,
			Timestamp:      time.Now().UnixMilli(),
		})

	case "Log.entryAdded":
		if c.handlers.OnConsole == nil {
			return
		}
		var p struct {
			Entry struct {
				Source     string  `json:"source"`
				Level      string  `json:"level"`
				Text       string  `json:"text"`
				URL        string  `json:"url"`
				LineNumber int     `json:"lineNumber"`
				Timestamp  float64 `json:"timestamp"`
			} `json:"entry"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil || p.Entry.Text == "" {
			return
		}
		// Hindari duplikasi dengan Network.responseReceived 4xx/5xx biasa kecuali security/CORS/CSP
		if p.Entry.Source == "network" && strings.Contains(p.Entry.Text, "status of ") {
			return
		}
		lvl := p.Entry.Level
		if lvl == "verbose" {
			lvl = "info"
		}
		c.handlers.OnConsole(protocol.ConsoleEntry{
			ID:        fmt.Sprintf("cdp-log-%d", c.seq.Add(1)),
			Level:     lvl,
			Message:   p.Entry.Text,
			Source:    p.Entry.URL,
			Line:      p.Entry.LineNumber,
			Timestamp: time.Now().UnixMilli(),
		})

	case "Page.frameNavigated":
		var p struct {
			Frame struct {
				ParentID string `json:"parentId"`
				URL      string `json:"url"`
			} `json:"frame"`
		}
		if err := json.Unmarshal(rawParams, &p); err == nil && p.Frame.ParentID == "" && p.Frame.URL != "" {
			c.urlMu.Lock()
			c.targetURL = p.Frame.URL
			c.urlMu.Unlock()
		}

	case "Page.screencastFrame":
		var p struct {
			Data      string `json:"data"`
			SessionID int    `json:"sessionId"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return
		}

		c.screencastMu.RLock()
		cb := c.screencastCb
		if c.ackCh != nil {
			select {
			case c.ackCh <- p.SessionID:
			default:
			}
		}
		c.screencastMu.RUnlock()

		if cb != nil && p.Data != "" {
			if raw, err := base64.StdEncoding.DecodeString(p.Data); err == nil && len(raw) > 0 {
				cb(raw)
			}
		}
	}
}

func (c *Client) fetchErrorBodyAndEmit(netErr protocol.NetworkError) {
	bodyStr := ""
	if res, err := c.sendCommand("Network.getResponseBody", map[string]interface{}{"requestId": netErr.ID}); err == nil {
		var bodyObj struct {
			Body          string `json:"body"`
			Base64Encoded bool   `json:"base64Encoded"`
		}
		if json.Unmarshal(res, &bodyObj) == nil {
			if bodyObj.Base64Encoded {
				if raw, decErr := base64.StdEncoding.DecodeString(bodyObj.Body); decErr == nil {
					bodyStr = fmt.Sprintf("[binary response: %d bytes]", len(raw))
				}
			} else if len(bodyObj.Body) > maxCapturedResponseBodyBytes {
				bodyStr = bodyObj.Body[:maxCapturedResponseBodyBytes] + "\n...[truncated at 256 KB]"
			} else {
				bodyStr = bodyObj.Body
			}
		}
	}
	netErr.ResponseBody = bodyStr
	if c.handlers.OnNetworkError != nil {
		c.handlers.OnNetworkError(netErr)
	}
}

func (c *Client) SetNetworkCondition(profile string) error {
	params := map[string]interface{}{
		"offline":            false,
		"latency":            0,
		"downloadThroughput": -1,
		"uploadThroughput":   -1,
	}

	switch profile {
	case "fast-3g":
		params["latency"] = 560
		params["downloadThroughput"] = 200 * 1024
		params["uploadThroughput"] = 93 * 1024
	case "slow-3g":
		params["latency"] = 2000
		params["downloadThroughput"] = 50 * 1024
		params["uploadThroughput"] = 50 * 1024
	case "offline":
		params["offline"] = true
		params["downloadThroughput"] = 0
		params["uploadThroughput"] = 0
	}

	_, err := c.sendCommand("Network.emulateNetworkConditions", params)
	return err
}

func (c *Client) SetViewportOverride(width, height int, dpr float64, mobile bool) (protocol.ViewportMetrics, error) {
	if width <= 0 || height <= 0 {
		if _, err := c.sendCommand("Emulation.clearDeviceMetricsOverride", nil); err != nil {
			return protocol.ViewportMetrics{}, err
		}
		return c.GetMetadata()
	}
	if dpr <= 0 {
		dpr = 1
	}
	if _, err := c.sendCommand("Emulation.setDeviceMetricsOverride", map[string]interface{}{
		"width":             width,
		"height":            height,
		"deviceScaleFactor": dpr,
		"mobile":            mobile,
	}); err != nil {
		return protocol.ViewportMetrics{}, err
	}
	return c.GetMetadata()
}

func (c *Client) ClearSiteData() error {
	meta, err := c.GetMetadata()
	if err != nil || meta.Origin == "" {
		return fmt.Errorf("gagal membaca origin tab aktif")
	}
	_, err = c.sendCommand("Storage.clearDataForOrigin", map[string]interface{}{
		"origin":       meta.Origin,
		"storageTypes": "all",
	})
	_, _ = c.evalJS(`try { sessionStorage.clear(); } catch (_) {}`)
	return err
}

func (c *Client) CaptureScreenshot() (string, error) {
	c.urlMu.RLock()
	curURL := c.targetURL
	c.urlMu.RUnlock()
	if !strings.HasPrefix(curURL, "http://") && !strings.HasPrefix(curURL, "https://") {
		return "", fmt.Errorf("halaman internal browser (%s) tidak mendukung screenshot CDP; pilih tab web (http/https)", curURL)
	}

	_, _ = c.sendCommand("Page.bringToFront", nil)
	time.Sleep(150 * time.Millisecond)

	res, err := c.sendCommand("Page.captureScreenshot", map[string]interface{}{
		"format":      "png",
		"fromSurface": true,
	})
	if err != nil {
		return "", err
	}
	var out struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return "", err
	}
	return out.Data, nil
}

func (c *Client) StartScreencast(opts protocol.ScreencastOptions, onFrame func(jpegData []byte)) error {
	c.urlMu.RLock()
	curURL := c.targetURL
	c.urlMu.RUnlock()
	if strings.HasPrefix(curURL, "chrome://") ||
		strings.HasPrefix(curURL, "edge://") ||
		strings.HasPrefix(curURL, "brave://") ||
		strings.HasPrefix(curURL, "devtools://") {
		return fmt.Errorf("internal browser page (%s) does not support CDP screencast; open an http/https page", curURL)
	}

	_ = c.StopScreencast()

	_, _ = c.sendCommand("Page.enable", nil)
	_, _ = c.sendCommand("Emulation.setFocusEmulationEnabled", map[string]interface{}{"enabled": true})
	_, _ = c.sendCommand("Page.setWebLifecycleState", map[string]interface{}{"state": "active"})
	_ = c.sendFireAndForget("Page.bringToFront", nil)

	format := opts.Format
	if format == "" {
		format = "jpeg"
	}
	quality := opts.Quality
	if quality <= 0 || quality > 100 {
		quality = 82
	}
	everyNth := opts.EveryNthFrame
	if everyNth <= 0 {
		everyNth = 1
	}

	var gotFrame atomic.Bool
	wrappedCb := func(data []byte) {
		gotFrame.Store(true)
		if onFrame != nil {
			onFrame(data)
		}
	}

	ackCh := make(chan int, 32)
	c.screencastMu.Lock()
	c.screencastCb = wrappedCb
	c.ackCh = ackCh
	c.screencastMu.Unlock()

	go func(ch <-chan int) {
		for sid := range ch {
			_ = c.sendFireAndForget("Page.screencastFrameAck", map[string]interface{}{
				"sessionId": sid,
			})
		}
	}(ackCh)

	params := map[string]interface{}{
		"format":        format,
		"quality":       quality,
		"everyNthFrame": everyNth,
	}
	if opts.MaxWidth > 0 {
		params["maxWidth"] = opts.MaxWidth
	}
	if opts.MaxHeight > 0 {
		params["maxHeight"] = opts.MaxHeight
	}

	if _, err := c.sendCommand("Page.startScreencast", params); err != nil {
		_ = c.StopScreencast()
		return err
	}

	// Seed frame awal jika halaman statis pada Wayland belum memicu repaint compositor
	go func(q int) {
		time.Sleep(180 * time.Millisecond)
		if gotFrame.Load() || c.closed.Load() {
			return
		}
		res, err := c.sendCommand("Page.captureScreenshot", map[string]interface{}{
			"format":      "jpeg",
			"quality":     q,
			"fromSurface": true,
		})
		if err != nil || gotFrame.Load() {
			return
		}
		var out struct {
			Data string `json:"data"`
		}
		if json.Unmarshal(res, &out) == nil && out.Data != "" {
			if raw, decErr := base64.StdEncoding.DecodeString(out.Data); decErr == nil && len(raw) > 0 {
				c.screencastMu.RLock()
				cb := c.screencastCb
				c.screencastMu.RUnlock()
				if cb != nil && !gotFrame.Load() {
					cb(raw)
				}
			}
		}
	}(quality)

	return nil
}

func (c *Client) StopScreencast() error {
	c.screencastMu.Lock()
	ch := c.ackCh
	wasActive := c.screencastCb != nil || ch != nil
	c.screencastCb = nil
	c.ackCh = nil
	c.screencastMu.Unlock()

	if ch != nil {
		close(ch)
	}
	if wasActive && !c.closed.Load() {
		_ = c.sendFireAndForget("Page.stopScreencast", nil)
	}
	return nil
}

func (c *Client) GetMetadata() (protocol.ViewportMetrics, error) {
	rawVal, err := c.evalJS(`JSON.stringify({width: window.innerWidth, height: window.innerHeight, devicePixelRatio: window.devicePixelRatio, userAgent: navigator.userAgent, origin: location.origin})`)
	if err != nil {
		return protocol.ViewportMetrics{}, err
	}

	var metrics protocol.ViewportMetrics
	err = json.Unmarshal([]byte(rawVal), &metrics)
	return metrics, err
}

func (c *Client) evalJS(expr string) (string, error) {
	return c.evalJSTimeout(expr, 6*time.Second)
}

func (c *Client) evalJSTimeout(expr string, timeout time.Duration) (string, error) {
	res, err := c.sendCommandTimeout("Runtime.evaluate", map[string]interface{}{
		"expression":    expr,
		"awaitPromise":  true,
		"returnByValue": true,
	}, timeout)
	if err != nil {
		return "", err
	}

	var evalRes struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception *struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(res, &evalRes); err != nil {
		return "", err
	}
	if evalRes.ExceptionDetails != nil {
		if evalRes.ExceptionDetails.Exception != nil && evalRes.ExceptionDetails.Exception.Description != "" {
			return "", fmt.Errorf("%s", evalRes.ExceptionDetails.Exception.Description)
		}
		return "", fmt.Errorf("%s", evalRes.ExceptionDetails.Text)
	}
	return evalRes.Result.Value, nil
}

func (c *Client) ReplayInBrowser(req protocol.ReplayRequest) (protocol.ReplayResponse, error) {
	script, err := protocol.BuildBrowserFetchScript(req)
	if err != nil {
		return protocol.ReplayResponse{}, err
	}

	rawVal, err := c.evalJSTimeout(script, 22*time.Second)
	if err != nil {
		return protocol.ReplayResponse{}, err
	}

	var out protocol.ReplayResponse
	if err := json.Unmarshal([]byte(rawVal), &out); err != nil {
		return protocol.ReplayResponse{}, fmt.Errorf("gagal parse hasil fetch browser: %w", err)
	}
	return out, nil
}

func (c *Client) StartElementPicker(onPicked func(state protocol.DOMElementState, err error)) error {
	_ = c.sendFireAndForget("Page.bringToFront", nil)
	return c.dom.StartPicker(c.evalJS, c.closed.Load, onPicked)
}

func (c *Client) CancelElementPicker() error {
	return c.dom.CancelPicker(func(expr string) (string, error) {
		if c.closed.Load() {
			return "", nil
		}
		return c.evalJSTimeout(expr, 1500*time.Millisecond)
	})
}

func (c *Client) SelectElementBySelector(selector string) (protocol.DOMElementState, error) {
	return c.dom.SelectBySelector(c.evalJS, selector)
}

func (c *Client) UpdateElementAttribute(key, value string) (protocol.DOMElementState, error) {
	return c.dom.Mutate(c.evalJS, "set_attr", key, value)
}

func (c *Client) RemoveElementAttribute(key string) (protocol.DOMElementState, error) {
	return c.dom.Mutate(c.evalJS, "remove_attr", key, "")
}

func (c *Client) UpdateElementText(text string) (protocol.DOMElementState, error) {
	return c.dom.Mutate(c.evalJS, "set_text", "", text)
}

func (c *Client) UpdateElementHTML(html string) (protocol.DOMElementState, error) {
	return c.dom.Mutate(c.evalJS, "set_html", "", html)
}

func (c *Client) ResetElement() (protocol.DOMElementState, error) {
	return c.dom.Reset(c.evalJS)
}

func (c *Client) GetDOMDiff() (protocol.DOMPatch, error) {
	return c.dom.GetDiff(c.evalJS)
}
