package matrix_test

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestFlexGrowDistributesFreeSpaceByFactor(t *testing.T) {
	for _, tc := range []struct {
		name  string
		items []ui.Style
		want  []int
	}{
		{"a factor below one takes only that share", []ui.Style{{FlexGrow: 0.5}}, []int{50}},
		{"factors summing below one take only their sum", []ui.Style{{FlexGrow: 0.25}, {FlexGrow: 0.25}}, []int{25, 25}},
		{"factors split the space proportionally", []ui.Style{{FlexGrow: 1}, {FlexGrow: 2}, {FlexGrow: 1}}, []int{25, 50, 25}},
		{"rounding leftovers go to the first items", []ui.Style{{FlexGrow: 1}, {FlexGrow: 1}, {FlexGrow: 1}}, []int{34, 33, 33}},
		{"a growing item takes what a fixed sibling leaves", []ui.Style{{FlexGrow: 1}, {Width: ui.Cells(40)}}, []int{60, 40}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refs := newFlexRefs(len(tc.items))
			utils.Render(t, flexRow(100, flexBoxes(refs, tc.items)...), utils.WithSize(100, 3))
			if got := flexWidths(refs); !slices.Equal(got, tc.want) {
				t.Fatalf("widths in a 100-cell row = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestFlexShrinkRemovesOverflowInProportionToShrinkTimesBasis(t *testing.T) {
	for _, tc := range []struct {
		name  string
		items []ui.Style
		want  []int
	}{
		{"equal factors shrink larger items more", []ui.Style{{Width: ui.Cells(20)}, {Width: ui.Cells(10)}}, []int{13, 7}},
		{"a doubled factor doubles the share", []ui.Style{{Width: ui.Cells(20)}, {Width: ui.Cells(10), FlexShrink: 2}}, []int{15, 5}},
		{"NoShrink leaves the whole overflow to siblings", []ui.Style{{Width: ui.Cells(20)}, {Width: ui.Cells(10), NoShrink: true}}, []int{10, 10}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refs := newFlexRefs(len(tc.items))
			utils.Render(t, flexRow(20, flexBoxes(refs, tc.items)...), utils.WithSize(20, 3))
			if got := flexWidths(refs); !slices.Equal(got, tc.want) {
				t.Fatalf("widths in a 20-cell row = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestFlexShrinkInAColumnSparesNoShrinkItems(t *testing.T) {
	refs := newFlexRefs(3)
	utils.Render(t, flexColumnReverseShrink(refs), utils.WithSize(30, 10))
	if got, want := flexHeights(refs), []int{1, 8, 1}; !slices.Equal(got, want) {
		t.Fatalf("heights of [8 cells shrink 2, 8 cells NoShrink, two text lines] in 10 rows = %v, want %v", got, want)
	}
}

func TestColumnReverseStacksItemsUpFromTheBottom(t *testing.T) {
	refs := newFlexRefs(3)
	utils.Render(t, flexColumnReverseShrink(refs), utils.WithSize(30, 10))
	want := []ui.Rect{{X: 20, Y: 9, W: 10, H: 1}, {X: 20, Y: 1, W: 10, H: 8}, {X: 26, Y: 0, W: 4, H: 1}}
	if got := flexRects(refs); !slices.Equal(got, want) {
		t.Fatalf("column-reverse items with AlignEnd = %v, want %v", got, want)
	}
}

func TestJustifyContentPlacesItemsOnTheMainAxis(t *testing.T) {
	for _, tc := range []struct {
		justify ui.JustifyContent
		want    []int
	}{
		{ui.JustifyStart, []int{0, 4, 8}},
		{ui.JustifyCenter, []int{4, 8, 12}},
		{ui.JustifyEnd, []int{8, 12, 16}},
		{ui.JustifySpaceBetween, []int{0, 8, 16}},
		{ui.JustifySpaceAround, []int{1, 8, 14}},
		{ui.JustifySpaceEvenly, []int{2, 8, 14}},
	} {
		refs := newFlexRefs(3)
		item := ui.Style{Width: ui.Cells(4)}
		row := ui.Row(ui.Props{Style: ui.Style{JustifyContent: tc.justify, Width: ui.Cells(20), Height: ui.Cells(1)}},
			flexBoxes(refs, []ui.Style{item, item, item})...)
		utils.Render(t, row, utils.WithSize(20, 1))
		var got []int
		for _, r := range flexRects(refs) {
			got = append(got, r.X)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("JustifyContent %d: three 4-cell items in 20 cells start at %v, want %v", tc.justify, got, tc.want)
		}
	}
}

func TestRowReverseWrapJustifiesEachLineFromTheEnd(t *testing.T) {
	line := func(first, second int) []ui.Rect {
		return []ui.Rect{{X: first, Y: 0, W: 7, H: 2}, {X: second, Y: 0, W: 7, H: 2}, {X: first, Y: 3, W: 7, H: 2}, {X: second, Y: 3, W: 7, H: 2}}
	}
	for _, tc := range []struct {
		justify ui.JustifyContent
		want    []ui.Rect
	}{
		{ui.JustifyStart, line(13, 5)},
		{ui.JustifyCenter, line(10, 2)},
		{ui.JustifyEnd, line(8, 0)},
		{ui.JustifySpaceBetween, line(13, 0)},
		{ui.JustifySpaceAround, line(11, 1)},
		{ui.JustifySpaceEvenly, line(11, 1)},
	} {
		refs := newFlexRefs(4)
		item := ui.Style{Width: ui.Cells(7), Height: ui.Cells(2), AlignSelf: ui.AlignEnd}
		row := ui.Box(ui.Props{Style: ui.Style{
			FlexDirection:  ui.FlexRowReverse,
			FlexWrap:       ui.Wrap,
			JustifyContent: tc.justify,
			AlignItems:     ui.AlignCenter,
			Gap:            1,
			Width:          ui.Cells(20),
			Height:         ui.Cells(10),
		}}, flexBoxes(refs, []ui.Style{item, item, item, item})...)
		utils.Render(t, row, utils.WithSize(20, 10))
		if got := flexRects(refs); !slices.Equal(got, tc.want) {
			t.Errorf("JustifyContent %d in a wrapping row-reverse: items = %v, want %v", tc.justify, got, tc.want)
		}
	}
}

func TestAlignItemsPlacesItemsOnTheCrossAxis(t *testing.T) {
	for _, tc := range []struct {
		name string
		dir  ui.FlexDirection
		item ui.Style
		want ui.Rect
	}{
		{"row default stretches", ui.FlexRow, ui.Style{}, ui.Rect{W: 2, H: 5}},
		{"row start", ui.FlexRow, ui.Style{AlignSelf: ui.AlignStart}, ui.Rect{W: 2, H: 1}},
		{"row center", ui.FlexRow, ui.Style{AlignSelf: ui.AlignCenter}, ui.Rect{Y: 2, W: 2, H: 1}},
		{"row end", ui.FlexRow, ui.Style{AlignSelf: ui.AlignEnd}, ui.Rect{Y: 4, W: 2, H: 1}},
		{"column default stretches", ui.FlexColumn, ui.Style{}, ui.Rect{W: 10, H: 1}},
		{"column center", ui.FlexColumn, ui.Style{AlignSelf: ui.AlignCenter}, ui.Rect{X: 4, W: 2, H: 1}},
		{"column end", ui.FlexColumn, ui.Style{AlignSelf: ui.AlignEnd}, ui.Rect{X: 8, W: 2, H: 1}},
	} {
		ref := &ui.Ref[*ui.HostNode]{}
		box := ui.Box(ui.Props{Style: ui.Style{FlexDirection: tc.dir, Width: ui.Cells(10), Height: ui.Cells(5)}},
			ui.TextProps("ab", ui.Props{Ref: ref, Style: tc.item}))
		utils.Render(t, box, utils.WithSize(10, 5))
		if got := ref.Current.Rect(); got != tc.want {
			t.Errorf("%s: text rect = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestAlignSelfOverridesTheContainerAlignItems(t *testing.T) {
	refs := newFlexRefs(3)
	row := ui.Row(ui.Props{Style: ui.Style{AlignItems: ui.AlignEnd, Width: ui.Cells(10), Height: ui.Cells(5)}},
		ui.TextProps("a", ui.Props{Ref: refs[0], Style: ui.Style{AlignSelf: ui.AlignStart}}),
		ui.TextProps("b", ui.Props{Ref: refs[1]}),
		ui.TextProps("c", ui.Props{Ref: refs[2], Style: ui.Style{AlignSelf: ui.AlignStretch}}),
	)
	utils.Render(t, row, utils.WithSize(10, 5))
	want := []ui.Rect{{X: 0, Y: 0, W: 1, H: 1}, {X: 1, Y: 4, W: 1, H: 1}, {X: 2, Y: 0, W: 1, H: 5}}
	if got := flexRects(refs); !slices.Equal(got, want) {
		t.Fatalf("[AlignSelf start, inherited end, AlignSelf stretch] = %v, want %v", got, want)
	}
}

func TestFlexWrapStartsANewLineWithTheRightGaps(t *testing.T) {
	cell := func(x, y int) ui.Rect { return ui.Rect{X: x, Y: y, W: 4, H: 1} }
	for _, tc := range []struct {
		name      string
		container ui.Style
		want      []ui.Rect
	}{
		{"Gap separates items and lines", ui.Style{FlexDirection: ui.FlexRow, Gap: 1},
			[]ui.Rect{cell(0, 0), cell(5, 0), cell(0, 2), cell(5, 2), cell(0, 4)}},
		{"ColGap and RowGap set each axis", ui.Style{FlexDirection: ui.FlexRow, ColGap: 2, RowGap: 0},
			[]ui.Rect{cell(0, 0), cell(6, 0), cell(0, 1), cell(6, 1), cell(0, 2)}},
		{"ColGap overrides Gap on its axis only", ui.Style{FlexDirection: ui.FlexRow, Gap: 3, ColGap: 1},
			[]ui.Rect{cell(0, 0), cell(5, 0), cell(0, 4), cell(5, 4), cell(0, 8)}},
		{"a wrapping column starts new columns", ui.Style{FlexDirection: ui.FlexColumn, Height: ui.Cells(3)},
			[]ui.Rect{cell(0, 0), cell(0, 1), cell(0, 2), cell(4, 0), cell(4, 1)}},
	} {
		refs := newFlexRefs(5)
		container := tc.container
		container.FlexWrap = ui.Wrap
		container.Width = ui.Cells(10)
		if container.Height.IsAuto() {
			container.Height = ui.Cells(10)
		}
		item := ui.Style{Width: ui.Cells(4), Height: ui.Cells(1)}
		utils.Render(t, ui.Box(ui.Props{Style: container}, flexBoxes(refs, slices.Repeat([]ui.Style{item}, 5))...), utils.WithSize(10, 10))
		if got := flexRects(refs); !slices.Equal(got, tc.want) {
			t.Errorf("%s: five 4x1 items in a 10-cell wrapping box = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestMarginsOffsetItemsAndReduceTheirStretch(t *testing.T) {
	refs := newFlexRefs(2)
	utils.Render(t, ui.Row(ui.Props{Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(5)}},
		flexBoxes(refs, []ui.Style{{Width: ui.Cells(4), Margin: ui.PadTRBL(1, 3, 0, 2)}, {Width: ui.Cells(4)}})...,
	), utils.WithSize(20, 5))
	want := []ui.Rect{{X: 2, Y: 1, W: 4, H: 4}, {X: 9, Y: 0, W: 4, H: 5}}
	if got := flexRects(refs); !slices.Equal(got, want) {
		t.Fatalf("[item with margins top 1 right 3 left 2, plain item] = %v, want %v", got, want)
	}
}

func TestContentRectIsInsetByBorderAndPadding(t *testing.T) {
	for _, tc := range []struct {
		name  string
		style ui.Style
		want  ui.Rect
	}{
		{"border", ui.Style{Border: ui.BorderSingle}, ui.Rect{X: 1, Y: 1, W: 18, H: 8}},
		{"padding", ui.Style{Padding: ui.PadTRBL(1, 2, 3, 4)}, ui.Rect{X: 4, Y: 1, W: 14, H: 6}},
		{"border and padding", ui.Style{Border: ui.BorderRounded, Padding: ui.PadTRBL(1, 2, 3, 4)}, ui.Rect{X: 5, Y: 2, W: 12, H: 4}},
		{"top and left border sides", ui.Style{Border: ui.BorderSingle, BorderSides: ui.BorderTop | ui.BorderLeft}, ui.Rect{X: 1, Y: 1, W: 19, H: 9}},
		{"symmetric padding", ui.Style{Padding: ui.PadXY(3, 1)}, ui.Rect{X: 3, Y: 1, W: 14, H: 8}},
	} {
		outer, inner := &ui.Ref[*ui.HostNode]{}, &ui.Ref[*ui.HostNode]{}
		style := tc.style
		style.Width, style.Height = ui.Cells(20), ui.Cells(10)
		utils.Render(t, ui.Box(ui.Props{Ref: outer, Style: style}, ui.Box(ui.Props{Ref: inner, Style: ui.Style{FlexGrow: 1}})), utils.WithSize(20, 10))
		if got := outer.Current.Rect(); got != (ui.Rect{W: 20, H: 10}) {
			t.Errorf("%s: border box = %+v, want the full 20x10", tc.name, got)
		}
		if got := outer.Current.ContentRect(); got != tc.want {
			t.Errorf("%s: ContentRect = %+v, want %+v", tc.name, got, tc.want)
		}
		if got := inner.Current.Rect(); got != tc.want {
			t.Errorf("%s: a growing child fills %+v, want the content rect %+v", tc.name, got, tc.want)
		}
	}
}

func TestPercentSizesResolveAgainstTheParentContentBox(t *testing.T) {
	refs := newFlexRefs(2)
	parent := ui.Row(ui.Props{Style: ui.Style{AlignItems: ui.AlignStart, Width: ui.Cells(40), Height: ui.Cells(20), Padding: ui.Pad(2)}},
		flexBoxes(refs, []ui.Style{{Width: ui.Pct(50), Height: ui.Pct(25)}, {Width: ui.Pct(25), Height: ui.Pct(100)}})...)
	utils.Render(t, parent, utils.WithSize(40, 20))
	want := []ui.Rect{{X: 2, Y: 2, W: 18, H: 4}, {X: 20, Y: 2, W: 9, H: 16}}
	if got := flexRects(refs); !slices.Equal(got, want) {
		t.Fatalf("percent items in a 36x16 content box = %v, want %v", got, want)
	}
}

func TestMinAndMaxSizesClampFlexedSizes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		dir   ui.FlexDirection
		size  int
		items []ui.Style
		want  []int
	}{
		{"MaxWidth caps growth and frees space for siblings", ui.FlexRow, 30,
			[]ui.Style{{FlexGrow: 1, MaxWidth: 5}, {FlexGrow: 1}}, []int{5, 25}},
		{"MinWidth stops shrinking", ui.FlexRow, 10,
			[]ui.Style{{Width: ui.Cells(10), MinWidth: 8}, {Width: ui.Cells(10)}}, []int{8, 2}},
		{"MaxWidth caps a fixed width", ui.FlexRow, 30, []ui.Style{{Width: ui.Cells(20), MaxWidth: 12}}, []int{12}},
		{"MinWidth raises a fixed width", ui.FlexRow, 30, []ui.Style{{Width: ui.Cells(2), MinWidth: 6}}, []int{6}},
		{"MaxHeight caps growth", ui.FlexColumn, 20,
			[]ui.Style{{FlexGrow: 1, MaxHeight: 4}, {FlexGrow: 1}}, []int{4, 16}},
		{"MinHeight stops shrinking", ui.FlexColumn, 10,
			[]ui.Style{{Height: ui.Cells(10), MinHeight: 8}, {Height: ui.Cells(10)}}, []int{8, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refs := newFlexRefs(len(tc.items))
			box := ui.Box(ui.Props{Style: ui.Style{FlexDirection: tc.dir, Width: ui.Cells(tc.size), Height: ui.Cells(tc.size)}},
				flexBoxes(refs, tc.items)...)
			utils.Render(t, box, utils.WithSize(tc.size, tc.size))
			got := flexWidths(refs)
			if tc.dir == ui.FlexColumn {
				got = flexHeights(refs)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("main sizes in %d cells = %v, want %v", tc.size, got, tc.want)
			}
		})
	}
}

func TestFlexBasisSetsTheStartingMainSize(t *testing.T) {
	for _, tc := range []struct {
		name  string
		dir   ui.FlexDirection
		items []ui.Style
		want  []int
	}{
		{"basis wins over width", ui.FlexRow, []ui.Style{{FlexBasis: ui.Cells(10), Width: ui.Cells(5)}}, []int{10}},
		{"a percent basis resolves against the container", ui.FlexRow, []ui.Style{{FlexBasis: ui.Pct(50)}}, []int{15}},
		{"column basis", ui.FlexColumn, []ui.Style{{FlexBasis: ui.Cells(5)}, {FlexBasis: ui.Pct(50)}}, []int{5, 15}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refs := newFlexRefs(len(tc.items))
			box := ui.Box(ui.Props{Style: ui.Style{FlexDirection: tc.dir, Width: ui.Cells(30), Height: ui.Cells(30)}},
				flexBoxes(refs, tc.items)...)
			utils.Render(t, box, utils.WithSize(30, 30))
			got := flexWidths(refs)
			if tc.dir == ui.FlexColumn {
				got = flexHeights(refs)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("main sizes in 30 cells = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestZeroFlexBasisSharesSpaceRegardlessOfContent(t *testing.T) {
	for _, tc := range []struct {
		basis ui.Dimension
		want  []int
	}{
		{ui.Auto(), []int{19, 11}},
		{ui.Cells(0), []int{15, 15}},
	} {
		refs := newFlexRefs(2)
		item := ui.Style{FlexGrow: 1, FlexBasis: tc.basis}
		utils.Render(t, flexRow(30,
			ui.TextProps("aaaaaaaa", ui.Props{Ref: refs[0], Style: item}),
			ui.TextProps("b", ui.Props{Ref: refs[1], Style: item}),
		), utils.WithSize(30, 3))
		if got := flexWidths(refs); !slices.Equal(got, tc.want) {
			t.Errorf("FlexBasis %+v: growing 8- and 1-cell texts in 30 cells = %v, want %v", tc.basis, got, tc.want)
		}
	}
}

func TestAbsolutePositionInsets(t *testing.T) {
	for _, tc := range []struct {
		name string
		node func(ref *ui.Ref[*ui.HostNode]) ui.Node
		want ui.Rect
	}{
		{"left and top", flexAbsoluteBox(ui.Style{Left: ui.Int(2), Top: ui.Int(1), Width: ui.Cells(5), Height: ui.Cells(2)}),
			ui.Rect{X: 2, Y: 1, W: 5, H: 2}},
		{"right and bottom", flexAbsoluteBox(ui.Style{Right: ui.Int(1), Bottom: ui.Int(1), Width: ui.Cells(5), Height: ui.Cells(2)}),
			ui.Rect{X: 24, Y: 7, W: 5, H: 2}},
		{"opposing insets stretch between them", flexAbsoluteBox(ui.Style{Left: ui.Int(2), Right: ui.Int(3), Top: ui.Int(1), Bottom: ui.Int(2)}),
			ui.Rect{X: 2, Y: 1, W: 25, H: 7}},
		{"an explicit size wins over opposing insets", flexAbsoluteBox(ui.Style{Left: ui.Int(2), Right: ui.Int(3), Top: ui.Int(1), Bottom: ui.Int(2), Width: ui.Cells(10), Height: ui.Cells(3)}),
			ui.Rect{X: 2, Y: 1, W: 10, H: 3}},
		{"no insets keep the parent's origin", flexAbsoluteBox(ui.Style{Width: ui.Cells(5), Height: ui.Cells(2)}),
			ui.Rect{W: 5, H: 2}},
		{"percent sizes resolve against the parent", flexAbsoluteBox(ui.Style{Right: ui.Int(0), Bottom: ui.Int(0), Width: ui.Pct(50), Height: ui.Pct(50)}),
			ui.Rect{X: 15, Y: 5, W: 15, H: 5}},
		{"right and bottom with only minimum sizes", func(ref *ui.Ref[*ui.HostNode]) ui.Node {
			return ui.Canvas(nil, ui.Props{Ref: ref, Style: ui.Style{Position: ui.PositionAbsolute, Right: ui.Int(1), Bottom: ui.Int(1), MinWidth: 4, MinHeight: 2}})
		}, ui.Rect{X: 25, Y: 7, W: 4, H: 2}},
		{"text without a size takes its natural size", func(ref *ui.Ref[*ui.HostNode]) ui.Node {
			return ui.TextProps("hello", ui.Props{Ref: ref, Style: ui.Style{Position: ui.PositionAbsolute, Left: ui.Int(1), Top: ui.Int(1)}})
		}, ui.Rect{X: 1, Y: 1, W: 5, H: 1}},
		{"text between left and right wraps to that width", func(ref *ui.Ref[*ui.HostNode]) ui.Node {
			return ui.TextProps("hello world", ui.Props{Ref: ref, Style: ui.Style{Position: ui.PositionAbsolute, Left: ui.Int(20), Right: ui.Int(2)}})
		}, ui.Rect{X: 20, Y: 0, W: 8, H: 2}},
	} {
		ref := &ui.Ref[*ui.HostNode]{}
		utils.Render(t, ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(30), Height: ui.Cells(10)}}, tc.node(ref)), utils.WithSize(30, 10))
		if got := ref.Current.Rect(); got != tc.want {
			t.Errorf("%s: rect in a 30x10 parent = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestAbsoluteChildrenTakeNoSpaceInTheFlow(t *testing.T) {
	refs := newFlexRefs(3)
	utils.Render(t, flexRow(20, flexBoxes(refs, []ui.Style{
		{Width: ui.Cells(5)},
		{Position: ui.PositionAbsolute, Left: ui.Int(10), Width: ui.Cells(3), Height: ui.Cells(1)},
		{Width: ui.Cells(5)},
	})...), utils.WithSize(20, 3))
	want := []ui.Rect{{W: 5, H: 3}, {X: 10, W: 3, H: 1}, {X: 5, W: 5, H: 3}}
	if got := flexRects(refs); !slices.Equal(got, want) {
		t.Fatalf("[item, absolute item, item] = %v, want %v", got, want)
	}
}

func TestAutoWidthRowFitsItsItemsAndGaps(t *testing.T) {
	for _, tc := range []struct {
		maxWidth int
		want     int
	}{
		{20, 16},
		{12, 12},
	} {
		ref := &ui.Ref[*ui.HostNode]{}
		utils.Render(t, ui.Col(ui.Props{Style: ui.Style{AlignItems: ui.AlignStart}},
			ui.Row(ui.Props{Ref: ref, Style: ui.Style{Gap: 2, MaxWidth: tc.maxWidth}},
				ui.Text("1234567890", ui.Style{TextWrap: ui.WrapNone}),
				ui.Text("abcdefghij", ui.Style{TextWrap: ui.WrapTruncate, Width: ui.Cells(4)}),
			),
		), utils.WithSize(40, 20))
		if got := ref.Current.Rect().W; got != tc.want {
			t.Errorf("MaxWidth %d: a row of a 10-cell text, a 2-cell gap and a 4-cell text is %d wide, want %d", tc.maxWidth, got, tc.want)
		}
	}
}

func TestOverflowClipsChildrenToTheContentBox(t *testing.T) {
	for _, tc := range []struct {
		overflow ui.Overflow
		wantClip ui.Rect
	}{
		{ui.OverflowVisible, ui.Rect{X: 1, Y: 1, W: 20, H: 1}},
		{ui.OverflowHidden, ui.Rect{X: 1, Y: 1, W: 8, H: 1}},
		{ui.OverflowScroll, ui.Rect{X: 1, Y: 1, W: 8, H: 1}},
	} {
		ref := &ui.Ref[*ui.HostNode]{}
		utils.Render(t, ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(10), Height: ui.Cells(3), Border: ui.BorderSingle, Overflow: tc.overflow}},
			ui.Box(ui.Props{Ref: ref, Style: ui.Style{Width: ui.Cells(20), Height: ui.Cells(1)}}),
		), utils.WithSize(30, 3))
		if got := ref.Current.Rect(); got != (ui.Rect{X: 1, Y: 1, W: 20, H: 1}) {
			t.Errorf("overflow %d: child rect = %+v, want its full 20 cells", tc.overflow, got)
		}
		if got := ref.Current.ClipRect(); got != tc.wantClip {
			t.Errorf("overflow %d: child ClipRect = %+v, want %+v", tc.overflow, got, tc.wantClip)
		}
	}
}

func TestScrollContainerOffsetsChildrenByItsScrollPosition(t *testing.T) {
	scroller := &ui.Ref[*ui.HostNode]{}
	rows := newFlexRefs(12)
	kids := make([]ui.Node, len(rows))
	for i := range kids {
		kids[i] = ui.TextProps(fmt.Sprintf("r%d", i), ui.Props{Ref: rows[i]})
	}
	h := utils.Render(t, ui.Col(ui.Props{Ref: scroller, ScrollY: 3, Style: ui.Style{Width: ui.Cells(10), Height: ui.Cells(5), Overflow: ui.OverflowScroll}}, kids...),
		utils.WithSize(10, 6))

	if got := rows[0].Current.Rect(); got != (ui.Rect{Y: -3, W: 10, H: 1}) {
		t.Errorf("first row = %+v, want three rows above the scrollport", got)
	}
	if got := rows[0].Current.ClipRect(); !got.Empty() {
		t.Errorf("first row ClipRect = %+v, want empty", got)
	}
	if got := rows[3].Current.Rect(); got != (ui.Rect{W: 10, H: 1}) {
		t.Errorf("fourth row = %+v, want the top of the scrollport", got)
	}
	if got := strings.Split(h.PlainText(), "\n"); strings.TrimSpace(got[0]) != "r3" || strings.TrimSpace(got[4]) != "r7" || strings.TrimSpace(got[5]) != "" {
		t.Errorf("screen does not show rows r3..r7 in the 5-row scrollport:\n%s", h.PlainText())
	}
	n := scroller.Current
	if n.ScrollY() != 3 || n.ContentHeight() != 12 || n.MaxScrollY() != 7 {
		t.Errorf("ScrollY %d, ContentHeight %d, MaxScrollY %d; want 3, 12, 7", n.ScrollY(), n.ContentHeight(), n.MaxScrollY())
	}
}

func TestScrollContainerScrollsHorizontally(t *testing.T) {
	scroller := &ui.Ref[*ui.HostNode]{}
	cols := newFlexRefs(4)
	kids := make([]ui.Node, len(cols))
	for i := range kids {
		kids[i] = ui.TextProps(strings.Repeat(string(rune('a'+i)), 4), ui.Props{Ref: cols[i]})
	}
	h := utils.Render(t, ui.Row(ui.Props{Ref: scroller, ScrollX: 4, Style: ui.Style{Width: ui.Cells(10), Height: ui.Cells(1), Overflow: ui.OverflowScroll}}, kids...),
		utils.WithSize(10, 1))
	var xs []int
	for _, r := range flexRects(cols) {
		xs = append(xs, r.X)
	}
	if want := []int{-4, 0, 4, 8}; !slices.Equal(xs, want) {
		t.Errorf("four 4-cell texts scrolled by 4 start at %v, want %v", xs, want)
	}
	if got := h.PlainText(); got != "bbbbccccdd" {
		t.Errorf("screen = %q, want %q", got, "bbbbccccdd")
	}
	n := scroller.Current
	if n.ScrollX() != 4 || n.ContentWidth() != 16 || n.MaxScrollX() != 6 {
		t.Errorf("ScrollX %d, ContentWidth %d, MaxScrollX %d; want 4, 16, 6", n.ScrollX(), n.ContentWidth(), n.MaxScrollX())
	}
}

func TestScrollContainersDoNotShrinkTheirItems(t *testing.T) {
	for _, tc := range []struct {
		overflow ui.Overflow
		want     []int
	}{
		{ui.OverflowScroll, slices.Repeat([]int{1}, 12)},
		{ui.OverflowHidden, []int{1, 1, 1, 1, 1, 0, 0, 0, 0, 0, 0, 0}},
	} {
		rows := newFlexRefs(12)
		kids := make([]ui.Node, len(rows))
		for i := range kids {
			kids[i] = ui.TextProps(fmt.Sprintf("r%d", i), ui.Props{Ref: rows[i]})
		}
		utils.Render(t, ui.Col(ui.Props{Style: ui.Style{Width: ui.Cells(10), Height: ui.Cells(5), Overflow: tc.overflow}}, kids...), utils.WithSize(10, 5))
		if got := flexHeights(rows); !slices.Equal(got, tc.want) {
			t.Errorf("overflow %d: heights of twelve rows in 5 cells = %v, want %v", tc.overflow, got, tc.want)
		}
	}
}

func TestOnLayoutReportsTheBorderBoxAfterTheLayoutPass(t *testing.T) {
	var setWidth func(int)
	var reports []ui.Rect
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		w, set := ui.UseState(c, 10)
		setWidth = set
		return flexRow(40,
			ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(w)}}),
			ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(5)}, OnLayout: func(r ui.Rect) { reports = append(reports, r) }}),
		)
	})
	h := utils.Render(t, app(), utils.WithSize(40, 3))
	if want := []ui.Rect{{X: 10, W: 5, H: 3}}; !slices.Equal(reports, want) {
		t.Fatalf("after mounting, OnLayout reported %v, want %v", reports, want)
	}
	setWidth(20)
	h.Flush()
	if got, want := reports[len(reports)-1], (ui.Rect{X: 20, W: 5, H: 3}); got != want {
		t.Fatalf("after the sibling grew, OnLayout last reported %+v, want %+v (all reports: %v)", got, want, reports)
	}
}

func TestRenderingNilDrawsNothing(t *testing.T) {
	h := utils.Render(t, nil, utils.WithSize(5, 2))
	if got := h.PlainText(); got != "     \n     " {
		t.Fatalf("screen = %q, want two blank rows", got)
	}
}

func TestOneCellTerminalClampsLayoutToTheViewport(t *testing.T) {
	box, text := &ui.Ref[*ui.HostNode]{}, &ui.Ref[*ui.HostNode]{}
	h := utils.Render(t, ui.Box(ui.Props{Ref: box, Style: ui.Style{Border: ui.BorderSingle}}, ui.TextProps("hello", ui.Props{Ref: text})),
		utils.WithSize(1, 1))
	if got := box.Current.Rect(); got != (ui.Rect{W: 1, H: 1}) {
		t.Errorf("box = %+v, want the single cell", got)
	}
	if got := box.Current.ContentRect(); got.W != 0 || got.H != 0 {
		t.Errorf("box ContentRect = %+v, want no room inside the border", got)
	}
	if got := text.Current.ClipRect(); !got.Empty() {
		t.Errorf("text ClipRect = %+v, want empty", got)
	}
	if got := h.PlainText(); got != "┌" {
		t.Errorf("screen = %q, want only the border corner", got)
	}
}

func TestDeepNestedRowColumnLayoutFinishesQuickly(t *testing.T) {
	for _, tc := range []struct {
		depth, width int
		limit        time.Duration
	}{
		{100, 120, 5 * time.Second},
		{200, 40, 2 * time.Second},
	} {
		tree := flexNestedTree(tc.depth, tc.width, false, ui.AlignStretch, new(func(string)))
		flexFinishesWithin(t, tc.limit, fmt.Sprintf("a depth-%d alternating row/column tree %d cells wide", tc.depth, tc.width), func() {
			h := utils.Render(t, tree, utils.WithSize(tc.width, 60))
			if !h.Contains("leaf text") {
				t.Errorf("depth %d: the leaves were not drawn:\n%s", tc.depth, h.PlainText())
			}
		})
	}
}

func TestScrollingALargeListAllocatesNothingPerRow(t *testing.T) {
	const rows = 3000
	var setScroll func(int)
	list := ui.Component0(func(c *ui.Ctx) ui.Node {
		y, set := ui.UseState(c, 0)
		setScroll = set
		return ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(100), Height: ui.Cells(40)}},
			ui.Box(ui.Props{ScrollY: y, Style: ui.Style{FlexGrow: 1, Overflow: ui.OverflowScroll}}, flexListRows(rows)))
	})
	h := utils.Render(t, list(), utils.WithSize(100, 40))

	best := uint64(1 << 62)
	var ms runtime.MemStats
	for i := range 5 {
		runtime.ReadMemStats(&ms)
		before := ms.TotalAlloc
		setScroll(i + 1)
		h.Flush()
		runtime.ReadMemStats(&ms)
		best = min(best, ms.TotalAlloc-before)
	}
	h.ExpectText("row 5")
	if limit := uint64(rows * 8); best >= limit {
		t.Fatalf("scrolling a %d-row list allocated %d bytes per frame, want under %d (less than a pointer per row)", rows, best, limit)
	}
}

func TestLeafEditAllocatesOnlyWithinItsLayoutBudget(t *testing.T) {
	lone := flexLeafEditAllocs(t, func(set *func(string)) ui.Node {
		return ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(120), Height: ui.Cells(60)}}, flexEditableLeaf(flexLeafProps{set}))
	})
	for _, tc := range []struct {
		name   string
		tree   func(set *func(string)) ui.Node
		budget float64
	}{
		{"alternating-20-stretch", func(set *func(string)) ui.Node { return flexNestedTree(20, 120, false, ui.AlignStretch, set) }, 40},
		{"alternating-20-start", func(set *func(string)) ui.Node { return flexNestedTree(20, 120, false, ui.AlignStart, set) }, 0},
		{"wrap-300", func(set *func(string)) ui.Node { return flexWrapTree(300, set) }, 4},
		{"rows-400", func(set *func(string)) ui.Node { return flexNestedTree(400, 120, true, ui.AlignStretch, set) }, 600},
	} {
		if extra := flexLeafEditAllocs(t, tc.tree) - lone; extra > tc.budget {
			t.Errorf("%s: a leaf edit frame allocates %.0f times more than editing a lone leaf, want at most %.0f", tc.name, extra, tc.budget)
		}
	}
}

