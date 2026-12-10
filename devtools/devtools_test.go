package devtools_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func TestDevToolsProLiveHookViewerAndCommitFlamegraph(t *testing.T) {
	var setLabel func(string)
	h, err := harness.NewWithOptions(func(c *matrix.Ctx) matrix.Node {
		label, sl := matrix.UseState(c, "hello-hooks")
		setLabel = sl
		_ = matrix.UseRef(c, 123)
		return matrix.Box(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.Text(label),
		)
	}, 100, 24, devtools.Option())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Open DevTools with F12 and trigger a commit so Commit Flamegraph captures it.
	h.Press(term.KeyF12)
	setLabel("updated-hooks")
	h.Flush()

	if !h.Contains("Paint Flash") {
		t.Fatalf("expected Paint Flash toggle in DevTools Perf tab:\n%s", h.ScreenText())
	}

	// Switch to [2] Fiber Tree tab and walk down to our user component to see live Hook values!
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

	// Switch to [3] Commit Flamegraph tab and verify commit bar & header render!
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '3'})
	txt := h.ScreenText()
	if !strings.Contains(txt, "Commit #") || !strings.Contains(txt, "HostRoot") {
		t.Fatalf("expected Commit Flamegraph header and HostRoot bar:\n%s", txt)
	}
	if strings.Contains(txt, " Box (") {
		t.Fatalf("expected raw Box layout wrappers collapsed in Flamegraph:\n%s", txt)
	}

	// DevTools' own 50ms polling interval must NOT pollute Commit Flamegraph history while app is idle!
	beforeCommits := len(h.Engine().MetricsSnapshot().Commits)
	h.AdvanceClock(500 * time.Millisecond)
	afterCommits := len(h.Engine().MetricsSnapshot().Commits)
	if afterCommits != beforeCommits {
		t.Fatalf("DevTools self-ticks should not record spurious app commits: before=%d after=%d", beforeCommits, afterCommits)
	}
}

func dtMemoLeaf(c *matrix.Ctx, n int) matrix.Node {
	return matrix.Text(fmt.Sprintf("memo-leaf=%d", n))
}

func TestDevToolsAllTabsInteractionsAndSlowRenders(t *testing.T) {
	var setBump func(int)

	app := func(c *matrix.Ctx) matrix.Node {
		bump, sb := matrix.UseState(c, 0)
		triggerSlow, ss := matrix.UseState(c, false)
		setBump = sb

		_ = matrix.UseRef(c, "ref-v")
		_ = matrix.UseMemo(c, func() int { return bump * 2 }, bump)
		matrix.UseEffect(c, func() matrix.Cleanup { return nil }, matrix.OnMount)
		matrix.UseLayoutEffect(c, func() matrix.Cleanup { return nil }, matrix.OnMount)

		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyRune && ev.Rune == 's' {
				ss(!triggerSlow)
			}
		})

		if triggerSlow {
			time.Sleep(10 * time.Millisecond)
		} else if bump == 1 {
			time.Sleep(2 * time.Millisecond)
		}

		return matrix.StrictMode(
			matrix.Col(
				matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
				matrix.Text(fmt.Sprintf("bump=%d", bump)),
				matrix.Memo(dtMemoLeaf, 1, func(a, b int) bool { return a == b }),
				matrix.Offscreen(matrix.ActivityHidden, matrix.Text("hidden-node")),
			),
		)
	}

	h, err := harness.NewWithOptions(app, 100, 26, devtools.Option())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Open DevTools (before any post-mount commits).
	h.Press(term.KeyF12)
	if !h.Engine().DevToolsOpen() {
		t.Fatal("expected DevTools open")
	}

	// Tab [3] Flame when open (already captured mount commit).
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '3'})
	if !h.Contains("Commit #") {
		t.Fatalf("expected Flamegraph commit view, got:\n%s", h.ScreenText())
	}

	// Tab [4] Slow when zero slow renders recorded.
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '4'})
	if !h.Contains("Zero slow renders") {
		t.Fatalf("expected zero slow renders message, got:\n%s", h.ScreenText())
	}

	// Tab [1] Perf + Paint Flashing toggle via 'f' key and toggle widget click.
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

	// Trigger multiple commits including a slow render (>8ms) on urgent SyncLane for Flamegraph & Slow tabs.
	setBump(1)
	h.Flush()
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 's'})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 's'})
	setBump(2)
	h.Flush()
	h.AdvanceClock(60 * time.Millisecond)

	// Tab [2] Tree: walk down nodes to exercise HIDDEN, STRICT, Ref, Memo, Effect, LayoutEffect badges/rows.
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

	// Tab [3] Flame: navigate commits with '[' / ']' and buttons, scroll with Up/Down & wheel, click a flame bar.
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

	// Tab [4] Slow: verify slow render was captured.
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '4'})
	if !h.Contains("▲") {
		t.Fatalf("expected slow render entry on Slow tab:\n%s", h.ScreenText())
	}

	// Drag panel by top border & resize viewport to test clamping, then close via Esc.
	if panel := h.FindByTestID("devtools-panel"); panel != nil {
		h.Drag(panel.Rect.X+2, panel.Rect.Y, panel.Rect.X-4, panel.Rect.Y-2)
	}
	h.Resize(50, 14)
	h.Press(term.KeyEscape)
	if h.Engine().DevToolsOpen() {
		t.Fatal("expected Esc to close DevTools")
	}
}
