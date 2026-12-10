package devtools

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func mountBody(t *testing.T, data func() devToolsData) (*matrix.Engine, *term.MemoryTerminal, func(func())) {
	t.Helper()
	mem := term.NewMemoryTerminal(100, 24)
	opts := matrix.DefaultOptions()
	opts.Terminal = mem
	opts.Headless = true
	opts.DisableProbe = true
	var bump func(func(int) int)
	eng, err := matrix.NewEngine(func(c *matrix.Ctx) matrix.Node {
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

func key(eng *matrix.Engine, ev term.KeyEvent) {
	eng.InjectEvent(ev)
	eng.FlushSync()
}

// Down in the flamegraph stops at its deepest row, so Up comes back at once.
func TestDevToolsFlameScrollStopsAtTheDeepestRow(t *testing.T) {
	chain := &matrix.FlameNode{ID: 1, Name: "Root", TreeTime: 4000, SelfTime: 1000, DidRender: true}
	cur := chain
	for i := 0; i < 3; i++ { // depths 1..3
		ch := &matrix.FlameNode{ID: uint64(i + 2), Name: "Child", TreeTime: int64(3000 - i*1000), SelfTime: 1000, DidRender: true}
		cur.Children = []*matrix.FlameNode{ch}
		cur = ch
	}
	if flameDepth(chain, 0) != 3 || flameDepth(nil, 0) != 0 {
		t.Fatalf("flameDepth = %d, want 3", flameDepth(chain, 0))
	}
	data := func() devToolsData {
		return devToolsData{metrics: matrix.MetricsSnapshot{Commits: []matrix.CommitRecord{{Seq: 1, Timestamp: time.Unix(0, 0), Total: 4000, Root: chain}}}}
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
