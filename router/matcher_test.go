package router_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/router"
)

func TestParamsZeroAndHelpers(t *testing.T) {
	var empty router.Params
	if empty.Get("id") != "" {
		t.Fatalf("expected empty Get, got %q", empty.Get("id"))
	}
	if empty.Has("id") {
		t.Fatal("expected Has=false on zero Params")
	}
	if _, err := empty.Int("id"); err == nil {
		t.Fatal("expected Int error on missing param")
	}
	if empty.Len() != 0 || empty.Keys() != nil || len(empty.Map()) != 0 {
		t.Fatal("expected empty Keys/Len/Map on zero Params")
	}

	m, ok := router.MatchPath("/orgs/:org/repos/:id", "/orgs/acme/repos/42")
	if !ok {
		t.Fatal("expected match")
	}
	p := m.Params
	if !p.Has("org") || p.Get("org") != "acme" {
		t.Fatalf("unexpected org param: %q", p.Get("org"))
	}
	id, err := p.Int("id")
	if err != nil || id != 42 {
		t.Fatalf("expected id=42, got %d (%v)", id, err)
	}
	keys := p.Keys()
	if len(keys) != 2 || keys[0] != "org" || keys[1] != "id" {
		t.Fatalf("unexpected ordered keys: %v", keys)
	}
	if p.Len() != 2 {
		t.Fatalf("expected Len=2, got %d", p.Len())
	}
	mp := p.Map()
	mp["org"] = "mutated"
	if p.Get("org") != "acme" {
		t.Fatal("Map() should return a defensive copy")
	}
	cp := p.Clone()
	if !p.Equal(cp) {
		t.Fatal("expected Clone().Equal() to be true")
	}

	mBad, ok := router.MatchPath("/users/:id", "/users/abc")
	if !ok {
		t.Fatal("expected match")
	}
	if _, err := mBad.Params.Int("id"); err == nil {
		t.Fatal("expected Int error for non-numeric param")
	}
	if p.Equal(mBad.Params) {
		t.Fatal("expected unequal Params")
	}
}

func TestQueryParamsAndLocation(t *testing.T) {
	var zq router.QueryParams
	if zq.Get("a") != "" || zq.Has("a") || zq.All("a") != nil || zq.Len() != 0 || zq.Encode() != "" || zq.Keys() != nil || len(zq.Values()) != 0 {
		t.Fatal("expected zero QueryParams to be safe and empty")
	}
	if _, err := zq.Int("a"); err == nil {
		t.Fatal("expected Int error on zero QueryParams")
	}
	if _, err := zq.Bool("a"); err == nil {
		t.Fatal("expected Bool error on zero QueryParams")
	}
	if zq.Default("a", "fallback") != "fallback" {
		t.Fatal("expected Default to return fallback")
	}

	loc := router.ParseLocation("users/42/?z=last&tag=go&tag=tui&page=3&verbose=true&empty=")
	if loc.Path != "/users/42" {
		t.Fatalf("expected normalized path /users/42, got %q", loc.Path)
	}
	if loc.String() != "/users/42?z=last&tag=go&tag=tui&page=3&verbose=true&empty=" {
		t.Fatalf("unexpected String(): %q", loc.String())
	}
	if loc.Canonical() != "/users/42?empty=&page=3&tag=go&tag=tui&verbose=true&z=last" {
		t.Fatalf("unexpected Canonical(): %q", loc.Canonical())
	}
	if !loc.Query.Has("empty") || loc.Query.Get("empty") != "" {
		t.Fatal("expected Has('empty')=true with empty value")
	}
	if loc.Query.Default("empty", "def") != "def" || loc.Query.Default("page", "1") != "3" {
		t.Fatal("unexpected Default behavior")
	}
	tags := loc.Query.All("tag")
	if len(tags) != 2 || tags[0] != "go" || tags[1] != "tui" {
		t.Fatalf("unexpected All('tag'): %v", tags)
	}
	tags[0] = "mutated"
	if loc.Query.All("tag")[0] != "go" {
		t.Fatal("All() should return defensive copy")
	}
	page, err := loc.Query.Int("page")
	if err != nil || page != 3 {
		t.Fatalf("expected page=3, got %d (%v)", page, err)
	}
	verbose, err := loc.Query.Bool("verbose")
	if err != nil || !verbose {
		t.Fatalf("expected verbose=true, got %v (%v)", verbose, err)
	}
	if _, err := loc.Query.Int("z"); err == nil {
		t.Fatal("expected Int error on non-numeric value")
	}
	if _, err := loc.Query.Bool("z"); err == nil {
		t.Fatal("expected Bool error on non-bool value")
	}

	loc2 := router.ParseLocation("/users/42?verbose=true&page=3&tag=go&tag=tui&empty=&z=last")
	if !loc.Equal(loc2) {
		t.Fatalf("expected Equal canonical locations: %q vs %q", loc.Canonical(), loc2.Canonical())
	}
	if !loc.Query.Equal(loc.Query.Clone()) {
		t.Fatal("expected Query.Clone().Equal() to be true")
	}
	if loc.Query.Len() != 5 || len(loc.Query.Keys()) != 5 {
		t.Fatalf("expected 5 keys, got %d", loc.Query.Len())
	}
	if router.ParseQuery("?a=%ZZ&b=1").Get("b") != "1" {
		t.Fatal("expected malformed percent escape to not break valid siblings")
	}
}

