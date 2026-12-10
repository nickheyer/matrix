package ui_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

func TestVirtualTableEnterWithStaleSelectionActivatesNothing(t *testing.T) {
	activated := -1
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		return ui.VirtualTable(ui.VirtualTableProps{
			Columns:    []ui.Column{{Key: "a", Title: "A"}},
			RowCount:   3,
			Selected:   7,
			AutoFocus:  true,
			Style:      style.Style{Width: style.Cells(20), Height: style.Cells(6)},
			OnActivate: func(i int) { activated = i },
		})
	}, 30, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Press(term.KeyEnter)
	if activated != -1 {
		t.Fatalf("Enter activated row %d of a 3-row table", activated)
	}
}

type tableHeightMode int

const (
	tableModeFixed tableHeightMode = iota
	tableModeRowHeightAt
	tableModeVariableHeight
)

// benchMillionRowTable mounts a VirtualTable of a million rows in a 40-line viewport, scrolled
// ten notches down; with keyed set, RowKey names each row by its id. change applies a change
// to the rows in a key event and flushes.
func benchMillionRowTable(b *testing.B, mode tableHeightMode, keyed bool) (h *matrix.TestApp, change func(func(benchSpan) benchSpan)) {
	b.Helper()
	ids := benchIDs()
	var pending func(benchSpan) benchSpan
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		span, setSpan := matrix.UseStateFunc(c, benchSpan{0, benchRows})
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyF5 && pending != nil {
				setSpan(pending)
				pending = nil
			}
		})
		p := ui.VirtualTableProps{
			Columns:  []ui.Column{{Key: "id", Title: "ID"}, {Key: "v", Title: "Value"}},
			RowCount: span.count,
			Selected: -1,
			Style:    style.Style{Height: style.Cells(42)},
		}
		switch mode {
		case tableModeRowHeightAt:
			p.RowHeightAt = func(i int) int { return 1 + ((span.first+i)*5)&3 }
			p.CellValue = func(i int, k string) (string, style.Color, style.TextAttr) {
				return k + ids[benchPrepends+span.first+i], style.NoColor, 0
			}
		case tableModeVariableHeight:
			p.VariableHeight = true
			p.RenderCell = func(i int, k string, _ bool) matrix.Node {
				id := span.first + i
				if k != "v" {
					return matrix.Text(ids[benchPrepends+id])
				}
				lines := make([]matrix.Node, 1+(id*5&3))
				for ln := range lines {
					lines[ln] = matrix.Text(fmt.Sprintf("v%d.%d", id, ln))
				}
				return matrix.Col(matrix.HostProps{}, lines...)
			}
		default:
			p.CellValue = func(i int, k string) (string, style.Color, style.TextAttr) {
				return k + ids[benchPrepends+span.first+i], style.NoColor, 0
			}
		}
		if keyed {
			p.RowKey = func(i int) string { return ids[benchPrepends+span.first+i] }
		}
		return ui.VirtualTable(p)
	}, 60, 42)
	if err != nil {
		b.Fatal(err)
	}
	change = func(fn func(benchSpan) benchSpan) {
		pending = fn
		h.Engine().InjectEvent(term.KeyEvent{Key: term.KeyF5})
		h.Flush()
	}
	for i := 0; i < 10; i++ {
		h.WheelDown(5, 5)
	}
	return h, change
}

func benchVirtualTableFrames(b *testing.B, frame func(h *matrix.TestApp, change func(func(benchSpan) benchSpan))) {
	for _, tc := range []struct {
		name string
		mode tableHeightMode
	}{
		{"fixed", tableModeFixed},
		{"RowHeightAt", tableModeRowHeightAt},
		{"VariableHeight", tableModeVariableHeight},
	} {
		for _, keyed := range []bool{false, true} {
			name := tc.name + "/" + map[bool]string{false: "index", true: "keyed"}[keyed]
			b.Run(name, func(b *testing.B) {
				h, change := benchMillionRowTable(b, tc.mode, keyed)
				defer h.Close()
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					frame(h, change)
				}
			})
		}
	}
}

