package neo

import (
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// CardProps configures a morphonic [Card] container with optional header, footer,
// action slot, segmented dividers, horizontal flow, and close control.
type CardProps struct {
	Title    string
	Header   matrix.Node
	Footer   matrix.Node
	Action   matrix.Node
	Closable bool
	OnClose  func()
	// CloseDimmed keeps the close button visible at half strength until the card is hovered or
	// the button is focused (reference NeoNotification), instead of hiding it at rest (NeoCard).
	CloseDimmed bool

	Horizontal bool
	// Segmented separates header, content, footer, and action with a flat hairline
	// (reference `segmented: true`). A non-zero SegmentElevation draws a raised or
	// recessed [Divider] at that elevation instead (reference numeric `segmented`).
	Segmented        bool
	SegmentElevation int

	Elevation int
	Flat      bool
	Hover     int
	Pressed   bool
	Convex    bool
	Glass     bool
	Tinted    bool
	Filled    bool
	// Opaque gives the card the reference "filled" panel look used by NeoDialog, NeoTooltip and
	// NeoNotification: an opaque page-coloured fill with a highlight hairline on the lit edges.
	Opaque     bool
	Borderless bool
	Shadow     bool
	Rounded    Radius
	Color      ColorRole
	Skeleton   bool
	// Disabled flattens the card, ignores hover, and dims its title (reference `disabled`).
	Disabled bool

	Width          style.Dimension
	Height         style.Dimension
	MinWidth       int
	MaxWidth       int
	Padding        style.Edges
	Margin         style.Edges
	Gap            int
	FlexGrow       float64
	NoShrink       bool
	Style          style.Style
	FocusID        string
	Focusable      bool
	AutoFocusClose bool
	TestID         string
}

type cardComponentProps struct {
	props    CardProps
	children []matrix.Node
}

// Card renders an elevated or inset morphonic container with optional header,
// segmented dividers, action bar, footer, and close button.
func Card(props CardProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(cardComponent, cardComponentProps{
		props:    props,
		children: children,
	})
}

// DefaultCardPadding is the default [Card] content padding. The reference card spacing
// is 1.5rem; with the frame cell's half-cell box inset this places content 2.5 columns
// and 1.5 rows inside the card's visible edge.
var DefaultCardPadding = style.PadXY(2, 0)

func cardComponent(c *matrix.Ctx, cp cardComponentProps) matrix.Node {
	th := UseTheme(c)
	skeletonPhase := useSkeletonPulse(c, cp.props.Skeleton)
	p := cp.props
	hovered, setHovered := matrix.UseState(c, false)

	elev := p.Elevation
	if elev == 0 && !p.Flat {
		// getDefaultElevation(pressed): pressed cards default to -2, others to +3.
		elev = DefaultElevation
		if p.Pressed {
			elev = DefaultPressedElevation
		}
	}
	hover := p.Hover
	var palOverride *Palette
	if p.Disabled {
		elev = 0
		hover = 0
		palOverride = disabledBorderPalette(&th.Palette)
	}
	pad := p.Padding
	if pad == (style.Edges{}) {
		pad = DefaultCardPadding
	}
	gap := p.Gap
	if gap == 0 {
		gap = 1
	}

	// Vertical separators in horizontal cards take the content segment's measured height
	// (a percentage height would stretch to the whole available area).
	onSegMeasure, segRect := matrix.UseMeasure(c)
	divider := func() matrix.Node {
		dp := DividerProps{Vertical: p.Horizontal, Glass: p.Glass}
		if p.Horizontal {
			dp.Style.Height = style.Cells(max(1, segRect.H))
		}
		if p.SegmentElevation != 0 {
			dp.Elevation = p.SegmentElevation
		} else {
			dp.Flat = true
		}
		return Divider(dp)
	}

	var topRow matrix.Node
	if p.Header != nil || p.Title != "" || p.Closable {
		var left matrix.Node
		if p.Header != nil {
			left = p.Header
		} else if p.Title != "" {
			titleFG := th.Palette.FGHighlight
			if p.Disabled {
				titleFG = th.Palette.FGDisabled.BlendOver(th.Palette.BG)
			}
			left = matrix.Text(p.Title, style.Style{
				FG:       titleFG.ToStyleColor(),
				Attrs:    style.AttrBold,
				TextWrap: style.WrapTruncate,
			})
		} else {
			left = matrix.Spacer()
		}

		var closeBtn matrix.Node
		if p.Closable {
			// Reference .neo-card-close: invisible until the card is hovered or the
			// button is focused; it keeps its place (and stays clickable) meanwhile.
			closeBtn = CloseButton(CloseButtonProps{
				AutoFocus: p.AutoFocusClose,
				TestID:    testIDWithSuffix(p.TestID, "close"),
				OnClick:   p.OnClose,
				concealed: !hovered && !p.CloseDimmed,
				dimmed:    !hovered && p.CloseDimmed,
			})
		}

		topRowStyle := style.Style{
			JustifyContent: style.JustifySpaceBetween,
			AlignItems:     style.AlignCenter,
			Gap:            1,
			NoShrink:       true,
		}
		if !p.Width.IsAuto() || !p.Style.Width.IsAuto() || p.FlexGrow > 0 || p.Closable {
			topRowStyle.Width = style.Pct(100)
		}
		if p.Horizontal {
			topRowStyle.Width = style.Dimension{}
			topRowStyle.FlexDirection = style.Column
			topRowStyle.JustifyContent = style.JustifyStart
			topRowStyle.AlignItems = style.AlignStart
		}
		if !p.Horizontal {
			topRowStyle.FlexDirection = style.Row
		}
		topRow = matrix.Box(
			matrix.HostProps{Style: topRowStyle},
			left,
			closeBtn,
		)
	}

	segmentCount := 0
	for _, n := range []matrix.Node{topRow, p.Footer, p.Action} {
		if n != nil {
			segmentCount++
		}
	}
	if len(cp.children) > 0 {
		segmentCount++
	}

	var sections []matrix.Node
	addSection := func(n matrix.Node) {
		if len(sections) > 0 && p.Segmented {
			sections = append(sections, divider())
		}
		sections = append(sections, n)
	}

	if topRow != nil {
		addSection(topRow)
	}

	dir := style.Column
	if p.Horizontal {
		// Reference .neo-horizontal: segments flow in a row; each segment stacks its
		// own content vertically.
		dir = style.Row
	}

	if len(cp.children) > 0 {
		switch {
		case p.Horizontal && segmentCount == 1:
			// Lone content segment: children flow directly in the card's row.
			sections = append(sections, cp.children...)
		case p.Horizontal:
			addSection(matrix.Col(
				matrix.HostProps{Style: style.Style{Gap: gap, FlexGrow: 1}, OnLayout: onSegMeasure},
				cp.children...,
			))
		default:
			if len(sections) > 0 && p.Segmented {
				sections = append(sections, divider())
			}
			sections = append(sections, cp.children...)
		}
	}

	// Reference order: header, content, footer, action.
	if p.Footer != nil {
		addSection(p.Footer)
	}
	if p.Action != nil {
		addSection(matrix.Row(
			matrix.HostProps{Style: style.Style{JustifyContent: style.JustifyEnd, Gap: 1, NoShrink: true}},
			p.Action,
		))
	}

	noShrink := p.NoShrink || (p.Height.IsAuto() && p.FlexGrow == 0)

	trackHover := hover != 0 || p.Closable

	return Surface(
		SurfaceProps{
			Elevation:     elev,
			Hover:         hover,
			Pressed:       p.Pressed && elev < 0,
			Convex:        p.Convex,
			Glass:         p.Glass,
			Tinted:        p.Tinted,
			Filled:        p.Filled,
			Opaque:        p.Opaque,
			Borderless:    p.Borderless,
			Shadow:        p.Shadow,
			Rounded:       p.Rounded,
			Color:         p.Color,
			Skeleton:      p.Skeleton,
			PulsePhase:    skeletonPhase,
			Hovered:       hovered && hover != 0,
			Palette:       palOverride,
			Width:         p.Width,
			Height:        p.Height,
			MinWidth:      p.MinWidth,
			MaxWidth:      p.MaxWidth,
			Padding:       pad,
			Margin:        p.Margin,
			Gap:           gap,
			FlexDirection: dir,
			FlexGrow:      p.FlexGrow,
			NoShrink:      noShrink,
			Style:         p.Style,
			FocusID:       p.FocusID,
			Focusable:     p.Focusable,
			TestID:        p.TestID,
			Handlers: matrix.EventHandlers{
				OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) {
					if trackHover && !p.Disabled {
						setHovered(true)
					}
				},
				OnMouseLeave: func(_ *matrix.SyntheticMouseEvent) {
					if hovered {
						setHovered(false)
					}
				},
			},
		},
		sections...,
	)
}

