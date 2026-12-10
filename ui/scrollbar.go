package ui

import (
	"math"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// ScrollbarProps configures an interactive, draggable vertical scrollbar with stepper arrows.
type ScrollbarProps struct {
	Offset   int
	Visible  int
	Total    int
	Focused  bool
	Step     int // Lines stepped per ▲/▼ arrow click (default 1)
	TestID   string
	Style    style.Style // laid over the scrollbar's own style; it stays one column wide
	OnScroll func(nextOffset int)
}

type scrollPending struct {
	valid    bool
	from, to int
}

// Scrollbar renders an interactive vertical scrollbar supporting:
//   - ▲ / ▼ stepper arrow clicks (when height >= 5)
//   - Direct track click to jump thumb to that position & start scrubbing
//   - Smooth pointer-captured thumb dragging (works even when cursor drifts horizontally)
//   - Mouse wheel scrolling and hover/drag visual feedback
func Scrollbar(props ScrollbarProps) matrix.Node {
	return matrix.FC(scrollbarComponent, props)
}

func scrollbarComponent(c *matrix.Ctx, p ScrollbarProps) matrix.Node {
	th := matrix.UseTheme(c)
	dragging, setDragging := matrix.UseState(c, false)
	grabOffset, setGrabOffset := matrix.UseState(c, 0)
	hoverY, setHoverY := matrix.UseState(c, -1)
	rectRef := matrix.UseRef(c, term.Rect{})
	pendingRef := matrix.UseRef(c, scrollPending{})
	onMeasure := func(r term.Rect) {
		rectRef.Current = r
	}

	if p.Total <= p.Visible {
		return nil
	}

	step := p.Step
	if step <= 0 {
		step = 1
	}
	maxOff := max(1, p.Total-p.Visible)
	offset := max(0, min(maxOff, p.Offset))
	// Once the Offset prop has moved off the value a pending request was based on, the request
	// was applied (or superseded): later steps start from the shown offset again, even if it
	// returns to that value.
	if pend := pendingRef.Current; pend.valid && pend.from != p.Offset {
		pendingRef.Current = scrollPending{}
	}

	// Compute track and thumb geometry for height h.
	geom := func(h int) (hasArrows bool, trackTop, trackH, thumbStart, thumbH, scrollable int) {
		if h <= 0 {
			return false, 0, 0, 0, 0, 0
		}
		hasArrows = h >= 5
		trackTop = 0
		trackH = h
		if hasArrows {
			trackTop = 1
			trackH = h - 2
		}
		thumbH = max(1, int(math.Round(float64(trackH)*float64(p.Visible)/float64(p.Total))))
		if thumbH > trackH {
			thumbH = trackH
		}
		scrollable = trackH - thumbH
		thumbPos := 0
		if scrollable > 0 {
			thumbPos = int(math.Round(float64(offset) / float64(maxOff) * float64(scrollable)))
		}
		thumbStart = trackTop + thumbPos
		return
	}

	offsetFromPos := func(pos, scrollable int) int {
		if scrollable <= 0 {
			return 0
		}
		pos = max(0, min(scrollable, pos))
		ratio := float64(pos) / float64(scrollable)
		return max(0, min(maxOff, int(math.Round(ratio*float64(maxOff)))))
	}

	emit := func(next int) {
		next = max(0, min(maxOff, next))
		if p.OnScroll != nil && next != offset {
			p.OnScroll(next)
		}
	}
	// emitBy scrolls relative to the last offset this scrollbar requested while the Offset prop
	// has not caught up yet, so wheel notches / arrow clicks handled before the next render
	// accumulate instead of all requesting Offset±step.
	emitBy := func(delta int) {
		base := offset
		if pend := pendingRef.Current; pend.valid && pend.from == p.Offset {
			base = pend.to
		}
		next := max(0, min(maxOff, base+delta))
		if next == base {
			return
		}
		pendingRef.Current = scrollPending{valid: true, from: p.Offset, to: next}
		if p.OnScroll != nil {
			p.OnScroll(next)
		}
	}

	return matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		rectRef.Current = r
		if r.Empty() || p.Total <= p.Visible {
			return
		}
		hasArrows, trackTop, trackH, thumbStart, thumbH, _ := geom(r.H)
		thumbEnd := thumbStart + thumbH

		// Stepper arrows (top & bottom cells)
		if hasArrows {
			upCol := th.TextMuted
			if hoverY == 0 {
				upCol = th.Accent
			} else if p.Focused {
				upCol = th.TextSecondary
			}
			downCol := th.TextMuted
			if hoverY == r.H-1 {
				downCol = th.Accent
			} else if p.Focused {
				downCol = th.TextSecondary
			}
			buf.SetCell(r.X, r.Y, term.Cell{Rune: '▲', Width: 1, FG: upCol})
			buf.SetCell(r.X, r.Y+r.H-1, term.Cell{Rune: '▼', Width: 1, FG: downCol})
		}

		// Track and thumb
		thumbColor := th.Border
		thumbRune := '┃'
		if dragging {
			thumbColor = th.AccentHover
			thumbRune = '█'
		} else if hoverY >= thumbStart && hoverY < thumbEnd {
			thumbColor = th.Accent
			thumbRune = '█'
		} else if p.Focused {
			thumbColor = th.Accent
		}

		trackColor := th.BorderSubtle
		if hoverY >= trackTop && hoverY < trackTop+trackH {
			trackColor = th.Border
		}

		for y := trackTop; y < trackTop+trackH; y++ {
			ch := '│'
			fg := trackColor
			if y >= thumbStart && y < thumbEnd {
				ch = thumbRune
				fg = thumbColor
			}
			buf.SetCell(r.X, r.Y+y, term.Cell{Rune: ch, Width: 1, FG: fg})
		}
	}, matrix.HostProps{
		TestID:   p.TestID,
		OnLayout: onMeasure,
		Style:    style.Style{NoShrink: true}.Merge(p.Style).Merge(style.Style{Width: style.Cells(1)}),
		Handlers: matrix.EventHandlers{
			OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
				if ev.Button != term.MouseLeft {
					return
				}
				ev.StopPropagation()
				h := rectRef.Current.H
				if h <= 0 {
					return
				}
				hasArrows, trackTop, _, thumbStart, thumbH, scrollable := geom(h)
				ly := ev.LocalY

				// Click on ▲ arrow
				if hasArrows && ly == 0 {
					emitBy(-step)
					return
				}
				// Click on ▼ arrow
				if hasArrows && ly == h-1 {
					emitBy(step)
					return
				}
				// Click directly on thumb: preserve grab offset for zero-jump drag
				if ly >= thumbStart && ly < thumbStart+thumbH {
					setDragging(true)
					setGrabOffset(ly - thumbStart)
					return
				}
				// Click anywhere on track: jump thumb center to click point and begin dragging!
				centerOff := thumbH / 2
				targetPos := (ly - trackTop) - centerOff
				emit(offsetFromPos(targetPos, scrollable))
				setDragging(true)
				setGrabOffset(centerOff)
			},
			OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
				if dragging {
					ev.StopPropagation()
					h := rectRef.Current.H
					if h <= 0 {
						return
					}
					_, trackTop, _, _, _, scrollable := geom(h)
					targetPos := (ev.LocalY - trackTop) - grabOffset
					emit(offsetFromPos(targetPos, scrollable))
					return
				}
				if hoverY != ev.LocalY {
					setHoverY(ev.LocalY)
				}
			},
			OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
				if dragging {
					ev.StopPropagation()
					setDragging(false)
				}
			},
			OnMouseLeave: func(_ *matrix.SyntheticMouseEvent) {
				if !dragging && hoverY != -1 {
					setHoverY(-1)
				}
			},
			OnWheel: func(ev *matrix.SyntheticMouseEvent) {
				ev.StopPropagation()
				switch ev.Action {
				case term.MouseWheelUp:
					emitBy(-3)
				case term.MouseWheelDown:
					emitBy(3)
				}
			},
		},
	})
}
