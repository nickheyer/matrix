package neo

import (
	"bytes"
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"
	"unsafe"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Fidelity tests for the component slice (buttons, cards, badge, pill, divider, tabs,
// collapse/accordion, stepper, provider) against the reference neo library.

func newFidelityHarness(t *testing.T, w, h int, body func(c *matrix.Ctx) matrix.Node) *harness.Harness {
	t.Helper()
	app := func(c *matrix.Ctx) matrix.Node {
		return ThemeProvider(ThemeProviderProps{InitialMode: ModeLight}, matrix.FC0(body))
	}
	hn, err := harness.New(app, w, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hn.Close)
	return hn
}

func TestFidelityPillAndBadgeDefaults(t *testing.T) {
	h := newFidelityHarness(t, 60, 6, func(c *matrix.Ctx) matrix.Node {
		return matrix.Row(matrix.HostProps{Style: style.Style{Gap: 2}},
			Pill(PillProps{Label: "Pill", Loading: true}),
			Badge(BadgeProps{Value: "3", Color: ColorError}, Pill(PillProps{Label: "In"})),
		)
	})
	pal := DefaultLightPalette()
	p := h.FindByText("Pill")
	if h.CellAt(p.Rect.X, p.Rect.Y).Attrs.Has(style.AttrBold) {
		t.Fatal("pill labels are not bold")
	}
	before := h.ScreenText()
	h.AdvanceClock(200 * time.Millisecond)
	if h.ScreenText() == before {
		t.Fatal("the loading spinner must animate")
	}
	found := false
	for y := 0; y < 6 && !found; y++ {
		for x := 0; x < 60; x++ {
			if cell := h.CellAt(x, y); cell.Rune == '3' {
				found = true
				if cell.FG != pal.Error.ToStyleColor() {
					t.Fatalf("the default badge shows its value in the role colour, got %+v", cell.FG)
				}
				break
			}
		}
	}
	if !found {
		t.Fatalf("badge value missing:\n%s", h.ScreenText())
	}
}

func TestFidelityProviderInheritsTextColour(t *testing.T) {
	h := newFidelityHarness(t, 30, 3, func(c *matrix.Ctx) matrix.Node {
		return matrix.Text("plain")
	})
	n := h.FindByText("plain")
	if got := h.CellAt(n.Rect.X, n.Rect.Y).FG; got != DefaultLightPalette().FG.ToStyleColor() {
		t.Fatalf("unstyled text inside ThemeProvider must use the palette text colour, got %+v", got)
	}
	buf := term.NewBuffer(4, 1)
	buf.SetCell(0, 0, term.Cell{Rune: 'a', Width: 1, FG: style.Default})
	paintInheritedFG(buf, term.Rect{X: 0, Y: 0, W: 4, H: 1}, style.RGB(1, 2, 3))
	if buf.At(0, 0).FG != style.RGB(1, 2, 3) || buf.At(1, 0).FG == style.RGB(1, 2, 3) {
		t.Fatal("only default-coloured glyphs are recoloured")
	}
	paintInheritedFG(nil, term.Rect{}, style.Default)
}

// ---------------------------------------------------------------------------------------
// helpers

func fidelityKittyCaps(cw, ch int) term.Capabilities {
	return term.Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: cw, CellHeightPx: ch}
}

func fidelitySixelCaps(cw, ch int) term.Capabilities {
	return term.Capabilities{ColorProfile: style.ProfileTrueColor, Sixel: true, CellWidthPx: cw, CellHeightPx: ch}
}

func resetStripCaches() {
	surfaceStripCacheMu.Lock()
	surfaceStripCache.reset()
	variedStripCache.reset()
	surfaceStripCacheMu.Unlock()
}

func rgb8(c OKLCHColor) [3]int {
	r, g, b, _ := c.ToSRGB()
	return [3]int{int(srgbFloatToByte(r)), int(srgbFloatToByte(g)), int(srgbFloatToByte(b))}
}

func near3(a, b [3]int, tol int) bool {
	for i := range a {
		if d := a[i] - b[i]; d > tol || d < -tol {
			return false
		}
	}
	return true
}

// fidelityRaster is a surface painted into a buffer and flattened to RGB pixels: cell
// backgrounds with every image placement composited over them (straight alpha).
type fidelityRaster struct {
	buf    *term.Buffer
	cw, ch int
	w, h   int
	pix    []uint8 // RGB
}

func (r *fidelityRaster) at(x, y int) [3]int {
	o := (y*r.w + x) * 3
	return [3]int{int(r.pix[o]), int(r.pix[o+1]), int(r.pix[o+2])}
}

func flattenBuffer(buf *term.Buffer) *fidelityRaster {
	cw, ch := buf.Caps.CellWidthPx, buf.Caps.CellHeightPx
	r := &fidelityRaster{buf: buf, cw: cw, ch: ch, w: buf.Width * cw, h: buf.Height * ch}
	r.pix = make([]uint8, r.w*r.h*3)
	for y := 0; y < buf.Height; y++ {
		for x := 0; x < buf.Width; x++ {
			cr, cg, cb := buf.At(x, y).BG.ResolveRGB()
			for py := 0; py < ch; py++ {
				for px := 0; px < cw; px++ {
					o := ((y*ch+py)*r.w + x*cw + px) * 3
					r.pix[o], r.pix[o+1], r.pix[o+2] = cr, cg, cb
				}
			}
		}
	}
	for _, pl := range buf.Images {
		pb := pl.Pixels
		if pb == nil {
			continue
		}
		tw, th := pl.Rect.W*cw, pl.Rect.H*ch
		for py := 0; py < th; py++ {
			sy := py * pb.Height / th
			for px := 0; px < tw; px++ {
				sx := px * pb.Width / tw
				so := (sy*pb.Width + sx) * 4
				a := float64(pb.Pix[so+3]) / 255.0
				o := ((pl.Rect.Y*ch+py)*r.w + pl.Rect.X*cw + px) * 3
				for k := 0; k < 3; k++ {
					r.pix[o+k] = uint8(math.Round(float64(pb.Pix[so+k])*a + float64(r.pix[o+k])*(1-a)))
				}
			}
		}
	}
	return r
}

// paintFidelity paints cfg as a w x h cell surface with a one-cell margin of page color.
func paintFidelity(w, h int, cfg SurfaceVisual, pal Palette, src LightSource, caps term.Capabilities) (*term.Buffer, term.Rect) {
	buf := term.NewBuffer(w+2, h+2)
	buf.Caps = caps
	buf.Clear(pal.BG.ToStyleColor())
	rect := term.Rect{X: 1, Y: 1, W: w, H: h}
	cfg.RenderMode = RenderPixels
	PaintSurface(buf, rect, cfg, pal, src)
	return buf, rect
}

// Interior fills and text colors per state.
func TestFidelityInteriorAndTextColors(t *testing.T) {
	for _, pal := range []Palette{DefaultLightPalette(), DefaultDarkPalette()} {
		// The hover fill applies to recessed surfaces only.
		if got := SurfaceInteriorBG(SurfaceVisual{Elevation: 2, Hovered: true}, pal); got != pal.BG {
			t.Errorf("%s: a hovered raised surface must keep the page material, got %+v", pal.Mode, got)
		}
		if got := SurfaceInteriorBG(SurfaceVisual{Elevation: -1, Hovered: true}, pal); got != pal.BGHover {
			t.Errorf("%s: a hovered inset surface takes BGHover, got %+v", pal.Mode, got)
		}
		// Tint: 2% of the surface's own text color, 3% under a recessed hover.
		if got, want := SurfaceInteriorBG(SurfaceVisual{Elevation: 2, Tinted: true}, pal), pal.BGTinted; rgb8(got) != rgb8(want) {
			t.Errorf("%s: tinted = %v, want %v", pal.Mode, rgb8(got), rgb8(want))
		}
		if got, want := SurfaceInteriorBG(SurfaceVisual{Elevation: -2, Tinted: true, Hovered: true}, pal), pal.BGTintedHover; rgb8(got) != rgb8(want) {
			t.Errorf("%s: tinted hover = %v, want %v", pal.Mode, rgb8(got), rgb8(want))
		}
		if got, want := SurfaceInteriorBG(SurfaceVisual{Elevation: 2, Tinted: true, Color: ColorPrimary}, pal), MixSRGB(pal.BG, pal.Primary, 0.02); rgb8(got) != rgb8(want) {
			t.Errorf("%s: tinted primary = %v, want %v", pal.Mode, rgb8(got), rgb8(want))
		}
		// Glass is a veil of the text color: 1%, hover 2%, tinted 5%, tinted hover 4%.
		for _, g := range []struct {
			vis SurfaceVisual
			a   float64
		}{
			{SurfaceVisual{Glass: true, Elevation: 2}, 0.01},
			{SurfaceVisual{Glass: true, Elevation: 2, Hovered: true}, 0.01},
			{SurfaceVisual{Glass: true, Elevation: -2, Hovered: true}, 0.02},
			{SurfaceVisual{Glass: true, Elevation: 2, Tinted: true}, 0.05},
			{SurfaceVisual{Glass: true, Elevation: -2, Tinted: true, Active: true}, 0.04},
		} {
			got := SurfaceInteriorBG(g.vis, pal)
			if got.A != g.a || got.WithAlpha(1) != pal.FG {
				t.Errorf("%s: glass %+v = %+v, want FG at %.2f", pal.Mode, g.vis, got, g.a)
			}
		}
		if got := SurfaceInteriorBG(SurfaceVisual{Glass: true, Tinted: true, Color: ColorError}, pal); got != pal.Error.WithAlpha(0.05) {
			t.Errorf("%s: tinted glass follows the role color, got %+v", pal.Mode, got)
		}
		// Opaque panels are the page color.
		if got := SurfaceInteriorBG(SurfaceVisual{Opaque: true, Elevation: 3}, pal); got != pal.BG {
			t.Errorf("%s: opaque = %+v", pal.Mode, got)
		}

		// Text: hover is +-0.075 L on role colors, pressed mixes 10% toward white / black.
		sign := 0.075
		toward := White
		if pal.Mode == ModeDark {
			sign, toward = -0.075, Black
		}
		if got, want := SurfaceTextColor(SurfaceVisual{Color: ColorPrimary, Hovered: true}, pal), pal.Primary.DeltaL(sign).ToStyleColor(); got != want {
			t.Errorf("%s: role hover text = %+v, want %+v", pal.Mode, got, want)
		}
		if got, want := SurfaceTextColor(SurfaceVisual{Color: ColorPrimary, Hovered: true, Active: true}, pal), MixSRGB(pal.Primary, toward, 0.10).ToStyleColor(); got != want {
			t.Errorf("%s: role pressed text = %+v, want %+v", pal.Mode, got, want)
		}
		if got := SurfaceTextColor(SurfaceVisual{Active: true, Hovered: true}, pal); got != pal.FGActive.ToStyleColor() {
			t.Errorf("%s: pressed text = %+v", pal.Mode, got)
		}
		if got := SurfaceTextColor(SurfaceVisual{Hovered: true}, pal); got != pal.FGHover.ToStyleColor() {
			t.Errorf("%s: hover text = %+v", pal.Mode, got)
		}
	}
}

// ---------------------------------------------------------------------------------------
// individual looks

// The skeleton is a rounded slab inside the surface box, pulsing on the
// reference curve.
func TestFidelitySkeleton(t *testing.T) {
	for _, c := range []struct{ phase, want float64 }{
		{0, 1}, {0.2, 0.75}, {0.4, 0.5}, {0.6, 0.75}, {0.8, 1}, {0.9, 1}, {1, 1}, {1.4, 0.5}, {-0.6, 0.5},
	} {
		if got := skeletonPulseOpacity(c.phase); math.Abs(got-c.want) > 1e-6 {
			t.Errorf("skeleton opacity at %.2f = %.4f, want %.2f", c.phase, got, c.want)
		}
	}
	// cubic-bezier(0.4, 0, 0.6, 1): slow start, slow end.
	if e := cubicBezierEase(0.25, 0.4, 0, 0.6, 1); e >= 0.25 || e <= 0 {
		t.Errorf("ease at 0.25 = %v", e)
	}
	if cubicBezierEase(-1, 0.4, 0, 0.6, 1) != 0 || cubicBezierEase(2, 0.4, 0, 0.6, 1) != 1 {
		t.Error("easing must clamp outside [0, 1]")
	}

	for _, pal := range []Palette{DefaultLightPalette(), DefaultDarkPalette()} {
		rest := SurfaceInteriorBG(SurfaceVisual{Skeleton: true}, pal)
		dim := SurfaceInteriorBG(SurfaceVisual{Skeleton: true, PulsePhase: 0.4}, pal)
		if want := pal.Skeleton.BlendOver(pal.BG); rgb8(rest) != rgb8(want) {
			t.Errorf("%s: resting slab = %v, want %v", pal.Mode, rgb8(rest), rgb8(want))
		}
		if want := pal.Skeleton.WithAlpha(pal.Skeleton.A * 0.5).BlendOver(pal.BG); rgb8(dim) != rgb8(want) {
			t.Errorf("%s: slab at the pulse minimum = %v, want %v", pal.Mode, rgb8(dim), rgb8(want))
		}
		if g := SurfaceInteriorBG(SurfaceVisual{Skeleton: true, Glass: true}, pal); rgb8(g) != rgb8(pal.GlassSkeleton.BlendOver(pal.BG)) {
			t.Errorf("%s: glass slab = %v", pal.Mode, rgb8(g))
		}
		// Children are hidden: text takes the slab color.
		if got := SurfaceTextColor(SurfaceVisual{Skeleton: true, PulsePhase: 0.4}, pal); got != dim.ToStyleColor() {
			t.Errorf("%s: skeleton text = %+v, want the slab color", pal.Mode, got)
		}

		for _, size := range [][2]int{{14, 3}, {20, 6}} {
			cfg := SurfaceVisual{Skeleton: true, Elevation: 3, Focused: true}
			buf, rect := paintFidelity(size[0], size[1], cfg, pal, SourceTopLeft, fidelityKittyCaps(8, 15))
			if len(buf.Images) != 4 {
				t.Fatalf("%s %v: skeleton must draw its rounded box, got %d strips", pal.Mode, size, len(buf.Images))
			}
			r := flattenBuffer(buf)
			g := computeMorphPixelGeometry(rect, rect, cfg, 8, 15, term.GraphicsKitty)
			slab, bg := rgb8(rest), rgb8(pal.BG)
			if got := r.at(rect.X*8, rect.Y*15); !near3(got, bg, 1) {
				t.Errorf("%s %v: the rect corner must stay page-colored, got %v", pal.Mode, size, got)
			}
			if got := r.at(rect.X*8+int(g.padX), rect.Y*15+int(g.padY)); !near3(got, bg, 1) {
				t.Errorf("%s %v: the slab corner must be rounded, got %v", pal.Mode, size, got)
			}
			// No relief, border or focus line: the box edge is slab color straight away.
			if got := r.at(rect.X*8+60, rect.Y*15+int(g.padY)); !near3(got, slab, 1) {
				t.Errorf("%s %v: slab edge = %v, want %v", pal.Mode, size, got, slab)
			}
			if got := r.at(rect.X*8+60, rect.Y*15+int(g.padY)-1); !near3(got, bg, 1) {
				t.Errorf("%s %v: a skeleton has no shadow, got %v outside", pal.Mode, size, got)
			}
		}
	}

	// Text fallback: a solid rounded block.
	pal := DefaultLightPalette()
	buf := term.NewBuffer(16, 5)
	buf.Caps = term.Capabilities{ColorProfile: style.ProfileTrueColor}
	buf.Clear(pal.BG.ToStyleColor())
	PaintSurface(buf, term.Rect{X: 1, Y: 1, W: 14, H: 3}, SurfaceVisual{Skeleton: true}, pal, SourceTopLeft)
	if got := buf.At(8, 2).BG; got != SurfaceInteriorBG(SurfaceVisual{Skeleton: true}, pal).ToStyleColor() {
		t.Errorf("text-mode skeleton fill = %+v", got)
	}
}

// ---------------------------------------------------------------------------------------
// benchmark

// BenchmarkNeoKittyDialogBackdropFrame measures one frame with a DialogConfirm held open
// over a showcase page whose content keeps changing (160x45, 8x15 cells).
func BenchmarkNeoKittyDialogBackdropFrame(b *testing.B) {
	var setTickFn func(int)
	app := func(c *matrix.Ctx) matrix.Node {
		tick, setTick := matrix.UseState(c, 0)
		setTickFn = setTick
		return ThemeProvider(
			ThemeProviderProps{InitialMode: ModeLight, InitialRenderMode: RenderPixels},
			matrix.Col(
				matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.Pad(1), Gap: 1}},
				Card(CardProps{Elevation: 3, Shadow: true, Horizontal: true},
					Text(TextProps{Content: "Header tick"}),
					ThemeSelectors(ThemeSelectorsProps{ShowRenderMode: true}),
				),
				ThemePicker(ThemePickerProps{}),
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 1, Width: style.Pct(100)}},
					Card(CardProps{Title: "Raised +3", Elevation: 3, Shadow: true, FlexGrow: 1}, Text(TextProps{Content: "A"})),
					Card(CardProps{Title: "Inset -3", Elevation: -3, FlexGrow: 1}, Text(TextProps{Content: "B"})),
					Card(CardProps{Title: "Convex +4", Elevation: 4, Convex: true, Shadow: true, FlexGrow: 1}, Text(TextProps{Content: "C"})),
					Card(CardProps{Title: "Glass +2", Elevation: 2, Glass: true, Shadow: true, FlexGrow: 1}, Text(TextProps{Content: "D"})),
				),
				Divider(DividerProps{Label: "Interactive Controls", Elevation: -2}),
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 1}},
					Button(ButtonProps{Label: "Notify", Filled: true, Color: ColorPrimary}),
					Button(ButtonProps{Label: "Raised", Elevation: 3}),
					Button(ButtonProps{Label: "Dialog", Tinted: true, Color: ColorSecondary}),
					Button(ButtonProps{Label: "Glass", Glass: true, Elevation: 2}),
				),
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter}},
					LoadingMatrix(LoadingMatrixProps{Label: "Matrix"}),
					matrix.Box(matrix.HostProps{Style: style.Style{FlexGrow: 1}},
						ProgressBar(ProgressBarProps{Value: float64(50 + tick%2), Buffer: 80, ShowPercent: true}),
					),
				),
				DialogConfirm(DialogConfirmProps{Open: true, Title: "Confirm Morphonic Action", Message: "Apply the active OKLCH theme configuration?"}),
			),
		)
	}

	mem := term.NewMemoryTerminal(160, 45)
	caps := mem.Capabilities()
	caps.KittyGraphics = true
	caps.CellWidthPx = 8
	caps.CellHeightPx = 15
	mem.SetCapabilities(caps)

	h, err := harness.NewWithOptions(app, 160, 45, matrix.WithTerminal(mem))
	if err != nil {
		b.Fatal(err)
	}
	defer h.Close()

	setTickFn(1)
	h.Engine().FlushSync()
	setTickFn(0)
	h.Engine().FlushSync()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mem.ResetOutput()
		setTickFn(i)
		h.Engine().FlushSync()
	}
}