func FuzzFlexAndGridLayout(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}, uint8(60), uint8(24), uint8(10), uint8(5))
	f.Add([]byte{0xff, 0x00, 0x80, 0x55, 0xaa, 0x11, 0x22, 0x33, 0x44}, uint8(1), uint8(1), uint8(0), uint8(0))
	f.Add([]byte{7, 13, 29, 31, 41, 53, 61, 71, 83, 97, 101, 109, 113, 127}, uint8(100), uint8(40), uint8(50), uint8(20))

	f.Fuzz(func(t *testing.T, spec []byte, vpWRaw, vpHRaw, hxRaw, hyRaw uint8) {
		vpW := int(vpWRaw%100) + 1
		vpH := int(vpHRaw%50) + 1
		byteAt := func(i int) byte {
			if len(spec) == 0 {
				return byte(i)
			}
			return spec[i%len(spec)]
		}

		rootStyle := ui.Style{
			Width:    ui.Cells(vpW),
			Height:   ui.Cells(vpH),
			Overflow: ui.Overflow(byteAt(0) % 3),
			Layer:    byteAt(1)%2 == 0,
		}
		grid := byteAt(2)%2 == 1
		if grid {
			rootStyle.Display = ui.DisplayGrid
			rootStyle.GridTemplateColumns = ui.Tracks(ui.TrackCells(int(byteAt(3)%15)+1), ui.Fr(float64(byteAt(4)%3+1)), ui.TrackAuto())
			rootStyle.GridTemplateRows = ui.Tracks(ui.TrackAuto(), ui.MinMax(ui.TrackCells(1), ui.Fr(1)))
			rootStyle.GridAutoFlow = ui.GridAutoFlow(byteAt(5) % 4)
			rootStyle.ColGap = int(byteAt(6) % 3)
			rootStyle.RowGap = int(byteAt(7) % 3)
		} else {
			rootStyle.FlexDirection = ui.FlexDirection(byteAt(3) % 4)
			rootStyle.FlexWrap = ui.FlexWrap(byteAt(4) % 2)
			rootStyle.JustifyContent = ui.JustifyContent(byteAt(5) % 6)
			rootStyle.AlignItems = ui.AlignItems(byteAt(6) % 4)
			rootStyle.Gap = int(byteAt(7) % 3)
		}

		root := flexFuzzNode{ref: &ui.Ref[*ui.HostNode]{}}
		nodes := []flexFuzzNode{root}
		var kids []ui.Node
		for i := range int(byteAt(10)%10) + 1 {
			b0, b1, b2, b3, b4 := byteAt(11+i*5), byteAt(12+i*5), byteAt(13+i*5), byteAt(14+i*5), byteAt(15+i*5)
			s := ui.Style{
				FlexGrow: float64(b1 % 3),
				NoShrink: b1%4 == 0,
				Padding:  ui.Pad(int(b2 % 2)),
				Margin:   ui.Pad(int(b3 % 2)),
				Border:   ui.BorderKind(b4 % 4),
				Overflow: ui.Overflow(b0 % 3),
			}
			switch b2 % 3 {
			case 0:
				s.Width = ui.Cells(int(b3%20) + 1)
			case 1:
				s.Width = ui.Pct(float64(b3 % 101))
			}
			if b3%3 == 0 {
				s.Height = ui.Cells(int(b4%10) + 1)
			}
			switch b4 % 4 {
			case 1:
				s.Position = ui.PositionSticky
				s.Top = ui.Int(int(b1 % 3))
			case 2:
				s.Position = ui.PositionAbsolute
				s.Left = ui.Int(int(b1 % 10))
				s.Top = ui.Int(int(b2 % 10))
				s.ZIndex = int(b3 % 4)
			}
			if b0%5 == 0 {
				s.PointerEvents = ui.PointerNone
			}
			if grid {
				s.ColSpan = int(b1%3) + 1
				s.RowSpan = int(b2%2) + 1
				if b3%4 == 0 {
					s.GridColumn = int(b4%3) + 1
				}
			}

			node := flexFuzzNode{ref: &ui.Ref[*ui.HostNode]{}, elevated: s.Position == ui.PositionAbsolute && s.ZIndex > 0}
			nodes = append(nodes, node)
			props := ui.Props{Ref: node.ref, Style: s}
			switch b0 % 3 {
			case 0:
				kids = append(kids, ui.TextProps("alpha beta gamma\nsecond line", props))
			case 1:
				kids = append(kids, ui.Canvas(nil, props))
			default:
				if b1%2 == 0 {
					props.Style.Display = ui.DisplayGrid
					props.Style.GridTemplateColumns = ui.Repeat(2, ui.Fr(1))
				}
				leaf := flexFuzzNode{ref: &ui.Ref[*ui.HostNode]{}, elevated: node.elevated}
				nodes = append(nodes, leaf)
				kids = append(kids, ui.Box(props, ui.TextProps("inner", ui.Props{Ref: leaf.ref})))
			}
		}

		var target *ui.HostNode
		h := utils.Render(t, ui.Box(ui.Props{
			Ref:                root.ref,
			Style:              rootStyle,
			ScrollX:            int(byteAt(8) % 5),
			ScrollY:            int(byteAt(9) % 5),
			OnMouseDownCapture: func(ev *ui.MouseEvent) { target = ev.Target },
		}, kids...), utils.WithSize(vpW, vpH))

		viewport := ui.Rect{W: vpW, H: vpH}
		for i, n := range nodes {
			node := n.ref.Current
			rect, content, clip := node.Rect(), node.ContentRect(), node.ClipRect()
			if rect.W < 0 || rect.H < 0 || content.W < 0 || content.H < 0 || clip.W < 0 || clip.H < 0 {
				t.Fatalf("node %d (%s) has a negative size: rect %+v, content %+v, clip %+v", i, node.Tag(), rect, content, clip)
			}
			if clip.Empty() {
				continue
			}
			if rect.Intersect(clip) != clip {
				t.Fatalf("node %d (%s): ClipRect %+v extends past its rect %+v", i, node.Tag(), clip, rect)
			}
			if !n.elevated && viewport.Intersect(clip) != clip {
				t.Fatalf("node %d (%s): ClipRect %+v extends past the %dx%d viewport", i, node.Tag(), clip, vpW, vpH)
			}
		}

		h.Terminal().TakeOutput()
		h.Flush()
		if out := h.Terminal().TakeOutput(); out != "" {
			t.Fatalf("a frame without changes wrote %q", out)
		}

		hx, hy := int(hxRaw)%vpW, int(hyRaw)%vpH
		h.Click(hx, hy)
		if target != nil {
			if !target.ClipRect().Contains(hx, hy) {
				t.Fatalf("click at (%d,%d) hit a %s whose ClipRect %+v does not contain it", hx, hy, target.Tag(), target.ClipRect())
			}
			if target.Style().PointerEvents == ui.PointerNone {
				t.Fatalf("click at (%d,%d) hit a %s with PointerEvents none", hx, hy, target.Tag())
			}
		}
	})
}

