package style

import (
	"reflect"
	"strings"
	"testing"
)

func TestThemesAndLayoutPrimitives(t *testing.T) {
	themes := AllThemes()
	if len(themes) < 6 {
		t.Fatalf("expected at least 6 curated themes, got %d", len(themes))
	}
	if got := ThemeByName("matrix neon"); got.Name != "Matrix Neon" {
		t.Fatalf("expected Matrix Neon lookup, got %q", got.Name)
	}
	if got := ThemeByName("nonexistent"); got.Name != "Tokyo Night" {
		t.Fatalf("expected default Tokyo Night fallback, got %q", got.Name)
	}

	if v, ok := Pct(50).Resolve(120); !ok || v != 60 {
		t.Fatalf("expected Pct(50) of 120 == 60, got %d (%v)", v, ok)
	}
	if v, ok := Cells(42).Resolve(10); !ok || v != 42 {
		t.Fatalf("expected Cells(42) == 42, got %d (%v)", v, ok)
	}
	if _, ok := Auto().Resolve(100); ok {
		t.Fatalf("expected Auto().Resolve to report ok=false")
	}

	st := Style{Border: BorderRounded, BorderSides: BorderTop | BorderLeft}
	ins := st.BorderInsets()
	if ins.Top != 1 || ins.Left != 1 || ins.Right != 0 || ins.Bottom != 0 {
		t.Fatalf("unexpected BorderInsets: %+v", ins)
	}

	// Verify Style.Equal dereferences Top/Right/Bottom/Left pointer values accurately.
	a := Style{Width: Cells(40), Top: IntPtr(5), Left: IntPtr(10), BG: RGB(10, 20, 30)}
	b := Style{Width: Cells(40), Top: IntPtr(5), Left: IntPtr(10), BG: RGB(10, 20, 30)}
	if !a.Equal(b) {
		t.Fatal("expected equal Styles with distinct *int pointers holding same values to be Equal")
	}
	b.Top = IntPtr(6)
	if a.Equal(b) {
		t.Fatal("expected Styles differing in *Top value to be unequal")
	}
}

func TestStyleEqualCoversEveryField(t *testing.T) {
	var zero Style
	if !zero.Equal(zero) {
		t.Fatal("zero Style should equal itself")
	}

	rt := reflect.TypeOf(Style{})
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		if !f.IsExported() {
			continue
		}
		var mutated Style
		fv := reflect.ValueOf(&mutated).Elem().Field(i)
		switch f.Type.Kind() {
		case reflect.Bool:
			fv.SetBool(true)
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			fv.SetInt(1)
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			fv.SetUint(1)
		case reflect.Float32, reflect.Float64:
			fv.SetFloat(1.5)
		case reflect.String:
			fv.SetString("x")
		case reflect.Pointer:
			if f.Type == reflect.TypeOf((*int)(nil)) {
				fv.Set(reflect.ValueOf(IntPtr(3)))
			} else {
				t.Fatalf("unhandled pointer field %s (%v)", f.Name, f.Type)
			}
		case reflect.Slice:
			if f.Type == reflect.TypeOf([]GridTrack(nil)) {
				fv.Set(reflect.ValueOf([]GridTrack{Fr(1)}))
			} else {
				t.Fatalf("unhandled slice field %s (%v)", f.Name, f.Type)
			}
		case reflect.Struct:
			switch f.Type {
			case reflect.TypeOf(Dimension{}):
				fv.Set(reflect.ValueOf(Cells(5)))
			case reflect.TypeOf(Edges{}):
				fv.Set(reflect.ValueOf(Pad(1)))
			case reflect.TypeOf(Color{}):
				fv.Set(reflect.ValueOf(RGB(1, 2, 3)))
			case reflect.TypeOf(GridTrack{}):
				fv.Set(reflect.ValueOf(Fr(2)))
			default:
				t.Fatalf("unhandled struct field %s (%v)", f.Name, f.Type)
			}
		default:
			t.Fatalf("unhandled field kind %s (%v)", f.Name, f.Type)
		}

		if zero.Equal(mutated) {
			t.Errorf("Style.Equal missed field %q (zero equaled mutated)", f.Name)
		}
		if !mutated.Equal(mutated) {
			t.Errorf("Style.Equal failed self-equality on mutated field %q", f.Name)
		}
	}
}

