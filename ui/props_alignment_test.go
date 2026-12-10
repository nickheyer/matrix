package ui_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

// Every widget's exported Props struct has a Style (style.Style) and a TestID (string): a
// caller can size, place and find any widget the same way. The structs are read from the
// source, so a widget added without them fails here.
func TestEveryWidgetPropsHasStyleAndTestID(t *testing.T) {
	for _, dir := range []string{".", "editor"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		checked := 0
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			src, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			f, err := parser.ParseFile(token.NewFileSet(), file, src, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				ts, ok := n.(*ast.TypeSpec)
				if !ok || !ts.Name.IsExported() || !strings.HasSuffix(ts.Name.Name, "Props") {
					return true
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok {
					return true
				}
				checked++
				types := map[string]string{}
				for _, fld := range st.Fields.List {
					typ := string(src[fld.Type.Pos()-f.FileStart : fld.Type.End()-f.FileStart])
					for _, name := range fld.Names {
						types[name.Name] = typ
					}
				}
				if types["Style"] != "style.Style" {
					t.Errorf("%s: %s has no `Style style.Style` field (has %q)", file, ts.Name.Name, types["Style"])
				}
				if types["TestID"] != "string" {
					t.Errorf("%s: %s has no `TestID string` field (has %q)", file, ts.Name.Name, types["TestID"])
				}
				return true
			})
		}
		if checked == 0 {
			t.Fatalf("no Props structs found in %s", dir)
		}
	}
}

// TestID names each widget's own element, and Style reaches it.
func TestWidgetTestIDAndStyleReachTheWidget(t *testing.T) {
	margin := style.Style{Margin: style.Edges{Left: 3}}
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			ui.Button(ui.ButtonProps{Label: "Go", TestID: "btn", FocusID: "btn", Style: style.Style{Width: style.Cells(20), Margin: style.Edges{Left: 3}}}),
			ui.Badge(ui.BadgeProps{Label: "new", TestID: "badge", Style: margin}),
			ui.Checkbox(ui.CheckboxProps{Label: "check", TestID: "check", Style: margin}),
			ui.Toggle(ui.ToggleProps{Label: "toggle", TestID: "toggle", Style: margin}),
			ui.Panel(ui.PanelProps{Title: "Panel", TestID: "panel", Style: style.Style{Height: style.Cells(3)}}),
			ui.StatusBar(ui.StatusBarProps{TestID: "status", Style: margin}),
			ui.ProgressBar(ui.ProgressBarProps{Value: 0.5, TestID: "progress", Style: style.Style{Width: style.Cells(12), Margin: style.Edges{Left: 3}}}),
			ui.Spinner(ui.SpinnerProps{Label: "busy", TestID: "spinner", Style: margin}),
			ui.Sparkline(ui.SparklineProps{Data: []float64{1, 2, 3}, TestID: "spark", Style: margin}),
			ui.BrailleChart(ui.BrailleChartProps{TestID: "chart", Style: style.Style{Height: style.Cells(3)}}),
			ui.MarkdownWith(ui.MarkdownProps{Source: "hello", TestID: "md", Style: margin}),
			ui.Tabs(ui.TabsProps{Items: []ui.TabItem{{ID: "one", Label: "One"}}, ActiveID: "one", TestID: "tabs", Style: margin}),
			ui.TreeView(ui.TreeViewProps{Items: []ui.TreeItem{{ID: "a", Label: "A"}}, TestID: "tree", Style: style.Style{Height: style.Cells(2)}}),
			ui.ScrollView(ui.ScrollViewProps{TestID: "scroll", Style: style.Style{Height: style.Cells(2)}}, matrix.Text("content")),
			ui.Select(ui.SelectProps{Options: []ui.SelectOption{{Value: "a", Label: "A"}}, Value: "a", TestID: "select", Style: style.Style{Width: style.Cells(18), Margin: style.Edges{Left: 3}}}),
			ui.Scrollbar(ui.ScrollbarProps{Total: 10, Visible: 2, TestID: "bar", Style: style.Style{Height: style.Cells(3), Width: style.Cells(9), Margin: style.Edges{Left: 3}}}),
			ui.TextArea(ui.TextAreaProps{Value: "text", TestID: "area", Style: style.Style{Height: style.Cells(3)}}),
			ui.Tooltip(ui.TooltipProps{Text: "tip", Style: style.Style{Margin: style.Edges{Left: 3}}}, matrix.TextProps("hover me", matrix.HostProps{TestID: "tip-child"})),
			ui.Popover(ui.PopoverProps{Trigger: matrix.TextProps("trigger", matrix.HostProps{TestID: "pop-trigger"}), Style: style.Style{Margin: style.Edges{Left: 3}}}),
		)
	}, 60, 50)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	rect := func(id string) term.Rect {
		t.Helper()
		n := h.FindByTestID(id)
		if n == nil {
			t.Fatalf("no node with TestID %q:\n%s", id, h.ScreenText())
		}
		return n.Rect
	}
	for _, id := range []string{"btn", "badge", "check", "toggle", "status", "progress", "spinner", "spark", "md", "tabs", "select", "bar", "tip-child", "pop-trigger"} {
		if r := rect(id); r.X != 3 {
			t.Errorf("%s: Style.Margin.Left=3 put it at x=%d", id, r.X)
		}
	}
	for _, id := range []string{"panel", "chart", "tree", "scroll", "area"} {
		rect(id)
	}
	if r := rect("btn"); r.W != 20 {
		t.Errorf("button: Style.Width=20 gave width %d", r.W)
	}
	if r := rect("progress"); r.W != 12 {
		t.Errorf("progress bar: Style.Width=12 gave width %d", r.W)
	}
	if r := rect("select"); r.W != 18 {
		t.Errorf("select: Style.Width=18 gave width %d", r.W)
	}
	if r := rect("bar"); r.W != 1 || r.H != 3 {
		t.Errorf("scrollbar: got %dx%d, want it one column wide and Style.Height=3 high", r.W, r.H)
	}
	if rect("tabs-tab-one").Empty() {
		t.Errorf("tab has no rect")
	}
}

