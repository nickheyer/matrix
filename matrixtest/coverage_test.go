package matrixtest

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

type tbFailure struct {
	msg string
}

type mockTB struct {
	testing.TB
}

func (mockTB) Helper() {}

func (mockTB) Fatalf(format string, args ...any) {
	panic(tbFailure{msg: fmt.Sprintf(format, args...)})
}

func captureTBFailure(t *testing.T, fn func(testing.TB)) (msg string, failed bool) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			if f, ok := r.(tbFailure); ok {
				msg = f.msg
				failed = true
				return
			}
			panic(r)
		}
	}()
	fn(mockTB{TB: t})
	return "", false
}

func TestHarnessInteractionsAndQueries(t *testing.T) {
	var events []string
	var wheelCount int
	var dragLog string

	app := func(c *matrix.Ctx) matrix.Node {
		val, setVal := matrix.UseState(c, "")
		win := matrix.UseWindowSize(c)

		return matrix.Col(
			matrix.HostProps{
				TestID: "root",
				Style:  style.Style{Width: style.Pct(100), Height: style.Pct(100)},
				Handlers: matrix.EventHandlers{
					OnWheel: func(ev *matrix.SyntheticMouseEvent) {
						if ev.Action == term.MouseWheelDown {
							wheelCount++
						} else if ev.Action == term.MouseWheelUp {
							wheelCount--
						}
					},
					OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
						if ev.Action == term.MouseDrag {
							dragLog = fmt.Sprintf("drag:%d,%d", ev.X, ev.Y)
						} else {
							events = append(events, fmt.Sprintf("hover:%d,%d", ev.X, ev.Y))
						}
					},
				},
			},
			matrix.TextProps("Target", matrix.HostProps{
				TestID:    "btn",
				FocusID:   "btn",
				Focusable: true,
				Style:     style.Style{FG: style.RGB(1, 2, 3), Attrs: style.AttrBold},
				Handlers: matrix.EventHandlers{
					OnClick: func(_ *matrix.SyntheticMouseEvent) {
						events = append(events, "click")
					},
					OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
						if ev.Key == term.KeyEnter {
							events = append(events, "enter")
						} else if ev.Key == term.KeySpace {
							setVal(val + " ")
						} else if ev.Key == term.KeyRune {
							setVal(val + string(ev.Rune))
						}
					},
					OnPaste: func(ev matrix.PasteEvent) {
						setVal(val + ev.Text)
					},
				},
			}),
			matrix.Text("val="+val),
			matrix.Text(fmt.Sprintf("size=%dx%d", win.W, win.H)),
			matrix.Offscreen(matrix.ActivityHidden, matrix.TextProps("hidden", matrix.HostProps{TestID: "hidden-id"})),
		)
	}

	h, err := NewWithOptions(app, 50, 12, nil, matrix.WithTerminal(nil), matrix.WithClock(matrix.RealClock()))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if h.Clock() != nil {
		t.Fatal("expected nil FakeClock when overridden with RealClock")
	}
	if h.Terminal() == nil {
		t.Fatal("expected non-nil MemoryTerminal")
	}

	// FindByTestID / ClickTestID / hidden nodes / missing nodes.
	if h.FindByTestID("missing") != nil || h.FindByTestID("hidden-id") != nil {
		t.Fatal("expected missing and hidden-id not to be found")
	}
	if h.FindByText("missing") != nil || h.ClickText("missing") || h.ClickTestID("missing") {
		t.Fatal("expected missing queries and clicks to return false")
	}
	if len(h.FindAllByTestID("hidden-id")) != 0 {
		t.Fatal("expected hidden-id not returned in FindAllByTestID")
	}
	if !h.ClickTestID("btn") {
		t.Fatal("ClickTestID(btn) failed")
	}

	// SendKey, Press, Type, Paste.
	h.Press(term.KeyEnter)
	h.Type("hi there")
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '!'})
	h.Paste("[pasted]")
	if !h.Contains("val=hi there![pasted]") {
		t.Fatalf("expected typed + pasted text, got:\n%s", h.ScreenText())
	}

	// Hover, Drag, WheelDown, WheelUp, Resize, Step.
	h.Hover(5, 3)
	h.Drag(2, 2, 10, 4)
	h.WheelDown(5, 3)
	h.WheelDown(5, 3)
	h.WheelUp(5, 3)
	h.Resize(60, 15)
	h.Step(16 * time.Millisecond)

	if !h.Contains("size=60x15") {
		t.Fatalf("expected resized dimensions 60x15:\n%s", h.ScreenText())
	}
	if wheelCount != 1 || dragLog != "drag:10,4" {
		t.Fatalf("unexpected wheelCount=%d dragLog=%q events=%v", wheelCount, dragLog, events)
	}

	// CellAt checks glyph and styling on "Target" at (0,0).
	cell := h.CellAt(0, 0)
	if cell.Rune != 'T' || cell.Attrs&style.AttrBold == 0 {
		t.Fatalf("unexpected CellAt(0,0): %+v", cell)
	}

	// WaitFor success and timeout.
	ch := make(chan struct{})
	go func() {
		time.Sleep(5 * time.Millisecond)
		close(ch)
	}()
	if !h.WaitFor(200*time.Millisecond, func() bool {
		select {
		case <-ch:
			return true
		default:
			return false
		}
	}) {
		t.Fatal("expected WaitFor to succeed")
	}
	if h.WaitFor(5*time.Millisecond, func() bool { return false }) {
		t.Fatal("expected WaitFor to time out and return false")
	}
}

