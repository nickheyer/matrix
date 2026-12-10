package router_test

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/router"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

func TestCoverageMatcherAndHistoryEdgeCases(t *testing.T) {
	if !router.Allow().Allowed() || router.Deny("no").Allowed() || router.Redirect("/x").Allowed() {
		t.Fatal("unexpected Allowed() value")
	}
	actions := []router.NavAction{
		router.NavPush, router.NavReplace, router.NavBack, router.NavForward, router.NavGo, router.NavAction(99),
	}
	wantNames := []string{"push", "replace", "back", "forward", "go", "unknown"}
	for i, a := range actions {
		if a.String() != wantNames[i] {
			t.Fatalf("NavAction(%d).String() = %q, want %q", a, a.String(), wantNames[i])
		}
	}

	// Non-trailing wildcard & optional multi-branch matching.
	m, ok := router.MatchPath("/a/*mid/z", "/a/1/2/3/z")
	if !ok || m.Params.Get("mid") != "1/2/3" {
		t.Fatalf("expected non-trailing wildcard mid='1/2/3', got ok=%v mid=%q", ok, m.Params.Get("mid"))
	}
	if _, ok := router.MatchPath("/a/*mid/z", "/a/1/2/y"); ok {
		t.Fatal("expected non-trailing wildcard mismatch")
	}
	if _, ok := router.MatchPath("/a/b", "/a/b/c"); ok {
		t.Fatal("expected trailing segment mismatch")
	}

	var nilMatcher *router.Matcher
	if _, ok := nilMatcher.Match("/"); ok {
		t.Fatal("expected nil Matcher.Match to return false")
	}

	// QueryParams edge cases.
	loc := router.Location{Path: "items", Query: router.ParseQuery("b=2&a=1")}
	if loc.String() != "/items?a=1&b=2" || loc.Canonical() != "/items?a=1&b=2" {
		t.Fatalf("unexpected Location formatting: %q / %q", loc.String(), loc.Canonical())
	}
	q1 := router.ParseQuery("a=1&b=2")
	q2 := router.ParseQuery("a=1&b=3")
	if q1.Equal(q2) || q1.Equal(router.QueryParams{}) {
		t.Fatal("expected QueryParams inequality")
	}

	// History WithReplace option, BeforeLeave redirect, Back hitting Guard redirect, initial Guard deny.
	dummy := func(c *matrix.Ctx) matrix.Node { return nil }
	allowHome := false
	routes := []router.Route{
		{
			Path:      "/blocked-init",
			Component: dummy,
			Guard: func(ctx router.GuardContext) router.GuardResult {
				return router.Deny("init denied")
			},
		},
		{
			Path:      "/form",
			Component: dummy,
			BeforeLeave: func(ctx router.GuardContext) router.GuardResult {
				if ctx.To.Path == "/away" {
					return router.Redirect("/confirm")
				}
				return router.Allow()
			},
		},
		{Path: "/away", Component: dummy},
		{Path: "/confirm", Component: dummy},
		{
			Path:      "/home",
			Component: dummy,
			Guard: func(ctx router.GuardContext) router.GuardResult {
				if !allowHome {
					return router.Redirect("/confirm")
				}
				return router.Allow()
			},
		},
		{Path: "/legacy/*rest", Redirect: "/v2/*rest"},
		{Path: "/opt/:sec?", Redirect: "/target/:sec?"},
		{Path: "/v2/*rest", Component: dummy},
		{Path: "/target/:sec?", Component: dummy},
	}

	hBlocked := router.NewHistory("/blocked-init", router.WithRoutes(routes))
	if hBlocked.BlockedReason() != "init denied" {
		t.Fatalf("expected initial blocked reason 'init denied', got %q", hBlocked.BlockedReason())
	}

	allowHome = true
	h := router.NewHistory("/home", router.WithRoutes(routes))
	h.Push("/form", router.WithReplace()) // replaces /home -> /form
	if h.Index() != 0 || h.Current().Location.Path != "/form" {
		t.Fatalf("expected WithReplace to replace index 0, got idx=%d path=%q", h.Index(), h.Current().Location.Path)
	}

	// BeforeLeave redirects /away -> /confirm.
	h.Push("/away")
	if h.Current().Location.Path != "/confirm" {
		t.Fatalf("expected BeforeLeave redirect to /confirm, got %q", h.Current().Location.Path)
	}

	// Wildcard and optional param redirect interpolation.
	h.Push("/legacy/docs/api")
	if h.Current().Location.Path != "/v2/docs/api" {
		t.Fatalf("expected wildcard redirect to /v2/docs/api, got %q", h.Current().Location.Path)
	}
	h.Push("/opt")
	if h.Current().Location.Path != "/target" {
		t.Fatalf("expected omitted optional param redirect to /target, got %q", h.Current().Location.Path)
	}

	// Push /home while allowed, push /confirm, disallow /home, then Back() hits Guard redirect!
	h.Push("/home")
	h.Push("/confirm")
	allowHome = false
	if !h.Back() || h.Current().Location.Path != "/confirm" {
		t.Fatalf("expected Back() to hit Guard redirect to /confirm, got %q", h.Current().Location.Path)
	}

	// nil subscriber cleanup safety.
	unsub := h.Subscribe(nil)
	unsub()
}

