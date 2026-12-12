package matrix

import (
	"encoding/base64"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
)

// ColorProfile specifies a terminal's supported ANSI/TrueColor output fidelity.
type ColorProfile uint8

// ColorProfile constants specify the terminal's supported color fidelity.
const (
	ProfileTrueColor ColorProfile = iota
	ProfileANSI256
	ProfileANSI16
	ProfileNone
)

// Capabilities describes modern terminal features, cell pixel geometry, background appearance,
// and host environment flags detected from environment variables and active terminal probing.
type Capabilities struct {
	ColorProfile      ColorProfile
	SyncOutput        bool // DEC Mode 2026 synchronized rendering
	KittyKeyboard     bool // Kitty keyboard enhancement protocol (CSI > 3 u)
	KittyGraphics     bool // Kitty graphics protocol (APC G)
	Sixel             bool // DEC Sixel graphics (DA1 attribute 4)
	MouseSGR          bool // SGR 1006 extended mouse coordinates
	MouseShapes       bool // Mouse pointer shapes via OSC 22 (kitty, Ghostty, foot, xterm)
	OSC52             bool // Clipboard copy via OSC 52
	OSC8              bool // Clickable hyperlinks via OSC 8
	ColorSchemeNotify bool // DEC Mode 2031 live dark/light color-scheme notifications
	GraphicsPinned    bool // KittyGraphics/Sixel pinned via MATRIX_GRAPHICS
	SyncHold          bool // Hold DEC 2026 open between frames (Konsole)

	BackgroundColor  Color
	HasBackground    bool
	BackgroundIsDark bool

	CellWidthPx  int
	CellHeightPx int
	TerminalName string
	Probed       bool

	InVSCode bool
	InTmux   bool
	InScreen bool
	InSSH    bool
}

// Terminal abstracts raw terminal I/O so local TTYs, SSH/WebSocket transports, and headless
// test simulators plug seamlessly into [WithTerminal].
type Terminal interface {
	io.Reader
	io.Writer
	EnterRaw() error
	Restore() error
	Size() (width, height int, err error)
	ResizeCh() <-chan ResizeEvent
	ColorProfile() ColorProfile
	SetTitle(title string) error
	CopyClipboard(text string) error
	Close() error
}

// CapabilityProvider is an optional interface implemented by [Terminal] backends
// that supply pre-detected or negotiated terminal capabilities.
type CapabilityProvider interface {
	Capabilities() Capabilities
}

// CapabilityApplier is an optional interface implemented by [Terminal] backends
// that synchronize runtime mode flags when startup capability probing completes.
type CapabilityApplier interface {
	ApplyCapabilities(Capabilities)
}

// AltScreenController is an optional interface implemented by [Terminal] backends
// supporting inline rendering by toggling alternate screen buffer entry.
type AltScreenController interface {
	SetAltScreen(enabled bool)
}

// OutputGate is an optional interface implemented by [Terminal] backends whose process
// can be suspended and continued by POSIX job control (SIGTSTP / SIGCONT).
type OutputGate interface {
	GateOutputOnSuspend()
	ResumeOutput()
}

// ClipboardReader is an optional interface implemented by [Terminal] backends
// that support reading host clipboard contents.
type ClipboardReader interface {
	ReadClipboard() (string, error)
}

// DetectColorProfile inspects active process environment variables to pick the highest supported color fidelity.
func DetectColorProfile() ColorProfile {
	return DetectColorProfileFromEnv(os.Getenv)
}

