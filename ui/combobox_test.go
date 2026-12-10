package ui_test

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

// Replacing the Options with a different list of the same length (e.g. server-side search
// results, always N rows) must show and select the new options, not a stale cached list.
func TestComboboxOptionsReplacedWithSameLength(t *testing.T) {
	var setOpts func([]ui.ComboboxOption)
	var selected string
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		opts, so := matrix.UseState(c, []ui.ComboboxOption{
			{Value: "a", Label: "Apple"}, {Value: "b", Label: "Banana"},
		})
		setOpts = so
		return ui.Combobox(ui.ComboboxProps{
			Options:   opts,
			AutoFocus: true,
			TestID:    "cb",
			Style:     style.Style{Width: style.Cells(30)},
			OnChange:  func(v string) { selected = v },
		})
	}, 60, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	h.Press(term.KeyDown) // open
	if !h.Contains("Apple") {
		t.Fatalf("expected Apple in dropdown:\n%s", h.ScreenText())
	}
	setOpts([]ui.ComboboxOption{{Value: "c", Label: "Cherry"}, {Value: "d", Label: "Date"}})
	h.Flush()
	if h.Contains("Apple") || !h.Contains("Cherry") {
		t.Fatalf("dropdown shows stale options after Options changed:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEnter)
	if selected != "c" {
		t.Fatalf("Enter selected %q, want %q (a value from the current options)", selected, "c")
	}
}

// Same for a filtered (non-empty query) list.
func TestComboboxFilteredOptionsReplacedWithSameLength(t *testing.T) {
	var setOpts func([]ui.ComboboxOption)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		opts, so := matrix.UseState(c, []ui.ComboboxOption{
			{Value: "x1", Label: "xray one"}, {Value: "y", Label: "yak"},
		})
		setOpts = so
		return ui.Combobox(ui.ComboboxProps{Options: opts, AutoFocus: true, Style: style.Style{Width: style.Cells(30)}})
	}, 60, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Type("x")
	if !h.Contains("xray one") {
		t.Fatalf("expected filtered xray one:\n%s", h.ScreenText())
	}
	setOpts([]ui.ComboboxOption{{Value: "x2", Label: "xylophone"}, {Value: "z", Label: "zebra"}})
	h.Flush()
	if h.Contains("xray one") || !h.Contains("xylophone") {
		t.Fatalf("filtered dropdown shows stale options:\n%s", h.ScreenText())
	}
}

// Commands are rebuilt every render with closures over current state. While the palette is
// open, Enter must run the CURRENT command closure and show the current titles.
func TestCommandPaletteRunsCurrentCommandClosure(t *testing.T) {
	var setN func(int)
	result := -1
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		n, sn := matrix.UseState(c, 0)
		setN = sn
		return ui.CommandPalette(ui.CommandPaletteProps{
			Open: true,
			Commands: []ui.Command{{
				ID:    "set",
				Title: fmt.Sprintf("Set result to %d", n+1),
				Run:   func() { result = n + 1 },
			}},
		})
	}, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	setN(5)
	h.Flush()
	if !h.Contains("Set result to 6") {
		t.Fatalf("palette shows a stale title:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEnter)
	if result != 6 {
		t.Fatalf("Enter ran a stale command closure: result=%d, want 6", result)
	}
}

// Tabbing away from an open Combobox collapses its dropdown (WAI-ARIA combobox), with its
// full-screen click catcher, instead of leaving it over the field the user moved to.
func TestComboboxClosesWhenFocusLeaves(t *testing.T) {
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		v, setV := matrix.UseState(c, "")
		return matrix.Col(matrix.HostProps{},
			ui.Combobox(ui.ComboboxProps{
				Options:   []ui.ComboboxOption{{Value: "a", Label: "Apple"}, {Value: "b", Label: "Banana"}},
				FocusID:   "cb",
				AutoFocus: true,
				TestID:    "cb",
				Style:     style.Style{Width: style.Cells(30)},
			}),
			ui.TextInput(ui.TextInputProps{FocusID: "next", Value: v, OnChange: setV}),
		)
	}, 60, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Press(term.KeyDown)
	if h.FindByTestID("cb-dropdown") == nil {
		t.Fatalf("dropdown did not open")
	}
	h.Press(term.KeyTab)
	if got := h.Engine().ActiveFocusID(); got != "next" {
		t.Fatalf("Tab moved focus to %q", got)
	}
	if h.FindByTestID("cb-dropdown") != nil {
		t.Fatalf("dropdown still open after focus left the combobox:\n%s", h.ScreenText())
	}
}

// A query longer than the trigger keeps the caret inside the box, right after the last typed
// character (the field scrolls like a text input instead of truncating with "…").
func TestComboboxLongQueryKeepsCaretInside(t *testing.T) {
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.Combobox(ui.ComboboxProps{
			Options:     []ui.ComboboxOption{{Value: "a", Label: "Apple"}},
			AllowCustom: true,
			AutoFocus:   true,
			TestID:      "cb",
			Style:       style.Style{Width: style.Cells(20)},
		})
	}, 60, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Type("abcdefghijklmnopqrstuvwxyz")
	n := h.FindByTestID("cb")
	if n == nil || !n.Cursor.Active {
		t.Fatalf("no caret")
	}
	x := n.ContentRect.X + n.Cursor.X
	if x >= n.ContentRect.X+n.ContentRect.W-1 { // last content cell holds the caret glyph ▴
		t.Fatalf("caret x=%d outside the query area [%d,%d)\n%s", x, n.ContentRect.X, n.ContentRect.X+n.ContentRect.W-1, h.ScreenText())
	}
	if got := h.CellAt(x-1, n.ContentRect.Y).Rune; got != 'z' {
		t.Fatalf("glyph before caret = %q, want 'z'\n%s", got, h.ScreenText())
	}
}

// Backspace in the query removes one user-perceived character, never part of an emoji
// sequence or a letter's combining accent.
func TestComboboxBackspaceRemovesWholeGraphemeCluster(t *testing.T) {
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.Combobox(ui.ComboboxProps{
			Options:     []ui.ComboboxOption{{Value: "a", Label: "Apple"}},
			AllowCustom: true,
			AutoFocus:   true,
			TestID:      "cb",
			Style:       style.Style{Width: style.Cells(30)},
		})
	}, 60, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Type("xé👨‍👩‍👧")
	for _, want := range []int{2, 1} { // caret after "xé", then after "x"
		h.Press(term.KeyBackspace)
		if got := h.FindByTestID("cb").Cursor.X; got != want {
			t.Fatalf("caret at %d after Backspace, want %d (a partial cluster was left behind)\n%s", got, want, h.ScreenText())
		}
	}
}
