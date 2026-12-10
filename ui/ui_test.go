package ui_test

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/editor"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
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

	h, err := matrix.NewTestApp(app, 80, 24)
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

	h, err := matrix.NewTestApp(app, 60, 10)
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

	h, err := matrix.NewTestApp(app, 80, 24)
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

func TestCheckboxAndToggleTightHitTarget(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		chk, setChk := matrix.UseState(c, false)
		tog, setTog := matrix.UseState(c, false)
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Cells(60), Height: style.Cells(10), Gap: 1, Padding: style.Pad(1)}},
			ui.Checkbox(ui.CheckboxProps{Label: "Opt A", Checked: chk, TestID: "chk-a", OnChange: setChk}),
			ui.Toggle(ui.ToggleProps{Label: "Opt B", Value: tog, TestID: "tog-b", OnChange: setTog}),
			matrix.Text(fmt.Sprintf("chk=%v tog=%v", chk, tog)),
		)
	}

	h, err := matrix.NewTestApp(app, 64, 12)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	chkNode := h.FindByTestID("chk-a")
	togNode := h.FindByTestID("tog-b")
	if chkNode == nil || togNode == nil {
		t.Fatal("expected chk-a and tog-b nodes")
	}
	// Hit rect MUST hug the control + label, NOT stretch across the entire 58-cell panel row!
	if chkNode.Rect.W >= 20 || togNode.Rect.W >= 20 {
		t.Fatalf("expected tight inline-flex hit targets (<20 cols), got chk.W=%d tog.W=%d", chkNode.Rect.W, togNode.Rect.W)
	}

	// Clicking far-right empty whitespace on the same row must NOT toggle either control!
	h.Click(chkNode.Rect.X+40, chkNode.Rect.Y)
	h.Click(togNode.Rect.X+40, togNode.Rect.Y)
	if !h.Contains("chk=false tog=false") {
		t.Fatalf("clicking empty row space must not toggle controls:\n%s", h.ScreenText())
	}

	// Clicking directly on the control/label DOES toggle!
	h.ClickTestID("chk-a")
	h.ClickTestID("tog-b")
	if !h.Contains("chk=true tog=true") || !h.Contains("[✓]") {
		t.Fatalf("expected clicking controls to toggle and render crisp [✓]:\n%s", h.ScreenText())
	}
}

func TestSelectPreHighlightsCurrentValueAndWheelScrollsSelection(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		role, setRole := matrix.UseState(c, "designer")
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.Pad(1), Gap: 1}},
			ui.Select(ui.SelectProps{
				Value:  role,
				TestID: "role-select",
				Options: []ui.SelectOption{
					{Value: "engineer", Label: "Staff Engineer"},
					{Value: "designer", Label: "Design Technologist"},
					{Value: "sre", Label: "Site Reliability Engineer"},
				},
				OnChange: setRole,
			}),
			matrix.Text("selected="+role),
		)
	}

	h, err := matrix.NewTestApp(app, 70, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Open dropdown: second option ("Design Technologist") must be pre-highlighted!
	if !h.ClickTestID("role-select") {
		t.Fatal("role-select not found")
	}
	popup := h.FindByTestID("role-select-select-popup")
	if popup == nil {
		t.Fatalf("expected select-popup open:\n%s", h.ScreenText())
	}

	// Scroll wheel down once from pre-highlighted "designer" (idx 1) -> highlights "sre" (idx 2),
	// then press Enter to confirm!
	h.WheelDown(popup.Rect.X+4, popup.Rect.Y+2)
	h.Press(term.KeyEnter)
	if !h.Contains("selected=sre") {
		t.Fatalf("expected WheelDown + Enter from pre-highlighted designer to select sre, got:\n%s", h.ScreenText())
	}

	// Re-open: now "sre" (idx 2) is pre-highlighted; WheelUp twice -> "engineer" (idx 0), Enter confirms!
	h.ClickTestID("role-select")
	popup = h.FindByTestID("role-select-select-popup")
	h.WheelUp(popup.Rect.X+4, popup.Rect.Y+2)
	h.WheelUp(popup.Rect.X+4, popup.Rect.Y+2)
	h.Press(term.KeyEnter)
	if !h.Contains("selected=engineer") {
		t.Fatalf("expected WheelUp x2 + Enter from sre to select engineer, got:\n%s", h.ScreenText())
	}
}

