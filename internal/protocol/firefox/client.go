package firefox

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"tracesnap/internal/protocol"
)

const (
	maxRDPPacketBytes    = 64 * 1024 * 1024
	firefoxNetMarkerArg0 = "__TRACESNAP_NET__"
)

type Client struct {
	conn              net.Conn
	reader            *bufio.Reader
	writeMu           sync.Mutex
	reqMu             sync.Mutex
	pendMu            sync.Mutex
	pending           map[string]chan map[string]interface{}
	evalWaitMu        sync.Mutex
	evalWait          map[string]chan map[string]interface{}
	evalEarly         map[string]map[string]interface{}
	consoleAct        string
	parentConsoleAct  string
	tabAct            string
	screenshotAct     string
	browsingContextID float64
	netDedupMu        sync.Mutex
	recentNetEmits    map[string]int64
	rdpNetEvents      map[string]protocol.NetworkError
	eventSeq          atomic.Int64
	handlers          protocol.EventHandlers
	closed            atomic.Bool
	metaMu            sync.Mutex
	lastMeta          protocol.ViewportMetrics
	dom               protocol.DOMInspector
}

func NewAdapter() protocol.Adapter {
	return &Client{
		pending:        make(map[string]chan map[string]interface{}),
		evalWait:       make(map[string]chan map[string]interface{}),
		evalEarly:      make(map[string]map[string]interface{}),
		recentNetEmits: make(map[string]int64),
		rdpNetEvents:   make(map[string]protocol.NetworkError),
	}
}

func (c *Client) Connect(target protocol.TargetInfo, handlers protocol.EventHandlers) error {
	if target.TCPAddr == "" {
		return fmt.Errorf("Firefox/Zen RDP TCP address is empty")
	}

	conn, err := net.DialTimeout("tcp", target.TCPAddr, 4*time.Second)
	if err != nil {
		return fmt.Errorf("failed to connect to Firefox/Zen RDP (%s): %w", target.TCPAddr, err)
	}

	c.conn = conn
	c.reader = bufio.NewReader(conn)
	c.handlers = handlers
	c.closed.Store(false)
	c.metaMu.Lock()
	c.lastMeta = protocol.ViewportMetrics{}
	c.metaMu.Unlock()

	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, err = c.readPacket()
	_ = conn.SetReadDeadline(time.Time{})
	if err != nil {
		_ = conn.Close()
		return err
	}

	go c.readLoop()

	var selectedTab map[string]interface{}
	var firstTabAt time.Time
	deadline := time.Now().Add(8 * time.Second)
	for {
		tabsResp, reqErr := c.requestTimeout("root", "listTabs", nil, 3*time.Second)
		if reqErr == nil {
			tabs, _ := tabsResp["tabs"].([]interface{})
			if len(tabs) > 0 {
				if firstTabAt.IsZero() {
					firstTabAt = time.Now()
				}
				candidate, matchedRealPage := pickBestFirefoxTab(tabs, target.URL, target.Title)
				if candidate != nil {
					selectedTab = candidate
					if matchedRealPage || time.Since(firstTabAt) >= 2500*time.Millisecond {
						break
					}
				}
			}
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}

	if selectedTab == nil {
		_ = c.Close()
		return fmt.Errorf("no open tabs found in Firefox/Zen")
	}

	c.tabAct, _ = selectedTab["actor"].(string)
	c.consoleAct, _ = selectedTab["consoleActor"].(string)
	c.parentConsoleAct = ""
	c.screenshotAct, _ = selectedTab["screenshotActor"].(string)
	c.browsingContextID, _ = selectedTab["browsingContextID"].(float64)

	// Pada Firefox 115+, actor konsol/screenshot terkadang berada di dalam descriptor getTarget
	if (c.consoleAct == "" || c.screenshotAct == "") && c.tabAct != "" {
		if tgtResp, tErr := c.requestTimeout(c.tabAct, "getTarget", nil, 3*time.Second); tErr == nil {
			if frameMap, ok := tgtResp["frame"].(map[string]interface{}); ok {
				if c.consoleAct == "" {
					c.consoleAct, _ = frameMap["consoleActor"].(string)
				}
				if c.screenshotAct == "" {
					c.screenshotAct, _ = frameMap["screenshotActor"].(string)
				}
				if c.browsingContextID == 0 {
					c.browsingContextID, _ = frameMap["browsingContextID"].(float64)
				}
			}
		}
	}

	if c.screenshotAct == "" {
		if rootDesc, rErr := c.requestTimeout("root", "getRoot", nil, 2*time.Second); rErr == nil {
			c.screenshotAct, _ = rootDesc["screenshotActor"].(string)
		}
	}

	if c.consoleAct != "" {
		_, _ = c.requestTimeout(c.consoleAct, "startListeners", map[string]interface{}{
			"listeners": []string{"ConsoleAPI", "PageError", "NetworkActivity"},
		}, 4*time.Second)
		go c.installNetworkTelemetryHook()
	}

	return nil
}

func pickBestFirefoxTab(tabs []interface{}, wantURL, wantTitle string) (tab map[string]interface{}, matchedRealPage bool) {
	var firstValid map[string]interface{}
	var firstHTTP map[string]interface{}
	for _, rawTab := range tabs {
		tm, ok := rawTab.(map[string]interface{})
		if !ok {
			continue
		}
		if firstValid == nil {
			firstValid = tm
		}
		tURL, _ := tm["url"].(string)
		tTitle, _ := tm["title"].(string)
		if (wantURL != "" && wantURL != "about:remote-debugging" && tURL == wantURL) ||
			(wantTitle != "" && tTitle == wantTitle) {
			return tm, true
		}
		if firstHTTP == nil && (strings.HasPrefix(tURL, "http://") || strings.HasPrefix(tURL, "https://")) {
			firstHTTP = tm
		}
	}
	if firstHTTP != nil {
		return firstHTTP, true
	}
	return firstValid, false
}

func (c *Client) Close() error {
	_ = c.CancelElementPicker()
	if c.closed.Swap(true) {
		return nil
	}
	if c.conn != nil {
		return c.conn.Close()
	}
	return nil
}

func (c *Client) writePacket(payload map[string]interface{}) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	prefix := strconv.Itoa(len(data)) + ":"
	frame := make([]byte, len(prefix)+len(data))
	copy(frame, prefix)
	copy(frame[len(prefix):], data)

	c.writeMu.Lock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(4 * time.Second))
	_, err = c.conn.Write(frame)
	_ = c.conn.SetWriteDeadline(time.Time{})
	c.writeMu.Unlock()
	return err
}

