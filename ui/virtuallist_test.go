package ui_test

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

// Enter on a list whose controlled Selected is past the end (rows removed) must not report the
// activation of a row that does not exist (the callback typically indexes a slice with it).
func TestVirtualListEnterWithStaleSelectionActivatesNothing(t *testing.T) {
	var setCount func(int)
	activated := -1
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		n, sc := matrix.UseState(c, 10)
		setCount = sc
		return ui.VirtualList(ui.VirtualListProps{
			ItemCount:  n,
			Selected:   7,
			AutoFocus:  true,
			Style:      style.Style{Height: style.Cells(5)},
			OnActivate: func(i int) { activated = i },
			RenderRow:  func(i int, _ bool) matrix.Node { return matrix.Text("row") },
		})
	}, 30, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	setCount(3)
	h.Flush()
	h.Press(term.KeyEnter)
	if activated != -1 {
		t.Fatalf("Enter activated row %d of a 3-row list", activated)
	}
}

// benchMillionRowList mounts a VariableHeight VirtualList of a million rows, 1 to 4 lines tall
// (estimated at 1), in a 40-line viewport; with keyed set, ItemKey names each row by its id.
// change applies a change to the rows in a key event and flushes.
func benchMillionRowList(b *testing.B, keyed bool) (h *matrix.TestApp, change func(func(benchSpan) benchSpan)) {
	b.Helper()
	ids := benchIDs()
	var pending func(benchSpan) benchSpan
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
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

func benchVirtualListFrames(b *testing.B, frame func(h *matrix.TestApp, change func(func(benchSpan) benchSpan))) {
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
	benchVirtualListFrames(b, func(h *matrix.TestApp, _ func(func(benchSpan) benchSpan)) {
		h.WheelDown(5, 5)
	})
}

// One row inserted above the viewport of a million-row list.
func BenchmarkVirtualListMillionRowsInsertAboveFrame(b *testing.B) {
	benchVirtualListFrames(b, func(_ *matrix.TestApp, change func(func(benchSpan) benchSpan)) {
		change(func(s benchSpan) benchSpan { return benchSpan{s.first - 1, s.count + 1} })
	})
}

// One row appended to the end of a million-row list (a growing log).
func BenchmarkVirtualListMillionRowsAppendFrame(b *testing.B) {
	benchVirtualListFrames(b, func(_ *matrix.TestApp, change func(func(benchSpan) benchSpan)) {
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
				h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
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

type measuredListHandle struct {
	h        *matrix.TestApp
	selected *int
	setCount func(int)
}

// mountMeasuredList mounts an auto-measured (VariableHeight) VirtualList whose rows are 3
// lines tall while the height estimate is 1, i.e. every row changes height when measured.
func mountMeasuredList(t *testing.T, count, viewH int) measuredListHandle {
	t.Helper()
	selected := 0
	var setCount func(int)
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		n, sc := matrix.UseState(c, count)
		setCount = sc
		sel, setSel := matrix.UseState(c, 0)
		selected = sel
		return ui.VirtualList(ui.VirtualListProps{
			ItemCount:      n,
			VariableHeight: true,
			Selected:       sel,
			FocusID:        "vl",
			AutoFocus:      true,
			Style:          style.Style{Height: style.Cells(viewH)},
			OnSelect:       setSel,
			RenderRow: func(i int, _ bool) matrix.Node {
				return matrix.Col(matrix.HostProps{},
					matrix.Text(fmt.Sprintf("msg %d", i)),
					matrix.Text(fmt.Sprintf("  body %d", i)),
					matrix.Text(fmt.Sprintf("  end %d", i)),
				)
			},
		})
	}, 40, viewH+2)
	if err != nil {
		t.Fatal(err)
	}
	return measuredListHandle{h: h, selected: &selected, setCount: setCount}
}

func screenRowOf(h *matrix.TestApp, needle string) int {
	for y, ln := range strings.Split(h.ScreenText(), "\n") {
		if strings.Contains(ln, needle+" ") || strings.HasSuffix(strings.TrimRight(ln, " "), needle) {
			return y
		}
	}
	return -1
}

// Appending an item (chat log / streaming output) must not throw away measured heights and
// make the viewport jump to unrelated rows.
func TestVirtualListMeasuredAppendKeepsViewport(t *testing.T) {
	m := mountMeasuredList(t, 40, 10)
	defer m.h.Close()
	// Scroll to the middle with the keyboard so the rows there are measured.
	for i := 0; i < 15; i++ {
		m.h.Press(term.KeyDown)
	}
	before := m.h.ScreenText()
	row := screenRowOf(m.h, "msg 15")
	if row < 0 {
		t.Fatalf("selected row not visible before append:\n%s", before)
	}
	m.setCount(41)
	m.h.Flush()
	if got := screenRowOf(m.h, "msg 15"); got != row || m.h.ScreenText() != before {
		t.Fatalf("viewport jumped after appending one item (msg 15 at row %d -> %d)\nbefore:\n%s\nafter:\n%s",
			row, got, before, m.h.ScreenText())
	}
}

// Scrolling up into rows that were never measured must move the visible content by exactly
// the scrolled distance: rows growing above the old top must not push it further down.
func TestVirtualListMeasuredWheelUpDoesNotJump(t *testing.T) {
	m := mountMeasuredList(t, 200, 12)
	defer m.h.Close()
	m.h.Press(term.KeyEnd) // jump: everything above the bottom region is unmeasured
	for step := 0; step < 4; step++ {
		before := strings.Split(m.h.ScreenText(), "\n")
		probe := -1
		for y := len(before) - 1; y >= 0; y-- {
			if strings.HasPrefix(before[y], "msg ") {
				probe = y
				break
			}
		}
		if probe < 0 || probe+3 >= 12 {
			// need a row header that stays on screen after moving down 3 lines
			for y := 0; y < len(before); y++ {
				if strings.HasPrefix(before[y], "msg ") && y+3 < 12 {
					probe = y
					break
				}
			}
		}
		label := strings.TrimSpace(before[probe])
		m.h.WheelUp(2, 2)
		after := strings.Split(m.h.ScreenText(), "\n")
		got := -1
		for y, ln := range after {
			if strings.TrimSpace(ln) == label {
				got = y
			}
		}
		if got != probe+3 {
			t.Fatalf("wheel-up #%d moved %q from line %d to %d, want %d\nbefore:\n%s\nafter:\n%s",
				step+1, label, probe, got, probe+3, strings.Join(before, "\n"), strings.Join(after, "\n"))
		}
	}
}

type keyedListHandle struct {
	h       *matrix.TestApp
	setRows func([]keyedRow)
	frame   *oneFrame
}

// mountKeyedList mounts an auto-measured VirtualList over rows, keyed by row id, below a header
// line that shows how many rows the current render has (so a test can tell which render a frame
// shows). Rows are 1 to 4 lines tall; the height estimate is 1.
func mountKeyedList(t *testing.T, rows []keyedRow, viewH int) keyedListHandle {
	t.Helper()
	var setRows func([]keyedRow)
	frame := &oneFrame{}
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		rs, set := matrix.UseState(c, rows)
		setRows = set
		frame.use(c)
		return matrix.Col(matrix.HostProps{},
			matrix.Text(fmt.Sprintf("count %d", len(rs))),
			ui.VirtualList(ui.VirtualListProps{
				ItemCount:      len(rs),
				ItemKey:        func(i int) string { return rs[i].id },
				VariableHeight: true,
				Selected:       -1,
				Style:          style.Style{Height: style.Cells(viewH)},
				RenderRow: func(i int, _ bool) matrix.Node {
					r := rs[i]
					lines := make([]matrix.Node, r.lines)
					for k := range lines {
						lines[k] = matrix.Text(fmt.Sprintf("%s.%d", r.id, k))
					}
					return matrix.Col(matrix.HostProps{}, lines...)
				},
			}),
		)
	}, 30, viewH+1)
	if err != nil {
		t.Fatal(err)
	}
	return keyedListHandle{h: h, setRows: func(r []keyedRow) { setRows(r) }, frame: frame}
}

