package ui_test

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

type cellEdit struct {
	row      int
	col, val string
}

// editTable is a VirtualTable over a mutable model: cells read from vals (default "<key><row>"),
// OnCellEdit stores into it and records every call.
type editTable struct {
	h     *matrixtest.Harness
	vals  map[string]string
	edits []cellEdit
	sel   int
}

func (et *editTable) cell(r int, k string) string {
	if v, ok := et.vals[fmt.Sprintf("%s%d", k, r)]; ok {
		return v
	}
	return fmt.Sprintf("%s%d", k, r)
}

func mountEditTable(t *testing.T, cols []ui.Column, rows int, tableEditable bool) *editTable {
	t.Helper()
	et := &editTable{vals: map[string]string{}}
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		sel, setSel := matrix.UseState(c, 0)
		et.sel = sel
		_, bump := matrix.UseStateFunc(c, 0)
		return ui.VirtualTable(ui.VirtualTableProps{
			Columns:   cols,
			RowCount:  rows,
			Selected:  sel,
			Editable:  tableEditable,
			AutoFocus: true,
			OnSelect:  setSel,
			Style:     style.Style{Width: style.Cells(30), Height: style.Cells(10)},
			CellValue: func(r int, k string) (string, style.Color, style.TextAttr) {
				return et.cell(r, k), style.NoColor, 0
			},
			OnCellEdit: func(r int, k, v string) {
				et.edits = append(et.edits, cellEdit{r, k, v})
				et.vals[fmt.Sprintf("%s%d", k, r)] = v
				bump(func(x int) int { return x + 1 })
			},
		})
	}, 40, 12)
	if err != nil {
		t.Fatal(err)
	}
	et.h = h
	return et
}

// An edit whose row disappears (the data shrank under it) must be dropped, not committed for a
// row index that no longer exists, and must not come back when the rows do.
func TestVirtualTableEditOfRemovedRowIsDropped(t *testing.T) {
	var setRows func(int)
	var edits []cellEdit
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		n, sn := matrix.UseState(c, 4)
		setRows = sn
		return ui.VirtualTable(ui.VirtualTableProps{
			Columns:   []ui.Column{{Key: "v", Title: "V", Editable: true}},
			RowCount:  n,
			Selected:  3,
			AutoFocus: true,
			Style:     style.Style{Width: style.Cells(30), Height: style.Cells(10)},
			CellValue: func(r int, _ string) (string, style.Color, style.TextAttr) {
				return fmt.Sprint("row", r), style.NoColor, 0
			},
			OnCellEdit: func(r int, k, v string) { edits = append(edits, cellEdit{r, k, v}) },
		})
	}, 40, 12)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Press(term.KeyF2)
	h.Type("X")
	if h.FindByTestID("cell-edit-3-v") == nil {
		t.Fatalf("test setup: row 3 is not being edited:\n%s", h.ScreenText())
	}
	setRows(2)
	h.Flush()
	h.Press(term.KeyEnter)
	if len(edits) != 0 {
		t.Fatalf("an edit of a removed row was committed: %+v", edits)
	}
	setRows(4)
	h.Flush()
	if h.FindByTestID("cell-edit-3-v") != nil || h.Contains("row3X") {
		t.Fatalf("the dropped edit came back with the row:\n%s", h.ScreenText())
	}
}

// Sorting from the header while a cell is being edited commits the edit to the row it was
// started on; it must not be written, after the sort, into whatever row now has that index.
func TestVirtualTableSortCommitsTheEditInProgress(t *testing.T) {
	for _, reorderable := range []bool{false, true} {
		t.Run(fmt.Sprintf("reorderable=%v", reorderable), func(t *testing.T) {
			data := []string{"apple", "banana", "cherry"}
			var edits []cellEdit
			h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
				desc, setDesc := matrix.UseState(c, false)
				_, bump := matrix.UseStateFunc(c, 0)
				return ui.VirtualTable(ui.VirtualTableProps{
					Columns:            []ui.Column{{Key: "v", Title: "Fruit", Editable: true, Sortable: true}},
					RowCount:           len(data),
					Selected:           0,
					SortKey:            "v",
					SortDesc:           desc,
					ReorderableColumns: reorderable,
					AutoFocus:          true,
					Style:              style.Style{Width: style.Cells(30), Height: style.Cells(10)},
					CellValue: func(r int, _ string) (string, style.Color, style.TextAttr) {
						return data[r], style.NoColor, 0
					},
					OnSort: func(_ string, d bool) {
						slices.Sort(data)
						if d {
							slices.Reverse(data)
						}
						setDesc(d)
					},
					OnCellEdit: func(r int, k, v string) {
						edits = append(edits, cellEdit{r, k, v})
						data[r] = v
						bump(func(x int) int { return x + 1 })
					},
				})
			}, 40, 12)
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			h.Press(term.KeyF2)
			h.Type("s")
			if !h.ClickTestID("col-hdr-v") {
				t.Fatal("header not found")
			}
			h.Press(term.KeyEnter)
			if want := []string{"cherry", "banana", "apples"}; !slices.Equal(data, want) {
				t.Fatalf("data after editing row 0 and sorting = %v, want %v (edits %+v)", data, want, edits)
			}
		})
	}
}