func BenchmarkLayoutDeepTreeFull(b *testing.B) {
	h := utils.Render(b, flexGrowTree(4, 3, new(func(string))), utils.WithSize(160, 60))
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		h.Resize(160+(i%2), 60)
	}
}

func BenchmarkLayoutDeepTreeCached(b *testing.B) {
	var setLeaf func(string)
	h := utils.Render(b, flexGrowTree(4, 3, &setLeaf), utils.WithSize(160, 60))
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		setLeaf(flexLeafText[i&1])
		h.Flush()
	}
}

func BenchmarkLeafEditStretchRow(b *testing.B) {
	flexBenchmarkLeafEdits(b, 160, 50, func(set *func(string)) ui.Node { return flexBranchRow(ui.AlignStretch, set) })
}

func BenchmarkLeafEditStartRow(b *testing.B) {
	flexBenchmarkLeafEdits(b, 160, 50, func(set *func(string)) ui.Node { return flexBranchRow(ui.AlignStart, set) })
}

func BenchmarkPerfLeafEdit(b *testing.B) {
	for _, sc := range []struct {
		name string
		tree func(set *func(string)) ui.Node
	}{
		{"alternating-20-stretch", func(set *func(string)) ui.Node { return flexNestedTree(20, 120, false, ui.AlignStretch, set) }},
		{"alternating-20-start", func(set *func(string)) ui.Node { return flexNestedTree(20, 120, false, ui.AlignStart, set) }},
		{"wrap-300", func(set *func(string)) ui.Node { return flexWrapTree(300, set) }},
		{"rows-400", func(set *func(string)) ui.Node { return flexNestedTree(400, 120, true, ui.AlignStretch, set) }},
	} {
		b.Run(sc.name, func(b *testing.B) { flexBenchmarkLeafEdits(b, 120, 60, sc.tree) })
	}
}

