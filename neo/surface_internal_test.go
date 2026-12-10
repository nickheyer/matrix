package neo

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// textBackdrop gives every cell behind a surface its own color.
func textBackdrop(x, y int) style.Color {
	return style.RGB(uint8(30+x*7), uint8(140+y*11), uint8(200-(x+y)%5*9))
}

// paintTextOverBackdrop paints vis in RenderText into rect over textBackdrop, through clip.
func paintTextOverBackdrop(w, h int, rect, clip term.Rect, vis SurfaceVisual, pal Palette, src LightSource) *term.Buffer {
	buf := term.NewBuffer(w, h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			buf.SetCell(x, y, term.Cell{Rune: ' ', Width: 1, FG: style.Default, BG: textBackdrop(x, y)})
		}
	}
	vis.RenderMode = RenderText
	buf.PushClip(clip)
	PaintSurface(buf, rect, vis, pal, src)
	buf.PopClip()
	return buf
}

// In RenderText the cells of a curved outline (╭─╮│╰─╯) keep the background behind the
// surface, as filled outlines do; in the page color they would square off the rounded
// corners of any surface over another backdrop (a button on a filled or convex panel).
func TestCurvedTextOutlinesKeepTheBackdropBehindThem(t *testing.T) {
	visuals := []SurfaceVisual{
		{Elevation: 0},
		{Elevation: 0, Hovered: true, Color: ColorSuccess},
		{Elevation: 0, Tinted: true, Focused: true},
		{Elevation: 0, Glass: true},
		{Elevation: 2},
		{Elevation: 3, Shadow: true, Color: ColorError},
		{Elevation: 2, Opaque: true, Focused: true},
		{Elevation: -2},
		{Elevation: -3, Pressed: true},
		{Elevation: 4, Convex: true, Shadow: true},
		{Elevation: 2, Glass: true, Shadow: true},
		{Elevation: 1, Glass: true, Tinted: true, Focused: true},
		// Right before as well: filled half-blocks and the open rim of unshadowed glass.
		{Elevation: 2, Filled: true, Color: ColorPrimary},
		{Elevation: 3, Glass: true},
	}
	for _, pal := range []Palette{DefaultLightPalette(), DefaultDarkPalette()} {
		for _, vis := range visuals {
			if x, y, got := firstOutlineCellOffBackdrop(t, vis, pal); got != nil {
				t.Errorf("%v palette, %+v: outline cell (%d,%d) %q has background %v, the backdrop behind it is %v",
					pal.Mode, vis, x, y, got.Rune, got.BG, textBackdrop(x, y))
			}
		}
	}
}

// firstOutlineCellOffBackdrop paints vis over a backdrop at several sizes, light sources and
// clips, and returns the first outline cell inside the clip whose background is not the
// backdrop behind it. A cell outside the clip that was painted at all fails the test.
func firstOutlineCellOffBackdrop(t *testing.T, vis SurfaceVisual, pal Palette) (int, int, *term.Cell) {
	t.Helper()
	for _, sz := range [][2]int{{12, 3}, {20, 7}, {9, 2}, {6, 5}} {
		rect := term.Rect{X: 2, Y: 1, W: sz[0], H: sz[1]}
		body := surfaceBodyRect(rect, vis)
		for src := SourceTopLeft; src <= SourceBottomLeft; src++ {
			for _, clip := range []term.Rect{
				{X: 0, Y: 0, W: 40, H: 20},
				{X: 2 + sz[0]/2, Y: 0, W: 40, H: 20},
				{X: 0, Y: 2, W: 4 + sz[0]/2, H: 20},
			} {
				buf := paintTextOverBackdrop(40, 20, rect, clip, vis, pal, src)
				for y := body.Y; y < body.Y+body.H; y++ {
					for x := body.X; x < body.X+body.W; x++ {
						if y != body.Y && y != body.Y+body.H-1 && x != body.X && x != body.X+body.W-1 {
							continue
						}
						c := buf.At(x, y)
						if !clip.Contains(x, y) {
							if c.BG != textBackdrop(x, y) || c.Rune != ' ' {
								t.Fatalf("%+v: cell (%d,%d) outside clip %v was painted: %+v", vis, x, y, clip, c)
							}
							continue
						}
						if c.BG != textBackdrop(x, y) {
							return x, y, &c
						}
					}
				}
			}
		}
	}
	return 0, 0, nil
}

// ---------------------------------------------------------------------------------------
// elevation tables and geometry

// ---------------------------------------------------------------------------------------
// strips: alpha, containment, caching

type fidelityCase struct {
	name string
	w, h int
	cfg  SurfaceVisual
}

