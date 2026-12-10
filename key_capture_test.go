package matrix_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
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
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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

// A capture handler stops seeing keys when its component unmounts.
func TestUseKeyCaptureUnsubscribesOnUnmount(t *testing.T) {
	seen := 0
	child := func(c *matrix.Ctx) matrix.Node {
		matrix.UseKeyCapture(c, func(*matrix.SyntheticKeyEvent) { seen++ })
		return matrix.Text("child")
	}
	var setShown func(bool)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		shown, set := matrix.UseState(c, true)
		setShown = set
		if !shown {
			return matrix.Text("empty")
		}
		return matrix.FC0(child)
	}, 20, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'x'})
	if seen != 1 {
		t.Fatalf("mounted capture handler saw %d keys, want 1", seen)
	}
	setShown(false)
	h.Flush()
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'x'})
	if seen != 1 {
		t.Fatalf("the capture handler of an unmounted component saw a key (%d)", seen)
	}
}
