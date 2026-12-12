package utils

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nickheyer/matrix"
)

// TB is the subset of stdlib testing.TB used by this package, satisfied by *testing.T,
// *testing.B, *testing.F, and custom test recorders without importing "testing".
type TB interface {
	Helper()
	Fatalf(format string, args ...any)
	Cleanup(func())
}

type harnessConfig struct {
	width, height int
	term          *Terminal
	clock         *Clock
	caps          *matrix.Capabilities
	probe         bool
	rootOpts      []matrix.Option
}

// Option configures a [Harness] constructed by [Render] or a [Live] application started by [Run].
type Option func(*harnessConfig)

// WithSize sets the initial terminal viewport dimensions in cells (default 80x24).
func WithSize(w, h int) Option {
	return func(cfg *harnessConfig) {
		cfg.width = w
		cfg.height = h
	}
}

// WithTerminal runs the root on an existing [Terminal] instead of a new one, for tests that set
// the terminal up (for example with [Terminal.Respond]) before the root first writes to it.
// [WithSize] is then ignored.
func WithTerminal(term *Terminal) Option {
	return func(cfg *harnessConfig) {
		cfg.term = term
	}
}

// WithClock attaches an existing deterministic [Clock]. [Render] creates one when none is given;
// [Run] uses the wall clock.
func WithClock(clk *Clock) Option {
	return func(cfg *harnessConfig) {
		cfg.clock = clk
	}
}

// WithCapabilities overrides the simulated terminal's [matrix.Capabilities].
func WithCapabilities(caps matrix.Capabilities) Option {
	return func(cfg *harnessConfig) {
		cp := caps
		cfg.caps = &cp
	}
}

// WithProbe lets an application started by [Run] query the terminal's capabilities at startup.
// Answer the queries with [Terminal.Respond]; unanswered, the probe ends at its timeout.
func WithProbe() Option {
	return func(cfg *harnessConfig) {
		cfg.probe = true
	}
}

// WithRootOptions appends additional [matrix.Option] values passed to [matrix.CreateRoot].
func WithRootOptions(opts ...matrix.Option) Option {
	return func(cfg *harnessConfig) {
		cfg.rootOpts = append(cfg.rootOpts, opts...)
	}
}

func (cfg *harnessConfig) terminal() *Terminal {
	term := cfg.term
	if term == nil {
		term = NewTerminal(cfg.width, cfg.height)
	}
	if cfg.caps != nil {
		term.SetCapabilities(*cfg.caps)
	}
	return term
}

// Harness drives a mounted [matrix.Root] synchronously against an in-memory [Terminal]
// and deterministic [Clock] for fast, flake-free component tests.
type Harness struct {
	tb    TB
	root  *matrix.Root
	term  *Terminal
	clock *Clock
}

// Render mounts el into a fresh headless [matrix.Root], flushes the initial frame and
// passive effects synchronously, and registers [Harness.Unmount] with tb.Cleanup.
func Render(tb TB, el matrix.Node, opts ...Option) *Harness {
	tb.Helper()
	cfg := harnessConfig{width: 80, height: 24}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	term := cfg.terminal()
	clk := cfg.clock
	if clk == nil {
		clk = NewClock(time.Time{})
	}
	allOpts := make([]matrix.Option, 0, 3+len(cfg.rootOpts))
	allOpts = append(allOpts, matrix.WithTerminal(term), matrix.WithClock(clk), matrix.WithoutProbe())
	allOpts = append(allOpts, cfg.rootOpts...)

	root, err := matrix.CreateRoot(allOpts...)
	if err != nil {
		tb.Fatalf("utils.Render: CreateRoot failed: %v", err)
		return nil
	}
	root.FlushSync(func() {
		root.Render(el)
	})
	h := &Harness{tb: tb, root: root, term: term, clock: clk}
	tb.Cleanup(h.Unmount)
	return h
}

// Root returns the underlying [*matrix.Root] managed by the harness.
func (h *Harness) Root() *matrix.Root { return h.root }

// Clock returns the deterministic [*Clock] attached to the harness.
func (h *Harness) Clock() *Clock { return h.clock }

// Terminal returns the in-memory [*Terminal] attached to the harness.
func (h *Harness) Terminal() *Terminal { return h.term }

// Screen returns the committed front-buffer [*matrix.Buffer] representing the current terminal grid.
func (h *Harness) Screen() *matrix.Buffer { return h.root.Screen() }