func fidelityCases() []fidelityCase {
	cs := []fidelityCase{
		{"flat", 14, 3, SurfaceVisual{}},
		{"flat-hover-primary", 14, 3, SurfaceVisual{Hovered: true, Color: ColorPrimary}},
		{"focus", 14, 3, SurfaceVisual{Elevation: 2, Focused: true}},
		{"pressed", 14, 3, SurfaceVisual{Elevation: -2, Pressed: true}},
		{"convex", 20, 6, SurfaceVisual{Elevation: 4, Convex: true, Shadow: true}},
		{"glass-raised", 20, 6, SurfaceVisual{Elevation: 2, Glass: true, Shadow: true}},
		{"glass-flat", 14, 3, SurfaceVisual{Glass: true, Hovered: true}},
		{"glass-inset", 14, 3, SurfaceVisual{Elevation: -2, Glass: true}},
		{"glass-focus", 14, 3, SurfaceVisual{Elevation: 2, Glass: true, Focused: true}},
		{"tinted", 14, 3, SurfaceVisual{Elevation: 3, Tinted: true, Color: ColorPrimary}},
		{"filled", 14, 3, SurfaceVisual{Elevation: 3, Filled: true, Color: ColorPrimary}},
		{"opaque", 20, 6, SurfaceVisual{Elevation: 3, Opaque: true, Shadow: true}},
		{"skeleton", 14, 3, SurfaceVisual{Skeleton: true, PulsePhase: 0.2}},
		{"pulse", 20, 6, SurfaceVisual{Elevation: 3, Shadow: true, Wave: 0.3}},
		{"coalesce", 14, 3, SurfaceVisual{Elevation: 3, Wave: 0.6, WaveCoalesce: true}},
		{"borderless-raised", 14, 3, SurfaceVisual{Elevation: 2, Borderless: true}},
		{"cap-inset", 10, 1, SurfaceVisual{Elevation: -2, Borderless: true}},
		{"cap-filled", 10, 1, SurfaceVisual{Filled: true, Color: ColorError, Rounded: RadiusPill}},
		{"cap-glass", 10, 1, SurfaceVisual{Glass: true, Tinted: true}},
	}
	for n := 1; n <= MaxElevation; n++ {
		cs = append(cs,
			fidelityCase{fmt.Sprintf("raised-%d-halo", n), 20, 6, SurfaceVisual{Elevation: n, Shadow: true}},
			fidelityCase{fmt.Sprintf("raised-%d", n), 20, 5, SurfaceVisual{Elevation: n}},
			fidelityCase{fmt.Sprintf("raised-%d-capsule", n), 14, 3, SurfaceVisual{Elevation: n}},
			fidelityCase{fmt.Sprintf("inset-%d", n), 20, 5, SurfaceVisual{Elevation: -n}},
		)
	}
	return cs
}

// The outer shadow (and pulse wave) stays inside the cells the surface owns and tapers to
// zero at the strip edge: the outermost pixels of every strip add nothing.
func TestFidelityShadowTapersToZeroAtStripEdge(t *testing.T) {
	for _, pal := range []Palette{DefaultLightPalette(), DefaultDarkPalette()} {
		for _, src := range []LightSource{SourceTopLeft, SourceBottomRight} {
			for _, c := range fidelityCases() {
				if c.h == 1 {
					continue
				}
				buf, rect := paintFidelity(c.w, c.h, c.cfg, pal, src, fidelityKittyCaps(8, 15))
				if len(buf.Images) == 0 {
					t.Fatalf("%s: no strips", c.name)
				}
				x0, y0 := rect.X*8, rect.Y*15
				x1, y1 := (rect.X+rect.W)*8-1, (rect.Y+rect.H)*15-1
				for _, pl := range buf.Images {
					pb := pl.Pixels
					for py := 0; py < pb.Height; py++ {
						for px := 0; px < pb.Width; px++ {
							gx, gy := pl.Rect.X*8+px, pl.Rect.Y*15+py
							if gx != x0 && gx != x1 && gy != y0 && gy != y1 {
								continue
							}
							if a := pb.Pix[(py*pb.Width+px)*4+3]; a > 1 {
								t.Fatalf("%s %s %s: alpha %d at the surface edge (%d,%d)", pal.Mode, src, c.name, a, gx-x0, gy-y0)
							}
						}
					}
				}
			}
		}
	}
}

