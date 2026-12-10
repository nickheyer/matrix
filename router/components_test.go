package router_test

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/router"
	"github.com/nickheyer/matrix/style"
)

func mountRouted(t *testing.T, at string, layout func(c *matrix.Ctx) matrix.Node, children ...router.Route) (*harness.Harness, *router.History) {
	t.Helper()
	hist := router.NewHistory(at)
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		return router.Router(router.RouterProps{
			History: hist,
			Routes:  []router.Route{{Path: "/", Component: layout, Children: children}},
		})
	}, 80, 12)
	if err != nil {
		t.Fatal(err)
	}
	return h, hist
}

// Of two tabs for the same path, the one whose query parameters the location also has is the
// more specific match and is the active one.
func TestTabRouterPrefersTheTabMatchingMoreOfTheQuery(t *testing.T) {
	layout := func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{},
			router.TabRouter(router.TabRouterProps{Tabs: []router.TabRoute{
				{To: "/list", Label: "All"},
				{To: "/list?filter=open", Label: "Open"},
				{To: "/list?filter=open&mine=1", Label: "MineOpen"},
				{To: "/other", Label: "Other"},
			}}),
			router.Outlet(c),
		)
	}
	h, hist := mountRouted(t, "/list", layout,
		router.Route{Path: "list", Component: testDummy},
		router.Route{Path: "other", Component: testDummy},
	)
	defer h.Close()
	activeTab := func() string {
		t.Helper()
		var active []string
		for _, id := range []string{"/list", "/list?filter=open", "/list?filter=open&mine=1", "/other"} {
			n := h.FindByTestID("tab-" + id)
			if n == nil {
				t.Fatalf("tab %q not found:\n%s", id, h.ScreenText())
			}
			if h.CellAt(n.Rect.X+1, n.Rect.Y).Attrs&style.AttrBold != 0 {
				active = append(active, id)
			}
		}
		if len(active) != 1 {
			t.Fatalf("active tabs: %v, want exactly one:\n%s", active, h.ScreenText())
		}
		return active[0]
	}
	for _, tc := range []struct{ at, want string }{
		{"/list", "/list"},
		{"/list?filter=open", "/list?filter=open"},
		{"/list?filter=open&mine=1", "/list?filter=open&mine=1"},
		{"/list?mine=1&filter=open&page=2", "/list?filter=open&mine=1"},
		{"/list?filter=closed", "/list"},
		{"/other", "/other"},
	} {
		hist.Push(tc.at)
		h.Flush()
		if got := activeTab(); got != tc.want {
			t.Errorf("at %s the active tab is %q, want %q", tc.at, got, tc.want)
		}
	}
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

	h, err := harness.New(app, 70, 12)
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
