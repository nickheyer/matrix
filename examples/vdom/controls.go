package main

import (
	"math"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

type sliderProps struct {
	Label        string
	Value        float64 // 0.0 .. 1.0
	ValueLabel   string
	GradientFrom style.Color
	GradientTo   style.Color
	FocusID      string
	TestID       string
	OnChange     func(norm float64)

	ChipLabel   string
	ChipActive  bool
	ChipTestID  string
	OnChipClick func()
}

func sliderControl(props sliderProps) matrix.Node {
	return matrix.FC(sliderComponent, props)
}

func sliderComponent(c *matrix.Ctx, p sliderProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	dragging, setDragging := matrix.UseState(c, false)
	hovered, setHovered := matrix.UseState(c, false)
	rectRef := matrix.UseRef(c, term.Rect{})

	val := clamp01(p.Value)
	from := p.GradientFrom
	to := p.GradientTo
	if !from.IsSet() {
		from = th.Success
	}
	if !to.IsSet() {
		to = th.Accent
	}

	emit := func(next float64) {
		next = clamp01(next)
		if p.OnChange != nil {
			p.OnChange(next)
		}
	}

	normFromX := func(x int) float64 {
		r := rectRef.Current
		if r.W <= 1 {
			return 0
		}
		return clamp01(float64(x-r.X) / float64(r.W-1))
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

		for i := 0; i < r.W; i++ {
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
			OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) {
				setHovered(true)
			},
			OnMouseLeave: func(_ *matrix.SyntheticMouseEvent) {
				if !dragging {
					setHovered(false)
				}
			},
			OnWheel: func(ev *matrix.SyntheticMouseEvent) {
				ev.StopPropagation()
				switch ev.Action {
				case term.MouseWheelUp, term.MouseWheelRight:
					emit(val + 0.02)
				case term.MouseWheelDown, term.MouseWheelLeft:
					emit(val - 0.02)
				}
			},
			OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
				switch {
				case ev.Key == term.KeyLeft || (ev.Key == term.KeyRune && ev.Rune == 'h'):
					ev.StopPropagation()
					emit(val - 0.02)
				case ev.Key == term.KeyRight || (ev.Key == term.KeyRune && ev.Rune == 'l'):
					ev.StopPropagation()
					emit(val + 0.02)
				case ev.Key == term.KeyPageDown:
					ev.StopPropagation()
					emit(val - 0.10)
				case ev.Key == term.KeyPageUp:
					ev.StopPropagation()
					emit(val + 0.10)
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

	var chip matrix.Node
	if p.ChipLabel != "" {
		chipBG := th.SurfaceElevated
		chipFG := th.TextMuted
		if p.ChipActive {
			chipBG = th.AccentSubtle
			chipFG = th.Accent
		}
		chip = matrix.Box(
			matrix.HostProps{
				TestID: p.ChipTestID,
				Style: style.Style{
					BG:       chipBG,
					Padding:  style.PadXY(1, 0),
					Height:   style.Cells(1),
					NoShrink: true,
				},
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if p.OnChipClick != nil {
							p.OnChipClick()
						}
					},
				},
			},
			matrix.Text(p.ChipLabel, style.Style{FG: chipFG, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
		)
	}

	return matrix.Row(
		matrix.HostProps{
			Style: style.Style{
				Height:     style.Cells(1),
				Gap:        1,
				AlignItems: style.AlignCenter,
				NoShrink:   true,
			},
		},
		matrix.Text(p.Label, style.Style{
			Width:    style.Cells(14),
			FG:       labelCol,
			TextWrap: style.WrapNone,
			NoShrink: true,
		}),
		track,
		matrix.Text(p.ValueLabel, style.Style{
			Width:     style.Cells(13),
			FG:        th.TextPrimary,
			Attrs:     style.AttrBold,
			TextAlign: style.TextRight,
			TextWrap:  style.WrapNone,
			NoShrink:  true,
		}),
		chip,
	)
}

type choiceOption struct {
	Label  string
	TestID string
}

type choiceSliderProps struct {
	Label    string
	Options  []choiceOption
	Selected int
	FocusID  string
	TestID   string
	OnChange func(idx int)
}

func choiceSliderControl(props choiceSliderProps) matrix.Node {
	return matrix.FC(choiceSliderComponent, props)
}

func choiceSliderComponent(c *matrix.Ctx, p choiceSliderProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	dragging, setDragging := matrix.UseState(c, false)
	rectRef := matrix.UseRef(c, term.Rect{})

	n := len(p.Options)
	if n == 0 {
		return nil
	}
	sel := max(0, min(n-1, p.Selected))

	emit := func(idx int) {
		idx = max(0, min(n-1, idx))
		if p.OnChange != nil && idx != sel {
			p.OnChange(idx)
		}
	}

	idxFromX := func(x int) int {
		r := rectRef.Current
		if r.W <= 0 {
			return sel
		}
		rel := x - r.X
		if rel < 0 {
			return 0
		}
		if rel >= r.W {
			return n - 1
		}
		return (rel * n) / r.W
	}

	segments := make([]matrix.Node, 0, n)
	for i, opt := range p.Options {
		idx := i
		active := idx == sel
		segBG := th.SurfaceElevated
		segFG := th.TextMuted
		prefix := "○ "
		attrs := style.AttrNone
		if active {
			segBG = th.Accent
			segFG = th.TextInverse
			prefix = "● "
			attrs = style.AttrBold
		}
		segments = append(segments, matrix.Box(
			matrix.HostProps{
				TestID: opt.TestID,
				Style: style.Style{
					BG:       segBG,
					Padding:  style.PadXY(1, 0),
					Height:   style.Cells(1),
					NoShrink: true,
				},
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
						if ev.Button != term.MouseLeft {
							return
						}
						ev.StopPropagation()
						setDragging(true)
						emit(idx)
					},
					OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
						if dragging {
							ev.StopPropagation()
							emit(idxFromX(ev.X))
						}
					},
					OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
						if dragging {
							ev.StopPropagation()
							setDragging(false)
						}
					},
				},
			},
			matrix.Text(prefix+opt.Label, style.Style{
				FG:       segFG,
				Attrs:    attrs,
				TextWrap: style.WrapNone,
				NoShrink: true,
			}),
		).WithKey(opt.Label))
	}

	labelCol := th.TextSecondary
	if focus.Focused || dragging {
		labelCol = th.Accent
	}

	track := matrix.Row(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: true,
			TestID:    p.TestID,
			OnLayout: func(r term.Rect) {
				rectRef.Current = r
			},
			Style: style.Style{
				Height:   style.Cells(1),
				Gap:      0,
				BG:       th.SurfaceElevated,
				NoShrink: true,
			},
			Handlers: matrix.EventHandlers{
				OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
					if dragging {
						ev.StopPropagation()
						emit(idxFromX(ev.X))
					}
				},
				OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
					if dragging {
						ev.StopPropagation()
						setDragging(false)
					}
				},
				OnWheel: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					switch ev.Action {
					case term.MouseWheelUp, term.MouseWheelLeft:
						emit(sel - 1)
					case term.MouseWheelDown, term.MouseWheelRight:
						emit(sel + 1)
					}
				},
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					switch {
					case ev.Key == term.KeyLeft || (ev.Key == term.KeyRune && ev.Rune == 'h'):
						ev.StopPropagation()
						emit(sel - 1)
					case ev.Key == term.KeyRight || (ev.Key == term.KeyRune && ev.Rune == 'l'):
						ev.StopPropagation()
						emit(sel + 1)
					case ev.Key == term.KeySpace || ev.Key == term.KeyEnter:
						ev.StopPropagation()
						emit((sel + 1) % n)
					}
				},
			},
		},
		segments...,
	)

	return matrix.Row(
		matrix.HostProps{
			Style: style.Style{
				Height:     style.Cells(1),
				Gap:        1,
				AlignItems: style.AlignCenter,
				NoShrink:   true,
			},
		},
		matrix.Text(p.Label, style.Style{
			Width:    style.Cells(14),
			FG:       labelCol,
			TextWrap: style.WrapNone,
			NoShrink: true,
		}),
		track,
	)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
