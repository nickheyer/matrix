package router

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/matrixtest"
)

func memoScreen(name string) func(c *matrix.Ctx) matrix.Node {
	return func(c *matrix.Ctx) matrix.Node { return matrix.Text("SCREEN:" + name) }
}

func boundMatcher(h *History) *Matcher {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if st := h.router.load(); st != nil {
		return st.matcher
	}
	return nil
}

// A route table that is the same slice from render to render is compiled once.
func TestRouterCompilesAStableRouteTableOnce(t *testing.T) {
	routes := []Route{
		{Path: "/", Component: memoScreen("home")},
		{Path: "/a/:id", Component: memoScreen("a")},
	}
	hist := NewHistory("/")
	var rerender func(func(int) int)
	var navigated []string
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		n, set := matrix.UseStateFunc(c, 0)
		rerender = set
		return Router(RouterProps{History: hist, Routes: routes, OnNavigate: func(_, to Location) {
			navigated = append(navigated, to.Path) // a new closure with every render
			_ = n
		}})
	}, 40, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	first := boundMatcher(hist)
	if first == nil {
		t.Fatal("no matcher bound")
	}
	for i := 0; i < 5; i++ {
		rerender(func(v int) int { return v + 1 })
		h.Flush()
		if got := boundMatcher(hist); got != first {
			t.Fatalf("render %d compiled the unchanged route table again", i+1)
		}
	}
	hist.Push("/a/7")
	h.Flush()
	if !h.Contains("SCREEN:a") || len(navigated) != 1 || navigated[0] != "/a/7" {
		t.Fatalf("navigation after re-renders: screen %q, OnNavigate %v", h.ScreenText(), navigated)
	}
	if got := boundMatcher(hist); got != first {
		t.Fatalf("a navigation compiled the route table again")
	}
}

// A route table written out in the render function is new with every render. Its patterns
// are compiled once and shared; its closures are the current render's.
func TestRouterReusesCompiledPatternsForARebuiltRouteTable(t *testing.T) {
	hist := NewHistory("/")
	var setAllowed func(bool)
	var rerender func(func(int) int)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		allowed, setA := matrix.UseState(c, false)
		setAllowed = setA
		_, set := matrix.UseStateFunc(c, 0)
		rerender = set
		return Router(RouterProps{History: hist, Routes: []Route{
			{Path: "/", Component: memoScreen("home")},
			{Path: "/admin/:section/*rest", Component: memoScreen("admin"), Guard: func(GuardContext) GuardResult {
				if !allowed { // the state of the render the route table was built in
					return Deny("not allowed")
				}
				return Allow()
			}},
		}})
	}, 40, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	first := boundMatcher(hist)
	rerender(func(v int) int { return v + 1 })
	h.Flush()
	second := boundMatcher(hist)
	if second == first {
		t.Fatalf("the rebuilt route table's closures were not taken")
	}
	if len(first.nodes) != 2 || len(second.nodes) != 2 || len(second.candidates) != len(first.candidates) {
		t.Fatalf("nodes %d/%d candidates %d/%d", len(first.nodes), len(second.nodes), len(first.candidates), len(second.candidates))
	}
	for i := range first.nodes {
		a, b := first.nodes[i], second.nodes[i]
		if a == b {
			t.Fatalf("node %d was changed in place under the previous matcher", i)
		}
		if len(a.segments) > 0 && &a.segments[0] != &b.segments[0] {
			t.Fatalf("route %q was compiled again for a table of the same shape", a.fullPattern)
		}
		if a.routeKey != b.routeKey || a.fullPattern != b.fullPattern || a.order != b.order {
			t.Fatalf("node %d differs: %+v / %+v", i, a, b)
		}
	}

	// The guard in force is the latest render's.
	hist.Push("/admin/users/1")
	h.Flush()
	if h.Contains("SCREEN:admin") {
		t.Fatalf("navigation was let through a guard that denies it:\n%s", h.ScreenText())
	}
	setAllowed(true)
	h.Flush()
	hist.Push("/admin/users/1")
	h.Flush()
	if !h.Contains("SCREEN:admin") {
		t.Fatalf("the guard of an earlier render is still in force:\n%s", h.ScreenText())
	}
}

