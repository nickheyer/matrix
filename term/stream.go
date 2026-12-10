package term

import (
	"io"
	"net"
	"sync"

	"github.com/nickheyer/matrix/style"
)

// ModeTracker tracks live terminal application mode state (raw, alt-screen, mouse,
// Kitty keyboard, DEC Mode 2031) and constructs idempotent enter/restore/sync sequences.
type ModeTracker struct {
	Raw                bool
	AltScreen          bool
	AltScreenEntered   bool
	MouseEnabled       bool
	KittyPushed        bool
	SchemeNotifyPushed bool
}

// BeginEnter transitions the tracker into raw mode and returns the ANSI mode-enable sequence.
func (m *ModeTracker) BeginEnter(caps Capabilities) string {
	m.Raw = true
	m.AltScreenEntered = m.AltScreen
	m.MouseEnabled = caps.MouseSGR && m.AltScreen
	m.KittyPushed = caps.KittyKeyboard
	m.SchemeNotifyPushed = caps.ColorSchemeNotify

	var seq string
	if m.AltScreenEntered {
		seq += SeqEnterAltScreen
	}
	seq += SeqHideCursor + SeqEnableBracketPaste + SeqEnableFocus
	if m.MouseEnabled {
		seq += SeqEnableMouse
	}
	if m.KittyPushed {
		seq += SeqPushKittyKeyboard
	}
	if m.SchemeNotifyPushed {
		seq += SeqEnableColorSchemeNotify
	}
	return seq
}

// RollbackEnter clears raw mode flags when writing the enter sequence failed.
func (m *ModeTracker) RollbackEnter() {
	m.Raw = false
	m.AltScreenEntered = false
	m.MouseEnabled = false
	m.KittyPushed = false
	m.SchemeNotifyPushed = false
}

// EndRestore transitions out of raw mode and returns the restore escape sequence.
func (m *ModeTracker) EndRestore(syncHold bool) string {
	if !m.Raw {
		return ""
	}
	m.Raw = false
	var seq string
	if syncHold {
		seq += SeqEndSyncOutput
	}
	if m.SchemeNotifyPushed {
		seq += SeqDisableColorSchemeNotify
		m.SchemeNotifyPushed = false
	}
	if m.KittyPushed {
		seq += SeqPopKittyKeyboard
		m.KittyPushed = false
	}
	seq += SeqDisableFocus + SeqDisableBracketPaste
	if m.MouseEnabled {
		seq += SeqDisableMouse
		m.MouseEnabled = false
	}
	seq += SeqResetSGR + SeqShowCursor
	if m.AltScreenEntered {
		seq += SeqExitAltScreen
		m.AltScreenEntered = false
	}
	return seq
}

// SyncCapabilities returns escape sequences needed to bring an already-raw session into
// alignment with updated capabilities.
func (m *ModeTracker) SyncCapabilities(caps Capabilities) string {
	if !m.Raw {
		return ""
	}
	var seq string
	if caps.KittyKeyboard && !m.KittyPushed {
		seq += SeqPushKittyKeyboard
		m.KittyPushed = true
	} else if !caps.KittyKeyboard && m.KittyPushed {
		seq += SeqPopKittyKeyboard
		m.KittyPushed = false
	}
	if caps.ColorSchemeNotify && !m.SchemeNotifyPushed {
		seq += SeqEnableColorSchemeNotify
		m.SchemeNotifyPushed = true
	} else if !caps.ColorSchemeNotify && m.SchemeNotifyPushed {
		seq += SeqDisableColorSchemeNotify
		m.SchemeNotifyPushed = false
	}
	return seq
}

// ClampTerminalSize clamps remote/virtual terminal dimensions to safe cell bounds (1..1024 x 1..512).
func ClampTerminalSize(w, h int) (int, int) {
	if w <= 0 {
		w = 80
	} else if w > 1024 {
		w = 1024
	}
	if h <= 0 {
		h = 24
	} else if h > 512 {
		h = 512
	}
	return w, h
}

// StreamTerminal implements [Terminal], [CapabilityProvider], [CapabilityApplier], and
// [AltScreenController] over a byte output callback and feedable input stream.
// Network transports (such as SSH channels and WebSocket connections) build on it cleanly.
type StreamTerminal struct {
	mu      sync.Mutex
	writeMu sync.Mutex
	readMu  sync.Mutex

	writeFn func([]byte) error
	closeFn func() error
	modes   ModeTracker
	caps    Capabilities
	w, h    int
	closed  bool

	inCh     chan []byte
	doneCh   chan struct{}
	readRem  []byte
	resizeCh chan ResizeEvent
}

// NewStreamTerminal constructs a [StreamTerminal] initialized with size (w, h), caps, and
// write/close hooks. writeFn must be safe to call while StreamTerminal holds writeMu.
func NewStreamTerminal(w, h int, caps Capabilities, writeFn func([]byte) error, closeFn func() error) *StreamTerminal {
	cw, ch := ClampTerminalSize(w, h)
	return &StreamTerminal{
		writeFn:  writeFn,
		closeFn:  closeFn,
		caps:     caps,
		w:        cw,
		h:        ch,
		modes:    ModeTracker{AltScreen: true},
		inCh:     make(chan []byte, 256),
		doneCh:   make(chan struct{}),
		resizeCh: make(chan ResizeEvent, 8),
	}
}

// SetAltScreen toggles whether EnterRaw and Restore use the alternate screen buffer.
func (t *StreamTerminal) SetAltScreen(enabled bool) {
	t.mu.Lock()
	t.modes.AltScreen = enabled
	t.mu.Unlock()
}

// Capabilities returns a snapshot of the terminal's active [Capabilities].
func (t *StreamTerminal) Capabilities() Capabilities {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.caps
}