func TestStyleAndGridHelpersComprehensive(t *testing.T) {
	// TextAttr.Has
	attrs := AttrBold | AttrItalic
	if !attrs.Has(AttrBold) || !attrs.Has(AttrBold|AttrItalic) || attrs.Has(AttrUnderline) {
		t.Fatal("unexpected TextAttr.Has behavior")
	}

	// BorderSides
	if !BorderAll.HasTop() || !BorderAll.HasRight() || !BorderAll.HasBottom() || !BorderAll.HasLeft() {
		t.Fatal("BorderAll should enable all sides")
	}
	side := BorderTop | BorderBottom
	if !side.HasTop() || !side.HasBottom() || side.HasLeft() || side.HasRight() {
		t.Fatal("unexpected BorderSides flags")
	}

	// BorderKind.Glyphs for all presets + default
	borderKinds := []struct {
		kind BorderKind
		tl   rune
	}{
		{BorderNone, 0},
		{BorderRounded, '╭'},
		{BorderSingle, '┌'},
		{BorderDouble, '╔'},
		{BorderHeavy, '┏'},
		{BorderDashed, '┌'},
		{BorderHalfBlock, '▛'},
		{BorderHidden, ' '},
		{BorderKind(99), 0},
	}
	for _, tc := range borderKinds {
		if g := tc.kind.Glyphs(); g.TopLeft != tc.tl {
			t.Fatalf("BorderKind(%d).Glyphs().TopLeft = %q, want %q", tc.kind, g.TopLeft, tc.tl)
		}
	}

	// Dimension helpers and clamping
	if !Auto().IsAuto() || Cells(1).IsAuto() || Pct(10).IsAuto() {
		t.Fatal("unexpected Dimension.IsAuto")
	}
	if v, ok := Cells(-5).Resolve(100); !ok || v != 0 {
		t.Fatalf("negative Cells should clamp to 0, got %d (%v)", v, ok)
	}
	if v, ok := Pct(50).Resolve(0); !ok || v != 0 {
		t.Fatalf("Pct with parent<=0 should return 0, got %d (%v)", v, ok)
	}
	if v, ok := Pct(-20).Resolve(100); !ok || v != 0 {
		t.Fatalf("negative Pct should clamp to 0, got %d (%v)", v, ok)
	}

	// Edges helpers
	eXY := PadXY(3, 2)
	if eXY.Horizontal() != 6 || eXY.Vertical() != 4 {
		t.Fatalf("unexpected PadXY: %+v", eXY)
	}
	eTRBL := PadTRBL(1, 2, 3, 4)
	if eTRBL.Horizontal() != 6 || eTRBL.Vertical() != 4 {
		t.Fatalf("unexpected PadTRBL: %+v", eTRBL)
	}

	// FlexDirection helpers
	if !Row.IsRow() || !RowReverse.IsRow() || Column.IsRow() || ColumnReverse.IsRow() {
		t.Fatal("unexpected FlexDirection.IsRow")
	}
	if !RowReverse.IsReverse() || !ColumnReverse.IsReverse() || Row.IsReverse() || Column.IsReverse() {
		t.Fatal("unexpected FlexDirection.IsReverse")
	}

	// Style effective shrink, gaps, border insets
	if got := (Style{NoShrink: true, FlexShrink: 2}).EffectiveShrink(); got != 0 {
		t.Fatalf("NoShrink should force EffectiveShrink=0, got %f", got)
	}
	if got := (Style{FlexShrink: 3}).EffectiveShrink(); got != 3 {
		t.Fatalf("EffectiveShrink=%f, want 3", got)
	}
	if got := (Style{}).EffectiveShrink(); got != 1 {
		t.Fatalf("default EffectiveShrink=%f, want 1", got)
	}
	if got := (Style{Gap: 4, RowGap: 2}).EffectiveRowGap(); got != 2 {
		t.Fatalf("EffectiveRowGap=%d, want 2", got)
	}
	if got := (Style{Gap: 4}).EffectiveRowGap(); got != 4 {
		t.Fatalf("EffectiveRowGap fallback=%d, want 4", got)
	}
	if got := (Style{Gap: 4, ColGap: 5}).EffectiveColGap(); got != 5 {
		t.Fatalf("EffectiveColGap=%d, want 5", got)
	}
	if got := (Style{Gap: 4}).EffectiveColGap(); got != 4 {
		t.Fatalf("EffectiveColGap fallback=%d, want 4", got)
	}
	if ins := (Style{Border: BorderNone}).BorderInsets(); ins != (Edges{}) {
		t.Fatalf("BorderNone insets=%+v, want zero", ins)
	}
	if ins := (Style{Border: BorderSingle}).BorderInsets(); ins != (Edges{1, 1, 1, 1}) {
		t.Fatalf("BorderAll insets=%+v, want {1 1 1 1}", ins)
	}

	// Equal pointer edge cases (nil vs non-nil) and grid track slice inequality
	s1 := Style{Top: IntPtr(1)}
	s2 := Style{}
	if s1.Equal(s2) || s2.Equal(s1) {
		t.Fatal("expected nil vs non-nil Top pointer to be unequal")
	}
	s3 := Style{GridTemplateColumns: Tracks(TrackAuto(), TrackCells(-3), TrackPct(-10), Fr(-1))}
	s4 := Style{GridTemplateColumns: Tracks(TrackAuto(), TrackCells(0), TrackPct(0), Fr(0))}
	if !s3.Equal(s4) {
		t.Fatal("expected clamped negative tracks to equal zero-valued tracks")
	}
	if got := Repeat(0, Fr(1)); got != nil {
		t.Fatalf("Repeat(0) = %v, want nil", got)
	}
	if got := Repeat(2); got != nil {
		t.Fatalf("Repeat(2, empty) = %v, want nil", got)
	}
	if got := TrackPct(25); got.Kind != TrackKindPct || got.Value != 25 {
		t.Fatalf("TrackPct(25) = %+v", got)
	}
	if !GridFlowColumn.IsColumn() || GridFlowColumn.IsDense() {
		t.Fatal("unexpected GridFlowColumn predicates")
	}
	if !GridFlowColumnDense.IsColumn() || !GridFlowColumnDense.IsDense() {
		t.Fatal("unexpected GridFlowColumnDense predicates")
	}
	if GridFlowRow.IsColumn() || GridFlowRow.IsDense() {
		t.Fatal("unexpected GridFlowRow predicates")
	}
	if GridFlowRowDense.IsColumn() || !GridFlowRowDense.IsDense() {
		t.Fatal("unexpected GridFlowRowDense predicates")
	}

	// Themes sanity
	if BorderSharpOrRounded() != BorderRounded {
		t.Fatal("expected BorderSharpOrRounded to return BorderRounded")
	}
	for _, th := range AllThemes() {
		if got := ThemeByName("  " + strings.ToUpper(th.Name) + "  "); got != th {
			t.Fatalf("ThemeByName(%q) returned wrong theme %v", th.Name, got)
		}
	}
}