func screenLines(h *matrix.TestApp) []string {
	lines := strings.Split(h.ScreenText(), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	return lines
}

type listProbe struct {
	selected  int
	activated int
}

// focusedList renders a focusable VirtualList whose selection/activation is recorded in pr.
func focusedList(c *matrix.Ctx, pr *listProbe, focusID string, autoFocus bool) matrix.Node {
	sel, setSel := matrix.UseState(c, 0)
	pr.selected = sel
	return ui.VirtualList(ui.VirtualListProps{
		ItemCount: 10,
		Selected:  sel,
		FocusID:   focusID,
		AutoFocus: autoFocus,
		Style:     style.Style{Height: style.Cells(8)},
		OnSelect:  setSel,
		OnActivate: func(int) {
			pr.activated++
		},
		RenderRow: func(i int, _ bool) matrix.Node { return matrix.Text(fmt.Sprintf("row %d", i)) },
	})
}

func listProbeComponent(c *matrix.Ctx, p struct {
	pr        *listProbe
	id        string
	autoFocus bool
}) matrix.Node {
	return focusedList(c, p.pr, p.id, p.autoFocus)
}

func probeList(pr *listProbe, id string, autoFocus bool) matrix.Node {
	return matrix.FC(listProbeComponent, struct {
		pr        *listProbe
		id        string
		autoFocus bool
	}{pr, id, autoFocus})
}

// Under StrictMode (effects mount, unmount and mount again) the overlay focus handling must
// keep focus on the Modal's auto-focused control instead of re-grabbing it for the dialog.
func TestModalFocusUnderStrictMode(t *testing.T) {
	pr := &listProbe{}
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		open, so := matrix.UseState(c, false)
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Matches("ctrl+p") {
				so(true)
			}
		})
		var m matrix.Node
		if open {
			m = ui.Modal(ui.ModalProps{Open: true, Title: "Quick open", OnClose: func() { so(false) }},
				ui.Combobox(ui.ComboboxProps{
					Options:   []ui.ComboboxOption{{Value: "a", Label: "a_tall.go"}},
					FocusID:   "qo",
					AutoFocus: true,
				}))
		}
		return matrix.StrictMode(matrix.Col(matrix.HostProps{}, probeList(pr, "list", true), m))
	}, 80, 24, matrix.WithStrictMode())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'p', Mod: term.ModCtrl})
	if got := h.Engine().ActiveFocusID(); got != "qo" {
		t.Fatalf("focus after opening modal under StrictMode = %q, want the auto-focused combobox", got)
	}
	h.Press(term.KeyEscape) // closes the combobox dropdown if open, else the modal
	if h.Contains("Quick open") {
		h.Press(term.KeyEscape)
	}
	if got := h.Engine().ActiveFocusID(); got != "list" {
		t.Fatalf("focus after closing modal under StrictMode = %q, want %q", got, "list")
	}
}

// mountPopoverOverLists mounts two focusable lists ("first", "second") and a Popover with the
// given content, focuses "second" and returns the harness and the popover's open setter.
func mountPopoverOverLists(t *testing.T, opts matrix.Option, props ui.PopoverProps, content ...matrix.Node) (*matrix.TestApp, func(bool), *listProbe) {
	t.Helper()
	first, second := &listProbe{}, &listProbe{}
	var setOpen func(bool)
	root := func(c *matrix.Ctx) matrix.Node {
		open, so := matrix.UseState(c, false)
		setOpen = so
		pp := props
		pp.Open = open
		pp.OnClose = func() { so(false) }
		pp.Anchor = term.Rect{X: 30, Y: 2, W: 4, H: 1}
		return matrix.Col(matrix.HostProps{},
			probeList(first, "first", false),
			probeList(second, "second", false),
			ui.Popover(pp, content...),
		)
	}
	var h *matrix.TestApp
	var err error
	if opts != nil {
		h, err = matrix.NewTestApp(root, 60, 24, opts)
	} else {
		h, err = matrix.NewTestApp(root, 60, 24)
	}
	if err != nil {
		t.Fatal(err)
	}
	h.Engine().SetFocus("second")
	h.Flush()
	return h, setOpen, second
}