func BenchmarkPerfNestedRows400Fresh(b *testing.B) {
	tree := flexNestedTree(400, 120, true, ui.AlignStretch, new(func(string)))
	b.ReportAllocs()
	for b.Loop() {
		utils.Render(b, tree, utils.WithSize(120, 60)).Unmount()
	}
}

var flexLeafText = [2]string{"leaf text that is long enough to wrap", "LEAF TEXT THAT IS LONG ENOUGH TO WRAP"}

type flexLeafProps struct{ set *func(string) }

var flexEditableLeaf = ui.Component(func(c *ui.Ctx, p flexLeafProps) ui.Node {
	text, setText := ui.UseState(c, flexLeafText[0])
	*p.set = setText
	return ui.Text(text)
})

var flexListRows = ui.Memo(func(c *ui.Ctx, rows int) ui.Node {
	kids := make([]ui.Node, rows)
	for i := range kids {
		kids[i] = ui.Text(fmt.Sprintf("row %d", i))
	}
	return ui.Fragment(kids...)
})

type flexFuzzNode struct {
	ref      *ui.Ref[*ui.HostNode]
	elevated bool
}

func newFlexRefs(n int) []*ui.Ref[*ui.HostNode] {
	refs := make([]*ui.Ref[*ui.HostNode], n)
	for i := range refs {
		refs[i] = &ui.Ref[*ui.HostNode]{}
	}
	return refs
}

