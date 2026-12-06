package style

import (
	"reflect"
	"testing"
)

func TestColorParsingBlendingAndDownsampling(t *testing.T) {
	c := Hex("#7aa2f7")
	if c.Kind != ColorRGB || c.R != 0x7a || c.G != 0xa2 || c.B != 0xf7 || c.A != 255 {
		t.Fatalf("unexpected Hex parse: %+v", c)
	}
	short := Hex("#0f8")
	if short.R != 0 || short.G != 255 || short.B != 0x88 {
		t.Fatalf("unexpected 3-digit hex parse: %+v", short)
	}
	alpha := Hex("#ff000080")
	if alpha.A != 0x80 || alpha.IsOpaque() {
		t.Fatalf("expected translucent red, got %+v", alpha)
	}

	// Alpha compositing over opaque blue should yield purple!
	blended := RGBA(255, 0, 0, 128).BlendOver(RGB(0, 0, 255))
	if blended.R < 120 || blended.R > 135 || blended.B < 120 || blended.B > 135 || blended.G != 0 {
		t.Fatalf("unexpected alpha blend result: %+v", blended)
	}

	// Lerp midpoint
	mid := RGB(0, 0, 0).Lerp(RGB(200, 100, 50), 0.5)
	if mid.R != 100 || mid.G != 50 || mid.B != 25 {
		t.Fatalf("unexpected Lerp midpoint: %+v", mid)
	}

	// ANSI-256 and ANSI-16 mapping sanity checks
	if idx := RGB(255, 255, 255).ToANSI256(); idx != 231 {
		t.Fatalf("expected white -> 231, got %d", idx)
	}
	if idx := RGB(0, 0, 0).ToANSI16(); idx != 0 {
		t.Fatalf("expected black -> 0, got %d", idx)
	}
}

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
		case reflect.Ptr:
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

func TestGridTrackHelpers(t *testing.T) {
	rep := Repeat(3, Fr(1))
	if len(rep) != 3 || rep[0].Kind != TrackKindFr || rep[2].Value != 1 {
		t.Fatalf("unexpected Repeat(3, Fr(1)): %+v", rep)
	}
	mm := MinMax(TrackCells(16), Fr(2))
	if mm.Kind != TrackKindMinMax || mm.MinKind != TrackKindCells || mm.MinVal != 16 || mm.MaxKind != TrackKindFr || mm.MaxVal != 2 {
		t.Fatalf("unexpected MinMax: %+v", mm)
	}
}
