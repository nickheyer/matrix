package router

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// LinkProps configures a focusable, clickable declarative navigation [Link].
type LinkProps struct {
	To          string
	Label       string
	Replace     bool
	State       any
	Exact       bool
	ActiveStyle *style.Style
	Style       style.Style
	FocusID     string
	TestID      string
	Disabled    bool
	Children    []matrix.Node
	OnClick     func()
}

// Link renders a focusable and clickable navigation element that navigates via the
// ancestor [Router] on mouse click, Enter, or Space, and applies active styling when
// the current [Location] matches [LinkProps.To].
func Link(props LinkProps) matrix.Node {
	return matrix.FC(linkComponent, props)
}

func linkComponent(c *matrix.Ctx, p LinkProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	hovered, setHovered := matrix.UseState(c, false)
	hist := matrix.UseContext(c, historyContext)
	branch := matrix.UseContext(c, routeBranchContext)
	var r *Handle
	if hist == nil {
		r = UseRouter(c)
	}
	base, curLoc := routeBase(branch, hist)
	if hist == nil {
		curLoc = r.Location
		base = curLoc.Path
	}

	// Relative targets resolve against the route rendering the link (React Router semantics).
	targetLoc := resolveRouteTarget(base, curLoc, p.To)
	target := targetLoc.String()
	active := linkMatchesLocation(curLoc, targetLoc, p.Exact)

	fg := th.TextSecondary
	bg := style.NoColor
	attrs := style.AttrNone
	borderColor := th.Border

	if hovered && !p.Disabled {
		fg = th.TextPrimary
		bg = th.SurfaceHover
	}
	if active {
		fg = th.Accent
		bg = th.AccentSubtle
		attrs = style.AttrBold
	}
	if focus.Focused && !p.Disabled {
		borderColor = th.BorderFocused
		if !active {
			fg = th.Accent
			bg = th.SurfaceHover
		}
		attrs |= style.AttrUnderline
	}
	if p.Disabled {
		fg = th.TextMuted
		bg = style.NoColor
		attrs = style.AttrDim
	}

	boxStyle := p.Style
	if boxStyle.BG == style.NoColor {
		boxStyle.BG = bg
	}
	if boxStyle.FG == style.NoColor {
		boxStyle.FG = fg
	}
	if boxStyle.BorderColor == style.NoColor {
		boxStyle.BorderColor = borderColor
	}
	boxStyle.AlignSelf = boxStyle.AlignSelf.OrDefault(style.AlignStart)
	boxStyle.NoShrink = true

	// The label is drawn in the color and with the attributes the caller's Style asks for,
	// like the box around it: a Style.FG replaces the color the link's state would give it,
	// and Style.Attrs are added to what the state says (bold while active, underlined while
	// focused, dim while disabled). ActiveStyle, for the active link, has the last word.
	textFG := boxStyle.FG
	textAttrs := attrs | p.Style.Attrs
	if active && p.ActiveStyle != nil {
		if p.ActiveStyle.BG != style.NoColor {
			boxStyle.BG = p.ActiveStyle.BG
		}
		if p.ActiveStyle.FG != style.NoColor {
			boxStyle.FG = p.ActiveStyle.FG
			textFG = p.ActiveStyle.FG
		}
		if p.ActiveStyle.Attrs != style.AttrNone {
			textAttrs = p.ActiveStyle.Attrs
		}
		if p.ActiveStyle.BorderColor != style.NoColor {
			boxStyle.BorderColor = p.ActiveStyle.BorderColor
		}
	}

	trigger := func() {
		if p.Disabled {
			return
		}
		if p.OnClick != nil {
			p.OnClick()
		}
		var opts []NavOption
		if p.State != nil {
			opts = append(opts, WithState(p.State))
		}
		if hist == nil {
			if p.Replace {
				r.Replace(target, opts...)
			} else {
				r.Navigate(target, opts...)
			}
			return
		}
		if p.Replace {
			hist.Replace(target, opts...)
			return
		}
		if hist.Current().Location.Canonical() == targetLoc.Canonical() && p.State == nil {
			return
		}
		hist.Push(target, opts...)
	}

	hostProps := matrix.HostProps{
		FocusID:   focus.ID,
		Focusable: !p.Disabled,
		TestID:    p.TestID,
		Style:     boxStyle,
		Handlers: matrix.EventHandlers{
			OnClick: func(ev *matrix.SyntheticMouseEvent) {
				ev.StopPropagation()
				trigger()
			},
			OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) { setHovered(true) },
			OnMouseLeave: func(_ *matrix.SyntheticMouseEvent) { setHovered(false) },
			OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
				if ev.Key == term.KeyEnter || ev.Key == term.KeySpace {
					ev.StopPropagation()
					trigger()
				}
			},
		},
	}

	if len(p.Children) > 0 {
		return matrix.Row(hostProps, p.Children...)
	}

	label := p.Label
	if label == "" {
		label = p.To
	}
	if boxStyle.Height.Unit == style.UnitAuto {
		hostProps.Style.Height = style.Cells(1)
	}
	if boxStyle.Padding == (style.Edges{}) {
		hostProps.Style.Padding = style.PadXY(1, 0)
	}

	return matrix.Box(
		hostProps,
		matrix.Text(label, style.Style{
			FG:       textFG,
			Attrs:    textAttrs,
			TextWrap: style.WrapNone,
			NoShrink: true,
		}),
	)
}

