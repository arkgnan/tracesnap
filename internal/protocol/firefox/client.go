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

const maxRDPPacketBytes = 64 * 1024 * 1024

type Client struct {
	conn       net.Conn
	reader     *bufio.Reader
	writeMu    sync.Mutex
	reqMu      sync.Mutex
	pendMu     sync.Mutex
	pending    map[string]chan map[string]interface{}
	evalWaitMu sync.Mutex
	evalWait   map[string]chan map[string]interface{}
	consoleAct string
	tabAct     string
	eventSeq   atomic.Int64
	handlers   protocol.EventHandlers
	closed     atomic.Bool
	dom        protocol.DOMInspector
}

func NewAdapter() protocol.Adapter {
	return &Client{
		pending:  make(map[string]chan map[string]interface{}),
		evalWait: make(map[string]chan map[string]interface{}),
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

	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, err = c.readPacket()
	_ = conn.SetReadDeadline(time.Time{})
	if err != nil {
		_ = conn.Close()
		return err
	}

	go c.readLoop()

	tabsResp, err := c.requestTimeout("root", "listTabs", nil, 5*time.Second)
	if err != nil {
		_ = c.Close()
		return err
	}

	tabs, _ := tabsResp["tabs"].([]interface{})
	if len(tabs) == 0 {
		_ = c.Close()
		return fmt.Errorf("no open tabs found in Firefox/Zen")
	}

	selectedTab, _ := tabs[0].(map[string]interface{})
	for _, rawTab := range tabs {
		tm, ok := rawTab.(map[string]interface{})
		if !ok {
			continue
		}
		tURL, _ := tm["url"].(string)
		tTitle, _ := tm["title"].(string)
		if (target.URL != "" && target.URL != "about:remote-debugging" && tURL == target.URL) ||
			(target.Title != "" && tTitle == target.Title) {
			selectedTab = tm
			break
		}
	}

	c.tabAct, _ = selectedTab["actor"].(string)
	c.consoleAct, _ = selectedTab["consoleActor"].(string)

	if c.consoleAct != "" {
		_, _ = c.requestTimeout(c.consoleAct, "startListeners", map[string]interface{}{
			"listeners": []string{"ConsoleAPI", "PageError", "NetworkActivity"},
		}, 4*time.Second)
	}

	return nil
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
				c.evalWaitMu.Unlock()
				if exists {
					select {
					case wch <- pkt:
					default:
					}
					continue
				}
			}
		}

		if pktType == "consoleAPICall" || pktType == "pageError" || pktType == "networkEvent" {
			c.handleAsyncEvent(pktType, pkt)
			continue
		}

		// Abaikan event navigasi asinkron agar tidak dianggap balasan RPC
		if pktType == "tabNavigated" || pktType == "frameUpdate" || pktType == "newGlobal" {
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

func (c *Client) handleAsyncEvent(pktType string, pkt map[string]interface{}) {
	switch pktType {
	case "consoleAPICall":
		if c.handlers.OnConsole == nil {
			return
		}
		msgObj, _ := pkt["message"].(map[string]interface{})
		level, _ := msgObj["level"].(string)
		if level == "warn" {
			level = "warning"
		}
		filename, _ := msgObj["filename"].(string)
		lineNum, _ := msgObj["lineNumber"].(float64)
		args, _ := msgObj["arguments"].([]interface{})

		parts := make([]string, 0, len(args))
		for _, a := range args {
			if gm, ok := a.(map[string]interface{}); ok {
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
	}
}

func (c *Client) SetNetworkCondition(profile string) error {
	if profile == "" || strings.EqualFold(profile, "online") {
		return nil
	}
	return fmt.Errorf("network throttling is currently supported on Chromium (CDP) sessions only")
}

func (c *Client) ClearSiteData() error {
	_, err := c.evalJS(`(async () => {
		localStorage.clear();
		sessionStorage.clear();
		document.cookie.split(";").forEach(c => {
			document.cookie = c.replace(/^ +/, "").replace(/=.*/, "=;expires=" + new Date(0).toUTCString() + ";path=/");
		});
		if (window.caches) {
			const keys = await caches.keys();
			await Promise.all(keys.map(k => caches.delete(k)));
		}
		return "ok";
	})()`)
	return err
}

func (c *Client) CaptureScreenshot() (string, error) {
	return "", fmt.Errorf("direct screenshot on Firefox [Beta] is not supported via RDP yet; use Chromium or desktop capture")
}

func (c *Client) StartScreencast(opts protocol.ScreencastOptions, onFrame func(jpegData []byte)) error {
	return fmt.Errorf("Firefox/Gecko RDP does not support CDP Page.startScreencast")
}

func (c *Client) StopScreencast() error {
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
	if c.consoleAct == "" {
		return "", fmt.Errorf("Firefox/Zen consoleActor is not ready")
	}

	resp, err := c.requestTimeout(c.consoleAct, "evaluateJSAsync", map[string]interface{}{
		"text": expr,
	}, timeout)
	if err != nil {
		return "", err
	}

	// Pada Firefox RDP modern, evaluateJSAsync mengembalikan ack {resultID} lalu paket evaluationResult terpisah
	if resID, hasID := resp["resultID"].(string); hasID && resID != "" && resp["result"] == nil {
		wch := make(chan map[string]interface{}, 1)
		c.evalWaitMu.Lock()
		c.evalWait[resID] = wch
		c.evalWaitMu.Unlock()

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