// A click on another editable cell (which stops the click before the row sees it) commits the
// edit in progress; double-clicking that cell then edits it without losing the first edit.
func TestVirtualTableClickingAnotherCellCommitsTheEdit(t *testing.T) {
	et := mountEditTable(t, []ui.Column{
		{Key: "a", Title: "A", Width: style.Cells(10)},
		{Key: "b", Title: "B", Width: style.Cells(10)},
	}, 3, true)
	defer et.h.Close()
	et.h.Press(term.KeyF2)
	et.h.Type("X")
	target := et.h.FindByText("b2")
	if target == nil {
		t.Fatalf("cell b2 not on screen:\n%s", et.h.ScreenText())
	}
	et.h.Click(target.Rect.X, target.Rect.Y)
	if want := []cellEdit{{0, "a", "a0X"}}; !slices.Equal(et.edits, want) {
		t.Fatalf("edits after clicking another cell = %+v, want %+v", et.edits, want)
	}
	et.h.Click(target.Rect.X, target.Rect.Y) // second click of the double-click
	et.h.Type("Y")
	et.h.Press(term.KeyEnter)
	if want := []cellEdit{{0, "a", "a0X"}, {2, "b", "b2Y"}}; !slices.Equal(et.edits, want) {
		t.Fatalf("edits = %+v, want %+v", et.edits, want)
	}
}

// A column made editable on its own (Column.Editable) can be reached and edited from the
// keyboard: Left/Right pick the active column as they do for an Editable table.
func TestVirtualTableColumnEditableIsReachableFromTheKeyboard(t *testing.T) {
	et := mountEditTable(t, []ui.Column{{Key: "a", Title: "A"}, {Key: "b", Title: "B", Editable: true}}, 3, false)
	defer et.h.Close()
	et.h.Press(term.KeyRight)
	et.h.Press(term.KeyF2)
	et.h.Type("Z")
	et.h.Press(term.KeyEnter)
	if want := []cellEdit{{0, "b", "b0Z"}}; !slices.Equal(et.edits, want) {
		t.Fatalf("edits = %+v, want %+v", et.edits, want)
	}
}

// Pasted text goes into the cell being edited at the caret, flattened to one line; a paste
// with no edit in progress changes nothing.
func TestVirtualTablePasteGoesIntoTheCellEditor(t *testing.T) {
	et := mountEditTable(t, []ui.Column{{Key: "a", Title: "A", Editable: true}}, 3, false)
	defer et.h.Close()
	et.h.Paste("ignored")
	et.h.Press(term.KeyF2)
	et.h.Press(term.KeyLeft)
	et.h.Paste("P\nQ")
	et.h.Type("!")
	et.h.Press(term.KeyEnter)
	if want := []cellEdit{{0, "a", "aP Q!0"}}; !slices.Equal(et.edits, want) {
		t.Fatalf("edits = %+v, want %+v", et.edits, want)
	}
}

// PageDown in a table with rows taller than one cell moves by the rows that fit in the
// viewport, so no row is skipped; PageUp comes back.
func TestVirtualTableVariableHeightPageDownMovesOnePage(t *testing.T) {
	sel := 0
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		s, setSel := matrix.UseState(c, 0)
		sel = s
		return ui.VirtualTable(ui.VirtualTableProps{
			Columns:     []ui.Column{{Key: "a", Title: "A"}},
			RowCount:    100,
			RowHeightAt: func(int) int { return 2 },
			Selected:    s,
			AutoFocus:   true,
			OnSelect:    setSel,
			Style:       style.Style{Width: style.Cells(30), Height: style.Cells(12)}, // 10 cells of rows: 5 rows
			CellValue: func(r int, _ string) (string, style.Color, style.TextAttr) {
				return fmt.Sprintf("row%d", r), style.NoColor, 0
			},
		})
	}, 40, 12)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Press(term.KeyPageDown)
	if sel != 5 {
		t.Fatalf("PageDown over 2-cell rows in a 10-cell viewport selected row %d, want 5:\n%s", sel, h.ScreenText())
	}
	if !h.Contains("row5") {
		t.Fatalf("selected row not shown:\n%s", h.ScreenText())
	}
	h.Press(term.KeyPageUp)
	if sel != 0 {
		t.Fatalf("PageUp selected row %d, want 0", sel)
	}
}

