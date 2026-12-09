package neo

import (
	"math"
	"slices"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

type collapseGroupHandle struct {
	accordion bool
	openIDs   []string
	isOpen    func(id string) bool
	toggle    func(id string)
}

var collapseGroupContext = matrix.NewContext[*collapseGroupHandle]("NeoCollapseGroup", nil)

// CollapseProps configures a collapsible [Collapse] section.
//
// Like the reference NeoCollapse, a collapse is unframed by default: a trigger row
// (label, with the description on the next row) above its content. Set Elevation,
// Flat, Glass, or Tinted to wrap it in a morphonic surface.
type CollapseProps struct {
	ID          string
	Open        *bool
	DefaultOpen bool
	Label       string
	Description string
	Divider     bool
	Disabled    bool
	ReadOnly    bool
	Standalone  bool

	Elevation  int
	Flat       bool
	Glass      bool
	Tinted     bool
	Borderless bool
	Rounded    Radius
	Color      ColorRole
	Width      style.Dimension
	FocusID    string
	TestID     string
	OnToggle   func(bool)
}

type collapseComponentProps struct {
	props    CollapseProps
	children []matrix.Node
}

// Collapse renders an expandable/collapsible section with keyboard/click trigger,
// optional description and divider, a 300ms row-reveal open/close transition, and
// optional [CollapseGroup] accordion coordination.
func Collapse(props CollapseProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(collapseComponent, collapseComponentProps{
		props:    props,
		children: children,
	})
}

// Reference NeoCollapse transition: height over 300ms with sineInOut easing. Rendered as a
// row reveal at ~30fps; heights are whole rows so repeated frames are identical.
const (
	collapseDuration = 300 * time.Millisecond
	collapseTick     = 33 * time.Millisecond
)

func sineInOut(t float64) float64 {
	t = clamp01(t)
	return -(math.Cos(math.Pi*t) - 1) / 2
}

func collapseComponent(c *matrix.Ctx, cp collapseComponentProps) matrix.Node {
	th := UseTheme(c)
	pal := th.Palette
	p := cp.props
	autoID := matrix.UseId(c)
	id := p.ID
	if id == "" {
		id = autoID
	}
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	group := matrix.UseContext(c, collapseGroupContext)
	localOpen, setLocalOpen := matrix.UseState(c, p.DefaultOpen)
	hovered, setHovered := matrix.UseState(c, false)

	isOpen := localOpen
	if p.Open != nil {
		isOpen = *p.Open
	} else if group != nil && !p.Standalone {
		isOpen = group.isOpen(id)
	}

	// Row-reveal transition state.
	type revealAnim struct {
		prevOpen bool
		start    time.Time
		from     float64
		active   bool
	}
	anim := matrix.UseRef(c, revealAnim{prevOpen: isOpen})
	naturalH := matrix.UseRef(c, 0)
	tick, setTick := matrix.UseState(c, 0)
	now, hasClock := buttonClockNow(c)

	frac := 0.0
	if isOpen {
		frac = 1
	}
	if anim.Current.active {
		// Fraction already shown when the animation started (it may reverse mid-way).
		elapsed := now.Sub(anim.Current.start)
		t := float64(elapsed) / float64(collapseDuration)
		target := 0.0
		if anim.Current.prevOpen {
			target = 1
		}
		if t >= 1 || !hasClock {
			anim.Current.active = false
		} else {
			frac = anim.Current.from + (target-anim.Current.from)*sineInOut(t)
		}
	}
	if isOpen != anim.Current.prevOpen {
		from := 1.0
		if isOpen {
			from = 0
		}
		if anim.Current.active {
			from = frac
		}
		anim.Current = revealAnim{prevOpen: isOpen, start: now, from: from, active: hasClock}
		if hasClock {
			frac = from
		}
	}
	animInterval := time.Duration(0)
	if anim.Current.active {
		animInterval = collapseTick
	}
	matrix.UseInterval(c, animInterval, func() { setTick(tick + 1) })

	toggle := func() {
		if p.Disabled || p.ReadOnly {
			return
		}
		next := !isOpen
		if p.Open == nil {
			if group != nil && !p.Standalone {
				group.toggle(id)
			} else {
				setLocalOpen(next)
			}
		}
		if p.OnToggle != nil {
			p.OnToggle(next)
		}
	}

	// Reference trigger: label in the text colour, highlight colour on hover/focus.
	fgOK := pal.FG
	if p.Color != ColorDefault {
		fgOK = pal.RoleColor(p.Color)
	}
	attrs := style.AttrNone
	if hovered || focus.Focused {
		fgOK = pal.FGHighlight
	}
	if focus.Focused {
		// Terminal focus cue standing in for the browser focus ring.
		attrs |= style.AttrBold
	}
	if p.Disabled {
		fgOK = pal.FGDisabled.BlendOver(pal.BG)
	}

	var desc matrix.Node
	if p.Description != "" {
		desc = matrix.Text(p.Description, style.Style{FG: pal.FGSecondary.ToStyleColor(), TextWrap: style.WrapTruncate})
	}
	header := matrix.Col(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: !p.Disabled,
			TestID:    testIDWithSuffix(p.TestID, "trigger"),
			Style: style.Style{
				Width:    style.Pct(100),
				NoShrink: true,
			},
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					toggle()
				},
				OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) { setHovered(true) },
				OnMouseLeave: func(_ *matrix.SyntheticMouseEvent) { setHovered(false) },
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					if ev.Key == term.KeyEnter || ev.Key == term.KeySpace {
						ev.StopPropagation()
						toggle()
					}
				},
			},
		},
		matrix.Text(p.Label, style.Style{FG: fgOK.ToStyleColor(), Attrs: attrs, TextWrap: style.WrapTruncate}),
		desc,
	)

	var nodes []matrix.Node
	nodes = append(nodes, header)
	if frac > 0 {
		var bodyNodes []matrix.Node
		if p.Divider {
			bodyNodes = append(bodyNodes, Divider(DividerProps{Glass: p.Glass}))
		}
		bodyNodes = append(bodyNodes, cp.children...)
		body := matrix.Col(
			matrix.HostProps{
				Style:    style.Style{Padding: style.PadTRBL(1, 0, 0, 0), Gap: 1, Width: style.Pct(100), NoShrink: true},
				OnLayout: func(r term.Rect) { naturalH.Current = r.H },
			},
			bodyNodes...,
		)
		if frac < 1 {
			rows := int(math.Round(frac * float64(naturalH.Current)))
			body = matrix.Box(
				matrix.HostProps{Style: style.Style{Height: style.Cells(rows), Overflow: style.OverflowHidden, Width: style.Pct(100), NoShrink: true}},
				body,
			)
		}
		nodes = append(nodes, body)
	}

	wDim := p.Width
	if wDim.IsAuto() {
		wDim = style.Pct(100)
	}

	framed := !p.Borderless && (p.Elevation != 0 || p.Flat || p.Glass || p.Tinted)
	if !framed {
		return matrix.Col(
			matrix.HostProps{TestID: p.TestID, Style: style.Style{Width: wDim, NoShrink: true}},
			nodes...,
		)
	}
	return Surface(
		SurfaceProps{
			Elevation:     p.Elevation,
			Glass:         p.Glass,
			Tinted:        p.Tinted,
			Rounded:       p.Rounded,
			Color:         p.Color,
			Focused:       focus.Focused,
			Width:         wDim,
			Padding:       style.PadXY(2, 0),
			FlexDirection: style.Column,
			NoShrink:      true,
			TestID:        p.TestID,
		},
		nodes...,
	)
}