// BenchmarkNeoColdCapsuleRaster rasterizes the strips of raised 3-row buttons, the shape
// whose outer shadow is compressed the most, with the cache emptied every iteration.
func BenchmarkNeoColdCapsuleRaster(b *testing.B) {
	pal := DefaultLightPalette()
	buf := term.NewBuffer(196, 59)
	buf.Caps = fidelityKittyCaps(8, 15)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resetStripCaches()
		buf.Clear(pal.BG.ToStyleColor())
		for k := 0; k < 40; k++ {
			cfg := SurfaceVisual{Elevation: 1 + k%5, Glass: k%7 == 3, RenderMode: RenderPixels}
			if k%4 == 1 {
				cfg.Wave = 0.05 + float64(k)/45
			}
			PaintSurface(buf, term.Rect{X: 1 + (k%10)*14, Y: 1 + (k/10)*4, W: 8 + k%6, H: 3}, cfg, pal, SourceTopLeft)
		}
	}
}

// The reference skeleton pulses (3s cycle after a 1s delay). Button, Card and Pill skeletons
// follow it, in quantized steps that repeat exactly, and a non-skeleton surface never ticks.
func TestFidelitySkeletonSurfacesPulseOnReferenceCycle(t *testing.T) {
	h := newFidelityHarness(t, 60, 12, func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{Style: style.Style{Gap: 1}},
			Button(ButtonProps{Label: "Loading", Skeleton: true, TestID: "sk-btn"}),
			Pill(PillProps{Label: "Loading", Skeleton: true, TestID: "sk-pill"}),
			Card(CardProps{Skeleton: true, TestID: "sk-card"}, Text(TextProps{Content: "Loading"})),
		)
	})

	slab := func(id string) style.Color {
		n := h.FindByTestID(id)
		if n == nil || n.Rect.Empty() {
			t.Fatalf("missing %s", id)
		}
		return h.CellAt(n.Rect.X+n.Rect.W/2, n.Rect.Y+n.Rect.H/2).BG
	}

	ids := []string{"sk-btn", "sk-pill", "sk-card"}
	sample := func() map[string]style.Color {
		out := make(map[string]style.Color, len(ids))
		for _, id := range ids {
			out[id] = slab(id)
		}
		return out
	}
	expect := func(when string, got, want map[string]style.Color, same bool) {
		t.Helper()
		for _, id := range ids {
			if (got[id] == want[id]) != same {
				t.Fatalf("%s at %s: slab %v vs %v (want equal=%v)", id, when, got[id], want[id], same)
			}
		}
	}

	rest := sample()
	h.AdvanceClock(900 * time.Millisecond) // t=0.9s: still inside the 1s delay
	expect("0.9s (delay)", sample(), rest, true)
	h.AdvanceClock(1300 * time.Millisecond) // t=2.2s: 40% keyframe, the slab is faintest
	faint := sample()
	expect("2.2s (40% keyframe)", faint, rest, false)
	h.AdvanceClock(1500 * time.Millisecond) // t=3.7s: 90%, inside the hold segment
	expect("3.7s (hold)", sample(), rest, true)
	h.AdvanceClock(1500 * time.Millisecond) // t=5.2s: one full cycle after the first faint frame
	expect("5.2s (repeat)", sample(), faint, true)
}

