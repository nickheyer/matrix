package ui

import (
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/interact"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// TooltipProps configures a hover-delayed floating tooltip rendered via Portal.
type TooltipProps struct {
	Text      string
	Content   matrix.Node // Optional rich content (overrides Text if non-nil)
	Placement Placement   // PlacementAuto (the default) is PlacementTopCenter
	Delay     time.Duration
	MaxWidth  int // Default 44
	Disabled  bool
	TestID    string // names the floating tip
	// Style is laid over the style of the box the tooltip puts around its child - the part of
	// it that takes part in the caller's layout (give it FlexGrow to let the child stretch).
	Style style.Style
}

type tooltipComponentProps struct {
	props TooltipProps
	child matrix.Node
}

// Tooltip wraps child with a hover-delayed floating tooltip anchored above/below it via Portal.
func Tooltip(props TooltipProps, child matrix.Node) matrix.Node {
	return matrix.FC(tooltipComponent, tooltipComponentProps{props: props, child: child})
}

func tooltipComponent(c *matrix.Ctx, tp tooltipComponentProps) matrix.Node {
	p := tp.props
	th := matrix.UseTheme(c)
	win := matrix.UseWindowSize(c)
	visible, setVisible := matrix.UseState(c, false)
	onMeasure, anchor := matrix.UseMeasure(c)
	onTipMeasure, tipRect := matrix.UseMeasure(c)
	timerStopRef := matrix.UseRef[matrix.Cleanup](c, nil)

	cancelTimer := func() {
		if timerStopRef.Current != nil {
			timerStopRef.Current()
			timerStopRef.Current = nil
		}
	}

	matrix.UseEffect(c, func() matrix.Cleanup {
		return cancelTimer
	}, matrix.OnMount)

	delay := p.Delay
	if delay == 0 {
		delay = 250 * time.Millisecond
	}

	onEnter := func(_ *matrix.SyntheticMouseEvent) {
		if p.Disabled || (p.Text == "" && p.Content == nil) {
			return
		}
		cancelTimer()
		if delay < 0 {
			setVisible(true)
			return
		}
		if svc := c.Services(); svc != nil && svc.Clock() != nil {
			timerStopRef.Current = svc.Clock().AfterFunc(delay, func() {
				setVisible(true)
			})
		} else {
			setVisible(true)
		}
	}
	onLeave := func(_ *matrix.SyntheticMouseEvent) {
		cancelTimer()
		// Unconditionally: the delay timer may already have shown the tooltip in an update
		// this render has not seen yet.
		setVisible(false)
	}

	wrapped := matrix.Box(
		matrix.HostProps{
			OnLayout: onMeasure,
			Style:    style.Style{AlignSelf: style.AlignStart, NoShrink: true}.Merge(p.Style),
			Handlers: matrix.EventHandlers{
				OnMouseEnter: onEnter,
				OnMouseLeave: onLeave,
				OnMouseDown:  onLeave,
			},
		},
		tp.child,
	)

	if !visible || p.Disabled || (p.Text == "" && p.Content == nil) {
		return matrix.Fragment(wrapped, nil)
	}

	maxW := p.MaxWidth
	if maxW <= 0 {
		maxW = 44
	}
	maxW = min(maxW, max(10, win.W-4))

	var body matrix.Node
	var popW, popH int
	if p.Content != nil {
		body = p.Content
		popW = min(maxW, 36)
		popH = 4
	} else {
		lines := term.WrapText(p.Text, max(4, maxW-4), style.WrapWord)
		if len(lines) == 0 {
			lines = []string{p.Text}
		}
		contentW := 0
		for _, l := range lines {
			if w := term.StringWidth(l); w > contentW {
				contentW = w
			}
		}
		popW = min(maxW, contentW+4)
		popH = min(max(3, win.H-2), len(lines)+2)
		body = matrix.Text(p.Text, style.Style{FG: th.TextPrimary, TextWrap: style.WrapWord})
	}

	if tipRect.H > 0 {
		// Place by the rendered size (rich Content can be any height); the estimate above is
		// only used for the first layout pass of the frame.
		popH = tipRect.H
	}

	placement := p.Placement
	if placement == PlacementAuto {
		// Default tooltip placement: above target, flipping below if near top edge.
		placement = PlacementTopCenter
	}
	x, y := interact.AnchorPosition(anchor, popW, popH, win.W, win.H, placement, 0)

	tip := matrix.Portal(
		matrix.PortalProps{ZIndex: 950},
		matrix.Box(
			matrix.HostProps{
				TestID:   p.TestID,
				OnLayout: onTipMeasure,
				Style: style.Style{
					Position:      style.PositionAbsolute,
					Left:          style.Int(x),
					Top:           style.Int(y),
					Width:         style.Cells(popW),
					MaxHeight:     max(3, win.H-2),
					BG:            th.SurfaceOverlay,
					Border:        style.BorderRounded,
					BorderColor:   th.BorderFocused,
					Shadow:        true,
					ShadowColor:   th.Shadow,
					Padding:       style.PadXY(1, 0),
					PointerEvents: style.PointerNone,
					Layer:         true,
				},
			},
			body,
		),
	)

	return matrix.Fragment(wrapped, tip)
}
