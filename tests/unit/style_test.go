package matrix_test

import (
	"reflect"
	"slices"
	"testing"

	ui "github.com/nickheyer/matrix"
)

func TestStyleEqualComparesEveryField(t *testing.T) {
	a := styleWithEveryField(t, 1)
	if !a.Equal(styleWithEveryField(t, 1)) {
		t.Fatal("two styles built from the same values are not Equal")
	}
	for i := range reflect.TypeFor[ui.Style]().NumField() {
		b := styleWithEveryField(t, 1)
		field := reflect.ValueOf(&b).Elem().Field(i)
		if field.Kind() == reflect.Bool {
			field.SetBool(false)
		} else {
			field.Set(styleFieldValue(t, i, 2))
		}
		if a.Equal(b) || b.Equal(a) {
			t.Errorf("styles that differ only in %s are Equal", reflect.TypeFor[ui.Style]().Field(i).Name)
		}
	}
}

func TestStyleEqualComparesGridTemplatesByContent(t *testing.T) {
	cases := []struct {
		name string
		a, b []ui.GridTrack
		want bool
	}{
		{"the same tracks in separate slices", ui.Tracks(ui.Fr(1), ui.TrackCells(4)), ui.Tracks(ui.Fr(1), ui.TrackCells(4)), true},
		{"no template and an empty template", nil, ui.Tracks(), true},
		{"a different order", ui.Tracks(ui.Fr(1), ui.TrackCells(4)), ui.Tracks(ui.TrackCells(4), ui.Fr(1)), false},
		{"one track more", ui.Tracks(ui.Fr(1)), ui.Tracks(ui.Fr(1), ui.Fr(1)), false},
	}
	for _, tc := range cases {
		if got := (ui.Style{GridTemplateColumns: tc.a}).Equal(ui.Style{GridTemplateColumns: tc.b}); got != tc.want {
			t.Errorf("column templates, %s: Equal = %v, want %v", tc.name, got, tc.want)
		}
		if got := (ui.Style{GridTemplateRows: tc.a}).Equal(ui.Style{GridTemplateRows: tc.b}); got != tc.want {
			t.Errorf("row templates, %s: Equal = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestStyleMergeOverridesEachPropertyOnItsOwn(t *testing.T) {
	typ := reflect.TypeFor[ui.Style]()
	for i := range typ.NumField() {
		var only ui.Style
		reflect.ValueOf(&only).Elem().Field(i).Set(styleFieldValue(t, i, 2))

		if got := (ui.Style{}).Merge(only); !reflect.DeepEqual(got, only) {
			t.Errorf("merging only %s into an empty style gives\n%+v\nwant\n%+v", typ.Field(i).Name, got, only)
		}

		want := styleWithEveryField(t, 1)
		reflect.ValueOf(&want).Elem().Field(i).Set(styleFieldValue(t, i, 2))
		if got := styleWithEveryField(t, 1).Merge(only); !reflect.DeepEqual(got, want) {
			t.Errorf("merging only %s over a full style gives\n%+v\nwant\n%+v", typ.Field(i).Name, got, want)
		}
	}
}

func TestStyleMergeKeepsTheBaseWhereTheOverrideIsUnset(t *testing.T) {
	base := styleWithEveryField(t, 1)
	if got := base.Merge(ui.Style{}); !reflect.DeepEqual(got, base) {
		t.Fatalf("merging an empty style changed the base:\n%+v\nwant\n%+v", got, base)
	}
}

func TestStyleMergeTakesValuesThatAreSetToNothing(t *testing.T) {
	base := ui.Style{Top: ui.Int(5), FG: ui.RGB(200, 0, 0), Attrs: ui.AttrBold}
	got := base.Merge(ui.Style{Top: ui.Int(0), FG: ui.DefaultColor, Attrs: ui.AttrItalic})
	if got.Top != ui.Int(0) {
		t.Errorf("an inset explicitly set to 0 did not override: Top = %+v", got.Top)
	}
	if got.FG != ui.DefaultColor {
		t.Errorf("the terminal's default color did not override: FG = %v", got.FG)
	}
	if got.Attrs != ui.AttrItalic {
		t.Errorf("Attrs = %v, want the override's attributes alone (italic)", got.Attrs)
	}
}

func TestDimensionResolvesAgainstTheParentExtent(t *testing.T) {
	cases := []struct {
		name     string
		d        ui.Dimension
		parent   int
		want     int
		definite bool
	}{
		{"cells ignore the parent", ui.Cells(12), 80, 12, true},
		{"negative cells are no cells", ui.Cells(-3), 80, 0, true},
		{"half of the parent", ui.Pct(50), 80, 40, true},
		{"a percentage rounds down", ui.Pct(55), 10, 5, true},
		{"more than the parent", ui.Pct(150), 20, 30, true},
		{"a negative percentage is nothing", ui.Pct(-10), 80, 0, true},
		{"a percentage of an unknown parent", ui.Pct(50), 0, 0, true},
		{"a percentage of a negative parent", ui.Pct(50), -8, 0, true},
		{"auto", ui.Auto(), 80, 0, false},
		{"the zero value is auto", ui.Dimension{}, 80, 0, false},
	}
	for _, tc := range cases {
		got, definite := tc.d.Resolve(tc.parent)
		if got != tc.want || definite != tc.definite {
			t.Errorf("%s: Resolve(%d) = (%d, %v), want (%d, %v)", tc.name, tc.parent, got, definite, tc.want, tc.definite)
		}
		if tc.d.IsAuto() == tc.definite {
			t.Errorf("%s: IsAuto() = %v for a dimension that resolves=%v", tc.name, tc.d.IsAuto(), tc.definite)
		}
	}
}

func TestEdgesConstructorsAssignSidesInCSSOrder(t *testing.T) {
	if got, want := ui.Pad(3), (ui.Edges{Top: 3, Right: 3, Bottom: 3, Left: 3}); got != want {
		t.Errorf("Pad(3) = %+v, want %+v", got, want)
	}
	if got, want := ui.PadXY(4, 1), (ui.Edges{Top: 1, Right: 4, Bottom: 1, Left: 4}); got != want {
		t.Errorf("PadXY(4, 1) = %+v, want %+v", got, want)
	}
	e := ui.PadTRBL(1, 2, 3, 4)
	if want := (ui.Edges{Top: 1, Right: 2, Bottom: 3, Left: 4}); e != want {
		t.Errorf("PadTRBL(1, 2, 3, 4) = %+v, want %+v", e, want)
	}
	if e.Horizontal() != 6 || e.Vertical() != 4 {
		t.Errorf("%+v: Horizontal()=%d Vertical()=%d, want 6 and 4", e, e.Horizontal(), e.Vertical())
	}
}

func TestIntMarksAnInsetAsSet(t *testing.T) {
	if got := ui.Int(0); !got.Set || got.Val != 0 {
		t.Errorf("Int(0) = %+v, want a set 0", got)
	}
	if got := ui.Int(-7); !got.Set || got.Val != -7 {
		t.Errorf("Int(-7) = %+v, want a set -7", got)
	}
	if (ui.OptInt{}).Set {
		t.Error("the zero OptInt is set")
	}
}

func TestAlignOrDefaultReplacesOnlyAuto(t *testing.T) {
	if got := ui.AlignAuto.OrDefault(ui.AlignCenter); got != ui.AlignCenter {
		t.Errorf("AlignAuto.OrDefault(AlignCenter) = %v, want AlignCenter", got)
	}
	for _, a := range []ui.AlignItems{ui.AlignStretch, ui.AlignStart, ui.AlignCenter, ui.AlignEnd} {
		if got := a.OrDefault(ui.AlignEnd); got != a {
			t.Errorf("%v.OrDefault(AlignEnd) = %v, want it unchanged", a, got)
		}
	}
}

func TestTextAttrHasNeedsEveryRequestedFlag(t *testing.T) {
	attrs := ui.AttrBold | ui.AttrUnderline
	cases := []struct {
		flag ui.TextAttr
		want bool
	}{
		{ui.AttrBold, true},
		{ui.AttrUnderline, true},
		{ui.AttrBold | ui.AttrUnderline, true},
		{ui.AttrNone, true},
		{ui.AttrItalic, false},
		{ui.AttrBold | ui.AttrItalic, false},
	}
	for _, tc := range cases {
		if got := attrs.Has(tc.flag); got != tc.want {
			t.Errorf("(bold|underline).Has(%#x) = %v, want %v", uint16(tc.flag), got, tc.want)
		}
	}

	all := []ui.TextAttr{
		ui.AttrBold, ui.AttrDim, ui.AttrItalic, ui.AttrUnderline, ui.AttrCurlyUnderline,
		ui.AttrDottedUnderline, ui.AttrDashedUnderline, ui.AttrBlink, ui.AttrReverse, ui.AttrStrikethrough,
	}
	for i, a := range all {
		for j, b := range all {
			if a.Has(b) != (i == j) {
				t.Errorf("attribute %#x Has attribute %#x = %v: every attribute needs its own bit", uint16(a), uint16(b), a.Has(b))
			}
		}
	}
}

func TestBorderSidesDrawEverySideUnlessSomeAreNamed(t *testing.T) {
	cases := []struct {
		name                     string
		sides                    ui.BorderSides
		top, right, bottom, left bool
	}{
		{"all", ui.BorderAll, true, true, true, true},
		{"top", ui.BorderTop, true, false, false, false},
		{"right", ui.BorderRight, false, true, false, false},
		{"bottom", ui.BorderBottom, false, false, true, false},
		{"left", ui.BorderLeft, false, false, false, true},
		{"top and bottom", ui.BorderTop | ui.BorderBottom, true, false, true, false},
		{"all four named", ui.BorderTop | ui.BorderRight | ui.BorderBottom | ui.BorderLeft, true, true, true, true},
	}
	for _, tc := range cases {
		got := [4]bool{tc.sides.HasTop(), tc.sides.HasRight(), tc.sides.HasBottom(), tc.sides.HasLeft()}
		if want := [4]bool{tc.top, tc.right, tc.bottom, tc.left}; got != want {
			t.Errorf("%s: top/right/bottom/left = %v, want %v", tc.name, got, want)
		}
	}
}

func TestFlexDirectionReportsItsAxisAndOrder(t *testing.T) {
	cases := []struct {
		d            ui.FlexDirection
		row, reverse bool
	}{
		{ui.FlexColumn, false, false},
		{ui.FlexRow, true, false},
		{ui.FlexColumnReverse, false, true},
		{ui.FlexRowReverse, true, true},
	}
	for _, tc := range cases {
		if tc.d.IsRow() != tc.row || tc.d.IsReverse() != tc.reverse {
			t.Errorf("direction %d: IsRow()=%v IsReverse()=%v, want %v %v", tc.d, tc.d.IsRow(), tc.d.IsReverse(), tc.row, tc.reverse)
		}
	}
}

func TestGridAutoFlowReportsItsDirectionAndPacking(t *testing.T) {
	cases := []struct {
		f             ui.GridAutoFlow
		column, dense bool
	}{
		{ui.GridFlowRow, false, false},
		{ui.GridFlowColumn, true, false},
		{ui.GridFlowRowDense, false, true},
		{ui.GridFlowColumnDense, true, true},
	}
	for _, tc := range cases {
		if tc.f.IsColumn() != tc.column || tc.f.IsDense() != tc.dense {
			t.Errorf("flow %d: IsColumn()=%v IsDense()=%v, want %v %v", tc.f, tc.f.IsColumn(), tc.f.IsDense(), tc.column, tc.dense)
		}
	}
}

func TestGridTracksOfDifferentKindsOrSizesDiffer(t *testing.T) {
	tracks := map[string]ui.GridTrack{
		"auto":                 ui.TrackAuto(),
		"1 cell":               ui.TrackCells(1),
		"2 cells":              ui.TrackCells(2),
		"1%":                   ui.TrackPct(1),
		"1fr":                  ui.Fr(1),
		"2fr":                  ui.Fr(2),
		"minmax(1 cell, 1fr)":  ui.MinMax(ui.TrackCells(1), ui.Fr(1)),
		"minmax(1fr, 1 cell)":  ui.MinMax(ui.Fr(1), ui.TrackCells(1)),
		"minmax(2 cells, 1fr)": ui.MinMax(ui.TrackCells(2), ui.Fr(1)),
		"minmax(auto, 1fr)":    ui.MinMax(ui.TrackAuto(), ui.Fr(1)),
	}
	for a, ta := range tracks {
		for b, tb := range tracks {
			if (ta == tb) != (a == b) {
				t.Errorf("%s == %s is %v", a, b, ta == tb)
			}
		}
	}
	if ui.TrackAuto() != (ui.GridTrack{}) {
		t.Error("the zero GridTrack is not an auto track")
	}
}

func TestGridTrackSizesCannotBeNegative(t *testing.T) {
	if ui.TrackCells(-4) != ui.TrackCells(0) {
		t.Error("TrackCells(-4) is not a 0-cell track")
	}
	if ui.TrackPct(-10) != ui.TrackPct(0) {
		t.Error("TrackPct(-10) is not a 0% track")
	}
	if ui.Fr(-2) != ui.Fr(0) {
		t.Error("Fr(-2) is not a 0fr track")
	}
}

func TestRepeatExpandsTheTrackPattern(t *testing.T) {
	a, b := ui.Fr(1), ui.TrackCells(10)
	if got, want := ui.Repeat(3, a, b), ui.Tracks(a, b, a, b, a, b); !slices.Equal(got, want) {
		t.Errorf("Repeat(3, 1fr, 10 cells) = %v, want %v", got, want)
	}
	if got := ui.Repeat(1, a); !slices.Equal(got, ui.Tracks(a)) {
		t.Errorf("Repeat(1, 1fr) = %v, want the one track", got)
	}
	for name, got := range map[string][]ui.GridTrack{
		"a count of 0":     ui.Repeat(0, a, b),
		"a negative count": ui.Repeat(-2, a, b),
		"no tracks":        ui.Repeat(4),
	} {
		if got != nil {
			t.Errorf("Repeat with %s = %v, want no tracks", name, got)
		}
	}
}

func TestMouseShapeStringIsTheCSSCursorKeyword(t *testing.T) {
	names := map[ui.MouseShape]string{
		ui.MouseShapeAuto:       "auto",
		ui.MouseShapeDefault:    "default",
		ui.MouseShapePointer:    "pointer",
		ui.MouseShapeText:       "text",
		ui.MouseShapeCrosshair:  "crosshair",
		ui.MouseShapeMove:       "move",
		ui.MouseShapeGrab:       "grab",
		ui.MouseShapeGrabbing:   "grabbing",
		ui.MouseShapeResizeEW:   "ew-resize",
		ui.MouseShapeResizeNS:   "ns-resize",
		ui.MouseShapeNotAllowed: "not-allowed",
		ui.MouseShapeWait:       "wait",
		ui.MouseShapeProgress:   "progress",
		ui.MouseShapeHelp:       "help",
		ui.MouseShape(200):      "auto",
	}
	for shape, want := range names {
		if got := shape.String(); got != want {
			t.Errorf("MouseShape(%d).String() = %q, want %q", shape, got, want)
		}
	}
}

// styleWithEveryField returns a Style with every field set to its styleFieldValue for variant.
func styleWithEveryField(t *testing.T, variant int) ui.Style {
	t.Helper()
	var s ui.Style
	v := reflect.ValueOf(&s).Elem()
	for i := range v.NumField() {
		v.Field(i).Set(styleFieldValue(t, i, variant))
	}
	return s
}

// styleFieldValue returns a value Style.Merge treats as set for the i-th field of Style. Variants
// 1 and 2 give different values, except for bool fields, whose only set value is true.
func styleFieldValue(t *testing.T, i, variant int) reflect.Value {
	t.Helper()
	field := reflect.TypeFor[ui.Style]().Field(i)
	switch field.Type {
	case reflect.TypeFor[ui.Color]():
		return reflect.ValueOf(ui.RGB(uint8(40*variant), 20, 10))
	case reflect.TypeFor[ui.Dimension]():
		return reflect.ValueOf(ui.Cells(3 * variant))
	case reflect.TypeFor[ui.OptInt]():
		return reflect.ValueOf(ui.Int(5 * variant))
	case reflect.TypeFor[ui.Edges]():
		return reflect.ValueOf(ui.Pad(variant))
	case reflect.TypeFor[ui.GridTrack]():
		return reflect.ValueOf(ui.TrackCells(2 * variant))
	case reflect.TypeFor[[]ui.GridTrack]():
		return reflect.ValueOf(ui.Tracks(ui.TrackCells(2*variant), ui.Fr(1)))
	}
	v := reflect.New(field.Type).Elem()
	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(int64(variant))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(uint64(variant))
	case reflect.Float32, reflect.Float64:
		v.SetFloat(float64(variant) + 0.5)
	case reflect.String:
		v.SetString("value " + string(rune('0'+variant)))
	default:
		t.Fatalf("Style.%s has type %s, which this test does not know how to fill", field.Name, field.Type)
	}
	return v
}
