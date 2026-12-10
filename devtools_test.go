//go:build devtools

package matrix

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func TestDevToolsOverlayPerfDragCloseHookViewerAndFlamegraph(t *testing.T) {
	if !DevToolsBuiltIn() {
		t.Fatal("expected DevToolsBuiltIn() == true under -tags devtools")
	}

	var setLabel func(string)
	h, err := NewTestApp(func(c *Ctx) Node {
		label, sl := UseState(c, "hello-hooks")
		setLabel = sl
		_ = UseRef(c, 123)
		return Box(
			HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			Text(label),
		)
	}, 100, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Toggle F12 DevTools live overlay and verify Perf metrics fit cleanly without clipping.
	h.Press(term.KeyF12)
	if !h.Engine().DevToolsOpen() || !h.Contains("Matrix DevTools") {
		t.Fatalf("expected F12 DevTools overlay to open, got:\n%s", h.ScreenText())
	}
	for _, want := range []string{"P50", "CACHE", "Tot", "Goroutines", "MB", "Bailed", "Paint Flash"} {
		if !h.Contains(want) {
			t.Fatalf("expected unclipped DevTools metric %q, got:\n%s", want, h.ScreenText())
		}
	}

	// Drag floating panel by dragbar.
	panelBefore := h.FindByTestID("devtools-panel")
	dragBar := h.FindByTestID("devtools-dragbar")
	if panelBefore == nil || dragBar == nil {
		t.Fatalf("expected devtools-panel and devtools-dragbar nodes")
	}
	origX, origY := panelBefore.Rect.X, panelBefore.Rect.Y
	barX, barY := dragBar.Rect.X+5, dragBar.Rect.Y
	h.Drag(barX, barY, barX-5, barY-4)
	panelAfter := h.FindByTestID("devtools-panel")
	if panelAfter.Rect.X >= origX && panelAfter.Rect.Y >= origY {
		t.Fatalf("expected DevTools panel to move when dragged: before=(%d,%d) after=(%d,%d)",
			origX, origY, panelAfter.Rect.X, panelAfter.Rect.Y)
	}

	// Trigger a commit so Commit Flamegraph captures it.
	setLabel("updated-hooks")
	h.Flush()

	// Switch to [2] Fiber Tree tab and walk down to our user component to see live Hook values.
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '2'})
	foundHooks := false
	for i := 0; i < 6; i++ {
		if h.Contains("updated-hooks") && h.Contains("State") && h.Contains("123") {
			foundHooks = true
			break
		}
		h.Press(term.KeyDown)
	}
	if !foundHooks {
		t.Fatalf("expected Live Hook State Viewer to display State 'updated-hooks' and Ref 123:\n%s", h.ScreenText())
	}

	// Switch to [3] Commit Flamegraph tab and verify commit bar & header render.
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '3'})
	txt := h.ScreenText()
	if !strings.Contains(txt, "Commit #") || !strings.Contains(txt, "HostRoot") {
		t.Fatalf("expected Commit Flamegraph header and HostRoot bar:\n%s", txt)
	}
	if strings.Contains(txt, " Box (") {
		t.Fatalf("expected raw Box layout wrappers collapsed in Flamegraph:\n%s", txt)
	}

	// DevTools' own 50ms polling interval must NOT pollute Commit Flamegraph history while idle.
	beforeCommits := len(h.Engine().MetricsSnapshot().Commits)
	h.AdvanceClock(500 * time.Millisecond)
	afterCommits := len(h.Engine().MetricsSnapshot().Commits)
	if afterCommits != beforeCommits {
		t.Fatalf("DevTools self-ticks should not record spurious app commits: before=%d after=%d", beforeCommits, afterCommits)
	}

	// Close button inside dragbar closes DevTools cleanly.
	if !h.ClickTestID("devtools-close") {
		t.Fatal("devtools-close button not found")
	}
	if h.Engine().DevToolsOpen() {
		t.Fatal("expected clicking × button to close DevTools overlay")
	}
}

func dtMemoLeaf(c *Ctx, n int) Node {
	return Text(fmt.Sprintf("memo-leaf=%d", n))
}

