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

type measuredListHandle struct {
	h        *matrixtest.Harness
	selected *int
	setCount func(int)
}

// mountMeasuredList mounts an auto-measured (VariableHeight) VirtualList whose rows are 3
// lines tall while the height estimate is 1, i.e. every row changes height when measured.
func mountMeasuredList(t *testing.T, count, viewH int) measuredListHandle {
	t.Helper()
	selected := 0
	var setCount func(int)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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

func screenRowOf(h *matrixtest.Harness, needle string) int {
	for y, ln := range strings.Split(h.ScreenText(), "\n") {
		if strings.Contains(ln, needle+" ") || strings.HasSuffix(strings.TrimRight(ln, " "), needle) {
			return y
		}
	}
	return -1
}

// rowFullyVisible reports whether all three lines of row i are on screen.
func rowFullyVisible(h *matrixtest.Harness, i int) bool {
	return screenRowOf(h, fmt.Sprintf("msg %d", i)) >= 0 &&
		screenRowOf(h, fmt.Sprintf("body %d", i)) >= 0 &&
		screenRowOf(h, fmt.Sprintf("end %d", i)) >= 0
}

// End must show the last row even though rows grow when measured after the scroll.
func TestVirtualListMeasuredEndRevealsLastRow(t *testing.T) {
	m := mountMeasuredList(t, 40, 10)
	defer m.h.Close()
	m.h.Press(term.KeyEnd)
	if *m.selected != 39 {
		t.Fatalf("selected=%d want 39", *m.selected)
	}
	if !rowFullyVisible(m.h, 39) {
		t.Fatalf("End did not reveal the last row:\n%s", m.h.ScreenText())
	}
}

// Stepping Down past the viewport keeps the selected (freshly measured) row fully visible.
func TestVirtualListMeasuredDownKeepsSelectionVisible(t *testing.T) {
	m := mountMeasuredList(t, 40, 10)
	defer m.h.Close()
	for i := 1; i <= 8; i++ {
		m.h.Press(term.KeyDown)
		if !rowFullyVisible(m.h, i) {
			t.Fatalf("after Down #%d the selected row is not fully visible:\n%s", i, m.h.ScreenText())
		}
	}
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

// Two wheel notches delivered in one input burst must scroll exactly as far as two separately
// rendered notches.
func TestVirtualListWheelBurstAccumulates(t *testing.T) {
	sep := mountMeasuredList(t, 200, 12)
	defer sep.h.Close()
	sep.h.WheelDown(2, 2)
	one := sep.h.ScreenText()
	sep.h.WheelDown(2, 2)
	two := sep.h.ScreenText()
	if two == one {
		t.Fatalf("test setup: the second notch did not scroll:\n%s", one)
	}

	burst := mountMeasuredList(t, 200, 12)
	defer burst.h.Close()
	burst.h.Engine().InjectEvent(term.MouseEvent{X: 2, Y: 2, Action: term.MouseWheelDown})
	burst.h.Engine().InjectEvent(term.MouseEvent{X: 2, Y: 2, Action: term.MouseWheelDown})
	burst.h.Flush()
	if got := burst.h.ScreenText(); got != two {
		t.Fatalf("two notches in one burst:\n%s\nwant (two separate notches):\n%s", got, two)
	}
}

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

func (o *oneFrame) run(h *matrixtest.Harness, change func()) {
	o.apply = change
	h.Engine().InjectEvent(term.KeyEvent{Key: term.KeyF5})
	h.Step(0)
}

type keyedListHandle struct {
	h       *matrixtest.Harness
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
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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

// Inserting rows above the viewport keeps every row on screen where it was, at its measured
// height, in the very first frame after the insert, and keeps it there afterwards.
func TestVirtualListKeepsMeasuredHeightsWhenRowsAreInsertedAbove(t *testing.T) {
	rows := keyedRowsFrom(0, 60)
	m := mountKeyedList(t, rows, 12)
	defer m.h.Close()
	for i := 0; i < 13; i++ {
		m.h.WheelDown(2, 3) // 39 cells: 3 lines into r15, a 4-line row
	}
	before := m.h.ScreenText()
	if screenRowOf(m.h, "r15.3") != 1 {
		t.Fatalf("test setup: want the viewport to start on the last line of r15:\n%s", before)
	}

	inserted := append([]keyedRow{{"n1", 2}, {"n2", 4}, {"n3", 1}, {"n4", 3}, {"n5", 2}}, rows...)
	first := m.changeRowsOneFrame(t, inserted)
	want := strings.Replace(before, "count 60", "count 65", 1)
	if first != want {
		t.Fatalf("first frame after inserting 5 rows above the viewport:\n%s\nwant the same rows at the same lines:\n%s", first, want)
	}
	m.h.Flush()
	if got := m.h.ScreenText(); got != want {
		t.Fatalf("after the insert settled:\n%s\nwant:\n%s", got, want)
	}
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

func assertKeyedScreen(t *testing.T, what string, h *matrixtest.Harness, want []string) {
	t.Helper()
	if got := screenLines(h); !slices.Equal(got, want) {
		t.Fatalf("%s:\n%s\nwant:\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Removing rows above the viewport (here three separate ones, so rows between them move by
// different amounts) keeps the rows on screen where they were.
func TestVirtualListKeepsViewportWhenRowsAreRemovedAbove(t *testing.T) {
	m, rows := mountScrolledKeyedList(t)
	defer m.h.Close()
	var kept []keyedRow
	for _, r := range rows {
		if r.id != "r2" && r.id != "r7" && r.id != "r11" {
			kept = append(kept, r)
		}
	}
	m.changeRowsOneFrame(t, kept)
	want := keyedScreen(kept, "r15", 3, 12)
	assertKeyedScreen(t, "first frame after removing r2, r7 and r11", m.h, want)
	m.h.Flush()
	assertKeyedScreen(t, "after the removal settled", m.h, want)
}

// When the row at the top of the viewport is removed, the rows below it stay where they were.
func TestVirtualListKeepsRowsBelowInPlaceWhenTheTopRowIsRemoved(t *testing.T) {
	m, rows := mountScrolledKeyedList(t)
	defer m.h.Close()
	kept := append(append([]keyedRow{}, rows[:15]...), rows[16:]...) // without r15
	m.changeRowsOneFrame(t, kept)
	// r16 stays on line 1 below the header; above it is the last line of r14.
	want := keyedScreen(kept, "r14", 2, 12)
	assertKeyedScreen(t, "first frame after removing the top row r15", m.h, want)
	m.h.Flush()
	assertKeyedScreen(t, "after the removal settled", m.h, want)
}

// Moving a row from below the viewport to the top of the list keeps the rows on screen where
// they were, although the item count did not change.
func TestVirtualListKeepsViewportWhenARowMovesFromBelowToAbove(t *testing.T) {
	m, rows := mountScrolledKeyedList(t)
	defer m.h.Close()
	moved := append([]keyedRow{rows[40]}, rows[:40]...)
	moved = append(moved, rows[41:]...)
	m.changeRowsOneFrame(t, moved)
	want := keyedScreen(moved, "r15", 3, 12)
	assertKeyedScreen(t, "first frame after moving r40 to the top", m.h, want)
	m.h.Flush()
	assertKeyedScreen(t, "after the move settled", m.h, want)
}

// A list scrolled to its very start keeps its top row in place too: rows inserted before it go
// above the viewport.
func TestVirtualListKeepsTopRowWhenRowsAreInsertedAtTheStart(t *testing.T) {
	rows := keyedRowsFrom(0, 30)
	m := mountKeyedList(t, rows, 12)
	defer m.h.Close()
	inserted := append([]keyedRow{{"n1", 2}, {"n2", 1}}, rows...)
	m.changeRowsOneFrame(t, inserted)
	assertKeyedScreen(t, "first frame after inserting 2 rows at index 0", m.h, keyedScreen(inserted, "r0", 0, 12))
}

// Once more rows have been shown than the list remembers heights for, it forgets the oldest and
// still keeps the viewport in place when rows are inserted above, and shows the forgotten rows
// at their own heights when it returns to them.
func TestVirtualListKeepsViewportAfterForgettingOldHeights(t *testing.T) {
	const viewH = 100
	rows := make([]keyedRow, 6000)
	for i := range rows {
		rows[i] = keyedRow{id: fmt.Sprintf("r%d", i), lines: 1 + i%2}
	}
	var setRows func([]keyedRow)
	frame := &oneFrame{}
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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
				Style:          style.Style{Height: style.Cells(viewH)},
				RenderRow: func(i int, _ bool) matrix.Node {
					lines := make([]matrix.Node, rs[i].lines)
					for k := range lines {
						lines[k] = matrix.Text(fmt.Sprintf("%s.%d", rs[i].id, k))
					}
					return matrix.Col(matrix.HostProps{}, lines...)
				},
			}),
		)
	}, 30, viewH+1)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	for i := 0; i < 200 && !h.Contains("r4500.0"); i++ { // shows about 4600 rows: over the bound
		h.Press(term.KeyPageDown)
	}
	if !h.Contains("r4500.0") {
		t.Fatalf("test setup: row 4500 not reached:\n%s", h.ScreenText())
	}
	h.WheelDown(2, 3) // ends the pending keyboard reveal
	before := screenLines(h)

	inserted := append([]keyedRow{{"n1", 2}, {"n2", 1}, {"n3", 2}}, rows...)
	frame.run(h, func() { setRows(inserted) })
	want := slices.Clone(before)
	want[0] = "count 6003"
	assertKeyedScreen(t, "first frame after inserting 3 rows above", h, want)

	h.Press(term.KeyHome)
	assertKeyedScreen(t, "back at the start", h, keyedScreen(inserted, "n1", 0, viewH))
}

// A row the keyboard asked to keep in view stays the one kept in view when rows are inserted
// above it: the viewport does not jump to whatever item is now at its old index.
func TestVirtualListPendingRevealFollowsItsItem(t *testing.T) {
	rows := keyedRowsFrom(0, 60)
	var setRows func([]keyedRow)
	frame := &oneFrame{}
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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

// A row that moves away from the top of the viewport on its own (here two places down) leaves
// the rows that did not move where they were.
func TestVirtualListKeepsUnmovedRowsInPlaceWhenTheTopRowMovesAlone(t *testing.T) {
	m, rows := mountScrolledKeyedList(t)
	defer m.h.Close()
	moved := append([]keyedRow{}, rows[:15]...)
	moved = append(moved, rows[16], rows[17], rows[15])
	moved = append(moved, rows[18:]...)
	m.changeRowsOneFrame(t, moved)
	// r18 stays 4 lines below the header, so the viewport now starts on r15's first line.
	want := keyedScreen(moved, "r15", 0, 12)
	assertKeyedScreen(t, "first frame after moving r15 below r17", m.h, want)
	m.h.Flush()
	assertKeyedScreen(t, "after the move settled", m.h, want)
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
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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

// A key that comes back after its item was removed names a new item: the row is laid out at the
// new item's own height, not the one remembered for the removed item.
func TestVirtualListReusedKeyGetsTheNewItemsHeight(t *testing.T) {
	m, rows := mountScrolledKeyedList(t)
	defer m.h.Close()
	// r17 (2 lines, on screen) is removed, then a 4-line item comes back under its key.
	without := append(append([]keyedRow{}, rows[:17]...), rows[18:]...)
	m.changeRowsOneFrame(t, without)
	m.h.Flush()
	assertKeyedScreen(t, "after removing r17", m.h, keyedScreen(without, "r15", 3, 12))
	reused := append(append([]keyedRow{}, without[:17]...), append([]keyedRow{{"r17", 4}}, without[17:]...)...)
	m.changeRowsOneFrame(t, reused)
	want := keyedScreen(reused, "r15", 3, 12)
	assertKeyedScreen(t, "first frame after r17 came back with 4 lines", m.h, want)
	m.h.Flush()
	assertKeyedScreen(t, "after the change settled", m.h, want)
	// The new height is the one remembered now: rows inserted above keep it in place.
	inserted := append([]keyedRow{{"n1", 3}}, reused...)
	m.changeRowsOneFrame(t, inserted)
	assertKeyedScreen(t, "first frame after inserting above", m.h, keyedScreen(inserted, "r15", 3, 12))
}

// Row nodes of a keyed list follow their items, so state inside a row stays with its item when
// rows are inserted above it.
func TestVirtualListRowStateFollowsItsItem(t *testing.T) {
	rows := keyedRowsFrom(0, 30)
	mounts := 0
	rowView := func(c *matrix.Ctx, id string) matrix.Node {
		mount := matrix.UseRef(c, 0)
		if mount.Current == 0 {
			mounts++
			mount.Current = mounts
		}
		return matrix.Text(fmt.Sprintf("%s mount %d", id, mount.Current))
	}
	var setRows func([]keyedRow)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		rs, set := matrix.UseState(c, rows)
		setRows = set
		return ui.VirtualList(ui.VirtualListProps{
			ItemCount: len(rs),
			ItemKey:   func(i int) string { return rs[i].id },
			Selected:  -1,
			Style:     style.Style{Height: style.Cells(8)},
			RenderRow: func(i int, _ bool) matrix.Node { return matrix.FC(rowView, rs[i].id) },
		})
	}, 30, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	before := h.ScreenText()
	setRows(append([]keyedRow{{"n1", 1}, {"n2", 1}}, rows...))
	h.Flush()
	if got := h.ScreenText(); got != before {
		t.Fatalf("after inserting two rows above:\n%s\nwant every row with the state it had:\n%s", got, before)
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
			h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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
			h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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

// A time-sliced transition updating a keyed VariableHeight VirtualList that yields and is
// preempted by urgent input must leave remembered heights and scroll anchoring uncorrupted.
func TestVirtualListTransitionPreemptionPreservesHeightsAndAnchor(t *testing.T) {
	rows := keyedRowsFrom(0, 60)
	heavyChild := func(c *matrix.Ctx, label string) matrix.Node {
		return matrix.Text(label)
	}
	var setRows func([]keyedRow)
	var startTrans func(func())
	h, err := matrixtest.NewWithOptions(func(c *matrix.Ctx) matrix.Node {
		rs, set := matrix.UseState(c, rows)
		setRows = set
		banner, setBanner := matrix.UseState(c, "banner-0")
		_, st := matrix.UseTransition(c)
		startTrans = st
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyF6 {
				setBanner("banner-1")
			}
		})
		siblings := make([]matrix.Node, 80)
		for i := range siblings {
			siblings[i] = matrix.FC(heavyChild, fmt.Sprintf("%s-%d", banner, i))
		}
		children := make([]matrix.Node, 0, len(siblings)+3)
		children = append(children,
			matrix.Text(fmt.Sprintf("%s count %d", banner, len(rs)), style.Style{Height: style.Cells(1), NoShrink: true}),
			ui.VirtualList(ui.VirtualListProps{
				ItemCount:      len(rs),
				ItemKey:        func(i int) string { return rs[i].id },
				VariableHeight: true,
				Selected:       -1,
				Style:          style.Style{Height: style.Cells(12), NoShrink: true},
				RenderRow: func(i int, _ bool) matrix.Node {
					lines := make([]matrix.Node, rs[i].lines)
					for k := range lines {
						lines[k] = matrix.Text(fmt.Sprintf("%s.%d", rs[i].id, k))
					}
					return matrix.Col(matrix.HostProps{}, lines...)
				},
			}),
		)
		children = append(children, siblings...)
		return matrix.Col(matrix.HostProps{}, children...)
	}, 30, 14, matrix.WithTimeSlice(time.Nanosecond))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	for i := 0; i < 13; i++ {
		h.WheelDown(2, 3)
	}
	if !strings.Contains(h.ScreenText(), "r15.3") {
		t.Fatalf("setup failed: expected r15.3 at top:\n%s", h.ScreenText())
	}

	inserted := append([]keyedRow{{"n1", 2}, {"n2", 4}, {"n3", 1}, {"n4", 3}, {"n5", 2}}, rows...)
	startTrans(func() { setRows(inserted) })
	// Step once with 1ns budget so transition starts (or renders VirtualList) and yields before completing.
	h.Step(0)
	// Preempt with urgent key + wheel event.
	h.Engine().InjectEvent(term.KeyEvent{Key: term.KeyF6})
	h.Step(0)
	if !strings.Contains(h.ScreenText(), "banner-1") {
		t.Fatalf("expected urgent banner-1 update to commit immediately:\n%s", h.ScreenText())
	}

	// Finish the transition and verify final screen matches keyedScreen with exact anchoring.
	h.Flush()
	got := screenLines(h)[:13]
	want := keyedScreen(inserted, "r15", 3, 12)
	want[0] = "banner-1 " + want[0]
	if !slices.Equal(got, want) {
		t.Fatalf("after preempted transition settled:\ngot:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
