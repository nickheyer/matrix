package ssh

import (
	"io"
	"maps"
	"sync"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"golang.org/x/crypto/ssh"
)

const (
	defaultTermWidth  = 80
	defaultTermHeight = 24
	maxTermCols       = 1024
	maxTermRows       = 512
	maxTermPixelDim   = 16384

	// maxTermNameLen bounds the TERM a client may request; terminal type names are short.
	maxTermNameLen = 256

	// Bounds on the environment a client may forward with `env` requests. Every accepted
	// variable is kept for the whole session; OpenSSH likewise refuses env requests past
	// 128 variables.
	maxEnvVars  = 128
	maxEnvBytes = 64 << 10
)

var (
	_ term.Terminal            = (*SSHTerminal)(nil)
	_ term.CapabilityProvider  = (*SSHTerminal)(nil)
	_ term.CapabilityApplier   = (*SSHTerminal)(nil)
	_ term.AltScreenController = (*SSHTerminal)(nil)
	_ term.ClipboardReader     = (*SSHTerminal)(nil)
)

// SSHTerminal adapts an [ssh.Channel] and its associated SSH PTY/environment
// state into a Matrix [term.Terminal] backend.
type SSHTerminal struct {
	ch ssh.Channel

	mu       sync.Mutex
	writeMu  sync.Mutex
	resizeMu sync.Mutex

	w, h         int
	cellWidthPx  int
	cellHeightPx int
	termName     string
	env          map[string]string
	envBytes     int // sum of len(name)+len(value) over env
	caps         term.Capabilities

	altScreen          bool
	raw                bool
	altScreenEntered   bool
	mouseEnabled       bool
	kittyPushed        bool
	schemeNotifyPushed bool

	clipboard string
	closed    bool

	resizeCh    chan term.ResizeEvent
	beforeClose func()
	onActivity  func()
}

// NewSSHTerminal wraps ch as a Matrix [term.Terminal] initialized to 80x24
// cells, alternate-screen enabled, and SSH capability defaults.
func NewSSHTerminal(ch ssh.Channel) *SSHTerminal {
	t := &SSHTerminal{
		ch:        ch,
		w:         defaultTermWidth,
		h:         defaultTermHeight,
		env:       make(map[string]string),
		altScreen: true,
		resizeCh:  make(chan term.ResizeEvent, 8),
	}
	t.evaluateCapabilitiesLocked()
	return t
}

func (t *SSHTerminal) setBeforeClose(fn func()) {
	t.mu.Lock()
	t.beforeClose = fn
	t.mu.Unlock()
}

func (t *SSHTerminal) setOnActivity(fn func()) {
	t.mu.Lock()
	t.onActivity = fn
	t.mu.Unlock()
}

// SetAltScreen configures whether [SSHTerminal.EnterRaw] switches into the
// alternate screen buffer. Set to false before starting for inline mode.
func (t *SSHTerminal) SetAltScreen(enabled bool) {
	t.mu.Lock()
	t.altScreen = enabled
	t.mu.Unlock()
}

// Capabilities returns a snapshot of the session's detected or probed
// [term.Capabilities].
func (t *SSHTerminal) Capabilities() term.Capabilities {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.caps
}

// ApplyCapabilities updates active terminal capabilities (typically after
// active startup probing) and synchronizes Kitty keyboard and Mode 2031
// notification flags if already in raw mode.
func (t *SSHTerminal) ApplyCapabilities(caps term.Capabilities) {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()

	t.mu.Lock()
	if caps.CellWidthPx == 0 && t.caps.CellWidthPx > 0 {
		caps.CellWidthPx = t.caps.CellWidthPx
	}
	if caps.CellHeightPx == 0 && t.caps.CellHeightPx > 0 {
		caps.CellHeightPx = t.caps.CellHeightPx
	}
	caps.InSSH = true
	t.caps = caps

	if !t.raw || t.closed {
		t.mu.Unlock()
		return
	}

	seq := t.syncActiveModeSeqLocked()
	ch := t.ch
	t.mu.Unlock()

	if seq != "" && ch != nil {
		_, _ = ch.Write([]byte(seq))
	}
}