// PageUp moves by the rows that fit in a viewport above the selection, not by the count that
// fits below it: with tall rows above and short rows below, the latter skips whole pages.
func TestVirtualTableVariableHeightPageUpMovesOnePage(t *testing.T) {
	sel := 0
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		s, setSel := matrix.UseState(c, 12)
		sel = s
		return ui.VirtualTable(ui.VirtualTableProps{
			Columns:  []ui.Column{{Key: "a", Title: "A"}},
			RowCount: 100,
			RowHeightAt: func(r int) int {
				if r < 10 {
					return 5
				}
				return 1
			},
			Selected:  s,
			AutoFocus: true,
			OnSelect:  setSel,
			Style:     style.Style{Width: style.Cells(30), Height: style.Cells(12)}, // 10 cells of rows
			CellValue: func(r int, _ string) (string, style.Color, style.TextAttr) {
				return fmt.Sprintf("row%d", r), style.NoColor, 0
			},
		})
	}, 40, 12)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	// Row 12 starts at offset 52; one viewport (10 cells) up is offset 42, inside row 8 (40..44).
	h.Press(term.KeyPageUp)
	if sel != 8 {
		t.Fatalf("PageUp from row 12 over 5-cell rows in a 10-cell viewport selected row %d, want 8", sel)
	}
}

// A table's row heights come from RowHeightAt, which it reads again when the row count
// changes: after rows are inserted above the viewport, every row on screen in the first frame
// is as tall as RowHeightAt says for the row now at its index.
func TestVirtualTableRowHeightsFollowRowHeightAtWhenRowsAreInsertedAbove(t *testing.T) {
	type row struct {
		id    string
		lines int
	}
	rows := make([]row, 60)
	for i := range rows {
		rows[i] = row{fmt.Sprintf("r%d", i), 1 + (i*5)%4}
	}
	var setRows func([]row)
	var apply func()
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		rs, set := matrix.UseState(c, rows)
		setRows = set
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyF5 && apply != nil {
				apply()
			}
		})
		return ui.VirtualTable(ui.VirtualTableProps{
			Columns:     []ui.Column{{Key: "a", Title: "A"}},
			RowCount:    len(rs),
			RowHeightAt: func(i int) int { return rs[i].lines },
			Style:       style.Style{Width: style.Cells(20), Height: style.Cells(14)},
			CellValue: func(i int, _ string) (string, style.Color, style.TextAttr) {
				return rs[i].id, style.NoColor, 0
			},
		})
	}, 20, 14)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	for i := 0; i < 10; i++ {
		h.WheelDown(5, 5)
	}
	next := append([]row{{"n1", 3}, {"n2", 1}, {"n3", 4}}, rows...)
	apply = func() { setRows(next) }
	h.Engine().InjectEvent(term.KeyEvent{Key: term.KeyF5}) // renders the change synchronously
	h.Step(0)
	var lines []string // below the header and its divider, without the scrollbar
	for _, ln := range screenLines(h)[2:] {
		lines = append(lines, strings.TrimSpace(strings.TrimRight(ln, "│┃▲▼")))
	}
	first := slices.IndexFunc(lines, func(s string) bool { return s != "" })
	at := -1
	if first >= 0 {
		at = slices.IndexFunc(next, func(r row) bool { return r.id == lines[first] })
	}
	if at < 0 {
		t.Fatalf("no row on screen:\n%s", h.ScreenText())
	}
	var want []string
	for _, r := range next[at:] {
		want = append(want, r.id)
		for k := 1; k < r.lines; k++ {
			want = append(want, "")
		}
	}
	got := lines[first:]
	if !slices.Equal(got, want[:len(got)]) {
		t.Fatalf("rows on screen after inserting 3 rows above:\n%s\nwant each row as tall as RowHeightAt:\n%s",
			strings.Join(got, "\n"), strings.Join(want[:len(got)], "\n"))
	}
}

// keyedTable is a VirtualTable over rows named by id (RowKey), one column showing the id, below
// a line that shows how many rows the current render has. Rows are 1 cell tall, or as many as
// their lines with variable heights.
type keyedTable struct {
	h       *matrixtest.Harness
	frame   *oneFrame
	setRows func([]keyedRow)
	setSel  func(int)
	edits   []cellEdit
	rows    func() []keyedRow
}

// scrolledKeyedTable mounts r0..r59 and wheels down 7 notches: the viewport starts at r21 with
// fixed heights.
func scrolledKeyedTable(t *testing.T, variable bool) (*keyedTable, []keyedRow, []string) {
	t.Helper()
	rows := keyedRowsFrom(0, 60)
	kt := mountKeyedTable(t, rows, variable, nil)
	for i := 0; i < 7; i++ {
		kt.h.WheelDown(5, 6)
	}
	before := tableRowLines(kt.h)
	if slices.Contains(before, "r0") {
		kt.h.Close()
		t.Fatalf("test setup: the table did not scroll:\n%s", kt.h.ScreenText())
	}
	return kt, rows, before
}

