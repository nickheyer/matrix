package neo

import (
	"math"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// morphLighting holds the resolved perceptual OKLCH lighting endpoints and
// directional vectors for a single morphonic surface paint pass.
type morphLighting struct {
	canvasOK  OKLCHColor
	bodyOK    OKLCHColor
	lightPeak OKLCHColor
	darkPeak  OKLCHColor
	rimLit    OKLCHColor
	rimDark   OKLCHColor
	rimMid    OKLCHColor
	lx, ly    float64 // unit-axis direction toward LightSource (-1 or +1)
	elevNorm  float64 // 0..1 normalized |Elevation|
	isInset   bool
	isRaised  bool
	isFlat    bool
}

func lightDirVec(src LightSource) (lx, ly float64) {
	switch src {
	case SourceTopRight:
		return 1, -1
	case SourceBottomRight:
		return 1, 1
	case SourceBottomLeft:
		return -1, 1
	default: // SourceTopLeft
		return -1, -1
	}
}

// resolveMorphLighting resolves the lighting endpoints of a surface.
func resolveMorphLighting(cfg SurfaceVisual, bgOK OKLCHColor, pal *Palette, src LightSource) morphLighting {
	absE := absInt(cfg.Elevation)
	elevNorm := float64(absE) / float64(MaxElevation)
	lx, ly := lightDirVec(src)

	var lightPeak, darkPeak OKLCHColor
	if pal.Mode == ModeDark {
		lightPeak = pal.ShadowLight.DeltaL(0.035 + 0.055*elevNorm)
		darkPeak = pal.ShadowDark.DeltaL(-0.045 - 0.055*elevNorm)
	} else {
		lightPeak = pal.ShadowLight.DeltaL(0.025 + 0.035*elevNorm)
		darkPeak = pal.ShadowDark.DeltaL(-0.040 - 0.065*elevNorm)
		if darkPeak.C < pal.BG.C+0.004 {
			darkPeak = OKLCHA(darkPeak.L, pal.BG.C+0.004, pal.BG.H, 1.0)
		}
	}

	ml := morphLighting{
		canvasOK:  pal.BG,
		bodyOK:    bgOK,
		lightPeak: lightPeak,
		darkPeak:  darkPeak,
		lx:        lx,
		ly:        ly,
		elevNorm:  elevNorm,
		// Pressed only matters below zero (utils/shadow.utils.ts computeShadowElevation).
		isInset:  cfg.Elevation < 0 && !cfg.Pressed,
		isRaised: cfg.Elevation > 0,
		isFlat:   cfg.Elevation == 0,
	}

	roleCol := pal.RoleColor(cfg.Color)

	switch {
	case cfg.Filled:
		ml.rimLit = bgOK.DeltaL(0.14 + 0.08*elevNorm)
		ml.rimDark = bgOK.DeltaL(-0.14 - 0.08*elevNorm)
		if bgOK.L > 0.84 {
			ml.rimLit = White
		}
		if cfg.Focused {
			ml.rimLit = MixSRGB(ml.rimLit, White, 0.35)
		}
		ml.rimMid = bgOK
	case cfg.Pressed && cfg.Elevation < 0:
		ml.rimLit = MixSRGB(bgOK, lightPeak, 0.72)
		ml.rimDark = MixSRGB(bgOK, darkPeak, 0.85)
		ml.rimMid = MixSRGB(ml.rimLit, ml.rimDark, 0.5)
	case ml.isInset:
		depthStr := 0.62 + 0.38*elevNorm
		ml.rimDark = MixSRGB(bgOK, darkPeak, clamp01(depthStr))
		ml.rimLit = MixSRGB(bgOK, lightPeak, clamp01(depthStr*0.95))
		ml.rimMid = MixSRGB(ml.rimLit, ml.rimDark, 0.5)
	default:
		rimStr := 0.32 + 0.30*elevNorm
		ml.rimLit = MixSRGB(bgOK, lightPeak, clamp01(rimStr))
		ml.rimDark = MixSRGB(bgOK, darkPeak, clamp01(rimStr*0.88))
		ml.rimMid = bgOK
	}

	if cfg.Color != ColorDefault && !cfg.Filled && !cfg.Glass {
		ml.rimLit = MixSRGB(ml.rimLit, roleCol, 0.22)
		ml.rimDark = MixSRGB(ml.rimDark, roleCol, 0.22)
		ml.rimMid = MixSRGB(ml.rimMid, roleCol, 0.16)
	}
	if cfg.Focused && !cfg.Filled && !cfg.Glass {
		ml.rimLit = MixSRGB(ml.rimLit, pal.Primary, 0.58)
		ml.rimDark = MixSRGB(ml.rimDark, pal.Primary, 0.58)
		ml.rimMid = MixSRGB(ml.rimMid, pal.Primary, 0.58)
	}

	return ml
}

// isCompactCapsule returns true when a surface is a 3-row single-line-content capsule
// (Buttons, Inputs, PIN cells, Steppers, Selects, Tabs, ThemeSelectors, ThemePicker).
func isCompactCapsule(rect, body term.Rect, cfg SurfaceVisual) bool {
	return body.H == 3 && body.X == rect.X && body.W >= 3
}

// sdRoundedBox evaluates the exact signed distance from (px, py) to an axis-aligned
// rounded rectangle centered at (cx, cy) with half-extents (hx, hy) and corner radius r.
func sdRoundedBox(px, py, cx, cy, hx, hy, r float64) float64 {
	qx := math.Abs(px-cx) - (hx - r)
	qy := math.Abs(py-cy) - (hy - r)
	ox := max(qx, 0)
	oy := max(qy, 0)
	outside := math.Hypot(ox, oy)
	inside := min(max(qx, qy), 0)
	return outside + inside - r
}

// sdRoundedBoxNormal returns the unit outward normal of the rounded box at (px, py).
func sdRoundedBoxNormal(px, py, cx, cy, hx, hy, r float64) (nx, ny float64) {
	const eps = 0.25
	dx := sdRoundedBox(px+eps, py, cx, cy, hx, hy, r) - sdRoundedBox(px-eps, py, cx, cy, hx, hy, r)
	dy := sdRoundedBox(px, py+eps, cx, cy, hx, hy, r) - sdRoundedBox(px, py-eps, cx, cy, hx, hy, r)
	l := math.Hypot(dx, dy)
	if l < 1e-6 {
		return 0, 0
	}
	return dx / l, dy / l
}

// gaussianShadowWeight returns a smooth closed-form Gaussian falloff in [0, 1]
// from signed distance d and blur sigma using a fast <1e-7 rational erfc polynomial.
func gaussianShadowWeight(d, sigma float64) float64 {
	if sigma <= 0.001 {
		if d <= 0 {
			return 1
		}
		return 0
	}
	x := d / (sigma * math.Sqrt2)
	if x >= 2.8 {
		return 0
	}
	if x <= -2.8 {
		return 1
	}
	ax := math.Abs(x)
	t := 1.0 / (1.0 + 0.3275911*ax)
	poly := t * (0.254829592 + t*(-0.284496736+t*(1.421413741+t*(-1.453152027+t*1.061405429))))
	halfErfc := 0.5 * poly * math.Exp(-ax*ax)
	if x < 0 {
		return 1.0 - halfErfc
	}
	return halfErfc
}

func smoothstep01(edge0, edge1, x float64) float64 {
	if edge1 <= edge0 {
		if x >= edge1 {
			return 1
		}
		return 0
	}
	t := clamp01((x - edge0) / (edge1 - edge0))
	return t * t * (3.0 - 2.0*t)
}

// radiusPixels converts a [Radius] preset to terminal px. Values are the reference
// spacing tokens (styles/common/spacing.scss) at 1rem = one cell height: sm 0.375rem,
// default 0.5rem, lg 1rem, and "rounded" = xxl 2rem, which is a full pill on anything up
// to 4rem tall and a 2rem corner beyond that.
func radiusPixels(r Radius, minDim float64, cellH float64) float64 {
	scale := cellH / 16.0
	var px float64
	switch r {
	case RadiusNone:
		px = 1.5 * scale
	case RadiusSM:
		px = 6.0 * scale
	case RadiusLG:
		px = 16.0 * scale
	case RadiusPill:
		px = 32.0 * scale
	default: // RadiusNM
		px = 8.0 * scale
	}
	maxR := max(1.0, minDim*0.49)
	if px > maxR {
		px = maxR
	}
	return px
}

// Reference box-shadow tables (styles/common/shadows.scss, CSS px at 16px/rem). The four
// light sources only flip signs, so one table serves all of them.
//
// refRaisedShadow rows are {dark offset, dark blur, light offset, light blur} for
// $neo-shadow-raised-N. Convex reuses the raised row with the
// colors swapped (the light takes the dark geometry). refGlassRaisedShadow rows are
// {far offset, blur} of $neo-glass-shadow-raised-N; its near layer sits refGlassNearOffset
// toward the light with the same blur.
var (
	refRaisedShadow = [MaxElevation + 1][4]float64{
		{},
		{1.28, 3.2, 1.28, 1.6},
		{1.6, 4.8, 1.6, 3.2},
		{4.8, 4.8, 3.2, 3.2},
		{8.0, 9.6, 5.6, 6.4},
		{11.2, 11.2, 8.8, 11.2},
	}
	refGlassRaisedShadow = [MaxElevation + 1][2]float64{
		{},
		{1.28, 6.4},
		{1.6, 6.4},
		{4.8, 8.0},
		{8.0, 9.6},
		{12.8, 11.2},
	}
)

const (
	refGlassNearOffset = 0.32 // -0.02rem
	refConvexSpread    = 1.6  // 0.1rem, present in the top-left convex list only
)

// shadowLayer is one CSS box-shadow entry in terminal px. sigma is blur/2.
type shadowLayer struct {
	off, sigma, spread float64
	r, g, b, a         float64
}

// morphShadows is a surface's box-shadow list in a fixed slot order, mirroring how the
// reference pads every list to the same shape so states can interpolate:
//
//	[0] outer, displaced toward the light   [1] outer, displaced away from the light
//	[2] inset, hole displaced toward the light (band on the far inner edges)
//	[3] inset, hole displaced away from the light (band on the lit inner edges)
//
// Within each pair the higher slot paints on top, as the first entry of a CSS list does.
type morphShadows [4]shadowLayer

// resolveMorphShadows returns the shadow list for a surface state. Pressed only matters
// below zero (utils/shadow.utils.ts computeShadowElevation): pressed-N is raised-N plus inset-N.
//
// Outer (raised, glass) and convex lists are the reference values at 1rem = one cell height.
// Inset lists are a terminal adaptation: between the box edge and the first text cell there
// is half a cell (4px at 8x15), while the reference inset-3..5 wells are 10-22px deep, so the
// carved pair keeps one compact geometry and carries depth in color instead. Level 1 uses the
// reference shadow colors exactly; deeper levels darken (and in dark mode brighten) linearly.
func resolveMorphShadows(elev int, pressed, convex, glass, topLeft bool, pal *Palette, scale, cellW, cellH float64) morphShadows {
	var s morphShadows
	absE := min(absInt(elev), MaxElevation)
	if absE == 0 {
		return s
	}
	set := func(slot int, off, blur, spread float64, c OKLCHColor) {
		r, g, b, a := c.ToSRGB()
		s[slot] = shadowLayer{off: off * scale, sigma: blur * 0.5 * scale, spread: spread * scale, r: r, g: g, b: b, a: a}
	}
	light, dark := pal.ShadowLight, pal.ShadowDark
	if glass {
		light, dark = pal.GlassShadowLight, pal.GlassShadowDark
	}
	raisedOuter := func() {
		if glass {
			gr := refGlassRaisedShadow[absE]
			set(0, refGlassNearOffset, gr[1], 0, dark)
			set(1, gr[0], gr[1], 0, dark)
			return
		}
		rr := refRaisedShadow[absE]
		set(0, rr[2], rr[3], 0, light)
		set(1, rr[0], rr[1], 0, dark)
	}
	switch {
	case elev > 0 && convex:
		rr := refRaisedShadow[absE]
		spread := 0.0
		if topLeft && !glass {
			spread = refConvexSpread
		}
		set(2, rr[2], rr[3], spread, dark)
		set(3, rr[0], rr[1], spread, light)
	case elev > 0:
		raisedOuter()
	default:
		depth := float64(absE-1) / float64(MaxElevation-1)
		lip, well := light, dark
		if !glass {
			if pal.Mode == ModeDark {
				lip = lip.DeltaL(0.09 * depth)
				well = well.DeltaL(-0.10 * depth)
			} else {
				well = well.DeltaL(-0.105 * depth)
			}
		}
		sigma := min(cellW*0.24, cellH*0.14)
		amp := 0.84 + 0.14*float64(absE)/float64(MaxElevation)
		setInset := func(slot int, c OKLCHColor, a float64) {
			r, g, b, ca := c.ToSRGB()
			s[slot] = shadowLayer{off: sigma * 1.15, sigma: sigma, r: r, g: g, b: b, a: ca * a}
		}
		setInset(2, lip, amp*0.88)
		setInset(3, well, amp)
		if pressed {
			raisedOuter()
		}
	}
	return s
}

// morphPixelGeometry describes the physical square-pixel rounded-box coordinates for SDF evaluation.
type morphPixelGeometry struct {
	pixW, pixH       float64
	cx, cy           float64
	hx, hy           float64
	radius           float64
	scale            float64 // CSS px -> terminal px: cellH/16 (1rem = one cell height)
	cw, ch           float64
	padX, padY       float64 // box edge inset from the rect edge (whole pixels, so edges stay crisp)
	innerX0, innerX1 float64
	innerY0, innerY1 float64
	// inRoom is the isotropic band available to inset shadows before the first text cell.
	inRoom  float64
	borderW float64
	// alpha selects straight-alpha output (Kitty): each pixel carries only what the surface
	// itself adds, so whatever lies behind its shadow, glass or rounded corners stays visible
	// and the pixels do not depend on the background. Otherwise (Sixel, which has no alpha)
	// the pixel is composited over the sampled canvas color.
	alpha bool
}

func physicalCellPixels(caps term.Capabilities) (int, int) {
	cw, ch := caps.CellWidthPx, caps.CellHeightPx
	if cw <= 0 {
		cw = 10
	}
	if ch <= 0 {
		ch = 20
	}
	return cw, ch
}

func computeMorphPixelGeometry(rect, body term.Rect, cfg SurfaceVisual, physCW, physCH int, proto term.GraphicsMode) morphPixelGeometry {
	fcw := float64(physCW)
	fch := float64(physCH)
	pixW := float64(rect.W) * fcw
	pixH := float64(rect.H) * fch

	halo := body.X - rect.X
	ringX := float64(halo+1) * fcw
	ringY := float64(halo+1) * fch

	// Pure carved inset capsules (no outer shadow) are tucked slightly so a nested inset
	// control (e.g. the active ThemePicker preset inside a raised ButtonGroup) sits inside
	// its parent's relief. While leaving a raised state the box keeps the raised outline.
	tucked := proto == term.GraphicsKitty && cfg.Elevation < 0 && !cfg.Pressed && cfg.Wave == 0 && surfaceIsPlain(cfg)
	if f := cfg.tweenFrom; f != nil && f.Elevation > 0 {
		tucked = false
	}

	g := morphPixelGeometry{
		pixW:    pixW,
		pixH:    pixH,
		cx:      pixW * 0.5,
		cy:      pixH * 0.5,
		scale:   fch / 16.0,
		cw:      fcw,
		ch:      fch,
		innerX0: ringX,
		innerX1: pixW - ringX,
		innerY0: ringY,
		innerY1: pixH - ringY,
		alpha:   proto == term.GraphicsKitty,
	}
	g.borderW = max(1.0, math.Round(g.scale))

	var bw, bh float64
	if isCompactCapsule(rect, body, cfg) {
		// Compact 3-row capsules (Buttons, Inputs, PIN, Stepper, Select, Tabs, ThemeSelectors,
		// ThemePicker) reach into the top and bottom strips so the relief has room to decay
		// before the middle text cells.
		g.padX = math.Round(fcw * 0.25)
		g.padY = math.Round(fch * 0.54)
		if tucked {
			// Slightly tucked inset well so it nests inside a 3-row ButtonGroup.
			g.padX = math.Round(fcw * 0.30)
			g.padY = math.Round(fch * 0.58)
		}
		bw = max(4.0, pixW-2*g.padX)
		bh = max(4.0, pixH-2*g.padY)
	} else {
		// Multi-row surfaces: the rounded-box silhouette runs along (halo + 0.5) cells.
		g.padX = math.Round((float64(halo) + 0.5) * fcw)
		g.padY = math.Round((float64(halo) + 0.5) * fch)
		if g.padX*2 >= pixW-2 {
			g.padX = max(0, math.Floor((pixW-2)*0.25))
		}
		if g.padY*2 >= pixH-2 {
			g.padY = max(0, math.Floor((pixH-2)*0.25))
		}
		bw = pixW - 2*g.padX
		bh = pixH - 2*g.padY
	}
	g.hx = bw * 0.5
	g.hy = bh * 0.5
	g.radius = radiusPixels(cfg.Rounded, min(bw, bh), fch)
	g.inRoom = max(1.0, min(ringX-g.padX, ringY-g.padY))
	return g
}

const (
	rimNone uint8 = iota
	rimAll        // 1px border on all four sides (flat surfaces)
	rimLit        // 1px border on the two lit sides only (glass / opaque panels)
)

// morphColorTable precomputes every constant of a surface's shading once so the inner
// pixel loop performs zero OKLCH->sRGB conversions, trig, or math.Pow calls.
type morphColorTable struct {
	bR, bG, bB, bodyA float64
	lx, ly            float64

	layers             morphShadows
	vx, vy             [4]float64 // inset layers (slots 2, 3): displacement of the hole
	tw                 [4]float64 // inset layers: fade-out width before the text cells
	hasOuter, hasInner bool

	// Outer layers (slots 0, 1) fitted into the room the surface owns.
	outer [2]fittedShadow

	// Pulse / coalesce waves: copies of the resting outer pair around a grown box, each fitted
	// into the room left beyond that box.
	nWaves                int
	waveHX, waveHY, waveR [2]float64
	wave                  [2][2]fittedShadow

	// Border and focus lines: premultiplied color (clamped per channel, as browsers composite
	// a translucent out-of-gamut color) and alpha.
	rimMode                        uint8
	rimR, rimG, rimB, rimA         float64
	focusR, focusG, focusB, focusA float64
	maxReach                       float64 // widest corner influence, for the symmetry-span fast path
}

func clampF(v, lo, hi float64) float64 {
	if hi < lo {
		hi = lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func newMorphColorTable(cfg SurfaceVisual, ml morphLighting, pal *Palette, g *morphPixelGeometry) morphColorTable {
	bR, bG, bB, _ := ml.bodyOK.ToSRGB()
	ct := morphColorTable{bR: bR, bG: bG, bB: bB, bodyA: ml.bodyOK.A, lx: ml.lx, ly: ml.ly}

	topLeft := ml.lx < 0 && ml.ly < 0
	ct.layers = surfaceShadows(cfg, topLeft, pal, g.scale, g.cw, g.ch)
	canvasR, canvasG, canvasB, _ := pal.BG.ToSRGB()
	canvas := [3]float64{canvasR, canvasG, canvasB}
	outerStrength := stackedShadowStrength(ct.layers[0], ct.layers[1], canvas)
	for i := range ct.layers {
		l := &ct.layers[i]
		if l.a <= 0 {
			continue
		}
		dir := 1.0
		if i%2 == 0 {
			dir = -1.0
		}
		if i < 2 {
			ct.hasOuter = true
			ct.outer[i] = fitShadow(*l, g.hx, g.hy, g.radius, l.off, l.sigma, dir, ml.lx, ml.ly, g.padX, g.padY, outerStrength[i], shadowEdgeLevels, shadowNearEdgeLevels, shadowSoftSigma*g.scale)
		} else {
			ct.hasInner = true
			ct.vx[i] = -ml.lx * l.off * dir
			ct.vy[i] = -ml.ly * l.off * dir
			ct.tw[i] = clampF(1.7*l.sigma, 1.5, g.inRoom)
		}
		ct.maxReach = max(ct.maxReach, l.off+3.2*l.sigma+l.spread)
	}

	// Waves carry the resting raised shadow (mixin pulse/coalesce: $box-shadow: var(--neo-btn-box-shadow)).
	if cfg.Wave > 0 && !cfg.Skeleton {
		restElev := cfg.waveElev
		if restElev == 0 {
			restElev = cfg.Elevation
		}
		if restElev > 0 {
			rest := resolveMorphShadows(restElev, false, false, cfg.Glass, topLeft, pal, g.scale, g.cw, g.ch)
			phase := quantizeWave(cfg.Wave)
			var grows, alphas [2]float64
			alphaSum := 0.0
			for k := 0; k < 2; k++ {
				p := phase + 0.5*float64(k) // the ::after wave runs half a cycle behind
				p -= math.Floor(p)
				grow, alpha := wavePulse(p)
				if cfg.WaveCoalesce {
					grow, alpha = waveCoalesce(p)
				}
				if alpha <= 0.004 {
					continue
				}
				grows[ct.nWaves], alphas[ct.nWaves] = grow, alpha
				alphaSum += alpha
				ct.nWaves++
			}
			// The wave box travels through the room the surface owns, per axis, stopping short of
			// the outermost pixels; where an axis has no room to spare (the sides of a 3-row
			// capsule) the box does not grow on it. Its shadow copy is then fitted into whatever
			// room is left beyond the box, like the resting pair, so a wave fades out before the
			// edge of the owned cells instead of being cut off there.
			travelX := max(0, g.padX-waveEdgeClearPx)
			travelY := max(0, g.padY-waveEdgeClearPx)
			strength := stackedShadowStrength(rest[0], rest[1], canvas)
			for k := 0; k < ct.nWaves; k++ {
				gx, gy := grows[k]*travelX, grows[k]*travelY
				ct.waveHX[k], ct.waveHY[k] = g.hx+gx, g.hy+gy
				ct.waveR[k] = g.radius + min(gx, gy)
				sc := 1 + grows[k]
				for i := 0; i < 2; i++ {
					l := rest[i]
					if l.a <= 0 {
						continue
					}
					dir := 1.0
					if i == 0 {
						dir = -1.0
					}
					f := fitShadow(l, ct.waveHX[k], ct.waveHY[k], ct.waveR[k], l.off*sc, l.sigma*sc, dir, ml.lx, ml.ly, g.padX-gx, g.padY-gy, strength[i]*alphaSum, waveEdgeLevels, waveNearEdgeLevels, shadowSoftSigma*g.scale)
					f.a *= alphas[k]
					ct.wave[k][i] = f
					ct.hasOuter = true
				}
			}
			if ct.nWaves > 0 {
				ct.maxReach = max(ct.maxReach, max(travelX, travelY)+2*(rest[1].off+3.2*rest[1].sigma))
			}
		}
	}

	// Borders and the focus outline, blended from the state being left while a transition runs.
	mode, rim := resolveSurfaceRim(cfg, pal)
	focus := Transparent
	if cfg.Focused && !cfg.Skeleton {
		// outline: 1px solid var(--neo-border-color-focused); outline-offset: -1px
		focus = pal.BorderFocused
	}
	if from := cfg.tweenFrom; from != nil {
		e := surfaceTweenEase(cfg.tweenT)
		fromMode, fromRim := resolveSurfaceRim(*from, pal)
		switch {
		case fromMode == mode:
			rim = MixSRGB(fromRim, rim, e)
		case mode == rimNone:
			mode, rim = fromMode, fromRim.WithAlpha(fromRim.A*(1-e))
		default:
			rim = rim.WithAlpha(rim.A * e)
		}
		if from.Focused != cfg.Focused {
			if cfg.Focused {
				focus = focus.WithAlpha(focus.A * e)
			} else {
				focus = pal.BorderFocused.WithAlpha(pal.BorderFocused.A * (1 - e))
			}
		}
	}
	if mode != rimNone && rim.A > 0 {
		ct.rimMode = mode
		ct.rimR, ct.rimG, ct.rimB, ct.rimA = premultipliedSRGB(rim)
	}
	if focus.A > 0 {
		ct.focusR, ct.focusG, ct.focusB, ct.focusA = premultipliedSRGB(focus)
	}
	return ct
}

// premultipliedSRGB returns c's sRGB components premultiplied by its alpha and clamped to
// [0, 1] per channel, plus the alpha.
func premultipliedSRGB(c OKLCHColor) (r, g, b, a float64) {
	r, g, b, a = c.toSRGBRaw()
	return clamp01(r * a), clamp01(g * a), clamp01(b * a), a
}

// resolveSurfaceRim returns the 1px border line of one surface state. Borderless hides the
// line only; raised / inset / convex surfaces have a transparent border anyway
// (NeoCard.svelte:301).
func resolveSurfaceRim(cfg SurfaceVisual, pal *Palette) (uint8, OKLCHColor) {
	if cfg.Borderless || cfg.Skeleton {
		return rimNone, Transparent
	}
	switch {
	case cfg.Glass && cfg.Elevation == 0:
		if cfg.Hovered {
			return rimAll, pal.GlassBorderFlatHighlight
		}
		return rimAll, pal.GlassBorderFlat
	case cfg.Glass && cfg.Elevation > 0 && !cfg.Convex:
		return rimLit, pal.GlassBorder
	case cfg.Opaque && cfg.Elevation > 0 && !cfg.Convex:
		return rimLit, pal.FilledBorder
	case cfg.Elevation == 0:
		// --neo-border-color: oklch(from currentcolor l c h / 20%) (hover: highlight alpha).
		cur := pal.FG
		if cfg.Color != ColorDefault && !cfg.Filled {
			cur = pal.RoleColor(cfg.Color)
		}
		a := pal.Border.A
		if cfg.Hovered {
			a = pal.BorderHighlight.A
		}
		return rimAll, cur.WithAlpha(a)
	}
	return rimNone, Transparent
}

// surfaceShadows returns the surface's shadow list, blended from the state it is leaving
// while a transition runs.
func surfaceShadows(cfg SurfaceVisual, topLeft bool, pal *Palette, scale, cellW, cellH float64) morphShadows {
	if cfg.Skeleton {
		return morphShadows{}
	}
	to := resolveMorphShadows(cfg.Elevation, cfg.Pressed, cfg.Convex, cfg.Glass, topLeft, pal, scale, cellW, cellH)
	from := cfg.tweenFrom
	if from == nil {
		return to
	}
	a := resolveMorphShadows(from.Elevation, from.Pressed, from.Convex, from.Glass, topLeft, pal, scale, cellW, cellH)
	return lerpMorphShadows(a, to, surfaceTweenEase(cfg.tweenT))
}

// lerpMorphShadows interpolates two shadow lists slot by slot the way CSS interpolates
// box-shadow: lengths linearly, colors premultiplied, and a missing entry as a transparent
// zero-size shadow.
func lerpMorphShadows(a, b morphShadows, t float64) morphShadows {
	var out morphShadows
	for i := range out {
		x, y := a[i], b[i]
		l := shadowLayer{
			off:    x.off + (y.off-x.off)*t,
			sigma:  x.sigma + (y.sigma-x.sigma)*t,
			spread: x.spread + (y.spread-x.spread)*t,
			a:      x.a + (y.a-x.a)*t,
		}
		if l.a > 1e-6 {
			wx, wy := x.a*(1-t), y.a*t
			l.r = (x.r*wx + y.r*wy) / l.a
			l.g = (x.g*wx + y.g*wy) / l.a
			l.b = (x.b*wx + y.b*wy) / l.a
		} else {
			l.a = 0
		}
		out[i] = l
	}
	return out
}

// quantizeWave snaps a wave phase to 1/240 of the cycle so repeated cycles reproduce
// byte-identical strips.
func quantizeWave(p float64) float64 {
	if p <= 0 {
		return 0
	}
	p -= math.Floor(p)
	q := math.Round(p*240.0) / 240.0
	if q <= 0 {
		q = 1
	}
	return q
}

// wavePulse returns the growth fraction (scale - 1) and opacity of the reference pulse
// keyframes at phase p: scale 1 -> 2 linearly; opacity 0 -> 1 by 25%, then -> 0 at 100%.
func wavePulse(p float64) (grow, alpha float64) {
	if p < 0.25 {
		return p, p / 0.25
	}
	return p, (1 - p) / 0.75
}

// waveCoalesce returns the growth fraction and opacity of the reference coalesce keyframes
// at phase p: scale 2 -> 1 and opacity 0 -> 1 by 75% -> 0 at 100%, each keyframe segment
// eased with ease-out = cubic-bezier(0, 0, 0.58, 1).
func waveCoalesce(p float64) (grow, alpha float64) {
	grow = 1 - cubicBezierEase(p, 0, 0, 0.58, 1)
	if p < 0.75 {
		return grow, cubicBezierEase(p/0.75, 0, 0, 0.58, 1)
	}
	return grow, 1 - cubicBezierEase((p-0.75)/0.25, 0, 0, 0.58, 1)
}

// litSideWeight is 1 on the two box sides facing the light and 0 on the other two, switching
// at the corner diagonals exactly as a CSS border with two transparent sides does.
func litSideWeight(nx, ny, lx, ly float64) float64 {
	horiz := 0.0 // left / right side lit?
	if nx*lx > 0 {
		horiz = 1
	}
	vert := 0.0 // top / bottom side lit?
	if ny*ly > 0 {
		vert = 1
	}
	if horiz == vert {
		return horiz
	}
	// Which side does this point of the perimeter belong to?
	t := smoothstep01(-0.12, 0.12, math.Abs(ny)-math.Abs(nx))
	return horiz + (vert-horiz)*t
}

// Outer shadows have to live inside the cells a surface owns: the half-cell frame around the
// box, plus the halo cell when Shadow is set. A layer whose reference extent (offset + blur)
// does not fit that room on an axis is compressed on that axis, offset and blur together,
// until it has decayed before the edge. The targets are what a layer may still add to the
// page canvas (8-bit levels) on the outermost pixel row / column and one pixel further in;
// the guard in evalMorphPixel then removes that last trace.
const (
	shadowEdgeLevels     = 2.0 // resting pair, outermost pixel
	shadowNearEdgeLevels = 8.0 // resting pair, one pixel further in (the guard halves it)
	waveEdgeLevels       = 0.7 // all wave copies together, outermost pixel
	waveNearEdgeLevels   = 2.5 // all wave copies together, one pixel further in
	edgeGuardPx          = 2.0 // the guard reaches zero on the outermost pixel, full strength 2px in
	shadowSoftSigma      = 1.6 // CSS px: a fitted blur is never squeezed sharper than this
	waveEdgeClearPx      = 2.5 // a wave box stops this far from the edge of the owned cells
)

// fittedShadow is an outer shadow layer after fitting: the half extents and corner radius of
// its shape, the per-axis displacement of that shape, and its per-axis blur.
type fittedShadow struct {
	hx, hy, rad float64
	vx, vy      float64
	sx, sy      float64
	r, g, b, a  float64
}

// fitShadow fits a layer with the given offset and blur, cast by a rounded box of half extents
// (hx, hy) and corner radius rad, into roomX / roomY pixels beyond that box. strength is what
// the layer (with everything stacked on it) adds to the canvas at full weight, in 8-bit
// levels; edge and nearEdge are the levels allowed on the outermost pixel and one pixel
// further in; soft is the blur below which an edge stops reading as a shadow.
func fitShadow(l shadowLayer, hx, hy, rad, off, sigma, dir, lx, ly, roomX, roomY, strength, edge, nearEdge, soft float64) fittedShadow {
	z0, z1 := 0.0, 0.0
	if strength > 0 {
		z0, z1 = normalTail(edge/strength), normalTail(nearEdge/strength)
	}
	ox, sx, ix := fitShadowAxis(off, sigma, roomX, z0, z1, soft)
	oy, sy, iy := fitShadowAxis(off, sigma, roomY, z0, z1, soft)
	f := fittedShadow{
		hx: max(0.5, hx-ix), hy: max(0.5, hy-iy),
		vx: -lx * ox * dir, vy: -ly * oy * dir, sx: sx, sy: sy,
		r: l.r, g: l.g, b: l.b, a: l.a,
	}
	f.rad = min(rad, f.hx, f.hy)
	return f
}

// fitShadowAxis fits one axis of a layer: the blurred edge of its shape has to sit at least
// z0 sigmas before the center of the outermost pixel of the room and z1 sigmas before the
// next one. Offset and blur shrink together, by one factor, until it does. The blur stops
// shrinking at soft (a hard-edged shadow reads as a cut, which is what fitting is meant to
// avoid); from there the offset alone gives way, and on an axis with no room to spare (the
// sides of a 3-row capsule) the shape is inset instead, so the layer fades out softly
// behind the box edge on both sides.
func fitShadowAxis(off, sigma, room, z0, z1, soft float64) (o, s, inset float64) {
	k := 1.0
	if e := off + z0*sigma; e > room-0.5 {
		k = min(k, (room-0.5)/e)
	}
	if e := off + z1*sigma; e > room-1.5 {
		k = min(k, (room-1.5)/e)
	}
	k = max(k, 0)
	o, s = off*k, sigma*k
	if floor := min(sigma, soft); s < floor {
		s = floor
		if lim := min(room-0.5-z0*s, room-1.5-z1*s); lim >= 0 {
			o = min(o, lim)
		} else {
			o, inset = 0, -lim
		}
	}
	return o, s, inset
}

// normalTail returns z >= 0 such that a Gaussian edge has fallen to the fraction t of its
// full weight z sigmas beyond it (0 for t >= 0.5).
func normalTail(t float64) float64 {
	if t >= 0.5 {
		return 0
	}
	lo, hi := 0.0, 3.96 // gaussianShadowWeight is exactly 0 from 3.96 sigma
	for range 30 {
		m := 0.5 * (lo + hi)
		if gaussianShadowWeight(m, 1) > t {
			lo = m
		} else {
			hi = m
		}
	}
	return hi
}

// stackedShadowStrength returns, for each layer of an outer pair, how many 8-bit levels the
// layer adds to the canvas at full weight. Two layers that push the canvas the same way (the
// two dark layers of glass) land on top of each other and share one budget.
func stackedShadowStrength(a, b shadowLayer, canvas [3]float64) [2]float64 {
	one := func(l shadowLayer) (strength, sign float64) {
		if l.a <= 0 {
			return 0, 0
		}
		sum := 0.0
		for k, c := range [3]float64{l.r, l.g, l.b} {
			d := c - canvas[k]
			strength = max(strength, math.Abs(d))
			sum += d
		}
		if sum < 0 {
			sign = -1
		} else {
			sign = 1
		}
		return strength * l.a * 255, sign
	}
	sa, ga := one(a)
	sb, gb := one(b)
	if ga*gb > 0 {
		return [2]float64{sa + sb, sa + sb}
	}
	return [2]float64{sa, sb}
}

// fittedShadowWeight is the weight of a blurred rounded box at (px, py) for a per-axis blur
// (sx, sy). With equal blurs it is the Gaussian falloff of the signed distance. Otherwise
// it is bounded axis by axis by the blurred bounding box (a blurred shape is never stronger
// than its blurred bounding box, and along a straight edge they are the same thing), and in
// the corner by the falloff of the distance to the rounded outline with the blur taken
// across it. A layer squeezed on one axis therefore hugs that side of the box and wraps the
// corner into the other, instead of ending in a straight cut.
func fittedShadowWeight(px, py, cx, cy, hx, hy, r, sx, sy float64) float64 {
	qx := math.Abs(px-cx) - (hx - r)
	qy := math.Abs(py-cy) - (hy - r)
	if sx == sy {
		return gaussianShadowWeight(math.Hypot(max(qx, 0), max(qy, 0))+min(max(qx, qy), 0)-r, sx)
	}
	w := gaussianShadowWeight(qx-r, sx)
	if w <= 0 {
		return 0
	}
	w = min(w, gaussianShadowWeight(qy-r, sy))
	if w > 0 && qx > 0 && qy > 0 {
		l := math.Hypot(qx, qy)
		w = min(w, gaussianShadowWeight(l-r, math.Sqrt(sx*sx*qx*qx+sy*sy*qy*qy)/l))
	}
	return w
}

// evalMorphPixel computes the exact anti-aliased morphonic RGBA color at physical
// square-pixel coordinate (px, py) relative to rect's top-left corner.
//
// Everything a surface draws is composited "over" what lies behind it, so the pixel is
// accumulated as a premultiplied color plus the transmittance left for the backdrop. With
// g.alpha that pair is emitted as straight-alpha RGBA and canvasRGB is ignored; otherwise it
// is resolved over canvasRGB into an opaque pixel. Compositing the former over a canvas
// gives the latter.
func evalMorphPixel(px, py float64, g *morphPixelGeometry, ct *morphColorTable, canvasRGB [3]float64) (uint8, uint8, uint8, uint8) {
	d := sdRoundedBox(px, py, g.cx, g.cy, g.hx, g.hy, g.radius)
	cov := clamp01(0.5 - d)

	// 1. OUTSIDE the box: pulse waves, then the outer shadow pair. Both are fitted to decay
	// before the edge of the cells the surface owns; the guard only removes their last trace
	// on the outermost pixels.
	var oR, oG, oB float64
	oT := 1.0
	if cov < 1.0 && ct.hasOuter {
		ex := min(px, g.pixW-px) - 0.5
		ey := min(py, g.pixH-py) - 0.5
		if ex > 0 && ey > 0 {
			guard := 1.0
			if ex < edgeGuardPx || ey < edgeGuardPx {
				guard = smoothstep01(0, edgeGuardPx, ex) * smoothstep01(0, edgeGuardPx, ey)
			}
			for k := 0; k < ct.nWaves; k++ {
				// An outer box-shadow is not painted under its own box: a wave is the ring of
				// shadow around the grown box, not a filled plate.
				ring := clamp01(sdRoundedBox(px, py, g.cx, g.cy, ct.waveHX[k], ct.waveHY[k], ct.waveR[k])+0.5) * guard
				if ring <= 0 {
					continue
				}
				for i := 0; i < 2; i++ {
					f := &ct.wave[k][i]
					if f.a <= 0 {
						continue
					}
					w := fittedShadowWeight(px-f.vx, py-f.vy, g.cx, g.cy, f.hx, f.hy, f.rad, f.sx, f.sy) * f.a * ring
					k1 := 1 - w
					oR, oG, oB, oT = oR*k1+f.r*w, oG*k1+f.g*w, oB*k1+f.b*w, oT*k1
				}
			}
			for i := 0; i < 2; i++ {
				f := &ct.outer[i]
				if f.a <= 0 {
					continue
				}
				w := fittedShadowWeight(px-f.vx, py-f.vy, g.cx, g.cy, f.hx, f.hy, f.rad, f.sx, f.sy) * f.a * guard
				k1 := 1 - w
				oR, oG, oB, oT = oR*k1+f.r*w, oG*k1+f.g*w, oB*k1+f.b*w, oT*k1
			}
		}
	}

	// 2. INSIDE the box: surface fill (a translucent veil for glass), the inset shadow pair,
	// borders.
	var iR, iG, iB float64
	iT := 1.0
	if cov > 0.0 {
		iR, iG, iB, iT = ct.bR*ct.bodyA, ct.bG*ct.bodyA, ct.bB*ct.bodyA, 1-ct.bodyA

		// Inset shadows fade to zero before the text-cell boundary (innerX0..innerX1,
		// innerY0..innerY1) so no hard seam ever appears against the flat cell fills.
		if ct.hasInner {
			dxIn := max(0.0, max(g.innerX0-px, px-g.innerX1))
			dyIn := max(0.0, max(g.innerY0-py, py-g.innerY1))
			band := min(g.inRoom+d, max(dxIn, dyIn))
			if band > 0 {
				for i := 2; i < 4; i++ {
					l := &ct.layers[i]
					if l.a <= 0 {
						continue
					}
					dl := sdRoundedBox(px-ct.vx[i], py-ct.vy[i], g.cx, g.cy, g.hx, g.hy, g.radius) + l.spread
					w := gaussianShadowWeight(-dl, l.sigma) * l.a * smoothstep01(0, ct.tw[i], band)
					k1 := 1 - w
					iR, iG, iB, iT = iR*k1+l.r*w, iG*k1+l.g*w, iB*k1+l.b*w, iT*k1
				}
			}
		}

		// A true 1px line at full token strength: flat borders, the lit-edge hairline of glass
		// and opaque panels, and the focus outline (outline-offset: -1px puts it on the border).
		if ct.rimMode != rimNone || ct.focusA > 0 {
			band := clamp01(0.5-d) - clamp01(0.5-(d+g.borderW))
			if band > 0 {
				if ct.rimMode != rimNone {
					w := band * ct.rimA
					if ct.rimMode == rimLit {
						nx, ny := sdRoundedBoxNormal(px, py, g.cx, g.cy, g.hx, g.hy, g.radius)
						w *= litSideWeight(nx, ny, ct.lx, ct.ly)
					}
					k1, c := 1-w, w/ct.rimA
					iR, iG, iB, iT = iR*k1+ct.rimR*c, iG*k1+ct.rimG*c, iB*k1+ct.rimB*c, iT*k1
				}
				if ct.focusA > 0 {
					k1 := 1 - band*ct.focusA
					iR, iG, iB, iT = iR*k1+ct.focusR*band, iG*k1+ct.focusG*band, iB*k1+ct.focusB*band, iT*k1
				}
			}
		}
	}

	// 3. Anti-aliased box edge between the two regions.
	r := oR + (iR-oR)*cov
	gr := oG + (iG-oG)*cov
	b := oB + (iB-oB)*cov
	t := oT + (iT-oT)*cov
	return resolveMorphRGBA(r, gr, b, t, g.alpha, canvasRGB)
}

// resolveMorphRGBA turns a premultiplied color and the transmittance left for the backdrop
// into the emitted pixel: straight-alpha RGBA, or opaque over canvasRGB.
func resolveMorphRGBA(r, g, b, t float64, alpha bool, canvasRGB [3]float64) (uint8, uint8, uint8, uint8) {
	if !alpha {
		return srgbFloatToByte(r + t*canvasRGB[0]), srgbFloatToByte(g + t*canvasRGB[1]), srgbFloatToByte(b + t*canvasRGB[2]), 255
	}
	// A premultiplied component can exceed the coverage only where a line color is brighter
	// than sRGB white allows at its alpha; the pixel then takes just enough alpha to carry it.
	a := min(1, max(1-t, r, g, b))
	if a < 1.0/510.0 {
		return 0, 0, 0, 0
	}
	if a >= 1 {
		return srgbFloatToByte(r), srgbFloatToByte(g), srgbFloatToByte(b), 255
	}
	return srgbFloatToByte(r / a), srgbFloatToByte(g / a), srgbFloatToByte(b / a), srgbFloatToByte(a)
}

func lerpF(a, b, t float64) float64 {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	return a + (b-a)*t
}

func srgbFloatToByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(math.Round(v * 255.0))
}

func resolveSurfacePixelProto(req RenderMode, caps term.Capabilities) term.GraphicsMode {
	switch req {
	case RenderText:
		return term.GraphicsHalfBlock
	case RenderPixels:
		if caps.KittyGraphics {
			return term.GraphicsKitty
		}
		if caps.Sixel && caps.CellHeightPx > 0 && caps.CellHeightPx%6 == 0 {
			return term.GraphicsSixel
		}
		return term.GraphicsHalfBlock
	default: // RenderAuto
		if caps.KittyGraphics {
			return term.GraphicsKitty
		}
		if caps.Sixel && caps.CellHeightPx > 0 && caps.CellHeightPx%6 == 0 {
			return term.GraphicsSixel
		}
		return term.GraphicsHalfBlock
	}
}

func isNativePixelProto(rm RenderMode, caps term.Capabilities) (term.GraphicsMode, bool) {
	proto := resolveSurfacePixelProto(rm, caps)
	if proto == term.GraphicsKitty || proto == term.GraphicsSixel {
		return proto, true
	}
	return proto, false
}

func surfaceStripID(rect term.Rect, stripIdx uint32) uint32 {
	h := uint32(2166136261)
	for _, v := range [5]uint32{uint32(rect.X), uint32(rect.Y), uint32(rect.W), uint32(rect.H), stripIdx + 17} {
		h ^= v
		h *= 16777619
	}
	h &= 0x7FFFFFFF
	if h == 0 {
		h = 1
	}
	return h
}

// paintUnifiedMorphonicPerimeter paints the morphonic perimeter around body using either:
//   - Native Pixel mode (Kitty / Sixel): 4 non-overlapping anti-aliased SDF + Gaussian strips
//     with transparent pal.BG material and zero-seam inner decay.
//   - Unified Curved Text mode (RenderText): smooth Bezier curved perimeters (╭─╮│╰─╯) with
//     4-corner directional OKLCH lighting, seamless frosted Glass blending, and true-vector
//     semicircular pills for 1-row badges, nested active segments, and filled/tinted buttons.
func paintUnifiedMorphonicPerimeter(buf *term.Buffer, rect, body term.Rect, cfg SurfaceVisual, bgOK OKLCHColor, pal *Palette, src LightSource, snapshotBG *bgSnapshot) {
	if buf == nil || rect.Empty() || body.Empty() || !surfaceDrawsPerimeter(body, cfg) {
		return
	}
	proto, useNativePixel := isNativePixelProto(cfg.RenderMode, buf.Caps)
	if useNativePixel {
		paintNativePixelPerimeter(buf, rect, body, cfg, bgOK, pal, src, snapshotBG, proto)
		return
	}
	ml := resolveMorphLighting(cfg, bgOK, pal, src)
	paintCurvedTextPerimeter(buf, rect, body, cfg, ml, pal, snapshotBG)
}

// surfaceDrawsPerimeter reports whether the surface has a perimeter to draw at all.
// Borderless hides the border line, not the relief (NeoCard.svelte:335). What remains
// depends on the rows available: a 1-row chip keeps its end-caps when it has a fill of its
// own or is recessed, two rows have no room, and three or more rows carry the full ring
// whenever an elevation or wave is showing.
func surfaceDrawsPerimeter(body term.Rect, cfg SurfaceVisual) bool {
	if !cfg.Borderless {
		return true
	}
	switch {
	case body.H == 1:
		return !surfaceIsPlain(cfg) || surfaceHasRecess(cfg)
	case body.H == 2:
		return false
	default:
		return surfaceHasRelief(cfg) || cfg.Wave != 0
	}
}

// surfacePixelInterior returns the part of body that native pixel strips leave to the text
// cells: body without its two end-cap cells (1 row) or without its outermost ring of cells.
// ok is false when no strips are drawn for this surface.
func surfacePixelInterior(rect, body term.Rect, cfg SurfaceVisual) (inner term.Rect, ok bool) {
	if rect.Empty() || body.Empty() || !surfaceDrawsPerimeter(body, cfg) {
		return body, false
	}
	if body.H == 1 {
		if body.W < 2 {
			return body, false
		}
		return term.Rect{X: body.X + 1, Y: body.Y, W: body.W - 2, H: 1}, true
	}
	edge := body.X - rect.X + 1
	if 2*edge > rect.H || 2*edge > rect.W {
		return body, false
	}
	return term.Rect{X: body.X + 1, Y: body.Y + 1, W: body.W - 2, H: body.H - 2}, true
}

func paintNativePixelPerimeter(buf *term.Buffer, rect, body term.Rect, cfg SurfaceVisual, bgOK OKLCHColor, pal *Palette, src LightSource, snapshotBG *bgSnapshot, proto term.GraphicsMode) {
	bufCW, bufCH := term.SubcellDimensions(proto, buf.Caps)
	physCW, physCH := physicalCellPixels(buf.Caps)
	halo := body.X - rect.X
	if _, ok := surfacePixelInterior(rect, body, cfg); !ok {
		return
	}

	// Kitty strips are straight-alpha and independent of what is behind the surface, so one
	// raster serves every background. Sixel has no alpha: its strips are composited over the
	// sampled background cells and keyed by them.
	alpha := proto == term.GraphicsKitty
	var bgBytes [3]uint8
	var uniformBGRGB [3]float64
	uniformBG := true
	if !alpha {
		bgBytes, uniformBGRGB, uniformBG = isUniformPerimeterBG(rect, body, cfg, snapshotBG, pal.BG)
	}

	cacheKey := surfaceStripCacheKey{
		rectW:   rect.W,
		rectH:   rect.H,
		bodyW:   body.W,
		bodyH:   body.H,
		halo:    halo,
		vis:     makeSurfaceVisualKey(cfg),
		pal:     paletteKeyOf(pal),
		src:     src,
		proto:   proto,
		bufCW:   bufCW,
		bufCH:   bufCH,
		physCW:  physCW,
		physCH:  physCH,
		uniform: uniformBG,
	}
	switch {
	case alpha:
	case uniformBG:
		cacheKey.bgRGB = bgBytes
	default:
		// Surfaces over a varied backdrop (a dialog over the fogged page, a control on a glass
		// pane) are keyed by the exact background cells their strips sample.
		cacheKey.bgHash = hashPerimeterBG(rect, body, snapshotBG, pal.BG)
	}

	// 1-row inline capsules (Pills, Badges, active tinted Tab pill, recessed text buttons):
	// anti-aliased semicircular end-caps.
	if body.H == 1 {
		leftRect := term.Rect{X: body.X, Y: body.Y, W: 1, H: 1}
		rightRect := term.Rect{X: body.X + body.W - 1, Y: body.Y, W: 1, H: 1}
		set, ok := getCachedSurfaceStrips(cacheKey)
		if !ok {
			ml := resolveMorphLighting(cfg, bgOK, pal, src)
			set = surfaceStripSet{strips: [4]cachedPixelStrip{
				0: newCachedPixelStrip(buildMorphCap(rect, body, cfg, ml, pal, snapshotBG, alpha, uniformBG, uniformBGRGB, false, bufCW, bufCH, physCW, physCH)),
				1: newCachedPixelStrip(buildMorphCap(rect, body, cfg, ml, pal, snapshotBG, alpha, uniformBG, uniformBGRGB, true, bufCW, bufCH, physCW, physCH)),
			}}
			putCachedSurfaceStrips(cacheKey, set)
		}
		if set.strips[0].pb != nil {
			buf.DrawImagePrehashed(surfaceStripID(rect, 10), leftRect, set.strips[0].pb, set.strips[0].hash, proto)
		}
		if set.strips[1].pb != nil {
			buf.DrawImagePrehashed(surfaceStripID(rect, 11), rightRect, set.strips[1].pb, set.strips[1].hash, proto)
		}
		return
	}

	topRows := halo + 1
	botRows := halo + 1
	leftCols := halo + 1
	rightCols := halo + 1

	topStrip := term.Rect{X: rect.X, Y: rect.Y, W: rect.W, H: topRows}
	botStrip := term.Rect{X: rect.X, Y: rect.Y + rect.H - botRows, W: rect.W, H: botRows}
	midH := rect.H - topRows - botRows
	leftStrip := term.Rect{X: rect.X, Y: rect.Y + topRows, W: leftCols, H: midH}
	rightStrip := term.Rect{X: rect.X + rect.W - rightCols, Y: rect.Y + topRows, W: rightCols, H: midH}

	set, ok := getCachedSurfaceStrips(cacheKey)
	if !ok {
		ml := resolveMorphLighting(cfg, bgOK, pal, src)
		geom := computeMorphPixelGeometry(rect, body, cfg, physCW, physCH, proto)
		ct := newMorphColorTable(cfg, ml, pal, &geom)
		sb := stripBuilder{
			rect: rect, geom: &geom, ct: &ct, snapshotBG: snapshotBG, fallback: pal.BG,
			uniform: uniformBG, uniformRGB: uniformBGRGB,
			bufCW: bufCW, bufCH: bufCH, physCW: physCW, physCH: physCH, spanRows: topRows,
		}
		set.strips[0] = newCachedPixelStrip(sb.build(topStrip, true))
		set.strips[1] = newCachedPixelStrip(sb.build(botStrip, true))
		if midH > 0 {
			set.strips[2] = newCachedPixelStrip(sb.build(leftStrip, false))
			set.strips[3] = newCachedPixelStrip(sb.build(rightStrip, false))
		}
		putCachedSurfaceStrips(cacheKey, set)
	}
	if set.strips[0].pb != nil {
		buf.DrawImagePrehashed(surfaceStripID(rect, 0), topStrip, set.strips[0].pb, set.strips[0].hash, proto)
	}
	if set.strips[1].pb != nil {
		buf.DrawImagePrehashed(surfaceStripID(rect, 1), botStrip, set.strips[1].pb, set.strips[1].hash, proto)
	}
	if midH > 0 {
		if set.strips[2].pb != nil {
			buf.DrawImagePrehashed(surfaceStripID(rect, 2), leftStrip, set.strips[2].pb, set.strips[2].hash, proto)
		}
		if set.strips[3].pb != nil {
			buf.DrawImagePrehashed(surfaceStripID(rect, 3), rightStrip, set.strips[3].pb, set.strips[3].hash, proto)
		}
	}
}

// stripBuilder rasterizes one perimeter strip of a surface.
type stripBuilder struct {
	rect           term.Rect
	geom           *morphPixelGeometry
	ct             *morphColorTable
	snapshotBG     *bgSnapshot
	fallback       OKLCHColor
	uniform        bool
	uniformRGB     [3]float64
	bufCW, bufCH   int
	physCW, physCH int
	spanRows       int
}

// sideSpan returns the pixel rows of a side strip (left or right of rect, between the top
// and bottom strips) that repeat row ref: rows ref+1 through end-1. Down a side every pixel
// term varies only within the reach of the corners, so the margin is the one along the top
// and bottom strips with the axes swapped, measured from the top and bottom edges of rect.
func (sb *stripBuilder) sideSpan(strip term.Rect) (ref, end int) {
	geom := sb.geom
	marginPy := geom.padY + geom.radius + float64(strip.W)*geom.cw + sb.ct.maxReach + geom.ch + 4.0
	midY0 := int(math.Ceil(marginPy / (float64(sb.physCH) / float64(sb.bufCH))))
	startRow := (strip.Y - sb.rect.Y) * sb.bufCH
	ref = max(0, midY0-startRow)
	end = min(strip.H*sb.bufCH, sb.rect.H*sb.bufCH-midY0-startRow)
	return ref, end
}

func (sb *stripBuilder) build(strip term.Rect, horizSpan bool) *term.PixelBuffer {
	if strip.Empty() {
		return nil
	}
	geom, ct := sb.geom, sb.ct
	pb := term.NewPixelBuffer(strip.W*sb.bufCW, strip.H*sb.bufCH)
	if sb.uniform {
		relStartX := float64(strip.X-sb.rect.X) * float64(sb.physCW)
		relStartY := float64(strip.Y-sb.rect.Y) * float64(sb.physCH)
		stepX := float64(sb.physCW) / float64(sb.bufCW)
		stepY := float64(sb.physCH) / float64(sb.bufCH)
		put := func(off int, r, g, b, a uint8) {
			pb.Pix[off+0] = r
			pb.Pix[off+1] = g
			pb.Pix[off+2] = b
			pb.Pix[off+3] = a
		}
		// raster evaluates pixels [sx0, sx1) of row sy.
		raster := func(sy, sx0, sx1 int) {
			py := relStartY + (float64(sy)+0.5)*stepY
			dstRow := sy * pb.Width * 4
			for sx := sx0; sx < sx1; sx++ {
				px := relStartX + (float64(sx)+0.5)*stepX
				r, g, b, a := evalMorphPixel(px, py, geom, ct, sb.uniformRGB)
				put(dstRow+sx*4, r, g, b, a)
			}
		}

		// Along a straight edge every column is identical: rasterize the two corner regions
		// and repeat one column across the middle.
		if horizSpan {
			marginPx := geom.padX + geom.radius + float64(sb.spanRows)*geom.ch + ct.maxReach + geom.cw + 4.0
			midX0 := int(math.Ceil(marginPx / stepX))
			midX1 := pb.Width - midX0
			if midX0 > 0 && midX1 > midX0+4 && midX1 < pb.Width {
				for sy := 0; sy < pb.Height; sy++ {
					raster(sy, 0, midX0+1)
					dstRow := sy * pb.Width * 4
					refOff := dstRow + midX0*4
					r0, g0, b0, a0 := pb.Pix[refOff], pb.Pix[refOff+1], pb.Pix[refOff+2], pb.Pix[refOff+3]
					for sx := midX0 + 1; sx < midX1; sx++ {
						put(dstRow+sx*4, r0, g0, b0, a0)
					}
					raster(sy, midX1, pb.Width)
				}
				return pb
			}
		}

		// Likewise every row of a side strip is identical between the rows level with the
		// corner regions: rasterize those and repeat one row down the middle.
		if !horizSpan {
			if ref, end := sb.sideSpan(strip); end > ref+4 {
				rowBytes := pb.Width * 4
				refRow := pb.Pix[ref*rowBytes : (ref+1)*rowBytes]
				for sy := 0; sy < pb.Height; sy++ {
					if sy > ref && sy < end {
						copy(pb.Pix[sy*rowBytes:(sy+1)*rowBytes], refRow)
						continue
					}
					raster(sy, 0, pb.Width)
				}
				return pb
			}
		}

		for sy := 0; sy < pb.Height; sy++ {
			raster(sy, 0, pb.Width)
		}
		return pb
	}

	for cy := 0; cy < strip.H; cy++ {
		relCellY := (strip.Y + cy) - sb.rect.Y
		for cx := 0; cx < strip.W; cx++ {
			relCellX := (strip.X + cx) - sb.rect.X
			cR, cG, cB := snapshotCellSRGB(sb.snapshotBG, strip.X+cx, strip.Y+cy, sb.fallback)
			bgRGB := [3]float64{cR, cG, cB}

			for sy := 0; sy < sb.bufCH; sy++ {
				py := (float64(relCellY) + (float64(sy)+0.5)/float64(sb.bufCH)) * float64(sb.physCH)
				dstRow := (cy*sb.bufCH + sy) * pb.Width * 4
				for sx := 0; sx < sb.bufCW; sx++ {
					px := (float64(relCellX) + (float64(sx)+0.5)/float64(sb.bufCW)) * float64(sb.physCW)
					r, gr, b, a := evalMorphPixel(px, py, geom, ct, bgRGB)
					off := dstRow + (cx*sb.bufCW+sx)*4
					pb.Pix[off+0] = r
					pb.Pix[off+1] = gr
					pb.Pix[off+2] = b
					pb.Pix[off+3] = a
				}
			}
		}
	}
	return pb
}

// buildMorphCap rasterizes one semicircular end-cap cell of a 1-row capsule. A recessed
// capsule also gets the inset shadow pair inside the cap, faded out toward the text cells.
// With alpha the cell outside the arc is transparent; otherwise it is the sampled background.
func buildMorphCap(rect, body term.Rect, cfg SurfaceVisual, ml morphLighting, pal *Palette, snapshotBG *bgSnapshot, alpha, uniformBG bool, uniformRGB [3]float64, isRight bool, bufCW, bufCH, physCW, physCH int) *term.PixelBuffer {
	pb := term.NewPixelBuffer(bufCW, bufCH)
	fcw, fch := float64(physCW), float64(physCH)
	rad := fch * 0.5
	capCX := fcw
	cellX := body.X
	if isRight {
		capCX = 0
		cellX = body.X + body.W - 1
	}
	capCY := fch * 0.5
	kx := rad / max(1.0, fcw*0.90)

	canvas := uniformRGB
	if !alpha && !uniformBG {
		canvas[0], canvas[1], canvas[2] = snapshotCellSRGB(snapshotBG, cellX, body.Y, pal.BG)
	}
	bR, bG, bB, _ := ml.bodyOK.ToSRGB()
	bodyA := clamp01(ml.bodyOK.A)

	// Signed distance to the 1-row capsule (arc squashed to fit the cap cell).
	sd := func(x, y float64) float64 {
		dx := x - capCX
		if (dx < 0) != isRight && dx != 0 {
			return math.Hypot(dx*kx, y-capCY) - rad
		}
		return math.Abs(y-capCY) - rad
	}

	var layers morphShadows
	if surfaceHasRecess(cfg) {
		// Only the inset pair (slots 2, 3) is drawn inside a cap.
		layers = surfaceShadows(cfg, ml.lx < 0 && ml.ly < 0, pal, fch/16.0, fcw, fch)
	}

	for sy := 0; sy < bufCH; sy++ {
		py := ((float64(sy) + 0.5) / float64(bufCH)) * fch
		rowOff := sy * bufCW * 4
		for sx := 0; sx < bufCW; sx++ {
			px := ((float64(sx) + 0.5) / float64(bufCW)) * fcw
			d := sd(px, py)
			cov := clamp01(0.5 - d)
			var iR, iG, iB float64
			iT := 1.0
			if cov > 0 {
				iR, iG, iB, iT = bR*bodyA, bG*bodyA, bB*bodyA, 1-bodyA
				seam := math.Abs(px - capCX)
				for i := 2; i < 4; i++ {
					l := &layers[i]
					if l.a <= 0 {
						continue
					}
					dir := 1.0
					if i == 2 {
						dir = -1.0
					}
					dl := sd(px+ml.lx*l.off*dir, py+ml.ly*l.off*dir) + l.spread
					w := gaussianShadowWeight(-dl, l.sigma) * l.a * smoothstep01(0, clampF(1.7*l.sigma, 1.5, fcw*0.9), seam)
					k1 := 1 - w
					iR, iG, iB, iT = iR*k1+l.r*w, iG*k1+l.g*w, iB*k1+l.b*w, iT*k1
				}
			}
			off := rowOff + sx*4
			pb.Pix[off+0], pb.Pix[off+1], pb.Pix[off+2], pb.Pix[off+3] =
				resolveMorphRGBA(iR*cov, iG*cov, iB*cov, 1+(iT-1)*cov, alpha, canvas)
		}
	}
	return pb
}

func snapshotCellBG(snapshotBG *bgSnapshot, cx, cy int, fallback style.Color) style.Color {
	if c := snapshotBG.at(cx, cy); c.IsSet() {
		return c
	}
	return fallback
}

func snapshotCellOK(snapshotBG *bgSnapshot, cx, cy int, fallback OKLCHColor) OKLCHColor {
	col := snapshotCellBG(snapshotBG, cx, cy, style.NoColor)
	if !col.IsSet() {
		return fallback
	}
	r, g, b := col.ResolveRGB()
	return FromSRGB(float64(r)/255.0, float64(g)/255.0, float64(b)/255.0, 1.0)
}

func snapshotCellSRGB(snapshotBG *bgSnapshot, cx, cy int, fallback OKLCHColor) (float64, float64, float64) {
	col := snapshotCellBG(snapshotBG, cx, cy, style.NoColor)
	if col.IsSet() {
		r, g, b := col.ResolveRGB()
		return float64(r) / 255.0, float64(g) / 255.0, float64(b) / 255.0
	}
	r, g, b, _ := fallback.ToSRGB()
	return r, g, b
}

// paintCurvedTextPerimeter paints a clean, crisp xterm.js-safe fallback surface in RenderText mode:
//   - No fake blur, no outer BG shadow smudges, and zero Legacy Computing sextants.
//   - Preserves the exact Kitty spatial footprint and rounded outline shape across all controls:
//   - 1-row inline pills/badges (and nested active ThemePicker segment): semicircular ....
//   - All 3-row buttons/inputs/PINs/steppers/selects/tabs & multi-row cards (including
//     Filled, Tinted, Raised, Inset, Pressed, Convex, Flat, Glass): uniform crisp curved
//     Bezier outlines (╭─╮│╰─╯) with clean, legible OKLCH edge contrast in Light & Dark modes.
func paintCurvedTextPerimeter(buf *term.Buffer, rect, body term.Rect, cfg SurfaceVisual, ml morphLighting, pal *Palette, snapshotBG *bgSnapshot) {
	canvasCol := pal.BG.ToStyleColor()
	topLit := ml.ly < 0
	leftLit := ml.lx < 0

	// 1. 1-row inline capsules (Pills, Badges, active tinted Tab pill):
	//    monolithic curved  ...  caps matching interior RGB identically.
	if body.H == 1 {
		if body.W < 2 {
			return
		}
		pillOK := ml.bodyOK
		if cfg.Glass {
			bgSnap := snapshotCellOK(snapshotBG, body.X+1, body.Y, pal.BG)
			pillOK = pillOK.BlendOver(bgSnap)
		}
		bodyCol := pillOK.ToStyleColor()
		leftBG := snapshotCellBG(snapshotBG, body.X, body.Y, canvasCol)
		rightBG := snapshotCellBG(snapshotBG, body.X+body.W-1, body.Y, canvasCol)
		buf.SetCell(body.X, body.Y, term.Cell{Rune: '', Width: 1, FG: bodyCol, BG: leftBG})
		buf.SetCell(body.X+body.W-1, body.Y, term.Cell{Rune: '', Width: 1, FG: bodyCol, BG: rightBG})
		return
	}

	halo := body.X - rect.X
	x0, y0 := body.X, body.Y
	x1, y1 := body.X+body.W-1, body.Y+body.H-1
	if x1 <= x0 || y1 <= y0 {
		return
	}

	// 2. Nested 3-row inset capsule inside a parent 3-row horizontal bar (e.g. active
	//    ThemePicker preset inside its raised ButtonGroup): render as a clean recessed
	//    1-row semicircular pill (...) on midY so the parent bar's curved outline
	//    stays 100% continuous with zero colliding corners.
	if isCompactCapsule(rect, body, cfg) && ml.isInset && !cfg.Filled && !cfg.Tinted && !cfg.Glass && isNestedInsideHorizBar(buf, body) {
		midY := y0 + 1
		wellStr := 0.24
		if pal.Mode == ModeDark {
			wellStr = 0.42
		}
		wellOK := MixSRGB(pal.BG, ml.darkPeak, wellStr)
		wellCol := wellOK.ToStyleColor()
		clip := buf.Clip()
		for x := x0 + 1; x < x1; x++ {
			if !clip.Contains(x, midY) {
				continue
			}
			cur := buf.At(x, midY)
			buf.SetCell(x, midY, term.Cell{Rune: cur.Rune, Width: max(1, cur.Width), FG: cur.FG, BG: wellCol, Attrs: cur.Attrs})
		}
		lBG := snapshotCellBG(snapshotBG, x0, midY, canvasCol)
		rBG := snapshotCellBG(snapshotBG, x1, midY, canvasCol)
		buf.SetCell(x0, midY, term.Cell{Rune: '', Width: 1, FG: wellCol, BG: lBG})
		buf.SetCell(x1, midY, term.Cell{Rune: '', Width: 1, FG: wellCol, BG: rBG})
		return
	}

	bodyOK := ml.bodyOK
	if cfg.Glass {
		bodyOK = bodyOK.BlendOver(pal.BG)
	}

	// 3. Filled surfaces (Primary / Confirm / Notify CTAs): solid 50%..50% block fill
	//    (▗▄▖ / ▐...▌ / ▝▀▘) matching the exact height & horizontal footprint of ╭─╮│╰─╯
	//    neighbors with zero hollow border moat.
	if cfg.Filled || cfg.Skeleton {
		paintSolidFilledBlock(buf, body, cfg, ml, pal, snapshotBG)
		return
	}

	// 4. Flat surfaces (including Flat Glass): clean uniform curved outline ╭─╮│╰─╯.
	if ml.isFlat || (cfg.Glass && cfg.Elevation == 0) {
		rimOK := pal.Border.BlendOver(pal.BG)
		if cfg.Glass {
			rimOK = pal.GlassBorderFlat.BlendOver(pal.BG)
		} else if cfg.Hovered {
			rimOK = pal.BorderHighlight.BlendOver(pal.BG)
		}
		if cfg.Tinted || cfg.Color != ColorDefault {
			roleCol := pal.RoleColor(cfg.Color)
			if cfg.Color == ColorDefault {
				roleCol = pal.Primary
			}
			rimOK = MixSRGB(rimOK, roleCol, 0.72)
		}
		if cfg.Focused {
			rimOK = pal.Primary
		}
		rimCol := rimOK.ToStyleColor()
		putRim := func(cx, cy int, ch rune) {
			buf.SetCell(cx, cy, term.Cell{Rune: ch, Width: 1, FG: rimCol, BG: snapshotCellBG(snapshotBG, cx, cy, canvasCol)})
		}
		putRim(x0, y0, '╭')
		putRim(x1, y0, '╮')
		putRim(x0, y1, '╰')
		putRim(x1, y1, '╯')
		for x := x0 + 1; x < x1; x++ {
			putRim(x, y0, '─')
			putRim(x, y1, '─')
		}
		for y := y0 + 1; y < y1; y++ {
			putRim(x0, y, '│')
			putRim(x1, y, '│')
		}
		return
	}

	// 5. Glass surfaces (elevated): clean curved outline ╭─╮│╰─╯ over the backdrop
	//    (no outer box halo, no inner white moat).
	if cfg.Glass {
		paintCurvedTextGlass(buf, rect, body, halo, cfg, ml, pal, bodyOK, snapshotBG)
		return
	}

	// 6. Unified outlined directional surfaces (Raised, Convex, Inset, Pressed, Tinted,
	//    Outlined Color — both multi-row cards/toasts and 3-row buttons/inputs/tabs):
	//    clean curved Bezier outline ╭─╮│╰─╯ over the backdrop with zero blur or BG smudges.
	paintDirectionalBezierSurface(buf, body, cfg, ml, pal, topLit, leftLit, snapshotBG)
}

func paintSolidFilledBlock(buf *term.Buffer, body term.Rect, cfg SurfaceVisual, ml morphLighting, pal *Palette, snapshotBG *bgSnapshot) {
	canvasCol := pal.BG.ToStyleColor()
	x0, y0 := body.X, body.Y
	x1, y1 := body.X+body.W-1, body.Y+body.H-1

	fillOK := ml.bodyOK
	if cfg.Focused {
		if pal.Mode == ModeDark {
			fillOK = fillOK.DeltaL(0.05)
		} else {
			fillOK = fillOK.DeltaL(-0.04)
		}
	}
	fillCol := fillOK.ToStyleColor()

	// Ensure interior rows between y0+1 and y1-1 have solid fillCol background.
	inner := term.Rect{X: x0 + 1, Y: y0 + 1, W: x1 - x0 - 1, H: y1 - y0 - 1}.Intersect(buf.Clip())
	for y := inner.Y; y < inner.Y+inner.H; y++ {
		for x := inner.X; x < inner.X+inner.W; x++ {
			cur := buf.At(x, y)
			buf.SetCell(x, y, term.Cell{Rune: cur.Rune, Width: max(1, cur.Width), FG: cur.FG, BG: fillCol, Attrs: cur.Attrs})
		}
	}

	// 4 crisp 50%..50% corners (▗ ▖ ▝ ▘) on exact canvas BG.
	buf.SetCell(x0, y0, term.Cell{Rune: '▗', Width: 1, FG: fillCol, BG: snapshotCellBG(snapshotBG, x0, y0, canvasCol)})
	buf.SetCell(x1, y0, term.Cell{Rune: '▖', Width: 1, FG: fillCol, BG: snapshotCellBG(snapshotBG, x1, y0, canvasCol)})
	buf.SetCell(x0, y1, term.Cell{Rune: '▝', Width: 1, FG: fillCol, BG: snapshotCellBG(snapshotBG, x0, y1, canvasCol)})
	buf.SetCell(x1, y1, term.Cell{Rune: '▘', Width: 1, FG: fillCol, BG: snapshotCellBG(snapshotBG, x1, y1, canvasCol)})

	// Top (▄) and bottom (▀) half-blocks aligned to exact y = 50% of row y0 and row y1.
	for x := x0 + 1; x < x1; x++ {
		buf.SetCell(x, y0, term.Cell{Rune: '▄', Width: 1, FG: fillCol, BG: snapshotCellBG(snapshotBG, x, y0, canvasCol)})
		buf.SetCell(x, y1, term.Cell{Rune: '▀', Width: 1, FG: fillCol, BG: snapshotCellBG(snapshotBG, x, y1, canvasCol)})
	}

	// Left (▐) and right (▌) half-blocks aligned to exact x = 50% of col x0 and col x1.
	for y := y0 + 1; y < y1; y++ {
		buf.SetCell(x0, y, term.Cell{Rune: '▐', Width: 1, FG: fillCol, BG: snapshotCellBG(snapshotBG, x0, y, canvasCol)})
		buf.SetCell(x1, y, term.Cell{Rune: '▌', Width: 1, FG: fillCol, BG: snapshotCellBG(snapshotBG, x1, y, canvasCol)})
	}
}

func isNestedInsideHorizBar(buf *term.Buffer, body term.Rect) bool {
	y0, y1 := body.Y, body.Y+body.H-1
	x0, x1 := body.X, body.X+body.W-1
	isBarRune := func(r rune) bool {
		return r == '─' || r == '╭' || r == '╮' || r == '╰' || r == '╯'
	}
	return isBarRune(buf.At(x0, y0).Rune) && isBarRune(buf.At(x1, y0).Rune) &&
		isBarRune(buf.At(x0, y1).Rune) && isBarRune(buf.At(x1, y1).Rune)
}

func paintCurvedTextGlass(buf *term.Buffer, rect, body term.Rect, halo int, cfg SurfaceVisual, ml morphLighting, pal *Palette, bodyOK OKLCHColor, snapshotBG *bgSnapshot) {
	canvasCol := pal.BG.ToStyleColor()
	topLit := ml.ly < 0
	leftLit := ml.lx < 0
	x0, y0 := body.X, body.Y
	x1, y1 := body.X+body.W-1, body.Y+body.H-1

	baseBorder := pal.Border.BlendOver(pal.BG)
	litRim := pal.GlassBorder.BlendOver(bodyOK)
	if pal.Mode == ModeLight {
		// Keep lit glass rim subtly brighter than baseBorder yet cleanly legible on light canvas,
		// matching the directional top-left/bottom-right polarity of Raised/Convex cards.
		litRim = MixSRGB(baseBorder, pal.BG, 0.24)
	} else {
		litRim = MixSRGB(litRim, ml.lightPeak, 0.55)
	}
	if cfg.Color != ColorDefault {
		litRim = MixSRGB(litRim, pal.RoleColor(cfg.Color), 0.30)
	}
	if cfg.Focused {
		litRim = pal.Primary
	}

	clearCell := func(cx, cy int) {
		bg := snapshotCellBG(snapshotBG, cx, cy, canvasCol)
		buf.SetCell(cx, cy, term.Cell{Rune: ' ', Width: 1, FG: bg, BG: bg})
	}

	// Unshadowed multi-row Glass: keep unlit edges open (lit curved rim only).
	isCapsule := isCompactCapsule(rect, body, cfg)
	if !cfg.Shadow && !isCapsule {
		litCol := litRim.ToStyleColor()
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				isT, isB, isL, isR := (y == y0), (y == y1), (x == x0), (x == x1)
				if !isT && !isB && !isL && !isR {
					continue
				}
				isLitCell := (isT && topLit) || (isB && !topLit) || (isL && leftLit) || (isR && !leftLit)
				if (isT || isB) && (isL || isR) {
					isLitCell = (isT == topLit) && (isL == leftLit)
				}
				if !isLitCell {
					clearCell(x, y)
					continue
				}
				var ch rune
				switch {
				case isT && isL:
					ch = '╭'
				case isT && isR:
					ch = '╮'
				case isB && isL:
					ch = '╰'
				case isB && isR:
					ch = '╯'
				case isT || isB:
					ch = '─'
				default:
					ch = '│'
				}
				bg := snapshotCellBG(snapshotBG, x, y, canvasCol)
				buf.SetCell(x, y, term.Cell{Rune: ch, Width: 1, FG: litCol, BG: bg})
			}
		}
		return
	}

	// Shadowed Glass card (Glass +2) & 3-row Glass button:
	// Crisp curved outline over the backdrop (no outer white box halo, no smudges).
	shdA := clamp01((0.35 + 0.30*ml.elevNorm) * pal.GlassShadowDark.A)
	shdRim := pal.GlassShadowDark.WithAlpha(shdA).BlendOver(pal.BG)
	if pal.Mode == ModeLight {
		shdRim = MixSRGB(baseBorder, ml.darkPeak, 0.38)
	} else {
		shdRim = MixSRGB(shdRim, baseBorder, 0.45)
	}
	midRim := MixSRGB(litRim, shdRim, 0.5)
	paintShadedOutline(buf, body, newSRGBMix(midRim, litRim), newSRGBMix(midRim, shdRim), 0.20, 0.80, topLit, leftLit, snapshotBG, canvasCol)
}

