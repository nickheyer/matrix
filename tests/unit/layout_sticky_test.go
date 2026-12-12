package matrix_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestStickyTopScrollsNormallyUntilItReachesItsOffset(t *testing.T) {
	for _, tc := range []struct {
		top     int
		scrolls []int
		want    []int
	}{
		{0, []int{0, 2, 3, 6, 10, 0}, []int{3, 1, 0, 0, 0, 3}},
		{2, []int{0, 1, 2, 6, 0}, []int{3, 2, 2, 2, 3}},
	} {
		header := &ui.Ref[*ui.HostNode]{}
		sticky := ui.Style{Position: ui.PositionSticky, Top: ui.Int(tc.top)}
		h := utils.Render(t, stickyList(0, sticky, header), utils.WithSize(20, 5))
		var got []int
		for _, y := range tc.scrolls {
			h.ReRender(stickyList(y, sticky, header))
			got = append(got, header.Current.Rect().Y)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("Top %d: header (fourth row) at ScrollY %v is at rows %v, want %v", tc.top, tc.scrolls, got, tc.want)
		}
	}
}

func TestStickyHeaderIsDrawnOverTheRowsScrolledBehindIt(t *testing.T) {
	h := utils.Render(t, stickyList(6, ui.Style{Position: ui.PositionSticky, Top: ui.Int(0)}, &ui.Ref[*ui.HostNode]{}), utils.WithSize(20, 5))
	if got, want := stickyLines(h), []string{"HEADER", "r3", "r4", "r5", "r6"}; !slices.Equal(got, want) {
		t.Fatalf("screen at ScrollY 6 = %q, want %q", got, want)
	}
}

func TestStickyElementStaysPinnedWhenItsContentChanges(t *testing.T) {
	var setTitle func(string)
	header := &ui.Ref[*ui.HostNode]{}
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		title, set := ui.UseState(c, "HEADER")
		setTitle = set
		return ui.Col(ui.Props{ScrollY: 6, Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(5), Overflow: ui.OverflowScroll}},
			ui.Text("a0"), ui.Text("a1"), ui.Text("a2"),
			ui.TextProps(title, ui.Props{Ref: header, Style: ui.Style{Position: ui.PositionSticky, Top: ui.Int(0)}}),
			stickyRows(20),
		)
	})
	h := utils.Render(t, app(), utils.WithSize(20, 5))
	setTitle("TITLE")
	h.Flush()
	if got := header.Current.Rect().Y; got != 0 {
		t.Fatalf("header moved to row %d after its text changed, want it still pinned at 0", got)
	}
	if got := stickyLines(h)[0]; got != "TITLE" {
		t.Fatalf("top row = %q, want the new header text", got)
	}
}

func TestStickyElementIsPushedOutByTheEndOfItsContainingBlock(t *testing.T) {
	first, second := &ui.Ref[*ui.HostNode]{}, &ui.Ref[*ui.HostNode]{}
	sections := func(y int) ui.Node {
		return ui.Col(ui.Props{ScrollY: y, Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(5), Overflow: ui.OverflowScroll}},
			stickySection("A", first), stickySection("B", second), stickySection("C", &ui.Ref[*ui.HostNode]{}))
	}
	h := utils.Render(t, sections(0), utils.WithSize(20, 5))
	for _, tc := range []struct {
		scroll        int
		first, second int
	}{
		{0, 0, 5},
		{3, 0, 2},
		{4, 0, 1},
		{5, -1, 0},
		{8, -4, 0},
	} {
		h.ReRender(sections(tc.scroll))
		if got, want := [2]int{first.Current.Rect().Y, second.Current.Rect().Y}, [2]int{tc.first, tc.second}; got != want {
			t.Errorf("ScrollY %d: headers of two 5-row sections at rows %v, want %v", tc.scroll, got, want)
		}
	}
}

func TestStickyBottomPinsAnElementBelowTheViewportToTheBottomEdge(t *testing.T) {
	for _, tc := range []struct {
		bottom  int
		scrolls []int
		want    []int
	}{
		{0, []int{0, 3, 6, 8}, []int{4, 4, 4, 2}},
		{1, []int{0, 7, 8}, []int{3, 3, 2}},
	} {
		footer := &ui.Ref[*ui.HostNode]{}
		list := func(y int) ui.Node {
			return ui.Col(ui.Props{ScrollY: y, Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(5), Overflow: ui.OverflowScroll}},
				stickyRows(10),
				ui.TextProps("FOOTER", ui.Props{Ref: footer, Style: ui.Style{Position: ui.PositionSticky, Bottom: ui.Int(tc.bottom)}}),
				stickyRows(10),
			)
		}
		h := utils.Render(t, list(0), utils.WithSize(20, 5))
		var got []int
		for _, y := range tc.scrolls {
			h.ReRender(list(y))
			got = append(got, footer.Current.Rect().Y)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("Bottom %d: footer (eleventh row) at ScrollY %v is at rows %v, want %v", tc.bottom, tc.scrolls, got, tc.want)
		}
	}
}