func flexBoxes(refs []*ui.Ref[*ui.HostNode], styles []ui.Style) []ui.Node {
	kids := make([]ui.Node, len(styles))
	for i, s := range styles {
		kids[i] = ui.Box(ui.Props{Ref: refs[i], Style: s})
	}
	return kids
}

func flexRow(width int, kids ...ui.Node) ui.Node {
	return ui.Row(ui.Props{Style: ui.Style{Width: ui.Cells(width), Height: ui.Cells(3)}}, kids...)
}

func flexAbsoluteBox(s ui.Style) func(ref *ui.Ref[*ui.HostNode]) ui.Node {
	s.Position = ui.PositionAbsolute
	return func(ref *ui.Ref[*ui.HostNode]) ui.Node { return ui.Box(ui.Props{Ref: ref, Style: s}) }
}

func flexColumnReverseShrink(refs []*ui.Ref[*ui.HostNode]) ui.Node {
	return ui.Box(ui.Props{Style: ui.Style{FlexDirection: ui.FlexColumnReverse, AlignItems: ui.AlignEnd, Width: ui.Cells(30), Height: ui.Cells(10)}},
		ui.Box(ui.Props{Ref: refs[0], Style: ui.Style{Height: ui.Cells(8), FlexShrink: 2, Width: ui.Cells(10)}}),
		ui.Box(ui.Props{Ref: refs[1], Style: ui.Style{Height: ui.Cells(8), NoShrink: true, Width: ui.Cells(10)}}),
		ui.TextProps("hello\nworld", ui.Props{Ref: refs[2], Style: ui.Style{TextWrap: ui.WrapTruncate, Width: ui.Cells(4)}}),
	)
}

