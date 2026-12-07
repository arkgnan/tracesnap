package cdp

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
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
	Method       string
	URL          string
	ResourceType string
	Headers      map[string]string
	PostData     string
	StartTime    time.Time
}

const maxCapturedResponseBodyBytes = 256 * 1024

type cdpWindowBounds struct {
	Left        int    `json:"left,omitempty"`
	Top         int    `json:"top,omitempty"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	WindowState string `json:"windowState,omitempty"`
}

type Client struct {
	conn           *websocket.Conn
	urlMu          sync.RWMutex
	targetURL      string
	wsURL          string
	targetID       string
	winMu          sync.Mutex
	origWinID      int
	origBounds     *cdpWindowBounds
	chromeW        int
	chromeH        int
	availW         int
	availH         int
	chromeMeasured bool
	writeMu        sync.Mutex
	pendMu         sync.Mutex
	pending        map[int64]chan cdpEnvelope
	reqMu          sync.Mutex
	requests       map[string]cachedRequest
	pendingErrors  map[string]protocol.NetworkError
	seq            atomic.Int64
	eventSeq       atomic.Int64
	handlers       protocol.EventHandlers
	closed         atomic.Bool
	dom            protocol.DOMInspector
	screencastMu   sync.RWMutex
	screencastCb   func([]byte)
	ackCh          chan int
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
	_, parsedTargetID, _ := deriveBrowserVersionURL(target.WebSocketURL)
	tid := target.ID
	if tid == "" {
		tid = parsedTargetID
	}
	c.winMu.Lock()
	c.wsURL = target.WebSocketURL
	c.targetID = tid
	c.origWinID = 0
	c.origBounds = nil
	c.chromeW = 0
	c.chromeH = 0
	c.availW = 0
	c.availH = 0
	c.chromeMeasured = false
	c.winMu.Unlock()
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
			Type      string `json:"type"`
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
				Method:       p.Request.Method,
				URL:          p.Request.URL,
				ResourceType: p.Type,
				Headers:      p.Request.Headers,
				PostData:     p.Request.PostData,
				StartTime:    time.Now(),
			}
			c.reqMu.Unlock()
		}

	case "Network.responseReceived":
		var p struct {
			RequestID string `json:"requestId"`
			Type      string `json:"type"`
			Response  struct {
				URL               string            `json:"url"`
				Status            int               `json:"status"`
				StatusText        string            `json:"statusText"`
				MimeType          string            `json:"mimeType"`
				EncodedDataLength float64           `json:"encodedDataLength"`
				Headers           map[string]string `json:"headers"`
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
		resType := p.Type
		if resType == "" {
			resType = req.ResourceType
		}
		if resType == "" {
			resType = p.Response.MimeType
		}
		c.pendingErrors[p.RequestID] = protocol.NetworkError{
			ID:              p.RequestID,
			Method:          methodName,
			URL:             p.Response.URL,
			Status:          p.Response.Status,
			StatusText:      p.Response.StatusText,
			ResourceType:    resType,
			ResponseSize:    int64(p.Response.EncodedDataLength),
			DurationMs:      dur,
			RequestHeaders:  req.Headers,
			RequestPayload:  req.PostData,
			ResponseHeaders: p.Response.Headers,
			Timestamp:       time.Now().UnixMilli(),
		}
		c.reqMu.Unlock()

	case "Network.loadingFinished":
		var p struct {
			RequestID         string  `json:"requestId"`
			EncodedDataLength float64 `json:"encodedDataLength"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return
		}
		c.reqMu.Lock()
		delete(c.requests, p.RequestID)
		netErr, hasErr := c.pendingErrors[p.RequestID]
		if hasErr {
			delete(c.pendingErrors, p.RequestID)
			if netErr.ResponseSize == 0 && p.EncodedDataLength > 0 {
				netErr.ResponseSize = int64(p.EncodedDataLength)
			}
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
			ResourceType:   req.ResourceType,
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

func deriveBrowserVersionURL(pageWSURL string) (versionURL, targetID string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(pageWSURL))
	if err != nil || u.Host == "" {
		return "", "", false
	}
	var scheme string
	switch strings.ToLower(u.Scheme) {
	case "ws":
		scheme = "http"
	case "wss":
		scheme = "https"
	default:
		return "", "", false
	}
	const prefix = "/devtools/page/"
	if idx := strings.Index(u.Path, prefix); idx >= 0 {
		targetID = strings.Trim(u.Path[idx+len(prefix):], "/")
	}
	return fmt.Sprintf("%s://%s/json/version", scheme, u.Host), targetID, true
}