// paintShadedOutline paints the curved outline ╭─╮│╰─╯ of body, shaded from the mid color
// (toNear.a, toFar.a) toward the near color (toNear.b) along the two edges facing the light
// and toward the far color (toFar.b) along the other two. At nearness w to the light (1 at
// the end of an edge toward it, 0 at the other end) a lit edge mixes lo+span*w of the near
// color and an unlit one lo+span*(1-w) of the far color. The corner facing the light takes
// the near color, the opposite one the far color, the other two the mid color. Each cell
// keeps the background behind the surface (snapshotBG, or canvasCol where it has none).
//
// Every cell is shaded on its own, so only cells inside the clip are shaded.
func paintShadedOutline(buf *term.Buffer, body term.Rect, toNear, toFar srgbMix, lo, span float64, topLit, leftLit bool, snapshotBG *bgSnapshot, canvasCol style.Color) {
	x0, y0 := body.X, body.Y
	x1, y1 := body.X+body.W-1, body.Y+body.H-1
	spanX := float64(max(1, x1-x0))
	spanY := float64(max(1, y1-y0))
	clip := buf.Clip()
	inRow := func(y int) bool { return y >= clip.Y && y < clip.Y+clip.H }
	inCol := func(x int) bool { return x >= clip.X && x < clip.X+clip.W }
	put := func(x, y int, ch rune, fg OKLCHColor) {
		buf.SetCell(x, y, term.Cell{Rune: ch, Width: 1, FG: fg.ToStyleColor(), BG: snapshotCellBG(snapshotBG, x, y, canvasCol)})
	}
	edge := func(lit bool, w float64) OKLCHColor {
		if lit {
			return toNear.at(lo + span*w)
		}
		return toFar.at(lo + span*(1.0-w))
	}

	if topIn, botIn := inRow(y0), inRow(y1); topIn || botIn {
		for x := max(x0+1, clip.X); x < min(x1, clip.X+clip.W); x++ {
			u := float64(x-x0) / spanX
			nearX := 1.0 - u
			if !leftLit {
				nearX = u
			}
			if topIn {
				put(x, y0, '─', edge(topLit, nearX))
			}
			if botIn {
				put(x, y1, '─', edge(!topLit, nearX))
			}
		}
	}

	if leftIn, rightIn := inCol(x0), inCol(x1); leftIn || rightIn {
		for y := max(y0+1, clip.Y); y < min(y1, clip.Y+clip.H); y++ {
			v := float64(y-y0) / spanY
			nearY := 1.0 - v
			if !topLit {
				nearY = v
			}
			if leftIn {
				put(x0, y, '│', edge(leftLit, nearY))
			}
			if rightIn {
				put(x1, y, '│', edge(!leftLit, nearY))
			}
		}
	}

	type corner struct {
		cx, cy int
		isT    bool
		isL    bool
		ch     rune
	}
	for _, c := range [4]corner{
		{x0, y0, true, true, '╭'},
		{x1, y0, true, false, '╮'},
		{x0, y1, false, true, '╰'},
		{x1, y1, false, false, '╯'},
	} {
		if !clip.Contains(c.cx, c.cy) {
			continue
		}
		fg := toNear.a
		if c.isT == topLit && c.isL == leftLit {
			fg = toNear.b
		} else if c.isT != topLit && c.isL != leftLit {
			fg = toFar.b
		}
		put(c.cx, c.cy, c.ch, fg)
	}
}

