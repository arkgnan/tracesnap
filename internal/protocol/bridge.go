package protocol

import (
	"fmt"
	"sync"
)

type Adapter interface {
	Connect(target TargetInfo, handlers EventHandlers) error
	Close() error
	SetNetworkCondition(profile string) error
	SetViewportOverride(width, height int, dpr float64, mobile bool) (ViewportMetrics, error)
	ClearSiteData() error
	CaptureScreenshot() (string, error)
	StartScreencast(opts ScreencastOptions, onFrame func(jpegData []byte)) error
	StopScreencast() error
	GetMetadata() (ViewportMetrics, error)
	ReplayInBrowser(req ReplayRequest) (ReplayResponse, error)
	StartElementPicker(onPicked func(state DOMElementState, err error)) error
	CancelElementPicker() error
	SelectElementBySelector(selector string) (DOMElementState, error)
	UpdateElementAttribute(key, value string) (DOMElementState, error)
	RemoveElementAttribute(key string) (DOMElementState, error)
	UpdateElementText(text string) (DOMElementState, error)
	UpdateElementHTML(html string) (DOMElementState, error)
	ResetElement() (DOMElementState, error)
	GetDOMDiff() (DOMPatch, error)
}

type AdapterFactory func() Adapter

type SessionManager struct {
	mu        sync.Mutex
	gen       uint64
	active    Adapter
	target    *TargetInfo
	factories map[string]AdapterFactory
}

func NewSessionManager() *SessionManager {
	return &SessionManager{
		factories: make(map[string]AdapterFactory),
	}
}

func (m *SessionManager) RegisterEngine(engine string, factory AdapterFactory) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.factories[engine] = factory
}

func (m *SessionManager) Connect(target TargetInfo, handlers EventHandlers) error {
	m.mu.Lock()
	m.gen++
	myGen := m.gen
	prev := m.active
	m.active = nil
	m.target = nil

	factory, ok := m.factories[target.Engine]
	if !ok {
		m.mu.Unlock()
		if prev != nil {
			_ = prev.Close()
		}
		return fmt.Errorf("engine protokol tidak didukung: %s", target.Engine)
	}

	adapter := factory()
	m.mu.Unlock()

	if prev != nil {
		_ = prev.Close()
	}

	origOnDisconnect := handlers.OnDisconnect
	wrappedHandlers := handlers
	wrappedHandlers.OnDisconnect = func(reason string) {
		shouldEmit := false
		m.mu.Lock()
		if m.gen == myGen && m.active == adapter {
			m.active = nil
			m.target = nil
			shouldEmit = true
		}
		m.mu.Unlock()
		if shouldEmit && origOnDisconnect != nil {
			origOnDisconnect(reason)
		}
	}

	if err := adapter.Connect(target, wrappedHandlers); err != nil {
		_ = adapter.Close()
		return err
	}

	m.mu.Lock()
	if m.gen != myGen {
		m.mu.Unlock()
		_ = adapter.Close()
		return fmt.Errorf("koneksi sesi digantikan oleh koneksi baru")
	}
	m.active = adapter
	m.target = &target
	m.mu.Unlock()

	// Ambil metadata secara asinkron agar perpindahan antar tab (khususnya tab berat/loading) tidak memblokir UI
	go func(ad Adapter, h EventHandlers, gen uint64) {
		meta, err := ad.GetMetadata()
		if err != nil || h.OnMetadata == nil {
			return
		}
		m.mu.Lock()
		stillActive := m.gen == gen && m.active == ad
		m.mu.Unlock()
		if stillActive {
			h.OnMetadata(meta)
		}
	}(adapter, handlers, myGen)

	return nil
}

func (m *SessionManager) Disconnect() error {
	m.mu.Lock()
	m.gen++
	active := m.active
	m.active = nil
	m.target = nil
	m.mu.Unlock()
	if active != nil {
		return active.Close()
	}
	return nil
}

func (m *SessionManager) SetNetworkCondition(profile string) error {
	m.mu.Lock()
	adapter := m.active
	m.mu.Unlock()
	if adapter == nil {
		return fmt.Errorf("tidak ada sesi browser aktif")
	}
	return adapter.SetNetworkCondition(profile)
}

func (m *SessionManager) SetViewportOverride(width, height int, dpr float64, mobile bool) (ViewportMetrics, error) {
	m.mu.Lock()
	adapter := m.active
	m.mu.Unlock()
	if adapter == nil {
		return ViewportMetrics{}, fmt.Errorf("tidak ada sesi browser aktif")
	}
	return adapter.SetViewportOverride(width, height, dpr, mobile)
}