// paletteComponent is one scalar component of a Palette, found by reflection.
type paletteComponent struct {
	path string
	// at returns the component inside p, settable.
	at func(p *Palette) reflect.Value
}

// paletteComponents walks Palette by reflection down to its scalar components. A component
// of a kind it cannot vary fails the test: paletteKeyOf might not encode it either.
func paletteComponents(t *testing.T) []paletteComponent {
	t.Helper()
	var out []paletteComponent
	var walk func(typ reflect.Type, path string, at func(*Palette) reflect.Value)
	walk = func(typ reflect.Type, path string, at func(*Palette) reflect.Value) {
		switch typ.Kind() {
		case reflect.Struct:
			for i := range typ.NumField() {
				if f := typ.Field(i); f.Name != "_" {
					walk(f.Type, path+"."+f.Name, func(p *Palette) reflect.Value { return settableValue(at(p).Field(i)) })
				}
			}
		case reflect.Array:
			for i := range typ.Len() {
				walk(typ.Elem(), fmt.Sprintf("%s[%d]", path, i), func(p *Palette) reflect.Value { return at(p).Index(i) })
			}
		case reflect.Float64, reflect.Bool,
			reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			out = append(out, paletteComponent{path: path, at: at})
		default:
			t.Fatalf("%s is a %s: paletteLayout has no cache-key encoding for it", path, typ.Kind())
		}
	}
	walk(reflect.TypeFor[Palette](), "Palette", func(p *Palette) reflect.Value { return reflect.ValueOf(p).Elem() })
	return out
}