// changeRowsOneFrame replaces the rows and renders exactly one frame, failing if that frame does
// not show the new rows.
func (m keyedListHandle) changeRowsOneFrame(t *testing.T, rows []keyedRow) string {
	t.Helper()
	m.frame.run(m.h, func() { m.setRows(rows) })
	screen := m.h.ScreenText()
	if want := fmt.Sprintf("count %d", len(rows)); !strings.HasPrefix(screen, want) {
		t.Fatalf("the frame after the change does not show it yet (want %q):\n%s", want, screen)
	}
	return screen
}

// keyedScreen is what mountKeyedList shows for rows when the viewport starts skip lines into
// the row with id top: the count header, then viewH lines.
func keyedScreen(rows []keyedRow, top string, skip, viewH int) []string {
	out := []string{fmt.Sprintf("count %d", len(rows))}
	started := false
	for _, r := range rows {
		started = started || r.id == top
		for k := 0; started && k < r.lines; k++ {
			if skip > 0 {
				skip--
				continue
			}
			if len(out) <= viewH {
				out = append(out, fmt.Sprintf("%s.%d", r.id, k))
			}
		}
	}
	for len(out) <= viewH {
		out = append(out, "")
	}
	return out
}

// mountScrolledKeyedList mounts rows r0..r59 in a 12-line viewport and wheels down 13 notches
// (39 lines), so the viewport starts on the last line of r15 (a 4-line row) and every row
// above it has been measured.
func mountScrolledKeyedList(t *testing.T) (keyedListHandle, []keyedRow) {
	t.Helper()
	rows := keyedRowsFrom(0, 60)
	m := mountKeyedList(t, rows, 12)
	for i := 0; i < 13; i++ {
		m.h.WheelDown(2, 3)
	}
	if got, want := screenLines(m.h), keyedScreen(rows, "r15", 3, 12); !slices.Equal(got, want) {
		m.h.Close()
		t.Fatalf("test setup: screen\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	return m, rows
}

func assertKeyedScreen(t *testing.T, what string, h *matrix.TestApp, want []string) {
	t.Helper()
	if got := screenLines(h); !slices.Equal(got, want) {
		t.Fatalf("%s:\n%s\nwant:\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A row the keyboard asked to keep in view stays the one kept in view when rows are inserted
// above it: the viewport does not jump to whatever item is now at its old index.
func TestVirtualListPendingRevealFollowsItsItem(t *testing.T) {
	rows := keyedRowsFrom(0, 60)
	var setRows func([]keyedRow)
	frame := &oneFrame{}
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		rs, set := matrix.UseState(c, rows)
		setRows = set
		sel, setSel := matrix.UseState(c, 0)
		frame.use(c)
		return matrix.Col(matrix.HostProps{},
			matrix.Text(fmt.Sprintf("count %d", len(rs))),
			ui.VirtualList(ui.VirtualListProps{
				ItemCount:      len(rs),
				ItemKey:        func(i int) string { return rs[i].id },
				VariableHeight: true,
				Selected:       sel,
				OnSelect:       setSel,
				AutoFocus:      true,
				Style:          style.Style{Height: style.Cells(12)},
				RenderRow: func(i int, _ bool) matrix.Node {
					lines := make([]matrix.Node, rs[i].lines)
					for k := range lines {
						lines[k] = matrix.Text(fmt.Sprintf("%s.%d", rs[i].id, k))
					}
					return matrix.Col(matrix.HostProps{}, lines...)
				},
			}),
		)
	}, 30, 13)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	for i := 0; i < 10; i++ {
		h.Press(term.KeyDown) // row 10 is selected and kept in view
	}
	before := screenLines(h)
	top, _, _ := strings.Cut(before[1], ".")
	at := slices.IndexFunc(rows, func(r keyedRow) bool { return r.id == top })
	if at < 5 || at > 10 {
		t.Fatalf("test setup: want the top row between 5 and 10 so index 10 is inserted rows, got %s:\n%s", top, strings.Join(before, "\n"))
	}
	added := []keyedRow{{"n1", 3}, {"n2", 2}, {"n3", 4}, {"n4", 1}, {"n5", 3}, {"n6", 2}}
	inserted := slices.Concat(rows[:at], added, rows[at:])
	frame.run(h, func() { setRows(inserted) })
	want := slices.Clone(before)
	want[0] = "count 66"
	assertKeyedScreen(t, "first frame after inserting 6 rows above", h, want)
	h.Flush()
	assertKeyedScreen(t, "after the insert settled", h, want)
}

// When no row of the viewport is found near where it was (the items were sorted the other way
// round), the viewport keeps its top index, and the rows there are laid out at their heights.
func TestVirtualListKeepsTopIndexWhenTheItemsAreReversed(t *testing.T) {
	m, rows := mountScrolledKeyedList(t)
	defer m.h.Close()
	reversed := slices.Clone(rows)
	slices.Reverse(reversed)
	m.changeRowsOneFrame(t, reversed)
	want := keyedScreen(reversed, reversed[15].id, 0, 12) // index 15 (r44, one line) at the top
	assertKeyedScreen(t, "first frame after reversing the rows", m.h, want)
	m.h.Flush()
	assertKeyedScreen(t, "after the reversal settled", m.h, want)
}

// Reordering rows on screen lays every row out at its own measured height in the first frame,
// without measuring it again: the list renders once for the change.
func TestVirtualListReorderedRowsKeepTheirMeasuredHeights(t *testing.T) {
	rows := keyedRowsFrom(0, 60)
	renders := map[string]int{}
	var setRows func([]keyedRow)
	frame := &oneFrame{}
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		rs, set := matrix.UseState(c, rows)
		setRows = set
		frame.use(c)
		return matrix.Col(matrix.HostProps{},
			matrix.Text(fmt.Sprintf("count %d", len(rs))),
			ui.VirtualList(ui.VirtualListProps{
				ItemCount:      len(rs),
				ItemKey:        func(i int) string { return rs[i].id },
				VariableHeight: true,
				Selected:       -1,
				Style:          style.Style{Height: style.Cells(12)},
				RenderRow: func(i int, _ bool) matrix.Node {
					r := rs[i]
					renders[r.id]++
					lines := make([]matrix.Node, r.lines)
					for k := range lines {
						lines[k] = matrix.Text(fmt.Sprintf("%s.%d", r.id, k))
					}
					return matrix.Col(matrix.HostProps{}, lines...)
				},
			}),
		)
	}, 30, 13)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	// r0..r5 are 1, 2, 3, 4, 1 and 2 lines tall: swap r1 and r3, then reverse the rows below r0.
	for _, order := range [][]int{{0, 3, 2, 1, 4, 5}, {0, 5, 4, 3, 2, 1}} {
		next := append([]keyedRow{}, rows...)
		for i, j := range order {
			next[i] = rows[j]
		}
		clear(renders)
		frame.run(h, func() { setRows(next) })
		assertKeyedScreen(t, fmt.Sprintf("first frame of order %v", order), h, keyedScreen(next, next[0].id, 0, 12))
		for id, n := range renders {
			if n != 1 {
				t.Fatalf("order %v: row %s rendered %d times in the frame (re-measured), want once", order, id, n)
			}
		}
		rows = next
	}
}

// A fixed-height keyed list keeps the row at the top of the viewport when rows are inserted
// above it; so does one whose heights come from RowHeightAt.
func TestVirtualListKeyedWithoutMeasuringKeepsTopRowWhenRowsAreInsertedAbove(t *testing.T) {
	for _, variable := range []bool{false, true} {
		t.Run(fmt.Sprintf("RowHeightAt=%v", variable), func(t *testing.T) {
			rows := keyedRowsFrom(0, 80)
			var setRows func([]keyedRow)
			frame := &oneFrame{}
			h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
				rs, set := matrix.UseState(c, rows)
				setRows = set
				frame.use(c)
				p := ui.VirtualListProps{
					ItemCount: len(rs),
					ItemKey:   func(i int) string { return rs[i].id },
					Selected:  -1,
					Style:     style.Style{Height: style.Cells(10)},
					RenderRow: func(i int, _ bool) matrix.Node {
						lines := make([]matrix.Node, rs[i].lines)
						for k := range lines {
							lines[k] = matrix.Text(fmt.Sprintf("%s.%d", rs[i].id, k))
						}
						return matrix.Col(matrix.HostProps{}, lines...)
					},
				}
				if variable {
					p.RowHeightAt = func(i int) int { return rs[i].lines }
				}
				return ui.VirtualList(p)
			}, 30, 10)
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			for i := 0; i < 7; i++ {
				h.WheelDown(2, 2)
			}
			before := h.ScreenText()
			if strings.Contains(before, "r0.0") {
				t.Fatalf("test setup: the list did not scroll:\n%s", before)
			}
			frame.run(h, func() { setRows(append([]keyedRow{{"n1", 2}, {"n2", 3}, {"n3", 1}}, rows...)) })
			if got := h.ScreenText(); got != before {
				t.Fatalf("first frame after inserting 3 rows above:\n%s\nwant:\n%s", got, before)
			}
		})
	}
}

