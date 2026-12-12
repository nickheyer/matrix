package matrix_test

import (
	"fmt"
	"math"
	"math/rand"
	"runtime"
	"slices"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestGridItemsAlignWithinTheirCells(t *testing.T) {
	sc := renderGridAlignmentScenario(t)
	for _, tc := range []struct {
		name string
		ref  *ui.Ref[*ui.HostNode]
		want ui.Rect
	}{
		{"JustifySelf end and AlignSelf center override the container", sc.explicit, ui.Rect{X: 27, Y: 1, W: 8, H: 1}},
		{"JustifyItems center and AlignItems end apply to a fixed-size item", sc.columnLocked, ui.Rect{X: 1, Y: 2, W: 4, H: 1}},
		{"a fixed-size item in an auto row", sc.rowLocked, ui.Rect{X: 1, Y: 4, W: 4, H: 1}},
		{"an item spanning two columns wraps to them and centers", sc.spanning, ui.Rect{X: 2, Y: 6, W: 14, H: 3}},
	} {
		if got := tc.ref.Current.Rect(); got != tc.want {
			t.Errorf("%s: rect = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestGridWithoutAStretchSizesToItsTracks(t *testing.T) {
	sc := renderGridAlignmentScenario(t)
	g := sc.grid.Current
	if got := g.Rect(); got != (ui.Rect{W: 35, H: 9}) {
		t.Fatalf("grid in an AlignStart column = %+v, want 35x9", got)
	}
	if g.ContentWidth() != 35 || g.ContentHeight() != 9 {
		t.Fatalf("grid content = %dx%d, want its tracks and gaps, 35x9", g.ContentWidth(), g.ContentHeight())
	}
}

func TestGridAbsoluteChildIsPositionedAgainstTheGrid(t *testing.T) {
	sc := renderGridAlignmentScenario(t)
	if got := sc.absolute.Current.Rect(); got != (ui.Rect{X: 1, Y: 1, W: 5, H: 2}) {
		t.Fatalf("absolute child with Left 1, Top 1, 5x2 = %+v", got)
	}
}

func TestGridAbsoluteChildrenAreNotPlacedInCells(t *testing.T) {
	abs, item := &ui.Ref[*ui.HostNode]{}, &ui.Ref[*ui.HostNode]{}
	utils.Render(t, ui.Box(ui.Props{Style: ui.Style{Padding: ui.Pad(1)}},
		ui.Grid(ui.Props{Style: ui.Style{GridTemplateColumns: ui.Repeat(2, ui.TrackCells(5)), Width: ui.Cells(10), Height: ui.Cells(4)}},
			ui.Box(ui.Props{Ref: abs, Style: ui.Style{Position: ui.PositionAbsolute, Right: ui.Int(0), Bottom: ui.Int(0), Width: ui.Cells(3), Height: ui.Cells(1)}}),
			ui.Box(ui.Props{Ref: item}),
		)), utils.WithSize(20, 10))
	if got := item.Current.Rect(); got != (ui.Rect{X: 1, Y: 1, W: 5, H: 4}) {
		t.Errorf("first in-flow item = %+v, want the first cell", got)
	}
	if got := abs.Current.Rect(); got != (ui.Rect{X: 8, Y: 4, W: 3, H: 1}) {
		t.Errorf("absolute child at the grid's bottom-right = %+v", got)
	}
}

func TestGridColumnFlowPlacement(t *testing.T) {
	for _, tc := range []struct {
		flow ui.GridAutoFlow
		want []ui.Rect
	}{
		{ui.GridFlowColumnDense, []ui.Rect{{X: 0, Y: 0, W: 7, H: 4}, {X: 7, Y: 2, W: 7, H: 2}, {X: 0, Y: 4, W: 7, H: 2}}},
		{ui.GridFlowColumn, []ui.Rect{{X: 0, Y: 0, W: 7, H: 4}, {X: 7, Y: 2, W: 7, H: 2}, {X: 7, Y: 4, W: 7, H: 2}}},
	} {
		refs := newGridRefs(3)
		utils.Render(t, ui.Grid(ui.Props{Style: ui.Style{
			GridTemplateRows: ui.Repeat(3, ui.TrackCells(2)),
			GridAutoColumns:  ui.Fr(0.25),
			GridAutoFlow:     tc.flow,
			Width:            ui.Cells(30),
			Height:           ui.Cells(6),
		}},
			ui.Box(ui.Props{Ref: refs[0], Style: ui.Style{GridColumn: 1, RowSpan: 2}}),
			ui.Box(ui.Props{Ref: refs[1], Style: ui.Style{GridRow: 2}}),
			ui.Box(ui.Props{Ref: refs[2]}),
		), utils.WithSize(30, 6))
		if got := gridRects(refs); !slices.Equal(got, tc.want) {
			t.Errorf("flow %d: [column 1 spanning two rows, row 2, auto] = %v, want %v", tc.flow, got, tc.want)
		}
	}
}

func TestGridAutoPlacementRules(t *testing.T) {
	cell := func(c, r, cs, rs int) ui.Rect { return ui.Rect{X: c, Y: r, W: cs, H: rs} }
	for _, tc := range []struct {
		name  string
		items []ui.Style
		want  []ui.Rect
	}{
		{"auto items flow around a pinned item",
			[]ui.Style{{GridColumn: 2, GridRow: 1}, {}, {}, {}},
			[]ui.Rect{cell(1, 0, 1, 1), cell(0, 0, 1, 1), cell(2, 0, 1, 1), cell(0, 1, 1, 1)}},
		{"a row-locked item is placed before auto items",
			[]ui.Style{{}, {GridRow: 1}},
			[]ui.Rect{cell(1, 0, 1, 1), cell(0, 0, 1, 1)}},
		{"a column-locked item behind the cursor moves to the next row",
			[]ui.Style{{}, {}, {GridColumn: 1}, {}},
			[]ui.Rect{cell(0, 0, 1, 1), cell(1, 0, 1, 1), cell(0, 1, 1, 1), cell(1, 1, 1, 1)}},
		{"spans reserve every cell they cover",
			[]ui.Style{{ColSpan: 2, RowSpan: 2}, {}, {}, {}},
			[]ui.Rect{cell(0, 0, 2, 2), cell(2, 0, 1, 1), cell(2, 1, 1, 1), cell(0, 2, 1, 1)}},
		{"sparse flow never moves back to fill a hole",
			[]ui.Style{{}, {ColSpan: 3}, {}},
			[]ui.Rect{cell(0, 0, 1, 1), cell(0, 1, 3, 1), cell(0, 2, 1, 1)}},
	} {
		got := renderGridOfCells(t, 3, ui.GridFlowRow, tc.items)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: cells (x=column, y=row) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestGridAutoPlacementMatchesTheReferenceAlgorithm(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	for _, flow := range []ui.GridAutoFlow{ui.GridFlowRow, ui.GridFlowRowDense, ui.GridFlowColumn, ui.GridFlowColumnDense} {
		for round := range 60 {
			lines := 2 + rng.Intn(5)
			items := make([]ui.Style, 4+rng.Intn(10))
			for i := range items {
				across, along := 1+rng.Intn(lines), 1+rng.Intn(3)
				items[i] = ui.Style{ColSpan: across, RowSpan: along}
				if flow.IsColumn() {
					items[i] = ui.Style{ColSpan: along, RowSpan: across}
				}
			}
			got := renderGridOfCells(t, lines, flow, items)
			for i := range got {
				for j := range i {
					if overlap := got[i].Intersect(got[j]); !overlap.Empty() {
						t.Fatalf("flow %d round %d: items %d at %+v and %d at %+v overlap", flow, round, j, got[j], i, got[i])
					}
				}
			}
			if want := gridReferencePlacement(lines, flow, items); !slices.Equal(got, want) {
				t.Fatalf("flow %d round %d, %d lines, spans %v:\nplaced    %v\nreference %v", flow, round, lines, gridSpans(items), got, want)
			}
		}
	}
}

func TestGridItemReachingPastTheExplicitTracksWidensTheGridForEveryItem(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flow  ui.GridAutoFlow
		items []ui.Style
		want  []ui.Rect
	}{
		{"a span wider than a 2-column grid", ui.GridFlowRow, []ui.Style{{}, {}, {}, {ColSpan: 3}},
			[]ui.Rect{{X: 0, Y: 0, W: 1, H: 1}, {X: 1, Y: 0, W: 1, H: 1}, {X: 2, Y: 0, W: 1, H: 1}, {X: 0, Y: 1, W: 3, H: 1}}},
		{"a span taller than a 2-row grid", ui.GridFlowColumn, []ui.Style{{}, {}, {}, {RowSpan: 3}},
			[]ui.Rect{{X: 0, Y: 0, W: 1, H: 1}, {X: 0, Y: 1, W: 1, H: 1}, {X: 0, Y: 2, W: 1, H: 1}, {X: 1, Y: 0, W: 1, H: 3}}},
		{"a column beyond a 2-column grid", ui.GridFlowRow, []ui.Style{{}, {}, {}, {GridColumn: 4}},
			[]ui.Rect{{X: 0, Y: 0, W: 1, H: 1}, {X: 1, Y: 0, W: 1, H: 1}, {X: 2, Y: 0, W: 1, H: 1}, {X: 3, Y: 0, W: 1, H: 1}}},
		{"a row beyond a 2-row grid", ui.GridFlowColumn, []ui.Style{{}, {}, {}, {GridRow: 4}},
			[]ui.Rect{{X: 0, Y: 0, W: 1, H: 1}, {X: 0, Y: 1, W: 1, H: 1}, {X: 0, Y: 2, W: 1, H: 1}, {X: 0, Y: 3, W: 1, H: 1}}},
	} {
		if got := renderGridOfCells(t, 2, tc.flow, tc.items); !slices.Equal(got, tc.want) {
			t.Errorf("%s: cells (x=column, y=row) = %v, want %v: the grid has the extra track from the first item on", tc.name, got, tc.want)
		}
	}
}

func TestGridTrackSizingFunctions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		width   int
		columns []ui.GridTrack
		want    []ui.Rect
	}{
		{"fixed tracks keep their size", 50, ui.Tracks(ui.TrackCells(5), ui.TrackCells(10)),
			[]ui.Rect{{X: 0, W: 5, H: 1}, {X: 6, W: 10, H: 1}}},
		{"percent and minmax tracks resolve against the grid width", 50,
			ui.Tracks(ui.TrackPct(20), ui.MinMax(ui.TrackPct(10), ui.TrackPct(30)), ui.MinMax(ui.TrackAuto(), ui.TrackAuto())),
			[]ui.Rect{{X: 0, W: 10, H: 1}, {X: 11, W: 15, H: 1}, {X: 27, W: 23, H: 1}}},
		{"empty auto tracks share the width", 50, ui.Tracks(ui.TrackAuto(), ui.TrackAuto()),
			[]ui.Rect{{X: 0, W: 25, H: 1}, {X: 26, W: 24, H: 1}}},
		{"fr tracks split what fixed tracks leave", 36, ui.Tracks(ui.TrackCells(5), ui.Fr(1), ui.Fr(2)),
			[]ui.Rect{{X: 0, W: 5, H: 1}, {X: 6, W: 10, H: 1}, {X: 17, W: 19, H: 1}}},
		{"fr weights summing below one take only their share", 41, ui.Tracks(ui.Fr(0.25), ui.Fr(0.25)),
			[]ui.Rect{{X: 0, W: 10, H: 1}, {X: 11, W: 10, H: 1}}},
		{"a minmax minimum holds against an fr sibling", 15, ui.Tracks(ui.MinMax(ui.TrackCells(10), ui.Fr(1)), ui.Fr(1)),
			[]ui.Rect{{X: 0, W: 10, H: 1}, {X: 11, W: 4, H: 1}}},
		{"a minmax with an fr maximum grows like an fr track", 41, ui.Tracks(ui.MinMax(ui.TrackCells(10), ui.Fr(1)), ui.Fr(1)),
			[]ui.Rect{{X: 0, W: 20, H: 1}, {X: 21, W: 20, H: 1}}},
	} {
		refs := newGridRefs(len(tc.columns))
		utils.Render(t, ui.Grid(ui.Props{Style: ui.Style{
			GridTemplateColumns: tc.columns,
			GridTemplateRows:    ui.Tracks(ui.TrackCells(1)),
			ColGap:              1,
			Width:               ui.Cells(tc.width),
			Height:              ui.Cells(1),
		}}, gridBoxes(refs, make([]ui.Style, len(refs)))...), utils.WithSize(tc.width, 1))
		if got := gridRects(refs); !slices.Equal(got, tc.want) {
			t.Errorf("%s: one stretched item per column of a %d-cell grid = %v, want %v", tc.name, tc.width, got, tc.want)
		}
	}
}

func TestGridAutoTracksFitTheirContentThenShareTheRest(t *testing.T) {
	refs := newGridRefs(2)
	utils.Render(t, ui.Grid(ui.Props{Style: ui.Style{GridTemplateColumns: ui.Tracks(ui.TrackAuto(), ui.TrackAuto()), JustifyItems: ui.AlignStart, Width: ui.Cells(30)}},
		ui.TextProps("aaaaaaaa", ui.Props{Ref: refs[0]}),
		ui.TextProps("bb", ui.Props{Ref: refs[1]}),
	), utils.WithSize(30, 2))
	want := []ui.Rect{{X: 0, W: 8, H: 1}, {X: 18, W: 2, H: 1}}
	if got := gridRects(refs); !slices.Equal(got, want) {
		t.Fatalf("start-justified texts in two auto columns of 30 cells = %v, want %v (tracks of 8+10 and 2+10 cells)", got, want)
	}
}

func TestGridSpanningItemGrowsTheAutoTracksItCrosses(t *testing.T) {
	grid := &ui.Ref[*ui.HostNode]{}
	refs := newGridRefs(2)
	utils.Render(t, ui.Col(ui.Props{Style: ui.Style{AlignItems: ui.AlignStart}},
		ui.Grid(ui.Props{Ref: grid, Style: ui.Style{GridTemplateColumns: ui.Tracks(ui.TrackAuto(), ui.TrackAuto(), ui.TrackCells(3))}},
			ui.TextProps("0123456789", ui.Props{Ref: refs[0], Style: ui.Style{ColSpan: 2}}),
			ui.TextProps("x", ui.Props{Ref: refs[1]}),
		)), utils.WithSize(40, 3))
	if got := grid.Current.Rect().W; got != 13 {
		t.Errorf("auto-width grid = %d wide, want 13 (two 5-cell auto tracks and a 3-cell track)", got)
	}
	want := []ui.Rect{{X: 0, W: 10, H: 1}, {X: 10, W: 3, H: 1}}
	if got := gridRects(refs); !slices.Equal(got, want) {
		t.Errorf("[10-cell text spanning two auto columns, text in the fixed column] = %v, want %v", got, want)
	}
}

func TestGridFrRowsSizeToTheirContentInAnAutoHeightGrid(t *testing.T) {
	grid := &ui.Ref[*ui.HostNode]{}
	refs := newGridRefs(2)
	utils.Render(t, ui.Col(ui.Props{Style: ui.Style{AlignItems: ui.AlignStart}},
		ui.Grid(ui.Props{Ref: grid, Style: ui.Style{GridTemplateRows: ui.Tracks(ui.Fr(1), ui.Fr(2))}},
			ui.TextProps("a\nb", ui.Props{Ref: refs[0]}),
			ui.TextProps("c", ui.Props{Ref: refs[1]}),
		)), utils.WithSize(10, 10))
	if got := grid.Current.Rect().H; got != 6 {
		t.Errorf("auto-height grid with 1fr and 2fr rows = %d tall, want 6 (the 2-line item sets 1fr to 2 cells)", got)
	}
	want := []ui.Rect{{X: 0, Y: 0, W: 1, H: 2}, {X: 0, Y: 2, W: 1, H: 4}}
	if got := gridRects(refs); !slices.Equal(got, want) {
		t.Errorf("items in the fr rows = %v, want %v", got, want)
	}
}

func TestGridAutoTracksUseTheAutoTrackSize(t *testing.T) {
	for _, tc := range []struct {
		name  string
		style ui.Style
		want  []ui.Rect
	}{
		{"implicit rows use GridAutoRows", ui.Style{GridTemplateColumns: ui.Repeat(2, ui.TrackCells(3)), GridAutoRows: ui.TrackCells(2)},
			[]ui.Rect{{X: 0, Y: 0, W: 3, H: 2}, {X: 3, Y: 0, W: 3, H: 2}, {X: 0, Y: 2, W: 3, H: 2}}},
		{"implicit columns use GridAutoColumns", ui.Style{GridTemplateRows: ui.Repeat(2, ui.TrackCells(1)), GridAutoColumns: ui.TrackCells(4), GridAutoFlow: ui.GridFlowColumn},
			[]ui.Rect{{X: 0, Y: 0, W: 4, H: 1}, {X: 0, Y: 1, W: 4, H: 1}, {X: 4, Y: 0, W: 4, H: 1}}},
	} {
		refs := newGridRefs(3)
		style := tc.style
		style.Width, style.Height = ui.Cells(20), ui.Cells(10)
		utils.Render(t, ui.Grid(ui.Props{Style: style}, gridBoxes(refs, make([]ui.Style, 3))...), utils.WithSize(20, 10))
		if got := gridRects(refs); !slices.Equal(got, tc.want) {
			t.Errorf("%s: three items = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestGridGapsSeparateTracks(t *testing.T) {
	cell := func(x, y int) ui.Rect { return ui.Rect{X: x, Y: y, W: 3, H: 1} }
	for _, tc := range []struct {
		name string
		gaps ui.Style
		want []ui.Rect
	}{
		{"Gap sets both axes", ui.Style{Gap: 1}, []ui.Rect{cell(0, 0), cell(4, 0), cell(0, 2), cell(4, 2)}},
		{"ColGap and RowGap set each axis", ui.Style{ColGap: 2, RowGap: 0}, []ui.Rect{cell(0, 0), cell(5, 0), cell(0, 1), cell(5, 1)}},
		{"RowGap overrides Gap on its axis only", ui.Style{Gap: 1, RowGap: 3}, []ui.Rect{cell(0, 0), cell(4, 0), cell(0, 4), cell(4, 4)}},
	} {
		refs := newGridRefs(4)
		style := tc.gaps
		style.GridTemplateColumns = ui.Repeat(2, ui.TrackCells(3))
		style.GridAutoRows = ui.TrackCells(1)
		style.Width, style.Height = ui.Cells(20), ui.Cells(10)
		utils.Render(t, ui.Grid(ui.Props{Style: style}, gridBoxes(refs, make([]ui.Style, 4))...), utils.WithSize(20, 10))
		if got := gridRects(refs); !slices.Equal(got, tc.want) {
			t.Errorf("%s: 2x2 grid of 3x1 cells = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestGridJustifyAndAlignPlaceAnItemInItsCell(t *testing.T) {
	for _, tc := range []struct {
		name      string
		container ui.Style
		item      ui.Style
		want      ui.Rect
	}{
		{"stretch by default", ui.Style{}, ui.Style{}, ui.Rect{W: 10, H: 5}},
		{"JustifySelf start", ui.Style{}, ui.Style{JustifySelf: ui.AlignStart}, ui.Rect{W: 2, H: 5}},
		{"JustifySelf center", ui.Style{}, ui.Style{JustifySelf: ui.AlignCenter}, ui.Rect{X: 4, W: 2, H: 5}},
		{"JustifySelf end", ui.Style{}, ui.Style{JustifySelf: ui.AlignEnd}, ui.Rect{X: 8, W: 2, H: 5}},
		{"AlignSelf start", ui.Style{}, ui.Style{AlignSelf: ui.AlignStart}, ui.Rect{W: 10, H: 1}},
		{"AlignSelf center", ui.Style{}, ui.Style{AlignSelf: ui.AlignCenter}, ui.Rect{Y: 2, W: 10, H: 1}},
		{"AlignSelf end", ui.Style{}, ui.Style{AlignSelf: ui.AlignEnd}, ui.Rect{Y: 4, W: 10, H: 1}},
		{"JustifyItems center applies to every item", ui.Style{JustifyItems: ui.AlignCenter}, ui.Style{}, ui.Rect{X: 4, W: 2, H: 5}},
		{"JustifySelf stretch overrides JustifyItems", ui.Style{JustifyItems: ui.AlignCenter}, ui.Style{JustifySelf: ui.AlignStretch}, ui.Rect{W: 10, H: 5}},
		{"margins inset a stretched item", ui.Style{}, ui.Style{Margin: ui.PadTRBL(1, 2, 0, 3)}, ui.Rect{X: 3, Y: 1, W: 5, H: 4}},
		{"margins offset a centered item", ui.Style{}, ui.Style{JustifySelf: ui.AlignCenter, Margin: ui.PadTRBL(0, 2, 0, 3)}, ui.Rect{X: 4, W: 2, H: 5}},
		{"the end margin keeps an end-aligned item off the edge", ui.Style{}, ui.Style{JustifySelf: ui.AlignEnd, Margin: ui.PadTRBL(0, 2, 0, 3)}, ui.Rect{X: 6, W: 2, H: 5}},
	} {
		ref := &ui.Ref[*ui.HostNode]{}
		container := tc.container
		container.GridTemplateColumns = ui.Tracks(ui.TrackCells(10))
		container.GridTemplateRows = ui.Tracks(ui.TrackCells(5))
		utils.Render(t, ui.Grid(ui.Props{Style: container}, ui.TextProps("ab", ui.Props{Ref: ref, Style: tc.item})), utils.WithSize(20, 10))
		if got := ref.Current.Rect(); got != tc.want {
			t.Errorf("%s: text in a 10x5 cell = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestGridItemSizesResolveAgainstTheirCell(t *testing.T) {
	for _, tc := range []struct {
		name string
		item ui.Style
		want ui.Rect
	}{
		{"percent sizes", ui.Style{Width: ui.Pct(50), Height: ui.Pct(30)}, ui.Rect{W: 10, H: 3}},
		{"fixed sizes", ui.Style{Width: ui.Cells(4), Height: ui.Cells(2)}, ui.Rect{W: 4, H: 2}},
		{"MinWidth raises a fixed width", ui.Style{Width: ui.Cells(4), MinWidth: 6}, ui.Rect{W: 6, H: 10}},
		{"MaxWidth and MaxHeight cap a stretched item", ui.Style{MaxWidth: 5, MaxHeight: 3}, ui.Rect{W: 5, H: 3}},
	} {
		ref := &ui.Ref[*ui.HostNode]{}
		utils.Render(t, ui.Grid(ui.Props{Style: ui.Style{GridTemplateColumns: ui.Tracks(ui.TrackCells(20)), GridTemplateRows: ui.Tracks(ui.TrackCells(10))}},
			ui.Box(ui.Props{Ref: ref, Style: tc.item})), utils.WithSize(30, 15))
		if got := ref.Current.Rect(); got != tc.want {
			t.Errorf("%s: item in a 20x10 cell = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestGridPercentHeightItemSizesItsAutoRowByContent(t *testing.T) {
	refs := newGridRefs(2)
	utils.Render(t, ui.Grid(ui.Props{Style: ui.Style{GridTemplateColumns: ui.Tracks(ui.TrackCells(10)), GridAutoRows: ui.TrackAuto()}},
		ui.TextProps("a\nb\nc\nd", ui.Props{Ref: refs[0], Style: ui.Style{Height: ui.Pct(50)}}),
		ui.TextProps("after", ui.Props{Ref: refs[1], Style: ui.Style{AlignSelf: ui.AlignStart}}),
	), utils.WithSize(10, 20))
	want := []ui.Rect{{W: 10, H: 2}, {Y: 4, W: 10, H: 1}}
	if got := gridRects(refs); !slices.Equal(got, want) {
		t.Fatalf("[4-line text at 50%% height, next row] = %v, want %v (its row sized to 4 lines, the item to half of it)", got, want)
	}
}

func TestGridScrollOffsetsItsItems(t *testing.T) {
	grid := &ui.Ref[*ui.HostNode]{}
	refs := newGridRefs(12)
	h := utils.Render(t, ui.Grid(ui.Props{Ref: grid, ScrollX: 5, ScrollY: 2, Style: ui.Style{
		GridTemplateColumns: ui.Repeat(4, ui.TrackCells(5)),
		GridAutoRows:        ui.TrackCells(2),
		Overflow:            ui.OverflowScroll,
		Width:               ui.Cells(10),
		Height:              ui.Cells(4),
	}}, gridTexts(refs)...), utils.WithSize(10, 4))
	if got := refs[0].Current.Rect(); got != (ui.Rect{X: -5, Y: -2, W: 5, H: 2}) {
		t.Errorf("first item = %+v, want it scrolled up and left by one track each", got)
	}
	if got := refs[5].Current.Rect(); got != (ui.Rect{X: 0, Y: 0, W: 5, H: 2}) {
		t.Errorf("item in row 2, column 2 = %+v, want the scrollport origin", got)
	}
	if got := h.PlainText(); got != "5    6    \n          \n9    10   \n          " {
		t.Errorf("screen = %q, want items 5, 6, 9 and 10", got)
	}
	n := grid.Current
	if n.ContentWidth() != 20 || n.ContentHeight() != 6 || n.MaxScrollX() != 10 || n.MaxScrollY() != 2 {
		t.Errorf("content %dx%d, max scroll (%d,%d); want 20x6 and (10,2)", n.ContentWidth(), n.ContentHeight(), n.MaxScrollX(), n.MaxScrollY())
	}
}

func TestEmptyGridKeepsItsExplicitTrackSize(t *testing.T) {
	ref := &ui.Ref[*ui.HostNode]{}
	utils.Render(t, ui.Col(ui.Props{Style: ui.Style{AlignItems: ui.AlignStart}},
		ui.Grid(ui.Props{Ref: ref, Style: ui.Style{GridTemplateColumns: ui.Tracks(ui.TrackCells(5)), GridTemplateRows: ui.Tracks(ui.TrackCells(2))}}),
	), utils.WithSize(20, 5))
	if got := ref.Current.Rect(); got != (ui.Rect{W: 5, H: 2}) {
		t.Fatalf("an auto-sized grid without items is at %+v, want the 5x2 of its explicit tracks", got)
	}
}

func TestGridHugeLinesAndSpansAreClampedToTheTrackLimit(t *testing.T) {
	grid := &ui.Ref[*ui.HostNode]{}
	refs := newGridRefs(3)
	utils.Render(t, ui.Grid(ui.Props{Ref: grid, Style: ui.Style{GridAutoColumns: ui.TrackCells(1), GridAutoRows: ui.TrackCells(1), Width: ui.Cells(20), Height: ui.Cells(5)}},
		gridBoxes(refs, []ui.Style{
			{GridColumn: math.MaxInt, GridRow: 1},
			{GridRow: 2, ColSpan: math.MaxInt},
			{GridColumn: 1, GridRow: 3, RowSpan: math.MaxInt},
		})...), utils.WithSize(20, 5))
	want := []ui.Rect{
		{X: gridTrackLimit - 1, Y: 0, W: 1, H: 1},
		{X: 0, Y: 1, W: gridTrackLimit, H: 1},
		{X: 0, Y: 2, W: 1, H: gridTrackLimit - 2},
	}
	if got := gridRects(refs); !slices.Equal(got, want) {
		t.Errorf("[the largest column, the largest column span, the largest row span] on 1-cell tracks = %v, want %v", got, want)
	}
	if g := grid.Current; g.ContentWidth() != gridTrackLimit || g.ContentHeight() != gridTrackLimit {
		t.Errorf("implicit grid = %dx%d cells of 1-cell tracks, want %d per axis", g.ContentWidth(), g.ContentHeight(), gridTrackLimit)
	}
}

func TestHugeGridSpansPlaceQuicklyInBoundedMemory(t *testing.T) {
	pinned := ui.Style{GridColumn: 1 << 30, GridRow: 1 << 30}
	huge := ui.Style{ColSpan: 1 << 30, RowSpan: 1 << 30}
	for _, tc := range []struct {
		name  string
		flow  ui.GridAutoFlow
		items []ui.Style
	}{
		{"around a pinned item", ui.GridFlowRow, []ui.Style{pinned, huge}},
		{"several huge items", ui.GridFlowRow, []ui.Style{huge, huge, huge}},
		{"column flow", ui.GridFlowColumn, []ui.Style{pinned, huge, huge}},
	} {
		refs := newGridRefs(len(tc.items))
		el := ui.Grid(ui.Props{Style: ui.Style{GridAutoFlow: tc.flow, GridAutoColumns: ui.TrackCells(1), GridAutoRows: ui.TrackCells(1), Width: ui.Cells(80), Height: ui.Cells(24)}},
			gridBoxes(refs, tc.items)...)
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		gridFinishesWithin(t, 5*time.Second, tc.name, func() { utils.Render(t, el, utils.WithSize(80, 24)) })
		runtime.ReadMemStats(&after)
		if grown := after.TotalAlloc - before.TotalAlloc; grown > 16<<20 {
			t.Errorf("%s: rendering allocated %d MiB", tc.name, grown>>20)
		}
		for i, r := range gridRects(refs) {
			if r.X+r.W > gridTrackLimit || r.Y+r.H > gridTrackLimit {
				t.Errorf("%s: item %d covers %+v, past the %d-track limit", tc.name, i, r, gridTrackLimit)
			}
		}
	}
}

type gridAlignmentScenario struct {
	grid, explicit, rowLocked, columnLocked, spanning, absolute *ui.Ref[*ui.HostNode]
}

// renderGridAlignmentScenario renders an auto-sized grid with percent, minmax and auto columns
// and minmax and auto rows; it resolves to columns of 7, 10 and 16 cells and rows of 3, 1 and 3
// cells, with one-cell gaps.
func renderGridAlignmentScenario(t *testing.T) gridAlignmentScenario {
	t.Helper()
	refs := newGridRefs(6)
	sc := gridAlignmentScenario{refs[0], refs[1], refs[2], refs[3], refs[4], refs[5]}
	utils.Render(t, ui.Col(ui.Props{Style: ui.Style{AlignItems: ui.AlignStart, Width: ui.Cells(50), Height: ui.Cells(30)}},
		ui.Grid(ui.Props{Ref: sc.grid, Style: ui.Style{
			GridTemplateColumns: ui.Tracks(ui.TrackPct(20), ui.MinMax(ui.TrackPct(10), ui.TrackPct(30)), ui.MinMax(ui.TrackAuto(), ui.TrackAuto())),
			GridTemplateRows:    ui.Tracks(ui.MinMax(ui.TrackCells(2), ui.TrackCells(4)), ui.TrackAuto()),
			JustifyItems:        ui.AlignCenter,
			AlignItems:          ui.AlignEnd,
			ColGap:              1,
			RowGap:              1,
		}},
			ui.TextProps("explicit", ui.Props{Ref: sc.explicit, Style: ui.Style{GridColumn: 3, GridRow: 1, JustifySelf: ui.AlignEnd, AlignSelf: ui.AlignCenter}}),
			ui.TextProps("rowlock", ui.Props{Ref: sc.rowLocked, Style: ui.Style{GridRow: 2, Width: ui.Cells(4), Height: ui.Cells(1)}}),
			ui.TextProps("collock", ui.Props{Ref: sc.columnLocked, Style: ui.Style{GridColumn: 1, Width: ui.Cells(4), Height: ui.Cells(1)}}),
			ui.TextProps("wide spanning content across columns", ui.Props{Ref: sc.spanning, Style: ui.Style{ColSpan: 2, GridColumn: 1, GridRow: 3}}),
			ui.Box(ui.Props{Ref: sc.absolute, Style: ui.Style{Position: ui.PositionAbsolute, Left: ui.Int(1), Top: ui.Int(1), Width: ui.Cells(5), Height: ui.Cells(2)}}),
		),
	), utils.WithSize(50, 30))
	return sc
}

// renderGridOfCells renders items into a grid of one-cell tracks with the given number of
// explicit columns (row flow) or rows (column flow) and returns each item's cell area, with
// X as the column and Y as the row.
func renderGridOfCells(t *testing.T, lines int, flow ui.GridAutoFlow, items []ui.Style) []ui.Rect {
	t.Helper()
	style := ui.Style{GridAutoFlow: flow, GridAutoColumns: ui.TrackCells(1), GridAutoRows: ui.TrackCells(1)}
	if flow.IsColumn() {
		style.GridTemplateRows = ui.Repeat(lines, ui.TrackCells(1))
	} else {
		style.GridTemplateColumns = ui.Repeat(lines, ui.TrackCells(1))
	}
	refs := newGridRefs(len(items))
	utils.Render(t, ui.Grid(ui.Props{Style: style}, gridBoxes(refs, items)...), utils.WithSize(60, 60))
	return gridRects(refs)
}

// gridReferencePlacement places auto-positioned items the way CSS Grid auto-placement does when
// no span exceeds the explicit lines: in order, each item takes the first position at or after
// the cursor (or from the start of the grid when dense) whose cells are all free, scanning along
// the lines and wrapping to the next one; the cursor then moves to the end of the item.
func gridReferencePlacement(lines int, flow ui.GridAutoFlow, items []ui.Style) []ui.Rect {
	taken := map[[2]int]bool{}
	free := func(r ui.Rect) bool {
		for x := r.X; x < r.X+r.W; x++ {
			for y := r.Y; y < r.Y+r.H; y++ {
				if taken[[2]int{x, y}] {
					return false
				}
			}
		}
		return true
	}
	out := make([]ui.Rect, len(items))
	line, pos := 0, 0
	for i, it := range items {
		if flow.IsDense() {
			line, pos = 0, 0
		}
		for {
			area := ui.Rect{X: pos, Y: line, W: it.ColSpan, H: it.RowSpan}
			across := it.ColSpan
			if flow.IsColumn() {
				area = ui.Rect{X: line, Y: pos, W: it.ColSpan, H: it.RowSpan}
				across = it.RowSpan
			}
			if pos+across > lines {
				line, pos = line+1, 0
				continue
			}
			if free(area) {
				out[i] = area
				pos += across
				break
			}
			pos++
		}
		for x := out[i].X; x < out[i].X+out[i].W; x++ {
			for y := out[i].Y; y < out[i].Y+out[i].H; y++ {
				taken[[2]int{x, y}] = true
			}
		}
	}
	return out
}

func gridSpans(items []ui.Style) []string {
	spans := make([]string, len(items))
	for i, it := range items {
		spans[i] = fmt.Sprintf("%dx%d", it.ColSpan, it.RowSpan)
	}
	return spans
}

func newGridRefs(n int) []*ui.Ref[*ui.HostNode] {
	refs := make([]*ui.Ref[*ui.HostNode], n)
	for i := range refs {
		refs[i] = &ui.Ref[*ui.HostNode]{}
	}
	return refs
}

func gridBoxes(refs []*ui.Ref[*ui.HostNode], styles []ui.Style) []ui.Node {
	kids := make([]ui.Node, len(styles))
	for i, s := range styles {
		kids[i] = ui.Box(ui.Props{Ref: refs[i], Style: s})
	}
	return kids
}

func gridTexts(refs []*ui.Ref[*ui.HostNode]) []ui.Node {
	kids := make([]ui.Node, len(refs))
	for i, r := range refs {
		kids[i] = ui.TextProps(fmt.Sprint(i), ui.Props{Ref: r})
	}
	return kids
}

func gridRects(refs []*ui.Ref[*ui.HostNode]) []ui.Rect {
	rects := make([]ui.Rect, len(refs))
	for i, r := range refs {
		rects[i] = r.Current.Rect()
	}
	return rects
}

func gridFinishesWithin(t *testing.T, limit time.Duration, what string, fn func()) {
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

// gridTrackLimit is the number of tracks per axis an implicit grid is clamped to.
const gridTrackLimit = 10000
