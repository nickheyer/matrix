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

func TestVariableHeightVirtualListScrollsAndSelectsAccurately(t *testing.T) {
	selected := 0
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		sel, setSel := matrix.UseState(c, 0)
		return ui.VirtualList(ui.VirtualListProps{
			ItemCount: 50,
			RowHeightAt: func(i int) int {
				if i%3 == 0 {
					return 3
				}
				return 1
			},
			Selected:   sel,
			AutoFocus:  true,
			FocusID:    "vlist",
			ShowScroll: true,
			Style:      style.Style{Width: style.Pct(100), Height: style.Pct(100)},
			OnSelect: func(i int) {
				selected = i
				setSel(i)
			},
			RenderRow: func(i int, isSel bool) matrix.Node {
				tag := " "
				if isSel {
					tag = ">"
				}
				if i%3 == 0 {
					return matrix.Col(matrix.HostProps{},
						matrix.Text(fmt.Sprintf("%sCard-%02d-Top", tag, i)),
						matrix.Text(fmt.Sprintf("  Card-%02d-Mid", i)),
						matrix.Text(fmt.Sprintf("  Card-%02d-Bot", i)),
					)
				}
				return matrix.Text(fmt.Sprintf("%sItem-%02d", tag, i))
			},
		})
	}, 40, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	txt := h.ScreenText()
	if !strings.Contains(txt, ">Card-00-Top") || !strings.Contains(txt, "Card-00-Bot") || !strings.Contains(txt, "Item-01") {
		t.Fatalf("expected variable-height row 0 (3 cells) + row 1:\n%s", txt)
	}

	// Jump to end -> row 49 must be visible and selected!
	h.SendKey(term.KeyEvent{Key: term.KeyEnd})
	if selected != 49 {
		t.Fatalf("expected selected=49, got %d", selected)
	}
	if !strings.Contains(h.ScreenText(), ">Item-49") {
		t.Fatalf("expected Item-49 visible at bottom:\n%s", h.ScreenText())
	}
}

