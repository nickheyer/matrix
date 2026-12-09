package router_test

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix/ext/router"
)

// Two sibling layouts can share a path ("/": the signed-in shell and the public shell, each
// with its own children). Going from a screen under one to a screen under the other leaves
// the first layout, and its BeforeLeave is asked - same pattern and same path or not.
func TestBeforeLeaveFiresBetweenSiblingLayoutsSharingAPath(t *testing.T) {
	var asked []string
	allow := true
	leave := func(name string) router.GuardFunc {
		return func(ctx router.GuardContext) router.GuardResult {
			asked = append(asked, name+"->"+ctx.To.Path)
			if !allow {
				return router.Deny("stay")
			}
			return router.Allow()
		}
	}
	routes := []router.Route{
		{Path: "/", Name: "app", Component: testDummy, BeforeLeave: leave("app"), Children: []router.Route{
			{Path: "dash", Name: "dash", Component: testDummy},
			{Path: "settings", Name: "settings", Component: testDummy, BeforeLeave: leave("settings")},
		}},
		{Path: "/", Name: "public", Component: testDummy, BeforeLeave: leave("public"), Children: []router.Route{
			{Path: "login", Name: "login", Component: testDummy},
			{Path: "about", Name: "about", Component: testDummy},
		}},
	}
	h := router.NewHistory("/dash", router.WithRoutes(routes))

	// Within the same layout: it is not left.
	h.Push("/settings")
	if len(asked) != 0 {
		t.Fatalf("moving between children of one layout asked %v", asked)
	}
	// To the sibling layout: the leaf and the layout are both left, leaf first.
	h.Push("/login")
	if got := strings.Join(asked, " "); got != "settings->/login app->/login" {
		t.Fatalf("leaving the app layout for the public one asked %q, want settings then app", got)
	}
	if got := h.Current().Location.Path; got != "/login" {
		t.Fatalf("location = %q", got)
	}
	// Within the public layout.
	asked = nil
	h.Push("/about")
	if len(asked) != 0 {
		t.Fatalf("moving between children of the public layout asked %v", asked)
	}
	// Back to the app layout: denied by the public layout's BeforeLeave.
	allow = false
	h.Push("/dash")
	if got := strings.Join(asked, " "); got != "public->/dash" {
		t.Fatalf("leaving the public layout asked %q", got)
	}
	if got := h.Current().Location.Path; got != "/about" {
		t.Fatalf("a denied BeforeLeave of the layout did not keep the location: %q", got)
	}
}