func (c *Client) readPacket() (map[string]interface{}, error) {
	var lenBuf bytes.Buffer
	for {
		if lenBuf.Len() > 10 {
			return nil, fmt.Errorf("invalid RDP packet length prefix")
		}
		b, err := c.reader.ReadByte()
		if err != nil {
			return nil, err
		}
		if b == ':' {
			break
		}
		lenBuf.WriteByte(b)
	}

	length, err := strconv.Atoi(strings.TrimSpace(lenBuf.String()))
	if err != nil || length < 0 || length > maxRDPPacketBytes {
		return nil, fmt.Errorf("invalid RDP packet length: %q", lenBuf.String())
	}

	body := make([]byte, length)
	if _, err := io.ReadFull(c.reader, body); err != nil {
		return nil, err
	}

	var obj map[string]interface{}
	if err := json.Unmarshal(body, &obj); err != nil {
		return nil, err
	}
	return obj, nil
}

func (c *Client) requestTimeout(to, msgType string, extra map[string]interface{}, timeout time.Duration) (map[string]interface{}, error) {
	if c.closed.Load() {
		return nil, fmt.Errorf("RDP connection already closed")
	}

	// Serialisasi request per koneksi RDP agar actor yang sama tidak saling menimpa channel
	c.reqMu.Lock()
	defer c.reqMu.Unlock()

	ch := make(chan map[string]interface{}, 1)
	c.pendMu.Lock()
	c.pending[to] = ch
	c.pendMu.Unlock()

	defer func() {
		c.pendMu.Lock()
		if c.pending[to] == ch {
			delete(c.pending, to)
		}
		c.pendMu.Unlock()
	}()

	payload := map[string]interface{}{
		"to":   to,
		"type": msgType,
	}
	for k, v := range extra {
		payload[k] = v
	}

	if err := c.writePacket(payload); err != nil {
		return nil, err
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case resp := <-ch:
		return resp, nil
	case <-timer.C:
		return nil, fmt.Errorf("Firefox RDP timeout for %s.%s", to, msgType)
	}
}

func (c *Client) readLoop() {
	defer func() {
		_ = recover()
	}()

	for {
		pkt, err := c.readPacket()
		if err != nil {
			if !c.closed.Load() && c.handlers.OnDisconnect != nil {
				c.handlers.OnDisconnect(err.Error())
			}
			return
		}

		from, _ := pkt["from"].(string)
		pktType, _ := pkt["type"].(string)

		if pktType == "evaluationResult" {
			if resID, ok := pkt["resultID"].(string); ok && resID != "" {
				c.evalWaitMu.Lock()
				wch, exists := c.evalWait[resID]
				if !exists {
					if len(c.evalEarly) > 64 {
						c.evalEarly = make(map[string]map[string]interface{})
					}
					c.evalEarly[resID] = pkt
				}
				c.evalWaitMu.Unlock()
				if exists {
					select {
					case wch <- pkt:
					default:
					}
					continue
				}
				continue
			}
		}

		if pktType == "consoleAPICall" || pktType == "pageError" || pktType == "networkEvent" || pktType == "networkEventUpdate" {
			c.handleAsyncEvent(pktType, pkt)
			continue
		}

		// Pasang ulang hook jaringan saat navigasi tab baru tanpa menganggapnya balasan RPC
		if pktType == "tabNavigated" || pktType == "frameUpdate" || pktType == "newGlobal" {
			if pktType == "tabNavigated" || pktType == "newGlobal" {
				go c.installNetworkTelemetryHook()
			}
			continue
		}

		c.pendMu.Lock()
		ch, ok := c.pending[from]
		c.pendMu.Unlock()
		if ok {
			select {
			case ch <- pkt:
			default:
			}
		}
	}
}

