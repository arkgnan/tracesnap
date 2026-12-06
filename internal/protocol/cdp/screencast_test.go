package cdp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"tracesnap/internal/protocol"

	"github.com/gorilla/websocket"
)

func makeTestJPEG(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 40, G: 120, B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestScreencastFramesAndAck(t *testing.T) {
	b64Frame := makeTestJPEG(t, 321, 181)
	upgrader := websocket.Upgrader{}

	var ackedMu sync.Mutex
	var ackedIDs []int
	ackDone := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()

		var writeMu sync.Mutex
		sendJSON := func(v interface{}) {
			writeMu.Lock()
			defer writeMu.Unlock()
			_ = ws.WriteJSON(v)
		}

		for {
			_, raw, err := ws.ReadMessage()
			if err != nil {
				return
			}
			var req struct {
				ID     int64                  `json:"id"`
				Method string                 `json:"method"`
				Params map[string]interface{} `json:"params"`
			}
			if json.Unmarshal(raw, &req) != nil {
				continue
			}

			switch req.Method {
			case "Page.screencastFrameAck":
				sid := int(req.Params["sessionId"].(float64))
				ackedMu.Lock()
				ackedIDs = append(ackedIDs, sid)
				if len(ackedIDs) == 3 {
					select {
					case <-ackDone:
					default:
						close(ackDone)
					}
				}
				ackedMu.Unlock()
				sendJSON(map[string]interface{}{"id": req.ID, "result": map[string]interface{}{}})

			case "Page.startScreencast":
				sendJSON(map[string]interface{}{"id": req.ID, "result": map[string]interface{}{}})
				go func() {
					for sid := 1; sid <= 3; sid++ {
						sendJSON(map[string]interface{}{
							"method": "Page.screencastFrame",
							"params": map[string]interface{}{
								"data":      b64Frame,
								"sessionId": sid,
							},
						})
						time.Sleep(15 * time.Millisecond)
					}
				}()

			default:
				sendJSON(map[string]interface{}{"id": req.ID, "result": map[string]interface{}{}})
			}
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	adapter := NewAdapter()
	err := adapter.Connect(protocol.TargetInfo{
		Title:        "Test",
		URL:          "http://localhost:3000",
		Engine:       "chromium",
		WebSocketURL: wsURL,
	}, protocol.EventHandlers{})
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer adapter.Close()

	var frameCount atomic.Int32
	err = adapter.StartScreencast(protocol.ScreencastOptions{
		Format:    "jpeg",
		Quality:   82,
		MaxWidth:  1280,
		MaxHeight: 720,
	}, func(jpegData []byte) {
		if len(jpegData) > 0 {
			frameCount.Add(1)
		}
	})
	if err != nil {
		t.Fatalf("StartScreencast failed: %v", err)
	}

	select {
	case <-ackDone:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for 3 screencastFrameAck messages; got frames=%d", frameCount.Load())
	}

	if frameCount.Load() < 3 {
		t.Fatalf("expected >= 3 decoded frames, got %d", frameCount.Load())
	}

	if err := adapter.StopScreencast(); err != nil {
		t.Fatalf("StopScreencast failed: %v", err)
	}
}

func TestScreencastStaticPageSeedFallback(t *testing.T) {
	b64Frame := makeTestJPEG(t, 400, 300)
	upgrader := websocket.Upgrader{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()

		for {
			_, raw, err := ws.ReadMessage()
			if err != nil {
				return
			}
			var req struct {
				ID     int64  `json:"id"`
				Method string `json:"method"`
			}
			if json.Unmarshal(raw, &req) != nil {
				continue
			}

			if req.Method == "Page.captureScreenshot" {
				_ = ws.WriteJSON(map[string]interface{}{
					"id":     req.ID,
					"result": map[string]interface{}{"data": b64Frame},
				})
				continue
			}
			// Page.startScreencast sengaja tidak mengirim screencastFrame (simulasi halaman statis di Wayland)
			_ = ws.WriteJSON(map[string]interface{}{"id": req.ID, "result": map[string]interface{}{}})
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	adapter := NewAdapter()
	if err := adapter.Connect(protocol.TargetInfo{
		Title:        "Static",
		URL:          "http://localhost:5173",
		Engine:       "chromium",
		WebSocketURL: wsURL,
	}, protocol.EventHandlers{}); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer adapter.Close()

	seedCh := make(chan []byte, 1)
	if err := adapter.StartScreencast(protocol.ScreencastOptions{Quality: 80}, func(jpegData []byte) {
		select {
		case seedCh <- jpegData:
		default:
		}
	}); err != nil {
		t.Fatalf("StartScreencast failed: %v", err)
	}

	select {
	case data := <-seedCh:
		if len(data) == 0 {
			t.Fatalf("empty seed frame")
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatalf("expected static-page seed frame fallback within 1.5s")
	}
}

func TestDelayed4xxBodyCaptureAndRequestCleanup(t *testing.T) {
	upgrader := websocket.Upgrader{}
	var loadingFinished atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()

		var writeMu sync.Mutex
		sendJSON := func(v interface{}) {
			writeMu.Lock()
			defer writeMu.Unlock()
			_ = ws.WriteJSON(v)
		}

		for {
			_, raw, err := ws.ReadMessage()
			if err != nil {
				return
			}
			var req struct {
				ID     int64                  `json:"id"`
				Method string                 `json:"method"`
				Params map[string]interface{} `json:"params"`
			}
			if json.Unmarshal(raw, &req) != nil {
				continue
			}

			if req.Method == "Network.getResponseBody" {
				if !loadingFinished.Load() {
					sendJSON(map[string]interface{}{
						"id":    req.ID,
						"error": map[string]interface{}{"code": -32000, "message": "No data found for resource"},
					})
					continue
				}
				sendJSON(map[string]interface{}{
					"id": req.ID,
					"result": map[string]interface{}{
						"body":          `{"error":"invalid_token"}`,
						"base64Encoded": false,
					},
				})
				continue
			}

			sendJSON(map[string]interface{}{"id": req.ID, "result": map[string]interface{}{}})

			if req.Method == "Runtime.enable" {
				go func() {
					// 1) Request 200 OK -> harus dibersihkan dari map setelah loadingFinished
					sendJSON(map[string]interface{}{
						"method": "Network.requestWillBeSent",
						"params": map[string]interface{}{
							"requestId": "req-ok",
							"timestamp": 10.0,
							"request": map[string]interface{}{
								"url":    "http://localhost:8000/api/ping",
								"method": "GET",
							},
						},
					})
					sendJSON(map[string]interface{}{
						"method": "Network.responseReceived",
						"params": map[string]interface{}{
							"requestId": "req-ok",
							"timestamp": 10.05,
							"response":  map[string]interface{}{"status": 200, "statusText": "OK"},
						},
					})
					sendJSON(map[string]interface{}{
						"method": "Network.loadingFinished",
						"params": map[string]interface{}{"requestId": "req-ok", "timestamp": 10.06},
					})

					// 2) Request 422 Error -> body baru tersedia saat Network.loadingFinished
					sendJSON(map[string]interface{}{
						"method": "Network.requestWillBeSent",
						"params": map[string]interface{}{
							"requestId": "req-err",
							"timestamp": 20.0,
							"request": map[string]interface{}{
								"url":      "http://localhost:8000/api/login",
								"method":   "POST",
								"postData": `{"user":"qa"}`,
							},
						},
					})
					sendJSON(map[string]interface{}{
						"method": "Network.responseReceived",
						"params": map[string]interface{}{
							"requestId": "req-err",
							"timestamp": 20.1,
							"response":  map[string]interface{}{"status": 422, "statusText": "Unprocessable Entity"},
						},
					})
					time.Sleep(25 * time.Millisecond)
					loadingFinished.Store(true)
					sendJSON(map[string]interface{}{
						"method": "Network.loadingFinished",
						"params": map[string]interface{}{"requestId": "req-err", "timestamp": 20.15},
					})
				}()
			}
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	client := NewAdapter().(*Client)
	errCh := make(chan protocol.NetworkError, 2)

	if err := client.Connect(protocol.TargetInfo{
		Title:        "NetTest",
		URL:          "http://localhost:8000",
		Engine:       "chromium",
		WebSocketURL: wsURL,
	}, protocol.EventHandlers{
		OnNetworkError: func(ne protocol.NetworkError) {
			errCh <- ne
		},
	}); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close()

	select {
	case got := <-errCh:
		if got.Status != 422 || got.ResponseBody != `{"error":"invalid_token"}` {
			t.Fatalf("unexpected NetworkError: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for delayed 422 NetworkError")
	}

	client.reqMu.Lock()
	remaining := len(client.requests)
	client.reqMu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected c.requests map to be empty after loadingFinished, got %d", remaining)
	}
}
