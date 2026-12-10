package web

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

const (
	defaultCols         = 80
	defaultRows         = 24
	maxCols             = 1024
	maxRows             = 512
	maxCellPx           = 256
	defaultWriteTimeout = 5 * time.Second
	defaultInputBuffer  = 256
	defaultResizeBuffer = 16
	defaultReadLimit    = 64 * 1024
	maxInputChunk       = 32 * 1024
	closeGracePeriod    = 200 * time.Millisecond
)

var (
	_ term.Terminal            = (*WebTerminal)(nil)
	_ term.CapabilityProvider  = (*WebTerminal)(nil)
	_ term.CapabilityApplier   = (*WebTerminal)(nil)
	_ term.AltScreenController = (*WebTerminal)(nil)
	_ term.ClipboardReader     = (*WebTerminal)(nil)
)

// DefaultCapabilities returns the default capability set advertised for xterm.js clients.
func DefaultCapabilities() term.Capabilities {
	return term.Capabilities{
		ColorProfile:      style.ProfileTrueColor,
		SyncOutput:        true,
		MouseSGR:          true,
		OSC8:              true,
		OSC52:             true,
		ColorSchemeNotify: true,
		TerminalName:      "xterm.js",
	}
}

// WebTerminalConfig configures a [WebTerminal] wrapping a WebSocket connection.
type WebTerminalConfig struct {
	// Cols specifies the initial terminal width in cells (defaults to 80 when <= 0).
	Cols int
	// Rows specifies the initial terminal height in cells (defaults to 24 when <= 0).
	Rows int
	// Capabilities overrides [DefaultCapabilities] when non-nil.
	Capabilities *term.Capabilities
	// WriteTimeout bounds individual WebSocket frame writes (defaults to 5s when <= 0).
	WriteTimeout time.Duration
	// InputBuffer sets the bounded input channel capacity (defaults to 256 when <= 0).
	InputBuffer int
	// ReadLimit sets the maximum size in bytes of an incoming control (text) message
	// (defaults to 64 KiB when <= 0); a larger one closes the connection. Binary messages
	// carry the terminal input byte stream and are passed on in pieces of at most
	// min(ReadLimit, 32 KiB) bytes as they arrive, so input of any size (a large paste)
	// is delivered without being buffered whole.
	ReadLimit int64
}

// WebTerminal implements [term.Terminal] and Matrix capability/clipboard/alt-screen
// extension interfaces over a WebSocket connection connected to xterm.js.
type WebTerminal struct {
	conn         *websocket.Conn
	ctx          context.Context
	cancel       context.CancelFunc
	writeTimeout time.Duration
	readLimit    int64

	inCh     chan []byte
	resizeCh chan term.ResizeEvent
	doneCh   chan struct{}

	closeInputOnce sync.Once
	closeOnce      sync.Once
	peerClosed     atomic.Bool
	readWG         sync.WaitGroup

	readMu  sync.Mutex // input side only: never held together with writeMu or mu
	readRem []byte

	// Lock order: writeMu, then mu. writeMu is held across WebSocket writes - putting
	// messages on the wire in the order of the state changes they report is its purpose - and
	// is taken with a deadline (lockWrite). mu guards the fields below and is never held
	// across I/O.
	writeMu chan struct{}

	mu        sync.Mutex
	w, h      int
	caps      term.Capabilities
	altScreen bool
	raw       bool
	// What EnterRaw switched on, so that Restore undoes exactly that whatever the settings
	// and capabilities say by then.
	altEntered         bool
	mouseEnabled       bool
	kittyPushed        bool
	schemeNotifyPushed bool
	clipboard          string
	hasClipboard       bool
	title              string
	closing            bool
	closed             bool
	exitSent           bool
}