// Strips are cached: identical inputs give byte-identical pixels, and every shading input
// is part of the key.
func TestFidelityStripCacheKeyCoversEveryInput(t *testing.T) {
	pal := DefaultLightPalette()
	caps := fidelityKittyCaps(8, 15)
	strips := func(cfg SurfaceVisual) []term.ImagePlacement {
		buf, _ := paintFidelity(16, 5, cfg, pal, SourceTopLeft, caps)
		return buf.Images
	}
	base := SurfaceVisual{Elevation: 3, Shadow: true}

	resetStripCaches()
	first := strips(base)
	again := strips(base)
	for i := range first {
		if first[i].Pixels != again[i].Pixels || first[i].Hash != again[i].Hash {
			t.Fatalf("strip %d: a repeated paint must reuse the cached raster", i)
		}
	}
	saved := make([][]uint8, len(first))
	for i := range first {
		saved[i] = append([]uint8(nil), first[i].Pixels.Pix...)
	}
	resetStripCaches()
	fresh := strips(base)
	for i := range fresh {
		if fresh[i].Pixels == first[i].Pixels {
			t.Fatalf("strip %d: cache was not cleared", i)
		}
		if string(fresh[i].Pixels.Pix) != string(saved[i]) || fresh[i].Hash != first[i].Hash {
			t.Fatalf("strip %d: identical inputs must produce byte-identical pixels", i)
		}
	}

	differs := func(name string, a, b SurfaceVisual) {
		t.Helper()
		x, y := strips(a), strips(b)
		same := len(x) == len(y)
		for i := 0; same && i < len(x); i++ {
			same = string(x[i].Pixels.Pix) == string(y[i].Pixels.Pix)
		}
		if same {
			t.Errorf("%s: the two visuals share strips", name)
		}
	}
	wave := base
	wave.Wave = 0.3
	differs("Wave", base, wave)
	coal := wave
	coal.WaveCoalesce = true
	differs("WaveCoalesce", wave, coal)
	wave2 := wave
	wave2.Wave = 0.5
	differs("Wave phase", wave, wave2)
	rest := SurfaceVisual{Elevation: 2, Shadow: true, Wave: 0.3, waveElev: 3}
	rest2 := rest
	rest2.waveElev = 5
	differs("waveElev", rest, rest2)
	opaque := base
	opaque.Opaque = true
	differs("Opaque", base, opaque)
	from := SurfaceVisual{Elevation: 1, Shadow: true}
	tw := base
	tw.tweenFrom, tw.tweenT = &from, 0.5
	differs("tween", base, tw)
	tw2 := tw
	tw2.tweenT = 2.0 / 3.0
	differs("tween progress", tw, tw2)
	from2 := SurfaceVisual{Elevation: 5, Shadow: true}
	tw3 := tw
	tw3.tweenFrom = &from2
	differs("tween origin", tw, tw3)
	sk := SurfaceVisual{Skeleton: true, Shadow: true}
	sk2 := sk
	sk2.PulsePhase = 0.4
	differs("PulsePhase", sk, sk2)

	// Phases are quantized so repeated cycles land on the same rasters.
	q1, q2 := wave, wave
	q1.Wave, q2.Wave = 0.3, 0.3004
	a, b := strips(q1), strips(q2)
	for i := range a {
		if a[i].Pixels != b[i].Pixels {
			t.Fatalf("strip %d: phases within one quantum must share a raster", i)
		}
	}
	if quantizeWave(0) != 0 || quantizeWave(1) != 1 || quantizeWave(1.25) != 0.25 || quantizeWave(0.0001) != 1 {
		t.Errorf("quantizeWave: %v %v %v %v", quantizeWave(0), quantizeWave(1), quantizeWave(1.25), quantizeWave(0.0001))
	}
}