// PlainText returns the visible text lines of the current screen separated by newlines.
func (h *Harness) PlainText() string { return h.root.Screen().PlainText() }

// Contains reports whether substr appears anywhere on the rendered screen.
func (h *Harness) Contains(substr string) bool {
	return strings.Contains(h.PlainText(), substr)
}

// ExpectText fails the test immediately if substr does not appear on the rendered screen.
func (h *Harness) ExpectText(substr string) {
	h.tb.Helper()
	screen := h.PlainText()
	if !strings.Contains(screen, substr) {
		h.tb.Fatalf("screen does not contain %q:\n%s", substr, screen)
	}
}

// ReRender replaces the root element tree and flushes layout, paint, and effects synchronously.
func (h *Harness) ReRender(el matrix.Node) {
	h.root.FlushSync(func() {
		h.root.Render(el)
	})
}

// Flush drains all pending state updates, layout, paint, and passive effects synchronously.
func (h *Harness) Flush() {
	h.root.FlushSync(nil)
}

// Dispatch delivers ev directly through [matrix.Root.Dispatch] and flushes the resulting frame.
func (h *Harness) Dispatch(ev matrix.Event) {
	h.root.Dispatch(ev)
}

// Type dispatches a key-down event for each rune in text (‘\n’ dispatches [matrix.KeyEnter],
// ‘\t’ dispatches [matrix.KeyTab], and ‘ ’ dispatches [matrix.KeySpace]).
func (h *Harness) Type(text string) {
	for _, r := range text {
		switch r {
		case '\n', '\r':
			h.Dispatch(matrix.KeyEvent{Key: matrix.KeyEnter})
		case '\t':
			h.Dispatch(matrix.KeyEvent{Key: matrix.KeyTab})
		case ' ':
			h.Dispatch(matrix.KeyEvent{Key: matrix.KeySpace, Rune: ' '})
		default:
			h.Dispatch(matrix.KeyEvent{Key: matrix.KeyRune, Rune: r})
		}
	}
}

// Press parses a human-readable key shortcut (such as "ctrl+c", "shift+tab", "alt+enter", "up", "G", or "q")
// and dispatches the corresponding [matrix.KeyEvent] synchronously.
func (h *Harness) Press(shortcut string) {
	h.tb.Helper()
	ev, ok := parseShortcut(shortcut)
	if !ok {
		h.tb.Fatalf("utils: unrecognized key shortcut %q", shortcut)
		return
	}
	h.Dispatch(ev)
}

// PressKey dispatches a [matrix.KeyEvent] for key k with optional modifier masks.
func (h *Harness) PressKey(k matrix.Key, mods ...matrix.ModMask) {
	var mod matrix.ModMask
	for _, m := range mods {
		mod |= m
	}
	var r rune
	if k == matrix.KeySpace {
		r = ' '
	}
	h.Dispatch(matrix.KeyEvent{Key: k, Rune: r, Mod: mod})
}

// ReleaseKey dispatches a key-release [matrix.KeyEvent] for key k with optional modifier masks.
func (h *Harness) ReleaseKey(k matrix.Key, mods ...matrix.ModMask) {
	var mod matrix.ModMask
	for _, m := range mods {
		mod |= m
	}
	h.Dispatch(matrix.KeyEvent{Key: k, Mod: mod, Release: true})
}

// Click dispatches a left-button mouse press and release at cell coordinate (x, y).
func (h *Harness) Click(x, y int) {
	h.Dispatch(matrix.MouseEvent{X: x, Y: y, Button: matrix.MouseLeft, Action: matrix.MousePress})
	h.Dispatch(matrix.MouseEvent{X: x, Y: y, Button: matrix.MouseLeft, Action: matrix.MouseRelease})
}

// MoveMouse dispatches a pointer-move [matrix.MouseEvent] at cell coordinate (x, y).
func (h *Harness) MoveMouse(x, y int) {
	h.Dispatch(matrix.MouseEvent{X: x, Y: y, Button: matrix.MouseNone, Action: matrix.MouseMove})
}

// Wheel dispatches a mouse-wheel [matrix.MouseEvent] (such as [matrix.MouseWheelDown]) at (x, y).
func (h *Harness) Wheel(x, y int, action matrix.MouseAction) {
	h.Dispatch(matrix.MouseEvent{X: x, Y: y, Action: action})
}

