package neo

import (
	"fmt"
	"math"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// ProgressStatus describes the lifecycle state of a [Progress] bar.
type ProgressStatus uint8

// ProgressStatus constants enumerate supported progress indicator states.
const (
	ProgressActive ProgressStatus = iota
	ProgressIdle
	ProgressPaused
	ProgressCompleted
	ProgressCancelled
	ProgressError
	ProgressWarning
	ProgressSuccess
	ProgressIndeterminate
)

// ProgressDirection controls fill direction along the track.
type ProgressDirection uint8

// ProgressDirection constants select horizontal or vertical progress fill directions.
const (
	ProgressRight ProgressDirection = iota
	ProgressLeft
	ProgressTop
	ProgressBottom
)

// ProgressMark places an interactive labeled marker along a [ProgressBar].
type ProgressMark struct {
	Value float64
	Label string
	Color ColorRole
}

// ProgressProps configures a morphonic inset [Progress] track and fill indicator.
type ProgressProps struct {
	Value         float64
	Buffer        float64
	Min           float64
	Max           float64
	Low           float64
	High          float64
	Indeterminate bool
	Status        ProgressStatus
	Direction     ProgressDirection
	Color         ColorRole
	// Track shows the track the bars run in (reference NeoProgress track). nil or true draws
	// it; false draws the value and buffer bars alone, on the page, and ignores Elevation.
	Track *bool
	// Elevation sets the track's relief, clamped to the shallow range -3..3: a negative
	// elevation carves the track that deep, a positive one raises it off the page. 0 is the
	// default carved track, -2. In text mode, which has no shadows, the track's tone stands
	// in for its relief: darker the deeper it is carved, lighter the higher it is raised.
	Elevation   int
	ShowPercent bool
	Width       style.Dimension
	Height      style.Dimension
	TestID      string
	Style       style.Style
}

// Progress renders an inset (-2 default) morphonic progress bar supporting fractional
// sub-cell blocks, buffered preload segments, threshold colors, and indeterminate waves.
func Progress(props ProgressProps) matrix.Node {
	return matrix.FC(progressComponent, props)
}

func progressComponent(c *matrix.Ctx, p ProgressProps) matrix.Node {
	th := UseTheme(c)
	pal := th.Palette
	minV := p.Min
	maxV := p.Max
	if maxV <= minV {
		maxV = minV + 100
	}
	span := maxV - minV
	val := clampFloat(p.Value, minV, maxV)
	bufVal := clampFloat(p.Buffer, minV, maxV)
	// A NaN value reads as empty (clampFloat), and so does a NaN bound: a NaN fraction would
	// never settle the tween below nor match a cached raster.
	frac := clampFloat((val-minV)/span, 0, 1)
	bufFrac := clampFloat((bufVal-minV)/span, 0, 1)

	indet := p.Indeterminate || p.Status == ProgressIndeterminate
	tick, setTick := matrix.UseStateFunc(c, 0)
	tickInt := time.Duration(0)
	if indet {
		tickInt = progressIndetCycle / progressIndetPhases
	}
	matrix.UseInterval(c, tickInt, func() { setTick(func(n int) int { return n + 1 }) })
	// Reference NeoProgress: the value and buffer bars glide to a new value (translate 1s ease).
	frac = useProgressTween(c, frac, indet)

	// Reference NeoProgress: the fill is currentcolor (the role colour when set, else the text
	// colour); only the error/success/warning statuses recolour it.
	col := p.Color
	switch p.Status {
	case ProgressError:
		col = ColorError
	case ProgressWarning:
		col = ColorWarning
	case ProgressSuccess:
		col = ColorSuccess
	default:
		if p.High > p.Min && val >= p.High {
			col = ColorSuccess
		} else if p.Low > p.Min && val <= p.Low {
			col = ColorError
		}
	}

	fillOK := pal.RoleColor(col)
	bufOK := MixSRGB(pal.BG, fillOK, 0.15) // color-mix(fill, transparent 85%)

	isVert := p.Direction == ProgressTop || p.Direction == ProgressBottom
	wDim := p.Width
	hDim := p.Height
	if !isVert {
		if wDim.IsAuto() {
			wDim = style.Pct(100)
		}
		if hDim.IsAuto() {
			hDim = style.Cells(1)
		}
	} else {
		if wDim.IsAuto() {
			wDim = style.Cells(2)
		}
		if hDim.IsAuto() {
			hDim = style.Cells(8)
		}
	}

	track := p.Track == nil || *p.Track
	elev := -progressDefaultDepth
	if p.Elevation != 0 {
		elev = CoerceElevation(p.Elevation, MinShallowElevation, MaxShallowElevation)
	}
	barCanvas := matrix.Canvas(
		func(buf *term.Buffer, rect term.Rect) {
			paintMorphProgressTrack(buf, rect, frac, bufFrac, indet, tick, p.Direction, elev, track, fillOK, bufOK, &pal, th.Source, th.RenderMode)
		},
		matrix.HostProps{
			TestID: p.TestID,
			Style:  style.Style{Width: wDim, Height: hDim, FlexGrow: p.Style.FlexGrow, NoShrink: true},
		},
	)

	if !p.ShowPercent {
		return barCanvas
	}
	pctText := fmt.Sprintf("%3.0f%%", frac*100.0)
	if indet {
		pctText = "..."
	}
	return matrix.Row(
		matrix.HostProps{Style: style.Style{Gap: 1, Width: wDim, AlignItems: style.AlignCenter, NoShrink: true}},
		matrix.Box(matrix.HostProps{Style: style.Style{FlexGrow: 1}}, barCanvas),
		matrix.Text(pctText, style.Style{FG: pal.FGSecondary.ToStyleColor(), Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
	)
}

// ProgressBarProps configures a [ProgressBar] with affixes and clickable [ProgressMark] steps.
type ProgressBarProps struct {
	Value         float64
	Buffer        float64
	Min           float64
	Max           float64
	Low           float64
	High          float64
	Indeterminate bool
	Status        ProgressStatus
	Direction     ProgressDirection
	Color         ColorRole
	// Elevation is the relief of the bar's track, as [ProgressProps.Elevation].
	Elevation   int
	ShowPercent bool
	Marks       []ProgressMark
	Before      matrix.Node
	After       matrix.Node
	Width       style.Dimension
	TestID      string
	OnMarkClick func(index int, mark ProgressMark)
}

// ProgressBar renders a [Progress] bar optionally surrounded by Before/After nodes
// and interactive [ProgressMark] labels.
func ProgressBar(props ProgressBarProps) matrix.Node {
	return matrix.FC(progressBarComponent, props)
}

func progressBarComponent(c *matrix.Ctx, p ProgressBarProps) matrix.Node {
	th := UseTheme(c)
	onMarksMeasure, marksRect := matrix.UseMeasure(c)
	minV, maxV := p.Min, p.Max
	if maxV <= minV {
		maxV = minV + 100
	}
	bar := Progress(ProgressProps{
		Value:         p.Value,
		Buffer:        p.Buffer,
		Min:           p.Min,
		Max:           p.Max,
		Low:           p.Low,
		High:          p.High,
		Indeterminate: p.Indeterminate,
		Status:        p.Status,
		Direction:     p.Direction,
		Color:         p.Color,
		Elevation:     p.Elevation,
		ShowPercent:   p.ShowPercent,
		Width:         style.Pct(100),
		TestID:        testIDWithSuffix(p.TestID, "track"),
	})

	var marksRow matrix.Node
	if len(p.Marks) > 0 {
		markNodes := make([]matrix.Node, 0, len(p.Marks))
		for i, m := range p.Marks {
			idx := i
			mk := m
			col := mk.Color
			if col == ColorDefault {
				if p.Value >= mk.Value {
					col = ColorPrimary
				}
			}
			fg := th.Palette.FGSecondary.ToStyleColor()
			attrs := style.AttrNone
			if col != ColorDefault {
				fg = th.Palette.RoleColor(col).ToStyleColor()
				attrs = style.AttrBold
			}
			lbl := mk.Label
			if lbl == "" {
				lbl = fmt.Sprintf("%g", mk.Value)
			}
			// Reference NeoProgressBar marks sit at their value along the bar, centred
			// (translate -50%), kept inside the bar's ends.
			text := "◆ " + lbl
			tw := term.StringWidth(text)
			x := 0
			if marksRect.W > 0 {
				pos := clamp01((mk.Value - minV) / (maxV - minV))
				x = int(math.Round(pos*float64(marksRect.W-1))) - tw/2
				x = max(0, min(marksRect.W-tw, x))
			}
			markNodes = append(markNodes, matrix.TextProps(text, matrix.HostProps{
				TestID: testIDWithSuffix(p.TestID, fmt.Sprintf("mark-%d", idx)),
				Style:  style.Style{FG: fg, Attrs: attrs, TextWrap: style.WrapNone, NoShrink: true, Position: style.PositionAbsolute, Left: style.IntPtr(x), Top: style.IntPtr(0)},
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if p.OnMarkClick != nil {
							p.OnMarkClick(idx, mk)
						}
					},
				},
			}).WithKey(fmt.Sprintf("mark-%d", idx)))
		}
		marksRow = matrix.Box(
			matrix.HostProps{
				OnLayout: onMarksMeasure,
				Style: style.Style{
					Width:    style.Pct(100),
					Height:   style.Cells(1),
					NoShrink: true,
				},
			},
			markNodes...,
		)
	}

	wDim := p.Width
	if wDim.IsAuto() {
		wDim = style.Pct(100)
	}
	return matrix.Col(
		matrix.HostProps{
			TestID: p.TestID,
			Style:  style.Style{Width: wDim, Gap: 0, NoShrink: true},
		},
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1, Width: style.Pct(100), AlignItems: style.AlignCenter, NoShrink: true}},
			p.Before,
			matrix.Box(matrix.HostProps{Style: style.Style{FlexGrow: 1}}, bar),
			p.After,
		),
		marksRow,
	)
}