// NewWebTerminal creates a [WebTerminal] backed by conn and starts its background
// WebSocket read loop for incoming binary input and JSON control frames.
func NewWebTerminal(conn *websocket.Conn, cfg ...WebTerminalConfig) (*WebTerminal, error) {
	if conn == nil {
		return nil, errors.New("web: websocket connection must not be nil")
	}
	var c WebTerminalConfig
	if len(cfg) > 0 {
		c = cfg[0]
	}
	if c.Cols <= 0 {
		c.Cols = defaultCols
	} else if c.Cols > maxCols {
		c.Cols = maxCols
	}
	if c.Rows <= 0 {
		c.Rows = defaultRows
	} else if c.Rows > maxRows {
		c.Rows = maxRows
	}
	if c.WriteTimeout <= 0 {
		c.WriteTimeout = defaultWriteTimeout
	}
	if c.InputBuffer <= 0 {
		c.InputBuffer = defaultInputBuffer
	}
	if c.ReadLimit <= 0 {
		c.ReadLimit = defaultReadLimit
	}

	caps := DefaultCapabilities()
	if c.Capabilities != nil {
		caps = *c.Capabilities
	}

	// The library's limit is per message and would refuse a large binary message (a paste)
	// outright. Binary input is streamed instead, and control messages are limited by
	// readLoop itself.
	conn.SetReadLimit(-1)

	ctx, cancel := context.WithCancel(context.Background())
	wt := &WebTerminal{
		conn:         conn,
		ctx:          ctx,
		cancel:       cancel,
		writeTimeout: c.WriteTimeout,
		readLimit:    c.ReadLimit,
		inCh:         make(chan []byte, c.InputBuffer),
		resizeCh:     make(chan term.ResizeEvent, defaultResizeBuffer),
		doneCh:       make(chan struct{}),
		writeMu:      make(chan struct{}, 1),
		w:            c.Cols,
		h:            c.Rows,
		caps:         caps,
		altScreen:    true,
	}

	wt.readWG.Add(1)
	go wt.readLoop()
	return wt, nil
}

func (t *WebTerminal) readLoop() {
	defer t.readWG.Done()
	defer t.markInputClosed()

	chunk := make([]byte, min(t.readLimit, maxInputChunk))
	for {
		msgType, r, err := t.conn.Reader(t.ctx)
		if err != nil {
			t.peerClosed.Store(true)
			return
		}
		switch msgType {
		case websocket.MessageBinary:
			// Binary messages carry the input byte stream, so how the client frames it
			// does not matter: pass it on piece by piece as it arrives. pushInput blocks
			// while the input buffer is full, which back-pressures the client.
			for {
				n, err := r.Read(chunk)
				if n > 0 && !t.pushInput(chunk[:n]) {
					return
				}
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.peerClosed.Store(true)
					return
				}
			}
		case websocket.MessageText:
			data, err := io.ReadAll(io.LimitReader(r, t.readLimit+1))
			if err != nil {
				t.peerClosed.Store(true)
				return
			}
			if int64(len(data)) > t.readLimit {
				// A control message is decoded whole, so it has to stay small.
				t.peerClosed.Store(true)
				_ = t.conn.CloseNow()
				return
			}
			t.handleControl(data)
		}
	}
}

func (t *WebTerminal) markInputClosed() {
	t.closeInputOnce.Do(func() {
		close(t.doneCh)
	})
}

func (t *WebTerminal) pushInput(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	select {
	case <-t.doneCh:
		return false
	case t.inCh <- cp:
		return true
	}
}

func (t *WebTerminal) emitResize(ev term.ResizeEvent) {
	select {
	case t.resizeCh <- ev:
	default:
		select {
		case <-t.resizeCh:
		default:
		}
		select {
		case t.resizeCh <- ev:
		default:
		}
	}
}

