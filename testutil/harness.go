package testutil

import (
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/fiber"
	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/runtime"
	"github.com/nickheyer/matrix/term"
)

// Harness drives a complete Matrix application deterministically in-memory without a real TTY.
type Harness struct {
	engine *runtime.Engine
	mem    *term.MemoryTerminal
}

// New mounts rootFn inside an in-memory terminal of size width x height and performs the initial render.
func New(rootFn func(c *matrix.Ctx) matrix.Node, width, height int) (*Harness, error) {
	mem := term.NewMemoryTerminal(width, height)
	opts := devtools.Attach(runtime.DefaultOptions())
	opts.Terminal = mem
	opts.Headless = true

	eng, err := runtime.NewEngine(rootFn, opts)
	if err != nil {
		return nil, err
	}
	eng.FlushSync()
	return &Harness{engine: eng, mem: mem}, nil
}

// Engine exposes the underlying runtime Engine for assertions and DevTools inspection.
func (h *Harness) Engine() *runtime.Engine { return h.engine }

// Terminal exposes the backing MemoryTerminal.
func (h *Harness) Terminal() *term.MemoryTerminal { return h.mem }

// SendKey injects a synthetic KeyEvent and flushes updates synchronously.
func (h *Harness) SendKey(ev term.KeyEvent) {
	h.engine.InjectEvent(ev)
	h.engine.FlushSync()
}

// Press injects a simple non-modified special Key (e.g., term.KeyEnter, term.KeyTab, term.KeyF12).
func (h *Harness) Press(k term.Key) {
	h.SendKey(term.KeyEvent{Key: k})
}

// Type types every rune in s sequentially as KeyEvents and flushes.
func (h *Harness) Type(s string) {
	for _, r := range s {
		if r == ' ' {
			h.engine.InjectEvent(term.KeyEvent{Key: term.KeySpace, Rune: ' '})
		} else {
			h.engine.InjectEvent(term.KeyEvent{Key: term.KeyRune, Rune: r})
		}
		h.engine.FlushSync()
	}
}

// Paste delivers a synthetic bracketed PasteEvent and flushes.
func (h *Harness) Paste(text string) {
	h.engine.InjectEvent(term.PasteEvent{Text: text})
	h.engine.FlushSync()
}

// Click sends a left mouse press + release at (x, y) and flushes.
func (h *Harness) Click(x, y int) {
	h.engine.InjectEvent(term.MouseEvent{X: x, Y: y, Button: term.MouseLeft, Action: term.MousePress})
	h.engine.FlushSync()
	h.engine.InjectEvent(term.MouseEvent{X: x, Y: y, Button: term.MouseLeft, Action: term.MouseRelease})
	h.engine.FlushSync()
}

// Drag presses left mouse at (x0, y0), drags through intermediate points to (x1, y1), and releases.
func (h *Harness) Drag(x0, y0, x1, y1 int) {
	h.engine.InjectEvent(term.MouseEvent{X: x0, Y: y0, Button: term.MouseLeft, Action: term.MousePress})
	h.engine.FlushSync()
	h.engine.InjectEvent(term.MouseEvent{X: x1, Y: y1, Button: term.MouseLeft, Action: term.MouseDrag})
	h.engine.FlushSync()
	h.engine.InjectEvent(term.MouseEvent{X: x1, Y: y1, Button: term.MouseLeft, Action: term.MouseRelease})
	h.engine.FlushSync()
}

// Hover moves the mouse pointer to (x, y) and flushes.
func (h *Harness) Hover(x, y int) {
	h.engine.InjectEvent(term.MouseEvent{X: x, Y: y, Action: term.MouseMove})
	h.engine.FlushSync()
}

// WheelDown scrolls the mouse wheel down at (x, y).
func (h *Harness) WheelDown(x, y int) {
	h.engine.InjectEvent(term.MouseEvent{X: x, Y: y, Action: term.MouseWheelDown})
	h.engine.FlushSync()
}

// WheelUp scrolls the mouse wheel up at (x, y).
func (h *Harness) WheelUp(x, y int) {
	h.engine.InjectEvent(term.MouseEvent{X: x, Y: y, Action: term.MouseWheelUp})
	h.engine.FlushSync()
}

// Resize changes the virtual terminal viewport size and flushes.
func (h *Harness) Resize(w, hgt int) {
	h.mem.SetSize(w, hgt)
	h.engine.InjectEvent(term.ResizeEvent{Width: w, Height: hgt})
	h.engine.FlushSync()
}

// Step advances the engine clock by dt (useful for testing UseSpring animations).
func (h *Harness) Step(dt time.Duration) {
	h.engine.Step(dt)
}

// Flush drains all pending Fiber lanes and passive effects.
func (h *Harness) Flush() {
	h.engine.FlushSync()
}

// ScreenText returns the current rendered screen as plain multiline text.
func (h *Harness) ScreenText() string {
	return h.engine.ScreenBuffer().PlainText()
}

// Contains reports whether substr appears anywhere on the current rendered screen.
func (h *Harness) Contains(substr string) bool {
	return strings.Contains(h.ScreenText(), substr)
}

// CellAt returns the exact rendered Cell (glyph, FG, BG, attrs) at (x, y).
func (h *Harness) CellAt(x, y int) term.Cell {
	return h.engine.ScreenBuffer().At(x, y)
}

// FindByTestID searches the mounted host layout tree (including portals) for a matching TestID.
func (h *Harness) FindByTestID(testID string) *layout.Node {
	snap := h.engine.FiberTreeSnapshot()
	return findTestIDInSnap(snap, testID)
}

// ClickTestID locates a node by TestID and clicks the center of its bounding Rect.
func (h *Harness) ClickTestID(testID string) bool {
	n := h.FindByTestID(testID)
	if n == nil || n.Rect.Empty() {
		return false
	}
	cx := n.Rect.X + n.Rect.W/2
	cy := n.Rect.Y + n.Rect.H/2
	h.Click(cx, cy)
	return true
}

// Close tears down the headless engine cleanly.
func (h *Harness) Close() {
	h.engine.Quit()
	_ = h.mem.Close()
}

func findTestIDInSnap(s *fiber.FiberSnapshot, id string) *layout.Node {
	if s == nil {
		return nil
	}
	if s.Rect != nil && s.Rect.TestID == id {
		return s.Rect
	}
	for _, ch := range s.Children {
		if found := findTestIDInSnap(ch, id); found != nil {
			return found
		}
	}
	return nil
}