func (c *Client) emitDedupNetworkError(ne protocol.NetworkError) {
	if c.handlers.OnNetworkError == nil {
		return
	}
	now := time.Now().UnixMilli()
	sig := fmt.Sprintf("%s|%s|%d", ne.Method, ne.URL, ne.Status)

	c.netDedupMu.Lock()
	if prevTs, exists := c.recentNetEmits[sig]; exists && now-prevTs < 600 {
		c.netDedupMu.Unlock()
		return
	}
	if len(c.recentNetEmits) > 256 {
		c.recentNetEmits = make(map[string]int64)
	}
	c.recentNetEmits[sig] = now
	c.netDedupMu.Unlock()

	if ne.ID == "" {
		ne.ID = fmt.Sprintf("ff-net-%d-%d", now, c.eventSeq.Add(1))
	}
	if ne.Timestamp == 0 {
		ne.Timestamp = now
	}
	c.handlers.OnNetworkError(ne)
}

func (c *Client) handleAsyncEvent(pktType string, pkt map[string]interface{}) {
	switch pktType {
	case "consoleAPICall":
		msgObj, _ := pkt["message"].(map[string]interface{})
		args, _ := msgObj["arguments"].([]interface{})

		// Intersep sinyal telemetri jaringan internal agar tidak tampil sebagai log user
		if len(args) >= 2 && fmt.Sprintf("%v", args[0]) == firefoxNetMarkerArg0 {
			rawPayload := ""
			switch v := args[1].(type) {
			case string:
				rawPayload = v
			case map[string]interface{}:
				if s, ok := v["initial"].(string); ok {
					rawPayload = s
				}
			}
			if rawPayload != "" {
				var ne protocol.NetworkError
				if json.Unmarshal([]byte(rawPayload), &ne) == nil && ne.URL != "" {
					c.emitDedupNetworkError(ne)
				}
			}
			return
		}

		if c.handlers.OnConsole == nil {
			return
		}
		level, _ := msgObj["level"].(string)
		if level == "warn" {
			level = "warning"
		}
		filename, _ := msgObj["filename"].(string)
		lineNum, _ := msgObj["lineNumber"].(float64)

		parts := make([]string, 0, len(args))
		for _, a := range args {
			if gm, ok := a.(map[string]interface{}); ok {
				if initStr, hasInit := gm["initial"].(string); hasInit {
					parts = append(parts, initStr)
					continue
				}
				if cls, hasCls := gm["class"].(string); hasCls {
					parts = append(parts, fmt.Sprintf("[%s]", cls))
					continue
				}
			}
			parts = append(parts, fmt.Sprintf("%v", a))
		}

		c.handlers.OnConsole(protocol.ConsoleEntry{
			ID:        fmt.Sprintf("ff-c-%d-%d", time.Now().UnixMilli(), c.eventSeq.Add(1)),
			Level:     level,
			Message:   strings.Join(parts, " "),
			Source:    filename,
			Line:      int(lineNum),
			Timestamp: time.Now().UnixMilli(),
		})

	case "pageError":
		if c.handlers.OnConsole == nil {
			return
		}
		pageErr, _ := pkt["pageError"].(map[string]interface{})
		errMsg, _ := pageErr["errorMessage"].(string)
		srcName, _ := pageErr["sourceName"].(string)
		lineNum, _ := pageErr["lineNumber"].(float64)

		c.handlers.OnConsole(protocol.ConsoleEntry{
			ID:        fmt.Sprintf("ff-err-%d-%d", time.Now().UnixMilli(), c.eventSeq.Add(1)),
			Level:     "error",
			Message:   errMsg,
			Source:    srcName,
			Line:      int(lineNum),
			Timestamp: time.Now().UnixMilli(),
		})

	case "networkEvent":
		evAct, _ := pkt["eventActor"].(map[string]interface{})
		actorID, _ := evAct["actor"].(string)
		urlStr, _ := evAct["url"].(string)
		method, _ := evAct["method"].(string)
		if actorID == "" || urlStr == "" {
			return
		}
		c.netDedupMu.Lock()
		if len(c.rdpNetEvents) > 256 {
			c.rdpNetEvents = make(map[string]protocol.NetworkError)
		}
		c.rdpNetEvents[actorID] = protocol.NetworkError{
			ID:        actorID,
			Method:    method,
			URL:       urlStr,
			Timestamp: time.Now().UnixMilli(),
		}
		c.netDedupMu.Unlock()

	case "networkEventUpdate":
		fromActor, _ := pkt["from"].(string)
		updType, _ := pkt["updateType"].(string)
		if fromActor == "" || updType != "responseStart" {
			return
		}
		respObj, _ := pkt["response"].(map[string]interface{})
		statusStr, _ := respObj["status"].(string)
		statusCode, _ := strconv.Atoi(statusStr)
		if statusCode == 0 {
			if stFloat, ok := respObj["status"].(float64); ok {
				statusCode = int(stFloat)
			}
		}
		if statusCode < 400 {
			c.netDedupMu.Lock()
			delete(c.rdpNetEvents, fromActor)
			c.netDedupMu.Unlock()
			return
		}
		statusTxt, _ := respObj["statusText"].(string)
		waitMs, _ := respObj["waitingTime"].(float64)

		c.netDedupMu.Lock()
		tracked, ok := c.rdpNetEvents[fromActor]
		delete(c.rdpNetEvents, fromActor)
		c.netDedupMu.Unlock()
		if !ok {
			return
		}
		tracked.Status = statusCode
		tracked.StatusText = statusTxt
		tracked.DurationMs = int64(waitMs)
		c.emitDedupNetworkError(tracked)
	}
}