func computeFitWindowBounds(vpW, vpH, chromeW, chromeH, availW, availH int) (winW, winH int) {
	if chromeW < 0 {
		chromeW = 0
	}
	if chromeH < 0 {
		chromeH = 0
	}
	winW = vpW + chromeW
	winH = vpH + chromeH
	if availW > 0 && winW > availW {
		winW = availW
	}
	if availH > 0 && winH > availH {
		winH = availH
	}
	return winW, winH
}

func (c *Client) withBrowserCDP(fn func(call func(method string, params map[string]interface{}) (json.RawMessage, error)) error) error {
	if err := fn(func(method string, params map[string]interface{}) (json.RawMessage, error) {
		return c.sendCommand(method, params)
	}); err == nil {
		return nil
	}

	c.winMu.Lock()
	wsURL := c.wsURL
	c.winMu.Unlock()

	versionURL, _, ok := deriveBrowserVersionURL(wsURL)
	if !ok {
		return fmt.Errorf("browser WebSocket fallback unavailable")
	}

	httpClient := &http.Client{Timeout: 2 * time.Second}
	resp, err := httpClient.Get(versionURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	var verInfo struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&verInfo); err != nil || verInfo.WebSocketDebuggerURL == "" {
		return fmt.Errorf("browser webSocketDebuggerUrl tidak ditemukan")
	}

	dialer := websocket.Dialer{HandshakeTimeout: 2 * time.Second}
	bConn, _, err := dialer.Dial(verInfo.WebSocketDebuggerURL, nil)
	if err != nil {
		return err
	}
	defer bConn.Close()

	var seq int64
	call := func(method string, params map[string]interface{}) (json.RawMessage, error) {
		seq++
		reqID := seq
		_ = bConn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		if err := bConn.WriteJSON(map[string]interface{}{
			"id":     reqID,
			"method": method,
			"params": params,
		}); err != nil {
			return nil, err
		}
		_ = bConn.SetReadDeadline(time.Now().Add(2 * time.Second))
		for {
			var env cdpEnvelope
			if err := bConn.ReadJSON(&env); err != nil {
				return nil, err
			}
			if env.ID != reqID {
				continue
			}
			if env.Error != nil {
				return nil, fmt.Errorf("CDP error %d: %s", env.Error.Code, env.Error.Message)
			}
			return env.Result, nil
		}
	}

	return fn(call)
}

