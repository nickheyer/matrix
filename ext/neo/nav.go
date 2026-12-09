package neo

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// TabItem defines a single tab and optional content panel inside [Tabs].
type TabItem struct {
	ID       string
	Label    string
	Icon     string
	Badge    string
	Closable bool
	Disabled bool
	Content  matrix.Node
}

// TabsProps configures a morphonic [Tabs] bar.
//
// The defaults follow the reference NeoTabs: the tabs sit in a raised (+3) button-group
// bar, the active tab is marked by a recessed (-2) slide well, and labels keep the text
// colour (the active and hovered labels use the highlight colour). Pill swaps the well
// for a flat neutral capsule; Line underlines the active label instead.
type TabsProps struct {
	Items           []TabItem
	ActiveID        string
	DefaultActiveID string
	// Pill marks the active tab with a flat neutral capsule (reference `pill`).
	Pill *bool
	// Line underlines the active label in the primary colour (reference `line`).
	Line bool
	// Elevation is the active tab's slide elevation (default: -2, or |TrackElevation|
	// when the track is recessed).
	Elevation int
	// TrackElevation is the tab bar's elevation (default +3).
	TrackElevation int
	Glass          bool
	Tinted         bool
	Color          ColorRole
	Rounded        Radius
	Closable       bool
	// NoDim keeps inactive labels at full strength while the bar is hovered
	// (reference `dim` defaults to true).
	NoDim     bool
	ShowPanel *bool
	FocusID   string
	TestID    string
	Style     style.Style
	OnChange  func(string)
	OnClose   func(string)
}

// Tabs renders a morphonic tab bar with a recessed active slide (or pill / underline),
// keyboard Left/Right switching, optional close actions, and automatic active panel display.
func Tabs(props TabsProps) matrix.Node {
	return matrix.FC(tabsComponent, props)
}

// secondaryBG returns the reference --neo-background-color-secondary (hover variant when
// hover): the page colour mixed 5% (8%) toward black in light mode, toward white in dark.
func secondaryBG(pal *Palette, hover bool) OKLCHColor {
	amt := 0.05
	if hover {
		amt = 0.08
	}
	if pal.Mode == ModeDark {
		return MixSRGB(pal.BG, White, amt)
	}
	return MixSRGB(pal.BG, Black, amt)
}