func (c *Client) installNetworkTelemetryHook() {
	if c.closed.Load() || c.consoleAct == "" {
		return
	}
	const hookScript = `(() => {
		if (window.__traceSnapFFNetHook) return 'already';
		window.__traceSnapFFNetHook = true;
		const MARKER = '__TRACESNAP_NET__';
		const MAX_BODY = 262144;

		const emitErr = (payload) => {
			try { console.debug(MARKER, JSON.stringify(payload)); } catch (_) {}
		};

		const origFetch = window.fetch;
		if (typeof origFetch === 'function') {
			window.fetch = async function(input, init) {
				const started = performance.now();
				let url = typeof input === 'string' ? input : (input && input.url ? input.url : String(input));
				let method = (init && init.method) || (input && input.method) || 'GET';
				method = String(method).toUpperCase();
				const reqHeaders = {};
				try {
					const hSrc = (init && init.headers) || (input && input.headers);
					if (hSrc) new Headers(hSrc).forEach((v, k) => { reqHeaders[k] = v; });
				} catch (_) {}
				const reqPayload = init && typeof init.body === 'string' ? init.body.slice(0, 65536) : '';

				try {
					const resp = await origFetch.apply(this, arguments);
					if (resp.status >= 400) {
						const respHeaders = {};
						try { resp.headers.forEach((v, k) => { respHeaders[k] = v; }); } catch (_) {}
						let respBody = '';
						try {
							const txt = await resp.clone().text();
							respBody = txt.length > MAX_BODY ? txt.slice(0, MAX_BODY) + '\n...[truncated]' : txt;
						} catch (_) {}
						emitErr({
							method,
							url,
							status: resp.status,
							statusText: resp.statusText || 'HTTP Error',
							durationMs: Math.round(performance.now() - started),
							requestHeaders: reqHeaders,
							requestPayload: reqPayload,
							responseHeaders: respHeaders,
							responseBody: respBody,
							timestamp: Date.now()
						});
					}
					return resp;
				} catch (err) {
					emitErr({
						method,
						url,
						status: 0,
						statusText: err && err.message ? err.message : 'Network / CORS Error',
						durationMs: Math.round(performance.now() - started),
						requestHeaders: reqHeaders,
						requestPayload: reqPayload,
						timestamp: Date.now()
					});
					throw err;
				}
			};
		}

		const OrigXHR = window.XMLHttpRequest;
		if (OrigXHR && OrigXHR.prototype) {
			const origOpen = OrigXHR.prototype.open;
			const origSetHeader = OrigXHR.prototype.setRequestHeader;
			const origSend = OrigXHR.prototype.send;

			OrigXHR.prototype.open = function(method, url) {
				this.__tsMeta = { method: String(method || 'GET').toUpperCase(), url: String(url || ''), headers: {} };
				return origOpen.apply(this, arguments);
			};
			OrigXHR.prototype.setRequestHeader = function(k, v) {
				if (this.__tsMeta) this.__tsMeta.headers[k] = String(v);
				return origSetHeader.apply(this, arguments);
			};
			OrigXHR.prototype.send = function(body) {
				const meta = this.__tsMeta;
				if (meta) {
					meta.started = performance.now();
					meta.payload = typeof body === 'string' ? body.slice(0, 65536) : '';
					this.addEventListener('loadend', () => {
						if (this.status >= 400 || this.status === 0) {
							let respBody = '';
							try {
								if (!this.responseType || this.responseType === 'text') {
									respBody = (this.responseText || '').slice(0, MAX_BODY);
								}
							} catch (_) {}
							emitErr({
								method: meta.method,
								url: this.responseURL || meta.url,
								status: this.status,
								statusText: this.statusText || (this.status === 0 ? 'XHR Network / CORS Error' : 'HTTP Error'),
								durationMs: Math.round(performance.now() - meta.started),
								requestHeaders: meta.headers,
								requestPayload: meta.payload,
								responseBody: respBody,
								timestamp: Date.now()
							});
						}
					});
				}
				return origSend.apply(this, arguments);
			};
		}
		return 'installed';
	})()`
	_, _ = c.evalJSTimeout(hookScript, 3*time.Second)
}