func clampInt(v, minVal, maxVal int) int {
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

func computeViewportScaleAndHeight(vpW, vpH, actualInnerW, actualInnerH int) (scale float64, emuH int) {
	scale = 1.0
	emuH = vpH
	if vpW > 0 && actualInnerW > 0 && actualInnerW < vpW {
		raw := float64(actualInnerW) / float64(vpW)
		if raw < 0.25 {
			raw = 0.25
		}
		if math.Abs(raw-1.0) >= 0.015 {
			scale = math.Round(raw*1000) / 1000
		}
	}
	if actualInnerH > 0 && scale > 0 {
		maxFitH := int(math.Floor(float64(actualInnerH) / scale))
		if maxFitH >= 200 && emuH > maxFitH {
			emuH = maxFitH
		}
	}
	return scale, emuH
}

func (c *Client) measureWindowChrome() (availW, availH int) {
	c.winMu.Lock()
	if c.chromeMeasured {
		availW = c.availW
		availH = c.availH
		c.winMu.Unlock()
		return availW, availH
	}
	c.winMu.Unlock()

	raw, err := c.evalJS(`JSON.stringify({
		outerW: window.outerWidth || 0,
		outerH: window.outerHeight || 0,
		innerW: window.innerWidth || 0,
		innerH: window.innerHeight || 0,
		availW: (window.screen && window.screen.availWidth) || 0,
		availH: (window.screen && window.screen.availHeight) || 0
	})`)

	var m struct {
		OuterW int `json:"outerW"`
		OuterH int `json:"outerH"`
		InnerW int `json:"innerW"`
		InnerH int `json:"innerH"`
		AvailW int `json:"availW"`
		AvailH int `json:"availH"`
	}
	chromeW := 16
	chromeH := 88
	if err == nil && json.Unmarshal([]byte(raw), &m) == nil {
		availW = m.AvailW
		availH = m.AvailH
		if m.OuterW > 0 && m.InnerW > 0 && m.OuterH > 0 && m.InnerH > 0 {
			chromeW = clampInt(m.OuterW-m.InnerW, 0, 80)
			chromeH = clampInt(m.OuterH-m.InnerH, 0, 220)
		}
	}

	c.winMu.Lock()
	if !c.chromeMeasured {
		c.chromeW = chromeW
		c.chromeH = chromeH
		c.availW = availW
		c.availH = availH
		c.chromeMeasured = true
	} else {
		availW = c.availW
		availH = c.availH
	}
	c.winMu.Unlock()
	return availW, availH
}

func (c *Client) fitWindowToViewport(vpW, vpH, availW, availH int) (actualInnerW, actualInnerH int) {
	c.winMu.Lock()
	targetID := c.targetID
	chromeW := c.chromeW
	chromeH := c.chromeH
	c.winMu.Unlock()

	_ = c.withBrowserCDP(func(call func(method string, params map[string]interface{}) (json.RawMessage, error)) error {
		params := map[string]interface{}{}
		if targetID != "" {
			params["targetId"] = targetID
		}
		res, err := call("Browser.getWindowForTarget", params)
		if err != nil {
			return err
		}
		var winInfo struct {
			WindowID int             `json:"windowId"`
			Bounds   cdpWindowBounds `json:"bounds"`
		}
		if err := json.Unmarshal(res, &winInfo); err != nil || winInfo.WindowID == 0 {
			return fmt.Errorf("gagal membaca windowId target")
		}

		c.winMu.Lock()
		if c.origBounds == nil {
			saved := winInfo.Bounds
			c.origWinID = winInfo.WindowID
			c.origBounds = &saved
		}
		c.winMu.Unlock()

		winW, winH := computeFitWindowBounds(vpW, vpH, chromeW, chromeH, availW, availH)
		if winInfo.Bounds.WindowState == "maximized" || winInfo.Bounds.WindowState == "fullscreen" {
			_, _ = call("Browser.setWindowBounds", map[string]interface{}{
				"windowId": winInfo.WindowID,
				"bounds": map[string]interface{}{
					"windowState": "normal",
				},
			})
		}
		if _, err := call("Browser.setWindowBounds", map[string]interface{}{
			"windowId": winInfo.WindowID,
			"bounds": map[string]interface{}{
				"windowState": "normal",
				"width":       winW,
				"height":      winH,
			},
		}); err != nil {
			return err
		}

		// Tunggu window manager menyelesaikan resize lalu baca ukuran aktual (misal minimum lebar Chrome ~500px)
		time.Sleep(90 * time.Millisecond)
		if afterRes, aErr := call("Browser.getWindowForTarget", params); aErr == nil {
			var actualInfo struct {
				Bounds cdpWindowBounds `json:"bounds"`
			}
			if json.Unmarshal(afterRes, &actualInfo) == nil && actualInfo.Bounds.Width > 0 && actualInfo.Bounds.Height > 0 {
				actualInnerW = max(1, actualInfo.Bounds.Width-chromeW)
				actualInnerH = max(1, actualInfo.Bounds.Height-chromeH)
			}
		}
		return nil
	})
	return actualInnerW, actualInnerH
}

func (c *Client) restoreWindowBounds() {
	c.winMu.Lock()
	orig := c.origBounds
	winID := c.origWinID
	c.origBounds = nil
	c.winMu.Unlock()

	if orig == nil || winID == 0 {
		return
	}

	_ = c.withBrowserCDP(func(call func(method string, params map[string]interface{}) (json.RawMessage, error)) error {
		if orig.Width > 0 && orig.Height > 0 {
			_, _ = call("Browser.setWindowBounds", map[string]interface{}{
				"windowId": winID,
				"bounds": map[string]interface{}{
					"windowState": "normal",
					"width":       orig.Width,
					"height":      orig.Height,
				},
			})
		}
		if orig.WindowState == "maximized" {
			_, _ = call("Browser.setWindowBounds", map[string]interface{}{
				"windowId": winID,
				"bounds": map[string]interface{}{
					"windowState": "maximized",
				},
			})
		}
		return nil
	})
}

func (c *Client) SetViewportOverride(width, height int, dpr float64, mobile bool) (protocol.ViewportMetrics, error) {
	if width <= 0 || height <= 0 {
		if _, err := c.sendCommand("Emulation.clearDeviceMetricsOverride", nil); err != nil {
			return protocol.ViewportMetrics{}, err
		}
		c.restoreWindowBounds()
		time.Sleep(50 * time.Millisecond)
		return c.GetMetadata()
	}
	if dpr <= 0 {
		dpr = 1
	}
	_, _ = c.sendCommand("Emulation.clearDeviceMetricsOverride", nil)
	availW, availH := c.measureWindowChrome()
	actualInnerW, actualInnerH := c.fitWindowToViewport(width, height, availW, availH)
	scale, emuH := computeViewportScaleAndHeight(width, height, actualInnerW, actualInnerH)
	if _, err := c.sendCommand("Emulation.setDeviceMetricsOverride", map[string]interface{}{
		"width":             width,
		"height":            emuH,
		"deviceScaleFactor": dpr,
		"mobile":            mobile,
		"scale":             scale,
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