// settableValue makes an unexported field settable too.
func settableValue(v reflect.Value) reflect.Value {
	if v.CanSet() {
		return v
	}
	return reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem()
}

// varyComponent changes v to another value of its kind.
func varyComponent(v reflect.Value) {
	switch {
	case v.CanFloat():
		v.SetFloat(v.Float() + 0.125)
	case v.Kind() == reflect.Bool:
		v.SetBool(!v.Bool())
	case v.CanInt():
		v.SetInt(v.Int() ^ 1)
	default:
		v.SetUint(v.Uint() ^ 1)
	}
}

// negateFirstZero returns p with its first zero float component written as -0, which ==
// still finds equal to p.
func negateFirstZero(t *testing.T, comps []paletteComponent, p Palette) Palette {
	t.Helper()
	for _, c := range comps {
		if v := c.at(&p); v.CanFloat() && v.Float() == 0 {
			v.SetFloat(math.Copysign(0, -1))
			return p
		}
	}
	t.Fatal("the palette has no zero component")
	return p
}

func paletteKeyBases() []Palette {
	teal := OKLCH(0.30, 0.05, 200)
	light := DefaultLightPalette()
	return []Palette{
		DefaultLightPalette(),
		DefaultDarkPalette(),
		BuildPalette(PaletteOptions{Mode: ModeDark, Background: &teal, ShadowIntensity: 0.1}),
		*disabledBorderPalette(&light),
	}
}