// Closing a Popover whose control held focus hands focus back to the widget focused before it
// opened, not to whichever widget registered first.
func TestPopoverReturnsFocusFromInsideOnClose(t *testing.T) {
	for _, strict := range []bool{false, true} {
		var opts matrix.Option
		if strict {
			opts = matrix.WithStrictMode()
		}
		h, setOpen, _ := mountPopoverOverLists(t, opts, ui.PopoverProps{},
			ui.TextInput(ui.TextInputProps{FocusID: "pop-input", AutoFocus: true}))
		setOpen(true)
		h.Flush()
		if got := h.Engine().ActiveFocusID(); got != "pop-input" {
			t.Fatalf("strict=%v: focus while open = %q, want the auto-focused input", strict, got)
		}
		h.Press(term.KeyEscape)
		if got := h.Engine().ActiveFocusID(); got != "second" {
			t.Fatalf("strict=%v: focus after closing the popover = %q, want %q", strict, got, "second")
		}
		h.Close()
	}
}

// A non-modal Popover (KeepOpenOnOutsideClick) that closes while the user works in another
// widget leaves focus on that widget.
func TestPopoverKeepsFocusTheUserMovedOutside(t *testing.T) {
	h, setOpen, _ := mountPopoverOverLists(t, nil, ui.PopoverProps{KeepOpenOnOutsideClick: true},
		ui.TextInput(ui.TextInputProps{FocusID: "pop-input", AutoFocus: true}))
	defer h.Close()
	setOpen(true)
	h.Flush()
	h.Engine().SetFocus("first")
	h.Flush()
	h.Press(term.KeyEscape)
	if h.Engine().ActiveFocusID() != "first" {
		t.Fatalf("closing the popover moved focus from %q to %q", "first", h.Engine().ActiveFocusID())
	}
}

// TestID names each widget's own element, and Style reaches it.
func TestWidgetTestIDAndStyleReachTheWidget(t *testing.T) {
	margin := style.Style{Margin: style.Edges{Left: 3}}
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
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

const (
	benchRows     = 1_000_000
	benchPrepends = 1 << 20 // ids available for rows inserted above row 0
)

// benchIDs[benchPrepends+i] is the id of row i of the initial list; rows inserted above it take
// the ids below, rows appended after it the ids above.
var benchIDs = sync.OnceValue(func() []string {
	ids := make([]string, benchPrepends+benchRows+benchPrepends)
	for i := range ids {
		ids[i] = strconv.Itoa(i - benchPrepends)
	}
	return ids
})

type benchSpan struct{ first, count int } // the rows are ids first .. first+count-1

// keyedRow is one item of a keyed list: lines lines of text, each naming the item and the line.
type keyedRow struct {
	id    string
	lines int
}

func keyedRowsFrom(first, n int) []keyedRow {
	rows := make([]keyedRow, n)
	for i := range rows {
		id := first + i
		rows[i] = keyedRow{id: fmt.Sprintf("r%d", id), lines: 1 + (id*5)%4}
	}
	return rows
}

// oneFrame applies a state change from an input event, which renders synchronously (a change
// made outside an event renders in time slices), and then renders exactly one frame.
type oneFrame struct{ apply func() }

// use installs the key handler that applies the change; call it from the root component.
func (o *oneFrame) use(c *matrix.Ctx) {
	matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
		if ev.Key == term.KeyF5 && o.apply != nil {
			o.apply()
			o.apply = nil
		}
	})
}