// Modal and CommandPalette: TestID names the card, Style is laid over it, and the card stays
// inside the terminal.
func TestOverlayCardsTakeTestIDAndStyle(t *testing.T) {
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.Fragment(
			ui.Modal(ui.ModalProps{Open: true, Title: "Dialog", TestID: "dlg", Style: style.Style{Width: style.Cells(30), MaxWidth: 500, BorderTitle: "Custom"}}, matrix.Text("body")),
		)
	}, 40, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	dlg := h.FindByTestID("dlg")
	if dlg == nil || dlg.Rect.W != 30 {
		t.Fatalf("modal card: %+v, want width 30:\n%s", dlg, h.ScreenText())
	}
	if !h.Contains("Custom") {
		t.Fatalf("modal Style.BorderTitle not applied:\n%s", h.ScreenText())
	}
	h.Resize(24, 16)
	if dlg = h.FindByTestID("dlg"); dlg.Rect.X < 0 || dlg.Rect.X+dlg.Rect.W > 24 {
		t.Fatalf("modal card %+v left the 24-column terminal although Style.MaxWidth asked for more:\n%s", dlg.Rect, h.ScreenText())
	}

	h2, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.CommandPalette(ui.CommandPaletteProps{Open: true, TestID: "pal", Commands: []ui.Command{{ID: "a", Title: "Alpha"}},
			Style: style.Style{Width: style.Cells(50)}})
	}, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()
	if pal := h2.FindByTestID("pal"); pal == nil || pal.Rect.W != 50 {
		t.Fatalf("palette card: %+v, want width 50:\n%s", pal, h2.ScreenText())
	}
}

// A focused Button shows it: markers either side of the label and an underlined label, in
// the same cells the unfocused button occupies.
func TestFocusedButtonIsVisiblyFocused(t *testing.T) {
	for _, variant := range []ui.Variant{ui.VariantDefault, ui.VariantPrimary, ui.VariantGhost, ui.VariantDanger} {
		h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
			return matrix.Col(matrix.HostProps{},
				ui.Button(ui.ButtonProps{Label: "First", FocusID: "first", TestID: "first", Variant: variant}),
				ui.Button(ui.ButtonProps{Label: "Second", FocusID: "second", TestID: "second", Variant: variant}),
				ui.Button(ui.ButtonProps{Label: "Off", FocusID: "off", TestID: "off", Variant: variant, Disabled: true}),
			)
		}, 30, 6)
		if err != nil {
			t.Fatal(err)
		}
		look := func(id string) (text string, underlined bool, r term.Rect) {
			n := h.FindByTestID(id)
			r = n.Rect
			var sb strings.Builder
			for x := r.X; x < r.X+r.W; x++ {
				c := h.CellAt(x, r.Y)
				sb.WriteRune(c.Rune)
				underlined = underlined || c.Attrs&style.AttrUnderline != 0
			}
			return sb.String(), underlined, r
		}
		h.Engine().SetFocus("first")
		h.Flush()
		fText, fUnder, fRect := look("first")
		sText, sUnder, _ := look("second")
		if fText != "▸ First ◂" || !fUnder {
			t.Errorf("variant %d: focused button renders %q (underlined=%v), want markers around an underlined label", variant, fText, fUnder)
		}
		if sText != "  Second  " || sUnder {
			t.Errorf("variant %d: unfocused button renders %q (underlined=%v)", variant, sText, sUnder)
		}
		h.Press(term.KeyTab)
		fText2, fUnder2, fRect2 := look("first")
		sText2, sUnder2, _ := look("second")
		if fText2 != "  First  " || fUnder2 || fRect2 != fRect {
			t.Errorf("variant %d: after focus left, the button renders %q (underlined=%v) at %+v (was %+v)", variant, fText2, fUnder2, fRect2, fRect)
		}
		if sText2 != "▸ Second ◂" || !sUnder2 {
			t.Errorf("variant %d: the newly focused button renders %q (underlined=%v)", variant, sText2, sUnder2)
		}
		// A disabled button is not a focus stop and never shows the treatment.
		h.Press(term.KeyTab)
		if got := h.Engine().ActiveFocusID(); got == "off" {
			t.Errorf("variant %d: Tab focused a disabled button", variant)
		}
		if oText, oUnder, _ := look("off"); oText != "  Off  " || oUnder {
			t.Errorf("variant %d: disabled button renders %q (underlined=%v)", variant, oText, oUnder)
		}
		h.Close()
	}
}

// TextArea hands everything the editor understands on to it.
func TestTextAreaForwardsEditorProps(t *testing.T) {
	var cursors [][2]int
	var value string
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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