func TestStickyBottomDoesNotLeaveItsContainingBlock(t *testing.T) {
	footer := &ui.Ref[*ui.HostNode]{}
	utils.Render(t, ui.Col(ui.Props{Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(5), Overflow: ui.OverflowScroll}},
		stickyRows(8),
		ui.Col(ui.Props{}, ui.Text("s0"), ui.Text("s1"), ui.Text("s2"),
			ui.TextProps("FOOTER", ui.Props{Ref: footer, Style: ui.Style{Position: ui.PositionSticky, Bottom: ui.Int(0)}})),
	), utils.WithSize(20, 5))
	if got := footer.Current.Rect().Y; got != 8 {
		t.Fatalf("footer of a section starting at row 8 is at row %d, want 8 (the top of its section)", got)
	}
}

func TestStickyTopAndBottomTogether(t *testing.T) {
	item := &ui.Ref[*ui.HostNode]{}
	both := ui.Style{Position: ui.PositionSticky, Top: ui.Int(0), Bottom: ui.Int(0)}
	list := func(y int) ui.Node {
		return ui.Col(ui.Props{ScrollY: y, Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(5), Overflow: ui.OverflowScroll}},
			stickyRows(10), ui.TextProps("PINNED", ui.Props{Ref: item, Style: both}), stickyRows(10))
	}
	h := utils.Render(t, list(0), utils.WithSize(20, 5))
	var got []int
	for _, y := range []int{0, 8, 13} {
		h.ReRender(list(y))
		got = append(got, item.Current.Rect().Y)
	}
	if want := []int{4, 2, 0}; !slices.Equal(got, want) {
		t.Fatalf("eleventh row with Top 0 and Bottom 0 at ScrollY [0 8 13] is at rows %v, want %v", got, want)
	}
}

func TestStickyLeftAndRightPinHorizontally(t *testing.T) {
	left, right := &ui.Ref[*ui.HostNode]{}, &ui.Ref[*ui.HostNode]{}
	row := func(x int) ui.Node {
		return ui.Row(ui.Props{ScrollX: x, Style: ui.Style{Width: ui.Cells(10), Height: ui.Cells(1), Overflow: ui.OverflowScroll}},
			ui.Text("aaaa"), ui.Text("bbbb"),
			ui.TextProps("L", ui.Props{Ref: left, Style: ui.Style{Position: ui.PositionSticky, Left: ui.Int(0)}}),
			ui.Text("cccc"), ui.Text("dddd"),
			ui.TextProps("R", ui.Props{Ref: right, Style: ui.Style{Position: ui.PositionSticky, Right: ui.Int(0)}}),
			ui.Text("eeeeeeeeee"),
		)
	}
	h := utils.Render(t, row(0), utils.WithSize(10, 1))
	for _, tc := range []struct{ scroll, left, right int }{
		{0, 8, 9},
		{5, 3, 9},
		{8, 0, 9},
		{12, 0, 5},
	} {
		h.ReRender(row(tc.scroll))
		if got, want := [2]int{left.Current.Rect().X, right.Current.Rect().X}, [2]int{tc.left, tc.right}; got != want {
			t.Errorf("ScrollX %d: Left 0 and Right 0 items at columns %v, want %v", tc.scroll, got, want)
		}
	}
	if got := h.PlainText(); got != "LddddReeee" {
		t.Errorf("screen at ScrollX 12 = %q, want the pinned L over the scrolled-out text", got)
	}
}

func TestStickyInANestedScrollContainerSticksToTheInnerViewport(t *testing.T) {
	inner, header := &ui.Ref[*ui.HostNode]{}, &ui.Ref[*ui.HostNode]{}
	nested := func(outerY int) ui.Node {
		return ui.Col(ui.Props{ScrollY: outerY, Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(10), Overflow: ui.OverflowScroll}},
			ui.Text("top0"), ui.Text("top1"),
			ui.Col(ui.Props{Ref: inner, ScrollY: 6, Style: ui.Style{Height: ui.Cells(5), NoShrink: true, Overflow: ui.OverflowScroll}},
				ui.Text("i0"), ui.Text("i1"), ui.Text("i2"),
				ui.TextProps("INNER", ui.Props{Ref: header, Style: ui.Style{Position: ui.PositionSticky, Top: ui.Int(0)}}),
				stickyRows(10),
			),
			stickyRows(20),
		)
	}
	h := utils.Render(t, nested(0), utils.WithSize(20, 10))
	for _, tc := range []struct{ outer, inner, header int }{
		{0, 2, 2},
		{1, 1, 1},
		{4, -2, -2},
	} {
		h.ReRender(nested(tc.outer))
		if got, want := [2]int{inner.Current.Rect().Y, header.Current.Rect().Y}, [2]int{tc.inner, tc.header}; got != want {
			t.Errorf("outer ScrollY %d: inner scroller and its sticky header at rows %v, want %v", tc.outer, got, want)
		}
	}
	if got := header.Current.ClipRect(); !got.Empty() {
		t.Errorf("header pinned above the outer viewport has ClipRect %+v, want empty", got)
	}
}

