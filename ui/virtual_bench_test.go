package ui_test

import (
	"fmt"
	"strconv"
	"sync"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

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

// benchMillionRowList mounts a VariableHeight VirtualList of a million rows, 1 to 4 lines tall
// (estimated at 1), in a 40-line viewport; with keyed set, ItemKey names each row by its id.
// change applies a change to the rows in a key event and flushes.
func benchMillionRowList(b *testing.B, keyed bool) (h *matrixtest.Harness, change func(func(benchSpan) benchSpan)) {
	b.Helper()
	ids := benchIDs()
	var pending func(benchSpan) benchSpan
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		span, setSpan := matrix.UseStateFunc(c, benchSpan{0, benchRows})
		sel, setSel := matrix.UseState(c, 0)
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyF5 && pending != nil {
				setSpan(pending)
				pending = nil
			}
		})
		p := ui.VirtualListProps{
			ItemCount:      span.count,
			VariableHeight: true,
			Selected:       sel,
			OnSelect:       setSel,
			FocusID:        "list",
			AutoFocus:      true,
			Style:          style.Style{Height: style.Cells(40)},
			RenderRow: func(i int, _ bool) matrix.Node {
				id := span.first + i
				lines := make([]matrix.Node, 1+(id*5&3))
				for k := range lines {
					lines[k] = matrix.Text(fmt.Sprintf("row %d.%d", id, k))
				}
				return matrix.Col(matrix.HostProps{}, lines...)
			},
		}
		if keyed {
			p.ItemKey = func(i int) string { return ids[benchPrepends+span.first+i] }
		}
		return ui.VirtualList(p)
	}, 60, 40)
	if err != nil {
		b.Fatal(err)
	}
	change = func(fn func(benchSpan) benchSpan) {
		pending = fn
		h.Engine().InjectEvent(term.KeyEvent{Key: term.KeyF5})
		h.Flush()
	}
	// Show (and measure) the first 5,000 rows page by page, more than a keyed list remembers,
	// then scroll by wheel so no keyboard reveal is pending.
	for i := 0; i < 400 && !h.Contains("row 5000."); i++ {
		h.Press(term.KeyPageDown)
	}
	h.WheelDown(5, 5)
	return h, change
}

func benchVirtualListFrames(b *testing.B, frame func(h *matrixtest.Harness, change func(func(benchSpan) benchSpan))) {
	for _, keyed := range []bool{false, true} {
		b.Run(map[bool]string{false: "index", true: "keyed"}[keyed], func(b *testing.B) {
			h, change := benchMillionRowList(b, keyed)
			defer h.Close()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				frame(h, change)
			}
		})
	}
}

// One wheel notch through measured rows of a million-row list, measuring the rows that scroll
// into view.
func BenchmarkVirtualListMillionRowsWheelFrame(b *testing.B) {
	benchVirtualListFrames(b, func(h *matrixtest.Harness, _ func(func(benchSpan) benchSpan)) {
		h.WheelDown(5, 5)
	})
}

// One row inserted above the viewport of a million-row list.
func BenchmarkVirtualListMillionRowsInsertAboveFrame(b *testing.B) {
	benchVirtualListFrames(b, func(_ *matrixtest.Harness, change func(func(benchSpan) benchSpan)) {
		change(func(s benchSpan) benchSpan { return benchSpan{s.first - 1, s.count + 1} })
	})
}

// One row appended to the end of a million-row list (a growing log).
func BenchmarkVirtualListMillionRowsAppendFrame(b *testing.B) {
	benchVirtualListFrames(b, func(_ *matrixtest.Harness, change func(func(benchSpan) benchSpan)) {
		change(func(s benchSpan) benchSpan { return benchSpan{s.first, s.count + 1} })
	})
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
func benchMillionRowTable(b *testing.B, mode tableHeightMode, keyed bool) (h *matrixtest.Harness, change func(func(benchSpan) benchSpan)) {
	b.Helper()
	ids := benchIDs()
	var pending func(benchSpan) benchSpan
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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

func benchVirtualTableFrames(b *testing.B, frame func(h *matrixtest.Harness, change func(func(benchSpan) benchSpan))) {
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
	benchVirtualTableFrames(b, func(h *matrixtest.Harness, _ func(func(benchSpan) benchSpan)) {
		h.WheelDown(5, 5)
	})
}

// One row inserted above the viewport of a million-row table.
func BenchmarkVirtualTableMillionRowsInsertAboveFrame(b *testing.B) {
	benchVirtualTableFrames(b, func(_ *matrixtest.Harness, change func(func(benchSpan) benchSpan)) {
		change(func(s benchSpan) benchSpan { return benchSpan{s.first - 1, s.count + 1} })
	})
}

// One row appended to the end of a million-row table.
func BenchmarkVirtualTableMillionRowsAppendFrame(b *testing.B) {
	benchVirtualTableFrames(b, func(_ *matrixtest.Harness, change func(func(benchSpan) benchSpan)) {
		change(func(s benchSpan) benchSpan { return benchSpan{s.first, s.count + 1} })
	})
}

// Mounting a million-row VirtualList in VariableHeight and RowHeightAt modes.
func BenchmarkVirtualListMillionRowsMount(b *testing.B) {
	ids := benchIDs()
	for _, useFn := range []bool{false, true} {
		name := map[bool]string{false: "VariableHeight", true: "RowHeightAt"}[useFn]
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
					p := ui.VirtualListProps{
						ItemCount: benchRows,
						ItemKey:   func(idx int) string { return ids[benchPrepends+idx] },
						Selected:  -1,
						Style:     style.Style{Height: style.Cells(40)},
						RenderRow: func(idx int, _ bool) matrix.Node {
							return matrix.Text(ids[benchPrepends+idx])
						},
					}
					if useFn {
						p.RowHeightAt = func(idx int) int { return 1 + (idx*5)&3 }
					} else {
						p.VariableHeight = true
					}
					return ui.VirtualList(p)
				}, 60, 40)
				if err != nil {
					b.Fatal(err)
				}
				h.Close()
			}
		})
	}
}

// Mounting a million-row VirtualTable in VariableHeight and RowHeightAt modes.
func BenchmarkVirtualTableMillionRowsMount(b *testing.B) {
	ids := benchIDs()
	for _, useFn := range []bool{false, true} {
		name := map[bool]string{false: "VariableHeight", true: "RowHeightAt"}[useFn]
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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