// Paste dispatches a bracketed [matrix.PasteEvent] containing text.
func (h *Harness) Paste(text string) {
	h.Dispatch(matrix.PasteEvent{Text: text})
}

// Resize updates the simulated terminal dimensions and dispatches a [matrix.ResizeEvent].
func (h *Harness) Resize(w, hgt int) {
	h.term.SetSize(w, hgt)
	h.Dispatch(matrix.ResizeEvent{Width: w, Height: hgt})
}

// Advance moves the deterministic virtual clock forward by d, flushing renders and passive
// effects at each intermediate timer deadline so chained timers and state-reading intervals
// execute identically to a live frame loop.
func (h *Harness) Advance(d time.Duration) {
	if d <= 0 {
		h.clock.Advance(d)
		h.Flush()
		return
	}
	target := h.clock.Now().Add(d)
	const maxSteps = 100_000
	for range maxSteps {
		next, ok := h.clock.NextDeadline()
		if !ok || next.After(target) {
			break
		}
		step := next.Sub(h.clock.Now())
		if step < 0 {
			step = 0
		}
		h.clock.Advance(step)
		h.Flush()
	}
	if rem := target.Sub(h.clock.Now()); rem > 0 {
		h.clock.Advance(rem)
	}
	h.Flush()
}

// WaitFor flushes frames until pred returns true, failing the test if timeout elapses first.
func (h *Harness) WaitFor(pred func() bool, timeout time.Duration) {
	h.tb.Helper()
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for {
		h.Flush()
		if pred() {
			return
		}
		if time.Now().After(deadline) {
			h.tb.Fatalf("utils: WaitFor timed out after %v; screen:\n%s", timeout, h.PlainText())
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// Unmount tears down the mounted root and runs all effect cleanups.
func (h *Harness) Unmount() {
	h.root.Unmount()
}

// Stage is a headless root whose only element is a canvas spanning the terminal's width, for
// tests that put arbitrary cells and images on screen with the [matrix.Buffer] API and assert what
// the terminal makes of them.
type Stage struct {
	// Harness drives the root. It is nil until the first Frame.
	Harness *Harness
	// VT emulates the terminal: Frame, Redraw and Sync feed it everything the root writes.
	VT *VT
	// Buffer is what the canvas shows. It is blitted onto the frame each time the canvas is
	// painted and its height is the height of the canvas; draw into it with the Buffer API.
	Buffer *matrix.Buffer
	// Draw, when set, paints onto the frame after Buffer has been blitted, for content that is
	// produced per frame such as images.
	Draw func(frame *matrix.Buffer, rect matrix.Rect)
	// Cursor is the hardware cursor requested by the canvas.
	Cursor matrix.CursorRequest

	tb   TB
	opts []Option
}

// NewStage returns a stage with a blank Buffer for a terminal emulated by vt, both of vt's size.
// Nothing is rendered until the first [Stage.Frame].
func NewStage(tb TB, vt *VT, opts ...Option) *Stage {
	return &Stage{VT: vt, Buffer: matrix.NewBuffer(vt.W, vt.H), tb: tb, opts: opts}
}

func (s *Stage) element() matrix.Node {
	draw := func(frame *matrix.Buffer, rect matrix.Rect) {
		frame.Blit(s.Buffer, rect.X, rect.Y)
		if s.Draw != nil {
			s.Draw(frame, rect)
		}
	}
	return matrix.Canvas(draw, matrix.Props{
		Style:  matrix.Style{Width: matrix.Pct(100), Height: matrix.Cells(s.Buffer.Height)},
		Cursor: s.Cursor,
	})
}

// Frame renders the canvas (mounting the root the first time) and returns what the root wrote.
func (s *Stage) Frame() string {
	s.tb.Helper()
	if s.Harness == nil {
		s.Harness = Render(s.tb, s.element(), append([]Option{WithSize(s.VT.W, s.VT.H)}, s.opts...)...)
	} else {
		s.Harness.ReRender(s.element())
	}
	return s.Sync()
}

// Redraw makes the root repaint the whole screen, as it does after a resize, and returns what it
// wrote.
func (s *Stage) Redraw() string {
	w, h, _ := s.Harness.Terminal().Size()
	s.Harness.Resize(w, h)
	return s.Sync()
}

// Sync feeds the terminal emulator what the root has written since the last frame and returns it.
func (s *Stage) Sync() string {
	out := s.Harness.Terminal().TakeOutput()
	s.VT.Feed(out)
	return out
}

// Mismatch describes how the terminal differs from the frame the root last rendered, drawn with
// its top row on screen row top: a cell that looks different, a control character the terminal
// was made to execute, or a hardware cursor that is not where Cursor asks ("" when all agree).
func (s *Stage) Mismatch(top int) string {
	frame := s.Harness.Screen()
	if d := s.VT.Diff(frame, top); d != "" {
		return d
	}
	if len(s.VT.Controls) > 0 {
		return fmt.Sprintf("the frame made the terminal execute control characters %q", s.VT.Controls)
	}
	shown := s.ShowsCursor()
	if s.VT.CursorVisible != shown || (shown && (s.VT.X != s.Cursor.X || s.VT.Y != top+s.Cursor.Y)) {
		return fmt.Sprintf("terminal cursor visible=%v at (%d,%d), the canvas requests %+v on screen row %d", s.VT.CursorVisible, s.VT.X, s.VT.Y, s.Cursor, top)
	}
	return ""
}

// ShowsCursor reports whether the last frame shows the hardware cursor: Cursor is active and
// inside both the canvas and the frame.
func (s *Stage) ShowsCursor() bool {
	frame := s.Harness.Screen()
	return s.Cursor.Active && s.Cursor.X < frame.Width && s.Cursor.Y < min(frame.Height, s.Buffer.Height)
}

// Live is a mounted application running its real event loop ([matrix.Root.Run]) on a background
// goroutine against an in-memory [Terminal]. Unlike a [Harness], input arrives as the raw bytes a
// terminal sends and frames are flushed by the loop, so a test waits for what it expects to see.
type Live struct {
	tb     TB
	root   *matrix.Root
	term   *Terminal
	vt     *VT
	fed    int
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

// Run mounts el in a fresh [matrix.Root] and starts its event loop. The loop is stopped when the
// test ends. The startup capability probe is skipped unless [WithProbe] is given.
func Run(tb TB, el matrix.Node, opts ...Option) *Live {
	tb.Helper()
	cfg := harnessConfig{width: 80, height: 24}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	term := cfg.terminal()
	allOpts := []matrix.Option{matrix.WithTerminal(term)}
	if cfg.clock != nil {
		allOpts = append(allOpts, matrix.WithClock(cfg.clock))
	}
	if !cfg.probe {
		allOpts = append(allOpts, matrix.WithoutProbe())
	}
	allOpts = append(allOpts, cfg.rootOpts...)

	root, err := matrix.CreateRoot(allOpts...)
	if err != nil {
		tb.Fatalf("utils.Run: CreateRoot failed: %v", err)
		return nil
	}
	root.Render(el)
	ctx, cancel := context.WithCancel(context.Background())
	w, h, _ := term.Size()
	l := &Live{tb: tb, root: root, term: term, vt: NewVT(w, h), cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(l.done)
		l.err = root.Run(ctx)
	}()
	tb.Cleanup(func() { _ = l.Stop() })
	return l
}

// Root returns the running [*matrix.Root].
func (l *Live) Root() *matrix.Root { return l.root }

// Terminal returns the in-memory [*Terminal] the application runs on.
func (l *Live) Terminal() *Terminal { return l.term }

// Input delivers raw terminal input bytes (typed keys, mouse reports, pastes, terminal replies).
func (l *Live) Input(data string) {
	l.term.PushInput([]byte(data))
}

// Screen returns a [VT] showing everything the application has written so far. The emulator is
// brought up to date on each call and must only be used from the test goroutine.
func (l *Live) Screen() *VT {
	out := l.term.Output()
	if l.fed > len(out) {
		l.fed = 0
	}
	l.vt.Feed(out[l.fed:])
	l.fed = len(out)
	return l.vt
}

// Resize changes the terminal size the way a window resize does.
func (l *Live) Resize(w, h int) {
	l.Screen().Resize(w, h)
	l.term.SetSize(w, h)
}

// WaitFor polls until pred returns true, failing the test if timeout (default 5s) elapses first.
func (l *Live) WaitFor(pred func() bool, timeout time.Duration) {
	l.tb.Helper()
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for !pred() {
		if time.Now().After(deadline) {
			l.tb.Fatalf("utils: WaitFor timed out after %v; screen:\n%s", timeout, l.Screen().Text())
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// WaitText waits until substr is visible on the terminal screen.
func (l *Live) WaitText(substr string) {
	l.tb.Helper()
	l.WaitFor(func() bool { return strings.Contains(l.Screen().Text(), substr) }, 0)
}

// Wait blocks until the event loop returns on its own (the application quit, Ctrl+C was pressed
// twice, or input ended) and returns the error [matrix.Root.Run] returned.
func (l *Live) Wait(timeout time.Duration) error {
	l.tb.Helper()
	select {
	case <-l.done:
	case <-time.After(timeout):
		l.tb.Fatalf("utils: the event loop was still running after %v; screen:\n%s", timeout, l.Screen().Text())
	}
	return l.err
}

// Stop cancels the event loop, waits for it to return, and returns the error
// [matrix.Root.Run] returned (context.Canceled when the loop was still running).
func (l *Live) Stop() error {
	l.cancel()
	<-l.done
	return l.err
}

func parseShortcut(spec string) (matrix.KeyEvent, bool) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return matrix.KeyEvent{}, false
	}
	if utf8.RuneCountInString(spec) == 1 {
		r, _ := utf8.DecodeRuneInString(spec)
		if r == ' ' {
			return matrix.KeyEvent{Key: matrix.KeySpace, Rune: ' '}, true
		}
		return matrix.KeyEvent{Key: matrix.KeyRune, Rune: r}, true
	}

	parts := strings.Split(spec, "+")
	var mod matrix.ModMask
	for _, p := range parts[:len(parts)-1] {
		switch strings.ToLower(strings.TrimSpace(p)) {
		case "ctrl", "control":
			mod |= matrix.ModCtrl
		case "alt", "opt", "option", "meta":
			mod |= matrix.ModAlt
		case "shift":
			mod |= matrix.ModShift
		case "super", "cmd", "command", "win":
			mod |= matrix.ModSuper
		default:
			return matrix.KeyEvent{}, false
		}
	}
	last := strings.TrimSpace(parts[len(parts)-1])
	lower := strings.ToLower(last)
	if lower == "tab" && mod.Has(matrix.ModShift) {
		return matrix.KeyEvent{Key: matrix.KeyBackTab, Mod: mod}, true
	}
	if k, ok := namedKeys[lower]; ok {
		var r rune
		if k == matrix.KeySpace {
			r = ' '
		}
		return matrix.KeyEvent{Key: k, Rune: r, Mod: mod}, true
	}
	if utf8.RuneCountInString(last) == 1 {
		r, _ := utf8.DecodeRuneInString(last)
		if unicode.IsUpper(r) && !mod.Has(matrix.ModShift) {
			mod |= matrix.ModShift
		}
		return matrix.KeyEvent{Key: matrix.KeyRune, Rune: unicode.ToLower(r), Mod: mod}, true
	}
	return matrix.KeyEvent{}, false
}

var namedKeys = map[string]matrix.Key{
	"enter":     matrix.KeyEnter,
	"return":    matrix.KeyEnter,
	"tab":       matrix.KeyTab,
	"backtab":   matrix.KeyBackTab,
	"backspace": matrix.KeyBackspace,
	"esc":       matrix.KeyEscape,
	"escape":    matrix.KeyEscape,
	"space":     matrix.KeySpace,
	"up":        matrix.KeyUp,
	"down":      matrix.KeyDown,
	"left":      matrix.KeyLeft,
	"right":     matrix.KeyRight,
	"home":      matrix.KeyHome,
	"end":       matrix.KeyEnd,
	"pgup":      matrix.KeyPageUp,
	"pageup":    matrix.KeyPageUp,
	"pgdn":      matrix.KeyPageDown,
	"pagedown":  matrix.KeyPageDown,
	"insert":    matrix.KeyInsert,
	"ins":       matrix.KeyInsert,
	"delete":    matrix.KeyDelete,
	"del":       matrix.KeyDelete,
	"f1":        matrix.KeyF1,
	"f2":        matrix.KeyF2,
	"f3":        matrix.KeyF3,
	"f4":        matrix.KeyF4,
	"f5":        matrix.KeyF5,
	"f6":        matrix.KeyF6,
	"f7":        matrix.KeyF7,
	"f8":        matrix.KeyF8,
	"f9":        matrix.KeyF9,
	"f10":       matrix.KeyF10,
	"f11":       matrix.KeyF11,
	"f12":       matrix.KeyF12,
}
