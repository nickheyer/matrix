package term

import (
	"bytes"
	"errors"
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
	done      chan struct{} // Closed by Close; inCh itself is never closed
	readMu    sync.Mutex
	pending   []byte // Rest of the chunk the last Read could not fit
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
		done:     make(chan struct{}),
		resizeCh: make(chan ResizeEvent, 16),
	}
}

// EnterRaw is a no-op for the in-memory terminal.
func (m *MemoryTerminal) EnterRaw() error { return nil }

// Restore is a no-op for the in-memory terminal.
func (m *MemoryTerminal) Restore() error { return nil }

// Size returns the configured virtual terminal width and height in cells.
func (m *MemoryTerminal) Size() (int, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.w, m.h, nil
}

// SetSize updates the simulated terminal dimensions and enqueues a [ResizeEvent]. When resize
// events are not consumed as fast as they arrive, the oldest are dropped, never the newest.
func (m *MemoryTerminal) SetSize(w, h int) {
	m.mu.Lock()
	m.w = w
	m.h = h
	m.mu.Unlock()
	sendLatestResize(m.resizeCh, ResizeEvent{Width: w, Height: h})
}

// PushInput enqueues raw terminal input bytes to be read by [MemoryTerminal.Read]. Input pushed
// after Close is discarded.
func (m *MemoryTerminal) PushInput(data []byte) {
	cp := make([]byte, len(data))
	copy(cp, data)
	select {
	case <-m.done:
		return
	default:
	}
	select {
	case m.inCh <- cp:
	case <-m.done:
	}
}

// Read reads queued synthetic input bytes or returns io.EOF after Close. Like a TTY read, a
// chunk larger than p is returned over several reads; input queued before Close is still
// delivered before io.EOF.
func (m *MemoryTerminal) Read(p []byte) (int, error) {
	m.readMu.Lock()
	defer m.readMu.Unlock()
	if len(m.pending) == 0 {
		select {
		case m.pending = <-m.inCh:
		case <-m.done:
			select {
			case m.pending = <-m.inCh:
			default:
				return 0, io.EOF
			}
		}
	}
	n := copy(p, m.pending)
	m.pending = m.pending[n:]
	return n, nil
}

// Write records emitted ANSI bytes into the in-memory output buffer.
func (m *MemoryTerminal) Write(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.outBuf.Write(p)
}

// Output returns all ANSI bytes written since creation or the last [MemoryTerminal.ResetOutput].
func (m *MemoryTerminal) Output() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.outBuf.String()
}

// ResetOutput clears the accumulated in-memory ANSI output buffer.
func (m *MemoryTerminal) ResetOutput() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.outBuf.Reset()
}

// ResizeCh returns the channel receiving simulated [ResizeEvent] notifications.
func (m *MemoryTerminal) ResizeCh() <-chan ResizeEvent { return m.resizeCh }

// ColorProfile returns the configured [style.ColorProfile].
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

// SetTitle records the simulated window title.
func (m *MemoryTerminal) SetTitle(title string) error {
	m.mu.Lock()
	m.title = title
	m.mu.Unlock()
	return nil
}

// Title returns the most recently set window title.
func (m *MemoryTerminal) Title() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.title
}

// CopyClipboard stores text in the simulated terminal clipboard.
func (m *MemoryTerminal) CopyClipboard(text string) error {
	m.mu.Lock()
	m.clipboard = text
	m.mu.Unlock()
	return nil
}

// Clipboard returns the current text stored in the simulated clipboard.
func (m *MemoryTerminal) Clipboard() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.clipboard
}

// ReadClipboard implements ClipboardReader, returning the simulated clipboard text.
func (m *MemoryTerminal) ReadClipboard() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.clipboard == "" {
		return "", errors.New("clipboard empty")
	}
	return m.clipboard, nil
}

// Close ends the simulated input stream (pending reads return io.EOF once queued input is
// drained) and marks the terminal closed.
func (m *MemoryTerminal) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.closed {
		m.closed = true
		close(m.done)
	}
	return nil
}