// DetectColorProfileFromEnv inspects environment variables supplied by getenv to determine
// the highest color fidelity the terminal is known to support.
func DetectColorProfileFromEnv(getenv func(string) string) ColorProfile {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	if getenv("NO_COLOR") != "" {
		return ProfileNone
	}
	ct := strings.ToLower(getenv("COLORTERM"))
	if strings.Contains(ct, "truecolor") || strings.Contains(ct, "24bit") {
		return ProfileTrueColor
	}
	t := strings.ToLower(getenv("TERM"))
	for _, name := range [...]string{"direct", "kitty", "wezterm", "ghostty", "alacritty", "foot", "contour", "iterm"} {
		if strings.Contains(t, name) {
			return ProfileTrueColor
		}
	}
	if getenv("STY") == "" {
		for _, key := range [...]string{"KITTY_WINDOW_ID", "GHOSTTY_RESOURCES_DIR", "WEZTERM_EXECUTABLE", "WT_SESSION", "KONSOLE_VERSION", "VTE_VERSION"} {
			if getenv(key) != "" {
				return ProfileTrueColor
			}
		}
		switch strings.ToLower(getenv("TERM_PROGRAM")) {
		case "iterm.app", "wezterm", "ghostty", "vscode", "hyper", "mintty", "rio", "warpterminal", "tabby", "zed":
			return ProfileTrueColor
		}
	}
	switch {
	case strings.Contains(t, "256color"):
		return ProfileANSI256
	case t == "", t == "dumb", t == "linux", t == "ansi", t == "cygwin", t == "screen", t == "tmux", t == "eterm",
		strings.HasPrefix(t, "vt"), strings.HasPrefix(t, "rxvt"), strings.HasPrefix(t, "screen."), strings.HasSuffix(t, "-16color"):
		return ProfileANSI16
	default:
		return ProfileANSI256
	}
}

// DetectCapabilities inspects active process environment variables to initialize conservative terminal [Capabilities].
func DetectCapabilities() Capabilities {
	return DetectCapabilitiesFromEnv(os.Getenv)
}

// DetectCapabilitiesFromEnv detects terminal capabilities from environment variables supplied by getenv.
func DetectCapabilitiesFromEnv(getenv func(string) string) Capabilities {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	t := strings.ToLower(getenv("TERM"))
	tp := strings.ToLower(getenv("TERM_PROGRAM"))
	inTmux := getenv("TMUX") != ""
	inScreen := getenv("STY") != ""
	inSSH := getenv("SSH_CONNECTION") != "" || getenv("SSH_TTY") != ""
	inVSCode := tp == "vscode" || getenv("VSCODE_INJECTION") != "" || getenv("VSCODE_IPC_HOOK_CLI") != "" || getenv("VSCODE_GIT_IPC_HANDLE") != ""
	isKitty := getenv("KITTY_WINDOW_ID") != "" || strings.Contains(t, "kitty")
	isGhostty := getenv("GHOSTTY_RESOURCES_DIR") != "" || strings.Contains(t, "ghostty") || tp == "ghostty"
	isWezTerm := getenv("WEZTERM_EXECUTABLE") != "" || tp == "wezterm"
	isAlacritty := strings.Contains(t, "alacritty") || tp == "alacritty"
	isFoot := strings.Contains(t, "foot")
	isITerm := tp == "iterm.app"
	isWT := getenv("WT_SESSION") != ""
	isLegacy := t == "dumb" || t == "linux" || tp == "apple_terminal"
	isKonsole := getenv("KONSOLE_VERSION") != "" && tp == "" && !inTmux && !inScreen && !inVSCode &&
		!isKitty && !isGhostty && !isWezTerm && !isAlacritty && !isFoot && !isWT

	caps := Capabilities{
		ColorProfile:  DetectColorProfileFromEnv(getenv),
		SyncOutput:    !isLegacy,
		SyncHold:      isKonsole && !isLegacy,
		MouseSGR:      t != "dumb",
		MouseShapes:   !inTmux && !inScreen && (isKitty || isGhostty || isFoot),
		OSC52:         !isLegacy,
		OSC8:          !isLegacy,
		KittyKeyboard: !inTmux && !inVSCode && (isKitty || isGhostty || isWezTerm || isAlacritty || isFoot || isITerm || isWT),
		KittyGraphics: !inTmux && !inScreen && !inVSCode && (isKitty || isGhostty || isWezTerm),
		Sixel:         !inTmux && !inScreen && isFoot,
		InVSCode:      inVSCode,
		InTmux:        inTmux,
		InScreen:      inScreen,
		InSSH:         inSSH,
	}
	if dark, ok := detectColorFGBGDark(getenv("COLORFGBG")); ok {
		caps.HasBackground = true
		caps.BackgroundIsDark = dark
	}
	pinGraphics(&caps, getenv("MATRIX_GRAPHICS"))
	return caps
}

func pinGraphics(caps *Capabilities, value string) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "off":
		caps.KittyGraphics, caps.Sixel = false, false
	case "kitty":
		caps.KittyGraphics, caps.Sixel = true, false
	case "sixel":
		caps.KittyGraphics, caps.Sixel = false, true
	default:
		return
	}
	caps.GraphicsPinned = true
}

