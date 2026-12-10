package style

import (
	"fmt"
	"reflect"
	"testing"
)

func TestStyleEqualCoversEveryField(t *testing.T) {
	a := fillTestStyle(1)
	if !a.Equal(a) {
		t.Fatal("populated Style not equal to itself")
	}
	b := fillTestStyle(1)
	if !a.Equal(b) {
		t.Fatal("two identically populated Styles should be equal")
	}

	typ := reflect.TypeFor[Style]()
	for i := range typ.NumField() {
		f := typ.Field(i)
		diff := fillTestStyle(1)
		mutateField(reflect.ValueOf(&diff).Elem().Field(i))
		if a.Equal(diff) {
			t.Errorf("Style.Equal ignored field %s (%s)", f.Name, f.Type)
		}
	}
}

func TestStyleMergeCoversEveryProperty(t *testing.T) {
	override := fillTestStyle(2)
	merged := (Style{}).Merge(override)
	if !merged.Equal(override) {
		t.Fatalf("Merge into zero Style differed from override:\n got: %+v\nwant: %+v", merged, override)
	}

	base := fillTestStyle(1)
	if got := base.Merge(Style{}); !got.Equal(base) {
		t.Fatal("Merge with zero override should preserve base")
	}
}

func TestRectOperations(t *testing.T) {
	r := Rect{X: 10, Y: 5, W: 20, H: 10}
	if r.Empty() || r.Right() != 30 || r.Bottom() != 15 {
		t.Fatalf("unexpected Rect metrics: %+v", r)
	}
	if !r.Contains(10, 5) || !r.Contains(29, 14) || r.Contains(30, 14) || r.Contains(10, 15) {
		t.Fatal("Rect.Contains failed boundary check")
	}
	if got := r.Intersect(Rect{X: 25, Y: 10, W: 10, H: 10}); got != (Rect{X: 25, Y: 10, W: 5, H: 5}) {
		t.Fatalf("Intersect = %+v", got)
	}
	if got := r.Intersect(Rect{X: 100, Y: 100, W: 5, H: 5}); !got.Empty() {
		t.Fatalf("disjoint Intersect = %+v, want empty", got)
	}
	if got := r.Union(Rect{X: 0, Y: 0, W: 5, H: 5}); got != (Rect{X: 0, Y: 0, W: 30, H: 15}) {
		t.Fatalf("Union = %+v", got)
	}
	if got := r.InsetAll(2); got != (Rect{X: 12, Y: 7, W: 16, H: 6}) {
		t.Fatalf("InsetAll(2) = %+v", got)
	}
	if got := r.Inset(Edges{Top: 1, Right: 2, Bottom: 3, Left: 4}); got != (Rect{X: 14, Y: 6, W: 14, H: 6}) {
		t.Fatalf("Inset = %+v", got)
	}
	if !(Rect{W: 0, H: 5}).Empty() || !(Rect{W: 5, H: -1}).Empty() {
		t.Fatal("zero or negative dimensions must be Empty")
	}
}

func TestStyleHelpersAndGridTracks(t *testing.T) {
	if got := AlignAuto.OrDefault(AlignCenter); got != AlignCenter {
		t.Fatalf("AlignAuto.OrDefault = %v, want AlignCenter", got)
	}
	if got := AlignStart.OrDefault(AlignCenter); got != AlignStart {
		t.Fatalf("AlignStart.OrDefault = %v, want AlignStart", got)
	}

	opt := Int(7)
	if !opt.Set || opt.Val != 7 {
		t.Fatalf("Int(7) = %+v", opt)
	}

	s := Style{Gap: 3, NoShrink: true}
	if s.EffectiveShrink() != 0 || (Style{}).EffectiveShrink() != 1 {
		t.Fatal("EffectiveShrink mismatch")
	}
	if s.EffectiveRowGap() != 3 || s.EffectiveColGap() != 3 {
		t.Fatal("EffectiveGap fallback mismatch")
	}
	s2 := Style{Gap: 3, RowGap: 5, ColGap: 7}
	if s2.EffectiveRowGap() != 5 || s2.EffectiveColGap() != 7 {
		t.Fatal("EffectiveGap explicit override mismatch")
	}
	if bi := (Style{Border: BorderSingle}).BorderInsets(); bi != (Edges{Top: 1, Right: 1, Bottom: 1, Left: 1}) {
		t.Fatalf("BorderInsets = %+v", bi)
	}

	rep := Repeat(3, Fr(1), TrackCells(10))
	if len(rep) != 6 || rep[0].Kind != TrackKindFr || rep[1].Value != 10 {
		t.Fatalf("Repeat unexpected: %+v", rep)
	}
	tracks := Tracks(TrackAuto(), TrackPct(50), MinMax(TrackCells(4), Fr(2)))
	if len(tracks) != 3 || tracks[1].Value != 50 || tracks[2].Kind != TrackKindMinMax {
		t.Fatalf("Tracks unexpected: %+v", tracks)
	}
}

