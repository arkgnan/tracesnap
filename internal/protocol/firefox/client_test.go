package firefox

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"tracesnap/internal/protocol"
)

func writeMockRDP(w io.Writer, mu *sync.Mutex, v map[string]interface{}) {
	raw, _ := json.Marshal(v)
	frame := fmt.Sprintf("%d:%s", len(raw), string(raw))
	mu.Lock()
	_, _ = w.Write([]byte(frame))
	mu.Unlock()
}

func readMockRDP(r *bufio.Reader) (map[string]interface{}, error) {
	lenStr, err := r.ReadString(':')
	if err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(strings.TrimSuffix(lenStr, ":"))
	if err != nil {
		return nil, err
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	var pkt map[string]interface{}
	if err := json.Unmarshal(buf, &pkt); err != nil {
		return nil, err
	}
	return pkt, nil
}

func TestFirefoxRDPNetworkErrorAndScreenshot(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	const fakePNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		var writeMu sync.Mutex
		reader := bufio.NewReader(conn)

		// Handshake greeting
		writeMockRDP(conn, &writeMu, map[string]interface{}{
			"from":            "root",
			"applicationType": "browser",
		})

		evalSeq := 0
		for {
			pkt, err := readMockRDP(reader)
			if err != nil {
				return
			}
			to, _ := pkt["to"].(string)
			msgType, _ := pkt["type"].(string)

			switch {
			case to == "root" && msgType == "listTabs":
				writeMockRDP(conn, &writeMu, map[string]interface{}{
					"from": "root",
					"tabs": []interface{}{
						map[string]interface{}{
							"actor":             "server1.tab1",
							"title":             "Checkout",
							"url":               "http://localhost:8000/checkout",
							"consoleActor":      "server1.console1",
							"screenshotActor":   "server1.screenshot1",
							"browsingContextID": 42,
						},
					},
				})

			case to == "server1.console1" && msgType == "startListeners":
				writeMockRDP(conn, &writeMu, map[string]interface{}{
					"from":             "server1.console1",
					"startedListeners": []string{"ConsoleAPI", "PageError", "NetworkActivity"},
				})
				// Pancarkan sinyal 500 error dari hook fetch internal + 1 log user asli
				go func() {
					time.Sleep(20 * time.Millisecond)
					writeMockRDP(conn, &writeMu, map[string]interface{}{
						"from": "server1.console1",
						"type": "consoleAPICall",
						"message": map[string]interface{}{
							"level": "debug",
							"arguments": []interface{}{
								firefoxNetMarkerArg0,
								`{"method":"POST","url":"http://localhost:8000/api/order","status":500,"statusText":"Internal Server Error","durationMs":94,"responseBody":"{\"error\":\"db_down\"}"}`,
							},
						},
					})
					writeMockRDP(conn, &writeMu, map[string]interface{}{
						"from": "server1.console1",
						"type": "consoleAPICall",
						"message": map[string]interface{}{
							"level":      "error",
							"filename":   "app.js",
							"lineNumber": 77,
							"arguments":  []interface{}{"Order failed"},
						},
					})
				}()

			case to == "server1.console1" && msgType == "evaluateJSAsync":
				evalSeq++
				resID := fmt.Sprintf("eval-%d", evalSeq)
				writeMockRDP(conn, &writeMu, map[string]interface{}{
					"from":     "server1.console1",
					"resultID": resID,
				})
				writeMockRDP(conn, &writeMu, map[string]interface{}{
					"from":     "server1.console1",
					"type":     "evaluationResult",
					"resultID": resID,
					"result":   `{"width":390,"height":844,"devicePixelRatio":2,"userAgent":"Mozilla/5.0 Firefox/128.0","origin":"http://localhost:8000"}`,
				})

			case to == "server1.screenshot1" && msgType == "capture":
				writeMockRDP(conn, &writeMu, map[string]interface{}{
					"from": "server1.screenshot1",
					"value": map[string]interface{}{
						"data": "data:image/png;base64," + fakePNG,
					},
				})

			default:
				writeMockRDP(conn, &writeMu, map[string]interface{}{"from": to})
			}
		}
	}()

	adapter := NewAdapter()
	netCh := make(chan protocol.NetworkError, 2)
	conCh := make(chan protocol.ConsoleEntry, 2)

	if err := adapter.Connect(protocol.TargetInfo{
		Title:   "Checkout",
		URL:     "http://localhost:8000/checkout",
		Engine:  "gecko",
		TCPAddr: ln.Addr().String(),
	}, protocol.EventHandlers{
		OnNetworkError: func(ne protocol.NetworkError) { netCh <- ne },
		OnConsole:      func(ce protocol.ConsoleEntry) { conCh <- ce },
	}); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer adapter.Close()

	select {
	case ne := <-netCh:
		if ne.Status != 500 || ne.URL != "http://localhost:8000/api/order" {
			t.Fatalf("unexpected Firefox NetworkError: %+v", ne)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for Firefox 500 NetworkError")
	}

	select {
	case ce := <-conCh:
		if ce.Message != "Order failed" || ce.Line != 77 {
			t.Fatalf("unexpected Firefox ConsoleEntry (internal net marker leaked?): %+v", ce)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for Firefox ConsoleEntry")
	}

	gotShot, err := adapter.CaptureScreenshot()
	if err != nil {
		t.Fatalf("Firefox CaptureScreenshot failed: %v", err)
	}
	if gotShot != fakePNG {
		t.Fatalf("unexpected screenshot base64: %q", gotShot)
	}
}

func TestPickBestFirefoxTab(t *testing.T) {
	blankTab := map[string]interface{}{"actor": "tab0", "url": "about:blank", "title": "New Tab"}
	welcomeTab := map[string]interface{}{"actor": "tab1", "url": "about:welcome", "title": "Welcome"}
	httpTab := map[string]interface{}{"actor": "tab2", "url": "https://example.com/login", "title": "Login"}
	exactTab := map[string]interface{}{"actor": "tab3", "url": "http://localhost:8000/", "title": "App"}

	t.Run("prefers exact match over about:blank and other http", func(t *testing.T) {
		got, real := pickBestFirefoxTab([]interface{}{blankTab, httpTab, exactTab}, "http://localhost:8000/", "App")
		if !real || got["actor"] != "tab3" {
			t.Fatalf("got (%v, real=%v) want tab3 real=true", got["actor"], real)
		}
	})

	t.Run("prefers any http tab over about:blank/welcome", func(t *testing.T) {
		got, real := pickBestFirefoxTab([]interface{}{blankTab, welcomeTab, httpTab}, "http://localhost:9999/", "Other")
		if !real || got["actor"] != "tab2" {
			t.Fatalf("got (%v, real=%v) want tab2 real=true", got["actor"], real)
		}
	})

	t.Run("falls back to first tab with real=false when only about:blank", func(t *testing.T) {
		got, real := pickBestFirefoxTab([]interface{}{blankTab, welcomeTab}, "http://localhost:8000/", "")
		if real || got["actor"] != "tab0" {
			t.Fatalf("got (%v, real=%v) want tab0 real=false", got["actor"], real)
		}
	})
}

func TestFirefoxGetMetadataFallbackOnEmptyEval(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		var writeMu sync.Mutex
		reader := bufio.NewReader(conn)

		writeMockRDP(conn, &writeMu, map[string]interface{}{
			"from":            "root",
			"applicationType": "browser",
		})

		evalSeq := 0
		for {
			pkt, err := readMockRDP(reader)
			if err != nil {
				return
			}
			to, _ := pkt["to"].(string)
			msgType, _ := pkt["type"].(string)

			switch {
			case to == "root" && msgType == "listTabs":
				writeMockRDP(conn, &writeMu, map[string]interface{}{
					"from": "root",
					"tabs": []interface{}{
						map[string]interface{}{
							"actor":        "server1.tab1",
							"title":        "Unable to connect",
							"url":          "about:neterror",
							"consoleActor": "server1.console1",
						},
					},
				})

			case to == "root" && msgType == "getProcess":
				writeMockRDP(conn, &writeMu, map[string]interface{}{
					"from": "root",
					"processDescriptor": map[string]interface{}{
						"actor": "server1.proc0",
					},
				})

			case to == "server1.proc0" && msgType == "getTarget":
				writeMockRDP(conn, &writeMu, map[string]interface{}{
					"from": "server1.proc0",
					"process": map[string]interface{}{
						"consoleActor": "server1.parentConsole0",
					},
				})

			case to == "server1.console1" && msgType == "startListeners":
				writeMockRDP(conn, &writeMu, map[string]interface{}{
					"from":             "server1.console1",
					"startedListeners": []string{"ConsoleAPI"},
				})

			case to == "server1.console1" && msgType == "evaluateJSAsync":
				evalSeq++
				resID := fmt.Sprintf("tab-eval-%d", evalSeq)
				writeMockRDP(conn, &writeMu, map[string]interface{}{
					"from":     "server1.console1",
					"resultID": resID,
				})
				// Kembalikan string kosong seolah tab sedang transisi / about:neterror
				writeMockRDP(conn, &writeMu, map[string]interface{}{
					"from":     "server1.console1",
					"type":     "evaluationResult",
					"resultID": resID,
					"result":   "",
				})

			case to == "server1.parentConsole0" && msgType == "evaluateJSAsync":
				evalSeq++
				resID := fmt.Sprintf("parent-eval-%d", evalSeq)
				writeMockRDP(conn, &writeMu, map[string]interface{}{
					"from":     "server1.parentConsole0",
					"resultID": resID,
				})
				writeMockRDP(conn, &writeMu, map[string]interface{}{
					"from":     "server1.parentConsole0",
					"type":     "evaluationResult",
					"resultID": resID,
					"result":   `{"width":768,"height":920,"devicePixelRatio":2,"userAgent":"Mozilla/5.0 Firefox/136.0","origin":"http://localhost:8000"}`,
				})

			default:
				writeMockRDP(conn, &writeMu, map[string]interface{}{"from": to})
			}
		}
	}()

	adapter := NewAdapter()
	if err := adapter.Connect(protocol.TargetInfo{
		Title:   "Unable to connect",
		URL:     "about:neterror",
		Engine:  "gecko",
		TCPAddr: ln.Addr().String(),
	}, protocol.EventHandlers{}); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer adapter.Close()

	meta, err := adapter.GetMetadata()
	if err != nil {
		t.Fatalf("GetMetadata returned unexpected error on empty tab eval: %v", err)
	}
	if meta.Width != 768 || meta.Height != 920 || meta.DevicePixelRatio != 2 {
		t.Fatalf("unexpected fallback metadata: %+v", meta)
	}
}