func detectColorFGBGDark(val string) (dark bool, ok bool) {
	val = strings.TrimSpace(val)
	if val == "" {
		return false, false
	}
	parts := strings.Split(val, ";")
	if len(parts) < 2 {
		return false, false
	}
	bg, err := strconv.Atoi(strings.TrimSpace(parts[len(parts)-1]))
	if err != nil || bg < 0 || bg > 15 {
		return false, false
	}
	return bg <= 6 || bg == 8, true
}

const (
	seqEnterAltScreen           = "\x1b[?1049h"
	seqExitAltScreen            = "\x1b[?1049l"
	seqEnableMouse              = "\x1b[?1000h\x1b[?1002h\x1b[?1003h\x1b[?1006h"
	seqDisableMouse             = "\x1b[?1006l\x1b[?1003l\x1b[?1002l\x1b[?1000l"
	seqEnableBracketPaste       = "\x1b[?2004h"
	seqDisableBracketPaste      = "\x1b[?2004l"
	seqEnableFocus              = "\x1b[?1004h"
	seqDisableFocus             = "\x1b[?1004l"
	seqPushKittyKeyboard        = "\x1b[>3u"
	seqPopKittyKeyboard         = "\x1b[<u"
	seqEnableColorSchemeNotify  = "\x1b[?2031h"
	seqDisableColorSchemeNotify = "\x1b[?2031l"
	seqBeginSyncOutput          = "\x1b[?2026h"
	seqEndSyncOutput            = "\x1b[?2026l"
	seqHideCursor               = "\x1b[?25l"
	seqShowCursor               = "\x1b[?25h"
	seqResetSGR                 = "\x1b[0m"
	seqSaveCursor               = "\x1b7"
	seqRestoreCursor            = "\x1b8"
)

var x11PointerNames = map[MouseShape]string{
	MouseShapeDefault:    "left_ptr",
	MouseShapePointer:    "hand2",
	MouseShapeText:       "xterm",
	MouseShapeCrosshair:  "crosshair",
	MouseShapeMove:       "fleur",
	MouseShapeGrab:       "hand1",
	MouseShapeGrabbing:   "hand1",
	MouseShapeResizeEW:   "sb_h_double_arrow",
	MouseShapeResizeNS:   "sb_v_double_arrow",
	MouseShapeNotAllowed: "X_cursor",
	MouseShapeWait:       "watch",
	MouseShapeProgress:   "watch",
	MouseShapeHelp:       "question_arrow",
}

func formatMouseShape(shape MouseShape, x11Names bool) string {
	name := ""
	switch {
	case x11Names:
		name = x11PointerNames[shape]
		if name == "" {
			name = "xterm"
		}
	case shape != MouseShapeAuto:
		if name = shape.String(); name == MouseShapeAuto.String() {
			name = ""
		}
	}
	return "\x1b]22;" + name + "\x1b\\"
}

func (c Capabilities) mouseShapeX11Names() bool {
	return xtermVersion(strings.ToLower(c.TerminalName)) > 0
}

func sendLatestResize(ch chan ResizeEvent, ev ResizeEvent) {
	for {
		select {
		case ch <- ev:
			return
		default:
		}
		select {
		case dropped := <-ch:
			ev.Resumed = ev.Resumed || dropped.Resumed
		default:
		}
	}
}

func formatOSC52Clipboard(text string) string {
	return "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + "\x07"
}

func formatWindowTitle(title string) string {
	safe := strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return ' '
		case r < 0x20 || (r >= 0x7f && r <= 0x9f):
			return -1
		}
		return r
	}, title)
	return "\x1b]2;" + safe + "\x07"
}

type modeTracker struct {
	Raw                bool
	AltScreen          bool
	AltScreenEntered   bool
	MouseEnabled       bool
	KittyPushed        bool
	SchemeNotifyPushed bool
}

func (m *modeTracker) beginEnter(caps Capabilities) string {
	m.Raw = true
	m.AltScreenEntered = m.AltScreen
	m.MouseEnabled = caps.MouseSGR && m.AltScreen
	m.KittyPushed = caps.KittyKeyboard
	m.SchemeNotifyPushed = caps.ColorSchemeNotify

	var seq string
	if m.AltScreenEntered {
		seq += seqEnterAltScreen
	}
	seq += seqHideCursor + seqEnableBracketPaste + seqEnableFocus
	if m.MouseEnabled {
		seq += seqEnableMouse
	}
	if m.KittyPushed {
		seq += seqPushKittyKeyboard
	}
	if m.SchemeNotifyPushed {
		seq += seqEnableColorSchemeNotify
	}
	return seq
}

