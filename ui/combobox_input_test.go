package ui_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

func mountCombobox(t *testing.T, w, h int, opts []ui.ComboboxOption, chosen *string, edit func(*ui.ComboboxProps)) *matrixtest.Harness {
	t.Helper()
	hr, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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

// Keys that arrive together all end up in the query, in order.
func TestComboboxQueryComposesKeysWithinOneBatch(t *testing.T) {
	var chosen string
	h := mountCombobox(t, 60, 16, fruit, &chosen, func(p *ui.ComboboxProps) { p.AllowCustom = true })
	defer h.Close()
	eng := h.Engine()
	for _, r := range "bana" {
		eng.InjectEvent(term.KeyEvent{Key: term.KeyRune, Rune: r})
	}
	eng.InjectEvent(term.KeyEvent{Key: term.KeyBackspace})
	eng.InjectEvent(term.KeyEvent{Key: term.KeyRune, Rune: 'a'})
	h.Flush()
	if !h.Contains("bana") {
		t.Fatalf("typed burst did not all reach the query:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEnter)
	if chosen != "banana" {
		t.Fatalf("Enter chose %q, want the option the query filters to", chosen)
	}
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

// The dropdown shows no more rows than the terminal has room for, and the highlight stays on
// one of the rows it does show.
func TestComboboxRowsFitASmallTerminal(t *testing.T) {
	var opts []ui.ComboboxOption
	for i := 0; i < 30; i++ {
		opts = append(opts, ui.ComboboxOption{Value: fmt.Sprintf("v%02d", i), Label: fmt.Sprintf("Option %02d", i)})
	}
	var chosen string
	h := mountCombobox(t, 40, 9, opts, &chosen, func(p *ui.ComboboxProps) { p.MaxVisible = 20 })
	defer h.Close()
	h.Press(term.KeyDown) // open
	drop := h.FindByTestID("cb-dropdown")
	if drop == nil {
		t.Fatalf("dropdown did not open:\n%s", h.ScreenText())
	}
	if drop.Rect.Y < 0 || drop.Rect.Y+drop.Rect.H > 9 {
		t.Fatalf("dropdown %+v does not fit the 9-row terminal:\n%s", drop.Rect, h.ScreenText())
	}
	visible := strings.Count(h.ScreenText(), "Option ")
	if visible > drop.Rect.H-2 {
		t.Fatalf("%d option rows are laid out in a dropdown with room for %d", visible, drop.Rect.H-2)
	}
	// Walking down keeps the highlighted option on screen.
	for i := 0; i < 12; i++ {
		h.Press(term.KeyDown)
	}
	if !h.Contains("Option 12") {
		t.Fatalf("the highlighted option (12) is not among the visible rows:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEnter)
	if chosen != "v12" {
		t.Fatalf("Enter chose %q, want v12", chosen)
	}
}
