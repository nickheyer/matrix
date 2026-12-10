package router

import (
	"sync/atomic"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

var nextRouterToken atomic.Uint64

// Route declares a screen, layout, redirect, or nested route group within a [Router].
type Route struct {
	Path        string
	Name        string
	Title       string
	Component   func(c *matrix.Ctx) matrix.Node
	Redirect    string
	KeepAlive   bool
	Guard       GuardFunc
	BeforeLeave GuardFunc
	Meta        map[string]any
	Children    []Route
}

// RouterProps configures a declarative multi-screen [Router].
type RouterProps struct {
	// Routes is the route table. It is compiled when it changes: passing the same slice
	// again (a package variable, a memoized value) costs nothing, and a table built anew by
	// every render is compiled again only when its paths differ. A slice that is passed
	// again must not have been modified in place.
	Routes         []Route
	InitialPath    string
	InitialHistory *Snapshot
	History        *History
	NotFound       func(c *matrix.Ctx) matrix.Node
	FallbackTitle  string
	// EnableHistoryKeys binds Alt+Left and Alt+Right to Back and Forward. The focused element
	// sees keys first: a text input that moves by words on Alt+arrows keeps them while it has
	// the focus. Capture the keys with matrix.UseKeyCapture where history should win.
	EnableHistoryKeys bool
	OnNavigate        func(from, to Location)
	OnBlocked         func(reason string, to Location)
	// MaxKeepAlive bounds how many instances of KeepAlive routes each Outlet level keeps
	// mounted, the visible one included; the least recently shown instance is discarded
	// first. Zero uses [DefaultMaxKeepAlive]; a negative value removes the bound.
	MaxKeepAlive int
}

// DefaultMaxKeepAlive is the per-Outlet bound on kept-alive route instances used when
// [RouterProps.MaxKeepAlive] is zero.
const DefaultMaxKeepAlive = 10

// RouterContext distributes the active [*RouterHandle] throughout the [Router] component subtree.
var RouterContext = matrix.NewContext("Router", defaultRouterHandle())

type routeBranchState struct {
	matches        []compiledMatch
	depth          int
	location       Location
	params         Params
	childKeepAlive *keepAliveScope
	keep           keepAlivePolicy
}

var routeBranchContext = matrix.NewContext[*routeBranchState]("RouteBranch", nil)

// historyContext carries the router's History, whose identity is stable, so navigation helpers
// can reach it without subscribing to every router state change through RouterContext.
var historyContext = matrix.NewContext[*History]("RouterHistory", nil)

// keepAlivePolicy is the router-wide KeepAlive configuration handed down to every Outlet level.
type keepAlivePolicy struct {
	// live holds the route keys of the router's current KeepAlive routes.
	live  map[string]bool
	limit int
}

type keepAliveRecord struct {
	routeKey string
	props    routeBoundaryProps
	lastUsed uint64
}

// keepAliveScope holds the kept-alive route instances of one Outlet level.
type keepAliveScope struct {
	order   []string // cache keys in first-visit order, which is also their render order
	entries map[string]*keepAliveRecord
	clock   uint64
	rev     uint64
}

// activate records cacheKey (an instance of route routeKey) as the visible instance and
// returns props stamped with a fresh revision so its boundary re-renders.
func (s *keepAliveScope) activate(cacheKey, routeKey string, props routeBoundaryProps) routeBoundaryProps {
	if s.entries == nil {
		s.entries = make(map[string]*keepAliveRecord)
	}
	s.clock++
	s.rev++
	props.rev = s.rev
	rec, ok := s.entries[cacheKey]
	if !ok {
		rec = &keepAliveRecord{routeKey: routeKey}
		s.entries[cacheKey] = rec
		s.order = append(s.order, cacheKey)
	}
	rec.props = props
	rec.lastUsed = s.clock
	return props
}

// prune discards instances of routes that are no longer KeepAlive routes of the router, then,
// while more than policy.limit instances remain, the least recently shown one other than the
// visible instance keep.
func (s *keepAliveScope) prune(policy keepAlivePolicy, keep string) {
	if len(s.order) == 0 {
		return
	}
	kept := s.order[:0]
	for _, ck := range s.order {
		rec := s.entries[ck]
		if rec == nil || (ck != keep && !policy.live[rec.routeKey]) {
			delete(s.entries, ck)
			continue
		}
		kept = append(kept, ck)
	}
	clear(s.order[len(kept):])
	s.order = kept
	for policy.limit > 0 && len(s.order) > policy.limit {
		victim := -1
		for i, ck := range s.order {
			if ck == keep {
				continue
			}
			if victim < 0 || s.entries[ck].lastUsed < s.entries[s.order[victim]].lastUsed {
				victim = i
			}
		}
		if victim < 0 {
			return
		}
		delete(s.entries, s.order[victim])
		s.order = append(s.order[:victim], s.order[victim+1:]...)
	}
}

type routeBoundaryProps struct {
	routeKey  string
	pattern   string
	depth     int
	matches   []compiledMatch
	location  Location
	params    Params
	component func(c *matrix.Ctx) matrix.Node
	notFound  func(c *matrix.Ctx) matrix.Node
	keep      keepAlivePolicy
	// rev is the KeepAlive revision of these props (0 when the route is not kept alive).
	// A hidden kept-alive instance is rendered with unchanged props and the same revision,
	// which lets its boundary skip re-rendering on navigations elsewhere.
	rev uint64
}

func routeBoundaryPropsSame(prev, next routeBoundaryProps) bool {
	return prev.rev != 0 && prev.rev == next.rev
}

// compiledRoutes is the matcher of a Router together with the route slice it was made from.
type compiledRoutes struct {
	matcher *Matcher
	first   *Route
	n       int
}

// routesIdentity identifies a route slice by its backing array and length.
func routesIdentity(routes []Route) (first *Route, n int) {
	if len(routes) == 0 {
		return nil, 0
	}
	return &routes[0], len(routes)
}

// Router mounts a declarative multi-screen router managing route matching, nested [Outlet]
// rendering, [Route.KeepAlive] state preservation, guards, history focus restoration,
// terminal window title updates, and optional Alt+Left/Alt+Right history shortcuts.
func Router(props RouterProps) matrix.Node {
	return matrix.FC(routerComponent, props)
}

func routerComponent(c *matrix.Ctx, p RouterProps) matrix.Node {
	tokenRef := matrix.UseRef(c, uint64(0))
	if tokenRef.Current == 0 {
		tokenRef.Current = nextRouterToken.Add(1)
	}
	token := tokenRef.Current

	internalHistRef := matrix.UseRef(c, (*History)(nil))
	if p.History == nil && internalHistRef.Current == nil {
		initPath := p.InitialPath
		if initPath == "" {
			initPath = "/"
		}
		h := NewHistory(initPath)
		if p.InitialHistory != nil {
			_ = h.RestoreSnapshot(*p.InitialHistory)
		}
		internalHistRef.Current = h
	}
	hist := p.History
	if hist == nil {
		hist = internalHistRef.Current
	}

	rootKeepAliveRef := matrix.UseRef(c, (*keepAliveScope)(nil))
	if rootKeepAliveRef.Current == nil {
		rootKeepAliveRef.Current = &keepAliveScope{}
	}

	services := c.Services()

	// The routes are compiled when they change, not with every render: a route table that is
	// the same slice as last time is not looked at again; one that was built anew but has the
	// same paths (the usual case - routes written out in the render function) keeps its
	// compiled patterns and only takes the new closures; any other is compiled.
	compiledRef := matrix.UseRef(c, compiledRoutes{})
	matcher := compiledRef.Current.matcher
	switch first, n := routesIdentity(p.Routes); {
	case matcher != nil && first == compiledRef.Current.first && n == compiledRef.Current.n:
	case matcher != nil && matcher.sameShape(p.Routes):
		matcher = matcher.withRoutes(p.Routes)
		compiledRef.Current = compiledRoutes{matcher: matcher, first: first, n: n}
	default:
		matcher = NewMatcher(p.Routes)
		compiledRef.Current = compiledRoutes{matcher: matcher, first: first, n: n}
	}

	enableKeysRef := matrix.UseRef(c, p.EnableHistoryKeys)
	enableKeysRef.Current = p.EnableHistoryKeys
	histRef := matrix.UseRef(c, hist)
	histRef.Current = hist

	// What this render contributes to the History is published whole, with one atomic store:
	// navigations may run on any goroutine, so they must never read values this render writes
	// without synchronization. The History's lock is taken only to bind - when the Router
	// mounts, or is given another History - not with every render.
	bindingRef := matrix.UseRef(c, (*routerBinding)(nil))
	if bindingRef.Current == nil {
		bindingRef.Current = &routerBinding{}
	}
	binding := bindingRef.Current
	st := &routerState{matcher: matcher, onNavigate: p.OnNavigate, onBlocked: p.OnBlocked}
	if services != nil {
		st.focusRead = services.ActiveFocusID
	}
	binding.state.Store(st)
	bindFn := func() { hist.bindRouter(token, binding) }
	boundRef := matrix.UseRef(c, (*History)(nil))
	if boundRef.Current != hist {
		// The first render with this History reads the entry the bind resolves (a redirect
		// or a denial of the initial location) right below.
		boundRef.Current = hist
		bindFn()
	}

	binderRef := matrix.UseRef(c, bindFn)
	binderRef.Current = bindFn

	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		curHist := hist
		curTok := token
		if binderRef.Current != nil {
			binderRef.Current()
		}
		return func() {
			curHist.unbindRouter(curTok)
		}
	}, hist, token)

	storeState := matrix.UseSyncExternalStoreWithEqual(
		c,
		hist.Subscribe,
		hist.storeSnapshot,
		historyStoreEqual,
		hist,
	)

	loc := storeState.current.Location.normalized()

	compiledMatches, matched := matcher.matchCompiled(loc.Path)
	if storeState.denied {
		// An enter guard denied the initial (or restored) location: none of its routes may
		// render, so the router shows its not-found screen with BlockedReason set.
		compiledMatches, matched = nil, false
	}
	publicMatches := make([]Match, len(compiledMatches))
	for i, cm := range compiledMatches {
		publicMatches[i] = cm.match
	}

	effectiveTitle := ""
	for i := len(compiledMatches) - 1; i >= 0; i-- {
		if compiledMatches[i].match.Title != "" {
			effectiveTitle = compiledMatches[i].match.Title
			break
		}
	}
	if effectiveTitle == "" && p.FallbackTitle != "" {
		effectiveTitle = p.FallbackTitle
	}

	lastTitleRef := matrix.UseRef(c, "")
	matrix.UseEffect(c, func() matrix.Cleanup {
		if services != nil && effectiveTitle != "" && effectiveTitle != lastTitleRef.Current {
			lastTitleRef.Current = effectiveTitle
			services.SetTitle(effectiveTitle)
		}
		return nil
	}, effectiveTitle)

	lastRestoreSeqRef := matrix.UseRef(c, uint64(0))
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		if services != nil && storeState.restoreSeq != lastRestoreSeqRef.Current {
			lastRestoreSeqRef.Current = storeState.restoreSeq
			if storeState.restoreFocus != "" {
				services.SetFocus(storeState.restoreFocus)
			}
		}
		return nil
	}, storeState.restoreSeq, storeState.restoreFocus)

	matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
		if !enableKeysRef.Current || histRef.Current == nil {
			return
		}
		if ev.Key == term.KeyLeft && ev.Mod == term.ModAlt {
			if histRef.Current.Back() {
				ev.StopPropagation()
			}
		} else if ev.Key == term.KeyRight && ev.Mod == term.ModAlt {
			if histRef.Current.Forward() {
				ev.StopPropagation()
			}
		}
	})

	handle := &RouterHandle{
		Location:      loc,
		BlockedReason: storeState.blockedReason,
		CanGoBack:     storeState.index > 0,
		CanGoForward:  storeState.index >= 0 && storeState.index < storeState.length-1,
		Matches:       publicMatches,
		Navigate:      hist.Push,
		Replace:       hist.Replace,
		Back:          hist.Back,
		Forward:       hist.Forward,
		Go:            hist.Go,
		History:       hist,
	}

	keep := keepAlivePolicy{live: matcher.keepAlive, limit: p.MaxKeepAlive}
	if keep.limit == 0 {
		keep.limit = DefaultMaxKeepAlive
	}

	var outletNode matrix.Node
	if matched && len(compiledMatches) > 0 {
		outletNode = renderRouteSlot(rootKeepAliveRef.Current, keep, compiledMatches, 0, loc, nil)
	} else {
		nf := p.NotFound
		if nf == nil {
			nf = defaultNotFoundComponent
		}
		outletNode = renderRouteSlot(rootKeepAliveRef.Current, keep, nil, 0, loc, nf)
	}

	return matrix.Provider(RouterContext, handle, matrix.Provider(historyContext, hist, outletNode))
}

