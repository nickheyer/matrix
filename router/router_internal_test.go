package router

import (
	"testing"

	"github.com/nickheyer/matrix"
)

func memoScreen(name string) func(c *matrix.Ctx) matrix.Node {
	return func(c *matrix.Ctx) matrix.Node { return matrix.Text("SCREEN:" + name) }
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
