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

// Rows that fit exactly stop fitting when the horizontal scrollbar takes a row. The vertical
// scrollbar has to appear then - it was only decided before the horizontal one was.
func TestVirtualTableVerticalScrollbarAppearsWhenHorizontalBarTakesARow(t *testing.T) {
	const rows = 6
	mount := func(colW int) *matrixtest.Harness {
		h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
			return ui.VirtualTable(ui.VirtualTableProps{
				Columns: []ui.Column{
					{Key: "a", Title: "A", Width: style.Cells(colW)},
					{Key: "b", Title: "B", Width: style.Cells(colW)},
				},
				RowCount: rows,
				Style:    style.Style{Width: style.Cells(40), Height: style.Cells(rows + 2)}, // header, rule, 6 rows
				CellValue: func(row int, col string) (string, style.Color, style.TextAttr) {
					return fmt.Sprintf("%s%d", col, row), style.NoColor, 0
				},
			})
		}, 40, rows+2)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}

	// Columns that fit: every row is visible and there is no scrollbar of either kind.
	fits := mount(15)
	defer fits.Close()
	if fits.FindByTestID("table-hscrollbar") != nil || fits.FindByTestID("table-scrollbar") != nil {
		t.Fatalf("scrollbars on a table whose rows and columns fit:\n%s", fits.ScreenText())
	}
	if !fits.Contains(fmt.Sprintf("a%d", rows-1)) {
		t.Fatalf("test setup: the last row should be visible:\n%s", fits.ScreenText())
	}

	// Columns that overflow: the horizontal bar takes the last row, so the rows overflow too.
	wide := mount(30)
	defer wide.Close()
	if wide.FindByTestID("table-hscrollbar") == nil {
		t.Fatalf("test setup: expected a horizontal scrollbar:\n%s", wide.ScreenText())
	}
	if wide.FindByTestID("table-scrollbar") == nil {
		t.Fatalf("the horizontal scrollbar hides the last row, but there is no vertical scrollbar to reach it:\n%s", wide.ScreenText())
	}
}

// FlexGrow values are weights. Columns whose weights add up to less than one share the whole
// width all the same.
func TestVirtualTableFlexColumnsFillWidthWhateverTheWeightsSumTo(t *testing.T) {
	widthOf := func(grow float64) (int, string) {
		h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
			return ui.VirtualTable(ui.VirtualTableProps{
				Columns: []ui.Column{
					{Key: "a", Title: "A", FlexGrow: grow},
					{Key: "b", Title: "B", FlexGrow: grow},
				},
				RowCount: 2,
				Style:    style.Style{Width: style.Cells(40), Height: style.Cells(4)},
				CellValue: func(row int, col string) (string, style.Color, style.TextAttr) {
					return col, style.NoColor, 0
				},
			})
		}, 40, 4)
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		hdr := h.FindByTestID("col-hdr-b")
		if hdr == nil {
			t.Fatalf("header of column b not found:\n%s", h.ScreenText())
		}
		return hdr.Rect.X, h.ScreenText()
	}
	whole, _ := widthOf(1)
	quarter, screen := widthOf(0.25)
	if whole != 20 {
		t.Fatalf("test setup: with weights 1 and 1 the second column starts at %d, want 20", whole)
	}
	if quarter != whole {
		t.Fatalf("with weights 0.25 and 0.25 the second column starts at column %d, want %d (the columns must share the whole width):\n%s", quarter, whole, screen)
	}
}