// SetPTY applies PTY dimensions, pixel cell geometry, and initial TERM value
// from an SSH `pty-req` request and re-evaluates capabilities.
func (t *SSHTerminal) SetPTY(termName string, width, height, widthPx, heightPx int) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if termName != "" {
		t.termName = termName
		t.putEnvLocked("TERM", termName)
	}
	t.updateSizeLocked(width, height, widthPx, heightPx, true)
	if !t.caps.Probed {
		t.evaluateCapabilitiesLocked()
	}
}

// SetEnv records an environment variable for the session and re-evaluates
// capabilities cleanly before active probing completes.
func (t *SSHTerminal) SetEnv(name, value string) {
	t.setEnv(name, value, false)
}

func (t *SSHTerminal) putEnvLocked(name, value string) {
	if old, ok := t.env[name]; ok {
		t.envBytes -= len(name) + len(old)
	}
	t.env[name] = value
	t.envBytes += len(name) + len(value)
}

// setEnv records name=value. When bounded (a client `env` request), a variable that would take
// the session past maxEnvVars variables or maxEnvBytes bytes of environment is refused.
func (t *SSHTerminal) setEnv(name, value string, bounded bool) bool {
	if name == "" {
		return false
	}
	t.writeMu.Lock()
	defer t.writeMu.Unlock()

	t.mu.Lock()
	if bounded {
		count, size := len(t.env), t.envBytes+len(name)+len(value)
		if old, ok := t.env[name]; ok {
			size -= len(name) + len(old)
		} else {
			count++
		}
		if count > maxEnvVars || size > maxEnvBytes {
			t.mu.Unlock()
			return false
		}
	}
	t.putEnvLocked(name, value)
	if name == "TERM" && value != "" {
		t.termName = value
	}
	var seq string
	if !t.caps.Probed {
		t.evaluateCapabilitiesLocked()
		if t.raw && !t.closed {
			seq = t.syncActiveModeSeqLocked()
		}
	}
	ch := t.ch
	t.mu.Unlock()

	if seq != "" && ch != nil {
		_, _ = ch.Write([]byte(seq))
	}
	return true
}

// Resize updates the terminal cell dimensions and pixel geometry and enqueues a
// [term.ResizeEvent] on [SSHTerminal.ResizeCh] without blocking.
func (t *SSHTerminal) Resize(width, height, widthPx, heightPx int) {
	t.mu.Lock()
	changed := t.updateSizeLocked(width, height, widthPx, heightPx, false)
	w, h := t.w, t.h
	t.mu.Unlock()

	if changed {
		t.pushResize(term.ResizeEvent{Width: w, Height: h})
	}
}

// Term returns the session's configured TERM string.
func (t *SSHTerminal) Term() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.termName != "" {
		return t.termName
	}
	return t.env["TERM"]
}

// Env returns a shallow copy of the session's forwarded environment variables.
func (t *SSHTerminal) Env() map[string]string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return maps.Clone(t.env)
}

// EnterRaw configures the remote terminal for raw full-screen or inline TUI
// rendering using Matrix mode-enable escape sequences.
func (t *SSHTerminal) EnterRaw() error {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()

	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return io.EOF
	}
	if t.raw {
		t.mu.Unlock()
		return nil
	}

	t.raw = true
	var seq string
	if t.altScreen {
		seq += term.SeqEnterAltScreen
		t.altScreenEntered = true
	}
	seq += term.SeqHideCursor + term.SeqEnableBracketPaste + term.SeqEnableFocus
	// Mouse reporting belongs to the alternate screen: an inline program cannot map reports
	// to its block and would only take text selection away from the terminal.
	if t.caps.MouseSGR && t.altScreen {
		seq += term.SeqEnableMouse
		t.mouseEnabled = true
	}
	if t.caps.KittyKeyboard {
		seq += term.SeqPushKittyKeyboard
		t.kittyPushed = true
	}
	if t.caps.ColorSchemeNotify {
		seq += term.SeqEnableColorSchemeNotify
		t.schemeNotifyPushed = true
	}
	ch := t.ch
	t.mu.Unlock()

	if err := writeChannelString(ch, seq); err != nil {
		t.mu.Lock()
		t.raw = false
		t.altScreenEntered = false
		t.mouseEnabled = false
		t.kittyPushed = false
		t.schemeNotifyPushed = false
		t.mu.Unlock()
		return err
	}
	return nil
}