func (o *oneFrame) run(h *matrix.TestApp, change func()) {
	o.apply = change
	h.Engine().InjectEvent(term.KeyEvent{Key: term.KeyF5})
	h.Step(0)
}

// assertWheelBurstEquivalent mounts the same UI twice and checks that n wheel notches delivered
// in ONE input burst (several events handled before the next render, as the runtime does for a
// fast scroll / touchpad) leave the screen exactly as n separately rendered notches do.
func assertWheelBurstEquivalent(t *testing.T, w, hgt int, root func(c *matrix.Ctx) matrix.Node, prep func(h *matrix.TestApp), x, y int, action term.MouseAction, n int) {
	t.Helper()
	mount := func() *matrix.TestApp {
		h, err := matrix.NewTestApp(root, w, hgt)
		if err != nil {
			t.Fatal(err)
		}
		if prep != nil {
			prep(h)
		}
		return h
	}
	sig := func(h *matrix.TestApp) string { return screenSignature(h, w, hgt) }
	sep := mount()
	defer sep.Close()
	for i := 0; i < n; i++ {
		sep.Engine().InjectEvent(term.MouseEvent{X: x, Y: y, Action: action})
		sep.Flush()
	}
	burst := mount()
	defer burst.Close()
	initial := sig(burst)
	for i := 0; i < n; i++ {
		burst.Engine().InjectEvent(term.MouseEvent{X: x, Y: y, Action: action})
	}
	burst.Flush()
	if sig(sep) == initial {
		t.Fatalf("test setup: %d separate notches did not change the screen", n)
	}
	if sig(burst) != sig(sep) {
		t.Fatalf("%d wheel notches in one burst != %d separate notches\nburst:\n%s\nseparate:\n%s",
			n, n, burst.ScreenText(), sep.ScreenText())
	}
}

