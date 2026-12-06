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

type Client struct {
	conn         *websocket.Conn
	urlMu        sync.RWMutex
	targetURL    string
	writeMu      sync.Mutex
	pendMu       sync.Mutex
	pending      map[int64]chan cdpEnvelope
	reqMu        sync.Mutex
	requests     map[string]cachedRequest
	seq          atomic.Int64
	handlers     protocol.EventHandlers
	closed       atomic.Bool
	pickerCancel chan struct{}
	domBaseline  *protocol.DOMElementState
	screencastMu sync.RWMutex
	screencastCb func([]byte)
	ackCh        chan int
}

func NewAdapter() protocol.Adapter {
	return &Client{
		pending:  make(map[int64]chan cdpEnvelope),
		requests: make(map[string]cachedRequest),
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
	_ = c.sendFireAndForget("Page.bringToFront", nil)

	return nil
}

func (c *Client) Close() error {
	_ = c.StopScreencast()
	if c.closed.Swap(true) {
		return nil
	}
	_ = c.CancelElementPicker()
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
	err := c.conn.WriteJSON(payload)
	c.writeMu.Unlock()
	if err != nil {
		return nil, err
	}

	select {
	case env := <-respCh:
		if env.Error != nil {
			return nil, fmt.Errorf("CDP %s error (%d): %s", method, env.Error.Code, env.Error.Message)
		}
		return env.Result, nil
	case <-time.After(6 * time.Second):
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
			ID:        fmt.Sprintf("c-%d", time.Now().UnixNano()),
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
			ID:        fmt.Sprintf("ex-%d", time.Now().UnixNano()),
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
			if len(c.requests) > 500 {
				c.requests = make(map[string]cachedRequest)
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
			return
		}

		c.reqMu.Lock()
		req, ok := c.requests[p.RequestID]
		c.reqMu.Unlock()

		methodName := "GET"
		var dur int64
		if ok {
			methodName = req.Method
			dur = time.Since(req.StartTime).Milliseconds()
		}

		go func(reqID string) {
			bodyStr := ""
			if res, err := c.sendCommand("Network.getResponseBody", map[string]interface{}{"requestId": reqID}); err == nil {
				var bodyObj struct {
					Body          string `json:"body"`
					Base64Encoded bool   `json:"base64Encoded"`
				}
				if json.Unmarshal(res, &bodyObj) == nil && !bodyObj.Base64Encoded {
					bodyStr = bodyObj.Body
				}
			}

			c.handlers.OnNetworkError(protocol.NetworkError{
				ID:              reqID,
				Method:          methodName,
				URL:             p.Response.URL,
				Status:          p.Response.Status,
				StatusText:      p.Response.StatusText,
				DurationMs:      dur,
				RequestHeaders:  req.Headers,
				RequestPayload:  req.PostData,
				ResponseHeaders: p.Response.Headers,
				ResponseBody:    bodyStr,
				Timestamp:       time.Now().UnixMilli(),
			})
		}(p.RequestID)

	case "Network.loadingFailed":
		var p struct {
			RequestID string `json:"requestId"`
			ErrorText string `json:"errorText"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil || c.handlers.OnNetworkError == nil {
			return
		}

		c.reqMu.Lock()
		req, ok := c.requests[p.RequestID]
		c.reqMu.Unlock()
		if !ok {
			return
		}

		c.handlers.OnNetworkError(protocol.NetworkError{
			ID:             p.RequestID,
			Method:         req.Method,
			URL:            req.URL,
			Status:         0,
			StatusText:     p.ErrorText,
			DurationMs:     time.Since(req.StartTime).Milliseconds(),
			RequestHeaders: req.Headers,
			RequestPayload: req.PostData,
			Timestamp:      time.Now().UnixMilli(),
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

func (c *Client) ClearSiteData() error {
	meta, err := c.GetMetadata()
	if err != nil || meta.Origin == "" {
		return fmt.Errorf("gagal membaca origin tab aktif")
	}
	_, err = c.sendCommand("Storage.clearDataForOrigin", map[string]interface{}{
		"origin":       meta.Origin,
		"storageTypes": "all",
	})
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
	res, err := c.sendCommand("Runtime.evaluate", map[string]interface{}{
		"expression":    expr,
		"awaitPromise":  true,
		"returnByValue": true,
	})
	if err != nil {
		return "", err
	}

	var evalRes struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(res, &evalRes); err != nil {
		return "", err
	}
	return evalRes.Result.Value, nil
}

func (c *Client) ReplayInBrowser(req protocol.ReplayRequest) (protocol.ReplayResponse, error) {
	script, err := protocol.BuildBrowserFetchScript(req)
	if err != nil {
		return protocol.ReplayResponse{}, err
	}

	rawVal, err := c.evalJS(script)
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
	_ = c.CancelElementPicker()
	_, _ = c.sendCommand("Page.bringToFront", nil)

	if _, err := c.evalJS(protocol.BuildStartPickerScript()); err != nil {
		return err
	}

	cancelCh := make(chan struct{})
	c.pickerCancel = cancelCh

	go func() {
		ticker := time.NewTicker(180 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-cancelCh:
				return
			case <-ticker.C:
				if c.closed.Load() {
					return
				}
				raw, err := c.evalJS(protocol.BuildPollPickedScript())
				if err != nil || raw == "" {
					continue
				}

				var probe struct {
					Cancelled bool   `json:"cancelled"`
					Error     string `json:"error"`
				}
				_ = json.Unmarshal([]byte(raw), &probe)
				if probe.Cancelled {
					_ = c.CancelElementPicker()
					if onPicked != nil {
						onPicked(protocol.DOMElementState{}, fmt.Errorf("cancelled"))
					}
					return
				}
				if probe.Error != "" {
					_ = c.CancelElementPicker()
					if onPicked != nil {
						onPicked(protocol.DOMElementState{}, fmt.Errorf("%s", probe.Error))
					}
					return
				}

				var state protocol.DOMElementState
				if err := json.Unmarshal([]byte(raw), &state); err == nil && state.TagName != "" {
					state.InitialInnerText = state.InnerText
					state.InitialOuterHTML = state.OuterHTML
					state.InitialAttributes = cloneAttrMap(state.Attributes)
					c.domBaseline = &state
					_ = c.CancelElementPicker()
					if onPicked != nil {
						onPicked(state, nil)
					}
					return
				}
			}
		}
	}()

	return nil
}

func (c *Client) CancelElementPicker() error {
	if c.pickerCancel != nil {
		close(c.pickerCancel)
		c.pickerCancel = nil
	}
	_, _ = c.evalJS(protocol.BuildStopPickerScript())
	return nil
}

func (c *Client) mutateActiveElement(action, key, value string) (protocol.DOMElementState, error) {
	raw, err := c.evalJS(protocol.BuildMutateElementScript(action, key, value))
	if err != nil {
		return protocol.DOMElementState{}, err
	}

	var probe struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal([]byte(raw), &probe)
	if probe.Error != "" {
		return protocol.DOMElementState{}, fmt.Errorf("%s", probe.Error)
	}

	var state protocol.DOMElementState
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return protocol.DOMElementState{}, err
	}
	if c.domBaseline != nil {
		state.InitialInnerText = c.domBaseline.InitialInnerText
		state.InitialOuterHTML = c.domBaseline.InitialOuterHTML
		state.InitialAttributes = cloneAttrMap(c.domBaseline.InitialAttributes)
	}
	return state, nil
}

func (c *Client) UpdateElementAttribute(key, value string) (protocol.DOMElementState, error) {
	return c.mutateActiveElement("set_attr", key, value)
}

func (c *Client) RemoveElementAttribute(key string) (protocol.DOMElementState, error) {
	return c.mutateActiveElement("remove_attr", key, "")
}

func (c *Client) UpdateElementText(text string) (protocol.DOMElementState, error) {
	return c.mutateActiveElement("set_text", "", text)
}

func (c *Client) UpdateElementHTML(html string) (protocol.DOMElementState, error) {
	return c.mutateActiveElement("set_html", "", html)
}

func (c *Client) ResetElement() (protocol.DOMElementState, error) {
	if c.domBaseline == nil {
		return protocol.DOMElementState{}, fmt.Errorf("belum ada elemen aktif yang dipilih")
	}
	return c.mutateActiveElement("set_html", "", c.domBaseline.InitialOuterHTML)
}

func (c *Client) GetDOMDiff() (protocol.DOMPatch, error) {
	if c.domBaseline == nil {
		return protocol.DOMPatch{HasChanges: false}, nil
	}

	cur, err := c.mutateActiveElement("noop", "", "")
	if err != nil {
		return protocol.DOMPatch{}, err
	}

	var lines []string
	for k, origVal := range c.domBaseline.InitialAttributes {
		curVal, exists := cur.Attributes[k]
		if !exists {
			lines = append(lines, fmt.Sprintf("- attr %s=%q", k, origVal))
		} else if curVal != origVal {
			lines = append(lines, fmt.Sprintf("- attr %s=%q\n+ attr %s=%q", k, origVal, k, curVal))
		}
	}
	for k, curVal := range cur.Attributes {
		if _, existed := c.domBaseline.InitialAttributes[k]; !existed {
			lines = append(lines, fmt.Sprintf("+ attr %s=%q", k, curVal))
		}
	}
	if c.domBaseline.InitialInnerText != cur.InnerText {
		lines = append(lines, fmt.Sprintf("- text=%q\n+ text=%q", c.domBaseline.InitialInnerText, cur.InnerText))
	}

	if len(lines) == 0 {
		return protocol.DOMPatch{HasChanges: false, TargetTag: cur.TagName}, nil
	}

	diff := fmt.Sprintf("--- Original <%s>\n+++ Modified <%s>\n%s",
		c.domBaseline.TagName, cur.TagName, strings.Join(lines, "\n"))

	return protocol.DOMPatch{
		HasChanges: true,
		TargetTag:  cur.TagName,
		DiffText:   diff,
	}, nil
}

func cloneAttrMap(src map[string]string) map[string]string {
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
