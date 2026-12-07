package protocol

type TargetInfo struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	URL          string `json:"url"`
	Browser      string `json:"browser"`
	Engine       string `json:"engine"` // "chromium" atau "gecko"
	IsBeta       bool   `json:"isBeta"`
	WebSocketURL string `json:"webSocketUrl"`
	TCPAddr      string `json:"tcpAddr"` // Dipakai untuk Firefox/Zen RDP (host:port)
}

type ConsoleEntry struct {
	ID        string `json:"id"`
	Level     string `json:"level"`
	Message   string `json:"message"`
	Source    string `json:"source"`
	Line      int    `json:"line"`
	Timestamp int64  `json:"timestamp"`
}

type NetworkError struct {
	ID              string            `json:"id"`
	Method          string            `json:"method"`
	URL             string            `json:"url"`
	Status          int               `json:"status"`
	StatusText      string            `json:"statusText"`
	ResourceType    string            `json:"resourceType,omitempty"`
	ResponseSize    int64             `json:"responseSize,omitempty"`
	DurationMs      int64             `json:"durationMs"`
	RequestHeaders  map[string]string `json:"requestHeaders"`
	RequestPayload  string            `json:"requestPayload"`
	ResponseHeaders map[string]string `json:"responseHeaders"`
	ResponseBody    string            `json:"responseBody"`
	Timestamp       int64             `json:"timestamp"`
}

type ViewportMetrics struct {
	Width            int     `json:"width"`
	Height           int     `json:"height"`
	DevicePixelRatio float64 `json:"devicePixelRatio"`
	UserAgent        string  `json:"userAgent"`
	Origin           string  `json:"origin"`
}

type EventHandlers struct {
	OnConsole      func(entry ConsoleEntry)
	OnNetworkError func(err NetworkError)
	OnMetadata     func(meta ViewportMetrics)
	OnDisconnect   func(reason string)
}

type DOMNodeInfo struct {
	NodeID       int    `json:"nodeId"`
	TagName      string `json:"tagName"`
	IDAttr       string `json:"idAttr"`
	ClassName    string `json:"className"`
	InitialClass string `json:"initialClass"`
	OuterHTML    string `json:"outerHtml"`
	InitialHTML  string `json:"initialHtml"`
}

type DOMPatch struct {
	HasChanges bool   `json:"hasChanges"`
	TargetTag  string `json:"targetTag"`
	DiffText   string `json:"diffText"`
}

type ScreencastOptions struct {
	Format        string `json:"format"`
	Quality       int    `json:"quality"`
	MaxWidth      int    `json:"maxWidth"`
	MaxHeight     int    `json:"maxHeight"`
	EveryNthFrame int    `json:"everyNthFrame"`
}