func (c *Client) SetNetworkCondition(profile string) error {
	if profile == "" || strings.EqualFold(profile, "online") {
		return nil
	}
	return fmt.Errorf("network throttling is currently supported on Chromium (CDP) sessions only")
}

func (c *Client) ensureParentConsoleActor() string {
	if c.parentConsoleAct != "" {
		return c.parentConsoleAct
	}
	var procAct string
	if resp, err := c.requestTimeout("root", "getProcess", map[string]interface{}{"id": 0}, 3*time.Second); err == nil {
		if pd, ok := resp["processDescriptor"].(map[string]interface{}); ok {
			procAct, _ = pd["actor"].(string)
		}
	}
	if procAct == "" {
		if listResp, err := c.requestTimeout("root", "listProcesses", nil, 3*time.Second); err == nil {
			if procs, ok := listResp["processes"].([]interface{}); ok {
				for _, raw := range procs {
					pm, ok := raw.(map[string]interface{})
					if !ok {
						continue
					}
					if isParent, _ := pm["isParent"].(bool); isParent {
						procAct, _ = pm["actor"].(string)
						break
					}
					if idNum, ok := pm["id"].(float64); ok && idNum == 0 {
						procAct, _ = pm["actor"].(string)
						break
					}
				}
			}
		}
	}
	if procAct == "" {
		return ""
	}
	if tgtResp, err := c.requestTimeout(procAct, "getTarget", nil, 3*time.Second); err == nil {
		if procObj, ok := tgtResp["process"].(map[string]interface{}); ok {
			c.parentConsoleAct, _ = procObj["consoleActor"].(string)
		}
		if c.parentConsoleAct == "" {
			c.parentConsoleAct, _ = tgtResp["consoleActor"].(string)
		}
	}
	return c.parentConsoleAct
}