// The palette key encoding itself (no remembered keys in front) separates palettes that
// differ in any one component, found by reflection, keys == palettes (signed zeros
// included) alike, and marks a palette holding a NaN uncacheable.
func TestPaletteKeyEncodingSeparatesEveryComponent(t *testing.T) {
	comps := paletteComponents(t)
	for bi, base := range paletteKeyBases() {
		k := encodePaletteKey(&base)
		if !k.cacheable() {
			t.Fatalf("palette %d is not cacheable", bi)
		}
		if signed := negateFirstZero(t, comps, base); encodePaletteKey(&signed) != k {
			t.Errorf("palette %d with a -0 component is keyed apart from the original", bi)
		}
		for _, c := range comps {
			p := base
			varyComponent(c.at(&p))
			if encodePaletteKey(&p) == k {
				t.Errorf("palette %d with %s changed has the original's key", bi, c.path)
			}
			if c.at(&p).CanFloat() {
				p = base
				c.at(&p).SetFloat(math.NaN())
				if encodePaletteKey(&p).cacheable() {
					t.Errorf("palette %d with a NaN %s is cacheable", bi, c.path)
				}
			}
		}
	}
}

var paletteKeySink paletteKey

// BenchmarkNeoKittyWarmSurfacePaint repaints a set of Kitty surfaces whose strips are all
// cached: the per-surface cost of a frame once nothing needs rasterizing.
func BenchmarkNeoKittyWarmSurfacePaint(b *testing.B) {
	pal := DefaultLightPalette()
	set := textPerimeterBenchSet()
	buf := term.NewBuffer(196, 59)
	buf.Caps = fidelityKittyCaps(8, 15)
	bg := pal.BG.ToStyleColor()
	paint := func() {
		buf.Clear(bg)
		for _, x := range set {
			cfg := x.cfg
			cfg.RenderMode = RenderPixels
			PaintSurface(buf, x.r, cfg, pal, SourceTopLeft)
		}
	}
	resetStripCaches()
	paint()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		paint()
	}
}

