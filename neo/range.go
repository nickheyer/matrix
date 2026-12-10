package neo

import (
	"fmt"
	"math"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// RangeProps configures a mouse-draggable and keyboard-adjustable morphonic [Range] slider.
type RangeProps struct {
	Value     float64
	Min       float64
	Max       float64
	Step      float64
	Label     string
	ShowValue *bool
	// Ticks marks every step along the track, where the handle stands at that step: faint
	// dots beyond the value, dots in the range's colour up to it (reference NeoRange ticks).
	// There are (Max-Min)/Step steps; one step or none draws no marks. In text mode a mark
	// takes a cell (┝ ┿ ┥), and the marks are drawn only when each has a cell to itself with
	// a plain one between.
	Ticks    bool
	Disabled bool
	ReadOnly bool
	Color    ColorRole
	// Elevation sets how deep the track is carved, 1 to 3 (clamped to the shallow range). The
	// track is always carved: a negative elevation is the same depth as its positive (the
	// reference draws the track at -|elevation|). 0 is the default depth, 2.
	Elevation int
	Width     style.Dimension
	FocusID   string
	TestID    string
	OnChange  func(float64)
}

// Range renders an inset morphonic track slider supporting mouse clicks, dragging,
// and keyboard Left/Right/Up/Down/Home/End/PageUp/PageDown increments.
func Range(props RangeProps) matrix.Node {
	return matrix.FC(rangeComponent, props)
}

func rangeComponent(c *matrix.Ctx, p RangeProps) matrix.Node {
	th := UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	minV := p.Min
	maxV := p.Max
	if maxV <= minV {
		maxV = minV + 100
	}
	step := p.Step
	if step <= 0 {
		step = 1
	}

	valState, setValState := matrix.UseState(c, clampFloat(p.Value, minV, maxV))
	prevProp := matrix.UseRef(c, p.Value)
	if p.Value != prevProp.Current {
		prevProp.Current = p.Value
		v := clampFloat(p.Value, minV, maxV)
		valState = v
		setValState(v)
	}
	dragging := matrix.UseRef(c, false)
	onMeasure, trackRect := matrix.UseMeasure(c)

	setValue := func(next float64) {
		if p.Disabled || p.ReadOnly {
			return
		}
		snapped := math.Round((next-minV)/step)*step + minV
		snapped = clampFloat(snapped, minV, maxV)
		setValState(snapped)
		if p.OnChange != nil {
			p.OnChange(snapped)
		}
	}

	updateFromX := func(localX int) {
		w := trackRect.W
		if w <= 1 {
			return
		}
		ratio := clamp01(float64(localX) / float64(w-1))
		setValue(minV + ratio*(maxV-minV))
	}

	// Reference NeoRange fill: 30% of currentcolor (the role colour, else the text colour).
	accentOK := th.Palette.RoleColor(p.Color)

	ratio := (valState - minV) / (maxV - minV)
	wDim := p.Width
	if wDim.IsAuto() {
		wDim = style.Cells(24)
	}
	depth := controlDepth(p.Elevation, rangeDefaultDepth)
	steps := 0
	if p.Ticks {
		// Reference: Math.round((max - min) / step) steps. Beyond a few thousand the marks
		// are a solid band at any width, so the count stops there.
		steps = int(min(math.Round((maxV-minV)/step), 4096))
	}

	trackCanvas := matrix.Canvas(
		func(buf *term.Buffer, rect term.Rect) {
			paintMorphRange(buf, rect, ratio, focus.Focused, accentOK, depth, steps, &th.Palette, th.Source, th.RenderMode)
		},
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: !p.Disabled,
			TestID:    p.TestID,
			OnLayout:  onMeasure,
			Style:     style.Style{Width: wDim, Height: style.Cells(1), NoShrink: true},
			Handlers: matrix.EventHandlers{
				OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
					if ev.Button != term.MouseLeft {
						return // the slider acts on the left mouse button only
					}
					ev.StopPropagation()
					if p.Disabled || p.ReadOnly {
						return
					}
					dragging.Current = true
					updateFromX(ev.LocalX)
				},
				OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
					if dragging.Current && (ev.Action == term.MouseDrag || ev.Button == term.MouseLeft) {
						updateFromX(ev.LocalX)
					}
				},
				OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
					if dragging.Current {
						dragging.Current = false
						updateFromX(ev.LocalX)
					}
				},
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					switch ev.Key {
					case term.KeyLeft, term.KeyDown:
						ev.StopPropagation()
						setValue(valState - step)
					case term.KeyRight, term.KeyUp:
						ev.StopPropagation()
						setValue(valState + step)
					case term.KeyPageDown:
						ev.StopPropagation()
						setValue(valState - step*10)
					case term.KeyPageUp:
						ev.StopPropagation()
						setValue(valState + step*10)
					case term.KeyHome:
						ev.StopPropagation()
						setValue(minV)
					case term.KeyEnd:
						ev.StopPropagation()
						setValue(maxV)
					}
				},
			},
		},
	)

	showVal := p.ShowValue == nil || *p.ShowValue
	var valNode matrix.Node
	if showVal {
		valNode = matrix.Text(fmt.Sprintf("%g", valState), style.Style{
			FG:       th.Palette.FGSecondary.ToStyleColor(),
			Attrs:    style.AttrBold,
			TextWrap: style.WrapNone,
			NoShrink: true,
		})
	}
	var labelNode matrix.Node
	if p.Label != "" {
		// reference NeoRange label: --neo-label-padding: 0
		labelNode = matrix.Text(p.Label, style.Style{FG: th.Palette.FG.ToStyleColor(), NoShrink: true})
	}

	return matrix.Col(
		matrix.HostProps{Style: style.Style{NoShrink: true, AlignSelf: style.AlignStart, HasAlignSelf: true}},
		labelNode,
		matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1, Height: style.Cells(3), AlignItems: style.AlignCenter, NoShrink: true}}, trackCanvas, valNode),
	)
}