func flexRects(refs []*ui.Ref[*ui.HostNode]) []ui.Rect {
	rects := make([]ui.Rect, len(refs))
	for i, r := range refs {
		rects[i] = r.Current.Rect()
	}
	return rects
}

func flexWidths(refs []*ui.Ref[*ui.HostNode]) []int {
	ws := make([]int, len(refs))
	for i, r := range refs {
		ws[i] = r.Current.Rect().W
	}
	return ws
}

func flexHeights(refs []*ui.Ref[*ui.HostNode]) []int {
	hs := make([]int, len(refs))
	for i, r := range refs {
		hs[i] = r.Current.Rect().H
	}
	return hs
}

// flexNestedTree nests depth boxes, alternating row and column (or rows only), each holding a
// wrapping text before the next box; the innermost box holds the editable leaf.
func flexNestedTree(depth, width int, rowsOnly bool, align ui.AlignItems, setLeaf *func(string)) ui.Node {
	node := ui.Node(flexEditableLeaf(flexLeafProps{setLeaf}))
	for d := depth - 1; d >= 0; d-- {
		s := ui.Style{AlignItems: align}
		if rowsOnly || d%2 == 0 {
			s.FlexDirection = ui.FlexRow
		}
		node = ui.Box(ui.Props{Style: s}, ui.Text(flexLeafText[0]), node)
	}
	return ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(width), Height: ui.Cells(60)}}, node)
}