func (t *WebTerminal) handleControl(data []byte) {
	msg, err := decodeControl(data)
	if err != nil {
		return
	}
	switch msg.Type {
	case MsgResize:
		if msg.Cols <= 0 || msg.Rows <= 0 || msg.Cols > maxCols || msg.Rows > maxRows {
			return
		}
		cw := clampCellDimension(msg.CellWidth)
		ch := clampCellDimension(msg.CellHeight)
		t.mu.Lock()
		t.w = msg.Cols
		t.h = msg.Rows
		if cw > 0 {
			t.caps.CellWidthPx = cw
		}
		if ch > 0 {
			t.caps.CellHeightPx = ch
		}
		t.mu.Unlock()
		t.emitResize(term.ResizeEvent{Width: msg.Cols, Height: msg.Rows})

	case MsgTheme:
		if msg.Dark == nil {
			return
		}
		dark := *msg.Dark
		t.mu.Lock()
		t.caps.HasBackground = true
		t.caps.BackgroundIsDark = dark
		t.mu.Unlock()
		if dark {
			t.pushInput([]byte("\x1b[?997;1n"))
		} else {
			t.pushInput([]byte("\x1b[?997;2n"))
		}

	case MsgClipboard:
		t.mu.Lock()
		t.clipboard = msg.Text
		t.hasClipboard = true
		t.mu.Unlock()

	case MsgPing:
		_ = t.SendPong()

	case MsgExit:
		t.markInputClosed()
	}
}

func clampCellDimension(v int) int {
	if v <= 0 {
		return 0
	}
	if v > maxCellPx {
		return maxCellPx
	}
	return v
}

// lockWrite takes writeMu, giving up when ctx ends first.
func (t *WebTerminal) lockWrite(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case t.writeMu <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t *WebTerminal) unlockWrite() { <-t.writeMu }

// writeContext bounds one message: the wait for writeMu and the write itself.
func (t *WebTerminal) writeContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(t.ctx, t.writeTimeout)
}

func (t *WebTerminal) isClosing() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.closing || t.closed
}

// send puts one message on the wire unless the terminal is closing. Whether it may go out is
// decided under writeMu, at the moment it would, so nothing follows the goodbye of Close;
// record, when non-nil, runs under mu at that moment too.
func (t *WebTerminal) send(typ websocket.MessageType, payload []byte, record func()) error {
	if t.isClosing() {
		return net.ErrClosed
	}
	ctx, cancel := t.writeContext()
	defer cancel()
	if err := t.lockWrite(ctx); err != nil {
		if t.isClosing() {
			return net.ErrClosed
		}
		return err
	}
	defer t.unlockWrite()

	t.mu.Lock()
	if t.closing || t.closed {
		t.mu.Unlock()
		return net.ErrClosed
	}
	if record != nil {
		record()
	}
	t.mu.Unlock()
	return t.conn.Write(ctx, typ, payload)
}

func (t *WebTerminal) sendControl(msg ControlMessage, record func()) error {
	data, err := encodeControl(msg)
	if err != nil {
		return err
	}
	return t.send(websocket.MessageText, data, record)
}

// EnterRaw transitions the browser terminal into application mode by emitting
// alternate-screen, hidden cursor, bracketed paste, focus, mouse, and optional
// Kitty/Mode 2031 enable sequences.
func (t *WebTerminal) EnterRaw() error {
	t.mu.Lock()
	closing, raw := t.closing || t.closed, t.raw
	t.mu.Unlock()
	if closing {
		return net.ErrClosed
	}
	if raw {
		return nil
	}

	ctx, cancel := t.writeContext()
	defer cancel()
	if err := t.lockWrite(ctx); err != nil {
		if t.isClosing() {
			return net.ErrClosed
		}
		return err
	}
	defer t.unlockWrite()

	t.mu.Lock()
	if t.closing || t.closed {
		t.mu.Unlock()
		return net.ErrClosed
	}
	if t.raw {
		t.mu.Unlock()
		return nil
	}
	t.raw = true
	t.altEntered = t.altScreen
	// Mouse reporting belongs to the alternate screen: an inline program cannot map reports
	// to its block and would only take text selection away from the terminal.
	t.mouseEnabled = t.caps.MouseSGR && t.altScreen
	t.kittyPushed = t.caps.KittyKeyboard
	t.schemeNotifyPushed = t.caps.ColorSchemeNotify

	var seq string
	if t.altEntered {
		seq += term.SeqEnterAltScreen
	}
	seq += term.SeqHideCursor + term.SeqEnableBracketPaste + term.SeqEnableFocus
	if t.mouseEnabled {
		seq += term.SeqEnableMouse
	}
	if t.kittyPushed {
		seq += term.SeqPushKittyKeyboard
	}
	if t.schemeNotifyPushed {
		seq += term.SeqEnableColorSchemeNotify
	}
	t.mu.Unlock()

	if err := t.conn.Write(ctx, websocket.MessageBinary, []byte(seq)); err != nil {
		t.mu.Lock()
		t.raw = false
		t.altEntered = false
		t.mouseEnabled = false
		t.kittyPushed = false
		t.schemeNotifyPushed = false
		t.mu.Unlock()
		return err
	}
	return nil
}