// Restore idempotently resets enabled terminal modes, SGR attributes, cursor
// visibility, and alternate screen state.
func (t *SSHTerminal) Restore() error {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()

	t.mu.Lock()
	if t.closed || !t.raw {
		t.mu.Unlock()
		return nil
	}
	seq := t.buildRestoreSeqLocked()
	ch := t.ch
	t.mu.Unlock()

	if seq == "" {
		return nil
	}
	return writeChannelString(ch, seq)
}

// Size returns the current terminal dimensions in character cells.
func (t *SSHTerminal) Size() (width, height int, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.w, t.h, nil
}

// ResizeCh returns the channel notified on SSH `window-change` updates.
func (t *SSHTerminal) ResizeCh() <-chan term.ResizeEvent {
	return t.resizeCh
}

// ColorProfile returns the terminal's active [style.ColorProfile].
func (t *SSHTerminal) ColorProfile() style.ColorProfile {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.caps.ColorProfile
}

// SetTitle updates the remote terminal window title using OSC 2.
func (t *SSHTerminal) SetTitle(title string) error {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()

	t.mu.Lock()
	closed := t.closed
	ch := t.ch
	t.mu.Unlock()
	if closed {
		return io.EOF
	}
	return writeChannelString(ch, term.FormatWindowTitle(title))
}

// CopyClipboard stores text locally and emits an OSC 52 sequence when OSC 52
// is supported by the session's capabilities.
func (t *SSHTerminal) CopyClipboard(text string) error {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()

	t.mu.Lock()
	t.clipboard = text
	osc52 := t.caps.OSC52
	closed := t.closed
	ch := t.ch
	t.mu.Unlock()
	if !osc52 || closed {
		return nil
	}
	return writeChannelString(ch, term.FormatOSC52Clipboard(text))
}

// ReadClipboard returns the clipboard text most recently stored via
// [SSHTerminal.CopyClipboard].
func (t *SSHTerminal) ReadClipboard() (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.clipboard, nil
}

// Read reads raw client input bytes from the SSH channel, returning [io.EOF]
// cleanly once the channel or terminal is closed.
func (t *SSHTerminal) Read(p []byte) (int, error) {
	t.mu.Lock()
	closed := t.closed
	ch := t.ch
	onAct := t.onActivity
	t.mu.Unlock()

	if closed || ch == nil {
		return 0, io.EOF
	}

	n, err := ch.Read(p)
	if n > 0 && onAct != nil {
		onAct()
	}
	if err != nil {
		t.mu.Lock()
		nowClosed := t.closed
		t.mu.Unlock()
		if nowClosed && n == 0 {
			return 0, io.EOF
		}
		return n, err
	}
	return n, nil
}

// Write sends raw ANSI output bytes over the SSH channel safely across
// concurrent callers.
func (t *SSHTerminal) Write(p []byte) (int, error) {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()

	t.mu.Lock()
	closed := t.closed
	ch := t.ch
	t.mu.Unlock()
	if closed || ch == nil {
		return 0, io.EOF
	}
	return ch.Write(p)
}

// Close idempotently restores terminal modes and closes the underlying SSH
// channel.
func (t *SSHTerminal) Close() error {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()

	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	t.closed = true
	seq := t.buildRestoreSeqLocked()
	beforeClose := t.beforeClose
	ch := t.ch
	t.mu.Unlock()

	if seq != "" && ch != nil {
		_, _ = ch.Write([]byte(seq))
	}
	if beforeClose != nil {
		beforeClose()
	}
	if ch != nil {
		return ch.Close()
	}
	return nil
}

func (t *SSHTerminal) syncActiveModeSeqLocked() string {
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
	return seq
}

func (t *SSHTerminal) buildRestoreSeqLocked() string {
	if !t.raw {
		return ""
	}
	t.raw = false

	var seq string
	if t.schemeNotifyPushed {
		seq += term.SeqDisableColorSchemeNotify
		t.schemeNotifyPushed = false
	}
	if t.kittyPushed {
		seq += term.SeqPopKittyKeyboard
		t.kittyPushed = false
	}
	seq += term.SeqDisableFocus + term.SeqDisableBracketPaste
	if t.mouseEnabled {
		seq += term.SeqDisableMouse
		t.mouseEnabled = false
	}
	seq += term.SeqResetSGR + term.SeqShowCursor
	if t.altScreenEntered {
		seq += term.SeqExitAltScreen
		t.altScreenEntered = false
	}
	return seq
}