// Keys that arrive together are all applied to the edit, one after the other, and Enter
// commits what they made of it - also when no render came between them.
func TestVirtualTableInlineEditComposesKeysWithinOneBatch(t *testing.T) {
	var edited []string
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.VirtualTable(ui.VirtualTableProps{
			Columns:   []ui.Column{{Key: "name", Title: "Name", Width: style.Cells(30), Editable: true}},
			RowCount:  2,
			Selected:  0,
			AutoFocus: true,
			Style:     style.Style{Width: style.Cells(40), Height: style.Cells(5)},
			CellValue: func(row int, col string) (string, style.Color, style.TextAttr) {
				return "tab\there\nline\x1b[31m", style.NoColor, 0
			},
			OnCellEdit: func(_ int, _ string, v string) { edited = append(edited, v) },
		})
	}, 40, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// The value is edited as the one line it is shown as: no tab, line break or escape.
	h.Press(term.KeyF2)
	h.Press(term.KeyEnter)
	if len(edited) != 1 || edited[0] != "tab here line[31m" {
		t.Fatalf("committing an untouched edit reported %q, want the value as one clean line", edited)
	}

	// Typed in one burst, without a render in between.
	edited = nil
	h.Press(term.KeyF2)
	eng := h.Engine()
	for _, ev := range []term.KeyEvent{
		{Key: term.KeyRune, Rune: 'X'},
		{Key: term.KeyRune, Rune: 'Y'},
		{Key: term.KeyLeft},
		{Key: term.KeyRune, Rune: '-'},
		{Key: term.KeyBackspace},
		{Key: term.KeyRune, Rune: '+'},
		{Key: term.KeyEnter},
	} {
		eng.InjectEvent(ev)
	}
	h.Flush()
	if len(edited) != 1 || !strings.HasSuffix(edited[0], "X+Y") {
		t.Fatalf("a burst of keys ending in Enter committed %q, want the value followed by X+Y", edited)
	}

	// Starting an edit and typing into it at once.
	edited = nil
	for _, ev := range []term.KeyEvent{{Key: term.KeyF2}, {Key: term.KeyRune, Rune: '!'}, {Key: term.KeyEnter}} {
		eng.InjectEvent(ev)
	}
	h.Flush()
	if len(edited) != 1 || !strings.HasSuffix(edited[0], "!") {
		t.Fatalf("F2, a key and Enter in one burst committed %q", edited)
	}
}

// The parts of a widget are named after the widget, so two of a kind on one screen can be
// told apart; a widget without a TestID keeps the bare part names.
func TestWidgetPartTestIDsAreScopedByTheWidgetsTestID(t *testing.T) {
	table := func(id string) matrix.Node {
		return ui.VirtualTable(ui.VirtualTableProps{
			Columns:  []ui.Column{{Key: "a", Title: "A", Resizable: true}},
			RowCount: 30,
			TestID:   id,
			Style:    style.Style{Width: style.Cells(20), Height: style.Cells(6)},
			CellValue: func(row int, col string) (string, style.Color, style.TextAttr) {
				return fmt.Sprint(row), style.NoColor, 0
			},
		})
	}
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{},
			matrix.Row(matrix.HostProps{}, table("left"), table("right"), table("")),
			ui.SplitPane(ui.SplitPaneProps{
				TestID: "panes", First: matrix.Text("one"), Second: matrix.Text("two"),
				Style: style.Style{Width: style.Cells(30), Height: style.Cells(3)},
			}),
			ui.SplitPane(ui.SplitPaneProps{
				First: matrix.Text("three"), Second: matrix.Text("four"),
				Style: style.Style{Width: style.Cells(30), Height: style.Cells(3)},
			}),
		)
	}, 70, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	for _, id := range []string{
		"left-table-scrollbar", "right-table-scrollbar", "table-scrollbar",
		"left-col-hdr-a", "right-col-hdr-a", "col-hdr-a",
		"left-col-resize-a", "right-col-resize-a", "col-resize-a",
		"panes", "panes-split-divider", "split-divider",
	} {
		if got := len(h.FindAllByTestID(id)); got != 1 {
			t.Errorf("%d nodes with TestID %q, want exactly 1", got, id)
		}
	}
	l, r := h.FindByTestID("left-table-scrollbar"), h.FindByTestID("right-table-scrollbar")
	if l != nil && r != nil && l.Rect.X >= r.Rect.X {
		t.Errorf("the left table's scrollbar (x=%d) is not left of the right table's (x=%d)", l.Rect.X, r.Rect.X)
	}
}
