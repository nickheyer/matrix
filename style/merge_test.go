package style

import (
	"reflect"
	"testing"
)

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

// What Merge is for: a caller's style over a widget's defaults.
func TestStyleMergeOverridesOnlyWhatIsSet(t *testing.T) {
	def := Style{Height: Cells(1), Padding: PadXY(2, 0), BG: RGB(1, 2, 3), NoShrink: true, AlignSelf: AlignStart, HasAlignSelf: true}
	got := def.Merge(Style{Width: Cells(20), BG: RGB(9, 9, 9), Margin: Edges{Top: 1}})
	want := def
	want.Width, want.BG, want.Margin = Cells(20), RGB(9, 9, 9), Edges{Top: 1}
	if !got.Equal(want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	if got := def.Merge(Style{AlignSelf: AlignStretch, HasAlignSelf: true}); got.AlignSelf != AlignStretch || !got.HasAlignSelf {
		t.Fatalf("an explicit AlignSelf of the zero value (stretch) was not carried: %+v", got)
	}
}