func TestMatcherPatternsAndSpecificity(t *testing.T) {
	dummy := func(c *matrix.Ctx) matrix.Node { return nil }

	// Intentionally put wildcard and optional BEFORE static and param routes to verify
	// specificity ranking overrides declaration order.
	routes := []router.Route{
		{Path: "/*catchall", Name: "catchall", Component: dummy},
		{Path: "/users/*rest", Name: "users-wildcard", Component: dummy},
		{Path: "/users/:id?", Name: "users-optional", Component: dummy},
		{Path: "/users/:id", Name: "users-param", Component: dummy},
		{Path: "/users/settings", Name: "users-settings", Component: dummy},
		{Path: "/docs/:section?/edit", Name: "docs-edit", Component: dummy},
		{Path: "/docs/:section?", Name: "docs-section", Component: dummy},
		{Path: "/files", Name: "files-root", Component: dummy},
		{Path: "/files/*filepath", Name: "files-wildcard", Component: dummy},
		{Path: "/", Name: "home", Component: dummy},
	}

	m := router.NewMatcher(routes)

	cases := []struct {
		path      string
		wantName  string
		wantParam map[string]string
		missing   []string
	}{
		{path: "/", wantName: "home"},
		{path: "/users/settings", wantName: "users-settings"},
		{path: "/users/42", wantName: "users-param", wantParam: map[string]string{"id": "42"}},
		{path: "/users", wantName: "users-optional", missing: []string{"id"}},
		{path: "/users/42/posts", wantName: "users-wildcard", wantParam: map[string]string{"rest": "42/posts"}},
		{path: "/docs", wantName: "docs-section", missing: []string{"section"}},
		{path: "/docs/routing", wantName: "docs-section", wantParam: map[string]string{"section": "routing"}},
		{path: "/docs/edit", wantName: "docs-edit", missing: []string{"section"}},
		{path: "/docs/routing/edit", wantName: "docs-edit", wantParam: map[string]string{"section": "routing"}},
		{path: "/files", wantName: "files-root"},
		{path: "/files/a/b/c.go", wantName: "files-wildcard", wantParam: map[string]string{"filepath": "a/b/c.go"}},
		{path: "/unknown/deep/path", wantName: "catchall", wantParam: map[string]string{"catchall": "unknown/deep/path"}},
	}

	for _, tc := range cases {
		matches, ok := m.Match(tc.path)
		if !ok || len(matches) == 0 {
			t.Fatalf("path %q: expected match", tc.path)
		}
		leaf := matches[len(matches)-1]
		if leaf.Name != tc.wantName {
			t.Fatalf("path %q: expected route %q, got %q", tc.path, tc.wantName, leaf.Name)
		}
		for k, wantV := range tc.wantParam {
			if !leaf.Params.Has(k) || leaf.Params.Get(k) != wantV {
				t.Fatalf("path %q: expected param %s=%q, got %q (has=%v)", tc.path, k, wantV, leaf.Params.Get(k), leaf.Params.Has(k))
			}
		}
		for _, mk := range tc.missing {
			if leaf.Params.Has(mk) {
				t.Fatalf("path %q: expected param %q to be absent, got %q", tc.path, mk, leaf.Params.Get(mk))
			}
		}
	}

	// Verify encoded path segment extraction.
	mEnc, ok := router.MatchPath("/items/:name", "/items/hello%20world%2F1")
	if !ok || mEnc.Params.Get("name") != "hello world/1" {
		t.Fatalf("expected unescaped param, got %q (ok=%v)", mEnc.Params.Get("name"), ok)
	}
}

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
