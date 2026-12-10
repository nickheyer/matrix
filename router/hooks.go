package router

import (
	"strings"

	"github.com/nickheyer/matrix"
)

// RouterHandle exposes the active location, navigation history controls, matched route
// chain, and latest guard denial reason to components inside a [Router].
type RouterHandle struct {
	Location      Location
	BlockedReason string
	CanGoBack     bool
	CanGoForward  bool
	Matches       []Match
	Navigate      func(to string, opts ...NavOption)
	Replace       func(to string, opts ...NavOption)
	Back          func() bool
	Forward       func() bool
	Go            func(delta int) bool
	History       *History
}

func defaultRouterHandle() *RouterHandle {
	return &RouterHandle{
		Location: ParseLocation("/"),
		Navigate: func(string, ...NavOption) {},
		Replace:  func(string, ...NavOption) {},
		Back:     func() bool { return false },
		Forward:  func() bool { return false },
		Go:       func(int) bool { return false },
	}
}

// UseRouter subscribes to the nearest ancestor [Router] and returns its live [*RouterHandle].
func UseRouter(c *matrix.Ctx) *RouterHandle {
	h := matrix.UseContext(c, RouterContext)
	if h == nil {
		return defaultRouterHandle()
	}
	return h
}

// UseLocation returns the active [Location] for the current route context.
// Inside a [Route.KeepAlive] subtree that is currently hidden, it preserves the route's
// last active location until the route becomes visible again.
func UseLocation(c *matrix.Ctx) Location {
	if branch := matrix.UseContext(c, routeBranchContext); branch != nil {
		return branch.location
	}
	return UseRouter(c).Location
}

// UseParams returns the accumulated path [Params] matched up to the current route.
func UseParams(c *matrix.Ctx) Params {
	if branch := matrix.UseContext(c, routeBranchContext); branch != nil {
		return branch.params
	}
	return Params{}
}

// UseQuery returns the parsed [QueryParams] for the current [Location].
func UseQuery(c *matrix.Ctx) QueryParams {
	return UseLocation(c).Query
}

// UseMatch checks whether pattern matches the current [Location.Path] and returns the
// resulting [*Match] and match status.
func UseMatch(c *matrix.Ctx, pattern string) (*Match, bool) {
	loc := UseLocation(c)
	return MatchPath(pattern, loc.Path)
}

// UseNavigate returns a navigation function bound to the nearest ancestor [Router].
// Relative targets resolve against the path matched by the route rendering the component
// ("settings" inside a "/account" layout goes to "/account/settings" whichever child route is
// active); a query-only target ("?tab=2") keeps the current location's path.
func UseNavigate(c *matrix.Ctx) func(to string, opts ...NavOption) {
	hist := matrix.UseContext(c, historyContext)
	branch := matrix.UseContext(c, routeBranchContext)
	if hist == nil {
		return UseRouter(c).Navigate
	}
	base, cur := routeBase(branch, hist)
	return func(to string, opts ...NavOption) {
		hist.Push(resolveRouteTarget(base, cur, to).String(), opts...)
	}
}

// routeBase returns the path relative targets resolve against inside branch (the concrete path
// matched by the branch's route) and the location the branch renders. Outside any route branch
// both fall back to the history's current location.
func routeBase(branch *routeBranchState, hist *History) (base string, cur Location) {
	if branch != nil {
		cur = branch.location
		if branch.depth >= 0 && branch.depth < len(branch.matches) {
			return branch.matches[branch.depth].match.Path, cur
		}
		return cur.Path, cur
	}
	if hist != nil {
		cur = hist.Current().Location
	} else {
		cur = ParseLocation("/")
	}
	return cur.Path, cur
}

// resolveRouteTarget resolves a navigation target written inside a route: absolute targets are
// taken as is, query-only targets keep cur's path, and relative paths resolve against base.
func resolveRouteTarget(base string, cur Location, to string) Location {
	if strings.HasPrefix(strings.TrimSpace(to), "?") {
		return resolveRelativeLocation(cur.Path, to)
	}
	return resolveRelativeLocation(base, to)
}
