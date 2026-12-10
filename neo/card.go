package neo

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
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
