package ui

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/interact"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// PopoverProps configures an anchor-positioned floating surface rendered via Portal.
type PopoverProps struct {
	Open                   bool
	Anchor                 term.Rect // Optional explicit anchor; auto-measured from Trigger when empty
	Trigger                matrix.Node
	Placement              Placement // PlacementAuto (the default) is PlacementBottomStart
	Offset                 int
	Width                  style.Dimension
	Height                 style.Dimension
	Title                  string
	FocusTrap              bool
	KeepOpenOnOutsideClick bool
	ZIndex                 int    // Default 600
	TestID                 string // names the floating surface
	// Style is laid over the style of the box the popover puts around Trigger - the part of it
	// that takes part in the caller's layout (as ContextMenuProps.Style does for the content
	// a ContextMenu wraps). The floating surface is sized with Width and Height.
	Style   style.Style
	OnClose func()
}

type popoverComponentProps struct {
	props    PopoverProps
	children []matrix.Node
}

// Popover renders floating content anchored to Trigger (or Anchor), automatically clamped and
// flipped to remain inside the terminal viewport, with Escape & outside-click dismissal.
func Popover(props PopoverProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(popoverComponent, popoverComponentProps{props: props, children: children})
}

func popoverComponent(c *matrix.Ctx, pp popoverComponentProps) matrix.Node {
	p := pp.props
	th := matrix.UseTheme(c)
	win := matrix.UseWindowSize(c)
	onTriggerMeasure, triggerRect := matrix.UseMeasure(c)
	onPopMeasure, popRect := matrix.UseMeasure(c)
	// A trapping popover holds focus while open; any popover hands focus that was inside it
	// back to the widget that had it before, instead of an arbitrary one.
	popFocus := useOverlayFocus(c, p.Open, p.FocusTrap, true)

	var triggerNode matrix.Node
	if p.Trigger != nil {
		triggerNode = matrix.Box(
			matrix.HostProps{
				OnLayout: onTriggerMeasure,
				Style:    style.Style{AlignSelf: style.AlignStart, NoShrink: true}.Merge(p.Style),
			},
			p.Trigger,
		)
	}

	if !p.Open {
		return matrix.Fragment(triggerNode, nil)
	}

	anchor := p.Anchor
	if anchor.Empty() {
		anchor = triggerRect
	}
	popW := popRect.W
	if popW <= 0 {
		if resolved, ok := p.Width.Resolve(win.W); ok && resolved > 0 {
			popW = resolved
		} else {
			popW = 32
		}
	}
	popH := popRect.H
	if popH <= 0 {
		if resolved, ok := p.Height.Resolve(win.H); ok && resolved > 0 {
			popH = resolved
		} else {
			popH = 6
		}
	}

	x, y := interact.AnchorPosition(anchor, popW, popH, win.W, win.H, p.Placement, p.Offset)
	z := p.ZIndex
	if z == 0 {
		z = 600
	}

	card := matrix.Box(
		matrix.HostProps{
			FocusID:   popFocus.ID,
			Focusable: popFocus.TabStop,
			TestID:    p.TestID,
			OnLayout:  onPopMeasure,
			Style: style.Style{
				Position:    style.PositionAbsolute,
				Left:        style.Int(x),
				Top:         style.Int(y),
				Width:       p.Width,
				Height:      p.Height,
				MaxWidth:    max(12, win.W-2),
				MaxHeight:   max(4, win.H-2),
				BG:          th.SurfaceOverlay,
				Border:      th.BorderPreset,
				BorderColor: th.BorderFocused,
				BorderTitle: p.Title,
				Shadow:      true,
				ShadowColor: th.Shadow,
				Padding:     style.PadXY(1, 0),
				Layer:       true,
			},
			Handlers: matrix.EventHandlers{
				OnMouseDown: func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
				OnClick:     func(ev *matrix.SyntheticMouseEvent) { ev.StopPropagation() },
			},
		},
		pp.children...,
	)

	backdropStyle := style.Style{
		Width:         style.Pct(100),
		Height:        style.Pct(100),
		PointerEvents: style.PointerAuto,
	}
	if p.KeepOpenOnOutsideClick {
		backdropStyle.PointerEvents = style.PointerNone
	}

	portal := matrix.Portal(
		matrix.PortalProps{ZIndex: z, FocusTrap: p.FocusTrap},
		popFocus.Tracker,
		// Subscribed only while open so a popover inside another overlay gets Escape first.
		overlayKeys(func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyEscape {
				ev.StopPropagation()
				if p.OnClose != nil {
					p.OnClose()
				}
			}
		}),
		matrix.Box(
			matrix.HostProps{
				Style: backdropStyle,
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(_ *matrix.SyntheticMouseEvent) {
						if !p.KeepOpenOnOutsideClick && p.OnClose != nil {
							p.OnClose()
						}
					},
				},
			},
			card,
		),
	)

	return matrix.Fragment(triggerNode, portal)
}