// DividerProps configures a recessed or raised morphonic [Divider].
type DividerProps struct {
	Elevation int
	Flat      bool
	Vertical  bool
	Label     string
	Glass     bool
	Skeleton  bool
	Margin    style.Edges
	Style     style.Style
	TestID    string
}

// Divider renders a morphonic separator, horizontally or vertically, with an optional
// centered label. The default (elevation 0, or Flat) is a flat hairline in the border
// colour, as the reference NeoDivider renders without an elevation; a negative elevation
// carves a recessed groove and a positive one raises a ridge.
func Divider(props DividerProps) matrix.Node {
	return matrix.FC(dividerComponent, props)
}

func dividerComponent(c *matrix.Ctx, p DividerProps) matrix.Node {
	th := UseTheme(c)
	pal := th.Palette
	src := th.Source

	elev := p.Elevation
	if p.Flat {
		elev = 0
	}
	elev = CoerceElevation(elev, MinElevation, MaxElevation)

	st := p.Style
	if p.Margin != (style.Edges{}) {
		st.Margin = p.Margin
	}
	if p.Vertical {
		if st.Width.IsAuto() {
			st.Width = style.Cells(1)
		}
		if st.Height.IsAuto() {
			st.Height = style.Pct(100)
		}
	} else {
		if st.Width.IsAuto() {
			st.Width = style.Pct(100)
		}
		if st.Height.IsAuto() {
			st.Height = style.Cells(1)
		}
		st.NoShrink = true
	}

	return matrix.Canvas(func(buf *term.Buffer, rect term.Rect) {
		paintMorphDivider(buf, rect, elev, p.Vertical, p.Glass, p.Skeleton, p.Label, &pal, src, th.RenderMode)
	}, matrix.HostProps{
		TestID: p.TestID,
		Style:  st,
	})
}