func tabsComponent(c *matrix.Ctx, p TabsProps) matrix.Node {
	th := UseTheme(c)
	pal := th.Palette
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	barHovered, setBarHovered := matrix.UseState(c, false)
	hoverTab, setHoverTab := matrix.UseState(c, "")

	initActive := p.ActiveID
	if initActive == "" {
		initActive = p.DefaultActiveID
	}
	if initActive == "" && len(p.Items) > 0 {
		initActive = p.Items[0].ID
	}
	activeState, setActiveState := matrix.UseState(c, initActive)
	prevProp := matrix.UseRef(c, p.ActiveID)
	if p.ActiveID != prevProp.Current {
		prevProp.Current = p.ActiveID
		if p.ActiveID != "" {
			activeState = p.ActiveID
			setActiveState(p.ActiveID)
		}
	}
	curActive := activeState
	if p.ActiveID != "" {
		curActive = p.ActiveID
	}

	pill := p.Pill != nil && *p.Pill && !p.Line
	trackElev := p.TrackElevation
	if trackElev == 0 {
		trackElev = DefaultElevation
	}
	slideElev := p.Elevation
	if slideElev == 0 {
		// getDefaultSlideElevation: a recessed bar raises its slide, otherwise the slide is pressed in.
		if trackElev < 0 {
			slideElev = -trackElev
		} else {
			slideElev = DefaultPressedElevation
		}
	}

	selectTab := func(id string) {
		for _, it := range p.Items {
			if it.ID == id && it.Disabled {
				return
			}
		}
		setActiveState(id)
		if p.OnChange != nil {
			p.OnChange(id)
		}
	}

	moveTab := func(delta int) {
		if len(p.Items) == 0 {
			return
		}
		curIdx := 0
		for i, it := range p.Items {
			if it.ID == curActive {
				curIdx = i
				break
			}
		}
		for step := 1; step <= len(p.Items); step++ {
			nextIdx := (curIdx + delta*step + len(p.Items)*len(p.Items)) % len(p.Items)
			if !p.Items[nextIdx].Disabled {
				selectTab(p.Items[nextIdx].ID)
				return
			}
		}
	}

	baseFG := pal.FG
	if p.Color != ColorDefault {
		baseFG = pal.RoleColor(p.Color)
	}
	highlightFG := pal.FGHighlight
	if p.Color != ColorDefault {
		highlightFG = baseFG.DeltaL(pal.FGHighlight.L - pal.FG.L)
	}

	tabNodes := make([]matrix.Node, 0, len(p.Items))
	var activeContent matrix.Node
	hasContent := false
	for _, item := range p.Items {
		it := item
		if it.Content != nil {
			hasContent = true
		}
		isActive := it.ID == curActive
		if isActive {
			activeContent = it.Content
		}
		isHovered := hoverTab == it.ID

		fgOK := baseFG
		switch {
		case it.Disabled:
			fgOK = pal.FGDisabled.BlendOver(pal.BG)
		case isActive || isHovered:
			fgOK = highlightFG
		case barHovered && !p.NoDim:
			// Reference `dim`: inactive, un-hovered tabs fade to 60% while the bar is hovered.
			fgOK = baseFG.WithAlpha(0.6).BlendOver(pal.BG)
		}
		attrs := style.AttrNone
		labelStyle := style.Style{FG: fgOK.ToStyleColor(), TextWrap: style.WrapNone, NoShrink: true}
		if p.Line && isActive {
			// The reference 2px primary line under the active tab, as a coloured underline.
			attrs |= style.AttrUnderline
			labelStyle.UnderlineColor = pal.Primary.ToStyleColor()
		}
		labelStyle.Attrs = attrs

		labelText := it.Label
		if it.Icon != "" {
			labelText = it.Icon + " " + labelText
		}
		if it.Badge != "" {
			labelText += " (" + it.Badge + ")"
		}

		var closeBtn matrix.Node
		if (p.Closable || it.Closable) && !it.Disabled {
			// Reference .neo-tab-close: the icon shows on the active or hovered tab only
			// (it stays clickable), in the text colour, turning to the close colour on hover.
			glyph := IconGlyph(IconClose)
			if !isActive && !isHovered {
				glyph = spaces(term.StringWidth(glyph))
			}
			closeBtn = matrix.TextProps(glyph, matrix.HostProps{
				TestID: testIDWithSuffix(p.TestID, "close-"+it.ID),
				Style:  style.Style{FG: fgOK.ToStyleColor(), TextWrap: style.WrapNone, NoShrink: true},
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if p.OnClose != nil {
							p.OnClose(it.ID)
						}
					},
				},
			})
		}

		label := matrix.Text(labelText, labelStyle)
		handlers := matrix.EventHandlers{
			OnClick: func(ev *matrix.SyntheticMouseEvent) {
				ev.StopPropagation()
				selectTab(it.ID)
			},
			OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) { setHoverTab(it.ID) },
			OnMouseLeave: func(_ *matrix.SyntheticMouseEvent) {
				if hoverTab == it.ID {
					setHoverTab("")
				}
			},
		}
		tabID := testIDWithSuffix(p.TestID, "tab-"+it.ID)

		var tabNode matrix.Node
		switch {
		case isActive && !pill && !p.Line:
			// Slide well: a recessed 3-row capsule with the tab's own footprint.
			tabNode = Surface(
				SurfaceProps{
					Elevation:     slideElev,
					Glass:         p.Glass,
					Rounded:       p.Rounded,
					Focused:       focus.Focused,
					Height:        style.Cells(3),
					Padding:       style.PadXY(1, 0),
					Gap:           1,
					FlexDirection: style.Row,
					AlignItems:    style.AlignCenter,
					NoShrink:      true,
					TestID:        tabID,
					Handlers:      handlers,
				},
				label,
				closeBtn,
			)
		case isActive && pill:
			// Pill: a flat neutral capsule (background-color-secondary) on the middle row.
			bg := secondaryBG(&pal, barHovered)
			tabNode = matrix.Box(
				matrix.HostProps{
					TestID:   tabID,
					Style:    style.Style{FlexDirection: style.Row, Height: style.Cells(3), Padding: style.PadXY(1, 0), AlignItems: style.AlignCenter, NoShrink: true},
					Handlers: handlers,
				},
				Surface(
					SurfaceProps{
						Filled:        true,
						Borderless:    true,
						CustomBG:      &bg,
						Rounded:       RadiusPill,
						Focused:       focus.Focused,
						Height:        style.Cells(1),
						Padding:       style.PadXY(1, 0),
						Gap:           1,
						FlexDirection: style.Row,
						AlignItems:    style.AlignCenter,
						NoShrink:      true,
					},
					label,
					closeBtn,
				),
			)
		default:
			// Transparent tab with the same footprint as the active slide (frame column +
			// 1 cell padding on each side), label on the middle row.
			tabNode = matrix.Box(
				matrix.HostProps{
					TestID:   tabID,
					Style:    style.Style{FlexDirection: style.Row, Height: style.Cells(3), Padding: style.PadXY(2, 0), Gap: 1, AlignItems: style.AlignCenter, NoShrink: true},
					Handlers: handlers,
				},
				label,
				closeBtn,
			)
		}
		tabNodes = append(tabNodes, tabNode.(*matrix.Element).WithKey("tab-"+it.ID))
	}

	trackVis := SurfaceVisual{
		Elevation:  trackElev,
		Glass:      p.Glass,
		Tinted:     p.Tinted,
		Rounded:    groupRadius(p.Rounded),
		Color:      p.Color,
		RenderMode: th.RenderMode,
	}
	trackStyle := p.Style
	trackStyle.Padding = style.PadXY(1, 0)
	trackStyle.Gap = 1
	trackStyle.FlexDirection = style.Row
	track := groupBar(th, trackVis, trackStyle, matrix.HostProps{
		FocusID:   focus.ID,
		Focusable: true,
		TestID:    p.TestID,
		Handlers: matrix.EventHandlers{
			OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) { setBarHovered(true) },
			OnMouseLeave: func(_ *matrix.SyntheticMouseEvent) {
				setBarHovered(false)
				setHoverTab("")
			},
			OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
				switch ev.Key {
				case term.KeyLeft:
					ev.StopPropagation()
					moveTab(-1)
				case term.KeyRight:
					ev.StopPropagation()
					moveTab(1)
				}
			},
		},
	}, false, tabNodes)

	showPanel := (p.ShowPanel == nil && hasContent) || (p.ShowPanel != nil && *p.ShowPanel)
	if !showPanel || activeContent == nil {
		return track
	}

	return matrix.Col(
		matrix.HostProps{Style: style.Style{Gap: 1, Width: style.Pct(100)}},
		track,
		// Reference NeoTabsCard: a card that inherits the tab bar's elevation.
		TabPanel(TabPanelProps{ID: curActive, ActiveID: curActive, Elevation: trackElev, Glass: p.Glass, Rounded: p.Rounded}, activeContent),
	)
}

