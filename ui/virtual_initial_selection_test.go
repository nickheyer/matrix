package ui_test

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

// A list that mounts with a selection below its viewport shows that row, as it does when the
// selection moves there later. The first render does not know the viewport's height yet, so
// the row is revealed once the list has been measured.
func TestVirtualListRevealsTheSelectionItMountsWith(t *testing.T) {
	mount := func(p ui.VirtualListProps, height int) *matrixtest.Harness {
		t.Helper()
		p.ItemCount = 100
		p.Style = style.Style{Height: style.Cells(height)}
		if p.RenderRow == nil {
			p.RenderRow = func(i int, sel bool) matrix.Node {
				mark := " "
				if sel {
					mark = ">"
				}
				return matrix.Text(fmt.Sprintf("%srow-%03d", mark, i))
			}
		}
		h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node { return ui.VirtualList(p) }, 30, height+3)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(h.Close)
		return h
	}

	fixed := mount(ui.VirtualListProps{Selected: 60}, 5)
	if !fixed.Contains(">row-060") {
		t.Fatalf("the selected row is not on screen after mount:\n%s", fixed.ScreenText())
	}
	if !fixed.Contains("row-056") || fixed.Contains("row-061") {
		t.Fatalf("the selected row should be the last of the viewport, as after moving down to it:\n%s", fixed.ScreenText())
	}

	// A viewport of a single row: its measured height equals the height assumed before the
	// measurement, which must not hide that the measurement happened.
	one := mount(ui.VirtualListProps{Selected: 42}, 1)
	if !one.Contains(">row-042") {
		t.Fatalf("one-row list does not show the row it mounted with:\n%s", one.ScreenText())
	}

	// Rows of unknown height are revealed as well, and stay revealed while they are measured.
	measured := mount(ui.VirtualListProps{Selected: 60, VariableHeight: true, RenderRow: func(i int, sel bool) matrix.Node {
		mark := " "
		if sel {
			mark = ">"
		}
		lines := fmt.Sprintf("%srow-%03d", mark, i)
		if i%2 == 0 {
			lines += "\n more"
		}
		return matrix.Text(lines)
	}}, 6)
	if !measured.Contains(">row-060") {
		t.Fatalf("measured list does not show the row it mounted with:\n%s", measured.ScreenText())
	}

	// A list that mounts with its first row selected, or none, starts at the top as before.
	for _, sel := range []int{0, -1} {
		top := mount(ui.VirtualListProps{Selected: sel}, 5)
		if !top.Contains("row-000") || !top.Contains("row-004") {
			t.Fatalf("Selected %d: the list should start at its top:\n%s", sel, top.ScreenText())
		}
	}

	// Revealing the mount-time selection happens once: scrolling away afterwards is not undone
	// by a later render with the same selection.
	scrolled := mount(ui.VirtualListProps{Selected: 60}, 5)
	for range 40 {
		scrolled.WheelUp(2, 2)
	}
	if scrolled.Contains("row-060") {
		t.Fatalf("test setup: the wheel should have scrolled the selection out of view:\n%s", scrolled.ScreenText())
	}
	scrolled.Resize(31, 8)
	if scrolled.Contains("row-060") {
		t.Fatalf("a re-render pulled the list back to the selection it mounted with:\n%s", scrolled.ScreenText())
	}
}

// A table that mounts with a selected row below its viewport shows that row.
func TestVirtualTableRevealsTheSelectionItMountsWith(t *testing.T) {
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.VirtualTable(ui.VirtualTableProps{
			Columns:  []ui.Column{{Key: "a", Title: "A", Width: style.Cells(12)}},
			RowCount: 100,
			Selected: 60,
			Style:    style.Style{Width: style.Cells(30), Height: style.Cells(7)}, // header, rule, 5 rows
			CellValue: func(row int, _ string) (string, style.Color, style.TextAttr) {
				return fmt.Sprintf("cell-%03d", row), style.NoColor, 0
			},
		})
	}, 30, 9)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if !h.Contains("cell-060") {
		t.Fatalf("the selected row is not on screen after mount:\n%s", h.ScreenText())
	}
	if !h.Contains("cell-056") || h.Contains("cell-061") {
		t.Fatalf("the selected row should be the last of the viewport, as after moving down to it:\n%s", h.ScreenText())
	}
}