// Rows with the same key (which ItemKey must not return) still render, each at its own
// height and in order, and the list settles.
func TestVirtualListDuplicateKeysStillRender(t *testing.T) {
	rows := keyedRowsFrom(0, 40)
	var setRows func([]keyedRow)
	frame := &oneFrame{}
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		rs, set := matrix.UseState(c, rows)
		setRows = set
		frame.use(c)
		return matrix.Col(matrix.HostProps{},
			matrix.Text(fmt.Sprintf("count %d", len(rs))),
			ui.VirtualList(ui.VirtualListProps{
				ItemCount: len(rs),
				ItemKey: func(i int) string { // rows r0-r2 share a key, r3-r5 the next, ...
					n, _ := strconv.Atoi(strings.TrimPrefix(rs[i].id, "r"))
					return strconv.Itoa(n / 3)
				},
				VariableHeight: true,
				Selected:       -1,
				Style:          style.Style{Height: style.Cells(12)},
				RenderRow: func(i int, _ bool) matrix.Node {
					lines := make([]matrix.Node, rs[i].lines)
					for k := range lines {
						lines[k] = matrix.Text(fmt.Sprintf("%s.%d", rs[i].id, k))
					}
					return matrix.Col(matrix.HostProps{}, lines...)
				},
			}),
		)
	}, 30, 13)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	// assertRowsInOrder checks that the screen shows rs from wherever its first line is, each
	// row with all its lines.
	assertRowsInOrder := func(what string, rs []keyedRow) {
		t.Helper()
		lines := screenLines(h)
		top, line, _ := strings.Cut(lines[1], ".")
		skip, _ := strconv.Atoi(line)
		assertKeyedScreen(t, what, h, keyedScreen(rs, top, skip, 12))
	}
	for i := 0; i < 5; i++ {
		h.WheelDown(2, 3)
	}
	assertRowsInOrder("after scrolling", rows)
	inserted := append([]keyedRow{{"r100", 2}}, rows...) // shares key 33 with no other row
	frame.run(h, func() { setRows(inserted) })
	h.Flush()
	assertRowsInOrder("after inserting a row above", inserted)
	settled := h.ScreenText()
	h.Flush()
	if h.ScreenText() != settled {
		t.Fatalf("the list keeps changing after it settled")
	}
}

