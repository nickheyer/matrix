package matrixtest

import (
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/internal/bridge"
	ifiber "github.com/nickheyer/matrix/internal/fiber"
	ilayout "github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Node is an immutable snapshot of a mounted host layout node returned by [Harness] queries.
type Node struct {
	ID          uint64
	TestID      string
	FocusID     string
	Text        string
	Style       style.Style
	Rect        term.Rect
	ContentRect term.Rect
	ClipRect    term.Rect
	ContentW    int
	ContentH    int
	Truncated   bool
	Cursor      matrix.CursorRequest
	Parent      *Node
	Children    []*Node
}

func nodeCopyFields(n *ilayout.Node) *Node {
	return &Node{
		ID:          n.ID,
		TestID:      n.TestID,
		FocusID:     n.FocusID,
		Text:        n.Text,
		Style:       n.Style,
		Rect:        n.Rect,
		ContentRect: n.ContentRect,
		ClipRect:    n.ClipRect,
		ContentW:    n.ContentW,
		ContentH:    n.ContentH,
		Truncated:   n.Truncated,
		Cursor:      n.Cursor,
	}
}

func nodeFromInternal(n *ilayout.Node) *Node {
	return nodeFromInternalParent(n, nil, true)
}

func nodeFromInternalParent(n *ilayout.Node, parent *Node, includeParent bool) *Node {
	if n == nil {
		return nil
	}
	out := nodeCopyFields(n)
	if parent != nil {
		out.Parent = parent
	} else if includeParent && n.Parent != nil {
		out.Parent = nodeFromInternalParent(n.Parent, nil, false)
	}
	if len(n.Children) > 0 {
		out.Children = make([]*Node, len(n.Children))
		for i, ch := range n.Children {
			out.Children[i] = nodeFromInternalParent(ch, out, false)
		}
	}
	return out
}

// Harness drives a complete Matrix application deterministically in-memory without a real TTY.
// By default it installs a deterministic FakeClock so time-based Hooks (UseInterval, UseDebounce,
// UseThrottle, UseSpring, and keymap chords) run without real sleeps or flakiness.
type Harness struct {
	engine *matrix.Engine
	mem    *term.MemoryTerminal
	clock  *matrix.FakeClock
}

// New mounts rootFn inside an in-memory terminal of size width x height with a deterministic
// FakeClock and performs the initial render.
func New(rootFn func(c *matrix.Ctx) matrix.Node, width, height int) (*Harness, error) {
	return NewWithOptions(rootFn, width, height)
}

// NewWithOptions mounts rootFn inside an in-memory terminal of size width x height, applying
// any additional matrix.Option overrides (for example matrix.WithTheme or matrix.WithClock).
func NewWithOptions(rootFn func(c *matrix.Ctx) matrix.Node, width, height int, optFns ...matrix.Option) (*Harness, error) {
	mem := term.NewMemoryTerminal(width, height)
	fc := matrix.NewFakeClock(time.Time{})

	opts := devtools.Attach(matrix.DefaultOptions())
	opts.Terminal = mem
	opts.Clock = fc
	opts.Headless = true
	for _, fn := range optFns {
		if fn != nil {
			fn(&opts)
		}
	}
	if opts.Terminal == nil {
		opts.Terminal = mem
	}
	if chosen, ok := opts.Clock.(*matrix.FakeClock); ok {
		fc = chosen
	} else {
		fc = nil
	}

	eng, err := matrix.NewEngine(rootFn, opts)
	if err != nil {
		return nil, err
	}
	eng.FlushSync()
	return &Harness{engine: eng, mem: mem, clock: fc}, nil
}

// Engine exposes the underlying [matrix.Engine] for assertions and DevTools inspection.
func (h *Harness) Engine() *matrix.Engine { return h.engine }

// Terminal exposes the backing MemoryTerminal.
func (h *Harness) Terminal() *term.MemoryTerminal { return h.mem }

// Clock returns the Harness's deterministic FakeClock (or nil if overridden with a custom Clock).
func (h *Harness) Clock() *matrix.FakeClock { return h.clock }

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

// Drag presses left mouse at (x0, y0), drags to (x1, y1), and releases.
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

// Step advances the engine animations by dt and performs one render frame.
func (h *Harness) Step(dt time.Duration) {
	h.engine.Step(dt)
}

// AdvanceClock deterministically advances the Harness FakeClock by d, firing all due timers
// (UseInterval, UseDebounce, UseThrottle, keymap chords) in chronological order, stepping
// UseSpring animations smoothly at frame intervals, and flushing all renders & passive effects.
func (h *Harness) AdvanceClock(d time.Duration) {
	h.engine.AdvanceClock(d)
}

// Flush drains all pending Fiber lanes and passive effects.
func (h *Harness) Flush() {
	h.engine.FlushSync()
}

// WaitFor repeatedly flushes until pred returns true or timeout elapses.
// Useful for waiting on genuine background goroutines (UseAsync, UseResource, UseStream).
func (h *Harness) WaitFor(timeout time.Duration, pred func() bool) bool {
	deadline := time.Now().Add(timeout)
	for {
		h.Flush()
		if pred() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// Clipboard returns the current text stored in the simulated terminal clipboard.
func (h *Harness) Clipboard() string {
	return h.mem.Clipboard()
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
func (h *Harness) FindByTestID(testID string) *Node {
	var found *Node
	bridge.VisitHostNodes(h.engine, func(n *ilayout.Node) bool {
		if n.TestID == testID {
			found = nodeFromInternal(n)
			return false
		}
		return true
	})
	return found
}

// FindAllByTestID returns all mounted host layout nodes matching testID in tree order.
func (h *Harness) FindAllByTestID(testID string) []*Node {
	var out []*Node
	bridge.VisitHostNodes(h.engine, func(n *ilayout.Node) bool {
		if n.TestID == testID {
			out = append(out, nodeFromInternal(n))
		}
		return true
	})
	return out
}

// FindByText returns the first mounted host text node whose Text contains substr.
func (h *Harness) FindByText(substr string) *Node {
	var found *Node
	bridge.VisitHostNodes(h.engine, func(n *ilayout.Node) bool {
		if n.Kind == ilayout.KindText && strings.Contains(n.Text, substr) {
			found = nodeFromInternal(n)
			return false
		}
		return true
	})
	return found
}

// FindAllByText returns every mounted host text node whose Text contains substr, in tree order.
func (h *Harness) FindAllByText(substr string) []*Node {
	var out []*Node
	bridge.VisitHostNodes(h.engine, func(n *ilayout.Node) bool {
		if n.Kind == ilayout.KindText && strings.Contains(n.Text, substr) {
			out = append(out, nodeFromInternal(n))
		}
		return true
	})
	return out
}

// CountFibersNamed counts mounted fibers in the current tree whose display name contains sub.
func (h *Harness) CountFibersNamed(sub string) int {
	snap := bridge.FiberTreeSnapshot(h.engine)
	var walk func(s *ifiber.FiberSnapshot) int
	walk = func(s *ifiber.FiberSnapshot) int {
		if s == nil {
			return 0
		}
		n := 0
		if strings.Contains(s.Name, sub) {
			n++
		}
		for _, ch := range s.Children {
			n += walk(ch)
		}
		return n
	}
	return walk(snap)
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

// ClickText locates a text node containing substr and clicks the center of its bounding Rect.
func (h *Harness) ClickText(substr string) bool {
	n := h.FindByText(substr)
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