func flexWrapTree(n int, setLeaf *func(string)) ui.Node {
	kids := make([]ui.Node, n)
	for i := range kids {
		kids[i] = ui.Text(fmt.Sprintf("item-%d", i))
	}
	kids[n/2] = flexEditableLeaf(flexLeafProps{setLeaf})
	return ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(120), Height: ui.Cells(60)}},
		ui.Row(ui.Props{Style: ui.Style{FlexWrap: ui.Wrap, Gap: 1}}, kids...))
}

// flexGrowTree is a breadth-ary tree of growing boxes alternating row and column; its first
// leaf is editable when setLeaf is not nil.
func flexGrowTree(depth, breadth int, setLeaf *func(string)) ui.Node {
	s := ui.Style{FlexDirection: ui.FlexColumn, FlexGrow: 1}
	if depth%2 == 0 {
		s.FlexDirection = ui.FlexRow
	}
	if depth == 0 {
		if setLeaf != nil {
			return ui.Box(ui.Props{Style: s}, flexEditableLeaf(flexLeafProps{setLeaf}))
		}
		return ui.Box(ui.Props{Style: s}, ui.Text("leaf node"))
	}
	kids := make([]ui.Node, breadth)
	for i := range kids {
		kids[i] = flexGrowTree(depth-1, breadth, setLeaf)
		setLeaf = nil
	}
	return ui.Box(ui.Props{Style: s}, kids...)
}