// Deleting the first 5 rows of a keyed VirtualList at scroll 0 must not leave a negative
// keep.shift that traps the next WheelDown at row 0.
func TestVirtualListWheelDownAfterDeletingFirstRowsAtScrollZero(t *testing.T) {
	for _, variable := range []bool{false, true} {
		t.Run(fmt.Sprintf("VariableHeight=%v", variable), func(t *testing.T) {
			rows := keyedRowsFrom(0, 30)
			if !variable {
				for i := range rows {
					rows[i].lines = 1
				}
			}
			var setRows func([]keyedRow)
			frame := &oneFrame{}
			h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
				rs, set := matrix.UseState(c, rows)
				setRows = set
				frame.use(c)
				return matrix.Col(matrix.HostProps{},
					matrix.Text(fmt.Sprintf("count %d", len(rs))),
					ui.VirtualList(ui.VirtualListProps{
						ItemCount:      len(rs),
						ItemKey:        func(i int) string { return rs[i].id },
						VariableHeight: variable,
						Selected:       -1,
						Style:          style.Style{Height: style.Cells(10)},
						RenderRow: func(i int, _ bool) matrix.Node {
							lines := make([]matrix.Node, rs[i].lines)
							for k := range lines {
								lines[k] = matrix.Text(fmt.Sprintf("%s.%d", rs[i].id, k))
							}
							return matrix.Col(matrix.HostProps{}, lines...)
						},
					}),
				)
			}, 30, 11)
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()

			// Delete first 5 rows while scrolled to 0.
			kept := slices.Clone(rows[5:])
			frame.run(h, func() { setRows(kept) })
			h.Flush()
			before := h.ScreenText()
			if !strings.Contains(before, "r5.0") {
				t.Fatalf("expected r5.0 at top after deleting first 5 rows:\n%s", before)
			}

			// A single wheel-down must scroll down immediately instead of staying stuck at r5.0.
			h.WheelDown(2, 2)
			after := h.ScreenText()
			if after == before || strings.Contains(after, "r5.0") {
				t.Fatalf("single WheelDown stayed stuck at row 0:\nbefore:\n%s\nafter:\n%s", before, after)
			}
		})
	}
}
