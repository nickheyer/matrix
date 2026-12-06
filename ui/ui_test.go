package ui_test

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/testutil"
	"github.com/nickheyer/matrix/ui"
)

func TestControlsTabsCheckboxToggleAndMarkdown(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		checked, setChecked := matrix.UseState(c, false)
		enabled, setEnabled := matrix.UseState(c, true)
		tab, setTab := matrix.UseState(c, "a")

		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Gap: 1, Padding: style.Pad(1)}},
			ui.Tabs(ui.TabsProps{
				ActiveID: tab,
				OnChange: setTab,
				Items: []ui.TabItem{
					{ID: "a", Label: "Alpha"},
					{ID: "b", Label: "Beta", Badge: "2"},
				},
			}),
			ui.Checkbox(ui.CheckboxProps{Label: "Accept Terms", Checked: checked, OnChange: setChecked}),
			ui.Toggle(ui.ToggleProps{Label: "Live Mode", Value: enabled, OnChange: setEnabled}),
			ui.Markdown("# Title\n- **Bold Lead**: details here\n> quoted note"),
			matrix.Text(fmt.Sprintf("state:tab=%s chk=%v tog=%v", tab, checked, enabled)),
		)
	}

	h, err := testutil.New(app, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("Alpha") || !h.Contains("Beta (2)") || !h.Contains("Bold Lead") {
		t.Fatalf("expected tabs & bold markdown rendered, got:\n%s", h.ScreenText())
	}
	// Ensure raw markdown ** asterisks were stripped!
	if h.Contains("**Bold Lead**") {
		t.Fatalf("expected ** markdown syntax to be stripped and styled, got:\n%s", h.ScreenText())
	}

	// Space toggles focused Checkbox ("Accept Terms")
	h.Press(term.KeySpace)
	if !h.Contains("chk=true") {
		t.Fatalf("expected Space to toggle Checkbox, got:\n%s", h.ScreenText())
	}
	// Tab to Toggle and flip with Space
	h.Press(term.KeyTab)
	h.Press(term.KeySpace)
	if !h.Contains("tog=false") {
		t.Fatalf("expected Tab + Space to flip Toggle, got:\n%s", h.ScreenText())
	}
}

func TestTextInputUndoRedoAndClickCursor(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		val, setVal := matrix.UseState(c, "")
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			ui.TextInput(ui.TextInputProps{
				Value:     val,
				AutoFocus: true,
				TestID:    "ti",
				OnChange:  setVal,
			}),
			matrix.Text("val=["+val+"]"),
		)
	}

	h, err := testutil.New(app, 60, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	h.Type("abc")
	if !h.Contains("val=[abc]") {
		t.Fatalf("expected val=[abc], got:\n%s", h.ScreenText())
	}
	// Undo removes 'c' -> "ab"
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'z', Mod: term.ModCtrl})
	if !h.Contains("val=[ab]") {
		t.Fatalf("expected Ctrl+Z undo to val=[ab], got:\n%s", h.ScreenText())
	}
	// Redo restores 'c' -> "abc"
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'y', Mod: term.ModCtrl})
	if !h.Contains("val=[abc]") {
		t.Fatalf("expected Ctrl+Y redo to val=[abc], got:\n%s", h.ScreenText())
	}
}

func TestTextAreaUndoRedoPasteAndDataViz(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		code, setCode := matrix.UseState(c, "hello")
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Gap: 1}},
			ui.TextArea(ui.TextAreaProps{
				Value:       code,
				LineNumbers: true,
				Style:       style.Style{Height: style.Cells(6)},
				OnChange:    setCode,
			}),
			ui.BrailleChart(ui.BrailleChartProps{
				Title: "Metrics",
				Unit:  "%",
				Series: []ui.BrailleSeries{
					{Label: "CPU", Data: []float64{10, 40, 80, 60, 90}},
				},
				Style: style.Style{Height: style.Cells(5)},
			}),
			ui.BarChart([]ui.BarItem{
				{Label: "alpha", Value: 75.5},
				{Label: "beta", Value: 42.0},
			}),
		)
	}

	h, err := testutil.New(app, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Paste multi-line snippet at cursor (col 0)
	h.Paste("lineA\nlineB-")
	if !h.Contains("lineA") || !h.Contains("lineB-hello") {
		t.Fatalf("expected multi-line paste in TextArea, got:\n%s", h.ScreenText())
	}
	// Undo restores original "hello"
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'z', Mod: term.ModCtrl})
	if h.Contains("lineA") || !h.Contains("hello") {
		t.Fatalf("expected Ctrl+Z undo in TextArea, got:\n%s", h.ScreenText())
	}
	// Verify BrailleChart and BarChart values rendered cleanly
	if !h.Contains("CPU  90.0%") || !h.Contains("75.5") || !h.Contains("42.0") {
		t.Fatalf("expected BrailleChart & BarChart outputs, got:\n%s", h.ScreenText())
	}
}
