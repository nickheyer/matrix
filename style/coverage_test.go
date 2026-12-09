package style

import (
	"math"
	"strings"
	"testing"
)

func TestColorMethodsComprehensive(t *testing.T) {
	// Constructors and predicates
	if NoColor.IsSet() || NoColor.IsOpaque() {
		t.Fatal("NoColor should be unset and non-opaque")
	}
	if !Default.IsSet() || !Default.IsOpaque() {
		t.Fatal("Default should be set and opaque")
	}
	a256 := ANSI256(196)
	a16 := ANSI16(0x2A) // masks to 10
	if !a256.IsSet() || !a256.IsOpaque() {
		t.Fatal("ANSI256 should be set and opaque")
	}
	if !a16.IsSet() || !a16.IsOpaque() || a16.Index != 10 {
		t.Fatalf("unexpected ANSI16: %+v", a16)
	}

	// Hex edge cases: invalid lengths, uppercase/lowercase, invalid digits, no prefix
	if got := Hex("#12345"); got.IsSet() {
		t.Fatalf("expected invalid hex length to yield NoColor, got %+v", got)
	}
	if got := Hex("  #AaBbCcDd  "); got != RGBA(0xaa, 0xbb, 0xcc, 0xdd) {
		t.Fatalf("unexpected 8-digit hex parse: %+v", got)
	}
	if got := Hex("ZZZ"); got.IsSet() {
		t.Fatalf("expected invalid digits in 3-char hex to yield NoColor, got %+v", got)
	}

	// WithAlpha
	if got := NoColor.WithAlpha(128); got != NoColor {
		t.Fatalf("NoColor.WithAlpha should remain NoColor, got %+v", got)
	}
	if got := ANSI16(9).WithAlpha(100); got != RGBA(255, 85, 85, 100) {
		t.Fatalf("ANSI16(9).WithAlpha(100) = %+v", got)
	}
	if got := ANSI256(232).WithAlpha(50); got != RGBA(8, 8, 8, 50) {
		t.Fatalf("ANSI256(232).WithAlpha(50) = %+v", got)
	}

	// ResolveRGB across all kinds including ANSI256 <16, cube 16..231, grayscale 232..255, Default
	if r, g, b := Default.ResolveRGB(); r != 0 || g != 0 || b != 0 {
		t.Fatalf("Default.ResolveRGB = (%d,%d,%d)", r, g, b)
	}
	if r, g, b := ANSI256(9).ResolveRGB(); r != 255 || g != 85 || b != 85 {
		t.Fatalf("ANSI256(9).ResolveRGB = (%d,%d,%d)", r, g, b)
	}
	if r, g, b := ANSI256(16).ResolveRGB(); r != 0 || g != 0 || b != 0 {
		t.Fatalf("ANSI256(16).ResolveRGB = (%d,%d,%d)", r, g, b)
	}
	if r, g, b := ANSI256(196).ResolveRGB(); r != 255 || g != 0 || b != 0 {
		t.Fatalf("ANSI256(196).ResolveRGB = (%d,%d,%d)", r, g, b)
	}
	if r, g, b := ANSI256(255).ResolveRGB(); r != 238 || g != 238 || b != 238 {
		t.Fatalf("ANSI256(255).ResolveRGB = (%d,%d,%d)", r, g, b)
	}

	// BlendOver edge cases
	dst := RGB(10, 20, 30)
	if got := NoColor.BlendOver(dst); got != dst {
		t.Fatalf("NoColor.BlendOver should return dst, got %+v", got)
	}
	if got := a256.BlendOver(dst); got != a256 {
		t.Fatalf("non-RGB opaque BlendOver should return src, got %+v", got)
	}
	if got := RGBA(200, 100, 50, 0).BlendOver(dst); got != dst {
		t.Fatalf("zero-alpha BlendOver should return dst, got %+v", got)
	}
	if got := RGBA(200, 100, 50, 128).BlendOver(NoColor); !got.IsOpaque() || got.Kind != ColorRGB {
		t.Fatalf("translucent BlendOver NoColor should blend against fallback surface, got %+v", got)
	}
	if got := RGBA(200, 100, 50, 128).BlendOver(Default); !got.IsOpaque() || got.Kind != ColorRGB {
		t.Fatalf("translucent BlendOver Default should blend against fallback surface, got %+v", got)
	}

	// Lerp, Lighten, Darken, Luminance
	if got := RGB(1, 2, 3).Lerp(RGB(9, 9, 9), 0); got != RGB(1, 2, 3) {
		t.Fatalf("Lerp(t=0) = %+v", got)
	}
	if got := RGB(1, 2, 3).Lerp(RGB(9, 9, 9), 1.5); got != RGB(9, 9, 9) {
		t.Fatalf("Lerp(t>=1) = %+v", got)
	}
	if got := ANSI16(1).Lerp(ANSI256(46), 0.5); got.Kind != ColorRGB || got.A != 255 {
		t.Fatalf("mixed Lerp = %+v", got)
	}
	if got := RGB(0, 0, 0).Lighten(0.5); got.R < 120 || got.G < 120 || got.B < 120 {
		t.Fatalf("Lighten(0.5) = %+v", got)
	}
	if got := RGB(255, 255, 255).Darken(0.5); got.R > 135 || got.G > 135 || got.B > 135 {
		t.Fatalf("Darken(0.5) = %+v", got)
	}
	if lum := RGB(255, 255, 255).Luminance(); math.Abs(lum-1.0) > 1e-6 {
		t.Fatalf("white Luminance = %f", lum)
	}
	if lum := RGB(0, 0, 0).Luminance(); lum != 0 {
		t.Fatalf("black Luminance = %f", lum)
	}

	// ToANSI256 passthroughs, cube branches, grayscale branches
	if got := ANSI256(123).ToANSI256(); got != 123 {
		t.Fatalf("ANSI256 passthrough = %d", got)
	}
	if got := ANSI16(5).ToANSI256(); got != 5 {
		t.Fatalf("ANSI16 passthrough = %d", got)
	}
	if got := RGB(128, 128, 128).ToANSI256(); got < 232 {
		t.Fatalf("expected mid-gray to map to grayscale ramp 232..255, got %d", got)
	}
	if got := RGB(2, 2, 2).ToANSI256(); got != 16 {
		t.Fatalf("expected near-black (gray<8) -> 16, got %d", got)
	}
	if got := RGB(250, 250, 250).ToANSI256(); got != 231 {
		t.Fatalf("expected near-white (gray>238) -> 231, got %d", got)
	}
	if got := RGB(80, 160, 240).ToANSI256(); got < 16 || got >= 232 {
		t.Fatalf("expected chromatic color in 6x6x6 cube, got %d", got)
	}

	// ToANSI16 passthrough and mapping
	if got := ANSI16(13).ToANSI16(); got != 13 {
		t.Fatalf("ANSI16 passthrough = %d", got)
	}
	if got := RGB(255, 85, 85).ToANSI16(); got != 9 {
		t.Fatalf("expected bright red -> 9, got %d", got)
	}

	// String formatting for every ColorKind including invalid unknown kind
	cases := []struct {
		c    Color
		want string
	}{
		{NoColor, "none"},
		{Default, "default"},
		{RGB(0x0a, 0x0b, 0x0c), "#0a0b0c"},
		{RGBA(0x0a, 0x0b, 0x0c, 0x80), "#0a0b0c80"},
		{ANSI256(42), "ansi256(42)"},
		{ANSI16(7), "ansi16(7)"},
		{Color{Kind: ColorKind(99)}, "unknown"},
	}
	for _, tc := range cases {
		if got := tc.c.String(); got != tc.want {
			t.Fatalf("Color(%+v).String() = %q, want %q", tc.c, got, tc.want)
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

// A string that is not a hex color is no color - not black.
func TestHexRejectsInvalidStrings(t *testing.T) {
	for _, in := range []string{"zzz", "#zzzzzz", "#12345g", "#gg0000", "12 456", "#1234567x", "#xyz", "", "#", "#12", "#12345", "#1234567", "#123456789", "ÿÿÿ", "#-12345"} {
		if c := Hex(in); c.IsSet() {
			t.Errorf("Hex(%q) = %+v, want NoColor", in, c)
		}
	}
	for in, want := range map[string]Color{
		"#000":      RGB(0, 0, 0),
		"fff":       RGB(255, 255, 255),
		"#1a2B3c":   RGB(0x1a, 0x2b, 0x3c),
		" #A0b1C2 ": RGB(0xa0, 0xb1, 0xc2),
		"#11223380": RGBA(0x11, 0x22, 0x33, 0x80),
		"abc":       RGB(0xaa, 0xbb, 0xcc),
		"#000000":   RGB(0, 0, 0),
		"#00000000": RGBA(0, 0, 0, 0),
	} {
		if got := Hex(in); got != want {
			t.Errorf("Hex(%q) = %+v, want %+v", in, got, want)
		}
	}
}

// floatOver is Porter-Duff source-over in floating point, the reference BlendOver is held to.
func floatOver(s, d Color) (r, g, b, a float64) {
	sa, da := float64(s.A)/255, float64(d.A)/255
	oa := sa + da*(1-sa)
	if oa == 0 {
		return 0, 0, 0, 0
	}
	mix := func(sc, dc uint8) float64 {
		return (float64(sc)*sa + float64(dc)*da*(1-sa)) / oa
	}
	return mix(s.R, d.R), mix(s.G, d.G), mix(s.B, d.B), oa * 255
}

func near(a float64, b uint8) bool { d := a - float64(b); return d > -1.01 && d < 1.01 }

// Over a translucent color the result is the translucent color Porter-Duff source-over gives,
// not an opaque mix that takes the color underneath for solid.
func TestBlendOverTranslucentDestination(t *testing.T) {
	alphas := []uint8{1, 64, 128, 200, 254}
	for _, sa := range alphas {
		for _, da := range alphas {
			src := RGBA(250, 40, 10, sa)
			dst := RGBA(10, 60, 240, da)
			got := src.BlendOver(dst)
			r, g, b, a := floatOver(src, dst)
			if got.Kind != ColorRGB || !near(r, got.R) || !near(g, got.G) || !near(b, got.B) || !near(a, got.A) {
				t.Fatalf("%d-alpha over %d-alpha: got %+v, want about (%.1f %.1f %.1f, alpha %.1f)", sa, da, got, r, g, b, a)
			}
			if got.A == 255 && a < 254 {
				t.Fatalf("%d-alpha over %d-alpha came out opaque", sa, da)
			}

			// Compositing in two steps over something opaque gives what compositing the
			// pre-blended pair gives (associativity, within rounding).
			under := RGB(200, 200, 100)
			oneByOne := src.BlendOver(dst.BlendOver(under))
			paired := got.BlendOver(under)
			for _, ch := range [][2]uint8{{oneByOne.R, paired.R}, {oneByOne.G, paired.G}, {oneByOne.B, paired.B}} {
				if d := int(ch[0]) - int(ch[1]); d < -3 || d > 3 {
					t.Fatalf("%d-alpha over %d-alpha: step by step %+v, pre-blended %+v", sa, da, oneByOne, paired)
				}
			}
		}
	}

	// The cases that were right before stay as they were.
	if got := RGBA(255, 0, 0, 128).BlendOver(RGB(0, 0, 255)); got != RGB(128, 0, 127) {
		t.Fatalf("translucent over opaque: %+v", got)
	}
	if got := RGBA(1, 2, 3, 0).BlendOver(RGBA(9, 9, 9, 40)); got != RGBA(9, 9, 9, 40) {
		t.Fatalf("fully transparent over translucent: %+v", got)
	}
	if got := RGB(1, 2, 3).BlendOver(RGBA(9, 9, 9, 40)); got != RGB(1, 2, 3) {
		t.Fatalf("opaque over translucent: %+v", got)
	}
	if got := RGBA(255, 255, 255, 128).BlendOver(ANSI256(21)); got.Kind != ColorRGB || got.A != 255 {
		t.Fatalf("translucent over a palette color: %+v", got)
	}
}

// What lies under the terminal's default background is not always dark: a caller that knows
// says so, and a white veil over a light terminal comes out light.
func TestBlendOverBackdropForDefaultBackground(t *testing.T) {
	veil := RGBA(255, 255, 255, 128)
	light := RGB(253, 246, 227)
	for _, dst := range []Color{Default, NoColor} {
		got := veil.BlendOverBackdrop(dst, light)
		if got != veil.BlendOver(light) {
			t.Fatalf("over %+v with a light backdrop: %+v, want the blend with the backdrop %+v", dst, got, veil.BlendOver(light))
		}
		if got.R < 250 || got.G < 245 {
			t.Fatalf("a white veil over a light terminal came out %+v", got)
		}
		// Without the knowledge, the documented assumption.
		if got := veil.BlendOver(dst); got != veil.BlendOver(AssumedDarkBackdrop) {
			t.Fatalf("BlendOver(%+v) = %+v, want the blend with AssumedDarkBackdrop", dst, got)
		}
		if got := veil.BlendOverBackdrop(dst, NoColor); got != veil.BlendOver(AssumedDarkBackdrop) {
			t.Fatalf("an unset backdrop: %+v", got)
		}
	}
	// A backdrop is only consulted when dst has no color of its own.
	if got := veil.BlendOverBackdrop(RGB(0, 0, 0), light); got != RGB(128, 128, 128) {
		t.Fatalf("over black, whatever the backdrop: %+v", got)
	}
}