func TestSnapshotFormattingColorsAttrsAndDiffs(t *testing.T) {
	buf := term.NewBuffer(20, 3)
	linkID := buf.InternLink("https://matrix.dev")
	buf.SetCell(0, 0, term.Cell{
		Rune:           'A',
		Width:          1,
		FG:             style.RGBA(10, 20, 30, 128),
		BG:             style.Color{Kind: style.ColorANSI256, Index: 196},
		UnderlineColor: style.Color{Kind: style.ColorANSI16, Index: 9},
		Attrs: style.AttrBold | style.AttrDim | style.AttrItalic |
			style.AttrUnderline | style.AttrCurlyUnderline |
			style.AttrDottedUnderline | style.AttrDashedUnderline |
			style.AttrBlink | style.AttrReverse | style.AttrStrikethrough,
		LinkID: linkID,
	})
	buf.SetCell(1, 0, term.Cell{
		Grapheme: "é",
		Width:    1,
		FG:       style.Color{Kind: style.ColorDefault},
		BG:       style.Color{Kind: style.ColorNone},
	})
	buf.SetCell(2, 0, term.Cell{
		Width: 0, // wide continuation cell skipped in text output
	})

	snap := FormatBufferSnapshot(buf, true)
	for _, want := range []string{
		"ansi256(196)",
		"ul=ansi16(9)",
		"bold,dim,italic,underline,curly-ul,dotted-ul,dashed-ul,blink,reverse,strike",
		"link=https://matrix.dev",
		"fg=default bg=default",
		"Aé",
	} {
		if !strings.Contains(snap, want) {
			t.Fatalf("FormatBufferSnapshot missing %q:\n%s", want, snap)
		}
	}

	if got := cellStyleKey(buf, term.Cell{
		FG: style.RGBA(10, 20, 30, 128),
		BG: style.Color{Kind: style.ColorNone},
	}); got != "fg=#0a141e80 bg=none" {
		t.Fatalf("unexpected cellStyleKey: %q", got)
	}

	if got := formatColor(style.Color{Kind: 99}); got != "none" {
		t.Fatalf("unknown color kind = %q, want none", got)
	}
	if got := formatAttrs(style.AttrNone); got != "" {
		t.Fatalf("AttrNone = %q, want empty", got)
	}

	// Test formatLineDiff including truncation > 30 lines and different line counts.
	var wantLines, gotLines []string
	for i := 0; i < 40; i++ {
		wantLines = append(wantLines, fmt.Sprintf("old-%d", i))
		gotLines = append(gotLines, fmt.Sprintf("new-%d", i))
	}
	gotLines = append(gotLines, "extra-line")
	diff := formatLineDiff(strings.Join(wantLines, "\n"), strings.Join(gotLines, "\n"))
	if !strings.Contains(diff, "L001 - old-0") || !strings.Contains(diff, "L001 + new-0") || !strings.Contains(diff, "differing lines truncated") {
		t.Fatalf("unexpected formatLineDiff output:\n%s", diff)
	}
}

func TestGoldenSnapshotErrorAndUpdateFlows(t *testing.T) {
	tmpDir := t.TempDir()
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	label := "initial"
	app := func(c *matrix.Ctx) matrix.Node {
		return matrix.Text(label)
	}
	h, err := New(app, 20, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Invalid snapshot name fails.
	if msg, failed := captureTBFailure(t, func(tb testing.TB) {
		h.AssertSnapshot(tb, "../escape")
	}); !failed || !strings.Contains(msg, "invalid snapshot name") {
		t.Fatalf("expected invalid snapshot name failure, got failed=%v msg=%q", failed, msg)
	}

	// Missing golden snapshot fails with instruction.
	t.Setenv("MATRIX_UPDATE_SNAPSHOTS", "")
	if msg, failed := captureTBFailure(t, func(tb testing.TB) {
		h.AssertSnapshot(tb, "missing-snap")
	}); !failed || !strings.Contains(msg, "does not exist") {
		t.Fatalf("expected missing snapshot failure, got failed=%v msg=%q", failed, msg)
	}

	// Create golden via MATRIX_UPDATE_SNAPSHOTS=true, then trigger mismatch diff.
	t.Setenv("MATRIX_UPDATE_SNAPSHOTS", "true")
	h.AssertSnapshot(t, "case1")
	h.AssertPlainSnapshot(t, "case1")

	t.Setenv("MATRIX_UPDATE_SNAPSHOTS", "")
	// Re-mount with different text to trigger mismatch.
	h2, err := New(func(c *matrix.Ctx) matrix.Node { return matrix.Text("changed") }, 20, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()

	if msg, failed := captureTBFailure(t, func(tb testing.TB) {
		h2.AssertPlainSnapshot(tb, "case1")
	}); !failed || !strings.Contains(msg, "snapshot mismatch") || !strings.Contains(msg, "L003 - initial") {
		t.Fatalf("expected snapshot mismatch diff, got failed=%v msg=%q", failed, msg)
	}
}
