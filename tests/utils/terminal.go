package utils

import (
	"bytes"
	"errors"
	"io"
	"sync"

	"github.com/nickheyer/matrix"
)

// Terminal is a thread-safe in-memory [matrix.Terminal] backend implementing
// [matrix.CapabilityProvider], [matrix.CapabilityApplier], [matrix.AltScreenController],
// and [matrix.ClipboardReader] for deterministic headless tests and benchmarks.
type Terminal struct {
	mu        sync.Mutex
	w, h      int
	profile   matrix.ColorProfile
	caps      matrix.Capabilities
	altScreen bool
	rawMode   bool
	inCh      chan []byte
	done      chan struct{}
	readMu    sync.Mutex
	pending   []byte
	resizeCh  chan matrix.ResizeEvent
	outBuf    bytes.Buffer
	respond   func(written []byte) []byte
	clipboard string
	title     string
	closed    bool
}

// NewTerminal creates a virtual in-memory [Terminal] of width w and height h in cells
// configured with modern TrueColor, synchronized output, SGR mouse, OSC 8, and OSC 52 capabilities.
func NewTerminal(w, h int) *Terminal {
	if w <= 0 {
		w = 80
	}
	if h <= 0 {
		h = 24
	}
	return &Terminal{
		w:         w,
		h:         h,
		profile:   matrix.ProfileTrueColor,
		altScreen: true,
		caps: matrix.Capabilities{
			ColorProfile:  matrix.ProfileTrueColor,
			SyncOutput:    true,
			KittyKeyboard: true,
			MouseSGR:      true,
			OSC52:         true,
			OSC8:          true,
		},
		inCh:     make(chan []byte, 256),
		done:     make(chan struct{}),
		resizeCh: make(chan matrix.ResizeEvent, 16),
	}
}

// EnterRaw records that the terminal entered raw mode.
func (m *Terminal) EnterRaw() error {
	m.mu.Lock()
	m.rawMode = true
	m.mu.Unlock()
	return nil
}

// Restore records that the terminal exited raw mode.
func (m *Terminal) Restore() error {
	m.mu.Lock()
	m.rawMode = false
	m.mu.Unlock()
	return nil
}

// RawMode reports whether the terminal is currently in raw mode.
func (m *Terminal) RawMode() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rawMode
}

// SetAltScreen toggles alternate screen mode tracking on the simulated terminal.
func (m *Terminal) SetAltScreen(enabled bool) {
	m.mu.Lock()
	m.altScreen = enabled
	m.mu.Unlock()
}

// AltScreen reports whether alternate screen mode is enabled.
func (m *Terminal) AltScreen() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.altScreen
}

// Size returns the current simulated terminal width and height in cells.
func (m *Terminal) Size() (int, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.w, m.h, nil
}

// SetSize updates the simulated terminal dimensions and enqueues the latest [matrix.ResizeEvent]
// without blocking (dropping unconsumed older resize notifications if the channel is full).
func (m *Terminal) SetSize(w, h int) {
	m.mu.Lock()
	m.w = w
	m.h = h
	m.mu.Unlock()
	ev := matrix.ResizeEvent{Width: w, Height: h}
	for {
		select {
		case m.resizeCh <- ev:
			return
		default:
		}
		select {
		case dropped := <-m.resizeCh:
			ev.Resumed = ev.Resumed || dropped.Resumed
		default:
		}
	}
}

// PushInput enqueues raw terminal input bytes for [Terminal.Read]; bytes pushed after [Terminal.Close] are ignored.
func (m *Terminal) PushInput(data []byte) {
	if len(data) == 0 {
		return
	}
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

// Read reads queued synthetic input bytes or returns [io.EOF] once closed and drained.
func (m *Terminal) Read(p []byte) (int, error) {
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

// Write appends emitted ANSI output bytes to the in-memory output buffer and queues whatever the
// responder registered with [Terminal.Respond] answers as input.
func (m *Terminal) Write(p []byte) (int, error) {
	m.mu.Lock()
	n, err := m.outBuf.Write(p)
	respond := m.respond
	m.mu.Unlock()
	if respond != nil {
		m.PushInput(respond(p))
	}
	return n, err
}

// Respond registers fn to see every chunk the application writes. The bytes fn returns are queued
// as input, the way a real terminal answers capability queries and graphics commands. fn runs on
// the goroutine that writes the frame.
func (m *Terminal) Respond(fn func(written []byte) []byte) {
	m.mu.Lock()
	m.respond = fn
	m.mu.Unlock()
}

// Output returns all ANSI bytes written since creation or the last [Terminal.ResetOutput].
func (m *Terminal) Output() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.outBuf.String()
}

// TakeOutput returns the ANSI bytes written since the last call and clears the output buffer, so
// each call yields exactly the frames flushed in between.
func (m *Terminal) TakeOutput() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.outBuf.String()
	m.outBuf.Reset()
	return out
}

// ResetOutput clears the accumulated in-memory ANSI output buffer.
func (m *Terminal) ResetOutput() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.outBuf.Reset()
}

// ResizeCh returns the channel receiving simulated [matrix.ResizeEvent] notifications.
func (m *Terminal) ResizeCh() <-chan matrix.ResizeEvent { return m.resizeCh }

// ColorProfile returns the configured [matrix.ColorProfile].
func (m *Terminal) ColorProfile() matrix.ColorProfile {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.profile
}

// Capabilities returns the simulated [matrix.Capabilities].
func (m *Terminal) Capabilities() matrix.Capabilities {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.caps
}

// SetCapabilities replaces the simulated terminal capabilities and color profile.
func (m *Terminal) SetCapabilities(caps matrix.Capabilities) {
	m.mu.Lock()
	m.caps = caps
	m.profile = caps.ColorProfile
	m.mu.Unlock()
}

// ApplyCapabilities satisfies [matrix.CapabilityApplier].
func (m *Terminal) ApplyCapabilities(caps matrix.Capabilities) {
	m.SetCapabilities(caps)
}

// SetTitle records the simulated window title.
func (m *Terminal) SetTitle(title string) error {
	m.mu.Lock()
	m.title = title
	m.mu.Unlock()
	return nil
}

// Title returns the most recently set window title.
func (m *Terminal) Title() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.title
}

// CopyClipboard stores text in the simulated clipboard.
func (m *Terminal) CopyClipboard(text string) error {
	m.mu.Lock()
	m.clipboard = text
	m.mu.Unlock()
	return nil
}

// Clipboard returns the current text stored in the simulated clipboard.
func (m *Terminal) Clipboard() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.clipboard
}

// ReadClipboard implements [matrix.ClipboardReader], returning the simulated clipboard contents.
func (m *Terminal) ReadClipboard() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.clipboard == "" {
		return "", errors.New("utils: clipboard empty")
	}
	return m.clipboard, nil
}

// Close ends the simulated input stream so blocked or subsequent [Terminal.Read] calls return [io.EOF].
func (m *Terminal) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.closed {
		m.closed = true
		close(m.done)
	}
	return nil
}
