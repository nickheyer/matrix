package neo_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/neo"
	"github.com/nickheyer/matrix/term"
)

// An open Select longer than the window shows a slice of its options that follows the
// highlight, so the option Enter picks is the one on screen.
func TestSelectLongListScrollsToHighlight(t *testing.T) {
	var opts []neo.SelectOption
	for i := range 30 {
		opts = append(opts, neo.SelectOption{Value: fmt.Sprintf("v%02d", i), Label: fmt.Sprintf("Option %02d", i)})
	}
	var got string
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.Select(neo.SelectProps{Options: opts, FocusID: "sel", TestID: "sel", OnChange: func(s string) { got = s }}))
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Flush()
	h.Engine().SetFocus("sel")
	h.Flush()
	h.Press(term.KeyEnter)
	for range 25 {
		h.Press(term.KeyDown)
	}
	if !h.Contains("Option 25") || h.Contains("Option 00") {
		t.Fatalf("the list did not scroll to the highlighted option:\n%s", h.ScreenText())
	}
	menu := h.FindByTestID("sel-menu")
	if menu == nil || menu.Rect.Y+menu.Rect.H > 20 {
		t.Fatalf("the open list must fit the window, got %+v", menu)
	}
	h.Press(term.KeyEnter)
	if got != "v25" {
		t.Fatalf("Enter picked %q, want v25", got)
	}
}

func selTestMount(t *testing.T, p neo.SelectProps, got *string) *harness.Harness {
	t.Helper()
	p.FocusID, p.TestID = "sel", "sel"
	p.OnChange = func(s string) { *got = s }
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight}, neo.Select(p))
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	h.Flush()
	return h
}

// selTestRectText is the text of the screen cells inside r, row by row.
func selTestRectText(h *harness.Harness, r term.Rect) string {
	var sb strings.Builder
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			if ch := h.CellAt(x, y).Rune; ch != 0 {
				sb.WriteRune(ch)
			}
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

func selTestOpen(t *testing.T, h *harness.Harness) {
	t.Helper()
	h.Engine().SetFocus("sel")
	h.Flush()
	h.Press(term.KeyEnter)
	if h.FindByTestID("sel-menu") == nil {
		t.Fatalf("Enter on the focused trigger did not open the list:\n%s", h.ScreenText())
	}
}

// The highlight of an open list never rests on a disabled option: it starts on the first
// enabled one, the arrow keys and the wheel step over disabled ones, and hovering a disabled
// row leaves it where it was, so Enter always picks an option that can be chosen.
func TestSelectHighlightSkipsDisabledOptions(t *testing.T) {
	opts := []neo.SelectOption{
		{Value: "x", Label: "Xenon", Disabled: true},
		{Value: "a", Label: "Alpha"},
		{Value: "b", Label: "Beta", Disabled: true},
		{Value: "c", Label: "Gamma"},
		{Value: "d", Label: "Delta", Disabled: true},
	}

	var got string
	h := selTestMount(t, neo.SelectProps{Options: opts}, &got)
	selTestOpen(t, h)
	h.Press(term.KeyEnter)
	if got != "a" {
		t.Fatalf("Enter on a freshly opened list picked %q, want the first enabled option a", got)
	}
	h.Close()

	got = ""
	h = selTestMount(t, neo.SelectProps{Options: opts}, &got)
	selTestOpen(t, h)
	h.Press(term.KeyDown)
	h.Press(term.KeyEnter)
	if got != "c" {
		t.Fatalf("Down then Enter picked %q, want c (b is disabled)", got)
	}
	h.Close()

	got = ""
	h = selTestMount(t, neo.SelectProps{Options: opts}, &got)
	selTestOpen(t, h)
	h.Press(term.KeyDown)
	h.Press(term.KeyDown) // only disabled options below c: the highlight stays on c
	h.Press(term.KeyUp)
	h.Press(term.KeyUp) // only a disabled option above a: the highlight stays on a
	h.Press(term.KeyEnter)
	if got != "a" {
		t.Fatalf("Down, Down, Up, Up then Enter picked %q, want a", got)
	}
	h.Close()

	got = ""
	h = selTestMount(t, neo.SelectProps{Options: opts}, &got)
	selTestOpen(t, h)
	menu := h.FindByTestID("sel-menu")
	h.WheelDown(menu.Rect.X+2, menu.Rect.Y+1)
	h.Press(term.KeyEnter)
	if got != "c" {
		t.Fatalf("WheelDown then Enter picked %q, want c (b is disabled)", got)
	}
	h.Close()

	got = ""
	h = selTestMount(t, neo.SelectProps{Options: opts}, &got)
	selTestOpen(t, h)
	beta := h.FindByTestID("sel-opt-b")
	if beta == nil {
		t.Fatalf("disabled option row missing:\n%s", h.ScreenText())
	}
	h.Hover(beta.Rect.X+1, beta.Rect.Y)
	h.Press(term.KeyEnter)
	if got != "a" {
		t.Fatalf("hovering disabled b then Enter picked %q, want a (the highlight stays put)", got)
	}
	h.Close()

	// A list with nothing enabled has nothing to pick.
	got = ""
	h = selTestMount(t, neo.SelectProps{Options: []neo.SelectOption{{Value: "x", Disabled: true}, {Value: "y", Disabled: true}}}, &got)
	selTestOpen(t, h)
	h.Press(term.KeyDown)
	h.Press(term.KeyEnter)
	if got != "" {
		t.Fatalf("a list of disabled options picked %q", got)
	}
	h.Close()
}

// Closing the list without choosing - Escape, a click outside it, or a click on the trigger -
// drops the filter typed into it: the list opens unfiltered the next time.
func TestSelectCloseClearsFilter(t *testing.T) {
	opts := []neo.SelectOption{{Value: "neo", Label: "Neo"}, {Value: "glass", Label: "Glass"}}
	closers := map[string]func(h *harness.Harness){
		"escape": func(h *harness.Harness) { h.Press(term.KeyEscape) },
		"click outside": func(h *harness.Harness) {
			h.Click(58, 18)
		},
		"trigger click": func(h *harness.Harness) { h.ClickTestID("sel") },
	}
	for name, closeList := range closers {
		var got string
		h := selTestMount(t, neo.SelectProps{Options: opts, Searchable: true}, &got)
		h.ClickTestID("sel")
		if h.FindByTestID("sel-search") == nil {
			t.Fatalf("%s: clicking the trigger did not open the searchable list:\n%s", name, h.ScreenText())
		}
		h.Type("gl")
		if h.FindByTestID("sel-opt-neo") != nil || h.FindByTestID("sel-opt-glass") == nil {
			t.Fatalf("%s: typing gl did not filter the list:\n%s", name, h.ScreenText())
		}
		closeList(h)
		if h.FindByTestID("sel-menu") != nil {
			t.Fatalf("%s: the list is still open:\n%s", name, h.ScreenText())
		}
		h.ClickTestID("sel")
		if h.FindByTestID("sel-opt-neo") == nil || h.FindByTestID("sel-opt-glass") == nil {
			t.Fatalf("%s: the reopened list is still filtered:\n%s", name, h.ScreenText())
		}
		if search := h.FindByTestID("sel-search"); search == nil || strings.Contains(selTestRectText(h, search.Rect), "gl") {
			t.Fatalf("%s: the filter text survived closing:\n%s", name, h.ScreenText())
		}
		if got != "" {
			t.Fatalf("%s: closing without choosing picked %q", name, got)
		}
		h.Close()
	}
}
