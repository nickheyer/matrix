package router_test

import (
	"testing"

	"github.com/nickheyer/matrix/ext/router"
)

// A layout route's Params are the parameters of its own segments. A child that uses the same
// parameter name further down the path does not replace the parent's value in the parent's
// match (it does in the child's own, where the nearest one wins).
func TestParentParamsAreNotOverwrittenByChildParamsOfTheSameName(t *testing.T) {
	m := router.NewMatcher([]router.Route{
		{Path: "/users/:id", Name: "user", Component: testDummy, Children: []router.Route{
			{Path: "posts/:id", Name: "post", Component: testDummy, Children: []router.Route{
				{Path: "comments/:cid", Name: "comment", Component: testDummy},
			}},
			{Path: "files/*id", Name: "files", Component: testDummy},
		}},
	})
	ms, ok := m.Match("/users/alice/posts/42/comments/7")
	if !ok || len(ms) != 3 {
		t.Fatalf("Match = %v, %v", ms, ok)
	}
	if got := ms[0].Params.Get("id"); got != "alice" {
		t.Errorf("the user layout's id = %q, want alice (the post's id leaked into the parent)", got)
	}
	if ms[0].Params.Has("cid") {
		t.Errorf("the user layout has the comment's parameter")
	}
	if got := ms[1].Params.Get("id"); got != "42" {
		t.Errorf("the post route's id = %q, want 42 (its own, nearer one)", got)
	}
	if ms[1].Params.Has("cid") {
		t.Errorf("the post layout has the comment's parameter")
	}
	leaf := ms[2].Params
	if leaf.Get("id") != "42" || leaf.Get("cid") != "7" {
		t.Errorf("the leaf's params = %v, want id=42 cid=7", leaf.Map())
	}

	// The same with a wildcard of the parent's parameter name.
	ms, ok = m.Match("/users/bob/files/a/b.txt")
	if !ok || len(ms) != 2 {
		t.Fatalf("Match = %v, %v", ms, ok)
	}
	if got := ms[0].Params.Get("id"); got != "bob" {
		t.Errorf("the user layout's id = %q, want bob", got)
	}
	if got := ms[1].Params.Get("id"); got != "a/b.txt" {
		t.Errorf("the files route's id = %q, want a/b.txt", got)
	}
}

// Redirect targets are interpolated without changing what kind of target they are: a
// relative target stays relative to the redirecting route's path, and an unnamed wildcard is
// filled in like a named one.
func TestRedirectInterpolationKeepsRelativeTargetsAndUnnamedWildcards(t *testing.T) {
	routes := []router.Route{
		{Path: "/", Component: testDummy},
		{Path: "/team/:team/old/:id", Redirect: "../../new/:id"},
		{Path: "/team/:team/new/:id", Name: "new", Component: testDummy},
		{Path: "/team/:team/alias/:id", Redirect: "../../new/:id?from=alias"},
		{Path: "/docs/:page", Redirect: "v2/:page"},
		{Path: "/docs/:page/v2/:page2", Name: "docs-v2", Component: testDummy},
		{Path: "/legacy/*", Redirect: "/archive/*"},
		{Path: "/archive/*", Name: "archive", Component: testDummy},
		{Path: "/mirror/*", Redirect: "../../../copy/*"},
		{Path: "/copy/*", Name: "copy", Component: testDummy},
		{Path: "/opt/:a/:b?", Redirect: "/team/:a/new/:b?"},
		{Path: "/team/:team/new", Name: "new-index", Component: testDummy},
	}
	for _, tc := range []struct{ from, want string }{
		{"/team/red/old/7", "/team/red/new/7"},
		{"/team/red/alias/7", "/team/red/new/7?from=alias"},
		{"/docs/intro", "/docs/intro/v2/intro"},
		{"/legacy/a/b%20c", "/archive/a/b%20c"},
		{"/legacy", "/archive"},
		{"/mirror/x/y", "/copy/x/y"},
		{"/opt/red/9", "/team/red/new/9"},
		{"/opt/red", "/team/red/new"},
	} {
		h := router.NewHistory("/", router.WithRoutes(routes))
		h.Push(tc.from)
		if got := h.Current().Location.String(); got != tc.want {
			t.Errorf("redirect from %s landed on %s, want %s", tc.from, got, tc.want)
		}
	}
}
