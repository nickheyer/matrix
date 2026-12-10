package ui_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

// Commands are rebuilt every render with closures over current state. While the palette is
// open, Enter must run the CURRENT command closure and show the current titles.
func TestCommandPaletteRunsCurrentCommandClosure(t *testing.T) {
	var setN func(int)
	result := -1
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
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
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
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
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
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
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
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

func mountCombobox(t *testing.T, w, h int, opts []ui.ComboboxOption, chosen *string, edit func(*ui.ComboboxProps)) *harness.Harness {
	t.Helper()
	hr, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		p := ui.ComboboxProps{
			Options:   opts,
			FocusID:   "cb",
			AutoFocus: true,
			TestID:    "cb",
			Style:     style.Style{Width: style.Cells(30)},
			OnChange:  func(v string) { *chosen = v },
		}
		if edit != nil {
			edit(&p)
		}
		return ui.Combobox(p)
	}, w, h)
	if err != nil {
		t.Fatal(err)
	}
	return hr
}

var fruit = []ui.ComboboxOption{
	{Value: "apple", Label: "Apple"},
	{Value: "apricot", Label: "Apricot"},
	{Value: "banana", Label: "Banana"},
	{Value: "cherry", Label: "Cherry"},
}

// Pasted text goes into the query, as one line.
func TestComboboxAcceptsPaste(t *testing.T) {
	var chosen string
	h := mountCombobox(t, 60, 16, fruit, &chosen, nil)
	defer h.Close()
	h.Paste("che\nrr")
	if h.FindByTestID("cb-dropdown") == nil {
		t.Fatalf("pasting did not open the dropdown:\n%s", h.ScreenText())
	}
	if !h.Contains("che rr") {
		t.Fatalf("pasted text is not in the query (as a single line):\n%s", h.ScreenText())
	}
	// "che rr" still fuzzy-matches Cherry only.
	h.Press(term.KeyEnter)
	if chosen != "cherry" {
		t.Fatalf("Enter after paste chose %q, want cherry", chosen)
	}
}

// The highlight never rests on a disabled option: arrows step over them, and opening or
// filtering starts on the first option that can be chosen.
func TestComboboxKeyboardSkipsDisabledOptions(t *testing.T) {
	opts := []ui.ComboboxOption{
		{Value: "a", Label: "Alpha", Disabled: true},
		{Value: "b", Label: "Bravo"},
		{Value: "c", Label: "Charlie", Disabled: true},
		{Value: "d", Label: "Delta", Disabled: true},
		{Value: "e", Label: "Echo"},
		{Value: "f", Label: "Foxtrot", Disabled: true},
	}
	var chosen string
	h := mountCombobox(t, 60, 16, opts, &chosen, nil)
	defer h.Close()

	h.Press(term.KeyDown) // opens: the first option is disabled, the highlight starts on Bravo
	h.Press(term.KeyEnter)
	if chosen != "b" {
		t.Fatalf("Enter right after opening chose %q, want the first enabled option", chosen)
	}

	chosen = ""
	h.Press(term.KeyDown) // open
	h.Press(term.KeyDown) // Bravo -> over Charlie and Delta -> Echo
	h.Press(term.KeyEnter)
	if chosen != "e" {
		t.Fatalf("Down from Bravo chose %q, want Echo (the disabled options between are skipped)", chosen)
	}

	chosen = ""
	h.Press(term.KeyDown) // open
	h.Press(term.KeyDown) // Echo
	h.Press(term.KeyDown) // nothing enabled below: stays on Echo
	h.Press(term.KeyDown)
	h.Press(term.KeyEnter)
	if chosen != "e" {
		t.Fatalf("Down past the last enabled option chose %q, want to stay on Echo", chosen)
	}

	chosen = ""
	h.Press(term.KeyDown) // open
	h.Press(term.KeyDown) // Echo
	h.Press(term.KeyUp)   // back over Delta and Charlie to Bravo
	h.Press(term.KeyUp)   // nothing enabled above: stays
	h.Press(term.KeyEnter)
	if chosen != "b" {
		t.Fatalf("Up from Echo chose %q, want Bravo", chosen)
	}

	// Filtering to a list that starts with a disabled option.
	chosen = ""
	h.Type("o") // Bravo, Foxtrot(disabled), Echo ... whichever order: the highlight is on an enabled one
	h.Press(term.KeyEnter)
	if chosen == "" || chosen == "f" || chosen == "a" || chosen == "c" || chosen == "d" {
		t.Fatalf("Enter after filtering chose %q, want an enabled option", chosen)
	}
}