// progressIndetCycle is the reference indeterminate animation duration (3s, linear).
const progressIndetCycle = 3 * time.Second

// useProgressTween eases the displayed fraction toward target over the reference 1s "ease"
// transition, stepping at 30 fps only while it moves. Indeterminate bars do not tween: the
// tween holds where it was and its timer is off, but its hooks run all the same, so a bar can
// switch between indeterminate and determinate without changing its hook sequence.
func useProgressTween(c *matrix.Ctx, target float64, indet bool) float64 {
	type tween struct {
		from, to float64
		k        int
	}
	steps := motionSteps(time.Second)
	st, setSt := matrix.UseStateFunc(c, tween{from: target, to: target, k: steps})
	cur := st.from + (st.to-st.from)*cssEase(float64(st.k)/float64(steps))
	if !indet && target != st.to {
		next := tween{from: cur, to: target, k: 0}
		setSt(func(tween) tween { return next })
		st = next
		cur = st.from
	}
	iv := time.Duration(0)
	if !indet && st.k < steps {
		iv = motionFrame
	}
	matrix.UseInterval(c, iv, func() {
		setSt(func(t tween) tween {
			if t.k < steps {
				t.k++
			}
			return t
		})
	})
	if indet {
		return target
	}
	return cur
}

// cssEase evaluates the CSS "ease" timing function, cubic-bezier(0.25, 0.1, 0.25, 1).
func cssEase(x float64) float64 {
	return cubicBezierY(x, 0.25, 0.1, 0.25, 1)
}
