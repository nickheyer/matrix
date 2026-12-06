package term

import (
	"bytes"
	"io"
	"sync"

	"github.com/nickheyer/matrix/style"
)

// MemoryTerminal is an in-memory Terminal backend used for deterministic headless testing and benchmarks.
type MemoryTerminal struct {
	mu        sync.Mutex
	w, h      int
	profile   style.ColorProfile
	caps      Capabilities
	inCh      chan []byte
	resizeCh  chan ResizeEvent
	outBuf    bytes.Buffer
	clipboard string
	title     string
	closed    bool
}

// NewMemoryTerminal creates a virtual terminal of size w x h.
func NewMemoryTerminal(w, h int) *MemoryTerminal {
	return &MemoryTerminal{
		w:       w,
		h:       h,
		profile: style.ProfileTrueColor,
		caps: Capabilities{
			ColorProfile:  style.ProfileTrueColor,
			SyncOutput:    true,
			KittyKeyboard: true,
			MouseSGR:      true,
			OSC52:         true,
			OSC8:          true,
		},
		inCh:     make(chan []byte, 256),
		resizeCh: make(chan ResizeEvent, 16),
	}
}

func (m *MemoryTerminal) EnterRaw() error { return nil }
func (m *MemoryTerminal) Restore() error  { return nil }

func (m *MemoryTerminal) Size() (int, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.w, m.h, nil
}

func (m *MemoryTerminal) SetSize(w, h int) {
	m.mu.Lock()
	m.w = w
	m.h = h
	m.mu.Unlock()
	select {
	case m.resizeCh <- ResizeEvent{Width: w, Height: h}:
	default:
	}
}

func (m *MemoryTerminal) PushInput(data []byte) {
	cp := make([]byte, len(data))
	copy(cp, data)
	m.inCh <- cp
}

func (m *MemoryTerminal) Read(p []byte) (int, error) {
	chunk, ok := <-m.inCh
	if !ok {
		return 0, io.EOF
	}
	n := copy(p, chunk)
	return n, nil
}

func (m *MemoryTerminal) Write(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.outBuf.Write(p)
}

func (m *MemoryTerminal) Output() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.outBuf.String()
}

func (m *MemoryTerminal) ResetOutput() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.outBuf.Reset()
}

func (m *MemoryTerminal) ResizeCh() <-chan ResizeEvent { return m.resizeCh }
func (m *MemoryTerminal) ColorProfile() style.ColorProfile {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.profile
}

// Capabilities returns the simulated terminal capability set.
func (m *MemoryTerminal) Capabilities() Capabilities {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.caps
}

// SetCapabilities updates the simulated terminal capabilities and color profile.
func (m *MemoryTerminal) SetCapabilities(caps Capabilities) {
	m.mu.Lock()
	m.caps = caps
	m.profile = caps.ColorProfile
	m.mu.Unlock()
}

// ApplyCapabilities satisfies the runtime capability-sync interface.
func (m *MemoryTerminal) ApplyCapabilities(caps Capabilities) {
	m.SetCapabilities(caps)
}

func (m *MemoryTerminal) SetTitle(title string) error {
	m.mu.Lock()
	m.title = title
	m.mu.Unlock()
	return nil
}

func (m *MemoryTerminal) Title() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.title
}

func (m *MemoryTerminal) CopyClipboard(text string) error {
	m.mu.Lock()
	m.clipboard = text
	m.mu.Unlock()
	return nil
}

func (m *MemoryTerminal) Clipboard() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.clipboard
}

func (m *MemoryTerminal) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.closed {
		m.closed = true
		close(m.inCh)
	}
	return nil
}