// editRow selects row i, starts editing it with F2 and types text.
func (kt *keyedTable) editRow(t *testing.T, i int, text string) {
	t.Helper()
	kt.frame.run(kt.h, func() { kt.setSel(i) })
	kt.h.Flush()
	kt.h.Press(term.KeyF2)
	kt.h.Type(text)
	if kt.h.FindByTestID(fmt.Sprintf("cell-edit-%d-v", i)) == nil {
		t.Fatalf("test setup: row %d is not being edited:\n%s", i, kt.h.ScreenText())
	}
}

func mountKeyedTable(t *testing.T, rows []keyedRow, variable bool, setup func(*ui.VirtualTableProps)) *keyedTable {
	t.Helper()
	kt := &keyedTable{frame: &oneFrame{}}
	cur := rows
	kt.rows = func() []keyedRow { return cur }
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		rs, set := matrix.UseState(c, rows)
		ver, setVer := matrix.UseState(c, 0)
		sel, setSel := matrix.UseState(c, -1)
		kt.setRows = func(next []keyedRow) { set(next); setVer(ver + 1) } // RowHeightAt changed
		kt.setSel = setSel
		cur = rs
		kt.frame.use(c)
		p := ui.VirtualTableProps{
			Columns:       []ui.Column{{Key: "v", Title: "V", Editable: true}},
			RowCount:      len(rs),
			RowKey:        func(i int) string { return rs[i].id },
			HeightVersion: ver,
			Selected:      sel,
			OnSelect:      setSel,
			AutoFocus:     true,
			Style:         style.Style{Width: style.Cells(24), Height: style.Cells(14)},
			CellValue: func(i int, _ string) (string, style.Color, style.TextAttr) {
				return rs[i].id, style.NoColor, 0
			},
			OnCellEdit: func(i int, k, v string) { kt.edits = append(kt.edits, cellEdit{i, k, v}) },
		}
		if variable {
			p.RowHeightAt = func(i int) int { return rs[i].lines }
		}
		if setup != nil {
			setup(&p)
		}
		return matrix.Col(matrix.HostProps{}, matrix.Text(fmt.Sprintf("count %d", len(rs))), ui.VirtualTable(p))
	}, 24, 15)
	if err != nil {
		t.Fatal(err)
	}
	kt.h = h
	return kt
}

// change replaces the rows in a key event and renders exactly one frame.
func (kt *keyedTable) change(t *testing.T, rows []keyedRow) {
	t.Helper()
	kt.frame.run(kt.h, func() { kt.setRows(rows) })
	if !kt.h.Contains(fmt.Sprintf("count %d", len(rows))) {
		t.Fatalf("the frame after the change does not show it:\n%s", kt.h.ScreenText())
	}
}

// tableRowLines returns the lines of a keyedTable below the count line, the header and its
// divider, without the scrollbar.
func tableRowLines(h *matrixtest.Harness) []string {
	var out []string
	for _, ln := range screenLines(h)[3:] {
		out = append(out, strings.TrimSpace(strings.TrimRight(ln, " │┃▲▼█")))
	}
	return out
}

// Inserting rows above the viewport of a keyed table keeps every row on screen where it was in
// the first frame after the insert, with fixed and with variable row heights.
func TestVirtualTableKeepsRowsInPlaceWhenRowsAreInsertedAbove(t *testing.T) {
	for _, variable := range []bool{false, true} {
		t.Run(fmt.Sprintf("RowHeightAt=%v", variable), func(t *testing.T) {
			kt, rows, before := scrolledKeyedTable(t, variable)
			defer kt.h.Close()
			kt.change(t, append([]keyedRow{{"n1", 2}, {"n2", 3}, {"n3", 1}}, rows...))
			if got := tableRowLines(kt.h); !slices.Equal(got, before) {
				t.Fatalf("first frame after inserting 3 rows above:\n%s\nwant the same rows on the same lines:\n%s",
					strings.Join(got, "\n"), strings.Join(before, "\n"))
			}
		})
	}
}