// One wheel notch of a million-row table.
func BenchmarkVirtualTableMillionRowsWheelFrame(b *testing.B) {
	benchVirtualTableFrames(b, func(h *matrix.TestApp, _ func(func(benchSpan) benchSpan)) {
		h.WheelDown(5, 5)
	})
}

// One row inserted above the viewport of a million-row table.
func BenchmarkVirtualTableMillionRowsInsertAboveFrame(b *testing.B) {
	benchVirtualTableFrames(b, func(_ *matrix.TestApp, change func(func(benchSpan) benchSpan)) {
		change(func(s benchSpan) benchSpan { return benchSpan{s.first - 1, s.count + 1} })
	})
}

// One row appended to the end of a million-row table.
func BenchmarkVirtualTableMillionRowsAppendFrame(b *testing.B) {
	benchVirtualTableFrames(b, func(_ *matrix.TestApp, change func(func(benchSpan) benchSpan)) {
		change(func(s benchSpan) benchSpan { return benchSpan{s.first, s.count + 1} })
	})
}

// Mounting a million-row VirtualTable in VariableHeight and RowHeightAt modes.
func BenchmarkVirtualTableMillionRowsMount(b *testing.B) {
	ids := benchIDs()
	for _, useFn := range []bool{false, true} {
		name := map[bool]string{false: "VariableHeight", true: "RowHeightAt"}[useFn]
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
					p := ui.VirtualTableProps{
						Columns:  []ui.Column{{Key: "id", Title: "ID"}, {Key: "v", Title: "Value"}},
						RowCount: benchRows,
						RowKey:   func(idx int) string { return ids[benchPrepends+idx] },
						Selected: -1,
						Style:    style.Style{Height: style.Cells(42)},
						CellValue: func(idx int, k string) (string, style.Color, style.TextAttr) {
							return k + ids[benchPrepends+idx], style.NoColor, 0
						},
					}
					if useFn {
						p.RowHeightAt = func(idx int) int { return 1 + (idx*5)&3 }
					} else {
						p.VariableHeight = true
					}
					return ui.VirtualTable(p)
				}, 60, 42)
				if err != nil {
					b.Fatal(err)
				}
				h.Close()
			}
		})
	}
}

// The j, k and G shortcuts of a list or table are those keys on their own. With Ctrl, Alt or
// Super held they are other keys - Ctrl+K opens the command palette of the standard keymap -
// and are left for whoever binds them.
func TestVirtualListAndTableLeaveModifiedLetterKeysAlone(t *testing.T) {
	type widget struct {
		name string
		node func(selected int, onSelect func(int)) matrix.Node
	}
	widgets := []widget{
		{"VirtualList", func(selected int, onSelect func(int)) matrix.Node {
			return ui.VirtualList(ui.VirtualListProps{
				ItemCount: 50, Selected: selected, OnSelect: onSelect, AutoFocus: true,
				Style:     style.Style{Height: style.Cells(6)},
				RenderRow: func(i int, _ bool) matrix.Node { return matrix.Text(fmt.Sprintf("row-%02d", i)) },
			})
		}},
		{"VirtualTable", func(selected int, onSelect func(int)) matrix.Node {
			return ui.VirtualTable(ui.VirtualTableProps{
				Columns:  []ui.Column{{Key: "a", Title: "A", Width: style.Cells(12)}},
				RowCount: 50, Selected: selected, OnSelect: onSelect, AutoFocus: true,
				Style: style.Style{Width: style.Cells(30), Height: style.Cells(8)},
				CellValue: func(row int, _ string) (string, style.Color, style.TextAttr) {
					return fmt.Sprintf("cell-%02d", row), style.NoColor, 0
				},
			})
		}},
	}
	for _, w := range widgets {
		t.Run(w.name, func(t *testing.T) {
			selected := 10
			var passed []string // keys that reached a global subscriber
			h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
				sel, setSel := matrix.UseState(c, 10)
				selected = sel
				matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
					if ev.Key == term.KeyRune {
						passed = append(passed, fmt.Sprintf("%d+%c", ev.Mod, ev.Rune))
					}
				})
				return w.node(sel, setSel)
			}, 30, 10)
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()

			for _, mod := range []term.ModMask{term.ModCtrl, term.ModAlt, term.ModSuper, term.ModCtrl | term.ModShift} {
				for _, r := range []rune{'j', 'k', 'G'} {
					passed = passed[:0]
					h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: r, Mod: mod})
					if selected != 10 {
						t.Fatalf("mod %d + %c moved the selection to %d", mod, r, selected)
					}
					if len(passed) != 1 {
						t.Fatalf("mod %d + %c did not reach the application's key subscriber (seen: %v)", mod, r, passed)
					}
				}
			}

			// On their own they move the selection as before; G may arrive with Shift reported.
			h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'j'})
			if selected != 11 {
				t.Fatalf("j: selection %d, want 11", selected)
			}
			h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'k'})
			h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'k'})
			if selected != 9 {
				t.Fatalf("k k: selection %d, want 9", selected)
			}
			h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'G', Mod: term.ModShift})
			if selected != 49 {
				t.Fatalf("Shift+G: selection %d, want 49", selected)
			}
			h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'k'})
			h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'G'})
			if selected != 49 {
				t.Fatalf("G: selection %d, want 49", selected)
			}
		})
	}
}