// TabPanelProps configures a conditional [TabPanel] container.
type TabPanelProps struct {
	ID        string
	ActiveID  string
	Elevation int
	Flat      bool
	Glass     bool
	Rounded   Radius
	Padding   style.Edges
	TestID    string
}

type tabPanelComponentProps struct {
	props    TabPanelProps
	children []matrix.Node
}

// TabPanel renders children inside a morphonic card surface (reference NeoTabsCard:
// card elevation +3 and card padding by default) when ID matches ActiveID (or
// unconditionally when ActiveID is empty).
func TabPanel(props TabPanelProps, children ...matrix.Node) matrix.Node {
	if props.ActiveID != "" && props.ID != props.ActiveID {
		return nil
	}
	return matrix.FC(tabPanelComponent, tabPanelComponentProps{
		props:    props,
		children: children,
	})
}

func tabPanelComponent(c *matrix.Ctx, tp tabPanelComponentProps) matrix.Node {
	p := tp.props
	elev := p.Elevation
	if elev == 0 && !p.Flat {
		elev = DefaultElevation
	}
	pad := p.Padding
	if pad == (style.Edges{}) {
		pad = DefaultCardPadding
	}
	return Surface(
		SurfaceProps{
			Elevation:     elev,
			Glass:         p.Glass,
			Rounded:       p.Rounded,
			Padding:       pad,
			FlexDirection: style.Column,
			Width:         style.Pct(100),
			NoShrink:      true,
			TestID:        p.TestID,
		},
		tp.children...,
	)
}