// Borderless removes the border line, never the relief.
func TestFidelityBorderlessKeepsRelief(t *testing.T) {
	pal := DefaultLightPalette()
	caps := fidelityKittyCaps(8, 15)

	// 3+ rows: the full relief, identical to the bordered surface (raised has no line).
	a, _ := paintFidelity(14, 3, SurfaceVisual{Elevation: 2, Borderless: true}, pal, SourceTopLeft, caps)
	b, _ := paintFidelity(14, 3, SurfaceVisual{Elevation: 2}, pal, SourceTopLeft, caps)
	if len(a.Images) != 4 {
		t.Fatalf("borderless raised 3-row surface: %d strips, want 4", len(a.Images))
	}
	for i := range a.Images {
		if string(a.Images[i].Pixels.Pix) != string(b.Images[i].Pixels.Pix) {
			t.Fatalf("strip %d: borderless must not change the relief of a raised surface", i)
		}
	}
	// ...but it does remove the flat border.
	flat, _ := paintFidelity(14, 3, SurfaceVisual{Borderless: true}, pal, SourceTopLeft, caps)
	if len(flat.Images) != 0 {
		t.Fatal("borderless flat surface must draw nothing")
	}
	// Two rows have no room for relief.
	two, _ := paintFidelity(14, 2, SurfaceVisual{Elevation: -2, Borderless: true}, pal, SourceTopLeft, caps)
	if len(two.Images) != 0 || two.At(5, 1).BG != pal.BG.ToStyleColor() {
		t.Fatal("a 2-row borderless surface stays untouched")
	}

	// 1 row: a recessed chip is a flat well with rounded caps; elevation -2 equals BGInset.
	for _, e := range []int{-1, -2, -3, -5} {
		cfg := SurfaceVisual{Elevation: e, Borderless: true, Hovered: true}
		buf, rect := paintFidelity(10, 1, cfg, pal, SourceTopLeft, caps)
		if len(buf.Images) != 2 {
			t.Fatalf("1-row inset %d: %d caps, want 2", e, len(buf.Images))
		}
		want := surfaceWellTone(e, &pal).ToStyleColor()
		if got := buf.At(rect.X+4, rect.Y).BG; got != want {
			t.Fatalf("1-row inset %d fill = %+v, want %+v", e, got, want)
		}
		if got := buf.At(rect.X, rect.Y).BG; got != pal.BG.ToStyleColor() {
			t.Fatalf("1-row inset %d: the cap cell must keep what is behind it, got %+v", e, got)
		}
		r := flattenBuffer(buf)
		if got := r.at(rect.X*8+7, rect.Y*15+7); !near3(got, rgb8(surfaceWellTone(e, &pal)), 12) {
			t.Fatalf("1-row inset %d: cap center = %v", e, got)
		}
		if got := r.at(rect.X*8, rect.Y*15); !near3(got, rgb8(pal.BG), 1) {
			t.Fatalf("1-row inset %d: cap corner must be clear, got %v", e, got)
		}
	}
	darkPal := DefaultDarkPalette()
	if rgb8(surfaceWellTone(-2, &pal)) != rgb8(pal.BGInset) || rgb8(surfaceWellTone(-2, &darkPal)) != rgb8(darkPal.BGInset) {
		t.Error("well tone at -2 must equal BGInset")
	}
	if !(rgb8(surfaceWellTone(-1, &pal))[0] > rgb8(surfaceWellTone(-3, &pal))[0]) {
		t.Error("deeper wells must be darker")
	}
	one, _ := paintFidelity(10, 1, SurfaceVisual{Elevation: 2, Borderless: true}, pal, SourceTopLeft, caps)
	if len(one.Images) != 0 || one.At(5, 1).BG != pal.BG.ToStyleColor() {
		t.Fatal("a 1-row raised borderless chip has no room for relief and stays untouched")
	}

	// Layout: a borderless surface with an elevation reserves the ring its relief needs.
	pad := computeSurfaceFramePadding(SurfaceProps{Elevation: 2, Borderless: true}, SurfaceVisual{Elevation: 2, Borderless: true}, term.Rect{})
	if pad.Top != 1 || pad.Bottom != 1 || pad.Left != 1 || pad.Right != 1 {
		t.Fatalf("borderless raised frame padding = %+v, want a 1-cell ring", pad)
	}
	pad = computeSurfaceFramePadding(SurfaceProps{Hover: -1, Borderless: true, Padding: style.PadXY(2, 0)}, SurfaceVisual{Borderless: true}, term.Rect{})
	if pad.Top != 1 || pad.Bottom != 1 || pad.Left != 2 || pad.Right != 2 {
		t.Fatalf("existing padding must host the ring: %+v", pad)
	}
	pad = computeSurfaceFramePadding(SurfaceProps{Borderless: true}, SurfaceVisual{Borderless: true}, term.Rect{})
	if pad.Top != 0 || pad.Left != 0 {
		t.Fatalf("a borderless surface with no elevation reserves nothing: %+v", pad)
	}
	pad = computeSurfaceFramePadding(SurfaceProps{Active: -2, Borderless: true, Height: style.Cells(1)}, SurfaceVisual{Borderless: true}, term.Rect{})
	if pad.Top != 0 || pad.Left != 0 {
		t.Fatalf("an explicit 1-row chip stays inline: %+v", pad)
	}
}

// ---------------------------------------------------------------------------------------
// state transitions

