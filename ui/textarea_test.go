package ui_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

// TextArea hands everything the editor understands on to it.
func TestTextAreaForwardsEditorProps(t *testing.T) {
	var cursors [][2]int
	var value string
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		v, setV := matrix.UseState(c, "\tx")
		value = v
		return matrix.Col(matrix.HostProps{},
			ui.TextInput(ui.TextInputProps{FocusID: "other"}),
			ui.TextArea(ui.TextAreaProps{
				Value:      v,
				OnChange:   setV,
				FocusID:    "area",
				AutoFocus:  true,
				TestID:     "area",
				TabSize:    6,
				TabIndents: true,
				OnCursor:   func(line, col int) { cursors = append(cursors, [2]int{line, col}) },
				Style:      style.Style{Height: style.Cells(5), Width: style.Cells(30)},
			}),
		)
	}, 40, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	area := h.FindByTestID("area")
	if area == nil {
		t.Fatalf("TestID not forwarded to the editor:\n%s", h.ScreenText())
	}
	if got := h.Engine().ActiveFocusID(); got != "area" {
		t.Fatalf("AutoFocus not forwarded: focus is on %q", got)
	}
	// TabSize 6: the x after the tab is in the seventh text column.
	row := area.Rect.Y + 1
	if c := h.CellAt(area.Rect.X+1+6, row); c.Rune != 'x' {
		t.Fatalf("TabSize not forwarded: expected x at column 6 of the text:\n%s", h.ScreenText())
	}
	before := len(cursors)
	h.Press(term.KeyEnd)
	if len(cursors) == before {
		t.Fatalf("OnCursor not forwarded: moving the caret reported nothing")
	}
	h.Press(term.KeyTab)
	if got := h.Engine().ActiveFocusID(); got != "area" {
		t.Fatalf("TabIndents not forwarded: Tab moved focus to %q", got)
	}
	if !strings.HasSuffix(value, "x\t") && !strings.HasSuffix(value, "x      ") && len(value) <= len("\tx") {
		t.Fatalf("TabIndents not forwarded: Tab did not indent, value is %q", value)
	}
}