// Outlet renders the next matched child route inside a parent layout [Route.Component],
// or nil when no deeper child route matches.
func Outlet(c *matrix.Ctx) matrix.Node {
	branch := matrix.UseContext(c, routeBranchContext)
	if branch == nil {
		return nil
	}
	return renderRouteSlot(branch.childKeepAlive, branch.keep, branch.matches, branch.depth+1, branch.location, nil)
}

func renderRouteSlot(
	scope *keepAliveScope,
	keep keepAlivePolicy,
	matches []compiledMatch,
	depth int,
	loc Location,
	notFound func(c *matrix.Ctx) matrix.Node,
) matrix.Node {
	var activeProps routeBoundaryProps
	activeKept := false
	hasActive := false

	if depth < len(matches) {
		cm := matches[depth]
		activeProps = routeBoundaryProps{
			routeKey:  cm.node.routeKey + "::" + cm.match.Path,
			pattern:   cm.node.fullPattern,
			depth:     depth,
			matches:   matches,
			location:  loc,
			params:    cm.allParams,
			component: cm.node.route.Component,
			keep:      keep,
		}
		hasActive = true
		if cm.node.route.KeepAlive && scope != nil {
			activeKept = true
			activeProps = scope.activate(activeProps.routeKey, cm.node.routeKey, activeProps)
		}
	} else if notFound != nil {
		activeProps = routeBoundaryProps{
			routeKey: "__not_found__",
			pattern:  "__not_found__",
			depth:    depth,
			location: loc,
			notFound: notFound,
			keep:     keep,
		}
		hasActive = true
	}

	var nodes []matrix.Node
	if scope != nil {
		visibleKey := ""
		if activeKept {
			visibleKey = activeProps.routeKey
		}
		scope.prune(keep, visibleKey)
		for _, ck := range scope.order {
			rec := scope.entries[ck]
			mode := matrix.ActivityHidden
			if ck == visibleKey {
				mode = matrix.ActivityVisible
			}
			boundary := matrix.Memo(routeBoundaryComponent, rec.props, routeBoundaryPropsSame).WithKey("route-" + ck)
			nodes = append(nodes, matrix.Activity(mode, boundary).WithKey("keepalive-"+ck))
		}
	}

	if hasActive && !activeKept {
		nodes = append(nodes, matrix.Memo(routeBoundaryComponent, activeProps, routeBoundaryPropsSame).WithKey("route-"+activeProps.routeKey))
	}

	if len(nodes) == 0 {
		return nil
	}
	return matrix.Fragment(nodes...)
}