// screenSignature captures glyphs and background colours (highlight moves change only BG).
func screenSignature(h *matrix.TestApp, w, hgt int) string {
	var sb strings.Builder
	for y := 0; y < hgt; y++ {
		for x := 0; x < w; x++ {
			c := h.CellAt(x, y)
			fmt.Fprintf(&sb, "%c%v|", c.Rune, c.BG)
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

type testDocHighlighter struct {
	prepared bool
}

func (d *testDocHighlighter) PrepareDocument(_ *editor.Document) {
	d.prepared = true
}

func (d *testDocHighlighter) HighlightLine(_ int, lineText string) []editor.TokenSpan {
	if len(lineText) < 2 {
		return nil
	}
	return []editor.TokenSpan{
		{Start: 1, End: min(len(lineText), 4), FG: style.RGB(120, 220, 140), Attrs: style.AttrBold},
	}
}

func TestNavigationSplitPaneTreeViewScrollViewAndSelect(t *testing.T) {
	var selectedTree string
	var ratioChanged float64
	var selVal string

	treeItems := []ui.TreeItem{
		{
			ID: "root1", Label: "RootDir", Icon: "D", Meta: "2",
			Children: []ui.TreeItem{
				{ID: "leaf1", Label: "Leaf One", Meta: "1KB"},
				{ID: "leaf2", Label: "Leaf Two"},
			},
		},
		{ID: "root2", Label: "Alone"},
	}

	var manyOpts []ui.SelectOption
	for i := 0; i < 14; i++ {
		manyOpts = append(manyOpts, ui.SelectOption{Value: fmt.Sprintf("v%02d", i), Label: fmt.Sprintf("Opt %02d", i)})
	}

	var scrollLines []matrix.Node
	for i := 0; i < 20; i++ {
		scrollLines = append(scrollLines, matrix.Text(fmt.Sprintf("SV-Line-%02d", i)).WithKey(fmt.Sprintf("sv-%d", i)))
	}

	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		ratio, setRatio := matrix.UseState(c, 0.4)
		svVal, setSVVal := matrix.UseState(c, "v00")
		tabID, setTabID := matrix.UseState(c, "t1")
		selVal = svVal

		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			ui.Tabs(ui.TabsProps{
				ActiveID: tabID,
				OnChange: setTabID,
				Items: []ui.TabItem{
					{ID: "t1", Label: "Tab1"},
					{ID: "t2", Label: "Tab2", Badge: "9"},
				},
			}),
			ui.SplitPane(ui.SplitPaneProps{
				Direction:     style.Row,
				Ratio:         ratio,
				OnRatioChange: func(r float64) { ratioChanged = r; setRatio(r) },
				Style:         style.Style{FlexGrow: 1},
				First: ui.TreeView(ui.TreeViewProps{
					Items:      treeItems,
					SelectedID: selectedTree,
					FocusID:    "tv",
					Style:      style.Style{Width: style.Pct(100), Height: style.Pct(100)},
					OnSelect:   func(it ui.TreeItem) { selectedTree = it.ID },
				}),
				Second: ui.SplitPane(ui.SplitPaneProps{
					Direction:    style.Column,
					InitialRatio: 0.5,
					Style:        style.Style{Width: style.Pct(100), Height: style.Pct(100)},
					First: ui.ScrollView(ui.ScrollViewProps{
						FocusID: "sv",
						Style:   style.Style{Width: style.Pct(100), Height: style.Pct(100), Border: style.BorderSingle},
					}, scrollLines...),
					Second: ui.Select(ui.SelectProps{
						Options:  manyOpts,
						Value:    svVal,
						FocusID:  "sel",
						TestID:   "sel-big",
						OnChange: setSVVal,
					}),
				}),
			}),
		)
	}, 80, 22)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("RootDir") || !h.Contains("Leaf One") || !h.Contains("SV-Line-00") {
		t.Fatalf("expected SplitPane/TreeView/ScrollView rendered:\n%s", h.ScreenText())
	}

	// Tabs click navigation.
	h.ClickText("Tab2 (9)")
	h.ClickText("Tab1")

	// Drag SplitPane dividers (first is row divider, second is column divider).
	divs := h.FindAllByTestID("split-divider")
	if len(divs) < 2 {
		t.Fatalf("expected 2 split-dividers, got %d", len(divs))
	}
	h.Drag(divs[0].Rect.X, divs[0].Rect.Y+1, divs[0].Rect.X+6, divs[0].Rect.Y+1)
	h.Drag(divs[1].Rect.X+2, divs[1].Rect.Y, divs[1].Rect.X+2, divs[1].Rect.Y+2)
	if ratioChanged == 0 {
		t.Fatal("expected SplitPane OnRatioChange fired")
	}

	// TreeView click to collapse RootDir, then re-expand + navigate.
	h.ClickText("RootDir")
	if h.Contains("Leaf One") {
		t.Fatalf("expected Leaf One collapsed after clicking RootDir:\n%s", h.ScreenText())
	}
	h.Engine().SetFocus("tv")
	h.Flush()
	h.Press(term.KeyEnter) // re-expand RootDir
	if !h.Contains("Leaf One") {
		t.Fatalf("expected Leaf One re-expanded on Enter:\n%s", h.ScreenText())
	}
	h.Press(term.KeyDown)
	h.Press(term.KeyEnter)
	if selectedTree == "" {
		t.Fatal("expected TreeView OnSelect fired")
	}

	// ScrollView keyboard & wheel scrolling.
	h.Engine().SetFocus("sv")
	h.Flush()
	h.Press(term.KeyDown)
	h.Press(term.KeyPageDown)
	h.Press(term.KeyEnd)
	if !h.Contains("SV-Line-19") {
		t.Fatalf("expected ScrollView End to scroll to SV-Line-19:\n%s", h.ScreenText())
	}
	h.Press(term.KeyUp)
	h.Press(term.KeyPageUp)
	h.Press(term.KeyHome)
	if svLine := h.FindByText("SV-Line-00"); svLine != nil {
		h.WheelDown(svLine.Rect.X+1, svLine.Rect.Y)
		h.WheelUp(svLine.Rect.X+1, svLine.Rect.Y)
	}

	// Select with >10 items: Down, Up, PageDown, PageUp, Home, End, Space confirm, plus Esc/backdrop close.
	h.ClickTestID("sel-big")
	h.Press(term.KeyDown)
	h.Press(term.KeyUp)
	h.Press(term.KeyPageDown)
	h.Press(term.KeyPageUp)
	h.Press(term.KeyHome)
	h.Press(term.KeyEscape)
	h.ClickTestID("sel-big")
	h.Press(term.KeyEnd)
	h.Press(term.KeySpace)
	if selVal != "v13" {
		t.Fatalf("expected Select End+Space to pick v13, got %q", selVal)
	}
}

