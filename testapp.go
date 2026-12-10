package matrix

import (
	"strings"
	"time"

	ifiber "github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// TestNode is an immutable snapshot of a mounted host layout node returned by
// [TestApp] queries.
type TestNode struct {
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
	Cursor      CursorRequest
	Parent      *TestNode
	Children    []*TestNode
}

func testNodeCopyFields(n *layout.Node) *TestNode {
	return &TestNode{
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

func testNodeFromLayout(n *layout.Node) *TestNode {
	return testNodeFromLayoutParent(n, nil, true)
}

func testNodeFromLayoutParent(n *layout.Node, parent *TestNode, includeParent bool) *TestNode {
	if n == nil {
		return nil
	}
	out := testNodeCopyFields(n)
	if parent != nil {
		out.Parent = parent
	} else if includeParent && n.Parent != nil {
		out.Parent = testNodeFromLayoutParent(n.Parent, nil, false)
	}
	if len(n.Children) > 0 {
		out.Children = make([]*TestNode, len(n.Children))
		for i, ch := range n.Children {
			out.Children[i] = testNodeFromLayoutParent(ch, out, false)
		}
	}
	return out
}

// TestApp drives a Matrix application deterministically in memory without a real TTY.
// By default it installs a [FakeClock] so time-based hooks and springs run cleanly
// without real sleeps.
type TestApp struct {
	engine *Engine
	mem    *term.MemoryTerminal
	clock  *FakeClock
}

// NewTestApp mounts root inside an in-memory terminal of size width x height
// with a deterministic [FakeClock] and performs the initial render.
func NewTestApp(root func(c *Ctx) Node, width, height int, opts ...Option) (*TestApp, error) {
	mem := term.NewMemoryTerminal(width, height)
	fc := NewFakeClock(time.Time{})

	o := DefaultOptions()
	o.EnableDevTools = true
	o.Terminal = mem
	o.Clock = fc
	o.Headless = true
	for _, fn := range opts {
		if fn != nil {
			fn(&o)
		}
	}
	if o.Terminal == nil {
		o.Terminal = mem
	}
	if chosen, ok := o.Clock.(*FakeClock); ok {
		fc = chosen
	} else {
		fc = nil
	}

	eng, err := NewEngine(root, o)
	if err != nil {
		return nil, err
	}
	eng.FlushSync()
	return &TestApp{engine: eng, mem: mem, clock: fc}, nil
}

// Engine returns the underlying [*Engine].
func (a *TestApp) Engine() *Engine { return a.engine }

// Terminal returns the backing [*term.MemoryTerminal].
func (a *TestApp) Terminal() *term.MemoryTerminal { return a.mem }

// Clock returns the [TestApp] deterministic [*FakeClock] (or nil if overridden).
func (a *TestApp) Clock() *FakeClock { return a.clock }

// SendKey injects a synthetic KeyEvent and flushes updates synchronously.
func (a *TestApp) SendKey(ev term.KeyEvent) {
	a.engine.InjectEvent(ev)
	a.engine.FlushSync()
}

// Press injects a simple non-modified special Key (e.g. [term.KeyEnter], [term.KeyTab]).
func (a *TestApp) Press(k term.Key) {
	a.SendKey(term.KeyEvent{Key: k})
}

// Type sends every rune in s sequentially as KeyEvents and flushes.
func (a *TestApp) Type(s string) {
	for _, r := range s {
		if r == ' ' {
			a.engine.InjectEvent(term.KeyEvent{Key: term.KeySpace, Rune: ' '})
		} else {
			a.engine.InjectEvent(term.KeyEvent{Key: term.KeyRune, Rune: r})
		}
		a.engine.FlushSync()
	}
}

// Paste delivers a synthetic bracketed PasteEvent and flushes.
func (a *TestApp) Paste(text string) {
	a.engine.InjectEvent(term.PasteEvent{Text: text})
	a.engine.FlushSync()
}

// SendMouse injects an arbitrary synthetic MouseEvent and flushes.
func (a *TestApp) SendMouse(ev term.MouseEvent) {
	a.engine.InjectEvent(ev)
	a.engine.FlushSync()
}

// Click sends a left mouse press and release at (x, y) and flushes.
func (a *TestApp) Click(x, y int) {
	a.SendMouse(term.MouseEvent{X: x, Y: y, Button: term.MouseLeft, Action: term.MousePress})
	a.SendMouse(term.MouseEvent{X: x, Y: y, Button: term.MouseLeft, Action: term.MouseRelease})
}

// Drag presses left mouse at (x0, y0), drags to (x1, y1), and releases.
func (a *TestApp) Drag(x0, y0, x1, y1 int) {
	a.SendMouse(term.MouseEvent{X: x0, Y: y0, Button: term.MouseLeft, Action: term.MousePress})
	a.SendMouse(term.MouseEvent{X: x1, Y: y1, Button: term.MouseLeft, Action: term.MouseDrag})
	a.SendMouse(term.MouseEvent{X: x1, Y: y1, Button: term.MouseLeft, Action: term.MouseRelease})
}

// Hover moves the mouse pointer to (x, y) and flushes.
func (a *TestApp) Hover(x, y int) {
	a.SendMouse(term.MouseEvent{X: x, Y: y, Action: term.MouseMove})
}

// WheelDown scrolls the mouse wheel down at (x, y).
func (a *TestApp) WheelDown(x, y int) {
	a.SendMouse(term.MouseEvent{X: x, Y: y, Action: term.MouseWheelDown})
}

// WheelUp scrolls the mouse wheel up at (x, y).
func (a *TestApp) WheelUp(x, y int) {
	a.SendMouse(term.MouseEvent{X: x, Y: y, Action: term.MouseWheelUp})
}

// Resize changes the virtual terminal viewport size and flushes.
func (a *TestApp) Resize(w, h int) {
	a.mem.SetSize(w, h)
	a.engine.InjectEvent(term.ResizeEvent{Width: w, Height: h})
	a.engine.FlushSync()
}

// Step advances engine animations by dt and performs one synchronous render frame.
func (a *TestApp) Step(dt time.Duration) {
	a.engine.Step(dt)
}

// AdvanceClock advances the deterministic FakeClock by d, firing timers and springs.
func (a *TestApp) AdvanceClock(d time.Duration) {
	a.engine.AdvanceClock(d)
}

// Flush drains all pending Fiber lanes and passive effects.
func (a *TestApp) Flush() {
	a.engine.FlushSync()
}

// WaitFor repeatedly flushes until pred returns true or timeout elapses.
func (a *TestApp) WaitFor(timeout time.Duration, pred func() bool) bool {
	deadline := time.Now().Add(timeout)
	for {
		a.Flush()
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
func (a *TestApp) Clipboard() string {
	return a.mem.Clipboard()
}

// ScreenText returns the current rendered screen as plain multiline text.
func (a *TestApp) ScreenText() string {
	return a.engine.ScreenBuffer().PlainText()
}

// Contains reports whether substr appears anywhere on the current rendered screen.
func (a *TestApp) Contains(substr string) bool {
	return strings.Contains(a.ScreenText(), substr)
}

// CellAt returns the exact rendered [term.Cell] at (x, y).
func (a *TestApp) CellAt(x, y int) term.Cell {
	return a.engine.ScreenBuffer().At(x, y)
}

// FindByTestID searches the mounted host layout tree (including portals) for testID.
func (a *TestApp) FindByTestID(testID string) *TestNode {
	var found *TestNode
	a.engine.raw.VisitHostNodes(func(n *layout.Node) bool {
		if n.TestID == testID {
			found = testNodeFromLayout(n)
			return false
		}
		return true
	})
	return found
}

// FindAllByTestID returns all mounted host layout nodes matching testID in tree order.
func (a *TestApp) FindAllByTestID(testID string) []*TestNode {
	var out []*TestNode
	a.engine.raw.VisitHostNodes(func(n *layout.Node) bool {
		if n.TestID == testID {
			out = append(out, testNodeFromLayout(n))
		}
		return true
	})
	return out
}

// FindByFocusID locates a mounted host layout node by its FocusID.
func (a *TestApp) FindByFocusID(focusID string) *TestNode {
	var found *TestNode
	a.engine.raw.VisitHostNodes(func(n *layout.Node) bool {
		if n.FocusID == focusID {
			found = testNodeFromLayout(n)
			return false
		}
		return true
	})
	return found
}

// FindByText returns the first mounted host text node whose Text contains substr.
func (a *TestApp) FindByText(substr string) *TestNode {
	var found *TestNode
	a.engine.raw.VisitHostNodes(func(n *layout.Node) bool {
		if n.Kind == layout.KindText && strings.Contains(n.Text, substr) {
			found = testNodeFromLayout(n)
			return false
		}
		return true
	})
	return found
}

// CountFibersNamed counts mounted fibers in the current tree whose display name contains sub.
func (a *TestApp) CountFibersNamed(sub string) int {
	snap := a.engine.raw.FiberTreeSnapshot()
	var walk func(s *ifiber.Snapshot) int
	walk = func(s *ifiber.Snapshot) int {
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
func (a *TestApp) ClickTestID(testID string) bool {
	n := a.FindByTestID(testID)
	if n == nil || n.Rect.Empty() {
		return false
	}
	a.Click(n.Rect.X+n.Rect.W/2, n.Rect.Y+n.Rect.H/2)
	return true
}

// ClickText locates a text node containing substr and clicks the center of its bounding Rect.
func (a *TestApp) ClickText(substr string) bool {
	n := a.FindByText(substr)
	if n == nil || n.Rect.Empty() {
		return false
	}
	a.Click(n.Rect.X+n.Rect.W/2, n.Rect.Y+n.Rect.H/2)
	return true
}

// Close tears down the headless engine cleanly.
func (a *TestApp) Close() {
	a.engine.Quit()
	_ = a.mem.Close()
}