func routeBoundaryComponent(c *matrix.Ctx, p routeBoundaryProps) matrix.Node {
	childKeepAliveRef := matrix.UseRef(c, (*keepAliveScope)(nil))
	if childKeepAliveRef.Current == nil {
		childKeepAliveRef.Current = &keepAliveScope{}
	}

	branch := &routeBranchState{
		matches:        p.matches,
		depth:          p.depth,
		location:       p.location,
		params:         p.params,
		childKeepAlive: childKeepAliveRef.Current,
		keep:           p.keep,
	}

	var child matrix.Node
	switch {
	case p.component != nil:
		child = matrix.FC0(p.component)
	case p.notFound != nil:
		child = matrix.FC0(p.notFound)
	case p.depth+1 < len(p.matches):
		child = renderRouteSlot(childKeepAliveRef.Current, p.keep, p.matches, p.depth+1, p.location, nil)
	}

	return matrix.Provider(routeBranchContext, branch, child)
}

func defaultNotFoundComponent(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	loc := UseLocation(c)
	return matrix.Box(
		matrix.HostProps{
			Style: style.Style{Padding: style.PadXY(1, 0)},
		},
		matrix.Text("404 Not Found: "+loc.Path, style.Style{FG: th.Danger, Attrs: style.AttrBold}),
	)
}