func (c *Client) SetViewportOverride(width, height int, dpr float64, mobile bool) (protocol.ViewportMetrics, error) {
	parentAct := c.ensureParentConsoleActor()
	if parentAct != "" {
		if width <= 0 || height <= 0 {
			resetScript := `(() => {
				try {
					const win = Services.wm.getMostRecentWindow("navigator:browser");
					if (!win) return "no-win";
					const br = win.gBrowser && win.gBrowser.selectedBrowser;
					if (br) {
						br.fullZoom = 1;
						if (br.browsingContext) br.browsingContext.overrideDPPX = 0;
					}
					if (win.__tracesnapOrigBounds) {
						const o = win.__tracesnapOrigBounds;
						delete win.__tracesnapOrigBounds;
						if (win.windowState === win.STATE_MAXIMIZED || win.windowState === win.STATE_FULLSCREEN) {
							win.restore();
						}
						if (o.w > 0 && o.h > 0) win.resizeTo(o.w, o.h);
						if (o.maximized) win.maximize();
					}
				} catch (_) {}
				return "ok";
			})()`
			_, _ = c.evalActorJSTimeout(parentAct, resetScript, 4*time.Second)
			time.Sleep(80 * time.Millisecond)
			return c.GetMetadata()
		}

		fitScript := fmt.Sprintf(`(() => {
			try {
				const win = Services.wm.getMostRecentWindow("navigator:browser");
				if (!win) return "no-win";
				const br = win.gBrowser && win.gBrowser.selectedBrowser;
				if (!br) return "no-br";
				if (!win.__tracesnapOrigBounds) {
					win.__tracesnapOrigBounds = {
						w: win.outerWidth,
						h: win.outerHeight,
						maximized: win.windowState === win.STATE_MAXIMIZED
					};
				}
				br.fullZoom = 1;
				if (!win.__tracesnapChrome) {
					const cw = Math.max(0, Math.min(80, Math.round(win.outerWidth - (br.clientWidth || win.innerWidth))));
					const ch = Math.max(0, Math.min(220, Math.round(win.outerHeight - (br.clientHeight || win.innerHeight))));
					win.__tracesnapChrome = {
						cw: cw || 16,
						ch: ch || 88,
						availW: (win.screen && win.screen.availWidth) || win.outerWidth,
						availH: (win.screen && win.screen.availHeight) || win.outerHeight
					};
				}
				const c = win.__tracesnapChrome;
				if (win.windowState === win.STATE_MAXIMIZED || win.windowState === win.STATE_FULLSCREEN) {
					win.restore();
				}
				const targetW = Math.min(c.availW, %d + c.cw);
				const targetH = Math.min(c.availH, %d + c.ch);
				win.resizeTo(targetW, targetH);
			} catch (_) {}
			return "ok";
		})()`, width, height)
		_, _ = c.evalActorJSTimeout(parentAct, fitScript, 4*time.Second)
		time.Sleep(100 * time.Millisecond)

		zoomScript := fmt.Sprintf(`(() => {
			try {
				const win = Services.wm.getMostRecentWindow("navigator:browser");
				if (!win) return "no-win";
				const br = win.gBrowser && win.gBrowser.selectedBrowser;
				if (!br) return "no-br";
				const c = win.__tracesnapChrome || { cw: 16, ch: 88, availW: win.outerWidth, availH: win.outerHeight };
				const actualInnerW = Math.round(br.clientWidth || 0);
				let zoom = actualInnerW > 0 ? actualInnerW / %d : 1;
				zoom = Math.max(0.25, Math.min(2.0, zoom));
				if (Math.abs(zoom - 1) < 0.015) zoom = 1;
				if (zoom > 1) {
					const desiredH = Math.min(c.availH, Math.round(%d * zoom) + c.ch);
					if (desiredH > win.outerHeight + 2) {
						win.resizeTo(win.outerWidth, desiredH);
					}
				}
				br.fullZoom = Math.round(zoom * 1000) / 1000;
				if (br.browsingContext && %g > 0) {
					br.browsingContext.overrideDPPX = %g;
				}
			} catch (_) {}
			return "ok";
		})()`, width, height, dpr, dpr)
		_, _ = c.evalActorJSTimeout(parentAct, zoomScript, 4*time.Second)
		time.Sleep(50 * time.Millisecond)
		return c.GetMetadata()
	}

	if width > 0 && height > 0 {
		_, _ = c.evalJS(fmt.Sprintf(`(() => { try { window.resizeTo(%d, %d); } catch (_) {} return 'ok'; })()`, width, height))
	}
	return c.GetMetadata()
}

func (c *Client) ClearSiteData() error {
	_, err := c.evalJS(`(async () => {
		localStorage.clear();
		sessionStorage.clear();
		document.cookie.split(";").forEach(c => {
			document.cookie = c.replace(/^ +/, "").replace(/=.*/, "=;expires=" + new Date(0).toUTCString() + ";path=/");
		});
		if (window.indexedDB && typeof indexedDB.databases === "function") {
			try {
				const dbs = await indexedDB.databases();
				await Promise.all(dbs.map(db => db && db.name ? new Promise(res => {
					const r = indexedDB.deleteDatabase(db.name);
					r.onsuccess = r.onerror = r.onblocked = () => res(true);
				}) : Promise.resolve()));
			} catch (_) {}
		}
		if (window.caches) {
			const keys = await caches.keys();
			await Promise.all(keys.map(k => caches.delete(k)));
		}
		return "ok";
	})()`)
	return err
}

func extractBase64PNG(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if idx := strings.Index(raw, "base64,"); idx != -1 {
		return raw[idx+len("base64,"):]
	}
	return raw
}