func TestStickyWithoutAScrollContainerStaysInFlow(t *testing.T) {
	header := &ui.Ref[*ui.HostNode]{}
	utils.Render(t, ui.Col(ui.Props{Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(5)}},
		stickyRows(3),
		ui.TextProps("HEADER", ui.Props{Ref: header, Style: ui.Style{Position: ui.PositionSticky, Top: ui.Int(0)}}),
		stickyRows(20),
	), utils.WithSize(20, 5))
	if got := header.Current.Rect(); got != (ui.Rect{Y: 3, W: 20, H: 1}) {
		t.Fatalf("sticky header with no scroll container = %+v, want its flow position on row 3", got)
	}
}

func TestStickyReturnsToFlowWhenItsContainerStopsClipping(t *testing.T) {
	header := &ui.Ref[*ui.HostNode]{}
	sticky := ui.Style{Position: ui.PositionSticky, Top: ui.Int(0)}
	h := utils.Render(t, stickyList(6, sticky, header), utils.WithSize(20, 5))
	h.ReRender(ui.Col(ui.Props{ScrollY: 6, Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(5)}},
		ui.Text("a0"), ui.Text("a1"), ui.Text("a2"), ui.TextProps("HEADER", ui.Props{Ref: header, Style: sticky}), stickyRows(20)))
	if got := header.Current.Rect().Y; got != -3 {
		t.Fatalf("after the container became Overflow visible the header is at row %d, want its offset flow position -3", got)
	}
}

func TestStickyPinsInAnOverflowHiddenContainerToo(t *testing.T) {
	header := &ui.Ref[*ui.HostNode]{}
	utils.Render(t, ui.Col(ui.Props{ScrollY: 6, Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(5), Overflow: ui.OverflowHidden}},
		ui.Col(ui.Props{Style: ui.Style{NoShrink: true}},
			ui.Text("a0"), ui.Text("a1"), ui.Text("a2"),
			ui.TextProps("HEADER", ui.Props{Ref: header, Style: ui.Style{Position: ui.PositionSticky, Top: ui.Int(0)}}),
			stickyRows(20),
		),
	), utils.WithSize(20, 5))
	if got := header.Current.Rect().Y; got != 0 {
		t.Fatalf("header in an Overflow hidden container scrolled by 6 is at row %d, want 0", got)
	}
}

func TestStickyPinsInsideTheScrollportBorderAndPadding(t *testing.T) {
	header := &ui.Ref[*ui.HostNode]{}
	h := utils.Render(t, ui.Col(ui.Props{ScrollY: 6, Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(8), Overflow: ui.OverflowScroll, Border: ui.BorderSingle, Padding: ui.PadXY(1, 1)}},
		ui.Text("a0"), ui.Text("a1"), ui.Text("a2"),
		ui.TextProps("HEADER", ui.Props{Ref: header, Style: ui.Style{Position: ui.PositionSticky, Top: ui.Int(0)}}),
		stickyRows(20),
	), utils.WithSize(20, 8))
	if got := header.Current.Rect(); got != (ui.Rect{X: 2, Y: 2, W: 16, H: 1}) {
		t.Fatalf("header = %+v, want the top of the content box inside the border and padding", got)
	}
	if got := stickyLines(h)[2]; got != "│ HEADER           │" {
		t.Fatalf("third screen row = %q, want the header inside the border", got)
	}
}