func TestOverlaysModalCommandPaletteAndToastStack(t *testing.T) {
	var modalClosed, paletteClosed, ran bool
	var modalBody []matrix.Node
	for i := 0; i < 16; i++ {
		modalBody = append(modalBody, matrix.Text(fmt.Sprintf("ModalRow-%02d", i)))
	}

	var cmds []ui.Command
	for i := 0; i < 14; i++ {
		idx := i
		cmds = append(cmds, ui.Command{
			ID:       fmt.Sprintf("c%d", idx),
			Category: "Cat",
			Title:    fmt.Sprintf("Command %02d", idx),
			Shortcut: "Alt+X",
			Action:   func() { ran = true },
		})
	}

	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		showModal, setShowModal := matrix.UseState(c, true)
		showPal, setShowPal := matrix.UseState(c, false)
		var setToasts func([]ui.Toast)
		toasts, st := matrix.UseState(c, []ui.Toast{
			{ID: "1", Title: "Success", Message: "Done", Variant: ui.VariantSuccess, OnDismiss: func() { setToasts(nil) }},
			{ID: "2", Title: "Warning", Message: "Careful", Variant: ui.VariantWarning},
			{ID: "3", Title: "Danger", Message: "Boom", Variant: ui.VariantDanger},
		})
		setToasts = st

		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Matches("ctrl+p") {
				ev.StopPropagation()
				setShowPal(true)
			}
		})

		return matrix.Box(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			ui.Modal(ui.ModalProps{
				Open:    showModal,
				Title:   "Dialog Title",
				Footer:  ui.Button(ui.ButtonProps{Label: "OK", OnClick: func() { setShowModal(false) }}),
				OnClose: func() { modalClosed = true; setShowModal(false) },
			}, modalBody...),
			ui.CommandPalette(ui.CommandPaletteProps{
				Open:     showPal,
				Commands: cmds,
				OnClose:  func() { paletteClosed = true; setShowPal(false) },
			}),
			ui.ToastStack(nil),
			ui.ToastStack(toasts),
		)
	}, 90, 22)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Modal scroll + click inside doesn't close + backdrop click closes.
	h.WheelDown(45, 10)
	h.WheelUp(45, 10)
	h.Click(45, 10) // inside modal
	if modalClosed {
		t.Fatal("clicking inside Modal should not close it")
	}
	h.Click(0, 0) // backdrop
	if !modalClosed {
		t.Fatal("expected backdrop click to close Modal")
	}

	// Open CommandPalette with >10 commands, scroll/page/up/down/home/end/hover/filter-miss/esc/execute.
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'p', Mod: term.ModCtrl})
	h.Press(term.KeyDown)
	h.Press(term.KeyUp)
	h.Press(term.KeyPageDown)
	h.Press(term.KeyPageUp)
	h.Press(term.KeyEnd)
	h.Press(term.KeyHome)
	h.WheelDown(45, 8)
	h.WheelUp(45, 8)
	if row := h.FindByText("Command 02"); row != nil {
		h.Hover(row.Rect.X+1, row.Rect.Y)
	}
	h.Press(term.KeyEscape)
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'p', Mod: term.ModCtrl})
	h.Type("zzzzz")
	if !h.Contains("No matching commands") {
		t.Fatalf("expected 'No matching commands' in CommandPalette:\n%s", h.ScreenText())
	}
	for i := 0; i < 5; i++ {
		h.Press(term.KeyBackspace)
	}
	h.ClickText("Command 00")
	if !paletteClosed || !ran {
		t.Fatalf("expected clicking CommandPalette item to run and close: closed=%v ran=%v", paletteClosed, ran)
	}
	// Click toast card to trigger ToastStack OnDismiss.
	if toastNode := h.FindByText("Success"); toastNode != nil {
		h.Click(toastNode.Rect.X, toastNode.Rect.Y)
	}
}