func TestFidelityStateTransitionMachine(t *testing.T) {
	rest := SurfaceVisual{Elevation: 3}
	hover := SurfaceVisual{Elevation: 2, Hovered: true}
	press := SurfaceVisual{Elevation: -2, Hovered: true, Active: true}

	var st surfaceTween
	if v := st.advance(rest, 0, true); v.tweenFrom != nil {
		t.Fatal("the first render has nothing to transition from")
	}
	// 0.3s ease-out in six 50ms steps; the first frame already shows progress.
	v := st.advance(hover, 0, true)
	if v.tweenFrom == nil || *v.tweenFrom != rest || v.tweenT != 1.0/6 || v.Elevation != 2 {
		t.Fatalf("hover start = from %+v t %v", v.tweenFrom, v.tweenT)
	}
	if again := st.advance(hover, 0, true); again.tweenT != v.tweenT {
		t.Fatal("a re-render without a tick must not advance the transition")
	}
	for tick := 1; tick <= 4; tick++ {
		if v = st.advance(hover, tick, true); math.Abs(v.tweenT-float64(tick+1)/6) > 1e-9 {
			t.Fatalf("tick %d: t = %v", tick, v.tweenT)
		}
	}
	if v = st.advance(hover, 5, true); v.tweenFrom != nil || st.step != st.steps {
		t.Fatal("the transition must settle after 5 intervals")
	}
	if v = st.advance(hover, 9, true); v.tweenFrom != nil {
		t.Fatal("a settled surface stays settled")
	}
	// Pressing is 0.15s: three steps.
	v = st.advance(press, 9, true)
	if v.tweenFrom == nil || *v.tweenFrom != hover || v.tweenT != 1.0/3 {
		t.Fatalf("press start = %+v %v", v.tweenFrom, v.tweenT)
	}
	// Released mid-flight: head back from the mirrored position.
	v = st.advance(hover, 9, true)
	if v.tweenFrom == nil || *v.tweenFrom != press || math.Abs(v.tweenT-2.0/3) > 1e-9 {
		t.Fatalf("reversal = %+v %v", v.tweenFrom, v.tweenT)
	}
	if v = st.advance(hover, 10, true); v.tweenFrom != nil {
		t.Fatal("the reversed transition must settle one step later")
	}
	// Retargeted early: still leaving the old origin.
	st.advance(rest, 10, true)
	v = st.advance(press, 10, true)
	if v.tweenFrom == nil || *v.tweenFrom != hover || v.tweenT != 1.0/3 {
		t.Fatalf("early retarget = %+v %v", v.tweenFrom, v.tweenT)
	}
	// Several ticks between renders are all accounted for.
	st = surfaceTween{}
	st.advance(rest, 0, true)
	st.advance(hover, 0, true)
	if v = st.advance(hover, 3, true); math.Abs(v.tweenT-4.0/6) > 1e-9 {
		t.Fatalf("skipped ticks: t = %v", v.tweenT)
	}
	// Late retarget: the new transition starts from the state nearly reached.
	v = st.advance(rest, 3, true)
	if v.tweenFrom == nil || *v.tweenFrom != hover {
		t.Fatalf("late retarget = %+v", v.tweenFrom)
	}
	// The text fallback, restyled surfaces and skeletons switch at once.
	st = surfaceTween{}
	st.advance(rest, 0, false)
	if v = st.advance(hover, 0, false); v.tweenFrom != nil {
		t.Fatal("no transition without pixel strips")
	}
	st.advance(rest, 0, true)
	glass := hover
	glass.Glass = true
	if v = st.advance(glass, 0, true); v.tweenFrom != nil {
		t.Fatal("a restyled surface must switch at once")
	}
	bg := OKLCH(0.5, 0.1, 20)
	bg2 := bg
	if !surfaceTweenable(SurfaceVisual{CustomBG: &bg}, SurfaceVisual{CustomBG: &bg2}) || surfaceTweenable(SurfaceVisual{CustomBG: &bg}, SurfaceVisual{}) {
		t.Fatal("custom colors compare by value")
	}
	// Animation phases are not state changes.
	st = surfaceTween{}
	st.advance(SurfaceVisual{Elevation: 3, Wave: 0.1}, 0, true)
	if v = st.advance(SurfaceVisual{Elevation: 3, Wave: 0.2}, 0, true); v.tweenFrom != nil || v.Wave != 0.2 {
		t.Fatal("a wave phase change must not start a transition")
	}
}