func TestCoverageDefaultNotFoundComponentsAndNestedKeepAlive(t *testing.T) {
	tabA := func(c *matrix.Ctx) matrix.Node {
		n, setN := matrix.UseState(c, 10)
		return matrix.Row(
			matrix.HostProps{},
			matrix.Text(fmt.Sprintf("TAB_A:%d", n)),
			router.Link(router.LinkProps{
				To:      "/group/b?q=1",
				TestID:  "go-b",
				Replace: true,
				State:   "from-a",
				OnClick: func() { setN(n + 1) },
				Children: []matrix.Node{
					matrix.Text("To B"),
				},
			}),
		)
	}
	tabB := func(c *matrix.Ctx) matrix.Node {
		loc := router.UseLocation(c)
		return matrix.Text(fmt.Sprintf("TAB_B:%v:%s", loc.State, loc.Query.Get("q")))
	}

	groupLayout := func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Gap: 1}},
			router.TabRouter(router.TabRouterProps{
				Replace: true,
				Tabs: []router.TabRoute{
					{To: "/group/a", Label: "TabA"},
					{To: "/group/b?q=1", Label: "TabB"},
				},
				OnChange: func(string) {},
			}),
			router.Breadcrumbs(router.BreadcrumbsProps{}),
			router.Outlet(c),
		)
	}

	hist := router.NewHistory("/group/a")
	activeStyle := style.Style{FG: style.Hex("#00ff00"), BG: style.Hex("#111111"), Attrs: style.AttrBold, BorderColor: style.Hex("#00ff00")}

	app := func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			router.Router(router.RouterProps{
				History: hist,
				Routes: []router.Route{
					{
						Path:      "/group",
						Component: nil, // component-less grouping route with children!
						Children: []router.Route{
							{
								Path:      "",
								Name:      "GroupRoot",
								Component: groupLayout,
								Children: []router.Route{
									{
										Path:      "a",
										KeepAlive: true,
										Meta:      map[string]any{"breadcrumb": "CrumbA"},
										Component: tabA,
									},
									{
										Path:      "b",
										KeepAlive: true,
										Meta:      map[string]any{"breadcrumb": func(router.Params) string { return "DynamicB" }},
										Component: tabB,
									},
									{
										Path: "c/:slug",
										Component: func(c *matrix.Ctx) matrix.Node {
											return router.Link(router.LinkProps{
												To:          "/group/c/item",
												ActiveStyle: &activeStyle,
												Label:       "SelfLink",
												TestID:      "self-link",
											})
										},
									},
								},
							},
						},
					},
				},
			}),
		)
	}

	h, err := matrixtest.New(app, 70, 12)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("TAB_A:10") || !h.Contains("GroupRoot / CrumbA") {
		t.Fatalf("unexpected initial nested render:\n%s", h.ScreenText())
	}

	// Hover + Click link with Children, State, Replace, OnClick.
	if node := h.FindByTestID("go-b"); node != nil {
		h.Hover(node.Rect.X, node.Rect.Y)
	}
	h.ClickTestID("go-b")
	if !h.Contains("TAB_B:from-a:1") || !h.Contains("GroupRoot / DynamicB") {
		t.Fatalf("expected TAB_B with state and DynamicB crumb, got:\n%s", h.ScreenText())
	}

	// Switch back to TabA via TabRouter click -> nested KeepAlive preserved TAB_A:11!
	if !h.ClickText("TabA") {
		t.Fatal("expected clickable TabA")
	}
	if !h.Contains("TAB_A:11") {
		t.Fatalf("expected nested KeepAlive to preserve TAB_A:11, got:\n%s", h.ScreenText())
	}

	// Segment-derived breadcrumb and Link ActiveStyle.
	hist.Push("/group/c/item")
	h.Flush()
	if !h.Contains("GroupRoot / item") || !h.Contains("SelfLink") {
		t.Fatalf("expected segment crumb 'item' and SelfLink, got:\n%s", h.ScreenText())
	}
	// Click active SelfLink (same location -> no duplicate push).
	prevLen := len(hist.Entries())
	h.ClickTestID("self-link")
	if len(hist.Entries()) != prevLen {
		t.Fatalf("expected clicking active SelfLink not to push duplicate entry")
	}

	// Navigate to unmatched path -> built-in defaultNotFoundComponent.
	hist.Push("/missing-page")
	h.Flush()
	if !h.Contains("404 Not Found: /missing-page") {
		t.Fatalf("expected default 404 screen, got:\n%s", h.ScreenText())
	}
}

func TestCoverageBreadcrumbKeyboardAndDefaultLinkLabel(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		return router.Router(router.RouterProps{
			InitialPath: "/users/1",
			Routes: []router.Route{
				{
					Path:  "/users",
					Title: "Users",
					Component: func(c *matrix.Ctx) matrix.Node {
						return matrix.Col(
							matrix.HostProps{},
							router.Breadcrumbs(router.BreadcrumbsProps{}),
							router.Link(router.LinkProps{To: "/users/1", TestID: "empty-label-link"}),
							router.Outlet(c),
						)
					},
					Children: []router.Route{
						{Path: "", Component: func(c *matrix.Ctx) matrix.Node { return matrix.Text("USERS_INDEX") }},
						{Path: ":id", Title: "Detail", Component: func(c *matrix.Ctx) matrix.Node { return matrix.Text("USER_1") }},
					},
				},
			},
		})
	}

	h, err := matrixtest.New(app, 60, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("Users / Detail") || !h.Contains("/users/1") {
		t.Fatalf("unexpected render:\n%s", h.ScreenText())
	}

	// Tab to the clickable Users breadcrumb (second focusable element after empty-label-link or first depending on order) and press Enter.
	for i := 0; i < 3; i++ {
		if h.Contains("USERS_INDEX") {
			break
		}
		h.Press(term.KeyTab)
		h.Press(term.KeyEnter)
	}
	if !h.Contains("USERS_INDEX") {
		t.Fatalf("expected keyboard activation on Users breadcrumb to navigate to USERS_INDEX, got:\n%s", h.ScreenText())
	}
}
