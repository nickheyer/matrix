package matrix_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// UseKeyCapture handlers see a key before the focused element and the UseKey subscribers do,
// the newest handler first, and one that stops propagation keeps the key from everything
// after it - the built-in Tab focus cycling included.
func TestUseKeyCaptureRunsAheadOfTheFocusedElement(t *testing.T) {
	var order []string
	stopIn := "" // the handler that stops propagation
	see := func(name string) func(*matrix.SyntheticKeyEvent) {
		return func(ev *matrix.SyntheticKeyEvent) {
			order = append(order, name)
			if stopIn == name {
				ev.StopPropagation()
			}
		}
	}
	overlay := func(c *matrix.Ctx) matrix.Node {
		matrix.UseKeyCapture(c, see("capture-newer"))
		return nil
	}
	var openOverlay func(bool)
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		open, setOpen := matrix.UseState(c, false)
		openOverlay = setOpen
		matrix.UseKeyCapture(c, see("capture-older"))
		matrix.UseKey(c, see("global"))
		var over matrix.Node
		if open {
			over = matrix.FC0(overlay)
		}
		return matrix.Col(matrix.HostProps{},
			matrix.Box(matrix.HostProps{Focusable: true, FocusID: "a", Handlers: matrix.EventHandlers{OnKeyDown: see("focused")}},
				matrix.Text("a")),
			matrix.Box(matrix.HostProps{Focusable: true, FocusID: "b"}, matrix.Text("b")),
			over,
		)
	}, 20, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Engine().SetFocus("a")
	openOverlay(true) // mounted later, as an overlay is
	h.Flush()

	send := func(stop string, ev term.KeyEvent) string {
		order, stopIn = order[:0], stop
		h.SendKey(ev)
		return strings.Join(order, " ")
	}
	x := term.KeyEvent{Key: term.KeyRune, Rune: 'x'}

	if got := send("", x); got != "capture-newer capture-older focused global" {
		t.Fatalf("dispatch order: %s", got)
	}
	if got := send("capture-newer", x); got != "capture-newer" {
		t.Fatalf("stopped by the newest capture handler, yet seen by: %s", got)
	}
	if got := send("capture-older", x); got != "capture-newer capture-older" {
		t.Fatalf("stopped by a capture handler, yet seen by: %s", got)
	}
	// A handler after the capture phase stops what follows it, as before.
	if got := send("focused", x); got != "capture-newer capture-older focused" {
		t.Fatalf("stopped by the focused element, yet seen by: %s", got)
	}

	// Tab moves focus unless it was handled, in the capture phase like anywhere else.
	send("capture-older", term.KeyEvent{Key: term.KeyTab})
	if got := h.Engine().ActiveFocusID(); got != "a" {
		t.Fatalf("a captured Tab moved focus to %q", got)
	}
	send("", term.KeyEvent{Key: term.KeyTab})
	if got := h.Engine().ActiveFocusID(); got != "b" {
		t.Fatalf("Tab did not move focus: %q", got)
	}
}

var memoRenders int

func memoChild(c *matrix.Ctx, label string) matrix.Node {
	memoRenders++
	return matrix.Text("memo=" + label)
}

func zeroPropBadge(c *matrix.Ctx) matrix.Node {
	return matrix.Text("fc0-badge")
}

func statefulCounter(c *matrix.Ctx) matrix.Node {
	n, setN := matrix.UseState(c, 0)
	return matrix.TextProps(fmt.Sprintf("act=%d", n), matrix.HostProps{
		TestID: "act-bump",
		Handlers: matrix.EventHandlers{
			OnClick: func(_ *matrix.SyntheticMouseEvent) { setN(n + 1) },
		},
	})
}

var ctxKey = matrix.NewContext("greeting", "default-hi")

func ctxReader(c *matrix.Ctx) matrix.Node {
	return matrix.Text("ctx=" + matrix.UseContext(c, ctxKey))
}

func mayPanicChild(c *matrix.Ctx, boom bool) matrix.Node {
	if boom {
		panic("kapow")
	}
	return matrix.Text("safe-child")
}