func linkMatchesLocation(cur, target Location, exact bool) bool {
	curPath := normalizePath(cur.Path)
	targetPath := normalizePath(target.Path)

	if target.Query.Len() > 0 {
		for _, k := range target.Query.Keys() {
			if !slices.Equal(cur.Query.All(k), target.Query.All(k)) {
				return false
			}
		}
	}

	if exact || targetPath == "/" {
		return curPath == targetPath
	}
	return curPath == targetPath || strings.HasPrefix(curPath, targetPath+"/")
}

// BreadcrumbItem represents a single segment in a [Breadcrumbs] navigation trail.
type BreadcrumbItem struct {
	Label  string
	To     string
	Active bool
}

// BreadcrumbsProps configures a [Breadcrumbs] navigation trail.
// When Items is empty, crumbs are automatically derived from the matched nested routes.
type BreadcrumbsProps struct {
	Items     []BreadcrumbItem
	Separator string
	Style     style.Style
	TestID    string
}

// Breadcrumbs renders a clickable and keyboard-navigable breadcrumb trail derived either
// from explicit [BreadcrumbsProps.Items] or from the active nested route matches. Derived
// items link to each ancestor's path alone: pass Items to keep a query on the way back up.
func Breadcrumbs(props BreadcrumbsProps) matrix.Node {
	return matrix.FC(breadcrumbsComponent, props)
}

func breadcrumbsComponent(c *matrix.Ctx, p BreadcrumbsProps) matrix.Node {
	th := matrix.UseTheme(c)
	r := UseRouter(c)
	branch := matrix.UseContext(c, routeBranchContext)

	sep := p.Separator
	if sep == "" {
		sep = " / "
	}

	items := p.Items
	if len(items) == 0 {
		var matches []Match
		if branch != nil && len(branch.matches) > 0 {
			matches = make([]Match, len(branch.matches))
			for i, cm := range branch.matches {
				matches[i] = cm.match
			}
		} else {
			matches = r.Matches
		}
		items = deriveBreadcrumbs(matches)
	}

	nodes := make([]matrix.Node, 0, len(items)*2)
	for i, it := range items {
		if i > 0 {
			nodes = append(nodes, matrix.Text(sep, style.Style{
				FG:       th.TextMuted,
				TextWrap: style.WrapNone,
				NoShrink: true,
			}))
		}
		isActive := it.Active || i == len(items)-1 || it.To == ""
		if isActive {
			nodes = append(nodes, matrix.Text(it.Label, style.Style{
				FG:       th.TextPrimary,
				Attrs:    style.AttrBold,
				TextWrap: style.WrapNone,
				NoShrink: true,
			}))
			continue
		}
		nodes = append(nodes, matrix.FC(breadcrumbCrumbComponent, breadcrumbCrumbProps{
			label: it.Label,
			to:    it.To,
		}).WithKey(fmt.Sprintf("crumb-%d-%s", i, it.To)))
	}

	rowStyle := p.Style
	if rowStyle.Height.Unit == style.UnitAuto {
		rowStyle.Height = style.Cells(1)
	}
	rowStyle.NoShrink = true
	rowStyle.AlignSelf = rowStyle.AlignSelf.OrDefault(style.AlignStart)

	return matrix.Row(
		matrix.HostProps{
			TestID: p.TestID,
			Style:  rowStyle,
		},
		nodes...,
	)
}

type breadcrumbCrumbProps struct {
	label string
	to    string
}

func breadcrumbCrumbComponent(c *matrix.Ctx, p breadcrumbCrumbProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{})
	hovered, setHovered := matrix.UseState(c, false)
	nav := UseNavigate(c)

	fg := th.Accent
	attrs := style.AttrNone
	if hovered || focus.Focused {
		attrs |= style.AttrUnderline
		if focus.Focused {
			attrs |= style.AttrBold
		}
	}

	trigger := func() {
		if p.to != "" {
			nav(p.to)
		}
	}

	return matrix.Box(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: true,
			Style: style.Style{
				Height:    style.Cells(1),
				NoShrink:  true,
				AlignSelf: style.AlignStart,
			},
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					trigger()
				},
				OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) { setHovered(true) },
				OnMouseLeave: func(_ *matrix.SyntheticMouseEvent) { setHovered(false) },
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					if ev.Key == term.KeyEnter || ev.Key == term.KeySpace {
						ev.StopPropagation()
						trigger()
					}
				},
			},
		},
		matrix.Text(p.label, style.Style{
			FG:       fg,
			Attrs:    attrs,
			TextWrap: style.WrapNone,
			NoShrink: true,
		}),
	)
}