func TestVirtualTableProResizeReorderPinningAndInlineEdit(t *testing.T) {
	data := [][]string{
		{"ID-0", "alpha", "us-east", "v1.0", "OK"},
		{"ID-1", "beta", "eu-west", "v2.0", "WARN"},
		{"ID-2", "gamma", "ap-south", "v3.0", "ERR"},
	}

	var resizedKey string
	var resizedW int
	var reordered []string
	var editedRow int
	var editedCol, editedVal string

	cols := []ui.Column{
		{Key: "id", Title: "ID", Width: style.Cells(8), Pin: ui.PinLeft},
		{Key: "name", Title: "Name", Width: style.Cells(16), Sortable: true, Resizable: true, Editable: true},
		{Key: "region", Title: "Region", Width: style.Cells(18), Sortable: true, Resizable: true},
		{Key: "ver", Title: "Version", Width: style.Cells(18), Resizable: true},
		{Key: "status", Title: "Status", Width: style.Cells(8), Pin: ui.PinRight},
	}

	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		sel, setSel := matrix.UseState(c, 0)
		_, setVer := matrix.UseStateFunc(c, 0)
		return ui.VirtualTable(ui.VirtualTableProps{
			Columns:            cols,
			RowCount:           len(data),
			Selected:           sel,
			AutoFocus:          true,
			FocusID:            "pro-table",
			TestID:             "pro-table",
			ResizableColumns:   true,
			ReorderableColumns: true,
			Editable:           true,
			Style:              style.Style{Width: style.Pct(100), Height: style.Pct(100)},
			CellValue: func(row int, colKey string) (string, style.Color, style.TextAttr) {
				switch colKey {
				case "id":
					return data[row][0], style.NoColor, style.AttrNone
				case "name":
					return data[row][1], style.NoColor, style.AttrNone
				case "region":
					return data[row][2], style.NoColor, style.AttrNone
				case "ver":
					return data[row][3], style.NoColor, style.AttrNone
				case "status":
					return data[row][4], style.NoColor, style.AttrNone
				}
				return "", style.NoColor, style.AttrNone
			},
			OnSelect: setSel,
			OnColumnResize: func(k string, w int) {
				resizedKey, resizedW = k, w
			},
			OnColumnReorder: func(order []string) {
				reordered = order
			},
			OnCellEdit: func(row int, colKey, val string) {
				editedRow, editedCol, editedVal = row, colKey, val
				if colKey == "name" {
					data[row][1] = val
				}
				setVer(func(v int) int { return v + 1 })
			},
		})
	}, 46, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// 1. Pinned left ("ID-0") and pinned right ("OK") must both be visible even though total col width (68) > 46!
	txt := h.ScreenText()
	if !strings.Contains(txt, "ID-0") || !strings.Contains(txt, "OK") {
		t.Fatalf("expected pinned left & right columns visible:\n%s", txt)
	}

	// Scroll right -> pinned left ("ID-0") and right ("OK") STAY visible while Version scrolls into view!
	h.SendKey(term.KeyEvent{Key: term.KeyRight})
	h.SendKey(term.KeyEvent{Key: term.KeyRight})
	h.SendKey(term.KeyEvent{Key: term.KeyRight})
	h.SendKey(term.KeyEvent{Key: term.KeyRight})
	txtAfterScroll := h.ScreenText()
	if !strings.Contains(txtAfterScroll, "ID-0") || !strings.Contains(txtAfterScroll, "OK") {
		t.Fatalf("pinned columns must remain pinned after horizontal scroll:\n%s", txtAfterScroll)
	}
	if !strings.Contains(txtAfterScroll, "v1.0") {
		t.Fatalf("expected scrolled middle column Version ('v1.0') visible:\n%s", txtAfterScroll)
	}
	// Scroll back left so Name & Region headers are both visible for resize & reorder.
	for i := 0; i < 4; i++ {
		h.SendKey(term.KeyEvent{Key: term.KeyLeft})
	}

	// 2. Draggable column resize on "name" grip: drag +4 cells right!
	grip := h.FindByTestID("pro-table-col-resize-name")
	if grip == nil {
		t.Fatalf("col-resize-name grip not found")
	}
	h.Drag(grip.Rect.X, grip.Rect.Y, grip.Rect.X+4, grip.Rect.Y)
	if resizedKey != "name" || resizedW != 20 {
		t.Fatalf("expected name resized from 16 to 20, got key=%q w=%d", resizedKey, resizedW)
	}

	// 3. Draggable column reorder: drag "name" header onto "region" header!
	nameHdr := h.FindByTestID("pro-table-col-hdr-name")
	regHdr := h.FindByTestID("pro-table-col-hdr-region")
	if nameHdr == nil || regHdr == nil {
		t.Fatalf("expected name & region headers found")
	}
	h.Drag(nameHdr.Rect.X+2, nameHdr.Rect.Y, regHdr.Rect.X+2, regHdr.Rect.Y)
	if len(reordered) == 0 {
		t.Fatalf("expected OnColumnReorder fired")
	}
	// Verify region now precedes name in order.
	regIdx, nameIdx := -1, -1
	for i, k := range reordered {
		if k == "region" {
			regIdx = i
		}
		if k == "name" {
			nameIdx = i
		}
	}
	if regIdx < 0 || nameIdx < 0 || regIdx >= nameIdx {
		t.Fatalf("expected region moved before name, got order %v", reordered)
	}

	// 4. Inline cell editing: move to row 1, focus 'name' column (now col idx 2: id=0, region=1, name=2), press F2, type "-pro", Enter!
	h.SendKey(term.KeyEvent{Key: term.KeyDown})
	// Active col was 0; press Right twice to land on 'name' (index 2).
	h.SendKey(term.KeyEvent{Key: term.KeyRight})
	h.SendKey(term.KeyEvent{Key: term.KeyRight})
	h.SendKey(term.KeyEvent{Key: term.KeyF2})
	h.Type("-pro")
	h.SendKey(term.KeyEvent{Key: term.KeyEnter})

	if editedRow != 1 || editedCol != "name" || editedVal != "beta-pro" {
		t.Fatalf("expected inline edit row=1 col=name val='beta-pro', got row=%d col=%q val=%q", editedRow, editedCol, editedVal)
	}
	if !strings.Contains(h.ScreenText(), "beta-pro") {
		t.Fatalf("expected updated inline cell text 'beta-pro':\n%s", h.ScreenText())
	}
}

// PageUp in a variable-height list moves by the rows that fit in a viewport above the
// selection; counting the (shorter) rows below it instead skips whole pages of tall rows.
func TestVariableHeightVirtualListPageUpMovesOnePage(t *testing.T) {
	sel := 0
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		s, setSel := matrix.UseState(c, 12)
		sel = s
		return ui.VirtualList(ui.VirtualListProps{
			ItemCount: 100,
			RowHeightAt: func(i int) int {
				if i < 10 {
					return 5
				}
				return 1
			},
			Selected:  s,
			AutoFocus: true,
			OnSelect:  setSel,
			Style:     style.Style{Width: style.Cells(30), Height: style.Cells(10)},
			RenderRow: func(i int, _ bool) matrix.Node { return matrix.Text(fmt.Sprintf("row %d", i)) },
		})
	}, 40, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	// Row 12 starts at offset 52; one viewport (10 cells) up is offset 42, inside row 8 (40..44).
	h.Press(term.KeyPageUp)
	if sel != 8 {
		t.Fatalf("PageUp from row 12 over 5-cell rows in a 10-cell viewport selected row %d, want 8", sel)
	}
	h.Press(term.KeyPageDown) // offset 40 + 10 = 50: row 10
	if sel != 10 {
		t.Fatalf("PageDown from row 8 selected row %d, want 10", sel)
	}
}