func TestWheelBurstComboboxDropdown(t *testing.T) {
	opts := make([]ui.ComboboxOption, 30)
	for i := range opts {
		opts[i] = ui.ComboboxOption{Value: fmt.Sprint(i), Label: fmt.Sprintf("Choice %02d", i)}
	}
	assertWheelBurstEquivalent(t, 60, 24, func(c *matrix.Ctx) matrix.Node {
		return ui.Combobox(ui.ComboboxProps{Options: opts, AutoFocus: true, Style: style.Style{Width: style.Cells(30)}})
	}, func(h *harness.Harness) { h.Press(term.KeyDown) }, 5, 6, term.MouseWheelDown, 2)
}

func TestComboboxSingleAndMultiSelectFuzzyFiltering(t *testing.T) {
	var singleVal string
	var multiVals []string

	opts := []ui.ComboboxOption{
		{Value: "go", Label: "Golang", Description: "systems"},
		{Value: "rs", Label: "Rust", Description: "memory-safe"},
		{Value: "ts", Label: "TypeScript", Description: "web"},
		{Value: "py", Label: "Python", Description: "scripting"},
	}

	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		v, setV := matrix.UseState(c, "")
		mv, setMV := matrix.UseState(c, []string{})
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.Pad(1), Gap: 1}},
			ui.Combobox(ui.ComboboxProps{
				Options:     opts,
				Value:       v,
				Placeholder: "Pick language",
				FocusID:     "cb-single",
				AutoFocus:   true,
				TestID:      "cb-single",
				Style:       style.Style{Width: style.Cells(30)},
				OnChange: func(next string) {
					singleVal = next
					setV(next)
				},
			}),
			ui.Combobox(ui.ComboboxProps{
				Options:     opts,
				Values:      mv,
				Multi:       true,
				Placeholder: "Pick tags",
				FocusID:     "cb-multi",
				TestID:      "cb-multi",
				Style:       style.Style{Width: style.Cells(36)},
				OnChangeMulti: func(next []string) {
					multiVals = next
					setMV(next)
				},
			}),
		)
	}, 60, 22)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Type "ru" into focused single-select combobox -> filters to Rust -> Enter selects it!
	h.Type("ru")
	if !strings.Contains(h.ScreenText(), "Rust") {
		t.Fatalf("expected Rust in filtered dropdown:\n%s", h.ScreenText())
	}
	h.SendKey(term.KeyEvent{Key: term.KeyEnter})
	if singleVal != "rs" {
		t.Fatalf("expected singleVal='rs', got %q", singleVal)
	}

	// Click multi-select combobox, select first two items, then Backspace removes second!
	h.ClickTestID("cb-multi")
	h.SendKey(term.KeyEvent{Key: term.KeyEnter}) // Golang
	h.SendKey(term.KeyEvent{Key: term.KeyDown})
	h.SendKey(term.KeyEvent{Key: term.KeyEnter}) // Rust
	if len(multiVals) != 2 || multiVals[0] != "go" || multiVals[1] != "rs" {
		t.Fatalf("expected multiVals=[go rs], got %v", multiVals)
	}
	h.SendKey(term.KeyEvent{Key: term.KeyBackspace})
	if len(multiVals) != 1 || multiVals[0] != "go" {
		t.Fatalf("expected Backspace to pop last tag, got %v", multiVals)
	}
}