// stripSpanCase builds the strips of one surface the way paintNativePixelPerimeter does.
type stripSpanCase struct {
	sb     stripBuilder
	strips [4]term.Rect
}

func newStripSpanCase(rect term.Rect, cfg SurfaceVisual, pal *Palette, src LightSource, proto term.GraphicsMode, caps term.Capabilities) (stripSpanCase, bool) {
	cfg.Elevation = CoerceElevation(cfg.Elevation, MinElevation, MaxElevation)
	body := surfaceBodyRect(rect, cfg)
	if body.H < 2 {
		return stripSpanCase{}, false
	}
	if _, ok := surfacePixelInterior(rect, body, cfg); !ok {
		return stripSpanCase{}, false
	}
	bufCW, bufCH := term.SubcellDimensions(proto, caps)
	physCW, physCH := physicalCellPixels(caps)
	uniform, uniformRGB := true, [3]float64{}
	if proto != term.GraphicsKitty {
		_, uniformRGB, uniform = isUniformPerimeterBG(rect, body, cfg, nil, pal.BG)
	}
	bgOK := surfaceBodyColor(cfg, body, pal)
	ml := resolveMorphLighting(cfg, bgOK, pal, src)
	geom := computeMorphPixelGeometry(rect, body, cfg, physCW, physCH, proto)
	ct := newMorphColorTable(cfg, ml, pal, &geom)
	rows := body.X - rect.X + 1
	midH := rect.H - 2*rows
	c := stripSpanCase{
		sb: stripBuilder{
			rect: rect, geom: &geom, ct: &ct, fallback: pal.BG, uniform: uniform, uniformRGB: uniformRGB,
			bufCW: bufCW, bufCH: bufCH, physCW: physCW, physCH: physCH, spanRows: rows,
		},
		strips: [4]term.Rect{
			{X: rect.X, Y: rect.Y, W: rect.W, H: rows},
			{X: rect.X, Y: rect.Y + rect.H - rows, W: rect.W, H: rows},
			{X: rect.X, Y: rect.Y + rows, W: rows, H: midH},
			{X: rect.X + rect.W - rows, Y: rect.Y + rows, W: rows, H: midH},
		},
	}
	return c, uniform
}

// perPixelStrip rasterizes strip one pixel at a time, with no span reuse.
func (c *stripSpanCase) perPixelStrip(strip term.Rect) *term.PixelBuffer {
	sb := &c.sb
	pb := term.NewPixelBuffer(strip.W*sb.bufCW, strip.H*sb.bufCH)
	relStartX := float64(strip.X-sb.rect.X) * float64(sb.physCW)
	relStartY := float64(strip.Y-sb.rect.Y) * float64(sb.physCH)
	stepX := float64(sb.physCW) / float64(sb.bufCW)
	stepY := float64(sb.physCH) / float64(sb.bufCH)
	for sy := 0; sy < pb.Height; sy++ {
		py := relStartY + (float64(sy)+0.5)*stepY
		for sx := 0; sx < pb.Width; sx++ {
			px := relStartX + (float64(sx)+0.5)*stepX
			r, g, b, a := evalMorphPixel(px, py, sb.geom, sb.ct, sb.uniformRGB)
			off := (sy*pb.Width + sx) * 4
			pb.Pix[off], pb.Pix[off+1], pb.Pix[off+2], pb.Pix[off+3] = r, g, b, a
		}
	}
	return pb
}

