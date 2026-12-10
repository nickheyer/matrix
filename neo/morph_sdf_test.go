package neo

import (
	"fmt"
	"math"
	"sync"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// fidelityBody mirrors PaintSurface's halo decision.
func fidelityBody(rect term.Rect, cfg SurfaceVisual) term.Rect {
	halo := 0
	minDim := 5
	if cfg.Borderless {
		minDim = 3
	}
	if cfg.Shadow && rect.W >= minDim && rect.H >= minDim {
		halo = 1
	}
	return term.Rect{X: rect.X + halo, Y: rect.Y + halo, W: rect.W - 2*halo, H: rect.H - 2*halo}
}

func TestFidelityStateTransitionShading(t *testing.T) {
	pal := DefaultLightPalette()
	a := resolveMorphShadows(3, false, false, false, true, &pal, 1, 8, 16)
	b := resolveMorphShadows(-2, false, false, false, true, &pal, 1, 8, 16)
	if lerpMorphShadows(a, b, 0) != a || lerpMorphShadows(a, b, 1) != b {
		t.Fatal("interpolation endpoints must be exact")
	}
	// A missing entry is a transparent zero-size shadow: geometry and alpha grow together,
	// the color is the visible one.
	mid := lerpMorphShadows(a, b, 0.5)
	if mid[1].a != 0.5 || mid[1].off != a[1].off/2 || mid[1].r != a[1].r || mid[3].a != b[3].a/2 || mid[3].r != b[3].r {
		t.Fatalf("midpoint = %+v", mid)
	}
	if z := lerpMorphShadows(morphShadows{}, morphShadows{}, 0.5); z != (morphShadows{}) {
		t.Fatal("nothing interpolates to nothing")
	}

	caps := fidelityKittyCaps(8, 15)
	px := func(cfg SurfaceVisual) *fidelityRaster {
		buf, _ := paintFidelity(14, 3, cfg, pal, SourceTopLeft, caps)
		return flattenBuffer(buf)
	}
	// Mid-transition frames lie between their endpoints.
	from := SurfaceVisual{Elevation: 3}
	to := SurfaceVisual{Elevation: 1, Hovered: true}
	mv := to
	mv.tweenFrom, mv.tweenT = &from, 0.5
	r0, r1, rm := px(from), px(to), px(mv)
	x, y := 9*8, 15+15*3-5 // in the cast shadow under the capsule
	if !(rm.at(x, y)[0] > r0.at(x, y)[0] && rm.at(x, y)[0] < r1.at(x, y)[0]) {
		t.Fatalf("shadow mid-transition %v must lie between %v and %v", rm.at(x, y), r0.at(x, y), r1.at(x, y))
	}
	// The focus line and a flat border fade in and out.
	focusTo := SurfaceVisual{Elevation: 2, Focused: true}
	fv := focusTo
	fv.tweenFrom, fv.tweenT = &SurfaceVisual{Elevation: 2}, 0.5
	g := computeMorphPixelGeometry(term.Rect{X: 1, Y: 1, W: 14, H: 3}, term.Rect{X: 1, Y: 1, W: 14, H: 3}, focusTo, 8, 15, term.GraphicsKitty)
	ly := 15 + int(g.padY)
	full, half, none := px(focusTo).at(60, ly), px(fv).at(60, ly), px(SurfaceVisual{Elevation: 2}).at(60, ly)
	if !(half[0] < none[0] && half[0] > full[0]) {
		t.Fatalf("focus line mid-transition %v must lie between %v and %v", half, none, full)
	}
	out := SurfaceVisual{Elevation: 2}
	out.tweenFrom, out.tweenT = &focusTo, 0.5
	if got := px(out).at(60, ly); !(got[0] < none[0] && got[0] > full[0]) {
		t.Fatalf("focus line fading out = %v", got)
	}
	flatTo := SurfaceVisual{}
	fl := flatTo
	fl.tweenFrom, fl.tweenT = &SurfaceVisual{Elevation: 2}, 0.5
	if lineHalf, lineFull := px(fl).at(60, ly), px(flatTo).at(60, ly); !(lineHalf[0] > lineFull[0] && lineHalf[0] < rgb8(pal.BG)[0]) {
		t.Fatalf("flat border fading in = %v (full %v)", lineHalf, lineFull)
	}
	gone := SurfaceVisual{Elevation: 2}
	gone.tweenFrom, gone.tweenT = &flatTo, 0.5
	if got := px(gone).at(60, ly); !(got[0] < rgb8(pal.BG)[0]) {
		t.Fatalf("flat border fading out = %v", got)
	}

	// A borderless chip fades its well in over whatever is behind it, and back out.
	chipFrom := SurfaceVisual{Borderless: true}
	chipTo := SurfaceVisual{Borderless: true, Elevation: -2, Hovered: true}
	in := chipTo
	in.tweenFrom, in.tweenT = &chipFrom, 0.5
	bufIn, rect := paintFidelity(10, 1, in, pal, SourceTopLeft, caps)
	well, page := rgb8(surfaceWellTone(-2, &pal)), rgb8(pal.BG)
	mr, _, _ := bufIn.At(rect.X+4, rect.Y).BG.ResolveRGB()
	if !(int(mr) < page[0] && int(mr) > well[0]) || len(bufIn.Images) != 2 {
		t.Fatalf("well fading in = %d between %d and %d, %d caps", mr, well[0], page[0], len(bufIn.Images))
	}
	outv := chipFrom
	outv.tweenFrom, outv.tweenT = &chipTo, 0.5
	bufOut, _ := paintFidelity(10, 1, outv, pal, SourceTopLeft, caps)
	or, _, _ := bufOut.At(rect.X+4, rect.Y).BG.ResolveRGB()
	if !(int(or) < page[0] && int(or) > well[0]) || len(bufOut.Images) != 2 {
		t.Fatalf("well fading out = %d, %d caps", or, len(bufOut.Images))
	}
	// A 3-row borderless control keeps its ring while the relief fades out.
	ringOut := SurfaceVisual{Borderless: true}
	ringOut.tweenFrom, ringOut.tweenT = &SurfaceVisual{Borderless: true, Elevation: -1}, 0.5
	if b, _ := paintFidelity(14, 3, ringOut, pal, SourceTopLeft, caps); len(b.Images) != 4 {
		t.Fatalf("relief fading out on a borderless control: %d strips", len(b.Images))
	}

	// The text fallback and finished transitions ignore the origin.
	txt := term.NewBuffer(16, 5)
	txt.Caps = term.Capabilities{ColorProfile: style.ProfileTrueColor}
	txt.Clear(pal.BG.ToStyleColor())
	ref := term.NewBuffer(16, 5)
	ref.Caps = txt.Caps
	ref.Clear(pal.BG.ToStyleColor())
	PaintSurface(txt, term.Rect{X: 1, Y: 1, W: 14, H: 3}, mv, pal, SourceTopLeft)
	PaintSurface(ref, term.Rect{X: 1, Y: 1, W: 14, H: 3}, to, pal, SourceTopLeft)
	for i := range txt.Cells {
		if txt.Cells[i] != ref.Cells[i] {
			t.Fatal("text mode must paint the target state at once")
		}
	}
	done := to
	done.tweenFrom, done.tweenT = &from, 1
	if a, b := px(done), px(to); string(a.pix) != string(b.pix) {
		t.Fatal("a finished transition paints the target state")
	}
}

// ---------------------------------------------------------------------------------------
// outer shadows at the edge of the owned cells

// stripEdgeStats describes how a surface's outer shadow meets the edge of the cells it owns,
// as composited change (8-bit levels, largest channel) against the bare page canvas.
type stripEdgeStats struct {
	ring0 int // largest change on the outermost pixel row / column of the strips
	ring1 int // largest change one pixel further in
	// dip is the largest drop of the change, walking inward from the edge, before the
	// outermost band (highlight, shadow or wave ring) reaches its peak. 0 means the band
	// falls off monotonically toward the edge; a clipped shadow or a bump shows up here.
	dip int
	// step is the largest change between neighboring pixels within four pixels of the edge:
	// how abruptly the shadow ends there. Not bounded; painted and probed strips must agree on it.
	step int
}

func (a stripEdgeStats) String() string {
	return fmt.Sprintf("%d/%d/%d/%d", a.ring0, a.ring1, a.dip, a.step)
}

// edgeWalk describes a walk along the outer boundary of a pw x ph pixel surface: every pixel
// within corner pixels of a corner and every stride-th pixel of the straight runs between
// them (which are identical along their length). From each boundary pixel the walk steps
// inward along the edge normal, up to depth pixels and never into the box, reading the
// signed change against the canvas; the dip is judged over the first mono samples.
type edgeWalk struct {
	pw, ph                      int
	depth, mono, corner, stride int
	change                      func(x, y int) int
	outside                     func(x, y int) bool
}

func (e edgeWalk) run() stripEdgeStats {
	var st stripEdgeStats
	vals := make([]int, 0, e.depth+1)
	walk := func(x, y, dx, dy int) {
		vals = append(vals[:0], e.change(x, y))
		for k := 1; k <= e.depth; k++ {
			nx, ny := x+dx*k, y+dy*k
			if nx < 0 || ny < 0 || nx >= e.pw || ny >= e.ph || !e.outside(nx, ny) {
				break
			}
			vals = append(vals, e.change(nx, ny))
		}
		st.ring0 = max(st.ring0, absInt(vals[0]))
		if len(vals) > 1 {
			st.ring1 = max(st.ring1, absInt(vals[1]))
		}
		for k := 0; k+1 < len(vals) && k < 4; k++ {
			st.step = max(st.step, absInt(vals[k+1]-vals[k]))
		}
		// The outermost band: the first run of one sign. Up to its peak it may only grow.
		v := vals[:min(len(vals), e.mono)]
		first := 0
		for first < len(v) && v[first] == 0 {
			first++
		}
		if first == len(v) {
			return
		}
		end, peak := first, first
		for end < len(v) && v[end] != 0 && (v[end] > 0) == (v[first] > 0) {
			if absInt(v[end]) > absInt(v[peak]) {
				peak = end
			}
			end++
		}
		for k := first; k < peak; k++ {
			st.dip = max(st.dip, absInt(v[k])-absInt(v[k+1]))
		}
	}
	span := func(n int, f func(i int)) {
		for i := 0; i < n; i++ {
			if i < e.corner || i >= n-e.corner || (i-e.corner)%e.stride == 0 {
				f(i)
			}
		}
	}
	span(e.pw, func(x int) {
		walk(x, 0, 0, 1)
		walk(x, e.ph-1, 0, -1)
	})
	span(e.ph, func(y int) {
		walk(0, y, 1, 0)
		walk(e.pw-1, y, -1, 0)
	})
	return st
}

// signedChange is the largest channel difference between a pixel and the canvas, signed by
// whether the pixel is lighter or darker.
func signedChange(p, canvas [3]int) int {
	m, sum := 0, 0
	for k := range p {
		d := p[k] - canvas[k]
		sum += d
		m = max(m, absInt(d))
	}
	if sum < 0 {
		return -m
	}
	return m
}

func edgeBoxTest(g *morphPixelGeometry) func(x, y int) bool {
	return func(x, y int) bool {
		// Fully outside the anti-aliased box edge.
		return sdRoundedBox(float64(x)+0.5, float64(y)+0.5, g.cx, g.cy, g.hx, g.hy, g.radius) >= 0.5-1e-6
	}
}

const (
	edgeRing0Max = 2  // levels on the outermost pixel row / column
	edgeRing1Max = 6  // levels one pixel further in
	edgeDipMax   = 1  // 8-bit rounding only: the falloff toward the edge is monotone
	edgeDepth    = 24 // pixels walked inward from the edge (the box stops the walk earlier)
	edgeNear     = 5  // samples from the edge over which the composited falloff is judged
)

// paintedStripEdges measures the strips PaintSurface actually produces, composited over the
// page canvas, along their whole outer boundary.
func paintedStripEdges(w, h int, cfg SurfaceVisual, pal Palette, src LightSource, cw, ch int) stripEdgeStats {
	buf, rect := paintFidelity(w, h, cfg, pal, src, fidelityKittyCaps(cw, ch))
	r := flattenBuffer(buf)
	canvas := rgb8(pal.BG)
	x0, y0 := rect.X*cw, rect.Y*ch
	g := computeMorphPixelGeometry(term.Rect{W: w, H: h}, fidelityBody(term.Rect{W: w, H: h}, cfg), cfg, cw, ch, term.GraphicsKitty)
	return edgeWalk{
		pw: w * cw, ph: h * ch, depth: edgeDepth, mono: edgeNear, stride: 1,
		change:  func(x, y int) int { return signedChange(r.at(x0+x, y0+y), canvas) },
		outside: edgeBoxTest(&g),
	}.run()
}

// edgeProbe measures the same pixels by calling the shader directly at the pixel centers the
// strip builder rasterizes: cheap enough to sweep every wave phase.
type edgeProbe struct {
	g      morphPixelGeometry
	ct     morphColorTable
	canvas [3]int
	pw, ph int
	corner int // how far along an edge a corner reaches: box inset, radius and the widest shadow

	// Deep walks cross near the corners, where the walks in from two edges cover the same
	// pixels: each pixel is shaded once per walk (vals, valid where stamp == gen) and tested
	// against the box once per probe (inBox: 0 unknown, 1 outside, 2 inside).
	inBox []uint8
	vals  []int32
	stamp []uint32
	gen   uint32
}

func newEdgeProbe(w, h int, cfg SurfaceVisual, pal Palette, src LightSource, cw, ch int) *edgeProbe {
	rect := term.Rect{W: w, H: h}
	body := fidelityBody(rect, cfg)
	ml := resolveMorphLighting(cfg, surfaceBodyColor(cfg, body, &pal), &pal, src)
	p := &edgeProbe{canvas: rgb8(pal.BG), pw: w * cw, ph: h * ch}
	p.g = computeMorphPixelGeometry(rect, body, cfg, cw, ch, term.GraphicsKitty)
	p.ct = newMorphColorTable(cfg, ml, &pal, &p.g)
	p.corner = int(p.g.padX+p.g.padY+p.g.radius) + ch
	return p
}

func (p *edgeProbe) walk(ct *morphColorTable, depth, mono, stride int) stripEdgeStats {
	shade := func(x, y int) int {
		r, gr, b, a := evalMorphPixel(float64(x)+0.5, float64(y)+0.5, &p.g, ct, [3]float64{})
		al := float64(a) / 255
		var px [3]int
		for k, v := range [3]uint8{r, gr, b} {
			px[k] = int(math.Round(float64(v)*al + float64(p.canvas[k])*(1-al)))
		}
		return signedChange(px, p.canvas)
	}
	outside := edgeBoxTest(&p.g)
	if depth > 1 {
		if p.vals == nil {
			n := p.pw * p.ph
			p.inBox, p.vals, p.stamp = make([]uint8, n), make([]int32, n), make([]uint32, n)
		}
		p.gen++
		gen, direct, box := p.gen, shade, outside
		shade = func(x, y int) int {
			i := y*p.pw + x
			if p.stamp[i] != gen {
				p.vals[i], p.stamp[i] = int32(direct(x, y)), gen
			}
			return int(p.vals[i])
		}
		outside = func(x, y int) bool {
			i := y*p.pw + x
			if p.inBox[i] == 0 {
				p.inBox[i] = 2
				if box(x, y) {
					p.inBox[i] = 1
				}
			}
			return p.inBox[i] == 1
		}
	}
	return edgeWalk{
		pw: p.pw, ph: p.ph, depth: depth, mono: mono, corner: p.corner, stride: stride,
		change: shade, outside: outside,
	}.run()
}

// composite is the surface as drawn. stride thins out the straight runs between corners.
func (p *edgeProbe) composite(depth, stride int) stripEdgeStats {
	return p.walk(&p.ct, depth, edgeNear, stride)
}

// isolatedDipKey identifies the walk of one isolated layer: the shader inputs and the walk.
type isolatedDipKey struct {
	g      morphPixelGeometry
	ct     morphColorTable
	canvas [3]int
	stride int
}

// isolatedDips shares isolated-layer walks between probes: a surface's resting pair is the
// same at every wave phase and for its pressed collar, and the wave sweep revisits the
// surfaces the resting sweep walked.
var isolatedDips sync.Map // isolatedDipKey -> int

// layerDip draws every outer layer and wave copy alone and returns the worst dip between
// the edge and that layer's peak, judged over the whole walk: each one, by itself, falls
// off monotonically toward the edge. (Composited, a wave ring legitimately sits apart from
// the resting shadow, and the highlight and shadow bands cancel where they meet.)
func (p *edgeProbe) layerDip(stride int) int {
	// A walk only shades pixels outside the box (it stops at the box, and the box keeps clear
	// of the outermost pixel), where the box's own fill, inset shadows and lines have no
	// coverage: alone, a layer is drawn by the outer part of the table only.
	outerOnly := p.g.padX >= 1 && p.g.padY >= 1
	dip := 0
	for li := 0; li < 6; li++ {
		ct := p.ct
		if outerOnly {
			ct = morphColorTable{hasOuter: ct.hasOuter, outer: ct.outer, nWaves: ct.nWaves,
				waveHX: ct.waveHX, waveHY: ct.waveHY, waveR: ct.waveR, wave: ct.wave}
		}
		var present bool
		if li < 2 {
			// A resting layer alone does not depend on the waves either.
			present = ct.outer[li].a > 0
			ct.outer[1-li] = fittedShadow{}
			ct.nWaves = 0
			ct.waveHX, ct.waveHY, ct.waveR = [2]float64{}, [2]float64{}, [2]float64{}
			ct.wave = [2][2]fittedShadow{}
		} else {
			k, i := (li-2)/2, (li-2)%2
			present = ct.wave[k][i].a > 0
			keep := ct.wave[k][i]
			ct.outer = [2]fittedShadow{}
			ct.wave = [2][2]fittedShadow{}
			ct.wave[k][i] = keep
		}
		if !present {
			continue
		}
		key := isolatedDipKey{g: p.g, ct: ct, canvas: p.canvas, stride: stride}
		d, ok := isolatedDips.Load(key)
		if !ok {
			d = p.walk(&ct, edgeDepth, edgeDepth+1, stride).dip
			isolatedDips.Store(key, d)
		}
		dip = max(dip, d.(int))
	}
	return dip
}

type edgeGeom struct {
	name   string
	w, h   int
	shadow bool
}

// The shapes that own different amounts of room: a 3-row capsule (a quarter cell at the
// sides, half a cell above and below), cards without the halo cell (half a cell all round)
// and with it (a cell and a half).
var edgeGeoms = []edgeGeom{
	{"capsule 12x3", 12, 3, false},
	{"card 20x6", 20, 6, false},
	{"card 22x8 +halo", 22, 8, true},
	{"chip 14x5 +halo", 14, 5, true},
}

type edgeKind struct {
	name string
	cfg  func(n int) SurfaceVisual
}

// Wave carriers: convex and recessed surfaces have an outer layer only while a wave runs.
var edgeWaveKinds = []edgeKind{
	{"raised", func(n int) SurfaceVisual { return SurfaceVisual{Elevation: n} }},
	{"glass", func(n int) SurfaceVisual { return SurfaceVisual{Elevation: n, Glass: true} }},
	{"convex", func(n int) SurfaceVisual { return SurfaceVisual{Elevation: n, Convex: true} }},
	{"pressed, resting raised", func(n int) SurfaceVisual {
		return SurfaceVisual{Elevation: -2, Hovered: true, Active: true, waveElev: n}
	}},
}

var edgeSources = []LightSource{SourceTopLeft, SourceTopRight, SourceBottomRight, SourceBottomLeft}

func edgeWavePhases() []float64 {
	ph := make([]float64, 0, 240)
	for i := 1; i <= 240; i++ {
		ph = append(ph, float64(i)/240)
	}
	return ph
}

// The same bounds hold with a pulse or coalesce wave at every quantized phase.
func TestFidelityWaveDecaysBeforeStripEdge(t *testing.T) {
	phases := edgeWavePhases()
	// With a wave the composite is a ring set apart from the resting shadow, so the falloff
	// is judged per layer; layers selects the phases that get that (slower) check.
	check := func(pal Palette, src LightSource, geo edgeGeom, kind edgeKind, n int, coalesce bool, phase float64, layers bool) {
		cfg := kind.cfg(n)
		cfg.Shadow = geo.shadow
		cfg.Wave, cfg.WaveCoalesce = phase, coalesce
		probe := newEdgeProbe(geo.w, geo.h, cfg, pal, src, 8, 15)
		st := probe.composite(1, 8)
		layerDip := 0
		if layers {
			layerDip = probe.layerDip(8)
		}
		if st.ring0 > edgeRing0Max || st.ring1 > edgeRing1Max || layerDip > edgeDipMax {
			t.Errorf("%s, %s, %s, %s %d, coalesce %v, phase %.4f: edge %d (max %d), one pixel in %d (max %d), dip toward the edge of a single layer %d (max %d)",
				pal.Mode, src, geo.name, kind.name, n, coalesce, phase, st.ring0, edgeRing0Max, st.ring1, edgeRing1Max, layerDip, edgeDipMax)
		}
	}
	light, dark := DefaultLightPalette(), DefaultDarkPalette()
	// Every quantized phase, every level, every shape, both waves.
	for _, geo := range edgeGeoms {
		for n := 1; n <= MaxElevation; n++ {
			for _, coalesce := range []bool{false, true} {
				for i, phase := range phases {
					check(light, SourceTopLeft, geo, edgeWaveKinds[0], n, coalesce, phase, i%16 == 7 && n != 2 && n != 4)
				}
			}
		}
	}
	// The other carriers, the dark theme and the other light sources at the extreme levels,
	// on the shapes with the least and the most room.
	for _, pal := range []Palette{light, dark} {
		for _, src := range edgeSources {
			for _, geo := range []edgeGeom{edgeGeoms[0], edgeGeoms[2]} {
				for _, kind := range edgeWaveKinds {
					for _, n := range []int{1, 3, 5} {
						for _, coalesce := range []bool{false, true} {
							if pal.Mode == ModeLight && src == SourceTopLeft && kind.name == "raised" {
								continue // covered above
							}
							for i := 5; i < len(phases); i += 24 {
								check(pal, src, geo, kind, n, coalesce, phases[i], false)
							}
						}
					}
				}
			}
		}
	}
	// What the sweep probes is what gets painted.
	for _, phase := range []float64{0.1, 0.25, 0.5, 0.75, 0.95} {
		for _, geo := range edgeGeoms {
			cfg := SurfaceVisual{Elevation: 3, Shadow: geo.shadow, Wave: phase}
			a := paintedStripEdges(geo.w, geo.h, cfg, light, SourceTopLeft, 8, 15)
			if b := newEdgeProbe(geo.w, geo.h, cfg, light, SourceTopLeft, 8, 15).composite(edgeDepth, 1); a != b {
				t.Fatalf("%s phase %.2f: painted %v, probed %v", geo.name, phase, a, b)
			}
		}
	}
}