// Removing rows above the viewport of a keyed table (three separate ones) keeps every row on
// screen where it was.
func TestVirtualTableKeepsRowsInPlaceWhenRowsAreRemovedAbove(t *testing.T) {
	for _, variable := range []bool{false, true} {
		t.Run(fmt.Sprintf("RowHeightAt=%v", variable), func(t *testing.T) {
			kt, rows, before := scrolledKeyedTable(t, variable)
			defer kt.h.Close()
			kept := slices.DeleteFunc(slices.Clone(rows), func(r keyedRow) bool {
				return r.id == "r1" || r.id == "r4" || r.id == "r7"
			})
			kt.change(t, kept)
			if got := tableRowLines(kt.h); !slices.Equal(got, before) {
				t.Fatalf("first frame after removing r1, r4 and r7:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(before, "\n"))
			}
		})
	}
}

// A sort that brings rows from below the viewport to the top of the table (here a group of three
// sorted first, everything else keeping its order) keeps the rows on screen where they were.
func TestVirtualTableKeepsRowsInPlaceWhenASortMovesRowsAbove(t *testing.T) {
	for _, variable := range []bool{false, true} {
		t.Run(fmt.Sprintf("RowHeightAt=%v", variable), func(t *testing.T) {
			kt, rows, before := scrolledKeyedTable(t, variable)
			defer kt.h.Close()
			group := func(r keyedRow) int {
				if r.id == "r40" || r.id == "r41" || r.id == "r42" {
					return 0
				}
				return 1
			}
			sorted := slices.Clone(rows)
			slices.SortStableFunc(sorted, func(a, b keyedRow) int { return group(a) - group(b) })
			kt.change(t, sorted)
			if got := tableRowLines(kt.h); !slices.Equal(got, before) {
				t.Fatalf("first frame after sorting r40-r42 first:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(before, "\n"))
			}
		})
	}
}

// A cell edit in progress stays on its row when rows are inserted above it: it stays on the
// same screen line and is committed for the row's new index.
func TestVirtualTableEditFollowsItsRowWhenRowsAreInsertedAbove(t *testing.T) {
	kt, rows, _ := scrolledKeyedTable(t, false)
	defer kt.h.Close()
	kt.editRow(t, 25, "X")
	box := kt.h.FindByTestID("cell-edit-25-v").Rect
	kt.change(t, append([]keyedRow{{"n1", 1}, {"n2", 1}, {"n3", 1}}, rows...))
	moved := kt.h.FindByTestID("cell-edit-28-v")
	if moved == nil || moved.Rect.Y != box.Y || !kt.h.Contains("r25X") {
		t.Fatalf("first frame after inserting 3 rows above: the edit is not on r25's line %d:\n%s", box.Y, kt.h.ScreenText())
	}
	kt.h.Press(term.KeyEnter)
	if want := []cellEdit{{28, "v", "r25X"}}; !slices.Equal(kt.edits, want) {
		t.Fatalf("edits = %+v, want %+v", kt.edits, want)
	}
}

// A cell edit in progress stays on its row when the rows are sorted by the application, even
// when the sort takes the row out of view, and is committed for the row's new index.
func TestVirtualTableEditFollowsItsRowWhenRowsAreSorted(t *testing.T) {
	kt, rows, _ := scrolledKeyedTable(t, false)
	defer kt.h.Close()
	kt.editRow(t, 25, "Y")
	reversed := slices.Clone(rows)
	slices.Reverse(reversed) // r25 is now row 34, below the viewport
	kt.change(t, reversed)
	if kt.h.Contains("r25Y") || kt.h.FindByTestID("cell-edit-25-v") != nil {
		t.Fatalf("the edit stayed on row index 25 after the sort:\n%s", kt.h.ScreenText())
	}
	kt.h.Press(term.KeyEnter)
	if want := []cellEdit{{34, "v", "r25Y"}}; !slices.Equal(kt.edits, want) {
		t.Fatalf("edits = %+v, want %+v", kt.edits, want)
	}
}

// A cell edit in progress whose row is removed from a keyed table is dropped, even though
// another row now has its index, and it does not come back with the row.
func TestVirtualTableEditOfRemovedKeyedRowIsDropped(t *testing.T) {
	kt, rows, _ := scrolledKeyedTable(t, false)
	defer kt.h.Close()
	kt.editRow(t, 25, "Z")
	without := slices.DeleteFunc(slices.Clone(rows), func(r keyedRow) bool { return r.id == "r25" })
	kt.change(t, without)
	kt.h.Flush()
	kt.h.Press(term.KeyEnter)
	if len(kt.edits) != 0 || kt.h.Contains("r25Z") {
		t.Fatalf("an edit of a removed row was kept: edits %+v\n%s", kt.edits, kt.h.ScreenText())
	}
	kt.change(t, rows)
	kt.h.Flush()
	if kt.h.Contains("r25Z") || kt.h.FindByTestID("cell-edit-25-v") != nil {
		t.Fatalf("the dropped edit came back with the row:\n%s", kt.h.ScreenText())
	}
}

// Row nodes of a keyed table follow their rows, so state inside a cell stays with its row when
// rows are inserted above it.
func TestVirtualTableRowStateFollowsItsRow(t *testing.T) {
	mounts := 0
	cellView := func(c *matrix.Ctx, id string) matrix.Node {
		mount := matrix.UseRef(c, 0)
		if mount.Current == 0 {
			mounts++
			mount.Current = mounts
		}
		return matrix.Text(fmt.Sprintf("%s m%d", id, mount.Current))
	}
	rows := keyedRowsFrom(0, 40)
	kt := mountKeyedTable(t, rows, false, func(p *ui.VirtualTableProps) {
		ids := p.CellValue
		p.RenderCell = func(i int, k string, _ bool) matrix.Node {
			id, _, _ := ids(i, k)
			return matrix.FC(cellView, id)
		}
	})
	defer kt.h.Close()
	before := tableRowLines(kt.h)
	kt.change(t, append([]keyedRow{{"n1", 1}, {"n2", 1}}, rows...))
	kt.h.Flush()
	if got := tableRowLines(kt.h); !slices.Equal(got, before) {
		t.Fatalf("after inserting two rows above:\n%s\nwant every row with the state it had:\n%s", strings.Join(got, "\n"), strings.Join(before, "\n"))
	}
}

// Rows with the same key (which RowKey must not return) still render in order in a keyed table,
// and the table settles.
func TestVirtualTableDuplicateKeysStillRender(t *testing.T) {
	rows := keyedRowsFrom(0, 40)
	kt := mountKeyedTable(t, rows, false, func(p *ui.VirtualTableProps) {
		ids := p.CellValue
		p.RowKey = func(i int) string { // rows r0-r2 share a key, r3-r5 the next, ...
			id, _, _ := ids(i, "v")
			n, _ := strconv.Atoi(strings.TrimPrefix(id, "r"))
			return strconv.Itoa(n / 3)
		}
	})
	defer kt.h.Close()
	inOrder := func(what string, rs []keyedRow) {
		t.Helper()
		lines := tableRowLines(kt.h)
		at := slices.IndexFunc(rs, func(r keyedRow) bool { return r.id == lines[0] })
		if at < 0 {
			t.Fatalf("%s: unknown first row:\n%s", what, kt.h.ScreenText())
		}
		for i, ln := range lines {
			if at+i < len(rs) && ln != rs[at+i].id {
				t.Fatalf("%s: line %d shows %q, want %q:\n%s", what, i, ln, rs[at+i].id, kt.h.ScreenText())
			}
		}
	}
	for i := 0; i < 4; i++ {
		kt.h.WheelDown(5, 6)
	}
	inOrder("after scrolling", rows)
	inserted := append([]keyedRow{{"r100", 1}}, rows...)
	kt.change(t, inserted)
	kt.h.Flush()
	inOrder("after inserting a row above", inserted)
	settled := kt.h.ScreenText()
	kt.h.Flush()
	if kt.h.ScreenText() != settled {
		t.Fatalf("the table keeps changing after it settled")
	}
}

// A double-click on an editable cell is two clicks within 400ms of the runtime Clock: clicks a
// second apart on that clock do not start an edit, clicks at the same instant do.
func TestVirtualTableDoubleClickFollowsTheRuntimeClock(t *testing.T) {
	et := mountEditTable(t, []ui.Column{{Key: "a", Title: "A", Editable: true}}, 3, false)
	defer et.h.Close()
	target := et.h.FindByText("a1")
	if target == nil {
		t.Fatalf("cell a1 not on screen:\n%s", et.h.ScreenText())
	}
	et.h.Click(target.Rect.X, target.Rect.Y)
	et.h.AdvanceClock(time.Second)
	et.h.Click(target.Rect.X, target.Rect.Y)
	if et.h.FindByTestID("cell-edit-1-a") != nil {
		t.Fatalf("clicks a second apart started an edit:\n%s", et.h.ScreenText())
	}
	et.h.Click(target.Rect.X, target.Rect.Y)
	if et.h.FindByTestID("cell-edit-1-a") == nil {
		t.Fatalf("two clicks at the same instant did not start an edit:\n%s", et.h.ScreenText())
	}
}

// A keyed table scrolled to its very bottom, with a horizontal scrollbar taking a line of the
// viewport, keeps its rows in place when rows are inserted above.
func TestVirtualTableKeepsBottomRowsInPlaceWithAHorizontalScrollbar(t *testing.T) {
	rows := keyedRowsFrom(0, 40)
	kt := mountKeyedTable(t, rows, false, func(p *ui.VirtualTableProps) {
		p.Columns = []ui.Column{{Key: "v", Title: "V", Width: style.Cells(30)}, {Key: "w", Title: "W", Width: style.Cells(30)}}
	})
	defer kt.h.Close()
	for i := 0; i < 20; i++ {
		kt.h.WheelDown(5, 6)
	}
	before := tableRowLines(kt.h)
	if !slices.Contains(before, "r39") || !kt.h.Contains("━") {
		t.Fatalf("test setup: want the last row and a horizontal scrollbar on screen:\n%s", kt.h.ScreenText())
	}
	kt.change(t, append([]keyedRow{{"n1", 1}, {"n2", 1}}, rows...))
	if got := tableRowLines(kt.h); !slices.Equal(got, before) {
		t.Fatalf("first frame after inserting 2 rows above:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(before, "\n"))
	}
}

// Deleting the first 5 rows of a keyed VirtualTable at scroll 0 must not leave a negative
// keep.shift that traps the next WheelDown at row 0.
func TestVirtualTableWheelDownAfterDeletingFirstRowsAtScrollZero(t *testing.T) {
	for _, variable := range []bool{false, true} {
		t.Run(fmt.Sprintf("RowHeightAt=%v", variable), func(t *testing.T) {
			rows := keyedRowsFrom(0, 30)
			kt := mountKeyedTable(t, rows, variable, nil)
			defer kt.h.Close()

			kt.change(t, slices.Clone(rows[5:]))
			kt.h.Flush()
			before := tableRowLines(kt.h)
			if len(before) == 0 || before[0] != "r5" {
				t.Fatalf("expected r5 at top after deleting first 5 rows, got %v", before)
			}

			kt.h.WheelDown(5, 6)
			after := tableRowLines(kt.h)
			if slices.Equal(after, before) || after[0] == "r5" {
				t.Fatalf("single WheelDown stayed stuck at row 0:\nbefore: %v\nafter:  %v", before, after)
			}
		})
	}
}

// Clicking row 0 and then quickly clicking row 1 when both rows share a duplicate RowKey must
// NOT be treated as a double-click on the same row.
func TestVirtualTableDoubleClickDuplicateKeyDifferentRowsDoesNotEdit(t *testing.T) {
	rows := []keyedRow{{"row0", 1}, {"row1", 1}, {"row2", 1}}
	kt := mountKeyedTable(t, rows, false, func(p *ui.VirtualTableProps) {
		p.RowKey = func(int) string { return "dup" } // duplicate key across all rows
	})
	defer kt.h.Close()

	c0 := kt.h.FindByText("row0")
	c1 := kt.h.FindByText("row1")
	if c0 == nil || c1 == nil {
		t.Fatalf("expected row0 and row1 visible:\n%s", kt.h.ScreenText())
	}

	// Click row 0 then immediately click row 1 (0ms apart on FakeClock): must NOT start edit on row 1.
	kt.h.Click(c0.Rect.X, c0.Rect.Y)
	kt.h.Click(c1.Rect.X, c1.Rect.Y)
	if kt.h.FindByTestID("cell-edit-0-v") != nil || kt.h.FindByTestID("cell-edit-1-v") != nil {
		t.Fatalf("clicking two distinct rows with duplicate keys started an edit:\n%s", kt.h.ScreenText())
	}

	// A second immediate click on row 1 itself IS a double-click on row 1 and starts editing row 1.
	kt.h.Click(c1.Rect.X, c1.Rect.Y)
	if kt.h.FindByTestID("cell-edit-1-v") == nil {
		t.Fatalf("double-clicking row 1 did not start editing row 1:\n%s", kt.h.ScreenText())
	}
}

// VirtualTable with VariableHeight auto-measures wrapped CellValue and multi-line RenderCell rows,
// supports pinned columns, PageDown/PageUp/KeyEnd, inline editing, and keyed RowKey anchoring.
func TestVirtualTableVariableHeightAutoMeasuredAndKeyed(t *testing.T) {
	t.Run("wrapped CellValue and pinned columns", func(t *testing.T) {
		var editedRow int
		var editedVal string
		sel := 0
		h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
			s, setSel := matrix.UseState(c, 0)
			sel = s
			return ui.VirtualTable(ui.VirtualTableProps{
				Columns: []ui.Column{
					{Key: "id", Title: "ID", Width: style.Cells(6), Pin: ui.PinLeft},
					{Key: "desc", Title: "Desc", Width: style.Cells(14), Editable: true},
				},
				RowCount:       40,
				VariableHeight: true,
				Selected:       s,
				AutoFocus:      true,
				Editable:       true,
				OnSelect:       setSel,
				OnCellEdit: func(r int, _ string, v string) {
					editedRow, editedVal = r, v
				},
				Style: style.Style{Width: style.Cells(26), Height: style.Cells(12)},
				CellValue: func(r int, col string) (string, style.Color, style.TextAttr) {
					if col == "id" {
						return fmt.Sprintf("R%02d", r), style.NoColor, 0
					}
					if r%2 == 0 {
						return fmt.Sprintf("word%d alpha beta gamma", r), style.NoColor, 0
					}
					return fmt.Sprintf("short%d", r), style.NoColor, 0
				},
			})
		}, 26, 12)
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()

		screen := h.ScreenText()
		// Even rows wrap onto 2 lines (alpha beta / gamma), odd rows stay 1 line, and divider renders on all lines.
		if !strings.Contains(screen, "word0 alpha") || !strings.Contains(screen, "gamma") || !strings.Contains(screen, "short1") {
			t.Fatalf("expected wrapped CellValue in VariableHeight table:\n%s", screen)
		}

		// PageDown, KeyEnd, and inline editing all work.
		h.Press(term.KeyPageDown)
		if sel == 0 {
			t.Fatalf("PageDown did not advance selection")
		}
		h.SendKey(term.KeyEvent{Key: term.KeyEnd})
		if sel != 39 || !h.Contains("R39") {
			t.Fatalf("KeyEnd expected row 39 visible/selected (sel=%d):\n%s", sel, h.ScreenText())
		}
		h.SendKey(term.KeyEvent{Key: term.KeyHome})
		h.SendKey(term.KeyEvent{Key: term.KeyRight})
		h.SendKey(term.KeyEvent{Key: term.KeyF2})
		h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '!'})
		h.SendKey(term.KeyEvent{Key: term.KeyEnter})
		if editedRow != 0 || !strings.HasSuffix(editedVal, "!") {
			t.Fatalf("inline edit in VariableHeight table failed: row=%d val=%q", editedRow, editedVal)
		}
	})

	t.Run("keyed multi-line RenderCell anchors across inserts and removals", func(t *testing.T) {
		rows := keyedRowsFrom(0, 60)
		var setRows func([]keyedRow)
		var currentRows []keyedRow
		h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
			rs, set := matrix.UseState(c, rows)
			setRows = set
			currentRows = rs
			return ui.VirtualTable(ui.VirtualTableProps{
				Columns:        []ui.Column{{Key: "v", Title: "V", Width: style.Cells(16)}},
				RowCount:       len(rs),
				RowKey:         func(i int) string { return rs[i].id },
				VariableHeight: true,
				Selected:       -1,
				Style:          style.Style{Width: style.Cells(22), Height: style.Cells(12)},
				RenderCell: func(i int, _ string, _ bool) matrix.Node {
					ch := make([]matrix.Node, rs[i].lines)
					for k := range ch {
						ch[k] = matrix.Text(fmt.Sprintf("%s.%d", rs[i].id, k))
					}
					return matrix.Col(matrix.HostProps{}, ch...)
				},
			})
		}, 22, 12)
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()

		for i := 0; i < 6; i++ {
			h.WheelDown(5, 6)
		}
		before := tableRowLines(h)
		if len(before) == 0 || strings.HasPrefix(before[0], "r0.") {
			t.Fatalf("expected table to scroll past r0:\n%s", h.ScreenText())
		}

		// Insert 4 multi-line rows above the viewport.
		ins := append([]keyedRow{{"n1", 3}, {"n2", 2}, {"n3", 4}, {"n4", 1}}, currentRows...)
		setRows(ins)
		h.Flush()
		if got := tableRowLines(h); !slices.Equal(got, before) {
			t.Fatalf("keyed VariableHeight table shifted on insert above:\ngot:\n%s\nwant:\n%s",
				strings.Join(got, "\n"), strings.Join(before, "\n"))
		}

		// Delete the first 2 rows -> viewport still anchored.
		setRows(slices.Clone(ins[2:]))
		h.Flush()
		if got := tableRowLines(h); !slices.Equal(got, before) {
			t.Fatalf("keyed VariableHeight table shifted on delete above:\ngot:\n%s\nwant:\n%s",
				strings.Join(got, "\n"), strings.Join(before, "\n"))
		}
	})
}