// Perimeter strips repeat one column along the top and bottom edges and one row down the
// sides instead of rasterizing every pixel; the result is the per-pixel raster, byte for
// byte, for every shape, state, light source, palette and cell size, Kitty and Sixel alike.
func TestPerimeterStripSpansMatchPerPixelRaster(t *testing.T) {
	from := func(v SurfaceVisual) *SurfaceVisual { return &v }
	visuals := []SurfaceVisual{
		{Elevation: 0},
		{Elevation: 1, Rounded: RadiusNone},
		{Elevation: 2, Shadow: true},
		{Elevation: 3, Shadow: true, Rounded: RadiusLG},
		{Elevation: 5, Shadow: true, Rounded: RadiusPill},
		{Elevation: 4, Rounded: RadiusSM, Color: ColorError},
		{Elevation: -1},
		{Elevation: -3, Shadow: true},
		{Elevation: -5, Rounded: RadiusLG},
		{Elevation: -2, Pressed: true, Focused: true},
		{Elevation: -4, Pressed: true, Shadow: true},
		{Elevation: 4, Convex: true, Shadow: true},
		{Elevation: 2, Convex: true, Tinted: true},
		{Elevation: 2, Glass: true, Shadow: true},
		{Elevation: 3, Glass: true, Hovered: true},
		{Elevation: 0, Glass: true, Focused: true},
		{Elevation: 2, Opaque: true, Shadow: true},
		{Elevation: 2, Borderless: true},
		{Elevation: 2, Wave: 0.2},
		{Elevation: 3, Wave: 0.65, Shadow: true},
		{Elevation: 2, Wave: 0.4, WaveCoalesce: true, Shadow: true},
		{Elevation: 4, Glass: true, Wave: 0.9},
		{Elevation: 2, tweenFrom: from(SurfaceVisual{Elevation: -2}), tweenT: 0.4},
		{Elevation: -3, Shadow: true, tweenFrom: from(SurfaceVisual{Elevation: 3, Shadow: true}), tweenT: 0.6},
	}
	targets := []struct {
		proto term.GraphicsMode
		caps  term.Capabilities
	}{
		{term.GraphicsKitty, fidelityKittyCaps(8, 15)},
		{term.GraphicsKitty, fidelityKittyCaps(11, 23)},
		{term.GraphicsSixel, fidelitySixelCaps(7, 18)},
	}
	sizes := [][2]int{{12, 5}, {16, 22}, {9, 40}}
	spans := 0
	for _, pal := range []Palette{DefaultLightPalette(), DefaultDarkPalette()} {
		for ti, tg := range targets {
			for vi, vis := range visuals {
				for si, sz := range sizes {
					src := LightSource((ti + vi + si) % 4)
					c, ok := newStripSpanCase(term.Rect{X: 3, Y: 2, W: sz[0], H: sz[1]}, vis, &pal, src, tg.proto, tg.caps)
					if !ok {
						continue
					}
					name := fmt.Sprintf("%v palette, %v %dx%d cells, %+v, %dx%d, light %d", pal.Mode, tg.proto, tg.caps.CellWidthPx, tg.caps.CellHeightPx, vis, sz[0], sz[1], src)
					for i, strip := range c.strips {
						if strip.Empty() {
							continue
						}
						got, want := c.sb.build(strip, i < 2), c.perPixelStrip(strip)
						if !bytes.Equal(got.Pix, want.Pix) {
							t.Fatalf("%s: strip %d differs from the per-pixel raster", name, i)
						}
						if ref, end := c.sb.sideSpan(strip); i >= 2 && end > ref+4 {
							spans++
						}
					}
				}
			}
		}
	}
	if spans < 100 {
		t.Fatalf("only %d side strips repeated a row: the comparison barely covers the side span", spans)
	}
}

// BenchmarkNeoColdTallStripRaster rasterizes the strips of tall surfaces (side panels,
// dialogs, sidebars), whose left and right strips hold most of their pixels, with the strip
// cache emptied every iteration.
func BenchmarkNeoColdTallStripRaster(b *testing.B) {
	pal := DefaultLightPalette()
	type s struct {
		r   term.Rect
		cfg SurfaceVisual
	}
	set := []s{
		{term.Rect{X: 1, Y: 1, W: 40, H: 54}, SurfaceVisual{Elevation: 3, Shadow: true}},
		{term.Rect{X: 42, Y: 1, W: 40, H: 54}, SurfaceVisual{Elevation: -3}},
		{term.Rect{X: 83, Y: 1, W: 36, H: 40}, SurfaceVisual{Elevation: 4, Convex: true, Shadow: true}},
		{term.Rect{X: 120, Y: 1, W: 36, H: 40}, SurfaceVisual{Elevation: 2, Glass: true, Shadow: true}},
		{term.Rect{X: 157, Y: 1, W: 36, H: 30}, SurfaceVisual{Elevation: 0}},
	}
	buf := term.NewBuffer(196, 59)
	buf.Caps = fidelityKittyCaps(8, 15)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resetStripCaches()
		buf.Clear(pal.BG.ToStyleColor())
		for _, x := range set {
			cfg := x.cfg
			cfg.RenderMode = RenderPixels
			PaintSurface(buf, x.r, cfg, pal, SourceTopLeft)
		}
	}
}

