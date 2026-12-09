package devtools

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/runtime"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func mountBody(t *testing.T, data func() devToolsData) (*runtime.Engine, *term.MemoryTerminal, func(func())) {
	t.Helper()
	mem := term.NewMemoryTerminal(100, 24)
	opts := runtime.DefaultOptions()
	opts.Terminal = mem
	opts.Headless = true
	opts.DisableProbe = true
	var bump func(func(int) int)
	eng, err := runtime.NewEngine(func(c *matrix.Ctx) matrix.Node {
		_, set := matrix.UseStateFunc(c, 0)
		bump = set
		return matrix.Box(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.FC(devToolsBodyComponent, data()))
	}, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Quit)
	eng.FlushSync()
	rerender := func(change func()) {
		change()
		bump(func(v int) int { return v + 1 })
		eng.FlushSync()
	}
	return eng, mem, rerender
}

func key(eng *runtime.Engine, ev term.KeyEvent) {
	eng.InjectEvent(ev)
	eng.FlushSync()
}

// The highlight on the inspected application follows the selected node when the tree is
// refreshed under an unchanged selection: the node moved, or the row now holds another node.
func TestDevToolsHighlightFollowsTheSelectedNode(t *testing.T) {
	rect := term.Rect{X: 1, Y: 1, W: 10, H: 2}
	id := uint64(7)
	var calls []*term.Rect
	data := func() devToolsData {
		r := rect
		return devToolsData{
			tree:         &inspectNode{ID: id, Name: "App", Rect: &r},
			setHighlight: func(r *term.Rect) { calls = append(calls, r) },
		}
	}
	eng, _, rerender := mountBody(t, data)
	key(eng, term.KeyEvent{Key: term.KeyRune, Rune: '2'}) // the tree tab: row 0 is selected
	last := func() *term.Rect {
		t.Helper()
		if len(calls) == 0 {
			t.Fatalf("no highlight was ever set")
		}
		return calls[len(calls)-1]
	}
	if r := last(); r == nil || *r != rect {
		t.Fatalf("highlight after opening the tree tab = %v, want %v", r, rect)
	}

	// Same row, same node, new place.
	n := len(calls)
	rerender(func() { rect = term.Rect{X: 5, Y: 3, W: 20, H: 4} })
	if r := last(); len(calls) == n || r == nil || *r != rect {
		t.Fatalf("the node moved to %v but the highlight is still %v", rect, r)
	}
	// Same row and place, another node: set again (the application may have cleared it).
	n = len(calls)
	rerender(func() { id = 8 })
	if r := last(); len(calls) == n || r == nil || *r != rect {
		t.Fatalf("another node took the selected row and the highlight was not set again (%v)", r)
	}
	// Nothing changed: nothing sent.
	n = len(calls)
	rerender(func() {})
	if len(calls) != n {
		t.Fatalf("an unchanged selection sent %d more highlight calls", len(calls)-n)
	}
	// Leaving the tab clears it.
	key(eng, term.KeyEvent{Key: term.KeyRune, Rune: '1'})
	if r := last(); r != nil {
		t.Fatalf("highlight still %v after leaving the tree tab", r)
	}
}

// Down in the flamegraph stops at its deepest row, so Up comes back at once.
func TestDevToolsFlameScrollStopsAtTheDeepestRow(t *testing.T) {
	chain := &runtime.FlameNode{ID: 1, Name: "Root", TreeTime: 4000, SelfTime: 1000, DidRender: true}
	cur := chain
	for i := 0; i < 3; i++ { // depths 1..3
		ch := &runtime.FlameNode{ID: uint64(i + 2), Name: "Child", TreeTime: int64(3000 - i*1000), SelfTime: 1000, DidRender: true}
		cur.Children = []*runtime.FlameNode{ch}
		cur = ch
	}
	if flameDepth(chain, 0) != 3 || flameDepth(nil, 0) != 0 {
		t.Fatalf("flameDepth = %d, want 3", flameDepth(chain, 0))
	}
	data := func() devToolsData {
		return devToolsData{metrics: runtime.MetricsSnapshot{Commits: []runtime.CommitRecord{{Seq: 1, Timestamp: time.Unix(0, 0), Total: 4000, Root: chain}}}}
	}
	eng, _, _ := mountBody(t, data)
	key(eng, term.KeyEvent{Key: term.KeyRune, Rune: '3'})
	top := eng.ScreenBuffer().PlainText()
	for i := 0; i < 3; i++ {
		key(eng, term.KeyEvent{Key: term.KeyDown})
	}
	bottom := eng.ScreenBuffer().PlainText()
	if bottom == top {
		t.Fatalf("test setup: scrolling the flamegraph changes nothing:\n%s", top)
	}
	for i := 0; i < 40; i++ {
		key(eng, term.KeyEvent{Key: term.KeyDown})
	}
	if got := eng.ScreenBuffer().PlainText(); got != bottom {
		t.Fatalf("pressing Down at the deepest row changed the view")
	}
	key(eng, term.KeyEvent{Key: term.KeyUp})
	if got := eng.ScreenBuffer().PlainText(); got == bottom {
		t.Fatalf("one Up after many Downs at the bottom did not scroll back: the scroll position ran past the deepest row")
	}
	for i := 0; i < 2; i++ {
		key(eng, term.KeyEvent{Key: term.KeyUp})
	}
	if got := eng.ScreenBuffer().PlainText(); got != top {
		t.Fatalf("three Ups did not return to the top:\n%s\nwant:\n%s", got, top)
	}
}