// Restore exits raw application modes and restores cursor visibility and normal
// screen buffer state on the browser terminal.
func (t *WebTerminal) Restore() error {
	t.mu.Lock()
	idle := t.closed || !t.raw
	t.mu.Unlock()
	if idle {
		return nil
	}

	ctx, cancel := t.writeContext()
	defer cancel()
	if err := t.lockWrite(ctx); err != nil {
		if t.isClosing() {
			return nil // Close restores the modes
		}
		return err
	}
	defer t.unlockWrite()
	return t.restoreLocked(ctx)
}

// restoreLocked undoes what EnterRaw switched on. The caller holds writeMu.
func (t *WebTerminal) restoreLocked(ctx context.Context) error {
	t.mu.Lock()
	if t.closed || !t.raw {
		t.mu.Unlock()
		return nil
	}
	t.raw = false

	var seq string
	if t.schemeNotifyPushed {
		seq += term.SeqDisableColorSchemeNotify
	}
	if t.kittyPushed {
		seq += term.SeqPopKittyKeyboard
	}
	seq += term.SeqDisableFocus + term.SeqDisableBracketPaste
	if t.mouseEnabled {
		seq += term.SeqDisableMouse
	}
	seq += term.SeqResetSGR + term.SeqShowCursor
	if t.altEntered {
		seq += term.SeqExitAltScreen
	}
	t.altEntered = false
	t.mouseEnabled = false
	t.kittyPushed = false
	t.schemeNotifyPushed = false
	peerGone := t.peerClosed.Load()
	t.mu.Unlock()

	if peerGone {
		return nil
	}
	return t.conn.Write(ctx, websocket.MessageBinary, []byte(seq))
}

// SetAltScreen toggles whether [WebTerminal.EnterRaw] and [WebTerminal.Restore]
// switch the alternate screen buffer.
func (t *WebTerminal) SetAltScreen(enabled bool) {
	t.mu.Lock()
	t.altScreen = enabled
	t.mu.Unlock()
}

// Size returns the current terminal width and height in character cells.
func (t *WebTerminal) Size() (width, height int, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.w, t.h, nil
}

// ResizeCh returns the channel receiving viewport resize events from browser
// JSON resize control frames.
func (t *WebTerminal) ResizeCh() <-chan term.ResizeEvent {
	return t.resizeCh
}

// ColorProfile returns the configured terminal [style.ColorProfile].
func (t *WebTerminal) ColorProfile() style.ColorProfile {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.caps.ColorProfile
}

// Capabilities returns a snapshot of the terminal's active [term.Capabilities].
func (t *WebTerminal) Capabilities() term.Capabilities {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.caps
}

