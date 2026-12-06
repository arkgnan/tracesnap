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

type Client struct {
	conn         net.Conn
	reader       *bufio.Reader
	writeMu      sync.Mutex
	pendMu       sync.Mutex
	pending      map[string]chan map[string]interface{}
	consoleAct   string
	tabAct       string
	handlers     protocol.EventHandlers
	closed       atomic.Bool
	pickerCancel chan struct{}
	domBaseline  *protocol.DOMElementState
}

func NewAdapter() protocol.Adapter {
	return &Client{
		pending: make(map[string]chan map[string]interface{}),
	}
}

func (c *Client) Connect(target protocol.TargetInfo, handlers protocol.EventHandlers) error {
	if target.TCPAddr == "" {
		return fmt.Errorf("alamat TCP Firefox/Zen RDP kosong")
	}

	conn, err := net.DialTimeout("tcp", target.TCPAddr, 4*time.Second)
	if err != nil {
		return fmt.Errorf("gagal terhubung ke Firefox/Zen RDP (%s): %w", target.TCPAddr, err)
	}

	c.conn = conn
	c.reader = bufio.NewReader(conn)
	c.handlers = handlers
	c.closed.Store(false)

	if _, err := c.readPacket(); err != nil {
		_ = conn.Close()
		return err
	}

	go c.readLoop()

	tabsResp, err := c.request("root", "listTabs", nil)
	if err != nil {
		return err
	}

	tabs, _ := tabsResp["tabs"].([]interface{})
	if len(tabs) == 0 {
		return fmt.Errorf("tidak ada tab terbuka pada Firefox/Zen")
	}

	firstTab, _ := tabs[0].(map[string]interface{})
	c.tabAct, _ = firstTab["actor"].(string)
	c.consoleAct, _ = firstTab["consoleActor"].(string)

	if c.consoleAct != "" {
		_, _ = c.request(c.consoleAct, "startListeners", map[string]interface{}{
			"listeners": []string{"ConsoleAPI", "PageError", "NetworkActivity"},
		})
	}

	return nil
}

func (c *Client) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	_ = c.CancelElementPicker()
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
	frame := fmt.Sprintf("%d:%s", len(data), string(data))
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.conn.Write([]byte(frame))
	return err
}

func (c *Client) readPacket() (map[string]interface{}, error) {
	var lenBuf bytes.Buffer
	for {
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
	if err != nil {
		return nil, fmt.Errorf("panjang paket RDP tidak valid: %w", err)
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

func (c *Client) request(to, msgType string, extra map[string]interface{}) (map[string]interface{}, error) {
	if c.closed.Load() {
		return nil, fmt.Errorf("koneksi RDP sudah ditutup")
	}

	ch := make(chan map[string]interface{}, 1)
	c.pendMu.Lock()
	c.pending[to] = ch
	c.pendMu.Unlock()

	defer func() {
		c.pendMu.Lock()
		delete(c.pending, to)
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

	select {
	case resp := <-ch:
		return resp, nil
	case <-time.After(5 * time.Second):
		return nil, fmt.Errorf("Firefox RDP timeout untuk %s.%s", to, msgType)
	}
}

func (c *Client) readLoop() {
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

		if pktType == "consoleAPICall" || pktType == "pageError" || pktType == "networkEvent" {
			c.handleAsyncEvent(pktType, pkt)
			continue
		}

		c.pendMu.Lock()
		ch, ok := c.pending[from]
		c.pendMu.Unlock()
		if ok {
			ch <- pkt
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
		filename, _ := msgObj["filename"].(string)
		lineNum, _ := msgObj["lineNumber"].(float64)
		args, _ := msgObj["arguments"].([]interface{})

		parts := make([]string, 0, len(args))
		for _, a := range args {
			parts = append(parts, fmt.Sprintf("%v", a))
		}

		c.handlers.OnConsole(protocol.ConsoleEntry{
			ID:        fmt.Sprintf("ff-c-%d", time.Now().UnixNano()),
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
		errObj, _ := pkt["pageError"].(map[string]interface{})
		errMsg, _ := errObj["errorMessage"].(string)
		srcName, _ := errObj["sourceName"].(string)
		lineNum, _ := errObj["lineNumber"].(float64)

		c.handlers.OnConsole(protocol.ConsoleEntry{
			ID:        fmt.Sprintf("ff-e-%d", time.Now().UnixNano()),
			Level:     "error",
			Message:   errMsg,
			Source:    srcName,
			Line:      int(lineNum),
			Timestamp: time.Now().UnixMilli(),
		})
	}
}

func (c *Client) SetNetworkCondition(profile string) error {
	return nil
}

func (c *Client) ClearSiteData() error {
	if c.consoleAct == "" {
		return fmt.Errorf("consoleActor Firefox belum siap")
	}
	_, err := c.request(c.consoleAct, "evaluateJSAsync", map[string]interface{}{
		"text": `localStorage.clear(); sessionStorage.clear(); document.cookie.split(";").forEach(c => { document.cookie = c.replace(/^ +/, "").replace(/=.*/, "=;expires=" + new Date().toUTCString() + ";path=/"); });`,
	})
	return err
}

func (c *Client) CaptureScreenshot() (string, error) {
	return "", fmt.Errorf("screenshot langsung via RDP Firefox Beta akan menggunakan window capture di Fase 4")
}

func (c *Client) StartScreencast(opts protocol.ScreencastOptions, onFrame func(jpegData []byte)) error {
	return fmt.Errorf("Firefox/Gecko RDP tidak mendukung CDP Page.startScreencast")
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
	if c.consoleAct == "" {
		return "", fmt.Errorf("consoleActor Firefox/Zen belum siap")
	}

	resp, err := c.request(c.consoleAct, "evaluateJSAsync", map[string]interface{}{
		"text": expr,
	})
	if err != nil {
		return "", err
	}

	if errObj, ok := resp["exception"]; ok && errObj != nil {
		return "", fmt.Errorf("JS error di Firefox/Zen: %v", errObj)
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
		return fmt.Sprintf("%v", v), nil
	}
}

func (c *Client) ReplayInBrowser(req protocol.ReplayRequest) (protocol.ReplayResponse, error) {
	script, err := protocol.BuildBrowserFetchScript(req)
	if err != nil {
		return protocol.ReplayResponse{}, err
	}

	rawJSON, err := c.evalJS(script)
	if err != nil {
		return protocol.ReplayResponse{}, err
	}

	var out protocol.ReplayResponse
	if err := json.Unmarshal([]byte(rawJSON), &out); err != nil {
		return protocol.ReplayResponse{}, fmt.Errorf("gagal parse hasil replay Firefox/Zen: %w", err)
	}
	return out, nil
}

func (c *Client) StartElementPicker(onPicked func(state protocol.DOMElementState, err error)) error {
	_ = c.CancelElementPicker()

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