type cellEdit struct {
	row      int
	col, val string
}

// editTable is a VirtualTable over a mutable model: cells read from vals (default "<key><row>"),
// OnCellEdit stores into it and records every call.
type editTable struct {
	h     *matrix.TestApp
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
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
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
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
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
			h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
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

// PageUp moves by the rows that fit in a viewport above the selection, not by the count that
// fits below it: with tall rows above and short rows below, the latter skips whole pages.
func TestVirtualTableVariableHeightPageUpMovesOnePage(t *testing.T) {
	sel := 0
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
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

// keyedTable is a VirtualTable over rows named by id (RowKey), one column showing the id, below
// a line that shows how many rows the current render has. Rows are 1 cell tall, or as many as
// their lines with variable heights.
type keyedTable struct {
	h       *matrix.TestApp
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
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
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
func tableRowLines(h *matrix.TestApp) []string {
	var out []string
	for _, ln := range screenLines(h)[3:] {
		out = append(out, strings.TrimSpace(strings.TrimRight(ln, " │┃▲▼█")))
	}
	return out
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

// VirtualTable with VariableHeight auto-measures wrapped CellValue and multi-line RenderCell rows,
// supports pinned columns, PageDown/PageUp/KeyEnd, inline editing, and keyed RowKey anchoring.
func TestVirtualTableVariableHeightAutoMeasuredAndKeyed(t *testing.T) {
	t.Run("wrapped CellValue and pinned columns", func(t *testing.T) {
		var editedRow int
		var editedVal string
		sel := 0
		h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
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
		h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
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

// Rows that fit exactly stop fitting when the horizontal scrollbar takes a row. The vertical
// scrollbar has to appear then - it was only decided before the horizontal one was.
func TestVirtualTableVerticalScrollbarAppearsWhenHorizontalBarTakesARow(t *testing.T) {
	const rows = 6
	mount := func(colW int) *matrix.TestApp {
		h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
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

	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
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

func TestWheelBurstVirtualTable(t *testing.T) {
	root := func(c *matrix.Ctx) matrix.Node {
		return ui.VirtualTable(ui.VirtualTableProps{
			Columns:  []ui.Column{{Key: "a", Title: "A", Width: style.Cells(30)}, {Key: "b", Title: "B", Width: style.Cells(30)}},
			RowCount: 100,
			Style:    style.Style{Width: style.Cells(40), Height: style.Cells(12)},
			CellValue: func(r int, k string) (string, style.Color, style.TextAttr) {
				return fmt.Sprintf("%s%d", k, r), style.NoColor, 0
			},
		})
	}
	t.Run("vertical", func(t *testing.T) {
		assertWheelBurstEquivalent(t, 40, 12, root, nil, 5, 5, term.MouseWheelDown, 2)
	})
	t.Run("horizontal", func(t *testing.T) {
		assertWheelBurstEquivalent(t, 40, 12, root, nil, 5, 5, term.MouseWheelRight, 2)
	})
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

	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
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