func writeChannelString(ch ssh.Channel, s string) error {
	if ch == nil {
		return io.EOF
	}
	_, err := ch.Write([]byte(s))
	return err
}

func (t *SSHTerminal) evaluateCapabilitiesLocked() {
	getenv := func(key string) string {
		if key == "TERM" && t.termName != "" {
			return t.termName
		}
		return t.env[key]
	}
	caps := term.DetectCapabilitiesFromEnv(getenv)
	caps.InSSH = true
	if t.cellWidthPx > 0 {
		caps.CellWidthPx = t.cellWidthPx
	}
	if t.cellHeightPx > 0 {
		caps.CellHeightPx = t.cellHeightPx
	}
	t.caps = caps
}

func (t *SSHTerminal) updateSizeLocked(width, height, widthPx, heightPx int, allowDefaults bool) bool {
	if width > maxTermCols {
		width = maxTermCols
	}
	if height > maxTermRows {
		height = maxTermRows
	}
	if widthPx > maxTermPixelDim {
		widthPx = maxTermPixelDim
	}
	if heightPx > maxTermPixelDim {
		heightPx = maxTermPixelDim
	}
	if allowDefaults {
		if width <= 0 {
			width = defaultTermWidth
		}
		if height <= 0 {
			height = defaultTermHeight
		}
	}
	// Both dimensions are clamped above and t.w, t.h only ever take clamped values, so the
	// terminal never exceeds maxTermCols x maxTermRows cells.
	newW, newH := t.w, t.h
	updated := false
	if width > 0 {
		newW = width
		updated = true
	}
	if height > 0 {
		newH = height
		updated = true
	}
	t.w, t.h = newW, newH
	if widthPx > 0 && heightPx > 0 && t.w > 0 && t.h > 0 {
		if cw := widthPx / t.w; cw > 0 {
			t.cellWidthPx = cw
			t.caps.CellWidthPx = cw
		}
		if ch := heightPx / t.h; ch > 0 {
			t.cellHeightPx = ch
			t.caps.CellHeightPx = ch
		}
	}
	return updated
}

func (t *SSHTerminal) pushResize(ev term.ResizeEvent) {
	t.resizeMu.Lock()
	defer t.resizeMu.Unlock()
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

type ptyRequestMsg struct {
	Term     string
	Columns  uint32
	Rows     uint32
	Width    uint32
	Height   uint32
	Modelist string
}

type envRequestMsg struct {
	Name  string
	Value string
}

type windowChangeMsg struct {
	Columns uint32
	Rows    uint32
	Width   uint32
	Height  uint32
}

func (t *SSHTerminal) handlePTYReqPayload(payload []byte) bool {
	var msg ptyRequestMsg
	if err := ssh.Unmarshal(payload, &msg); err != nil {
		return false
	}
	// The TERM is kept for the session and forwarded as Session.Term; only the transport's
	// packet size would bound it otherwise.
	if len(msg.Term) > maxTermNameLen {
		return false
	}
	t.SetPTY(
		msg.Term,
		clampUint32(msg.Columns, maxTermCols),
		clampUint32(msg.Rows, maxTermRows),
		clampUint32(msg.Width, maxTermPixelDim),
		clampUint32(msg.Height, maxTermPixelDim),
	)
	return true
}

func (t *SSHTerminal) handleEnvPayload(payload []byte) bool {
	var msg envRequestMsg
	if err := ssh.Unmarshal(payload, &msg); err != nil {
		return false
	}
	if msg.Name == "TERM" && len(msg.Value) > maxTermNameLen {
		return false
	}
	return t.setEnv(msg.Name, msg.Value, true)
}

func (t *SSHTerminal) handleWindowChangePayload(payload []byte) bool {
	var msg windowChangeMsg
	if err := ssh.Unmarshal(payload, &msg); err != nil {
		return false
	}
	if msg.Columns == 0 && msg.Rows == 0 {
		return false
	}
	t.Resize(
		clampUint32(msg.Columns, maxTermCols),
		clampUint32(msg.Rows, maxTermRows),
		clampUint32(msg.Width, maxTermPixelDim),
		clampUint32(msg.Height, maxTermPixelDim),
	)
	return true
}

func clampUint32(v uint32, maxVal int) int {
	if v > uint32(maxVal) {
		return maxVal
	}
	return int(v)
}
