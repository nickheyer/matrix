package neo

import (
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// LoadingMatrixProps configures Neo's signature 3×3 wave-animated [LoadingMatrix].
type LoadingMatrixProps struct {
	Size     int
	Interval time.Duration
	Color    ColorRole
	Label    string
	TestID   string
	// Style applies to the loader's outer column (size, margin, position, alignment within
	// its parent, ...). The column always centres the grid over the label and does not
	// shrink; a zero Gap is the default gap of one row, and an unset AlignSelf is start.
	Style style.Style
}

// LoadingMatrix renders Neo's signature 3×3 block wave loader (derived from
// NeoIconLoadingMatrix.svelte) animated deterministically via [matrix.UseInterval].
func LoadingMatrix(props LoadingMatrixProps) matrix.Node {
	return matrix.FC(loadingMatrixComponent, props)
}

func loadingMatrixComponent(c *matrix.Ctx, p LoadingMatrixProps) matrix.Node {
	th := UseTheme(c)
	pal := th.Palette
	dim := p.Size
	if dim <= 0 {
		dim = 3
	}
	// Reference blocks-wave: a 1.2s cycle, quantized to loadingMatrixPhases 50ms frames.
	interval := p.Interval
	if interval <= 0 {
		interval = 1200 * time.Millisecond / loadingMatrixPhases
	}

	tick, setTick := matrix.UseStateFunc(c, 0)
	matrix.UseInterval(c, interval, func() {
		setTick(func(n int) int { return n + 1 })
	})

	// Reference fill is currentcolor: the role colour when set, else the text colour.
	baseCol := pal.RoleColor(p.Color)

	gridCanvas := matrix.Canvas(
		func(buf *term.Buffer, rect term.Rect) {
			paintMorphLoadingMatrix(buf, rect, dim, tick, baseCol, &pal, th.Source, th.RenderMode)
		},
		matrix.HostProps{
			TestID: testIDWithSuffix(p.TestID, "grid"),
			Style:  style.Style{Width: style.Cells(dim * 2), Height: style.Cells(dim), NoShrink: true},
		},
	)

	var labelNode matrix.Node
	if p.Label != "" {
		labelNode = matrix.Text(p.Label, style.Style{FG: pal.FGSecondary.ToStyleColor(), TextWrap: style.WrapNone, NoShrink: true})
	}
	// The caller's style is the base of the outer column, as a group bar's is: the column's
	// own layout (grid centred over the label, no shrinking) wins, its defaults fill the rest.
	st := p.Style
	if st.Gap == 0 {
		st.Gap = 1
	}
	st.AlignItems = style.AlignCenter
	if !st.HasAlignSelf {
		st.AlignSelf = style.AlignStart
		st.HasAlignSelf = true
	}
	st.NoShrink = true
	return matrix.Col(
		matrix.HostProps{
			TestID: p.TestID,
			Style:  st,
		},
		gridCanvas,
		labelNode,
	)
}

// SkeletonTextProps configures a multi-line [SkeletonText] placeholder.
type SkeletonTextProps struct {
	Loading    *bool
	Paragraphs int
	Lines      int
	Width      int
	Title      bool
	Alt        bool
	Glass      bool
	TestID     string
}

type skeletonTextComponentProps struct {
	props    SkeletonTextProps
	children []matrix.Node
}

// SkeletonText renders shimmering/muted OKLCH placeholder bars while Loading is true,
// and reveals children once loading finishes.
func SkeletonText(props SkeletonTextProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(skeletonTextComponent, skeletonTextComponentProps{
		props:    props,
		children: children,
	})
}

func skeletonTextComponent(c *matrix.Ctx, sp skeletonTextComponentProps) matrix.Node {
	th := UseTheme(c)
	p := sp.props
	loading := p.Loading == nil || *p.Loading
	tick, setTick := matrix.UseStateFunc(c, 0)
	iv := time.Duration(0)
	if loading {
		iv = skeletonCycle / skeletonPhases
	}
	matrix.UseInterval(c, iv, func() { setTick(func(n int) int { return n + 1 }) })
	if !loading {
		return matrix.Fragment(sp.children...)
	}

	paragraphs := p.Paragraphs
	if paragraphs <= 0 {
		paragraphs = 1
	}
	lines := p.Lines
	if lines <= 0 {
		lines = 6 // reference fallback (26 for alt)
		if p.Alt {
			lines = 26
		}
	}
	baseW := p.Width
	if baseW <= 0 {
		baseW = 28
	}
	skColor := th.Palette.Skeleton
	if p.Glass {
		skColor = th.Palette.GlassSkeleton
	}

	// Rows: optional title, then paragraphs separated by the 2rem (two-row) gap.
	var rows []skeletonRow
	if p.Title {
		rows = append(rows, skeletonRow{width: 0.70, title: true, delay: skeletonBaseDelay})
	}
	for pg := 0; pg < paragraphs; pg++ {
		if pg > 0 || p.Title {
			rows = append(rows, skeletonRow{gap: true}, skeletonRow{gap: true})
		}
		for ln := 1; ln <= lines; ln++ {
			w := skeletonLineWidth(ln, lines)
			if p.Alt && lines > 1 {
				w = max(0.4, w*0.8)
			}
			rows = append(rows, skeletonRow{width: w, delay: skeletonLineDelay(ln)})
		}
	}
	phase := tick % skeletonPhases
	return matrix.Canvas(
		func(buf *term.Buffer, rect term.Rect) {
			paintSkeletonLines(buf, rect, rows, phase, skColor, &th.Palette, th.RenderMode)
		},
		matrix.HostProps{
			TestID: p.TestID,
			Style:  style.Style{Width: style.Cells(baseW), Height: style.Cells(len(rows)), NoShrink: true},
		},
	)
}

// Reference skeleton pulse (styles/mixin.scss skeleton + animation.scss): opacity 1 -> 0.5 at
// 40% -> 1 at 80%, 3s per cycle, cubic-bezier(0.4, 0, 0.6, 1), first run after a 1s delay;
// even lines start after 0.5s and every fourth after 1.15s. Quantized to 100ms frames.
const (
	skeletonCycle     = 3 * time.Second
	skeletonPhases    = 30
	skeletonBaseDelay = time.Second
)

// useSkeletonPulse drives the reference skeleton pulse for one surface: it returns the fraction
// [0, 1) of the 3s cycle (0 during the initial 1s delay), advancing in skeletonPhases quantized
// steps while active and not ticking at all otherwise.
func useSkeletonPulse(c *matrix.Ctx, active bool) float64 {
	tick, setTick := matrix.UseStateFunc(c, 0)
	iv := time.Duration(0)
	if active {
		iv = skeletonCycle / skeletonPhases
	}
	matrix.UseInterval(c, iv, func() { setTick(func(n int) int { return n + 1 }) })
	if !active {
		return 0
	}
	delayTicks := int(skeletonBaseDelay / (skeletonCycle / skeletonPhases))
	if tick < delayTicks {
		return 0
	}
	return float64((tick-delayTicks)%skeletonPhases) / float64(skeletonPhases)
}

type skeletonRow struct {
	width float64
	delay time.Duration
	title bool
	gap   bool
}

// skeletonLineWidth applies the reference NeoSkeletonText :nth-child width rules to line j
// (1-based) of an n-line paragraph.
func skeletonLineWidth(j, n int) float64 {
	w := 1.0
	if j%2 == 0 {
		w = 0.95
	}
	if j%4 == 0 {
		w = 0.80
	}
	if j%6 == 0 {
		w = 0.70
	}
	if j == n {
		w = 0.60
	}
	if n == 1 {
		return 1
	}
	if j == n-1 && j != 1 {
		w = 0.70
	}
	if j == 1 && n != 2 {
		w = 0.75
	}
	return w
}

func skeletonLineDelay(j int) time.Duration {
	switch {
	case j%4 == 0:
		return 1150 * time.Millisecond
	case j%2 == 0:
		return 500 * time.Millisecond
	default:
		return skeletonBaseDelay
	}
}

// skeletonOpacity evaluates the reference keyframes at tick phase for a line with delay d.
func skeletonOpacity(phase int, d time.Duration) float64 {
	t := time.Duration(phase)*skeletonCycle/skeletonPhases - d%skeletonCycle
	if t < 0 {
		t += skeletonCycle
	}
	x := float64(t) / float64(skeletonCycle)
	ease := func(u float64) float64 { return cubicBezierY(u, 0.4, 0, 0.6, 1) }
	switch {
	case x < 0.4:
		return 1 - 0.5*ease(x/0.4)
	case x < 0.8:
		return 0.5 + 0.5*ease((x-0.4)/0.4)
	default:
		return 1
	}
}

// cubicBezierY evaluates a CSS cubic-bezier(x1, y1, x2, y2) timing function at progress x.
func cubicBezierY(x, x1, y1, x2, y2 float64) float64 {
	// One solver for the whole package: exact at both ends, so a tween that has not started or
	// has finished sits on its endpoint value bit for bit (and keys caches identically).
	return cubicBezierEase(x, x1, y1, x2, y2)
}

// SkeletonContainerProps configures a morphonic [SkeletonContainer] surface wrapper.
type SkeletonContainerProps struct {
	Loading   *bool
	Elevation int
	Glass     bool
	Rounded   Radius
	Width     style.Dimension
	Height    style.Dimension
	TestID    string
}

type skeletonContainerComponentProps struct {
	props    SkeletonContainerProps
	children []matrix.Node
}

// SkeletonContainer wraps children inside a pulsing skeleton [Surface] while Loading is true.
func SkeletonContainer(props SkeletonContainerProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(skeletonContainerComponent, skeletonContainerComponentProps{
		props:    props,
		children: children,
	})
}

func skeletonContainerComponent(c *matrix.Ctx, scp skeletonContainerComponentProps) matrix.Node {
	p := scp.props
	loading := p.Loading == nil || *p.Loading
	// Reference NeoSkeletonContainer is a layout wrapper: while loading it shows the skeleton
	// at the content's size (no surface of its own); afterwards the content as is. A surface
	// is only drawn when the caller asks for one (Elevation or Glass).
	if loading {
		w, rows := 18, 2
		if cw, ok := resolvedCells(p.Width); ok && cw > 0 {
			w = cw
		}
		if ch, ok := resolvedCells(p.Height); ok && ch > 0 {
			rows = ch
		}
		return SkeletonText(SkeletonTextProps{Lines: rows, Width: w, Glass: p.Glass, TestID: p.TestID})
	}
	if p.Elevation == 0 && !p.Glass {
		return matrix.Box(matrix.HostProps{TestID: p.TestID, Style: style.Style{Width: p.Width, Height: p.Height}}, scp.children...)
	}
	return Surface(SurfaceProps{
		Elevation: p.Elevation,
		Glass:     p.Glass,
		Rounded:   p.Rounded,
		Width:     p.Width,
		Height:    p.Height,
		Padding:   style.PadXY(1, 0),
		TestID:    p.TestID,
	}, scp.children...)
}