func paintDirectionalBezierSurface(buf *term.Buffer, body term.Rect, cfg SurfaceVisual, ml morphLighting, pal *Palette, topLit, leftLit bool, snapshotBG *bgSnapshot) {
	canvasCol := pal.BG.ToStyleColor()
	isCarved := cfg.Elevation < 0
	baseBorder := pal.Border.BlendOver(pal.BG)

	// Ground both lit and shaded rims on legible OKLCH border tones (never vanishing into
	// white canvas in Light mode or pure black in Dark mode) while preserving subtle
	// directional light-vs-shadow polarity across all 4 light sources.
	var litEdge, shdEdge, midEdge OKLCHColor
	if pal.Mode == ModeLight {
		litEdge = MixSRGB(baseBorder, pal.BG, 0.22-0.06*ml.elevNorm)
		shdEdge = MixSRGB(baseBorder, ml.darkPeak, 0.42+0.20*ml.elevNorm)
		if isCarved {
			litEdge = MixSRGB(baseBorder, pal.BG, 0.30)
			shdEdge = MixSRGB(baseBorder, ml.darkPeak, 0.54+0.16*ml.elevNorm)
		}
	} else {
		litEdge = MixSRGB(baseBorder, ml.lightPeak, 0.44+0.20*ml.elevNorm)
		shdEdge = MixSRGB(baseBorder, ml.darkPeak, 0.38+0.18*ml.elevNorm)
		if isCarved {
			litEdge = MixSRGB(baseBorder, ml.lightPeak, 0.50+0.16*ml.elevNorm)
			shdEdge = MixSRGB(baseBorder, ml.darkPeak, 0.50+0.16*ml.elevNorm)
		}
	}
	midEdge = MixSRGB(litEdge, shdEdge, 0.5)

	if cfg.Tinted || cfg.Color != ColorDefault {
		roleCol := pal.RoleColor(cfg.Color)
		if cfg.Color == ColorDefault {
			roleCol = pal.Primary
		}
		litEdge = MixSRGB(litEdge, roleCol, 0.72)
		shdEdge = MixSRGB(shdEdge, roleCol, 0.80)
		midEdge = MixSRGB(litEdge, shdEdge, 0.5)
	}

	if cfg.Focused {
		litEdge = MixSRGB(litEdge, pal.Primary, 0.75)
		shdEdge = MixSRGB(shdEdge, pal.Primary, 0.75)
		midEdge = MixSRGB(midEdge, pal.Primary, 0.75)
	}

	// For Inset/Pressed, near-light edges catch darker rim and far edges catch lighter rim.
	nearEdge, farEdge := litEdge, shdEdge
	if isCarved {
		nearEdge, farEdge = shdEdge, litEdge
	}
	paintShadedOutline(buf, body, newSRGBMix(midEdge, nearEdge), newSRGBMix(midEdge, farEdge), 0.25, 0.75, topLit, leftLit, snapshotBG, canvasCol)
}