func TestStickySubtreeMovesWithTheStickyElement(t *testing.T) {
	bar, title := &ui.Ref[*ui.HostNode]{}, &ui.Ref[*ui.HostNode]{}
	utils.Render(t, ui.Col(ui.Props{ScrollY: 6, Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(5), Overflow: ui.OverflowScroll}},
		stickyRows(3),
		ui.Row(ui.Props{Ref: bar, Style: ui.Style{Position: ui.PositionSticky, Top: ui.Int(0), Padding: ui.PadXY(1, 0)}},
			ui.TextProps("title", ui.Props{Ref: title})),
		stickyRows(20),
	), utils.WithSize(20, 5))
	if got := bar.Current.Rect(); got != (ui.Rect{W: 20, H: 1}) {
		t.Errorf("sticky bar = %+v, want pinned at the top", got)
	}
	if got := bar.Current.ContentRect(); got != (ui.Rect{X: 1, W: 18, H: 1}) {
		t.Errorf("sticky bar ContentRect = %+v, want it moved with the bar", got)
	}
	if got := title.Current.Rect(); got != (ui.Rect{X: 1, W: 5, H: 1}) {
		t.Errorf("title inside the sticky bar = %+v, want it moved with the bar", got)
	}
	if got := title.Current.ClipRect(); got != (ui.Rect{X: 1, W: 5, H: 1}) {
		t.Errorf("title ClipRect = %+v, want its whole moved rect", got)
	}
}

func TestStickyOnLayoutReportsThePinnedPosition(t *testing.T) {
	var last ui.Rect
	sticky := ui.Style{Position: ui.PositionSticky, Top: ui.Int(0)}
	list := func(y int) ui.Node {
		return ui.Col(ui.Props{ScrollY: y, Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(5), Overflow: ui.OverflowScroll}},
			stickyRows(3), ui.TextProps("HEADER", ui.Props{Style: sticky, OnLayout: func(r ui.Rect) { last = r }}), stickyRows(20))
	}
	h := utils.Render(t, list(0), utils.WithSize(20, 5))
	for _, tc := range []struct {
		scroll int
		want   ui.Rect
	}{
		{6, ui.Rect{W: 20, H: 1}},
		{1, ui.Rect{Y: 2, W: 20, H: 1}},
		{9, ui.Rect{W: 20, H: 1}},
	} {
		h.ReRender(list(tc.scroll))
		if last != tc.want {
			t.Errorf("ScrollY %d: OnLayout last reported %+v, want %+v", tc.scroll, last, tc.want)
		}
	}
}

func TestStickyBottomRightNodeAfterATallSiblingSitsOnTheLastRow(t *testing.T) {
	ref := &ui.Ref[*ui.HostNode]{}
	reports := 0
	utils.Render(t, ui.Col(ui.Props{Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(6), Overflow: ui.OverflowScroll}},
		ui.Box(ui.Props{Style: ui.Style{Overflow: ui.OverflowHidden, Height: ui.Cells(12), Width: ui.Cells(30)}}, ui.Box(ui.Props{Style: ui.Style{Height: ui.Cells(2)}})),
		ui.TextProps("BR", ui.Props{Ref: ref, OnLayout: func(ui.Rect) { reports++ }, Style: ui.Style{
			Position: ui.PositionSticky, Bottom: ui.Int(0), Right: ui.Int(0), Width: ui.Cells(6), Height: ui.Cells(1), ZIndex: 2,
		}}),
	), utils.WithSize(20, 6))
	if got := ref.Current.Rect(); got != (ui.Rect{Y: 5, W: 6, H: 1}) || reports == 0 {
		t.Fatalf("sticky Bottom 0 Right 0 item below a 12-row sibling = %+v (OnLayout calls %d), want pinned on row 5 at its flow column 0", got, reports)
	}
}

// stickyList is a 20x5 scroll container scrolled to y holding three rows, a HEADER text with the
// given style and twenty more rows.
func stickyList(y int, header ui.Style, ref *ui.Ref[*ui.HostNode]) ui.Node {
	return ui.Col(ui.Props{ScrollY: y, Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(5), Overflow: ui.OverflowScroll}},
		ui.Text("a0"), ui.Text("a1"), ui.Text("a2"),
		ui.TextProps("HEADER", ui.Props{Ref: ref, Style: header}),
		stickyRows(20),
	)
}

func stickyRows(n int) ui.Node {
	rows := make([]ui.Node, n)
	for i := range rows {
		rows[i] = ui.Text(fmt.Sprintf("r%d", i))
	}
	return ui.Fragment(rows...)
}

// stickySection is a 5-row column whose first row is a sticky Top 0 header.
func stickySection(name string, header *ui.Ref[*ui.HostNode]) ui.Node {
	return ui.Col(ui.Props{},
		ui.TextProps(name, ui.Props{Ref: header, Style: ui.Style{Position: ui.PositionSticky, Top: ui.Int(0)}}),
		ui.Text(name+"0"), ui.Text(name+"1"), ui.Text(name+"2"), ui.Text(name+"3"))
}

func stickyLines(h *utils.Harness) []string {
	lines := strings.Split(h.PlainText(), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	return lines
}