// flexBranchRow is a row of four ternary column trees of depth 4 whose first leaf is editable.
func flexBranchRow(align ui.AlignItems, setLeaf *func(string)) ui.Node {
	var branch func(depth int) ui.Node
	branch = func(depth int) ui.Node {
		if depth == 0 {
			if setLeaf != nil {
				leaf := flexEditableLeaf(flexLeafProps{setLeaf})
				setLeaf = nil
				return leaf
			}
			return ui.Text(flexLeafText[0])
		}
		return ui.Box(ui.Props{}, branch(depth-1), branch(depth-1), branch(depth-1))
	}
	return ui.Box(ui.Props{Style: ui.Style{Width: ui.Cells(160), Height: ui.Cells(50)}},
		ui.Row(ui.Props{Style: ui.Style{AlignItems: align}}, branch(4), branch(4), branch(4), branch(4)))
}

func flexLeafEditAllocs(t *testing.T, tree func(set *func(string)) ui.Node) float64 {
	t.Helper()
	var setLeaf func(string)
	h := utils.Render(t, tree(&setLeaf), utils.WithSize(120, 60))
	i := 0
	return testing.AllocsPerRun(50, func() {
		i++
		setLeaf(flexLeafText[i&1])
		h.Flush()
	})
}

func flexBenchmarkLeafEdits(b *testing.B, w, hgt int, tree func(set *func(string)) ui.Node) {
	var setLeaf func(string)
	h := utils.Render(b, tree(&setLeaf), utils.WithSize(w, hgt))
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		setLeaf(flexLeafText[i&1])
		h.Flush()
	}
}

func flexFinishesWithin(t *testing.T, limit time.Duration, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(limit):
		t.Fatalf("%s did not finish within %v", what, limit)
	}
}