// ApplyCapabilities updates active terminal capabilities and synchronizes dynamic
// input mode sequences when already in raw mode.
func (t *WebTerminal) ApplyCapabilities(caps term.Capabilities) {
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
	live := t.raw && !t.closing && !t.closed && !t.peerClosed.Load()
	t.mu.Unlock()
	if !live {
		return // EnterRaw reads the capabilities when it switches the modes on
	}

	ctx, cancel := t.writeContext()
	defer cancel()
	if t.lockWrite(ctx) != nil {
		return
	}
	defer t.unlockWrite()

	// The modes follow the capabilities as they are now, which a later call may have
	// changed again in the meantime.
	t.mu.Lock()
	if !t.raw || t.closing || t.closed || t.peerClosed.Load() {
		t.mu.Unlock()
		return
	}
	var seq string
	if t.caps.KittyKeyboard && !t.kittyPushed {
		seq += term.SeqPushKittyKeyboard
		t.kittyPushed = true
	} else if !t.caps.KittyKeyboard && t.kittyPushed {
		seq += term.SeqPopKittyKeyboard
		t.kittyPushed = false
	}
	if t.caps.ColorSchemeNotify && !t.schemeNotifyPushed {
		seq += term.SeqEnableColorSchemeNotify
		t.schemeNotifyPushed = true
	} else if !t.caps.ColorSchemeNotify && t.schemeNotifyPushed {
		seq += term.SeqDisableColorSchemeNotify
		t.schemeNotifyPushed = false
	}
	t.mu.Unlock()

	if seq != "" {
		_ = t.conn.Write(ctx, websocket.MessageBinary, []byte(seq))
	}
}

// Read reads incoming raw terminal input bytes (and injected Mode 2031 theme
// sequences) or returns [io.EOF] once the terminal is closed.
func (t *WebTerminal) Read(p []byte) (int, error) {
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
		if n < len(t.readRem) {
			t.readRem = t.readRem[n:]
		} else {
			t.readRem = nil
		}
		return n, nil
	}

	select {
	case chunk := <-t.inCh:
		return t.consumeChunkLocked(p, chunk), nil
	default:
	}

	select {
	case chunk := <-t.inCh:
		return t.consumeChunkLocked(p, chunk), nil
	case <-t.doneCh:
		select {
		case chunk := <-t.inCh:
			return t.consumeChunkLocked(p, chunk), nil
		default:
			return 0, io.EOF
		}
	}
}

func (t *WebTerminal) consumeChunkLocked(p, chunk []byte) int {
	n := copy(p, chunk)
	if n < len(chunk) {
		rem := make([]byte, len(chunk)-n)
		copy(rem, chunk[n:])
		t.readRem = rem
	}
	return n
}

// Write transmits raw ANSI/UTF-8 terminal output bytes as a binary WebSocket frame.
func (t *WebTerminal) Write(p []byte) (int, error) {
	if len(p) == 0 {
		if t.isClosing() {
			return 0, net.ErrClosed
		}
		return 0, nil
	}
	if err := t.send(websocket.MessageBinary, p, nil); err != nil {
		return 0, err
	}
	return len(p), nil
}

// SetTitle sends a JSON title control frame to update the browser document title.
func (t *WebTerminal) SetTitle(title string) error {
	return t.sendControl(ControlMessage{Type: MsgTitle, Title: title}, func() {
		t.title = title
	})
}

// Title returns the most recently set terminal window title.
func (t *WebTerminal) Title() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.title
}

// CopyClipboard stores text locally and sends a JSON clipboard control frame to
// write text to the browser clipboard.
func (t *WebTerminal) CopyClipboard(text string) error {
	return t.sendControl(ControlMessage{Type: MsgClipboard, Text: text}, func() {
		t.clipboard = text
		t.hasClipboard = true
	})
}

// ReadClipboard returns the most recent clipboard text received from the browser
// or written via [WebTerminal.CopyClipboard].
func (t *WebTerminal) ReadClipboard() (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.hasClipboard {
		return "", errors.New("web: clipboard empty")
	}
	return t.clipboard, nil
}

// SendPing transmits a JSON ping control frame to the client.
func (t *WebTerminal) SendPing() error {
	return t.sendControl(ControlMessage{Type: MsgPing}, nil)
}