// End to end: a hovered surface animates in pixel mode, settles, and then the screen is
// idle; without pixels it switches at once.
func TestFidelityStateTransitionRuns(t *testing.T) {
	type probe struct {
		strips int
		sig    uint64 // strips and cell backgrounds of the frame
		images uint64 // strips only
	}
	imageSig := func(images []term.ImagePlacement) uint64 {
		var s uint64 = 1469598103934665603
		for _, pl := range images {
			s = (s ^ pl.Hash) * 1099511628211
		}
		return s
	}
	run := func(kitty bool) (*harness.Harness, *term.MemoryTerminal, func(bool), *probe) {
		var setHover func(bool)
		p := &probe{}
		app := func(c *matrix.Ctx) matrix.Node {
			hovered, set := matrix.UseState(c, false)
			setHover = set
			return ThemeProvider(
				ThemeProviderProps{InitialMode: ModeLight, InitialRenderMode: RenderPixels},
				matrix.Box(matrix.HostProps{Style: style.Style{Padding: style.Pad(1)}},
					Surface(SurfaceProps{Elevation: 3, Hover: -1, Hovered: hovered, Width: style.Cells(14), Height: style.Cells(3)},
						matrix.Text("Button")),
					// Painted after the surface: records what the frame holds.
					matrix.Canvas(func(buf *term.Buffer, _ term.Rect) {
						p.strips = len(buf.Images)
						p.images = imageSig(buf.Images)
						p.sig = p.images
						for _, c := range buf.Cells {
							r, g, b := c.BG.ResolveRGB()
							fr, fg, fb := c.FG.ResolveRGB()
							p.sig = (p.sig ^ uint64(r)<<16 ^ uint64(g)<<8 ^ uint64(b)) * 1099511628211
							p.sig = (p.sig ^ uint64(c.Rune)<<24 ^ uint64(fr)<<16 ^ uint64(fg)<<8 ^ uint64(fb)) * 1099511628211
						}
					}, matrix.HostProps{Style: style.Style{Width: style.Cells(1), Height: style.Cells(1), PointerEvents: style.PointerNone}}),
				),
			)
		}
		mem := term.NewMemoryTerminal(30, 8)
		caps := mem.Capabilities()
		caps.KittyGraphics = kitty
		caps.CellWidthPx, caps.CellHeightPx = 8, 15
		mem.SetCapabilities(caps)
		h, err := harness.NewWithOptions(app, 30, 8, matrix.WithTerminal(mem))
		if err != nil {
			t.Fatal(err)
		}
		return h, mem, setHover, p
	}

	h, mem, setHover, p := run(true)
	defer h.Close()
	if p.strips != 4 {
		t.Fatalf("expected 4 strips, got %d", p.strips)
	}
	rest := p.sig
	setHover(true)
	h.Flush()
	seen := map[uint64]bool{rest: true}
	if seen[p.sig] {
		t.Fatal("the first frame after the change must already show progress")
	}
	seen[p.sig] = true
	for i := 0; i < 5; i++ {
		h.AdvanceClock(surfaceTweenInterval)
		if seen[p.sig] {
			t.Fatalf("step %d repeated an earlier frame", i+2)
		}
		seen[p.sig] = true
	}
	hovered := p.sig
	// Settled: nothing more is drawn or emitted.
	mem.ResetOutput()
	h.AdvanceClock(2 * time.Second)
	if p.sig != hovered {
		t.Fatal("the surface kept changing after its transition")
	}
	if out := mem.Output(); out != "" {
		t.Fatalf("an idle screen must emit nothing, got %d bytes", len(out))
	}
	// Back to rest: it animates again and ends byte-identical to the start.
	setHover(false)
	h.Flush()
	if p.sig == hovered || p.sig == rest {
		t.Fatal("leaving hover must animate too")
	}
	h.AdvanceClock(6 * surfaceTweenInterval)
	if p.sig != rest {
		t.Fatal("the surface must return to its resting pixels exactly")
	}
	// The settled hover frame is reproducible and equals a surface that was never animated.
	setHover(true)
	h.Flush()
	h.AdvanceClock(6 * surfaceTweenInterval)
	if p.sig != hovered {
		t.Fatal("the hover frame must be reproducible")
	}
	static, _ := paintFidelity(14, 3, SurfaceVisual{Elevation: 2, Hovered: true}, DefaultLightPalette(), SourceTopLeft, fidelityKittyCaps(8, 15))
	if p.images != imageSig(static.Images) {
		t.Fatal("a settled transition must show exactly the pixels of the target state")
	}

	// Text fallback: one step.
	ht, _, setHoverT, pt := run(false)
	defer ht.Close()
	before := pt.sig
	setHoverT(true)
	ht.Flush()
	after := pt.sig
	ht.AdvanceClock(time.Second)
	if after == before || pt.sig != after || pt.strips != 0 {
		t.Fatal("text mode must switch at once")
	}
}