func TestThemesAndLookup(t *testing.T) {
	all := AllThemes()
	if len(all) != 6 {
		t.Fatalf("AllThemes() len = %d, want 6", len(all))
	}
	if got := ThemeByName("TOKYO_NIGHT"); got == nil || got.Name != TokyoNight.Name {
		t.Fatalf("ThemeByName(TOKYO_NIGHT) = %v", got)
	}
	if got := ThemeByName("catppuccin-mocha"); got == nil || got.Name != CatppuccinMocha.Name {
		t.Fatalf("ThemeByName(catppuccin-mocha) = %v", got)
	}
	if got := ThemeByName("nonexistent"); got == nil || got.Name != TokyoNight.Name {
		t.Fatalf("ThemeByName(nonexistent) = %v, want TokyoNight default fallback", got)
	}
	next := NextTheme(&TokyoNight)
	if next.Name == TokyoNight.Name {
		t.Fatal("NextTheme returned same theme")
	}
	if TokyoNight.VariantColor(VariantDanger) != TokyoNight.Danger {
		t.Fatal("VariantColor(VariantDanger) mismatch")
	}
	if TokyoNight.VariantColor(VariantSuccess) != TokyoNight.Success {
		t.Fatal("VariantColor(VariantSuccess) mismatch")
	}
}

func fillTestStyle(seed int) Style {
	var s Style
	v := reflect.ValueOf(&s).Elem()
	for i := range v.NumField() {
		populateField(v.Field(i), seed+i+1)
	}
	return s
}

func populateField(v reflect.Value, n int) {
	switch v.Type() {
	case reflect.TypeFor[Color]():
		v.Set(reflect.ValueOf(RGB(uint8(n*17), uint8(n*29), uint8(n*43))))
	case reflect.TypeFor[OKLCHColor]():
		v.Set(reflect.ValueOf(OKLCH(0.5, 0.15, float64((n*37)%360))))
	case reflect.TypeFor[Dimension]():
		v.Set(reflect.ValueOf(Cells(n)))
	case reflect.TypeFor[OptInt]():
		v.Set(reflect.ValueOf(Int(n)))
	case reflect.TypeFor[Edges]():
		v.Set(reflect.ValueOf(Edges{Top: n, Right: n + 1, Bottom: n + 2, Left: n + 3}))
	case reflect.TypeFor[GridTrack]():
		v.Set(reflect.ValueOf(TrackCells(n)))
	case reflect.TypeFor[[]GridTrack]():
		v.Set(reflect.ValueOf([]GridTrack{TrackCells(n), Fr(float64(n))}))
	default:
		switch v.Kind() {
		case reflect.Bool:
			v.SetBool(n%2 == 1)
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			v.SetInt(int64(n))
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			v.SetUint(uint64(n))
		case reflect.Float32, reflect.Float64:
			v.SetFloat(float64(n) + 0.5)
		case reflect.String:
			v.SetString(fmt.Sprintf("v%d", n))
		default:
			panic(fmt.Sprintf("unhandled Style field type %s", v.Type()))
		}
	}
}

func mutateField(v reflect.Value) {
	switch v.Type() {
	case reflect.TypeFor[Color]():
		c := v.Interface().(Color)
		c.R ^= 0xff
		v.Set(reflect.ValueOf(c))
	case reflect.TypeFor[OKLCHColor]():
		c := v.Interface().(OKLCHColor)
		c.L += 0.1
		v.Set(reflect.ValueOf(c))
	case reflect.TypeFor[Dimension]():
		d := v.Interface().(Dimension)
		v.Set(reflect.ValueOf(Cells(int(d.Value) + 10)))
	case reflect.TypeFor[OptInt]():
		o := v.Interface().(OptInt)
		o.Val += 99
		v.Set(reflect.ValueOf(o))
	case reflect.TypeFor[Edges]():
		e := v.Interface().(Edges)
		e.Top += 50
		v.Set(reflect.ValueOf(e))
	case reflect.TypeFor[GridTrack]():
		g := v.Interface().(GridTrack)
		v.Set(reflect.ValueOf(TrackCells(int(g.Value) + 10)))
	case reflect.TypeFor[[]GridTrack]():
		s := v.Interface().([]GridTrack)
		s[0].Value += 10
		v.Set(reflect.ValueOf(s))
	default:
		switch v.Kind() {
		case reflect.Bool:
			v.SetBool(!v.Bool())
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			v.SetInt(v.Int() + 1)
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			v.SetUint(v.Uint() + 1)
		case reflect.Float32, reflect.Float64:
			v.SetFloat(v.Float() + 1.0)
		case reflect.String:
			v.SetString(v.String() + "_diff")
		default:
			panic(fmt.Sprintf("unhandled Style field type %s", v.Type()))
		}
	}
}
