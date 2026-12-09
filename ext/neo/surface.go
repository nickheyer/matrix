package neo

import (
	"math"
	"sync/atomic"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// SurfaceVisual captures all visual parameters needed by [PaintSurface] to draw
// a morphonic relief frame and surface fill into a terminal [term.Buffer].
type SurfaceVisual struct {
	Elevation int
	Pressed   bool
	Convex    bool
	Glass     bool
	Filled    bool
	// Opaque gives the surface the reference's "filled" panel look (NeoButton / NeoDialog /
	// NeoTooltip / NeoNotification `filled`): an opaque page-colored fill with the highlight
	// hairline on the two lit edges. Filled keeps the NeoPill meaning (text-colored fill).
	Opaque     bool
	Tinted     bool
	Borderless bool
	Rounded    Radius
	Color      ColorRole
	Skeleton   bool
	Shadow     bool
	Hovered    bool
	Focused    bool
	Active     bool
	RenderMode RenderMode
	CustomBG   *OKLCHColor
	CustomFG   *OKLCHColor
	// PulsePhase is the fraction [0, 1) of the 3s skeleton pulse cycle (styles/mixin.scss
	// skeleton: opacity 1 -> 0.5 -> 1 over the first 80%, then held).
	PulsePhase float64
	// Wave is the phase (0, 1] of the 6s reference pulse / coalesce shadow wave
	// (styles/mixin.scss pulse, coalesce); 0 disables it. It is the linear time fraction of
	// one cycle: the renderer applies the keyframe easing and draws both waves (the second
	// one half a cycle later), confined to the cells the surface owns.
	Wave float64
	// WaveCoalesce selects the coalesce wave (contracts inward, ease-out) instead of the
	// pulse wave (expands outward, linear).
	WaveCoalesce bool

	// waveElev is the resting elevation whose shadow the wave carries (0 = Elevation).
	waveElev int

	// tweenFrom and tweenT describe a running state transition: the surface is tweenT (0, 1)
	// of the way from *tweenFrom to this visual. Nil when settled.
	tweenFrom *SurfaceVisual
	tweenT    float64
}

// State transition timing (NeoButton.svelte:327-334, 407-414, NeoCard.svelte:304-310):
// box-shadow 0.3s ease-out, 0.15s while pressed. Transitions advance in 50ms steps (20 fps)
// so every intermediate frame is one of a few cacheable rasters, and stop when they settle.
const (
	surfaceTweenInterval  = 50 * time.Millisecond
	surfaceTweenSteps     = 6
	surfaceTweenStepsFast = 3
)

// surfaceTween is the per-instance transition state of a [Surface].
type surfaceTween struct {
	init        bool
	from, to    SurfaceVisual
	step, steps int // settled when step == steps
	lastTick    int
}

// surfaceTweenEase is the reference shadow timing function, ease-out.
func surfaceTweenEase(t float64) float64 { return cubicBezierEase(t, 0, 0, 0.58, 1) }

// surfaceSameState reports whether a and b are in the same interaction state.
func surfaceSameState(a, b SurfaceVisual) bool {
	return a.Elevation == b.Elevation && a.Pressed == b.Pressed &&
		a.Hovered == b.Hovered && a.Focused == b.Focused && a.Active == b.Active
}

// surfaceTweenable reports whether a and b are the same surface in (possibly) different
// interaction states; anything else (a restyled or re-themed surface) changes at once.
func surfaceTweenable(a, b SurfaceVisual) bool {
	eqCol := func(x, y *OKLCHColor) bool {
		if x == nil || y == nil {
			return x == y
		}
		return *x == *y
	}
	return a.Convex == b.Convex && a.Glass == b.Glass && a.Filled == b.Filled && a.Opaque == b.Opaque &&
		a.Tinted == b.Tinted && a.Borderless == b.Borderless && a.Rounded == b.Rounded && a.Color == b.Color &&
		a.Skeleton == b.Skeleton && a.Shadow == b.Shadow && a.RenderMode == b.RenderMode &&
		eqCol(a.CustomBG, b.CustomBG) && eqCol(a.CustomFG, b.CustomFG)
}

// advance moves the transition one render forward and returns target annotated with the
// state it is still leaving, if any. tick counts elapsed transition intervals; pixels
// reports whether the surface is drawn with pixel strips (the text fallback has no
// in-between states to show, so it switches at once).
func (st *surfaceTween) advance(target SurfaceVisual, tick int, pixels bool) SurfaceVisual {
	if !st.init || !pixels || target.Skeleton || !surfaceTweenable(st.to, target) {
		*st = surfaceTween{init: true, to: target, lastTick: tick}
		return target
	}
	if tick != st.lastTick {
		st.step = min(st.steps, st.step+max(0, tick-st.lastTick))
		st.lastTick = tick
	}
	if !surfaceSameState(st.to, target) {
		steps := surfaceTweenSteps
		if target.Active {
			steps = surfaceTweenStepsFast
		}
		running := st.step < st.steps
		switch {
		case running && surfaceSameState(st.from, target):
			// Reversed mid-flight: head back from the mirrored position.
			st.from, st.step = st.to, st.steps-st.step
		case running && st.step*2 < st.steps:
			// Retargeted early: the origin is still the nearer endpoint.
			st.step, st.steps = 1, steps
		default:
			st.from, st.step, st.steps = st.to, 1, steps
		}
	}
	st.to = target
	if st.step >= st.steps {
		return target
	}
	from := st.from
	from.tweenFrom, from.tweenT = nil, 0
	target.tweenFrom = &from
	target.tweenT = float64(st.step) / float64(st.steps)
	return target
}

// surfaceHasRelief reports whether the surface shows an elevation now or in the state it
// is transitioning from.
func surfaceHasRelief(cfg SurfaceVisual) bool {
	return cfg.Elevation != 0 || (cfg.tweenFrom != nil && cfg.tweenFrom.Elevation != 0)
}

// surfaceHasRecess is surfaceHasRelief for negative elevations.
func surfaceHasRecess(cfg SurfaceVisual) bool {
	return cfg.Elevation < 0 || (cfg.tweenFrom != nil && cfg.tweenFrom.Elevation < 0)
}

// SurfaceProps configures a morphonic [Surface] layout wrapper with directional lighting.
type SurfaceProps struct {
	Elevation  int
	Hover      int
	Active     int
	Pressed    bool
	Convex     bool
	Glass      bool
	Filled     bool
	Opaque     bool
	Tinted     bool
	Borderless bool
	Rounded    Radius
	Color      ColorRole
	Skeleton   bool
	Shadow     bool

	Width          style.Dimension
	Height         style.Dimension
	MinWidth       int
	MaxWidth       int
	MinHeight      int
	MaxHeight      int
	Padding        style.Edges
	Margin         style.Edges
	Gap            int
	RowGap         int
	ColGap         int
	FlexDirection  style.FlexDirection
	FlexWrap       style.FlexWrap
	JustifyContent style.JustifyContent
	AlignItems     style.AlignItems
	AlignSelf      style.AlignItems
	HasAlignSelf   bool
	FlexGrow       float64
	NoShrink       bool
	Overflow       style.Overflow
	Position       style.Position
	Top            *int
	Right          *int
	Bottom         *int
	Left           *int
	ZIndex         int

	Style         style.Style
	Handlers      matrix.EventHandlers
	Cursor        matrix.CursorRequest
	ScrollX       int
	ScrollY       int
	FocusID       string
	Focusable     bool
	FocusTabIndex int
	FocusTrap     bool
	TestID        string
	OnLayout      func(term.Rect)

	Hovered  bool
	Focused  bool
	IsActive bool

	Palette    *Palette
	Source     *LightSource
	RenderMode *RenderMode
	CustomBG   *OKLCHColor
	CustomFG   *OKLCHColor
	PulsePhase float64
	// Wave and WaveCoalesce drive the reference pulse / coalesce shadow wave; see [SurfaceVisual].
	Wave         float64
	WaveCoalesce bool
}

type surfaceComponentProps struct {
	props    SurfaceProps
	children []matrix.Node
}

// Surface renders children inside a directional morphonic relief container backed by
// an absolute background [matrix.Canvas] and automatically padded content box.
func Surface(props SurfaceProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(surfaceComponent, surfaceComponentProps{
		props:    props,
		children: children,
	})
}

func surfaceComponent(c *matrix.Ctx, sp surfaceComponentProps) matrix.Node {
	th := UseTheme(c)
	p := sp.props
	pal := th.Palette
	if p.Palette != nil {
		pal = *p.Palette
	}
	src := th.Source
	if p.Source != nil {
		src = *p.Source
	}
	rm := th.RenderMode
	if p.RenderMode != nil {
		rm = *p.RenderMode
	}

	// :focus-visible takes the hover shadow in the reference (NeoButton.svelte:388-391).
	effElev := ResolveElevation(p.Elevation, p.Hover, p.Active, p.Hovered || p.Focused, p.IsActive)
	vis := SurfaceVisual{
		Elevation:    effElev,
		Pressed:      p.Pressed,
		Convex:       p.Convex,
		Glass:        p.Glass,
		Filled:       p.Filled,
		Opaque:       p.Opaque,
		Tinted:       p.Tinted,
		Borderless:   p.Borderless,
		Rounded:      p.Rounded,
		Color:        p.Color,
		Skeleton:     p.Skeleton,
		Shadow:       p.Shadow,
		Hovered:      p.Hovered,
		Focused:      p.Focused,
		Active:       p.IsActive,
		RenderMode:   rm,
		CustomBG:     p.CustomBG,
		CustomFG:     p.CustomFG,
		PulsePhase:   p.PulsePhase,
		Wave:         p.Wave,
		WaveCoalesce: p.WaveCoalesce,
		waveElev:     CoerceElevation(p.Elevation, MinElevation, MaxElevation),
	}

	// State transitions: tick counts elapsed 50ms intervals while one is running.
	tick, setTick := matrix.UseState(c, 0)
	tween := matrix.UseRef(c, surfaceTween{})
	pixelDrawn := matrix.UseRef(c, &atomic.Bool{})
	layoutVis := vis
	vis = tween.Current.advance(vis, tick, pixelDrawn.Current.Load())
	tweenInterval := time.Duration(0)
	if tween.Current.step < tween.Current.steps {
		tweenInterval = surfaceTweenInterval
	}
	matrix.UseInterval(c, tweenInterval, func() { setTick(tick + 1) })

	onMeasure, measuredRect := matrix.UseMeasure(c)
	onLayout := func(r term.Rect) {
		onMeasure(r)
		if p.OnLayout != nil {
			p.OnLayout(r)
		}
	}

	framePad := computeSurfaceFramePadding(p, layoutVis, measuredRect)
	boxStyle := mergeSurfaceBoxStyle(p, framePad, vis, &pal)

	bgCanvas := matrix.Canvas(
		func(buf *term.Buffer, rect term.Rect) {
			_, native := isNativePixelProto(vis.RenderMode, buf.Caps)
			pixelDrawn.Current.Store(native)
			PaintSurface(buf, rect, vis, pal, src)
		},
		matrix.HostProps{
			Style: style.Style{
				Position:      style.PositionAbsolute,
				Left:          style.IntPtr(0),
				Top:           style.IntPtr(0),
				Width:         style.Pct(100),
				Height:        style.Pct(100),
				PointerEvents: style.PointerNone,
			},
			CanvasOcclude: func(buf *term.Buffer, rect term.Rect) term.Rect {
				return SurfaceOcclusionRect(buf, rect, vis)
			},
		},
	)

	allChildren := make([]matrix.Node, 0, len(sp.children)+1)
	allChildren = append(allChildren, bgCanvas)
	allChildren = append(allChildren, sp.children...)

	return matrix.Box(
		matrix.HostProps{
			Style:         boxStyle,
			Handlers:      p.Handlers,
			Cursor:        p.Cursor,
			ScrollX:       p.ScrollX,
			ScrollY:       p.ScrollY,
			FocusID:       p.FocusID,
			Focusable:     p.Focusable,
			FocusTabIndex: p.FocusTabIndex,
			FocusTrap:     p.FocusTrap,
			TestID:        p.TestID,
			OnLayout:      onLayout,
		},
		allChildren...,
	)
}

func computeSurfaceFramePadding(p SurfaceProps, vis SurfaceVisual, measured term.Rect) style.Edges {
	effW := p.Width
	if effW.IsAuto() {
		effW = p.Style.Width
	}
	effH := p.Height
	if effH.IsAuto() {
		effH = p.Style.Height
	}
	effMaxW := p.MaxWidth
	if effMaxW <= 0 {
		effMaxW = p.Style.MaxWidth
	}
	effMaxH := p.MaxHeight
	if effMaxH <= 0 {
		effMaxH = p.Style.MaxHeight
	}

	halo := 0
	minDim := 5
	if vis.Borderless {
		minDim = 3
	}
	fitsDeclared := !dimSmallerThan(effH, minDim) && !dimSmallerThan(effW, minDim) &&
		(effMaxW <= 0 || effMaxW >= minDim) && (effMaxH <= 0 || effMaxH >= minDim)
	fitsMeasured := measured.Empty() || (measured.W >= minDim && measured.H >= minDim)
	if p.Shadow && fitsDeclared && fitsMeasured {
		halo = 1
	}

	borderTop, borderBottom, borderLeft, borderRight := 0, 0, 0, 0
	if vis.Borderless && (p.Elevation != 0 || p.Hover != 0 || p.Active != 0) {
		// Borderless only hides the 1px border line (NeoCard.svelte:335); the relief still needs
		// its ring of cells. An explicit 1-2 row chip stays inline, and a side that already has
		// padding hosts the ring in that padding so existing widths do not change.
		if h, ok := resolvedCells(effH); !ok || h >= 3 {
			if p.Padding.Top == 0 {
				borderTop = 1
			}
			if p.Padding.Bottom == 0 {
				borderBottom = 1
			}
			if p.Padding.Left == 0 {
				borderLeft = 1
			}
			if p.Padding.Right == 0 {
				borderRight = 1
			}
		}
	}
	if !vis.Borderless {
		if h, ok := resolvedCells(effH); ok {
			switch {
			case h <= 1:
				// 1-row inline surfaces keep horizontal caps only.
				if w, okW := resolvedCells(effW); !okW || w >= 4 {
					borderLeft, borderRight = 1, 1
				}
			case h == 2:
				borderTop, borderBottom = 1, 1
				borderLeft, borderRight = 1, 1
			default:
				borderTop, borderBottom, borderLeft, borderRight = 1, 1, 1, 1
			}
		} else {
			borderTop, borderBottom, borderLeft, borderRight = 1, 1, 1, 1
		}
	}

	return style.Edges{
		Top:    halo + borderTop + p.Padding.Top,
		Right:  halo + borderRight + p.Padding.Right,
		Bottom: halo + borderBottom + p.Padding.Bottom,
		Left:   halo + borderLeft + p.Padding.Left,
	}
}

func dimSmallerThan(d style.Dimension, minCells int) bool {
	if d.Unit == style.UnitCells && int(d.Value) < minCells {
		return true
	}
	return false
}

func resolvedCells(d style.Dimension) (int, bool) {
	if d.Unit == style.UnitCells {
		return int(d.Value), true
	}
	return 0, false
}

func mergeSurfaceBoxStyle(p SurfaceProps, framePad style.Edges, vis SurfaceVisual, pal *Palette) style.Style {
	st := p.Style
	if !p.Width.IsAuto() {
		st.Width = p.Width
	}
	if !p.Height.IsAuto() {
		st.Height = p.Height
	}
	if p.MinWidth > 0 {
		st.MinWidth = p.MinWidth
	}
	if p.MaxWidth > 0 {
		st.MaxWidth = p.MaxWidth
	}
	if p.MinHeight > 0 {
		st.MinHeight = p.MinHeight
	}
	if p.MaxHeight > 0 {
		st.MaxHeight = p.MaxHeight
	}
	st.Padding = framePad
	if p.Margin != (style.Edges{}) {
		st.Margin = p.Margin
	}
	if p.Gap != 0 {
		st.Gap = p.Gap
	}
	if p.RowGap != 0 {
		st.RowGap = p.RowGap
	}
	if p.ColGap != 0 {
		st.ColGap = p.ColGap
	}
	if p.FlexDirection != 0 {
		st.FlexDirection = p.FlexDirection
	}
	if p.FlexWrap != 0 {
		st.FlexWrap = p.FlexWrap
	}
	if p.JustifyContent != 0 {
		st.JustifyContent = p.JustifyContent
	}
	if p.AlignItems != 0 {
		st.AlignItems = p.AlignItems
	}
	if p.HasAlignSelf {
		st.AlignSelf = p.AlignSelf
		st.HasAlignSelf = true
	}
	if p.FlexGrow != 0 {
		st.FlexGrow = p.FlexGrow
	}
	if p.NoShrink {
		st.NoShrink = true
	}
	if p.Overflow != 0 {
		st.Overflow = p.Overflow
	}
	if p.Position != 0 {
		st.Position = p.Position
	}
	if p.Top != nil {
		st.Top = p.Top
	}
	if p.Right != nil {
		st.Right = p.Right
	}
	if p.Bottom != nil {
		st.Bottom = p.Bottom
	}
	if p.Left != nil {
		st.Left = p.Left
	}
	if p.ZIndex != 0 {
		st.ZIndex = p.ZIndex
	}
	if !st.FG.IsSet() {
		st.FG = surfaceTextColor(vis, pal)
	}
	// Do not let standard Matrix borders overwrite morphonic Canvas frame.
	st.Border = style.BorderNone
	return st
}

// SurfaceInteriorBG returns the resolved OKLCH interior background color for vis and pal.
// Glass returns a translucent veil (the text color at 1-5% alpha) to be composited over
// whatever lies behind the surface.
func SurfaceInteriorBG(vis SurfaceVisual, pal Palette) OKLCHColor {
	return surfaceInteriorBG(vis, &pal)
}

func surfaceInteriorBG(vis SurfaceVisual, pal *Palette) OKLCHColor {
	if vis.CustomBG != nil {
		return *vis.CustomBG
	}
	if vis.Skeleton {
		sk := pal.Skeleton
		if vis.Glass {
			sk = pal.GlassSkeleton
		}
		sk = sk.WithAlpha(sk.A * skeletonPulseOpacity(vis.PulsePhase))
		return sk.BlendOver(pal.BG)
	}

	roleCol := pal.RoleColor(vis.Color)
	if vis.Filled {
		bg := pal.FG
		if vis.Color != ColorDefault {
			bg = roleCol
		}
		if vis.Hovered {
			if pal.Mode == ModeDark {
				bg = bg.DeltaL(-0.04)
			} else {
				bg = bg.DeltaL(0.04)
			}
		}
		if vis.Active || vis.Pressed {
			bg = bg.DeltaL(-0.06)
		}
		return bg
	}

	// currentcolor: tints follow the surface's own (role) text color.
	tint := pal.FG
	if vis.Color != ColorDefault {
		tint = roleCol
	}
	// The hover fill only applies to inset / hover-inset surfaces (NeoButton.svelte:422-435);
	// raised surfaces keep the page material under the pointer.
	recessedHover := (vis.Hovered || vis.Active) && vis.Elevation < 0

	if vis.Glass {
		// color-mix(in srgb, transparent, currentcolor 1%) (hover 2%; tinted 5%, hover 4%).
		a := pal.GlassBG.A
		switch {
		case vis.Tinted && recessedHover:
			a = pal.GlassBGTintedHover.A
		case vis.Tinted:
			a = pal.GlassBGTinted.A
		case recessedHover:
			a = pal.GlassBGHover.A
		}
		return tint.WithAlpha(a)
	}

	// Raised, Inset, Pressed, Convex and Opaque surfaces share the page material so the
	// directional shadows alone imply their edges.
	bg := pal.BG
	if recessedHover {
		bg = pal.BGHover
	}
	if vis.Tinted {
		// --neo-background-color-tinted: color-mix(in srgb, bg, currentcolor 2%) (hover 3%).
		amt := 0.02
		if recessedHover {
			amt = 0.03
		}
		bg = MixSRGB(pal.BG, tint, amt)
	}
	return bg
}

// skeletonPulseOpacity maps the fraction of the 3s skeleton cycle to the reference opacity:
// keyframes 0% = 1, 40% = 0.5, 80% = 1, 100% = 1 (--neo-skeleton-step: -0.5), each segment
// eased with --neo-transition-skeleton = cubic-bezier(0.4, 0, 0.6, 1).
func skeletonPulseOpacity(phase float64) float64 {
	p := phase - math.Floor(phase)
	const step = 0.5
	switch {
	case p <= 0 || p >= 0.8:
		return 1
	case p < 0.4:
		return 1 - step*cubicBezierEase(p/0.4, 0.4, 0, 0.6, 1)
	default:
		return 1 - step + step*cubicBezierEase((p-0.4)/0.4, 0.4, 0, 0.6, 1)
	}
}

// cubicBezierEase evaluates the CSS cubic-bezier(x1, y1, x2, y2) timing function at t.
func cubicBezierEase(t, x1, y1, x2, y2 float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	lo, hi := 0.0, 1.0
	for range 24 {
		m := 0.5 * (lo + hi)
		x := 3*(1-m)*(1-m)*m*x1 + 3*(1-m)*m*m*x2 + m*m*m
		if x < t {
			lo = m
		} else {
			hi = m
		}
	}
	m := 0.5 * (lo + hi)
	return 3*(1-m)*(1-m)*m*y1 + 3*(1-m)*m*m*y2 + m*m*m
}

// surfaceWellTone is the flat recessed tone of a 1-row inset chip, which has no rows for
// carved shadows: the page color mixed toward the shadow color (elevation -2 equals BGInset).
func surfaceWellTone(elev int, pal *Palette) OKLCHColor {
	per := 0.14
	if pal.Mode == ModeDark {
		per = 0.21
	}
	return MixSRGB(pal.BG, pal.ShadowDark, min(0.70, per*float64(absInt(elev))))
}

// surfaceIsPlain reports whether the surface has no fill of its own (page material only).
func surfaceIsPlain(vis SurfaceVisual) bool {
	return !vis.Filled && !vis.Tinted && !vis.Glass && !vis.Skeleton && !vis.Opaque && vis.CustomBG == nil
}

// SurfaceTextColor returns the high-contrast foreground [style.Color] appropriate for vis and pal.
func SurfaceTextColor(vis SurfaceVisual, pal Palette) style.Color {
	return surfaceTextColor(vis, &pal)
}

func surfaceTextColor(vis SurfaceVisual, pal *Palette) style.Color {
	if vis.CustomFG != nil {
		return vis.CustomFG.ToStyleColor()
	}
	if vis.Skeleton {
		// The reference hides skeleton children (color: var(--neo-skeleton-color)): text takes
		// the slab color.
		return surfaceInteriorBG(vis, pal).ToStyleColor()
	}
	if vis.Filled {
		bg := surfaceInteriorBG(vis, pal)
		if bg.L < 0.62 {
			return WhiteSoft.ToStyleColor()
		}
		return Grey.ToStyleColor()
	}
	// Pressed content takes --neo-text-color-active: color-mix(in srgb, currentcolor, white 10%)
	// (dark theme: black 10%), ahead of the hover color (NeoButton.svelte:416-418).
	activeMix := func(c OKLCHColor) OKLCHColor {
		if pal.Mode == ModeDark {
			return MixSRGB(c, Black, 0.10)
		}
		return MixSRGB(c, White, 0.10)
	}
	if vis.Color != ColorDefault {
		col := pal.RoleColor(vis.Color)
		if vis.Active {
			return activeMix(col).ToStyleColor()
		}
		if vis.Hovered {
			// --neo-text-color-hover: oklch(from currentcolor calc(l + 0.075) c h) (dark: - 0.075).
			if pal.Mode == ModeDark {
				col = col.DeltaL(-0.075)
			} else {
				col = col.DeltaL(0.075)
			}
		}
		return col.ToStyleColor()
	}
	if vis.Active {
		return pal.FGActive.ToStyleColor()
	}
	if vis.Hovered {
		return pal.FGHover.ToStyleColor()
	}
	return pal.FG.ToStyleColor()
}

// PaintSurface paints a morphonic directional-lit surface into buf within rect.
func PaintSurface(buf *term.Buffer, rect term.Rect, cfg SurfaceVisual, pal Palette, src LightSource) {
	if buf == nil || rect.Empty() {
		return
	}

	cfg.Elevation = CoerceElevation(cfg.Elevation, MinElevation, MaxElevation)
	body := surfaceBodyRect(rect, cfg)
	if body.Empty() {
		return
	}

	if from := cfg.tweenFrom; from != nil {
		if _, native := isNativePixelProto(cfg.RenderMode, buf.Caps); !native || cfg.tweenT <= 0 || cfg.tweenT >= 1 {
			cfg.tweenFrom, cfg.tweenT = nil, 0
		} else {
			f := *from
			f.Elevation = CoerceElevation(f.Elevation, MinElevation, MaxElevation)
			f.tweenFrom, f.tweenT = nil, 0
			cfg.tweenFrom = &f
		}
	}

	snap := capturePerimeterSnapshot(buf, rect, body, cfg)

	bgOK := surfaceBodyColor(cfg, body, &pal)
	if from := cfg.tweenFrom; from != nil {
		bgFrom := surfaceBodyColor(*from, body, &pal)
		if body.H == 1 && cfg.Borderless && surfaceIsPlain(cfg) {
			// A chip with no fill of its own fades its well in and out over whatever is behind it.
			switch {
			case from.Elevation >= 0 && cfg.Elevation < 0:
				bgFrom = bgOK.WithAlpha(0)
			case from.Elevation < 0 && cfg.Elevation >= 0:
				bgOK = bgFrom.WithAlpha(0)
			}
		}
		bgOK = MixSRGB(bgFrom, bgOK, surfaceTweenEase(cfg.tweenT))
	}
	// 1. Paint interior fill (frosted glass sheen, convex luminance dome, or soft material fill).
	paintSurfaceInterior(buf, rect, body, cfg, bgOK, &pal, src)

	// 2. Paint unified SDF perimeter frame (rounded corners + closed-form Gaussian dual shadows)
	// blitted through Kitty, Sixel, or Curved Directional OKLCH Text.
	paintUnifiedMorphonicPerimeter(buf, rect, body, cfg, bgOK, &pal, src, &snap)
}

func capturePerimeterSnapshot(buf *term.Buffer, rect, body term.Rect, cfg SurfaceVisual) bgSnapshot {
	if !surfaceDrawsPerimeter(body, cfg) {
		return bgSnapshot{}
	}
	proto, useNativePixel := isNativePixelProto(cfg.RenderMode, buf.Caps)
	if useNativePixel {
		if proto == term.GraphicsKitty {
			return bgSnapshot{}
		}
		if _, ok := surfacePixelInterior(rect, body, cfg); !ok {
			return bgSnapshot{}
		}
		if body.H == 1 {
			var snap bgSnapshot
			snap.addInline(body.X, body.Y, buf.At(body.X, body.Y).BG)
			if body.W > 1 {
				snap.addInline(body.X+body.W-1, body.Y, buf.At(body.X+body.W-1, body.Y).BG)
			}
			if cfg.Glass && body.W > 2 {
				snap.addInline(body.X+1, body.Y, buf.At(body.X+1, body.Y).BG)
			}
			return snap
		}
		halo := body.X - rect.X
		return sampleRingSnapshot(buf, rect, halo+1, nil)
	}

	clip := buf.Clip()
	if body.H == 1 {
		if body.W < 2 {
			return bgSnapshot{}
		}
		var snap bgSnapshot
		leftIn := clip.Contains(body.X, body.Y)
		rightIn := clip.Contains(body.X+body.W-1, body.Y)
		if leftIn {
			snap.addInline(body.X, body.Y, buf.At(body.X, body.Y).BG)
		}
		if rightIn {
			snap.addInline(body.X+body.W-1, body.Y, buf.At(body.X+body.W-1, body.Y).BG)
		}
		if cfg.Glass && (leftIn || rightIn) && (body.W > 2 || !rightIn) {
			snap.addInline(body.X+1, body.Y, buf.At(body.X+1, body.Y).BG)
		}
		return snap
	}
	if body.W < 2 || body.H < 2 {
		return bgSnapshot{}
	}
	if isCompactCapsule(rect, body, cfg) && (cfg.Elevation < 0 && !cfg.Pressed) && !cfg.Filled && !cfg.Tinted && !cfg.Glass {
		var snap bgSnapshot
		midY := body.Y + 1
		if clip.Contains(body.X, midY) {
			snap.addInline(body.X, midY, buf.At(body.X, midY).BG)
		}
		if clip.Contains(body.X+body.W-1, midY) {
			snap.addInline(body.X+body.W-1, midY, buf.At(body.X+body.W-1, midY).BG)
		}
		return snap
	}
	if cfg.Filled || cfg.Skeleton {
		return sampleRingSnapshot(buf, body, 1, &clip)
	}
	if cfg.Elevation == 0 {
		return bgSnapshot{}
	}
	if cfg.Glass && !cfg.Shadow && !isCompactCapsule(rect, body, cfg) {
		return sampleRingSnapshot(buf, body, 1, &clip)
	}
	return bgSnapshot{}
}

// surfaceBodyRect is the box a surface draws inside rect: rect itself, or rect minus the one-cell
// shadow halo that Shadow reserves when the surface is large enough to host it.
func surfaceBodyRect(rect term.Rect, cfg SurfaceVisual) term.Rect {
	halo := 0
	minDim := 5
	if cfg.Borderless {
		minDim = 3
	}
	if cfg.Shadow && rect.W >= minDim && rect.H >= minDim {
		halo = 1
	}
	return term.Rect{
		X: rect.X + halo,
		Y: rect.Y + halo,
		W: rect.W - 2*halo,
		H: rect.H - 2*halo,
	}
}

// SurfaceOcclusionRect reports which cells of a surface painted into rect are opaque terminal
// cells, i.e. where native pixel images lying beneath a floating surface have to be cut away
// (terminals composite images above the cell grid). In Kitty pixel mode the shadow halo, rounded
// corners and box edge are straight-alpha strips that blend over whatever is behind them, so
// only the text interior counts; a surface that paints nothing reports an empty Rect. In text
// and Sixel modes every cell the surface touches replaces what was there.
func SurfaceOcclusionRect(buf *term.Buffer, rect term.Rect, cfg SurfaceVisual) term.Rect {
	if buf == nil || rect.Empty() {
		return term.Rect{}
	}
	proto, native := isNativePixelProto(cfg.RenderMode, buf.Caps)
	if !native || proto != term.GraphicsKitty {
		return rect
	}
	cfg.Elevation = CoerceElevation(cfg.Elevation, MinElevation, MaxElevation)
	body := surfaceBodyRect(rect, cfg)
	if body.Empty() {
		return term.Rect{}
	}
	if cfg.Borderless && surfaceIsPlain(cfg) {
		// Mirrors paintSurfaceInterior: these paint no cells at all.
		switch {
		case !surfaceHasRelief(cfg), body.H == 2:
			return term.Rect{}
		case body.H == 1 && !surfaceHasRecess(cfg):
			return term.Rect{}
		}
	}
	inner, _ := surfacePixelInterior(rect, body, cfg)
	return inner
}

// surfaceBodyColor is the fill one surface state paints: its interior color, or for a 1-row
// borderless recessed chip the flat well tone that stands in for carved shadows.
func surfaceBodyColor(cfg SurfaceVisual, body term.Rect, pal *Palette) OKLCHColor {
	if body.H == 1 && cfg.Borderless && cfg.Elevation < 0 && surfaceIsPlain(cfg) {
		return surfaceWellTone(cfg.Elevation, pal)
	}
	return surfaceInteriorBG(cfg, pal)
}

func paintSurfaceInterior(buf *term.Buffer, rect, body term.Rect, cfg SurfaceVisual, bgOK OKLCHColor, pal *Palette, src LightSource) {
	proto, useNativePixel := isNativePixelProto(cfg.RenderMode, buf.Caps)

	// Kitty strips are straight-alpha: the cells they cover keep whatever is behind the
	// surface (so it shows through the shadow, the rounded corners and glass), and only the
	// cells left to text take the fill.
	fill := body
	if useNativePixel && proto == term.GraphicsKitty {
		if inner, ok := surfacePixelInterior(rect, body, cfg); ok {
			fill = inner
		}
	}

	// Borderless only removes the border line, never the relief (NeoCard.svelte:335). A plain
	// borderless surface with nothing to show inherits its parent surface BG untouched.
	if cfg.Borderless && surfaceIsPlain(cfg) {
		switch {
		case !surfaceHasRelief(cfg):
			return
		case body.H == 1:
			if surfaceHasRecess(cfg) {
				// One row has no room for carved shadows: a flat recessed pill stands in.
				buf.FillRect(fill, bgOK.ToStyleColor(), ' ')
			}
			return
		case body.H == 2:
			return
		}
	}
	if fill.Empty() {
		return
	}

	// In RenderText fallback mode, non-filled multi-row/3-row surfaces (Glass, Tinted,
	// Raised, Flat, Inset, Pressed) render as crisp curved outlines on the canvas material
	// with zero floating inner BG rectangles or glass moats. Only Filled, Skeleton, Convex,
	// and 1-row inline pills fill with contrasting interior color.
	if !useNativePixel && body.H > 1 && !cfg.Filled && !cfg.Skeleton && !(cfg.Convex && cfg.Elevation > 0) {
		canvasCol := pal.BG.ToStyleColor()
		if isCompactCapsule(rect, body, cfg) {
			buf.FillRect(term.Rect{X: body.X, Y: body.Y + 1, W: body.W, H: 1}, canvasCol, ' ')
			return
		}
		buf.FillRect(body, canvasCol, ' ')
		return
	}

	if isCompactCapsule(rect, body, cfg) && !(cfg.Convex && cfg.Elevation > 0 && !useNativePixel) {
		// Only the text row of a 3-row capsule is cell-filled; the rows above and below are strips.
		fill = fill.Intersect(term.Rect{X: body.X, Y: body.Y + 1, W: body.W, H: 1})
		if fill.Empty() {
			return
		}
	}

	if cfg.Glass {
		// A flat translucent veil over whatever is behind the pane (the reference has no sheen).
		clipped := fill.Intersect(buf.Clip())
		if clipped.Empty() {
			return
		}
		veil := bgOK.ToStyleColor()
		for y := clipped.Y; y < clipped.Y+clipped.H; y++ {
			for x := clipped.X; x < clipped.X+clipped.W; x++ {
				cur := buf.At(x, y)
				buf.SetCell(x, y, term.Cell{
					Rune:  ' ',
					Width: 1,
					FG:    cur.FG,
					BG:    veil.BlendOver(cur.BG),
				})
			}
		}
		return
	}

	// Text fallback only: a cell-granular luminance ramp stands in for the convex pillow. In
	// pixel mode the pillow is the reference inner bevel, drawn in the perimeter strips and
	// faded out before the text cells: continued into them at cell granularity, the 12-18px
	// reference bevel shows as one-cell-wide stripes behind the first row and column of text.
	if !useNativePixel && cfg.Convex && cfg.Elevation > 0 && !cfg.Skeleton {
		ml := resolveMorphLighting(cfg, bgOK, pal, src)
		strength := float64(cfg.Elevation) / float64(MaxElevation)
		denomX := float64(max(1, rect.W))
		denomY := float64(max(1, rect.H))
		for y := body.Y; y < body.Y+body.H; y++ {
			ny := (float64(y-rect.Y) + 0.5) / denomY
			for x := body.X; x < body.X+body.W; x++ {
				nx := (float64(x-rect.X) + 0.5) / denomX
				var dist float64
				switch src {
				case SourceTopRight:
					dist = 0.5*(1.0-nx) + 0.5*ny
				case SourceBottomRight:
					dist = 0.5*(1.0-nx) + 0.5*(1.0-ny)
				case SourceBottomLeft:
					dist = 0.5*nx + 0.5*(1.0-ny)
				default: // SourceTopLeft
					dist = 0.5*nx + 0.5*ny
				}
				cellOK := bgOK
				if dist < 0.5 {
					cellOK = MixSRGB(bgOK, ml.lightPeak, (0.5-dist)*0.42*strength)
				} else if dist > 0.5 {
					cellOK = MixSRGB(bgOK, ml.darkPeak, (dist-0.5)*0.36*strength)
				}
				buf.SetCell(x, y, term.Cell{
					Rune:  ' ',
					Width: 1,
					FG:    style.Default,
					BG:    cellOK.ToStyleColor(),
				})
			}
		}
		return
	}

	buf.FillRect(fill, bgOK.ToStyleColor(), ' ')
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
