package matrix

import (
	"context"
	"fmt"
	"time"

	iruntime "github.com/nickheyer/matrix/internal/runtime"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Engine is the lag-proof, multi-goroutine TUI runtime orchestrating terminal I/O,
// concurrent Fiber reconciliation, Flexbox/Grid layout, and zero-alloc ANSI cell diffing.
type Engine struct {
	raw *iruntime.Engine
}

// Run launches the terminal event and render loop until [Engine.Quit] is called or an unrecoverable error occurs.
func (e *Engine) Run() error { return e.raw.Run() }

// RunContext launches the terminal event and render loop and exits cleanly when ctx is canceled.
func (e *Engine) RunContext(ctx context.Context) error { return e.raw.RunContext(ctx) }

// Quit requests a graceful shutdown of the running application.
func (e *Engine) Quit() { e.raw.Quit() }

// FlushSync drains pending Fiber work lanes, runs layout/paint, and flushes passive effects synchronously.
func (e *Engine) FlushSync() { e.raw.FlushSync() }

// Step advances active animations by dt and performs one synchronous frame.
func (e *Engine) Step(dt time.Duration) { e.raw.Step(dt) }

// AdvanceClock advances the engine's deterministic clock (such as [FakeClock]) by d and flushes renders.
func (e *Engine) AdvanceClock(d time.Duration) { e.raw.AdvanceClock(d) }

// InjectEvent pushes a synthetic terminal input event into the engine's event queue.
func (e *Engine) InjectEvent(ev term.Event) { e.raw.InjectEvent(ev) }

// ScreenBuffer returns the current rendered cell buffer.
func (e *Engine) ScreenBuffer() *term.Buffer { return e.raw.ScreenBuffer() }

// WindowSize returns the current terminal viewport rectangle.
func (e *Engine) WindowSize() term.Rect { return e.raw.WindowSize() }

// Capabilities returns the probed terminal capability flags.
func (e *Engine) Capabilities() term.Capabilities { return e.raw.Capabilities() }

// SetTheme switches the active theme and triggers a synchronized full repaint.
func (e *Engine) SetTheme(th *style.Theme) { e.raw.SetTheme(th) }

// Theme returns the currently active theme.
func (e *Engine) Theme() *style.Theme { return e.raw.Theme() }

// SetTitle updates the terminal window title via OSC 2.
func (e *Engine) SetTitle(title string) { e.raw.SetTitle(title) }

// ActiveFocusID returns the FocusID of the currently focused element, or "".
func (e *Engine) ActiveFocusID() string { return e.raw.ActiveFocusID() }

// SetFocus moves keyboard focus to the element with the given FocusID.
func (e *Engine) SetFocus(id string) { e.raw.SetFocus(id) }

// MoveFocus shifts keyboard focus geometrically in direction dir.
func (e *Engine) MoveFocus(dir FocusDirection) bool { return e.raw.MoveFocus(dir) }

// ToggleDevTools opens or closes the in-process DevTools overlay.
func (e *Engine) ToggleDevTools() { e.raw.ToggleDevTools() }

// DevToolsOpen reports whether the in-process DevTools overlay is currently open.
func (e *Engine) DevToolsOpen() bool { return e.raw.DevToolsOpen() }

// SetPaintFlashing enables or disables damage-region paint flashing in the renderer.
func (e *Engine) SetPaintFlashing(enabled bool) { e.raw.SetPaintFlashing(enabled) }

// PaintFlashing reports whether damage-region paint flashing is enabled.
func (e *Engine) PaintFlashing() bool { return e.raw.PaintFlashing() }

// SetCommitProfiling enables or disables per-commit Fiber flamegraph recording.
func (e *Engine) SetCommitProfiling(enabled bool) { e.raw.SetCommitProfiling(enabled) }

// SetHighlightRect highlights rect in the rendered frame for inspector overlays.
func (e *Engine) SetHighlightRect(r *term.Rect) { e.raw.SetHighlightRect(r) }

// MetricsSnapshot returns an immutable snapshot of live engine performance telemetry.
func (e *Engine) MetricsSnapshot() MetricsSnapshot {
	return metricsSnapshotFromInternal(e.raw.MetricsSnapshot())
}

// soleOptions resolves the optional Options argument of Run, RunContext and NewEngine.
func soleOptions(fn string, opts []Options) (Options, error) {
	switch len(opts) {
	case 0:
		return DefaultOptions(), nil
	case 1:
		return opts[0], nil
	}
	return Options{}, fmt.Errorf("matrix: %s accepts at most one Options value, got %d (combine settings with functional options instead)", fn, len(opts))
}

// Run launches a Matrix TUI application with the given root component and optional [Options]
// struct (at most one; passing several is an error).
// When built with `-tags devtools` and `$MATRIX_DEVTOOLS_ATTACH` is set, Run attaches to
// the target DevTools socket as an out-of-process inspector TUI instead.
func Run(root func(c *Ctx) Node, opts ...Options) error {
	o, err := soleOptions("Run", opts)
	if err != nil {
		return err
	}
	if handled, attachErr := maybeAttachDevTools(context.Background(), o); handled {
		return attachErr
	}
	eng, err := NewEngine(root, o)
	if err != nil {
		return err
	}
	return eng.Run()
}

// RunWith launches a Matrix TUI application configured with ergonomic functional options.
func RunWith(root func(c *Ctx) Node, opts ...Option) error {
	return Run(root, BuildOptions(opts...))
}

// RunContext launches a Matrix TUI application with the given root component and cancels
// cleanly when ctx is done. It takes at most one Options value, like Run.
func RunContext(ctx context.Context, root func(c *Ctx) Node, opts ...Options) error {
	o, err := soleOptions("RunContext", opts)
	if err != nil {
		return err
	}
	if handled, attachErr := maybeAttachDevTools(ctx, o); handled {
		return attachErr
	}
	eng, err := NewEngine(root, o)
	if err != nil {
		return err
	}
	return eng.RunContext(ctx)
}

// RunWithContext launches a Matrix TUI application configured with functional options
// and cancels cleanly when ctx is done.
func RunWithContext(ctx context.Context, root func(c *Ctx) Node, opts ...Option) error {
	return RunContext(ctx, root, BuildOptions(opts...))
}

// NewEngine creates a Matrix runtime Engine without immediately starting the terminal loop.
// It takes at most one Options value, like Run.
func NewEngine(root func(c *Ctx) Node, opts ...Options) (*Engine, error) {
	o, err := soleOptions("NewEngine", opts)
	if err != nil {
		return nil, err
	}
	raw, err := iruntime.NewEngine(root, o.toInternal())
	if err != nil {
		return nil, err
	}
	return &Engine{raw: raw}, nil
}

// NewEngineWith creates a Matrix runtime Engine configured with functional options.
func NewEngineWith(root func(c *Ctx) Node, opts ...Option) (*Engine, error) {
	return NewEngine(root, BuildOptions(opts...))
}
