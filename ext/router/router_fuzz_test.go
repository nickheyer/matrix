package router_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/router"
)

func FuzzRouteMatcher(f *testing.F) {
	seeds := []struct {
		pattern string
		target  string
	}{
		{"/", "/"},
		{"/users/:id", "/users/42"},
		{"/users/settings", "/users/settings?tab=general"},
		{"/docs/:section?", "/docs"},
		{"/docs/:section?", "/docs/routing"},
		{"/docs/:section?/edit", "/docs/edit"},
		{"/files/*filepath", "/files/a/b/c.txt"},
		{"/a/*mid/z", "/a/1/2/3/z"},
		{"/*", "/anything/here?x=1&y=2"},
		{"", ""},
		{"///a///b//", "///a/b/?q=%ZZ&k=v"},
		{"/:/:?", "/:/:?"},
		{"/*a/*b/*c", "/1/2/3/4"},
		{"/items/:id", "/items/hello%20world%2F1"},
	}
	for _, s := range seeds {
		f.Add(s.pattern, s.target)
	}

	dummy := func(c *matrix.Ctx) matrix.Node { return nil }

	f.Fuzz(func(t *testing.T, pattern, target string) {
		loc := router.ParseLocation(target)
		_ = loc.String()
		_ = loc.Canonical()
		_ = loc.Query.Encode()
		_ = loc.Query.Keys()

		m1, ok1 := router.MatchPath(pattern, target)
		if ok1 && m1 == nil {
			t.Fatal("MatchPath returned ok=true with nil Match")
		}

		matcher := router.NewMatcher([]router.Route{
			{Path: pattern, Name: "fuzz", Component: dummy},
			{
				Path:      "/nested",
				Component: dummy,
				Children: []router.Route{
					{Path: "", Component: dummy},
					{Path: pattern, Component: dummy},
				},
			},
			{Path: "/*fallback", Component: dummy},
		})
		matches, ok2 := matcher.Match(target)
		if ok2 && len(matches) == 0 {
			t.Fatal("Matcher.Match returned ok=true with empty chain")
		}
	})
}