// SendPong transmits a JSON pong control frame in response to a client ping.
func (t *WebTerminal) SendPong() error {
	return t.sendControl(ControlMessage{Type: MsgPong}, nil)
}

// SendExit transmits a JSON exit control frame to notify the browser that the
// Matrix session has ended. Subsequent calls are no-ops.
func (t *WebTerminal) SendExit(code int, reason string) error {
	if !t.exitPending() {
		return nil
	}
	ctx, cancel := t.writeContext()
	defer cancel()
	if err := t.lockWrite(ctx); err != nil {
		if !t.exitPending() {
			return nil
		}
		return err
	}
	defer t.unlockWrite()
	return t.sendExitLocked(ctx, code, reason)
}

func (t *WebTerminal) exitPending() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.closed && !t.exitSent && !t.peerClosed.Load()
}

// sendExitLocked sends the exit frame unless one went out already. The caller holds writeMu.
func (t *WebTerminal) sendExitLocked(ctx context.Context, code int, reason string) error {
	t.mu.Lock()
	if t.closed || t.exitSent || t.peerClosed.Load() {
		t.mu.Unlock()
		return nil
	}
	t.exitSent = true
	t.mu.Unlock()
	data, err := encodeControl(ControlMessage{Type: MsgExit, Code: code, Reason: reason})
	if err != nil {
		return err
	}
	return t.conn.Write(ctx, websocket.MessageText, data)
}

// abort drops the connection at once, without restoring modes or a closing handshake. It is
// used when a server's shutdown deadline has passed; the session then sees its input end and
// winds down through Close as usual.
func (t *WebTerminal) abort() {
	t.peerClosed.Store(true)
	t.cancel()
	// CloseNow waits for a closing handshake already in progress (Close) to finish, so it
	// must not hold up the caller.
	go func() { _ = t.conn.CloseNow() }()
}

// sayGoodbye restores the modes and sends the exit frame, within ctx.
func (t *WebTerminal) sayGoodbye(ctx context.Context) error {
	if err := t.lockWrite(ctx); err != nil {
		return err
	}
	defer t.unlockWrite()
	if err := t.restoreLocked(ctx); err != nil {
		return err
	}
	return t.sendExitLocked(ctx, 0, "session closed")
}

// Close gracefully restores terminal modes, sends an exit control frame if not
// already sent, closes the WebSocket connection, and waits for the read loop to exit.
// Once Close has begun, output is refused with [net.ErrClosed]. A browser that does not
// take the closing frames within a short grace period has its connection dropped.
func (t *WebTerminal) Close() error {
	var closeErr error
	t.closeOnce.Do(func() {
		t.mu.Lock()
		t.closing = true
		t.mu.Unlock()

		// The goodbye (mode reset, exit frame) and the closing handshake are a courtesy to a
		// browser that is still listening; the session is over either way. A tab that is
		// frozen, asleep or gone does not take them - its connection backs up, or it never
		// answers the handshake, which the WebSocket library waits five seconds for with no
		// way to interrupt the wait. So all of it shares the close grace period: the goodbye
		// gives up when that is over, and the handshake runs on the side, the library
		// finishing the teardown on its own.
		grace, cancelGrace := context.WithTimeout(t.ctx, closeGracePeriod)
		defer cancelGrace()
		saidGoodbye := !t.peerClosed.Load() && t.sayGoodbye(grace) == nil

		t.mu.Lock()
		t.closed = true
		t.mu.Unlock()

		t.markInputClosed()

		if !saidGoodbye || t.peerClosed.Load() {
			t.cancel()
			closeErr = t.conn.CloseNow()
		} else {
			done := make(chan error, 1)
			go func() {
				done <- t.conn.Close(websocket.StatusNormalClosure, "session closed")
			}()
			select {
			case closeErr = <-done:
			case <-grace.Done():
			}
			t.cancel()
		}

		t.readWG.Wait()
	})
	return closeErr
}