func (c *Client) CaptureScreenshot() (string, error) {
	// 1. Jalur utama: native Firefox RDP screenshotActor
	if c.screenshotAct != "" {
		captureArgs := map[string]interface{}{
			"fullpage": false,
		}
		if c.browsingContextID > 0 {
			captureArgs["browsingContextID"] = c.browsingContextID
		}
		for _, payload := range []map[string]interface{}{
			{"args": captureArgs},
			{"fullpage": false},
		} {
			resp, err := c.requestTimeout(c.screenshotAct, "capture", payload, 8*time.Second)
			if err != nil {
				continue
			}
			if valStr, ok := resp["value"].(string); ok {
				if b64 := extractBase64PNG(valStr); b64 != "" {
					return b64, nil
				}
			}
			if valMap, ok := resp["value"].(map[string]interface{}); ok {
				if dataStr, ok := valMap["data"].(string); ok {
					if b64 := extractBase64PNG(dataStr); b64 != "" {
						return b64, nil
					}
				}
				// Jika nilai berupa longStringActor pada gambar beresolusi besar
				if lsActor, ok := valMap["actor"].(string); ok && lsActor != "" {
					initStr, _ := valMap["initial"].(string)
					lengthFloat, _ := valMap["length"].(float64)
					fullStr := initStr
					if int(lengthFloat) > len(initStr) {
						if subResp, sErr := c.requestTimeout(lsActor, "substring", map[string]interface{}{
							"start": len(initStr),
							"end":   int(lengthFloat),
						}, 8*time.Second); sErr == nil {
							if rest, ok := subResp["substring"].(string); ok {
								fullStr += rest
							}
						}
					}
					if b64 := extractBase64PNG(fullStr); b64 != "" {
						return b64, nil
					}
				}
			}
		}
	}

	// 2. Jalur fallback: render viewport DOM aktif ke HTML5 Canvas (SVG foreignObject)
	const domSnapshotScript = `(async () => {
		const w = Math.max(320, window.innerWidth || 1280);
		const h = Math.max(240, window.innerHeight || 720);
		const dpr = Math.min(2, window.devicePixelRatio || 1);
		const canvas = document.createElement('canvas');
		canvas.width = Math.round(w * dpr);
		canvas.height = Math.round(h * dpr);
		const ctx = canvas.getContext('2d');
		ctx.scale(dpr, dpr);

		const bg = getComputedStyle(document.body || document.documentElement).backgroundColor;
		ctx.fillStyle = (!bg || bg === 'rgba(0, 0, 0, 0)' || bg === 'transparent') ? '#ffffff' : bg;
		ctx.fillRect(0, 0, w, h);

		const clone = document.documentElement.cloneNode(true);
		clone.querySelectorAll('script, iframe, link[rel="preload"]').forEach(n => n.remove());
		clone.querySelectorAll('img').forEach(img => {
			const src = img.getAttribute('src') || '';
			if (src && !src.startsWith('data:')) img.removeAttribute('src');
		});
		const xhtml = new XMLSerializer().serializeToString(clone);
		const svg = '<svg xmlns="http://www.w3.org/2000/svg" width="' + w + '" height="' + h + '">' +
			'<foreignObject width="100%" height="100%">' +
			'<div xmlns="http://www.w3.org/1999/xhtml" style="transform:translate(' + (-window.scrollX) + 'px,' + (-window.scrollY) + 'px);">' +
			xhtml + '</div></foreignObject></svg>';

		const url = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(svg);
		await new Promise((resolve) => {
			const img = new Image();
			img.onload = () => { try { ctx.drawImage(img, 0, 0, w, h); } catch (_) {} resolve(true); };
			img.onerror = () => resolve(false);
			img.src = url;
		});
		return canvas.toDataURL('image/png');
	})()`

	rawDataURL, err := c.evalJSTimeout(domSnapshotScript, 8*time.Second)
	if err != nil {
		return "", fmt.Errorf("Firefox screenshot capture failed: %w", err)
	}
	b64 := extractBase64PNG(rawDataURL)
	if b64 == "" {
		return "", fmt.Errorf("Firefox screenshot returned empty image")
	}
	return b64, nil
}

func (c *Client) StartScreencast(opts protocol.ScreencastOptions, onFrame func(jpegData []byte)) error {
	return fmt.Errorf("Firefox/Gecko RDP does not support CDP Page.startScreencast")
}

func (c *Client) StopScreencast() error {
	return nil
}