func TestPrimitivesAndDataVizWidgets(t *testing.T) {
	dh := &testDocHighlighter{}
	var btnClicks int

	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Gap: 0}},
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 1, Height: style.Cells(1)}},
				ui.Button(ui.ButtonProps{Label: "Def", TestID: "b-def", OnClick: func() { btnClicks++ }}),
				ui.Button(ui.ButtonProps{Label: "Pri", Icon: "★", Variant: ui.VariantPrimary, FocusID: "b-pri", OnClick: func() { btnClicks++ }}),
				ui.Button(ui.ButtonProps{Label: "Sec", Variant: ui.VariantSecondary}),
				ui.Button(ui.ButtonProps{Label: "Gh", Variant: ui.VariantGhost, TestID: "b-gh"}),
				ui.Button(ui.ButtonProps{Label: "Suc", Variant: ui.VariantSuccess}),
				ui.Button(ui.ButtonProps{Label: "Wrn", Variant: ui.VariantWarning}),
				ui.Button(ui.ButtonProps{Label: "Dng", Variant: ui.VariantDanger}),
				ui.Button(ui.ButtonProps{Label: "Dis", Disabled: true, TestID: "b-dis", OnClick: func() { btnClicks += 100 }}),
			),
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 1, Height: style.Cells(1)}},
				ui.Badge(ui.BadgeProps{Label: "D", Variant: ui.VariantDefault}),
				ui.Badge(ui.BadgeProps{Label: "P", Variant: ui.VariantPrimary}),
				ui.Badge(ui.BadgeProps{Label: "S", Variant: ui.VariantSuccess}),
				ui.Badge(ui.BadgeProps{Label: "W", Variant: ui.VariantWarning}),
				ui.Badge(ui.BadgeProps{Label: "E", Variant: ui.VariantDanger}),
				ui.Badge(ui.BadgeProps{Label: "I", Variant: ui.VariantInfo}),
				ui.Spinner(ui.SpinnerProps{Label: "Spin", Color: style.RGB(10, 200, 250)}),
			),
			ui.Panel(
				ui.PanelProps{
					Title:       "MetricsPanel",
					Subtitle:    "v1",
					Focused:     true,
					HeaderRight: matrix.Text("HDR"),
					Style:       style.Style{Height: style.Cells(8)},
				},
				ui.Divider("DivLbl"),
				ui.ProgressBar(ui.ProgressBarProps{Value: 0.45, Label: "DL", ShowPercent: true, Width: style.Cells(40)}),
				ui.Sparkline(ui.SparklineProps{Data: []float64{1, 3, 2, 8, 5, 10, 4, 9, 6, 12}, Height: 2}),
				ui.Sparkline(ui.SparklineProps{Data: []float64{5, 5, 5}, Height: 1}),
			),
			ui.MarkdownWith(ui.MarkdownProps{
				Source: "## H2\n### H3\n- Item A\n* Item B\n---\n```doc\nhello code\n```\n```go\nfunc f() {}\n```\n```none\nplain\n```\n```unclosed\nstill code",
				Highlight: func(lang string) editor.Highlighter {
					switch lang {
					case "doc":
						return dh
					case "go":
						return editor.GoHighlighter(nil)
					default:
						return nil
					}
				},
			}),
			ui.StatusBar(ui.StatusBarProps{
				Left:  []matrix.Node{matrix.Text("LEFT")},
				Hints: []ui.KeyHint{{Key: "q", Label: "Quit"}},
				Right: []matrix.Node{matrix.Text("RIGHT")},
			}),
		)
	}, 100, 42)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Hover buttons, click primary & disabled, trigger keyboard Enter on focused button.
	if b := h.FindByTestID("b-gh"); b != nil {
		h.Hover(b.Rect.X+1, b.Rect.Y)
	}
	if b := h.FindByTestID("b-def"); b != nil {
		h.Hover(b.Rect.X+1, b.Rect.Y)
	}
	h.ClickTestID("b-dis")
	h.ClickTestID("b-def")
	h.Engine().SetFocus("b-pri")
	h.Flush()
	h.Press(term.KeyEnter)
	if btnClicks != 2 {
		t.Fatalf("expected 2 button clicks (disabled ignored), got %d", btnClicks)
	}
	if !dh.prepared {
		t.Fatal("expected MarkdownWith DocumentHighlighter.PrepareDocument called")
	}

	// Advance spinner clock.
	h.AdvanceClock(240 * time.Millisecond)

	txt := h.ScreenText()
	for _, want := range []string{"MetricsPanel", "HDR", "DivLbl", "DL", "45%", "H2", "H3", "Item A", "Item B", "hello code", "plain", "LEFT", "RIGHT"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("missing %q in primitives/dataviz screen:\n%s", want, txt)
		}
	}
}