func TestDevToolsAllTabsInteractionsAndSlowRenders(t *testing.T) {
	var setBump func(int)

	app := func(c *Ctx) Node {
		bump, sb := UseState(c, 0)
		triggerSlow, ss := UseState(c, false)
		setBump = sb

		_ = UseRef(c, "ref-v")
		_ = UseMemo(c, func() int { return bump * 2 }, bump)
		UseEffect(c, func() Cleanup { return nil }, OnMount)
		UseLayoutEffect(c, func() Cleanup { return nil }, OnMount)

		UseKey(c, func(ev *SyntheticKeyEvent) {
			if ev.Key == term.KeyRune && ev.Rune == 's' {
				ss(!triggerSlow)
			}
		})

		if triggerSlow {
			time.Sleep(10 * time.Millisecond)
		} else if bump == 1 {
			time.Sleep(2 * time.Millisecond)
		}

		return StrictMode(
			Col(
				HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
				Text(fmt.Sprintf("bump=%d", bump)),
				Memo(dtMemoLeaf, 1, func(a, b int) bool { return a == b }),
				Offscreen(ActivityHidden, Text("hidden-node")),
			),
		)
	}

	h, err := NewTestApp(app, 100, 26)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	h.Press(term.KeyF12)
	if !h.Engine().DevToolsOpen() {
		t.Fatal("expected DevTools open")
	}

	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '3'})
	if !h.Contains("Commit #") {
		t.Fatalf("expected Flamegraph commit view, got:\n%s", h.ScreenText())
	}

	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '4'})
	if !h.Contains("Zero slow renders") {
		t.Fatalf("expected zero slow renders message, got:\n%s", h.ScreenText())
	}

	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '1'})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'f'})
	if !h.Engine().PaintFlashing() {
		t.Fatal("expected 'f' to enable PaintFlashing")
	}
	h.AdvanceClock(60 * time.Millisecond)
	if !h.ClickTestID("devtools-paint-flash") {
		t.Fatal("devtools-paint-flash not found")
	}
	if h.Engine().PaintFlashing() {
		t.Fatal("expected clicking Paint Flash toggle to disable PaintFlashing")
	}

	setBump(1)
	h.Flush()
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 's'})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 's'})
	setBump(2)
	h.Flush()
	h.AdvanceClock(60 * time.Millisecond)

	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '2'})
	sawStrict, sawHidden, sawHooks := false, false, false
	for i := 0; i < 14; i++ {
		txt := h.ScreenText()
		if strings.Contains(txt, "STRICT") {
			sawStrict = true
		}
		if strings.Contains(txt, "HIDDEN") {
			sawHidden = true
		}
		if strings.Contains(txt, "LayoutEffect") && strings.Contains(txt, "Effect") {
			sawHooks = true
		}
		h.Press(term.KeyDown)
	}
	if !sawStrict || !sawHidden || !sawHooks {
		t.Fatalf("expected Tree inspector to show strict=%v hidden=%v hooks=%v\n%s", sawStrict, sawHidden, sawHooks, h.ScreenText())
	}

	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '3'})
	if !h.Contains("Commit #") {
		t.Fatalf("expected Flamegraph commit header:\n%s", h.ScreenText())
	}
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '['})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: ']'})
	h.ClickText("◀")
	h.ClickText("▶")
	h.Press(term.KeyDown)
	h.Press(term.KeyUp)

	if fg := h.FindByTestID("devtools-flamegraph"); fg != nil && !fg.Rect.Empty() {
		h.WheelDown(fg.Rect.X+1, fg.Rect.Y)
		h.WheelUp(fg.Rect.X+1, fg.Rect.Y)
		h.Click(fg.Rect.X+2, fg.Rect.Y)
		if !h.Contains("<HostRoot>") {
			t.Fatalf("expected clicking flame bar to show selection details:\n%s", h.ScreenText())
		}
	} else {
		t.Fatal("devtools-flamegraph not found")
	}

	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '4'})
	if !h.Contains("▲") {
		t.Fatalf("expected slow render entry on Slow tab:\n%s", h.ScreenText())
	}

	if panel := h.FindByTestID("devtools-panel"); panel != nil {
		h.Drag(panel.Rect.X+2, panel.Rect.Y, panel.Rect.X-4, panel.Rect.Y-2)
	}
	h.Resize(50, 14)
	h.Press(term.KeyEscape)
	if h.Engine().DevToolsOpen() {
		t.Fatal("expected Esc to close DevTools")
	}
}

func mountBody(t *testing.T, data func() devToolsData) (*Engine, *term.MemoryTerminal, func(func())) {
	t.Helper()
	mem := term.NewMemoryTerminal(100, 24)
	opts := DefaultOptions()
	opts.Terminal = mem
	opts.Headless = true
	opts.DisableProbe = true
	var bump func(func(int) int)
	eng, err := NewEngine(func(c *Ctx) Node {
		_, set := UseStateFunc(c, 0)
		bump = set
		return Box(HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			FC(devToolsBodyComponent, data()))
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
	_ = rerender
	return eng, mem, rerender
}

func TestDevToolsFlameScrollStopsAtTheDeepestRow(t *testing.T) {
	chain := &FlameNode{ID: 1, Name: "Root", TreeTime: 4000, SelfTime: 1000, DidRender: true}
	cur := chain
	for i := 0; i < 3; i++ {
		ch := &FlameNode{ID: uint64(i + 2), Name: "Child", TreeTime: int64(3000 - i*1000), SelfTime: 1000, DidRender: true}
		cur.Children = []*FlameNode{ch}
		cur = ch
	}
	if flameDepth(chain, 0) != 3 || flameDepth(nil, 0) != 0 {
		t.Fatalf("flameDepth = %d, want 3", flameDepth(chain, 0))
	}
	data := func() devToolsData {
		return devToolsData{metrics: MetricsSnapshot{Commits: []CommitRecord{{Seq: 1, Timestamp: time.Unix(0, 0), Total: 4000, Root: chain}}}}
	}
	eng, _, _ := mountBody(t, data)
	keyEv := func(ev term.KeyEvent) {
		eng.InjectEvent(ev)
		eng.FlushSync()
	}
	keyEv(term.KeyEvent{Key: term.KeyRune, Rune: '3'})
	top := eng.ScreenBuffer().PlainText()
	for i := 0; i < 3; i++ {
		keyEv(term.KeyEvent{Key: term.KeyDown})
	}
	bottom := eng.ScreenBuffer().PlainText()
	if bottom == top {
		t.Fatalf("test setup: scrolling the flamegraph changes nothing:\n%s", top)
	}
	for i := 0; i < 40; i++ {
		keyEv(term.KeyEvent{Key: term.KeyDown})
	}
	if got := eng.ScreenBuffer().PlainText(); got != bottom {
		t.Fatalf("pressing Down at the deepest row changed the view")
	}
	keyEv(term.KeyEvent{Key: term.KeyUp})
	if got := eng.ScreenBuffer().PlainText(); got == bottom {
		t.Fatalf("one Up after many Downs at the bottom did not scroll back")
	}
	for i := 0; i < 2; i++ {
		keyEv(term.KeyEvent{Key: term.KeyUp})
	}
	if got := eng.ScreenBuffer().PlainText(); got != top {
		t.Fatalf("three Ups did not return to the top:\n%s\nwant:\n%s", got, top)
	}
}