func (c *Client) GetMetadata() (protocol.ViewportMetrics, error) {
	const tabExpr = `JSON.stringify({width: window.innerWidth, height: window.innerHeight, devicePixelRatio: window.devicePixelRatio, userAgent: navigator.userAgent, origin: location.origin})`
	var lastErr error

	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			time.Sleep(120 * time.Millisecond)
		}
		rawVal, err := c.evalJS(tabExpr)
		if err != nil {
			lastErr = err
			continue
		}
		if strings.TrimSpace(rawVal) == "" {
			lastErr = fmt.Errorf("empty metadata payload")
			continue
		}
		var metrics protocol.ViewportMetrics
		if uErr := json.Unmarshal([]byte(rawVal), &metrics); uErr != nil {
			lastErr = uErr
			continue
		}
		if metrics.Width > 0 || metrics.Height > 0 || metrics.Origin != "" || metrics.UserAgent != "" {
			c.metaMu.Lock()
			c.lastMeta = metrics
			c.metaMu.Unlock()
			return metrics, nil
		}
	}

	if parentAct := c.ensureParentConsoleActor(); parentAct != "" {
		parentExpr := `(() => {
			try {
				const win = Services.wm.getMostRecentWindow("navigator:browser");
				if (!win) return "";
				const br = win.gBrowser && win.gBrowser.selectedBrowser;
				if (!br) return "";
				const zoom = br.fullZoom || 1;
				const dpr = (br.browsingContext && br.browsingContext.overrideDPPX > 0) ? br.browsingContext.overrideDPPX : (win.devicePixelRatio || 1);
				let origin = "";
				try {
					const pre = br.currentURI && br.currentURI.prePath;
					if (pre && pre !== "about:") origin = pre;
				} catch (_) {}
				return JSON.stringify({
					width: Math.max(0, Math.round((br.clientWidth || win.innerWidth || 0) / zoom)),
					height: Math.max(0, Math.round((br.clientHeight || win.innerHeight || 0) / zoom)),
					devicePixelRatio: dpr,
					userAgent: (win.navigator && win.navigator.userAgent) || "",
					origin
				});
			} catch (_) {
				return "";
			}
		})()`
		if pRaw, pErr := c.evalActorJSTimeout(parentAct, parentExpr, 3*time.Second); pErr == nil && strings.TrimSpace(pRaw) != "" {
			var metrics protocol.ViewportMetrics
			if json.Unmarshal([]byte(pRaw), &metrics) == nil && (metrics.Width > 0 || metrics.Height > 0 || metrics.Origin != "" || metrics.UserAgent != "") {
				c.metaMu.Lock()
				c.lastMeta = metrics
				c.metaMu.Unlock()
				return metrics, nil
			}
		}
	}

	c.metaMu.Lock()
	cached := c.lastMeta
	c.metaMu.Unlock()
	if cached.Width > 0 || cached.Height > 0 || cached.Origin != "" {
		return cached, nil
	}

	if lastErr != nil {
		return protocol.ViewportMetrics{}, lastErr
	}
	return protocol.ViewportMetrics{}, fmt.Errorf("gagal membaca metadata tab Firefox")
}

func (c *Client) evalJS(expr string) (string, error) {
	return c.evalJSTimeout(expr, 6*time.Second)
}

func (c *Client) evalJSTimeout(expr string, timeout time.Duration) (string, error) {
	return c.evalActorJSTimeout(c.consoleAct, expr, timeout)
}

func (c *Client) evalActorJSTimeout(actor, expr string, timeout time.Duration) (string, error) {
	if actor == "" {
		return "", fmt.Errorf("Firefox/Zen consoleActor is not ready")
	}

	resp, err := c.requestTimeout(actor, "evaluateJSAsync", map[string]interface{}{
		"text": expr,
	}, timeout)
	if err != nil {
		return "", err
	}

	// Pada Firefox RDP modern, evaluateJSAsync mengembalikan ack {resultID} lalu paket evaluationResult terpisah
	if resID, hasID := resp["resultID"].(string); hasID && resID != "" && resp["result"] == nil {
		wch := make(chan map[string]interface{}, 1)
		var early map[string]interface{}
		c.evalWaitMu.Lock()
		if cached, ok := c.evalEarly[resID]; ok {
			early = cached
			delete(c.evalEarly, resID)
		} else {
			c.evalWait[resID] = wch
		}
		c.evalWaitMu.Unlock()

		if early != nil {
			resp = early
		} else {
			defer func() {
				c.evalWaitMu.Lock()
				delete(c.evalWait, resID)
				c.evalWaitMu.Unlock()
			}()

			timer := time.NewTimer(timeout)
			defer timer.Stop()
			select {
			case asyncResp := <-wch:
				resp = asyncResp
			case <-timer.C:
				return "", fmt.Errorf("Firefox RDP evaluationResult timeout")
			}
		}
	}

	if errObj, ok := resp["exception"]; ok && errObj != nil {
		return "", fmt.Errorf("Firefox JS error: %v", errObj)
	}

	switch v := resp["result"].(type) {
	case string:
		return v, nil
	case map[string]interface{}:
		if strVal, ok := v["value"].(string); ok {
			return strVal, nil
		}
		b, _ := json.Marshal(v)
		return string(b), nil
	default:
		if v == nil {
			return "", nil
		}
		return fmt.Sprintf("%v", v), nil
	}
}

func (c *Client) ReplayInBrowser(req protocol.ReplayRequest) (protocol.ReplayResponse, error) {
	script, err := protocol.BuildBrowserFetchScript(req)
	if err != nil {
		return protocol.ReplayResponse{}, err
	}

	rawJSON, err := c.evalJSTimeout(script, 22*time.Second)
	if err != nil {
		return protocol.ReplayResponse{}, err
	}

	var out protocol.ReplayResponse
	if err := json.Unmarshal([]byte(rawJSON), &out); err != nil {
		return protocol.ReplayResponse{}, fmt.Errorf("failed to parse Firefox replay result: %w", err)
	}
	return out, nil
}

func (c *Client) StartElementPicker(onPicked func(state protocol.DOMElementState, err error)) error {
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
