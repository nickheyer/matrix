package ui_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

// mountTextInput mounts a controlled, auto-focused TextInput of the given outer width and
// returns the harness plus a pointer to the live value.
func mountTextInput(t *testing.T, initial string, width int, password bool) (*harness.Harness, *string) {
	t.Helper()
	val := initial
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		v, setV := matrix.UseState(c, initial)
		val = v
		return matrix.Box(matrix.HostProps{Style: style.Style{Width: style.Cells(width)}},
			ui.TextInput(ui.TextInputProps{
				Value:     v,
				AutoFocus: true,
				Password:  password,
				TestID:    "ti",
				Style:     style.Style{Width: style.Cells(width)},
				OnChange:  setV,
			}))
	}, 60, 5)
	if err != nil {
		t.Fatal(err)
	}
	return h, &val
}

// cursorScreenX returns the absolute screen column of the TextInput hardware cursor.
func cursorScreenX(t *testing.T, h *harness.Harness) (x int, contentW int) {
	t.Helper()
	n := h.FindByTestID("ti")
	if n == nil || !n.Cursor.Active {
		t.Fatalf("TextInput has no active cursor")
	}
	return n.ContentRect.X + n.Cursor.X, n.ContentRect.W
}

// Pasted control characters must not end up invisibly inside a single-line value: tabs
// become spaces, newlines become spaces, other C0/C1 controls (ESC etc.) are dropped.
func TestTextInputPasteSanitizesControlCharacters(t *testing.T) {
	h, val := mountTextInput(t, "", 40, false)
	defer h.Close()
	h.Paste("a\tb\x1b[31mc\r\nd\x00e\u0085f")
	if want := "a b[31mc def"; *val != want {
		t.Fatalf("value=%q want %q", *val, want)
	}
}

// A value holding control characters (a tab loaded from a file) is drawn with one blank cell per
// control character, and the caret and clicks agree with what is drawn.
func TestTextInputCaretMatchesDrawnControlCharacters(t *testing.T) {
	h, val := mountTextInput(t, "a\tb", 30, false)
	defer h.Close()
	n := h.FindByTestID("ti")
	x, _ := cursorScreenX(t, h)
	if got := h.CellAt(x-1, n.ContentRect.Y).Rune; got != 'b' {
		t.Fatalf("glyph before the caret = %q, want 'b'\n%s", got, h.ScreenText())
	}
	h.Click(n.ContentRect.X+2, n.ContentRect.Y) // the cell drawn for "b": caret before it
	h.Type("x")
	if want := "a\txb"; *val != want {
		t.Fatalf("value=%q want %q", *val, want)
	}
}

// Word moves and word deletion in a password field treat the masked value as one word, so the
// caret never reveals where its spaces are.
func TestTextInputPasswordWordMovesDoNotRevealSpaces(t *testing.T) {
	h, val := mountTextInput(t, "ab cd", 30, true)
	defer h.Close()
	h.SendKey(term.KeyEvent{Key: term.KeyLeft, Mod: term.ModCtrl})
	if got := h.FindByTestID("ti").Cursor.X; got != 0 {
		t.Fatalf("Ctrl+Left in a password field stopped at %d", got)
	}
	h.SendKey(term.KeyEvent{Key: term.KeyRight, Mod: term.ModCtrl})
	if got := h.FindByTestID("ti").Cursor.X; got != 5 {
		t.Fatalf("Ctrl+Right in a password field stopped at %d", got)
	}
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'w', Mod: term.ModCtrl})
	if *val != "" {
		t.Fatalf("Ctrl+W in a password field left %q", *val)
	}
}