// VirtualTable with RowHeightAt on 1,000,000 rows evaluates RowHeightAt lazily only for rows
// up to the viewport instead of querying all 1,000,000 rows on mount, wheel scroll, append, or insert-above.
func TestVirtualTableMillionRowsRowHeightAtIsLazy(t *testing.T) {
	const N = 1_000_000
	var calls int
	type span struct{ first, count int }
	var setSpan func(span)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		s, set := matrix.UseState(c, span{0, N})
		setSpan = set
		return ui.VirtualTable(ui.VirtualTableProps{
			Columns:  []ui.Column{{Key: "id", Title: "ID", Width: style.Cells(16)}},
			RowCount: s.count,
			RowKey:   func(i int) string { return fmt.Sprintf("k%d", s.first+i) },
			RowHeightAt: func(i int) int {
				calls++
				return 1 + ((s.first + i) % 3)
			},
			Selected: -1,
			Style:    style.Style{Width: style.Cells(24), Height: style.Cells(22)},
			CellValue: func(i int, _ string) (string, style.Color, style.TextAttr) {
				return fmt.Sprintf("row-%d", s.first+i), style.NoColor, 0
			},
		})
	}, 24, 22)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if calls == 0 || calls >= 1000 {
		t.Fatalf("mount queried RowHeightAt %d times for %d rows, want lazy (< 1000)", calls, N)
	}

	calls = 0
	h.WheelDown(5, 6)
	if calls >= 1000 {
		t.Fatalf("wheel scroll queried RowHeightAt %d times, want < 1000", calls)
	}

	// Tail append: 0 extra RowHeightAt calls!
	calls = 0
	setSpan(span{0, N + 1})
	h.Flush()
	if calls >= 1000 {
		t.Fatalf("append queried RowHeightAt %d times, want < 1000", calls)
	}

	// Insert above: only queries rows up to the viewport.
	calls = 0
	setSpan(span{-1, N + 2})
	h.Flush()
	if calls >= 1000 {
		t.Fatalf("insert above queried RowHeightAt %d times, want < 1000", calls)
	}
}