// BenchmarkNeoColdStripRaster paints a showcase-like set of surfaces with the strip cache
// emptied before every iteration: pure rasterization cost.
func BenchmarkNeoColdStripRaster(b *testing.B) {
	pal := DefaultLightPalette()
	type s struct {
		r   term.Rect
		cfg SurfaceVisual
	}
	set := []s{
		{term.Rect{X: 1, Y: 1, W: 190, H: 6}, SurfaceVisual{Elevation: 3, Shadow: true}},
		{term.Rect{X: 1, Y: 8, W: 60, H: 3}, SurfaceVisual{Elevation: -2}},
		{term.Rect{X: 1, Y: 12, W: 190, H: 26}, SurfaceVisual{Elevation: 2}},
		{term.Rect{X: 3, Y: 14, W: 44, H: 7}, SurfaceVisual{Elevation: 3, Shadow: true}},
		{term.Rect{X: 50, Y: 14, W: 44, H: 7}, SurfaceVisual{Elevation: -3}},
		{term.Rect{X: 98, Y: 14, W: 44, H: 7}, SurfaceVisual{Elevation: 4, Convex: true, Shadow: true}},
		{term.Rect{X: 146, Y: 14, W: 44, H: 7}, SurfaceVisual{Elevation: 2, Glass: true, Shadow: true}},
	}
	for i := 0; i < 8; i++ {
		set = append(set, s{term.Rect{X: 3 + i*13, Y: 24, W: 12, H: 3}, SurfaceVisual{Elevation: 1 + i%5, Tinted: i%3 == 0, Color: ColorRole(i % 4), Pressed: i == 2}})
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

// Tests for behaviour that spans the foundation, component and overlay slices.

func kittyCaps() term.Capabilities {
	return term.Capabilities{ColorProfile: style.ProfileTrueColor, SyncOutput: true, KittyGraphics: true, CellWidthPx: 8, CellHeightPx: 15}
}

// A floating surface only hides native images under its text interior in Kitty mode: its shadow
// halo and box edge are translucent pixels. In text and Sixel modes every cell replaces what was
// there, and a surface that paints nothing hides nothing.
func TestSurfaceOcclusionRectByRenderMode(t *testing.T) {
	rect := term.Rect{X: 4, Y: 2, W: 20, H: 7}
	raised := SurfaceVisual{Elevation: 3, Shadow: true, RenderMode: RenderAuto}

	kitty := term.NewBuffer(40, 12)
	kitty.Caps = kittyCaps()
	// Halo cell + frame cell on every side stay un-occluded.
	if got, want := SurfaceOcclusionRect(kitty, rect, raised), (term.Rect{X: 6, Y: 4, W: 16, H: 3}); got != want {
		t.Fatalf("Kitty raised card occlusion = %+v, want %+v", got, want)
	}
	noHalo := raised
	noHalo.Shadow = false
	if got, want := SurfaceOcclusionRect(kitty, rect, noHalo), (term.Rect{X: 5, Y: 3, W: 18, H: 5}); got != want {
		t.Fatalf("Kitty card without halo occlusion = %+v, want %+v", got, want)
	}
	// One-row chip: only the cells between its two caps.
	chip := SurfaceVisual{Elevation: -2, Borderless: true, RenderMode: RenderAuto}
	if got, want := SurfaceOcclusionRect(kitty, term.Rect{X: 3, Y: 1, W: 8, H: 1}, chip), (term.Rect{X: 4, Y: 1, W: 6, H: 1}); got != want {
		t.Fatalf("Kitty recessed chip occlusion = %+v, want %+v", got, want)
	}
	// Surfaces that paint no cells occlude nothing.
	for name, cfg := range map[string]SurfaceVisual{
		"flat borderless": {Borderless: true, RenderMode: RenderAuto},
		"raised 1-row":    {Elevation: 2, Borderless: true, RenderMode: RenderAuto},
	} {
		r := rect
		if name == "raised 1-row" {
			r = term.Rect{X: 3, Y: 1, W: 8, H: 1}
		}
		if got := SurfaceOcclusionRect(kitty, r, cfg); !got.Empty() {
			t.Fatalf("%s surface paints nothing and must occlude nothing, got %+v", name, got)
		}
	}
	if got := SurfaceOcclusionRect(kitty, term.Rect{X: 3, Y: 1, W: 8, H: 2}, SurfaceVisual{Elevation: -2, Borderless: true}); !got.Empty() {
		t.Fatalf("2-row borderless surface paints nothing, got %+v", got)
	}

	// Text fallback and Sixel replace every cell they touch.
	text := term.NewBuffer(40, 12)
	text.Caps = term.Capabilities{ColorProfile: style.ProfileTrueColor}
	if got := SurfaceOcclusionRect(text, rect, raised); got != rect {
		t.Fatalf("text-mode occlusion = %+v, want the whole rect", got)
	}
	sixel := term.NewBuffer(40, 12)
	sixel.Caps = term.Capabilities{ColorProfile: style.ProfileTrueColor, Sixel: true, CellWidthPx: 8, CellHeightPx: 18}
	if got := SurfaceOcclusionRect(sixel, rect, raised); got != rect {
		t.Fatalf("Sixel occlusion = %+v, want the whole rect", got)
	}
	forcedText := raised
	forcedText.RenderMode = RenderText
	if got := SurfaceOcclusionRect(kitty, rect, forcedText); got != rect {
		t.Fatalf("RenderText on a Kitty terminal must occlude the whole rect, got %+v", got)
	}

	if got := SurfaceOcclusionRect(nil, rect, raised); !got.Empty() {
		t.Fatalf("nil buffer must occlude nothing, got %+v", got)
	}
	if got := SurfaceOcclusionRect(kitty, term.Rect{}, raised); !got.Empty() {
		t.Fatalf("empty rect must occlude nothing, got %+v", got)
	}
}

// A RenderText surface painted through a clip (as an incremental frame repaints the few
// cells that changed) shades only the cells inside it, and those come out exactly as in an
// unclipped paint: convex pillow cells, shaded outline edges and corners alike.
func TestTextSurfacePaintThroughClipMatchesUnclippedPaint(t *testing.T) {
	visuals := []SurfaceVisual{
		{Elevation: 4, Convex: true, Shadow: true},
		{Elevation: 1, Convex: true, Color: ColorPrimary},
		{Elevation: 3, Convex: true, Focused: true},
		{Elevation: 2},
		{Elevation: 3, Shadow: true, Tinted: true},
		{Elevation: -2},
		{Elevation: -4, Pressed: true, Color: ColorError},
		{Elevation: 2, Glass: true, Shadow: true},
		{Elevation: 3, Glass: true, Focused: true},
		{Elevation: 0},
		{Elevation: 2, Filled: true},
	}
	sizes := [][2]int{{12, 3}, {23, 9}, {7, 14}}
	for _, pal := range []Palette{DefaultLightPalette(), DefaultDarkPalette()} {
		for vi, vis := range visuals {
			for si, sz := range sizes {
				src := LightSource((vi + si) % 4)
				rect := term.Rect{X: 3, Y: 2, W: sz[0], H: sz[1]}
				full := term.Rect{X: 0, Y: 0, W: 32, H: 20}
				want := paintTextOverBackdrop(32, 20, rect, full, vis, pal, src)
				midX, midY := rect.X+rect.W/2, rect.Y+rect.H/2
				for _, clip := range []term.Rect{
					{X: midX, Y: 0, W: 32, H: 20},               // right half
					{X: 0, Y: 0, W: midX, H: 20},                // left half
					{X: 0, Y: midY, W: 32, H: 20},               // bottom half
					{X: 0, Y: 0, W: 32, H: midY},                // top half
					{X: midX, Y: midY, W: 1, H: 1},              // one cell inside
					{X: rect.X, Y: rect.Y, W: 1, H: 1},          // a corner
					{X: 0, Y: rect.Y + rect.H - 1, W: 32, H: 1}, // the bottom edge row
					{X: rect.X + rect.W - 1, Y: 0, W: 1, H: 20}, // the right edge column
					{X: rect.X + 1, Y: rect.Y + 1, W: 3, H: 2},  // a patch by the top-left corner
					{X: rect.X + rect.W, Y: 0, W: 5, H: 20},     // beside the surface
				} {
					got := paintTextOverBackdrop(32, 20, rect, clip, vis, pal, src)
					for y := 0; y < 20; y++ {
						for x := 0; x < 32; x++ {
							g, w := got.At(x, y), want.At(x, y)
							if !clip.Contains(x, y) {
								w = term.Cell{Rune: ' ', Width: 1, FG: g.FG, BG: textBackdrop(x, y)}
								if g.BG != w.BG || g.Rune != ' ' {
									t.Fatalf("%s: cell (%d,%d) outside the clip was painted: %+v", textClipName(pal, vis, sz, src, clip), x, y, g)
								}
								continue
							}
							if g != w {
								t.Fatalf("%s: cell (%d,%d) is %+v through the clip, %+v unclipped", textClipName(pal, vis, sz, src, clip), x, y, g, w)
							}
						}
					}
				}
			}
		}
	}
}

func textClipName(pal Palette, vis SurfaceVisual, sz [2]int, src LightSource, clip term.Rect) string {
	return fmt.Sprintf("%v palette, %+v, %dx%d, light %d, clip %v", pal.Mode, vis, sz[0], sz[1], src, clip)
}

// BenchmarkNeoConvexTextClippedRepaint repaints a large RenderText convex card through a
// small clip, as an incremental frame does when one cell inside the card changes.
func BenchmarkNeoConvexTextClippedRepaint(b *testing.B) {
	pal := DefaultLightPalette()
	buf := term.NewBuffer(196, 59)
	buf.Clear(pal.BG.ToStyleColor())
	rect := term.Rect{X: 2, Y: 2, W: 190, H: 54}
	cfg := SurfaceVisual{Elevation: 4, Convex: true, Shadow: true, RenderMode: RenderText}
	for _, c := range []struct {
		name string
		clip term.Rect
	}{
		{"cell", term.Rect{X: 90, Y: 30, W: 1, H: 1}},
		{"row", term.Rect{X: 0, Y: 30, W: 196, H: 1}},
		{"full", term.Rect{X: 0, Y: 0, W: 196, H: 59}},
	} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				buf.PushClip(c.clip)
				PaintSurface(buf, rect, cfg, pal, SourceTopLeft)
				buf.PopClip()
			}
		})
	}
}