// PillSize selects compact sizing for a [Pill].
type PillSize uint8

// PillSize constants select small, medium, or large [Pill] density.
const (
	PillMedium PillSize = iota
	PillSmall
	PillLarge
)

// PillProps configures a compact rounded morphonic capsule [Pill].
type PillProps struct {
	Label      string
	Icon       string
	Children   matrix.Node
	Size       PillSize
	Color      ColorRole
	Elevation  int
	Flat       bool
	Glass      bool
	Tinted     bool
	Filled     bool
	Pressed    bool
	Borderless bool
	Rounded    Radius
	Closable   bool
	Loading    bool
	Disabled   bool
	Skeleton   bool
	TestID     string
	OnClick    func()
	OnClose    func()
}

// Pill renders a compact capsule badge/tag with semantic coloring, optional close
// control, and loading indicator.
func Pill(props PillProps) matrix.Node {
	return matrix.FC(pillComponent, props)
}

func pillComponent(c *matrix.Ctx, p PillProps) matrix.Node {
	th := UseTheme(c)
	skeletonPhase := useSkeletonPulse(c, p.Skeleton)
	pal := th.Palette
	// Reference NeoPill: elevation text ? 0 : (pressed ? -1 : 1) for every size,
	// clamped to the shallow range.
	elev := CoerceElevation(p.Elevation, MinShallowElevation, MaxShallowElevation)
	if p.Elevation == 0 && !p.Flat {
		elev = 1
		if p.Pressed {
			elev = -1
		}
	}
	var palOverride *Palette
	if p.Disabled {
		// Reference .neo-disabled: flat shadow, disabled border colour.
		elev = 0
		palOverride = disabledBorderPalette(&pal)
	}
	pressed := p.Pressed && elev < 0
	rounded := p.Rounded
	if rounded == 0 {
		rounded = RadiusPill
	}
	h := style.Cells(3)
	pad := style.PadXY(1, 0)
	switch p.Size {
	case PillSmall:
		h = style.Cells(1)
		pad = style.PadXY(0, 0)
	case PillLarge:
		pad = style.PadXY(2, 0)
	}

	tick, setTick := matrix.UseState(c, 0)
	spinInterval := time.Duration(0)
	if p.Loading && !p.Disabled {
		spinInterval = 80 * time.Millisecond
	}
	matrix.UseInterval(c, spinInterval, func() { setTick(tick + 1) })

	fg := SurfaceTextColor(SurfaceVisual{
		Elevation:  elev,
		Pressed:    pressed,
		Glass:      p.Glass,
		Filled:     p.Filled,
		Tinted:     p.Tinted,
		Color:      p.Color,
		Skeleton:   p.Skeleton,
		PulsePhase: skeletonPhase,
	}, pal)
	if p.Disabled {
		fg = pal.FGDisabled.BlendOver(pal.BG).ToStyleColor()
	}

	var parts []matrix.Node
	if p.Loading {
		parts = append(parts, matrix.Text(SpinnerGlyph(tick), style.Style{FG: fg, TextWrap: style.WrapNone, NoShrink: true}))
	} else if p.Icon != "" {
		parts = append(parts, matrix.Text(p.Icon, style.Style{FG: fg, TextWrap: style.WrapNone, NoShrink: true}))
	}
	if p.Label != "" {
		parts = append(parts, matrix.Text(p.Label, style.Style{FG: fg, TextWrap: style.WrapNone, NoShrink: true}))
	}
	if p.Children != nil {
		parts = append(parts, p.Children)
	}
	if p.Closable && !p.Disabled {
		parts = append(parts, matrix.TextProps(IconGlyph(IconClose), matrix.HostProps{
			TestID: testIDWithSuffix(p.TestID, "close"),
			Style:  style.Style{FG: pal.Error.ToStyleColor(), Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true},
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					if p.OnClose != nil {
						p.OnClose()
					}
				},
			},
		}))
	}

	var handlers matrix.EventHandlers
	if p.OnClick != nil && !p.Disabled && !p.Skeleton {
		handlers.OnClick = func(ev *matrix.SyntheticMouseEvent) {
			ev.StopPropagation()
			p.OnClick()
		}
	}

	return Surface(
		SurfaceProps{
			Elevation:     elev,
			Pressed:       pressed,
			Glass:         p.Glass,
			Tinted:        p.Tinted,
			Filled:        p.Filled,
			Borderless:    p.Borderless,
			Rounded:       rounded,
			Color:         p.Color,
			Skeleton:      p.Skeleton,
			PulsePhase:    skeletonPhase,
			Palette:       palOverride,
			Height:        h,
			Padding:       pad,
			Gap:           1,
			FlexDirection: style.Row,
			AlignItems:    style.AlignCenter,
			NoShrink:      true,
			TestID:        p.TestID,
			Handlers:      handlers,
		},
		parts...,
	)
}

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
