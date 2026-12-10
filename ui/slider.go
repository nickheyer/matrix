package ui

import (
	"math"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// SliderProps configures a draggable, wheel- and keyboard-accessible horizontal slider.
type SliderProps struct {
	Label        string  // optional left label
	LabelWidth   int     // defaults to 14 when Label is non-empty
	Value        float64 // normalized value in [0.0, 1.0]
	Step         float64 // keyboard/wheel step (defaults to 0.05)
	ValueLabel   string  // optional right-aligned readout
	ValueWidth   int     // defaults to 12 when ValueLabel is non-empty
	GradientFrom style.Color
	GradientTo   style.Color
	FocusID      string
	TestID       string
	Style        style.Style
	OnChange     func(value float64)
	Extra        matrix.Node // optional trailing control (e.g. a toggle chip)
}

// Slider renders a horizontal gradient track slider supporting pointer drag, mouse wheel,
// and Left/Right/h/l/PageUp/PageDown/Home/End keyboard controls.
func Slider(props SliderProps) matrix.Node {
	return matrix.FC(sliderComponent, props)
}

func sliderComponent(c *matrix.Ctx, p SliderProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	dragging, setDragging := matrix.UseState(c, false)
	hovered, setHovered := matrix.UseState(c, false)
	rectRef := matrix.UseRef(c, term.Rect{})

	val := clampUnit(p.Value)
	step := p.Step
	if step <= 0 {
		step = 0.05
	}
	pageStep := max(step*4, 0.10)

	from := p.GradientFrom
	if !from.IsSet() {
		from = th.Success
	}
	to := p.GradientTo
	if !to.IsSet() {
		to = th.Accent
	}

	emit := func(next float64) {
		next = clampUnit(next)
		if p.OnChange != nil {
			p.OnChange(next)
		}
	}

	normFromX := func(x int) float64 {
		r := rectRef.Current
		if r.W <= 1 {
			return 0
		}
		return clampUnit(float64(x-r.X) / float64(r.W-1))
	}

	track := matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		rectRef.Current = r
		if r.Empty() {
			return
		}
		thumbIdx := 0
		if r.W > 1 {
			thumbIdx = int(math.Round(val * float64(r.W-1)))
		}
		trackCol := th.BorderSubtle
		if hovered || focus.Focused || dragging {
			trackCol = th.Border
		}
		thumbRune := '●'
		thumbCol := th.TextPrimary
		if dragging {
			thumbRune = '◉'
			thumbCol = th.AccentHover
		} else if focus.Focused || hovered {
			thumbRune = '◉'
			thumbCol = th.Accent
		}

		for i := range r.W {
			t := 0.0
			if r.W > 1 {
				t = float64(i) / float64(r.W-1)
			}
			switch {
			case i == thumbIdx:
				buf.SetCell(r.X+i, r.Y, term.Cell{Rune: thumbRune, Width: 1, FG: thumbCol, Attrs: style.AttrBold})
			case i < thumbIdx:
				buf.SetCell(r.X+i, r.Y, term.Cell{Rune: '━', Width: 1, FG: from.Lerp(to, t)})
			default:
				buf.SetCell(r.X+i, r.Y, term.Cell{Rune: '─', Width: 1, FG: trackCol})
			}
		}
	}, matrix.HostProps{
		FocusID:   focus.ID,
		Focusable: true,
		TestID:    p.TestID,
		OnLayout: func(r term.Rect) {
			rectRef.Current = r
		},
		Style: style.Style{FlexGrow: 1, Height: style.Cells(1)},
		Handlers: matrix.EventHandlers{
			OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
				if ev.Button != term.MouseLeft {
					return
				}
				ev.StopPropagation()
				setDragging(true)
				emit(normFromX(ev.X))
			},
			OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
				if dragging {
					ev.StopPropagation()
					emit(normFromX(ev.X))
				}
			},
			OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
				if dragging {
					ev.StopPropagation()
					setDragging(false)
				}
			},
			OnMouseEnter: func(*matrix.SyntheticMouseEvent) { setHovered(true) },
			OnMouseLeave: func(*matrix.SyntheticMouseEvent) {
				if !dragging {
					setHovered(false)
				}
			},
			OnWheel: func(ev *matrix.SyntheticMouseEvent) {
				ev.StopPropagation()
				switch ev.Action {
				case term.MouseWheelUp, term.MouseWheelRight:
					emit(val + step)
				case term.MouseWheelDown, term.MouseWheelLeft:
					emit(val - step)
				}
			},
			OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
				switch {
				case ev.Key == term.KeyLeft || (ev.Key == term.KeyRune && ev.Rune == 'h'):
					ev.StopPropagation()
					emit(val - step)
				case ev.Key == term.KeyRight || (ev.Key == term.KeyRune && ev.Rune == 'l'):
					ev.StopPropagation()
					emit(val + step)
				case ev.Key == term.KeyPageDown:
					ev.StopPropagation()
					emit(val - pageStep)
				case ev.Key == term.KeyPageUp:
					ev.StopPropagation()
					emit(val + pageStep)
				case ev.Key == term.KeyHome:
					ev.StopPropagation()
					emit(0)
				case ev.Key == term.KeyEnd:
					ev.StopPropagation()
					emit(1)
				}
			},
		},
	})

	labelCol := th.TextSecondary
	if focus.Focused || dragging {
		labelCol = th.Accent
	}

	var labelNode matrix.Node
	if p.Label != "" {
		lw := p.LabelWidth
		if lw <= 0 {
			lw = 14
		}
		labelNode = matrix.Text(p.Label, style.Style{
			Width:    style.Cells(lw),
			FG:       labelCol,
			TextWrap: style.WrapNone,
			NoShrink: true,
		})
	}

	var valNode matrix.Node
	if p.ValueLabel != "" {
		vw := p.ValueWidth
		if vw <= 0 {
			vw = 12
		}
		valNode = matrix.Text(p.ValueLabel, style.Style{
			Width:     style.Cells(vw),
			FG:        th.TextPrimary,
			Attrs:     style.AttrBold,
			TextAlign: style.TextRight,
			TextWrap:  style.WrapNone,
			NoShrink:  true,
		})
	}

	return matrix.Row(
		matrix.HostProps{
			Style: style.Style{
				Height:     style.Cells(1),
				Gap:        1,
				AlignItems: style.AlignCenter,
				NoShrink:   true,
			}.Merge(p.Style),
		},
		labelNode,
		track,
		valNode,
		p.Extra,
	)
}

func clampUnit(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
