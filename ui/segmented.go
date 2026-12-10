package ui

import (
	"fmt"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// SegmentedOption describes one selectable choice in a [Segmented] control.
type SegmentedOption struct {
	ID      string
	Label   string
	Tooltip string
	TestID  string
}

// SegmentedProps configures a single-row segmented option picker.
type SegmentedProps struct {
	Label      string
	LabelWidth int // defaults to 14 when Label is non-empty
	Options    []SegmentedOption
	Selected   int
	ShowDots   bool // prefixes options with ● / ○ indicators
	FocusID    string
	TestID     string
	Style      style.Style
	OnChange   func(index int)
}

// Segmented renders a single-row segmented choice control supporting click, drag, mouse wheel,
// and Left/Right/h/l/Space/Enter keyboard selection.
func Segmented(props SegmentedProps) matrix.Node {
	return matrix.FC(segmentedComponent, props)
}

func segmentedComponent(c *matrix.Ctx, p SegmentedProps) matrix.Node {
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
		attrs := style.AttrNone
		if active {
			segBG = th.Accent
			segFG = th.TextInverse
			attrs = style.AttrBold
		}
		label := opt.Label
		if p.ShowDots {
			if active {
				label = "● " + label
			} else {
				label = "○ " + label
			}
		}
		var seg matrix.Node = matrix.Box(
			matrix.HostProps{
				TestID: opt.TestID,
				Style: style.Style{
					BG:         segBG,
					Padding:    style.PadXY(1, 0),
					Height:     style.Cells(1),
					NoShrink:   true,
					MouseShape: style.MouseShapePointer,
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
			matrix.Text(label, style.Style{
				FG:       segFG,
				Attrs:    attrs,
				TextWrap: style.WrapNone,
				NoShrink: true,
			}),
		)
		if opt.Tooltip != "" {
			seg = Tooltip(TooltipProps{Text: opt.Tooltip}, seg)
		}
		key := opt.ID
		if key == "" {
			key = fmt.Sprintf("%d-%s", i, opt.Label)
		}
		segments = append(segments, matrix.Keyed(key, seg))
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

	if p.Label == "" {
		return track
	}
	labelCol := th.TextSecondary
	if focus.Focused || dragging {
		labelCol = th.Accent
	}
	lw := p.LabelWidth
	if lw <= 0 {
		lw = 14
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
		matrix.Text(p.Label, style.Style{
			Width:    style.Cells(lw),
			FG:       labelCol,
			TextWrap: style.WrapNone,
			NoShrink: true,
		}),
		track,
	)
}