// fill sets v (and, for structs, every field of it) to a value that is not its zero value;
// seed varies the value so that two fills differ.
func fill(v reflect.Value, seed int) {
	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(int64(seed))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(uint64(seed))
	case reflect.Float32, reflect.Float64:
		v.SetFloat(float64(seed))
	case reflect.String:
		v.SetString(string(rune('a' + seed)))
	case reflect.Pointer:
		p := reflect.New(v.Type().Elem())
		fill(p.Elem(), seed)
		v.Set(p)
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 1, 1)
		fill(s.Index(0), seed)
		v.Set(s)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			fill(v.Field(i), seed)
		}
	default:
		panic("fill: unhandled kind " + v.Kind().String())
	}
}

// Merge carries every property of Style: each one, set in the overriding style, replaces the
// base's, and left unset keeps it. The fields are enumerated by reflection, so a property
// added to Style without being added to Merge fails here.
func TestStyleMergeCoversEveryProperty(t *testing.T) {
	var base Style
	fill(reflect.ValueOf(&base).Elem(), 1)

	if got := base.Merge(Style{}); !got.Equal(base) || !reflect.DeepEqual(got, base) {
		t.Fatalf("merging an empty style changed the base:\n got %+v\nwant %+v", got, base)
	}
	if got := (Style{}).Merge(base); !reflect.DeepEqual(got, base) {
		t.Fatalf("merging onto an empty style did not carry everything:\n got %+v\nwant %+v", got, base)
	}

	// The flags that make their companion field count.
	guard := map[string]string{"AlignSelf": "HasAlignSelf", "JustifySelf": "HasJustifySelf"}

	typ := reflect.TypeOf(Style{})
	for i := 0; i < typ.NumField(); i++ {
		name := typ.Field(i).Name
		var over Style
		ov := reflect.ValueOf(&over).Elem()
		fill(ov.Field(i), 2)
		if g, ok := guard[name]; ok {
			// Without its flag the field says nothing.
			if got := base.Merge(over); !reflect.DeepEqual(got, base) {
				t.Errorf("%s set without %s changed the base", name, g)
			}
			ov.FieldByName(g).SetBool(true)
		}
		got := reflect.ValueOf(base.Merge(over))
		if !reflect.DeepEqual(got.Field(i).Interface(), ov.Field(i).Interface()) {
			t.Errorf("Merge does not carry %s: got %+v, want %+v", name, got.Field(i).Interface(), ov.Field(i).Interface())
		}
		for j := 0; j < typ.NumField(); j++ {
			other := typ.Field(j).Name
			if j == i || guard[name] == other || guard[other] == name {
				continue // itself, its flag, or the field its flag brings along
			}
			if !reflect.DeepEqual(got.Field(j).Interface(), reflect.ValueOf(base).Field(j).Interface()) {
				t.Errorf("setting %s changed %s", name, typ.Field(j).Name)
			}
		}
	}
}

func TestMouseShapeNamesAreCSSCursorKeywords(t *testing.T) {
	want := map[MouseShape]string{
		MouseShapeAuto: "auto", MouseShapeDefault: "default", MouseShapePointer: "pointer", MouseShapeText: "text",
		MouseShapeCrosshair: "crosshair", MouseShapeMove: "move", MouseShapeGrab: "grab", MouseShapeGrabbing: "grabbing",
		MouseShapeResizeEW: "ew-resize", MouseShapeResizeNS: "ns-resize", MouseShapeNotAllowed: "not-allowed",
		MouseShapeWait: "wait", MouseShapeProgress: "progress", MouseShapeHelp: "help",
	}
	for shape, name := range want {
		if got := shape.String(); got != name {
			t.Errorf("shape %d is named %q, want %q", shape, got, name)
		}
	}
	if got := MouseShape(250).String(); got != "auto" {
		t.Errorf("an unknown shape is named %q, want auto", got)
	}
	// The shape is part of a node's style: two styles that differ only in it are not equal.
	if (Style{MouseShape: MouseShapePointer}).Equal(Style{}) {
		t.Error("styles that differ in MouseShape compare equal")
	}
}