func deriveBreadcrumbs(matches []Match) []BreadcrumbItem {
	if len(matches) == 0 {
		return nil
	}
	items := make([]BreadcrumbItem, 0, len(matches))
	for _, m := range matches {
		label := breadcrumbLabel(m)
		if label == "" {
			continue
		}
		target := normalizePath(m.Path)
		if n := len(items); n > 0 && items[n-1].To == target && items[n-1].Label == label {
			continue
		}
		items = append(items, BreadcrumbItem{
			Label: label,
			To:    target,
		})
	}
	if len(items) > 0 {
		items[len(items)-1].Active = true
	}
	return items
}

func breadcrumbLabel(m Match) string {
	if m.Meta != nil {
		if fn, ok := m.Meta["breadcrumb"].(func(Params) string); ok && fn != nil {
			if lbl := fn(m.Params); lbl != "" {
				return lbl
			}
		}
		if lbl, ok := m.Meta["breadcrumb"].(string); ok && lbl != "" {
			return lbl
		}
	}
	if m.Title != "" {
		return m.Title
	}
	if m.Name != "" {
		return m.Name
	}
	if m.Path == "/" {
		return "Home"
	}
	segs := splitPathSegments(m.Path)
	if len(segs) == 0 {
		return "Home"
	}
	return decodePathSegment(segs[len(segs)-1])
}

// TabRoute defines a single tab entry synced with a route target inside [TabBar].
type TabRoute struct {
	To    string
	Label string
	Badge string
	Exact bool
}

// TabProps configures a [TabBar] wrapping [ui.Tabs] with automatic route sync.
type TabProps struct {
	Tabs     []TabRoute
	Replace  bool
	Style    style.Style
	TestID   string
	OnChange func(to string)
}

// TabBar renders an interactive [ui.Tabs] strip whose active tab stays synchronized
// with the current [Router] location and whose tab selections trigger route navigation.
func TabBar(props TabProps) matrix.Node {
	return matrix.FC(tabRouterComponent, props)
}

func tabRouterComponent(c *matrix.Ctx, p TabProps) matrix.Node {
	th := matrix.UseTheme(c)
	r := UseRouter(c)
	hist := matrix.UseContext(c, historyContext)
	branch := matrix.UseContext(c, routeBranchContext)
	base, loc := routeBase(branch, hist)
	if hist == nil {
		loc = r.Location
		base = loc.Path
	}

	activeID := ""
	bestLen := -1
	bestExact := false
	bestQuery := -1

	for _, tab := range p.Tabs {
		target := resolveRouteTarget(base, loc, tab.To)
		if !linkMatchesLocation(loc, target, tab.Exact) {
			continue
		}
		exact := normalizePath(loc.Path) == normalizePath(target.Path)
		tLen := len(normalizePath(target.Path))
		tQuery := target.Query.Len()
		if bestLen < 0 || (exact && !bestExact) ||
			(exact == bestExact && tLen > bestLen) ||
			(exact == bestExact && tLen == bestLen && tQuery > bestQuery) {
			activeID = tab.To
			bestLen = tLen
			bestExact = exact
			bestQuery = tQuery
		}
	}

	tabNodes := make([]matrix.Node, 0, len(p.Tabs))
	for _, it := range p.Tabs {
		tab := it
		isActive := tab.To == activeID
		fg := th.TextMuted
		bg := th.Surface
		attrs := style.AttrNone
		if isActive {
			fg = th.Accent
			bg = th.SurfaceElevated
			attrs = style.AttrBold
		}
		lbl := tab.Label
		if tab.Badge != "" {
			lbl = fmt.Sprintf("%s (%s)", tab.Label, tab.Badge)
		}
		tabNodes = append(tabNodes, matrix.Box(
			matrix.HostProps{
				TestID: "tab-" + tab.To,
				Style:  style.Style{BG: bg, Padding: style.PadXY(1, 0), Height: style.Cells(1), NoShrink: true},
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						target := resolveRouteTarget(base, loc, tab.To)
						if p.Replace {
							r.Replace(target.String())
						} else if r.Location.Canonical() != target.Canonical() {
							r.Navigate(target.String())
						}
						if p.OnChange != nil {
							p.OnChange(tab.To)
						}
					},
				},
			},
			matrix.Text(lbl, style.Style{FG: fg, Attrs: attrs, TextWrap: style.WrapNone}),
		).WithKey("tab-"+tab.To))
	}

	boxStyle := p.Style
	boxStyle.NoShrink = true
	boxStyle.FlexDirection = style.Row
	if boxStyle.Gap == 0 {
		boxStyle.Gap = 1
	}

	return matrix.Row(
		matrix.HostProps{
			TestID: p.TestID,
			Style:  boxStyle,
		},
		tabNodes...,
	)
}