// mixTestColors returns palette tokens and edge cases: opaque, translucent, transparent,
// out-of-gamut, black and white.
func mixTestColors() []OKLCHColor {
	cols := []OKLCHColor{Transparent, White, Black, OKLCH(0.85, 0.302, 264.2), OKLCHA(0.5, 0.3, 30, 0.5), OKLCHA(0.7, 0.1, 140, 0.03)}
	for _, p := range []Palette{DefaultLightPalette(), DefaultDarkPalette()} {
		cols = append(cols, p.BG, p.FG, p.Border, p.Border.BlendOver(p.BG), p.ShadowLight, p.ShadowDark,
			p.GlassBG, p.GlassBorder, p.Backdrop, p.Primary, p.Error, p.Success)
	}
	return cols
}

func sameColorBits(a, b OKLCHColor) bool {
	for _, f := range [4][2]float64{{a.L, b.L}, {a.C, b.C}, {a.H, b.H}, {a.A, b.A}} {
		if math.Float64bits(f[0]) != math.Float64bits(f[1]) {
			return false
		}
	}
	return true
}

// A pair of colors converted to sRGB once mixes at any ratio, out-of-range and NaN ratios
// included, to exactly the color MixSRGB returns for it.
func TestSRGBMixMatchesMixSRGB(t *testing.T) {
	ratios := []float64{-0.5, 0, 1e-9, 0.001, 0.5, 0.999999, 1, 1.5, math.NaN()}
	for k := 0; k <= 16; k++ {
		w := float64(k) / 16
		ratios = append(ratios, 0.20+0.80*w, 0.25+0.75*(1.0-w), (0.5-w/2)*0.42*0.8)
	}
	cols := mixTestColors()
	for _, a := range cols {
		for _, b := range cols {
			m := newSRGBMix(a, b)
			for _, r := range ratios {
				if got, want := m.at(r), MixSRGB(a, b, r); !sameColorBits(got, want) {
					t.Fatalf("mix of %v and %v at %v: %v, MixSRGB gives %v", a, b, r, got, want)
				}
			}
		}
	}
}

// textPerimeterBenchSet is a showcase-like set of surfaces whose RenderText perimeters are
// shaded per cell: raised, inset, pressed and convex outlines, shadowed glass, flat outlines
// and 3-row capsules, tinted, colored and focused.
func textPerimeterBenchSet() []struct {
	r   term.Rect
	cfg SurfaceVisual
} {
	type s = struct {
		r   term.Rect
		cfg SurfaceVisual
	}
	set := []s{
		{term.Rect{X: 1, Y: 1, W: 190, H: 6}, SurfaceVisual{Elevation: 3, Shadow: true}},
		{term.Rect{X: 1, Y: 8, W: 60, H: 3}, SurfaceVisual{Elevation: -2}},
		{term.Rect{X: 64, Y: 8, W: 60, H: 3}, SurfaceVisual{Elevation: 0}},
		{term.Rect{X: 1, Y: 12, W: 190, H: 26}, SurfaceVisual{Elevation: 2}},
		{term.Rect{X: 3, Y: 14, W: 44, H: 7}, SurfaceVisual{Elevation: 3, Shadow: true}},
		{term.Rect{X: 50, Y: 14, W: 44, H: 7}, SurfaceVisual{Elevation: -3}},
		{term.Rect{X: 98, Y: 14, W: 44, H: 7}, SurfaceVisual{Elevation: 4, Convex: true, Shadow: true}},
		{term.Rect{X: 146, Y: 14, W: 44, H: 7}, SurfaceVisual{Elevation: 2, Glass: true, Shadow: true}},
		{term.Rect{X: 3, Y: 28, W: 44, H: 7}, SurfaceVisual{Elevation: 0, Glass: true}},
		{term.Rect{X: 50, Y: 28, W: 44, H: 7}, SurfaceVisual{Elevation: 2, Focused: true}},
	}
	for i := 0; i < 8; i++ {
		set = append(set, s{term.Rect{X: 3 + i*13, Y: 40, W: 12, H: 3}, SurfaceVisual{Elevation: 1 + i%5, Tinted: i%3 == 0, Color: ColorRole(i % 4), Pressed: i == 2, Glass: i == 5}})
	}
	return set
}

// BenchmarkNeoTextPerimeterPaint paints a showcase-like set of surfaces in RenderText, where
// every border cell of a raised, inset or glass outline carries its own blended color.
func BenchmarkNeoTextPerimeterPaint(b *testing.B) {
	set := textPerimeterBenchSet()
	for _, pal := range []struct {
		name string
		p    Palette
	}{{"light", DefaultLightPalette()}, {"dark", DefaultDarkPalette()}} {
		b.Run(pal.name, func(b *testing.B) {
			buf := term.NewBuffer(196, 59)
			bg := pal.p.BG.ToStyleColor()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				buf.Clear(bg)
				for _, x := range set {
					cfg := x.cfg
					cfg.RenderMode = RenderText
					PaintSurface(buf, x.r, cfg, pal.p, SourceTopLeft)
				}
			}
		})
	}
}