func TestMatrixVDOMConstructorsAndBoundaries(t *testing.T) {
	memoRenders = 0
	var setBoom func(bool)
	var setActMode func(matrix.ActivityMode)
	var setLabel func(string)

	app := func(c *matrix.Ctx) matrix.Node {
		boom, sb := matrix.UseState(c, false)
		mode, sm := matrix.UseState(c, matrix.ActivityVisible)
		lbl, sl := matrix.UseState(c, "A")
		setBoom = sb
		setActMode = sm
		setLabel = sl

		return matrix.StrictMode(
			matrix.Provider(ctxKey, "hello-ctx",
				matrix.Col(
					matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
					matrix.Row(
						matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Cells(1)}},
						matrix.Text("L"),
						matrix.Spacer(),
						matrix.Text("R"),
					),
					matrix.Grid(
						matrix.HostProps{Style: style.Style{
							Width:               style.Pct(100),
							Height:              style.Cells(2),
							GridTemplateColumns: []matrix.GridTrack{style.Fr(1), style.Fr(1)},
							GridTemplateRows:    []matrix.GridTrack{style.TrackCells(1)},
						}},
						matrix.Text("G1"),
						matrix.Text("G2"),
					),
					matrix.Fragment(
						matrix.FC0(zeroPropBadge),
						matrix.FC0(ctxReader),
					),
					matrix.Memo(memoChild, lbl, func(a, b string) bool { return a == b }),
					matrix.PixelCanvas(matrix.GraphicsHalfBlock, func(pb *matrix.PixelBuffer) {
						pb.SetPixel(0, 0, style.RGB(255, 0, 0))
					}, matrix.HostProps{TestID: "px", Style: style.Style{Width: style.Cells(4), Height: style.Cells(2)}}),
					matrix.PixelCanvas(matrix.GraphicsHalfBlock, nil, matrix.HostProps{Style: style.Style{Width: style.Cells(0), Height: style.Cells(0)}}),
					matrix.Activity(mode, matrix.FC0(statefulCounter)),
					matrix.Offscreen(matrix.ActivityHidden, matrix.Text("hidden-offscreen")),
					matrix.ErrorBoundary(matrix.ErrorBoundaryProps{
						Fallback: func(err error, _ string, reset func()) matrix.Node {
							return matrix.TextProps("err:"+err.Error(), matrix.HostProps{
								TestID:   "eb-reset",
								Handlers: matrix.EventHandlers{OnClick: func(_ *matrix.SyntheticMouseEvent) { reset() }},
							})
						},
					}, matrix.FC(mayPanicChild, boom)),
				),
			),
		)
	}

	h, err := harness.New(app, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	for _, want := range []string{"fc0-badge", "ctx=hello-ctx", "memo=A", "G1", "G2", "safe-child", "act=0"} {
		if !h.Contains(want) {
			t.Fatalf("missing %q in screen:\n%s", want, h.ScreenText())
		}
	}
	if h.Contains("hidden-offscreen") {
		t.Fatalf("hidden Offscreen text should not be visible:\n%s", h.ScreenText())
	}

	// Verify Memo bails out when prop unchanged, re-renders when changed.
	beforeMemo := memoRenders
	h.ClickTestID("act-bump")
	if !h.Contains("act=1") {
		t.Fatalf("expected act=1 after click:\n%s", h.ScreenText())
	}
	if memoRenders != beforeMemo {
		t.Fatalf("expected Memo to bail out on unchanged prop: before=%d after=%d", beforeMemo, memoRenders)
	}
	setLabel("B")
	h.Flush()
	if !h.Contains("memo=B") || memoRenders <= beforeMemo {
		t.Fatalf("expected Memo update to B, renders=%d screen:\n%s", memoRenders, h.ScreenText())
	}

	// Hide Activity then re-show: state act=1 must survive!
	setActMode(matrix.ActivityHidden)
	h.Flush()
	if h.Contains("act=1") {
		t.Fatalf("expected ActivityHidden to hide act=1:\n%s", h.ScreenText())
	}
	setActMode(matrix.ActivityVisible)
	h.Flush()
	if !h.Contains("act=1") {
		t.Fatalf("expected ActivityVisible to restore act=1:\n%s", h.ScreenText())
	}

	// ErrorBoundary catches panic and recovers.
	setBoom(true)
	h.Flush()
	if !h.Contains("err:kapow") {
		t.Fatalf("expected ErrorBoundary fallback, got:\n%s", h.ScreenText())
	}
	setBoom(false)
	h.Flush()
	h.ClickTestID("eb-reset")
	if !h.Contains("safe-child") {
		t.Fatalf("expected ErrorBoundary recovery, got:\n%s", h.ScreenText())
	}
}

// While a modal traps focus, a paste with nothing focused goes to the modal, not to the page
// behind it.
func TestPasteWithoutFocusStaysInsideAFocusTrap(t *testing.T) {
	var page, dialog []string
	app := func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(
			matrix.HostProps{
				Style:    style.Style{Width: style.Pct(100), Height: style.Pct(100)},
				Handlers: matrix.EventHandlers{OnPaste: func(ev matrix.PasteEvent) { page = append(page, ev.Text) }},
			},
			matrix.Text("page"),
			matrix.Portal(matrix.PortalProps{ZIndex: 100, FocusTrap: true},
				matrix.Box(matrix.HostProps{
					Style:    style.Style{Width: style.Cells(20), Height: style.Cells(3)},
					Handlers: matrix.EventHandlers{OnPaste: func(ev matrix.PasteEvent) { dialog = append(dialog, ev.Text) }},
				}, matrix.Text("a dialog with no controls")),
			),
		)
	}
	h, err := harness.New(app, 40, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Paste("x")
	if len(dialog) != 1 || len(page) != 0 {
		t.Fatalf("paste under a focus trap: dialog got %q, page got %q; want the dialog alone", dialog, page)
	}
}

// Keyed keys whatever element a widget returned, and passes everything else through.
func TestKeyedSetsTheKeyOfAnElementNode(t *testing.T) {
	var n matrix.Node = matrix.Text("x")
	keyed := matrix.Keyed("k1", n)
	if el, ok := keyed.(*matrix.Element); !ok || el.Key != "k1" {
		t.Fatalf("Keyed did not key the element: %+v", keyed)
	}
	if matrix.Keyed("k", nil) != nil {
		t.Fatalf("Keyed(nil) is not nil")
	}
	var typedNil *matrix.Element
	if got := matrix.Keyed("k", typedNil); got != matrix.Node(typedNil) {
		t.Fatalf("Keyed changed a nil element")
	}
}
