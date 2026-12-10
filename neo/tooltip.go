package neo

import (
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// TooltipProps configures a hover-delayed floating morphonic [Tooltip].
type TooltipProps struct {
	Text      string
	Content   matrix.Node
	Placement Placement
	Delay     time.Duration
	Disabled  bool
	Glass     bool
	Tinted    bool
	Elevation int
	Rounded   Radius
	TestID    string
}

type tooltipComponentProps struct {
	props TooltipProps
	child matrix.Node
}

// Tooltip wraps child and shows a floating morphonic tooltip via Portal on hover.
func Tooltip(props TooltipProps, child matrix.Node) matrix.Node {
	return matrix.FC(tooltipComponent, tooltipComponentProps{
		props: props,
		child: child,
	})
}

func tooltipComponent(c *matrix.Ctx, tp tooltipComponentProps) matrix.Node {
	th := UseTheme(c)
	win := matrix.UseWindowSize(c)
	p := tp.props
	visible, setVisible := matrix.UseState(c, false)
	onMeasure, anchor := matrix.UseMeasure(c)
	stopRef := matrix.UseRef[matrix.Cleanup](c, nil)

	cancel := func() {
		if stopRef.Current != nil {
			stopRef.Current()
			stopRef.Current = nil
		}
	}
	matrix.UseEffect(c, func() matrix.Cleanup { return cancel }, matrix.OnMount)

	delay := p.Delay
	if delay == 0 {
		delay = 100 * time.Millisecond // reference NeoTooltip openDelay
	}

	wrapped := matrix.Box(
		matrix.HostProps{
			OnLayout: onMeasure,
			Style:    style.Style{AlignSelf: style.AlignStart, HasAlignSelf: true, NoShrink: true},
			Handlers: matrix.EventHandlers{
				OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) {
					if p.Disabled || (p.Text == "" && p.Content == nil) {
						return
					}
					cancel()
					if delay < 0 {
						setVisible(true)
						return
					}
					if svc := c.Services(); svc != nil && svc.Clock() != nil {
						stopRef.Current = svc.Clock().AfterFunc(delay, func() {
							setVisible(true)
						})
					} else {
						setVisible(true)
					}
				},
				OnMouseLeave: func(_ *matrix.SyntheticMouseEvent) {
					cancel()
					if visible {
						setVisible(false)
					}
				},
				OnMouseDown: func(_ *matrix.SyntheticMouseEvent) {
					cancel()
					if visible {
						setVisible(false)
					}
				},
			},
		},
		tp.child,
	)

	if !visible || p.Disabled || (p.Text == "" && p.Content == nil) || anchor.Empty() {
		return matrix.Fragment(wrapped, nil)
	}

	content := p.Content
	tipW := 16
	tipH := 3
	if content == nil {
		maxLineW := 0
		for _, line := range strings.Split(p.Text, "\n") {
			if w := term.StringWidth(line); w > maxLineW {
				maxLineW = w
			}
		}
		tipW = min(44, max(8, maxLineW+4))
		wrappedLines := term.WrapText(p.Text, max(1, tipW-4), style.WrapWord)
		tipH = max(3, len(wrappedLines)+2)
		content = matrix.Text(p.Text, style.Style{FG: th.Palette.FG.ToStyleColor(), TextWrap: style.WrapWord})
	} else if p.Text != "" {
		wrappedLines := term.WrapText(p.Text, max(1, tipW-4), style.WrapWord)
		tipH = max(3, len(wrappedLines)+2)
	}
	place := p.Placement
	if place == PlacementCenter {
		place = PlacementBottom // floating-ui default placement of NeoTooltip
	}
	x, y := computePopupPos(anchor, tipW, tipH, win.W, win.H, place)
	elev := p.Elevation
	if elev == 0 {
		elev = 2
	}

	portal := matrix.Portal(
		matrix.PortalProps{ZIndex: 680},
		matrix.Box(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), PointerEvents: style.PointerNone}},
			Surface(
				SurfaceProps{
					Elevation: elev,
					Glass:     p.Glass,
					Tinted:    p.Tinted,
					Rounded:   p.Rounded,
					Position:  style.PositionAbsolute,
					Left:      style.IntPtr(x),
					Top:       style.IntPtr(y),
					Width:     style.Cells(tipW),
					Padding:   style.PadXY(1, 0),
					TestID:    p.TestID,
				},
				content,
			),
		),
	)
	return matrix.Fragment(wrapped, portal)
}
