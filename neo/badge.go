package neo

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// BadgePlacement selects one of 8 anchor positions around a child node for [Badge].
type BadgePlacement uint8

// BadgePlacement constants enumerate all 8 Neo badge anchor placements.
const (
	BadgeTopRight BadgePlacement = iota
	BadgeTopLeft
	BadgeTop
	BadgeBottomRight
	BadgeBottomLeft
	BadgeBottom
	BadgeRight
	BadgeLeft
)

// BadgeProps configures a floating [Badge] anchored around a child node.
//
// By default the badge is the reference glass, tinted, elevation-2 pill: the value is
// drawn in the role colour (default: inherited text colour) on a faint role tint.
// Filled opts into a solid role-colour orb with a contrasting value.
type BadgeProps struct {
	Value     string
	Color     ColorRole
	Placement BadgePlacement
	Filled    bool
	// Tinted is the default appearance and is kept for compatibility.
	Tinted    bool
	Elevation int
	// Rounded shapes the corners of the pixel-mode orb: the default (RadiusNM) and
	// RadiusPill draw the reference pill; RadiusLG, RadiusSM and RadiusNone square it off
	// with corners of that radius, as a [Surface] draws them. The text-mode badge is the
	// bare value and has no corners.
	Rounded Radius
	OffsetX int
	OffsetY int
	TestID  string
}

type badgeComponentProps struct {
	props BadgeProps
	child matrix.Node
}

// Badge wraps child and positions a morphonic corner [Badge] at one of 8 placements.
// On 3-row+ morphonic surfaces (Pill, Button, Card), Kitty Pixel mode renders a sculpted
// 3D orb badge perched on the corner and RenderText renders a clean border-notch counter.
func Badge(props BadgeProps, child matrix.Node) matrix.Node {
	if props.Value == "" {
		return child
	}
	return matrix.FC(badgeComponent, badgeComponentProps{props: props, child: child})
}

func badgeComponent(c *matrix.Ctx, bp badgeComponentProps) matrix.Node {
	th := UseTheme(c)
	p := bp.props
	onChildMeasure, childRect := matrix.UseMeasure(c)

	valW := max(1, term.StringWidth(p.Value))
	sidePad := valW + 1
	if !childRect.Empty() && childRect.H < 3 {
		sidePad = valW + 2
	}

	var wrapPad style.Edges
	switch p.Placement {
	case BadgeTopLeft, BadgeBottomLeft, BadgeLeft:
		wrapPad = style.PadTRBL(0, 0, 0, sidePad)
	case BadgeTop:
		wrapPad = style.PadTRBL(1, 0, 0, 0)
	case BadgeBottom:
		wrapPad = style.PadTRBL(0, 0, 1, 0)
	default: // BadgeTopRight, BadgeBottomRight, BadgeRight
		wrapPad = style.PadTRBL(0, sidePad, 0, 0)
	}

	overlay := matrix.Canvas(
		func(buf *term.Buffer, rect term.Rect) {
			paintMorphBadge(buf, rect, wrapPad, p, &th.Palette, th.Source, th.RenderMode)
		},
		matrix.HostProps{
			TestID: testIDWithSuffix(p.TestID, "pill"),
			Style: style.Style{
				Position:      style.PositionAbsolute,
				Left:          style.IntPtr(0),
				Top:           style.IntPtr(0),
				Width:         style.Pct(100),
				Height:        style.Pct(100),
				ZIndex:        5,
				PointerEvents: style.PointerNone,
			},
		},
	)

	return matrix.Box(
		matrix.HostProps{
			TestID: p.TestID,
			Style: style.Style{
				NoShrink: true,
				Padding:  wrapPad,
			},
		},
		matrix.Box(
			matrix.HostProps{
				Style:    style.Style{NoShrink: true},
				OnLayout: onChildMeasure,
			},
			bp.child,
		),
		overlay,
	)
}