// ApplyCapabilities updates active capabilities and syncs mode toggles if currently raw.
func (t *StreamTerminal) ApplyCapabilities(caps Capabilities) {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()

	t.mu.Lock()
	if caps.CellWidthPx == 0 && t.caps.CellWidthPx > 0 {
		caps.CellWidthPx = t.caps.CellWidthPx
	}
	if caps.CellHeightPx == 0 && t.caps.CellHeightPx > 0 {
		caps.CellHeightPx = t.caps.CellHeightPx
	}
	if caps.TerminalName == "" && t.caps.TerminalName != "" {
		caps.TerminalName = t.caps.TerminalName
	}
	t.caps = caps
	if t.closed || !t.modes.Raw {
		t.mu.Unlock()
		return
	}
	seq := t.modes.SyncCapabilities(caps)
	fn := t.writeFn
	t.mu.Unlock()

	if seq != "" && fn != nil {
		_ = fn([]byte(seq))
	}
}

// SetSize clamps (w, h) to safe bounds, updates stored dimensions, and emits a ResizeEvent.
func (t *StreamTerminal) SetSize(w, h int) {
	cw, ch := ClampTerminalSize(w, h)
	t.mu.Lock()
	t.w = cw
	t.h = ch
	closed := t.closed
	t.mu.Unlock()
	if !closed {
		sendLatestResize(t.resizeCh, ResizeEvent{Width: cw, Height: ch})
	}
}

// FeedInput queues raw client input bytes for [StreamTerminal.Read].
func (t *StreamTerminal) FeedInput(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	select {
	case <-t.doneCh:
		return false
	default:
	}
	select {
	case t.inCh <- cp:
		return true
	case <-t.doneCh:
		return false
	}
}

// EnterRaw configures the remote stream terminal for raw full-screen or inline TUI rendering.
func (t *StreamTerminal) EnterRaw() error {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()

	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return net.ErrClosed
	}
	if t.modes.Raw {
		t.mu.Unlock()
		return nil
	}
	seq := t.modes.BeginEnter(t.caps)
	fn := t.writeFn
	t.mu.Unlock()

	if fn != nil {
		if err := fn([]byte(seq)); err != nil {
			t.mu.Lock()
			t.modes.RollbackEnter()
			t.mu.Unlock()
			return err
		}
	}
	return nil
}

// Restore exits raw application modes and restores cursor visibility and normal screen state.
func (t *StreamTerminal) Restore() error {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()

	t.mu.Lock()
	if t.closed || !t.modes.Raw {
		t.mu.Unlock()
		return nil
	}
	seq := t.modes.EndRestore(t.caps.SyncHold)
	fn := t.writeFn
	t.mu.Unlock()

	if seq == "" || fn == nil {
		return nil
	}
	return fn([]byte(seq))
}

// Write forwards encoded ANSI bytes to the underlying stream transport.
func (t *StreamTerminal) Write(p []byte) (int, error) {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()

	t.mu.Lock()
	closed := t.closed
	fn := t.writeFn
	t.mu.Unlock()

	if closed {
		return 0, net.ErrClosed
	}
	if fn != nil {
		if err := fn(p); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// Read delivers queued input bytes or [io.EOF] once closed and drained.
func (t *StreamTerminal) Read(p []byte) (int, error) {
	if len(p) == 0 {
		t.readMu.Lock()
		hasBuffered := len(t.readRem) > 0 || len(t.inCh) > 0
		t.readMu.Unlock()
		if hasBuffered {
			return 0, nil
		}
		select {
		case <-t.doneCh:
			return 0, io.EOF
		default:
			return 0, nil
		}
	}

	t.readMu.Lock()
	defer t.readMu.Unlock()

	if len(t.readRem) > 0 {
		n := copy(p, t.readRem)
		t.readRem = t.readRem[n:]
		return n, nil
	}

	select {
	case chunk := <-t.inCh:
		return t.consumeChunk(p, chunk), nil
	default:
	}

	select {
	case chunk := <-t.inCh:
		return t.consumeChunk(p, chunk), nil
	case <-t.doneCh:
		select {
		case chunk := <-t.inCh:
			return t.consumeChunk(p, chunk), nil
		default:
			return 0, io.EOF
		}
	}
}

func (t *StreamTerminal) consumeChunk(p, chunk []byte) int {
	n := copy(p, chunk)
	if n < len(chunk) {
		t.readRem = chunk[n:]
	}
	return n
}

// Size returns the terminal width and height in cells.
func (t *StreamTerminal) Size() (int, int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.w, t.h, nil
}

// ResizeCh returns the channel notified of terminal size changes.
func (t *StreamTerminal) ResizeCh() <-chan ResizeEvent { return t.resizeCh }

// ColorProfile returns the active [style.ColorProfile].
func (t *StreamTerminal) ColorProfile() style.ColorProfile {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.caps.ColorProfile
}

// SetTitle updates the remote window title via OSC 2.
func (t *StreamTerminal) SetTitle(title string) error {
	_, err := t.Write([]byte(FormatWindowTitle(title)))
	return err
}

// CopyClipboard sends text to the client clipboard via OSC 52 when supported.
func (t *StreamTerminal) CopyClipboard(text string) error {
	t.mu.Lock()
	osc52 := t.caps.OSC52
	t.mu.Unlock()
	if !osc52 {
		return nil
	}
	_, err := t.Write([]byte(FormatOSC52Clipboard(text)))
	return err
}

// Close restores raw modes, closes the input stream, and invokes closeFn if provided.
func (t *StreamTerminal) Close() error {
	_ = t.Restore()

	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	t.closed = true
	close(t.doneCh)
	fn := t.closeFn
	t.mu.Unlock()

	if fn != nil {
		return fn()
	}
	return nil
}