// CollapseGroupProps configures a group of coordinated [Collapse] sections.
type CollapseGroupProps struct {
	Accordion      bool
	OpenIDs        []string
	DefaultOpenIDs []string
	Gap            int
	TestID         string
	OnChange       func([]string)

	// segmented separates sections with flat hairlines and no gap (Accordion).
	segmented bool
}

type collapseGroupComponentProps struct {
	props    CollapseGroupProps
	children []matrix.Node
}

// CollapseGroup coordinates open state across child [Collapse] items, supporting
// single-open accordion mode when Accordion is true.
func CollapseGroup(props CollapseGroupProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(collapseGroupComponent, collapseGroupComponentProps{
		props:    props,
		children: children,
	})
}

func collapseGroupComponent(c *matrix.Ctx, cgp collapseGroupComponentProps) matrix.Node {
	p := cgp.props
	init := p.DefaultOpenIDs
	if len(p.OpenIDs) > 0 {
		init = p.OpenIDs
	}
	openState, setOpenState := matrix.UseState(c, slices.Clone(init))
	curOpen := openState
	if p.OpenIDs != nil {
		curOpen = p.OpenIDs
	}

	handle := &collapseGroupHandle{
		accordion: p.Accordion,
		openIDs:   curOpen,
		isOpen: func(id string) bool {
			return slices.Contains(curOpen, id)
		},
		toggle: func(id string) {
			var next []string
			if slices.Contains(curOpen, id) {
				for _, x := range curOpen {
					if x != id {
						next = append(next, x)
					}
				}
			} else if p.Accordion {
				next = []string{id}
			} else {
				next = append(slices.Clone(curOpen), id)
			}
			if p.OpenIDs == nil {
				setOpenState(next)
			}
			if p.OnChange != nil {
				p.OnChange(next)
			}
		},
	}

	gap := p.Gap
	if gap == 0 {
		gap = 1
	}
	children := cgp.children
	if p.segmented {
		gap = 0
		children = make([]matrix.Node, 0, 2*len(cgp.children))
		for i, ch := range cgp.children {
			if i > 0 {
				children = append(children, Divider(DividerProps{}))
			}
			children = append(children, ch)
		}
	}

	return matrix.Provider(
		collapseGroupContext,
		handle,
		matrix.Col(
			matrix.HostProps{TestID: p.TestID, Style: style.Style{Gap: gap, Width: style.Pct(100)}},
			children...,
		),
	)
}