func (m *SessionManager) ClearSiteData() error {
	m.mu.Lock()
	adapter := m.active
	m.mu.Unlock()
	if adapter == nil {
		return fmt.Errorf("tidak ada sesi browser aktif")
	}
	return adapter.ClearSiteData()
}

func (m *SessionManager) CaptureScreenshot() (string, error) {
	m.mu.Lock()
	adapter := m.active
	m.mu.Unlock()
	if adapter == nil {
		return "", fmt.Errorf("tidak ada sesi browser aktif")
	}
	return adapter.CaptureScreenshot()
}

func (m *SessionManager) ActiveEngine() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == nil || m.target == nil {
		return ""
	}
	return m.target.Engine
}

func (m *SessionManager) StartScreencast(opts ScreencastOptions, onFrame func(jpegData []byte)) error {
	m.mu.Lock()
	adapter := m.active
	m.mu.Unlock()
	if adapter == nil {
		return fmt.Errorf("tidak ada sesi browser aktif")
	}
	return adapter.StartScreencast(opts, onFrame)
}

func (m *SessionManager) StopScreencast() error {
	m.mu.Lock()
	adapter := m.active
	m.mu.Unlock()
	if adapter == nil {
		return nil
	}
	return adapter.StopScreencast()
}

func (m *SessionManager) GetDOMDiff() (DOMPatch, error) {
	m.mu.Lock()
	adapter := m.active
	m.mu.Unlock()
	if adapter == nil {
		return DOMPatch{}, fmt.Errorf("tidak ada sesi browser aktif")
	}
	return adapter.GetDOMDiff()
}

func (m *SessionManager) ReplayInBrowser(req ReplayRequest) (ReplayResponse, error) {
	m.mu.Lock()
	adapter := m.active
	m.mu.Unlock()
	if adapter == nil {
		return ReplayResponse{}, fmt.Errorf("tidak ada sesi browser aktif")
	}
	return adapter.ReplayInBrowser(req)
}

func (m *SessionManager) StartElementPicker(onPicked func(state DOMElementState, err error)) error {
	m.mu.Lock()
	adapter := m.active
	m.mu.Unlock()
	if adapter == nil {
		return fmt.Errorf("tidak ada sesi browser aktif")
	}
	return adapter.StartElementPicker(onPicked)
}

func (m *SessionManager) CancelElementPicker() error {
	m.mu.Lock()
	adapter := m.active
	m.mu.Unlock()
	if adapter == nil {
		return nil
	}
	return adapter.CancelElementPicker()
}

func (m *SessionManager) SelectElementBySelector(selector string) (DOMElementState, error) {
	m.mu.Lock()
	adapter := m.active
	m.mu.Unlock()
	if adapter == nil {
		return DOMElementState{}, fmt.Errorf("tidak ada sesi browser aktif")
	}
	return adapter.SelectElementBySelector(selector)
}

func (m *SessionManager) UpdateElementAttribute(key, value string) (DOMElementState, error) {
	m.mu.Lock()
	adapter := m.active
	m.mu.Unlock()
	if adapter == nil {
		return DOMElementState{}, fmt.Errorf("tidak ada sesi browser aktif")
	}
	return adapter.UpdateElementAttribute(key, value)
}

func (m *SessionManager) RemoveElementAttribute(key string) (DOMElementState, error) {
	m.mu.Lock()
	adapter := m.active
	m.mu.Unlock()
	if adapter == nil {
		return DOMElementState{}, fmt.Errorf("tidak ada sesi browser aktif")
	}
	return adapter.RemoveElementAttribute(key)
}

func (m *SessionManager) UpdateElementText(text string) (DOMElementState, error) {
	m.mu.Lock()
	adapter := m.active
	m.mu.Unlock()
	if adapter == nil {
		return DOMElementState{}, fmt.Errorf("tidak ada sesi browser aktif")
	}
	return adapter.UpdateElementText(text)
}

func (m *SessionManager) UpdateElementHTML(html string) (DOMElementState, error) {
	m.mu.Lock()
	adapter := m.active
	m.mu.Unlock()
	if adapter == nil {
		return DOMElementState{}, fmt.Errorf("tidak ada sesi browser aktif")
	}
	return adapter.UpdateElementHTML(html)
}

func (m *SessionManager) ResetElement() (DOMElementState, error) {
	m.mu.Lock()
	adapter := m.active
	m.mu.Unlock()
	if adapter == nil {
		return DOMElementState{}, fmt.Errorf("tidak ada sesi browser aktif")
	}
	return adapter.ResetElement()
}