func TestTextInputTextAreaAndComboboxCoverage(t *testing.T) {
	var submitted string
	var customPicked string

	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		val, setVal := matrix.UseState(c, "hello world")
		taVal, setTAVal := matrix.UseState(c, "line1\nline2")
		cbVal, setCBVal := matrix.UseState(c, "")

		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Gap: 1}},
			ui.TextInput(ui.TextInputProps{
				Value:       val,
				Prefix:      ">",
				Placeholder: "enter...",
				Password:    false,
				FocusID:     "ti",
				AutoFocus:   true,
				TestID:      "ti",
				Style:       style.Style{Width: style.Cells(20)},
				OnChange:    setVal,
				OnSubmit:    func(s string) { submitted = s },
			}),
			ui.TextArea(ui.TextAreaProps{
				Value:       taVal,
				LineNumbers: true,
				Style:       style.Style{Height: style.Cells(4)},
				HighlightLine: func(ln int, _ string) style.Color {
					if ln == 0 {
						return style.RGB(100, 200, 100)
					}
					return style.NoColor
				},
				OnChange: setTAVal,
			}),
			ui.Combobox(ui.ComboboxProps{
				Value:       cbVal,
				AllowCustom: true,
				MaxVisible:  2,
				FocusID:     "cb",
				TestID:      "cb",
				Options: []ui.ComboboxOption{
					{Value: "a", Label: "Alpha"},
					{Value: "b", Label: "Beta", Disabled: true},
					{Value: "c", Label: "Gamma"},
				},
				OnChange: func(v string) { customPicked = v; setCBVal(v) },
			}),
		)
	}, 60, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Exercise TextInput word moves, delete, ctrl+w, ctrl+u, paste, click, submit.
	h.Press(term.KeyHome)
	h.SendKey(term.KeyEvent{Key: term.KeyRight, Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyLeft, Mod: term.ModCtrl})
	h.Press(term.KeyEnd)
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'w', Mod: term.ModCtrl})
	h.Paste(" pasted-long-text")
	h.Press(term.KeyLeft)
	h.Press(term.KeyDelete)
	h.Press(term.KeyBackspace)
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'u', Mod: term.ModCtrl})
	h.Type("ok")
	h.Press(term.KeyEnter)
	if submitted != "ok" {
		t.Fatalf("expected submitted 'ok', got %q", submitted)
	}
	if ti := h.FindByTestID("ti"); ti != nil {
		h.Click(ti.Rect.X+2, ti.Rect.Y+1)
	}

	// Combobox: PageDown/PageUp, AllowCustom submit, Esc.
	h.ClickTestID("cb")
	h.Press(term.KeyPageDown)
	h.Press(term.KeyPageUp)
	h.Type("my-custom")
	h.Press(term.KeyEnter)
	if customPicked != "my-custom" {
		t.Fatalf("expected AllowCustom 'my-custom', got %q", customPicked)
	}
}