// AccordionItem defines one entry in a convenience [Accordion].
type AccordionItem struct {
	ID          string
	Label       string
	Description string
	Disabled    bool
	Content     matrix.Node
}

// AccordionProps configures a single-open [Accordion] built atop [CollapseGroup].
type AccordionProps struct {
	Items []AccordionItem
	// OpenID is the item open when the accordion mounts ("" for none). Changing it later
	// opens that item instead. Clicks open and close items too and are reported through
	// OnChange; a parent that feeds OnChange back into OpenID keeps the two in step.
	OpenID string
	// Elevation of the accordion container (default 0: a flat outlined panel, as the
	// reference NeoAccordion).
	Elevation int
	// Divider draws a hairline between each item's trigger and its content.
	Divider  bool
	Glass    bool
	Rounded  Radius
	TestID   string
	OnChange func(string)
}

// Accordion renders a mutually exclusive collapsible stack from Items inside one
// outlined panel, items separated by hairlines (reference NeoAccordion, segmented).
func Accordion(props AccordionProps) matrix.Node {
	return matrix.FC(accordionComponent, props)
}

func accordionComponent(c *matrix.Ctx, props AccordionProps) matrix.Node {
	// The open item is the accordion's own state: taken from OpenID at mount and whenever
	// OpenID changes, and set by clicks. The group shows exactly that item.
	openID, setOpenID := matrix.UseState(c, props.OpenID)
	prevProp := matrix.UseRef(c, props.OpenID)
	if props.OpenID != prevProp.Current {
		prevProp.Current = props.OpenID
		openID = props.OpenID
		setOpenID(props.OpenID)
	}
	openIDs := []string{} // not nil: none open is a value the group shows, too
	if openID != "" {
		openIDs = []string{openID}
	}
	children := make([]matrix.Node, 0, len(props.Items))
	for _, item := range props.Items {
		it := item
		children = append(children, Collapse(CollapseProps{
			ID:          it.ID,
			Label:       it.Label,
			Description: it.Description,
			Disabled:    it.Disabled,
			Divider:     props.Divider,
			Glass:       props.Glass,
			Borderless:  true,
			TestID:      testIDWithSuffix(props.TestID, it.ID),
		}, it.Content).(*matrix.Element).WithKey("acc-"+it.ID))
	}
	group := CollapseGroup(CollapseGroupProps{
		Accordion: true,
		OpenIDs:   openIDs,
		segmented: true,
		OnChange: func(ids []string) {
			next := ""
			if len(ids) > 0 {
				next = ids[0]
			}
			setOpenID(next)
			if props.OnChange != nil {
				props.OnChange(next)
			}
		},
	}, children...)
	// Reference padding 0.5rem 1.25rem: the frame row covers the block padding and two
	// columns (plus the half-cell box inset) the inline padding.
	return Surface(
		SurfaceProps{
			Elevation:     props.Elevation,
			Glass:         props.Glass,
			Rounded:       props.Rounded,
			Width:         style.Pct(100),
			Padding:       style.PadXY(2, 0),
			FlexDirection: style.Column,
			NoShrink:      true,
			TestID:        props.TestID,
		},
		group,
	)
}