func (m *modeTracker) rollbackEnter() {
	m.Raw = false
	m.AltScreenEntered = false
	m.MouseEnabled = false
	m.KittyPushed = false
	m.SchemeNotifyPushed = false
}

func (m *modeTracker) endRestore(syncHold bool) string {
	if !m.Raw {
		return ""
	}
	m.Raw = false
	var seq string
	if syncHold {
		seq += seqEndSyncOutput
	}
	if m.SchemeNotifyPushed {
		seq += seqDisableColorSchemeNotify
		m.SchemeNotifyPushed = false
	}
	if m.KittyPushed {
		seq += seqPopKittyKeyboard
		m.KittyPushed = false
	}
	seq += seqDisableFocus + seqDisableBracketPaste
	if m.MouseEnabled {
		seq += seqDisableMouse
		m.MouseEnabled = false
	}
	seq += seqResetSGR + seqShowCursor
	if m.AltScreenEntered {
		seq += seqExitAltScreen
		m.AltScreenEntered = false
	}
	return seq
}

func (m *modeTracker) syncCapabilities(caps Capabilities) string {
	if !m.Raw {
		return ""
	}
	var seq string
	if caps.KittyKeyboard && !m.KittyPushed {
		seq += seqPushKittyKeyboard
		m.KittyPushed = true
	} else if !caps.KittyKeyboard && m.KittyPushed {
		seq += seqPopKittyKeyboard
		m.KittyPushed = false
	}
	if caps.ColorSchemeNotify && !m.SchemeNotifyPushed {
		seq += seqEnableColorSchemeNotify
		m.SchemeNotifyPushed = true
	} else if !caps.ColorSchemeNotify && m.SchemeNotifyPushed {
		seq += seqDisableColorSchemeNotify
		m.SchemeNotifyPushed = false
	}
	return seq
}

func clampTerminalSize(w, h int) (int, int) {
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
// [AltScreenController] over a byte output callback and feedable input stream, enabling
// Matrix applications over SSH channels, WebSockets, or custom RPC transports.
type StreamTerminal struct {
	mu      sync.Mutex
	writeMu sync.Mutex
	readMu  sync.Mutex

	writeFn func([]byte) error
	closeFn func() error
	modes   modeTracker
	caps    Capabilities
	w, h    int
	closed  bool

	inCh     chan []byte
	doneCh   chan struct{}
	readRem  []byte
	resizeCh chan ResizeEvent
}

// NewStreamTerminal constructs a [StreamTerminal] initialized with size (w, h), caps, and
// write/close hooks.
func NewStreamTerminal(w, h int, caps Capabilities, writeFn func([]byte) error, closeFn func() error) *StreamTerminal {
	cw, ch := clampTerminalSize(w, h)
	return &StreamTerminal{
		writeFn:  writeFn,
		closeFn:  closeFn,
		caps:     caps,
		w:        cw,
		h:        ch,
		modes:    modeTracker{AltScreen: true},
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
	seq := t.modes.syncCapabilities(caps)
	fn := t.writeFn
	t.mu.Unlock()

	if seq != "" && fn != nil {
		_ = fn([]byte(seq))
	}
}

// SetSize clamps (w, h) to safe cell bounds (1..1024 x 1..512), updates stored dimensions, and emits a [ResizeEvent].
func (t *StreamTerminal) SetSize(w, h int) {
	cw, ch := clampTerminalSize(w, h)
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
	seq := t.modes.beginEnter(t.caps)
	fn := t.writeFn
	t.mu.Unlock()

	if fn != nil {
		if err := fn([]byte(seq)); err != nil {
			t.mu.Lock()
			t.modes.rollbackEnter()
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
	seq := t.modes.endRestore(t.caps.SyncHold)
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

// ColorProfile returns the active [ColorProfile].
func (t *StreamTerminal) ColorProfile() ColorProfile {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.caps.ColorProfile
}

// SetTitle sends an OSC 2 window title update over the stream transport.
func (t *StreamTerminal) SetTitle(title string) error {
	_, err := t.Write([]byte(formatWindowTitle(title)))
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
	_, err := t.Write([]byte(formatOSC52Clipboard(text)))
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
