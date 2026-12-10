package ui_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
	"github.com/nickheyer/matrix/ui/editor"
)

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

	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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
			Run:      func() { ran = true },
		})
	}

	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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

	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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

	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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

func TestVirtualListVariableAutoMeasureTableAndScrollbarAndFileBrowser(t *testing.T) {
	tmp := t.TempDir()
	_ = os.MkdirAll(filepath.Join(tmp, "sub"), 0o755)
	_ = os.WriteFile(filepath.Join(tmp, "sub", "f.go"), []byte("package sub\n"), 0o644)
	_ = os.WriteFile(filepath.Join(tmp, "big.bin"), make([]byte, 2048), 0o644)

	var sortKey string
	var sortDesc bool
	var listSel int
	var rootChanged string

	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		sel, setSel := matrix.UseState(c, 0)
		listSel = sel
		tblSel, setTblSel := matrix.UseState(c, 0)
		sk, setSK := matrix.UseState(c, "a")
		sd, setSD := matrix.UseState(c, false)
		sortKey, sortDesc = sk, sd

		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.Row(
				matrix.HostProps{Style: style.Style{Height: style.Cells(8)}},
				ui.VirtualList(ui.VirtualListProps{
					ItemCount:      20,
					VariableHeight: true, // auto-measured heightTree.setHeight!
					Selected:       sel,
					FocusID:        "vl-auto",
					AutoFocus:      true,
					ShowScroll:     true,
					Style:          style.Style{Width: style.Pct(50), Height: style.Pct(100)},
					OnSelect:       setSel,
					RenderRow: func(i int, _ bool) matrix.Node {
						if i%2 == 0 {
							return matrix.Col(matrix.HostProps{}, matrix.Text(fmt.Sprintf("V-%d-A", i)), matrix.Text(fmt.Sprintf("V-%d-B", i)))
						}
						return matrix.Text(fmt.Sprintf("V-%d", i))
					},
				}),
				ui.FileBrowser(ui.FileBrowserProps{
					RootDir:     tmp,
					FocusID:     "fb2",
					TestID:      "fb2",
					Extensions:  []string{".go", "bin"},
					Style:       style.Style{Width: style.Pct(50), Height: style.Pct(100)},
					OnDirChange: func(d string) { rootChanged = d },
				}),
			),
			ui.VirtualTable(ui.VirtualTableProps{
				RowCount:   25,
				Selected:   tblSel,
				SortKey:    sk,
				SortDesc:   sd,
				Zebra:      true,
				Editable:   true,
				FocusID:    "vt",
				Style:      style.Style{FlexGrow: 1},
				OnSelect:   setTblSel,
				OnSort:     func(k string, d bool) { setSK(k); setSD(d) },
				OnCellEdit: func(r int, k, v string) {},
				Columns: []ui.Column{
					{Key: "a", Title: "ColA", Width: style.Cells(15), Sortable: true},
					{Key: "b", Title: "ColB", FlexGrow: 1, Sortable: true},
				},
				CellValue: func(row int, k string) (string, style.Color, style.TextAttr) {
					return fmt.Sprintf("%s-%02d", k, row), style.NoColor, style.AttrNone
				},
			}),
		)
	}, 90, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// VirtualList vim/page keys + auto-measured height.
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'j'})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'k'})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'd', Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'u', Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'G'})
	if listSel != 19 {
		t.Fatalf("expected G to jump to 19, got %d", listSel)
	}
	h.Press(term.KeyHome)

	// VirtualTable sort click, navigation, edit cancel, wheel, double-click edit, variable height + RenderCell.
	h.ClickText("ColA")
	if sortKey != "a" || !sortDesc {
		t.Fatalf("expected ColA sort flipped to desc=true, got key=%q desc=%v", sortKey, sortDesc)
	}
	h.Engine().SetFocus("vt")
	h.Flush()
	h.Press(term.KeyEnd)
	h.Press(term.KeyHome)
	h.Press(term.KeyPageDown)
	h.Press(term.KeyPageUp)
	h.Press(term.KeyF2)
	h.Type("abc")
	h.Press(term.KeyLeft)
	h.Press(term.KeyRight)
	h.Press(term.KeyBackspace)
	h.Press(term.KeyEscape) // cancel edit
	if cell := h.FindByText("a-00"); cell != nil {
		h.WheelDown(cell.Rect.X+1, cell.Rect.Y)
		h.WheelUp(cell.Rect.X+1, cell.Rect.Y)
		h.Click(cell.Rect.X+1, cell.Rect.Y)
		h.Click(cell.Rect.X+1, cell.Rect.Y) // double click starts edit
		h.Press(term.KeyEnter)              // commit edit
	}

	// Scrollbar interactions (stepper arrows, thumb/track drag, hover, wheel) on VirtualList scrollbar at x=44.
	h.Hover(44, 1)
	h.Click(44, 0) // ▲
	h.Click(44, 7) // ▼
	h.Drag(44, 2, 44, 5)
	h.WheelDown(44, 3)
	h.WheelUp(44, 3)

	// FileBrowser: toggle hidden '.', filter '/', type query, expand 'Right', collapse 'Left', click '..' up, fmtFileSize(MB).
	h.Engine().SetFocus("fb2")
	h.Flush()
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '.'})
	h.Press(term.KeyRight)
	h.Press(term.KeyLeft)
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '/'})
	h.ClickTestID("fb2-filter")
	h.Type("big")
	h.ClickTestID("fb2-up")
	if rootChanged == "" {
		t.Fatal("expected FileBrowser OnDirChange when clicking up breadcrumb")
	}
}

type crlfCheckDocHighlighter struct {
	lines []string
}

func (h *crlfCheckDocHighlighter) PrepareDocument(doc *editor.Document) {
	h.lines = strings.Split(doc.Text(), "\n")
}

func (h *crlfCheckDocHighlighter) HighlightLine(lineIdx int, lineText string) []editor.TokenSpan {
	if lineIdx < 0 || lineIdx >= len(h.lines) || h.lines[lineIdx] != lineText {
		return nil
	}
	if strings.HasPrefix(lineText, "\t") {
		return []editor.TokenSpan{{Start: 0, End: len(lineText), FG: style.RGB(10, 200, 30)}}
	}
	return nil
}

func TestMarkdownWithCRLFAndTabs(t *testing.T) {
	hl := &crlfCheckDocHighlighter{}
	src := "```go\r\n\tfunc main() {}\r\n```\r\n"
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.MarkdownWith(ui.MarkdownProps{
			Source: src,
			Highlight: func(lang string) editor.Highlighter {
				if lang == "go" {
					return hl
				}
				return nil
			},
		})
	}, 60, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	txt := h.ScreenText()
	if !strings.Contains(txt, "    func main() {}") {
		t.Fatalf("expected expanded tab indentation in MarkdownWith CRLF block, got:\n%s", txt)
	}
}