// A route table of another shape is compiled: its routes match.
func TestRouterRecompilesWhenTheRouteTableChangesShape(t *testing.T) {
	hist := NewHistory("/")
	var setExtra func(int)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		extra, set := matrix.UseState(c, 0)
		setExtra = set
		routes := []Route{{Path: "/", Component: memoScreen("home")}}
		switch extra {
		case 1:
			routes = append(routes, Route{Path: "/new", Component: memoScreen("new")})
		case 2:
			routes = append(routes, Route{Path: "/renamed", Component: memoScreen("renamed")})
		case 3:
			routes = append(routes, Route{Path: "/renamed", Component: memoScreen("layout"), Children: []Route{
				{Path: "child", Component: memoScreen("child")},
			}})
		}
		return Router(RouterProps{History: hist, Routes: routes, NotFound: memoScreen("404")})
	}, 40, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	hist.Push("/new")
	h.Flush()
	if !h.Contains("SCREEN:404") {
		t.Fatalf("expected not found:\n%s", h.ScreenText())
	}
	setExtra(1) // a route added
	h.Flush()
	if !h.Contains("SCREEN:new") {
		t.Fatalf("an added route does not match:\n%s", h.ScreenText())
	}
	setExtra(2) // same count, another path
	h.Flush()
	if !h.Contains("SCREEN:404") {
		t.Fatalf("a route whose path changed still matches its old path:\n%s", h.ScreenText())
	}
	hist.Push("/renamed")
	h.Flush()
	if !h.Contains("SCREEN:renamed") {
		t.Fatalf("the renamed route does not match:\n%s", h.ScreenText())
	}
	setExtra(3) // same paths at the top, children added
	h.Flush()
	hist.Push("/renamed/child")
	h.Flush()
	if h.Contains("SCREEN:404") {
		t.Fatalf("a child route added to an existing route does not match:\n%s", h.ScreenText())
	}
}

func TestMatcherSameShape(t *testing.T) {
	base := func() []Route {
		return []Route{
			{Path: "/", Component: memoScreen("l"), Children: []Route{
				{Path: "a", Component: memoScreen("a")},
				{Path: "b/:id", Component: memoScreen("b"), KeepAlive: true},
			}},
			{Path: "/x", Redirect: "/"},
		}
	}
	m := NewMatcher(base())
	if !m.sameShape(base()) {
		t.Fatalf("an identical table is not of the same shape")
	}
	for name, change := range map[string]func(r []Route) []Route{
		"path":           func(r []Route) []Route { r[0].Children[0].Path = "z"; return r },
		"keep-alive":     func(r []Route) []Route { r[0].Children[1].KeepAlive = false; return r },
		"child removed":  func(r []Route) []Route { r[0].Children = r[0].Children[:1]; return r },
		"child added":    func(r []Route) []Route { r[0].Children = append(r[0].Children, Route{Path: "c"}); return r },
		"route removed":  func(r []Route) []Route { return r[:1] },
		"route added":    func(r []Route) []Route { return append(r, Route{Path: "/y"}) },
		"layout unmatch": func(r []Route) []Route { r[0].Component = nil; return r },
		"empty":          func(r []Route) []Route { return nil },
	} {
		if m.sameShape(change(base())) {
			t.Errorf("%s: still reported as the same shape", name)
		}
	}
	// What does not shape the matcher.
	same := base()
	same[0].Children[0].Component = memoScreen("other")
	same[0].Children[0].Title = "T"
	same[1].Redirect = "/elsewhere"
	if !m.sameShape(same) {
		t.Errorf("a change of component, title or redirect target was taken for a change of shape")
	}
	if got, ok := m.withRoutes(same).Match("/a"); !ok || got[len(got)-1].Title != "T" {
		t.Errorf("withRoutes did not take the new routes: %v %v", got, ok)
	}
	if got, _ := m.Match("/a"); got[len(got)-1].Title != "" {
		t.Errorf("withRoutes changed the matcher it was called on")
	}
	var nilM *Matcher
	if nilM.sameShape(nil) {
		t.Errorf("a nil matcher has a shape")
	}
}
