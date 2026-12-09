package router_test

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/router"
	"github.com/nickheyer/matrix/fiber"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/testutil"
)

func testDummy(c *matrix.Ctx) matrix.Node { return nil }

// A route that both declares Redirect and has children redirects only when it is itself the
// matched leaf; its children stay reachable.
func TestParentRedirectDoesNotShadowChildren(t *testing.T) {
	routes := []router.Route{
		{Path: "/home", Component: testDummy},
		{
			Path:     "/settings",
			Redirect: "/settings/profile",
			Children: []router.Route{
				{Path: "profile", Component: testDummy},
				{Path: "security", Component: testDummy},
			},
		},
	}
	h := router.NewHistory("/home", router.WithRoutes(routes))

	h.Push("/settings")
	if got := h.Current().Location.Path; got != "/settings/profile" || h.BlockedReason() != "" {
		t.Fatalf("Push(/settings) = %q (blocked %q), want /settings/profile", got, h.BlockedReason())
	}
	h.Push("/settings/security")
	if got := h.Current().Location.Path; got != "/settings/security" || h.BlockedReason() != "" {
		t.Fatalf("Push(/settings/security) = %q (blocked %q), want /settings/security", got, h.BlockedReason())
	}
}

// An enter Guard that denies the initial (deep-linked) location must keep the guarded screen
// from rendering; there is no previous entry to stay on.
func TestInitialGuardDenyDoesNotRenderGuardedScreen(t *testing.T) {
	routes := []router.Route{
		{Path: "/", Component: func(c *matrix.Ctx) matrix.Node { return matrix.Text("HOME") }},
		{
			Path:      "/admin",
			Component: func(c *matrix.Ctx) matrix.Node { return matrix.Text("ADMIN_SECRET") },
			Guard:     func(router.GuardContext) router.GuardResult { return router.Deny("forbidden") },
		},
	}
	app := func(c *matrix.Ctx) matrix.Node {
		return router.Router(router.RouterProps{InitialPath: "/admin", Routes: routes})
	}
	h, err := testutil.New(app, 60, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if h.Contains("ADMIN_SECRET") {
		t.Fatalf("guard denied the initial location but its screen rendered:\n%s", h.ScreenText())
	}

	// The same holds for a deep link restored into a mounted router.
	hist := router.NewHistory("/")
	app2 := func(c *matrix.Ctx) matrix.Node {
		return router.Router(router.RouterProps{History: hist, Routes: routes})
	}
	h2, err := testutil.New(app2, 60, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()
	if !h2.Contains("HOME") {
		t.Fatalf("expected HOME, got:\n%s", h2.ScreenText())
	}
	if err := hist.RestoreSnapshot(router.Snapshot{Entries: []router.HistoryEntry{{Location: router.ParseLocation("/admin")}}}); err != nil {
		t.Fatal(err)
	}
	h2.Flush()
	if h2.Contains("ADMIN_SECRET") || hist.BlockedReason() != "forbidden" {
		t.Fatalf("restored deep link bypassed the guard (blocked=%q):\n%s", hist.BlockedReason(), h2.ScreenText())
	}
}

// Restoring a snapshot into a History with routes resolves redirects and guards for the
// restored entry exactly like NewHistory does for its initial path.
func TestRestoreSnapshotResolvesRedirectsAndGuards(t *testing.T) {
	routes := []router.Route{
		{Path: "/old", Redirect: "/new"},
		{Path: "/new", Component: testDummy},
		{Path: "/secret", Component: testDummy, Guard: func(router.GuardContext) router.GuardResult { return router.Deny("nope") }},
	}
	fresh := router.NewHistory("/old", router.WithRoutes(routes))
	if fresh.Current().Location.Path != "/new" {
		t.Fatalf("precondition: NewHistory resolves redirect, got %q", fresh.Current().Location.Path)
	}

	h := router.NewHistory("/new", router.WithRoutes(routes))
	if err := h.RestoreSnapshot(router.Snapshot{Entries: []router.HistoryEntry{{Location: router.ParseLocation("/old")}}}); err != nil {
		t.Fatal(err)
	}
	if got := h.Current().Location.Path; got != "/new" {
		t.Fatalf("restored /old was not redirected: current=%q", got)
	}
	if err := h.RestoreSnapshot(router.Snapshot{Entries: []router.HistoryEntry{{Location: router.ParseLocation("/secret")}}}); err != nil {
		t.Fatal(err)
	}
	if h.BlockedReason() != "nope" {
		t.Fatalf("restored /secret did not run its guard: blocked=%q", h.BlockedReason())
	}
}

// BeforeLeave must be asked for every route the navigation finally exits, including when the
// destination is changed by an enter Guard redirect or a declarative Route.Redirect.
func TestBeforeLeaveNotBypassedByTargetRedirect(t *testing.T) {
	var asked []string
	routes := []router.Route{
		{
			Path:      "/org/:org",
			Component: testDummy,
			BeforeLeave: func(ctx router.GuardContext) router.GuardResult {
				asked = append(asked, "org->"+ctx.To.Path)
				return router.Deny("org locked")
			},
			Children: []router.Route{
				{Path: "edit", Component: testDummy},
				{
					Path:      "review",
					Component: testDummy,
					Guard:     func(router.GuardContext) router.GuardResult { return router.Redirect("/home") },
				},
				{Path: "old", Redirect: "/home"},
			},
		},
		{Path: "/home", Component: testDummy},
	}
	h := router.NewHistory("/org/acme/edit", router.WithRoutes(routes))

	h.Push("/org/acme/review")
	if got := h.Current().Location.Path; got != "/org/acme/edit" || h.BlockedReason() != "org locked" {
		t.Fatalf("guard redirect escaped /org/acme without its BeforeLeave: at %q blocked=%q asked=%v", got, h.BlockedReason(), asked)
	}
	h.Push("/org/acme/old")
	if got := h.Current().Location.Path; got != "/org/acme/edit" || h.BlockedReason() != "org locked" {
		t.Fatalf("declarative redirect escaped /org/acme without its BeforeLeave: at %q blocked=%q asked=%v", got, h.BlockedReason(), asked)
	}
	for _, a := range asked {
		if a != "org->/home" {
			t.Fatalf("BeforeLeave asked with unexpected destination: %v", asked)
		}
	}
	if len(asked) != 2 {
		t.Fatalf("BeforeLeave should be asked exactly once per navigation, asked=%v", asked)
	}
}

// BeforeLeave is asked once per navigation even when several redirects happen.
func TestBeforeLeaveAskedOncePerNavigation(t *testing.T) {
	count := 0
	routes := []router.Route{
		{Path: "/form", Component: testDummy, BeforeLeave: func(router.GuardContext) router.GuardResult {
			count++
			return router.Allow()
		}},
		{Path: "/a", Redirect: "/b"},
		{Path: "/b", Component: testDummy, Guard: func(router.GuardContext) router.GuardResult { return router.Redirect("/c") }},
		{Path: "/c", Component: testDummy},
	}
	h := router.NewHistory("/form", router.WithRoutes(routes))
	h.Push("/a")
	if h.Current().Location.Path != "/c" || count != 1 {
		t.Fatalf("expected /c with one BeforeLeave call, got %q count=%d", h.Current().Location.Path, count)
	}
}

// A guard returning Redirect("") must not let the navigation enter the guarded route.
func TestEmptyGuardRedirectDoesNotEnterRoute(t *testing.T) {
	routes := []router.Route{
		{Path: "/", Component: testDummy},
		{Path: "/start", Component: testDummy},
		{Path: "/admin", Component: testDummy, Guard: func(router.GuardContext) router.GuardResult { return router.Redirect("") }},
	}
	h := router.NewHistory("/start", router.WithRoutes(routes))
	h.Push("/admin")
	if got := h.Current().Location.Path; got == "/admin" {
		t.Fatalf("guard redirected (to an empty target) but /admin was entered")
	}
}

// Relative Link / TabRouter / UseNavigate targets resolve against the route that renders them
// (React Router semantics), not against the deepest current URL.
func TestRelativeLinksResolveAgainstRoute(t *testing.T) {
	var nav func(string, ...router.NavOption)
	layout := func(c *matrix.Ctx) matrix.Node {
		nav = router.UseNavigate(c)
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 2}},
				router.Link(router.LinkProps{To: "profile", Label: "L-Profile", TestID: "l-profile",
					ActiveStyle: &style.Style{Attrs: style.AttrItalic}}),
				router.Link(router.LinkProps{To: "security", Label: "L-Security", TestID: "l-security"}),
			),
			router.TabRouter(router.TabRouterProps{Tabs: []router.TabRoute{
				{To: "profile", Label: "T-Profile"},
				{To: "security", Label: "T-Security"},
			}}),
			router.Outlet(c),
		)
	}
	hist := router.NewHistory("/settings/profile")
	app := func(c *matrix.Ctx) matrix.Node {
		return router.Router(router.RouterProps{
			History: hist,
			Routes: []router.Route{{
				Path:      "/settings",
				Component: layout,
				Children: []router.Route{
					{Path: "profile", Component: func(c *matrix.Ctx) matrix.Node { return matrix.Text("PROFILE_BODY") }},
					{Path: "security", Component: func(c *matrix.Ctx) matrix.Node { return matrix.Text("SECURITY_BODY") }},
				},
			}},
		})
	}
	h, err := testutil.New(app, 80, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// The "profile" link is the current route: it must render with its ActiveStyle.
	n := h.FindByText("L-Profile")
	if n == nil {
		t.Fatalf("missing L-Profile:\n%s", h.ScreenText())
	}
	if cell := h.CellAt(n.Rect.X, n.Rect.Y); cell.Attrs&style.AttrItalic == 0 {
		t.Fatalf("relative link to the active route is not rendered active (attrs=%v)", cell.Attrs)
	}

	h.ClickTestID("l-security")
	if got := hist.Current().Location.Path; got != "/settings/security" {
		t.Fatalf("relative Link resolved to %q, want /settings/security", got)
	}
	if !h.ClickText("T-Profile") {
		t.Fatal("missing T-Profile tab")
	}
	if got := hist.Current().Location.Path; got != "/settings/profile" {
		t.Fatalf("relative TabRouter tab resolved to %q, want /settings/profile", got)
	}
	nav("security")
	h.Flush()
	if got := hist.Current().Location.Path; got != "/settings/security" {
		t.Fatalf("relative UseNavigate resolved to %q, want /settings/security", got)
	}
}

// Wildcard values interpolated into a redirect keep characters that are special in a URL.
func TestWildcardRedirectKeepsSpecialCharacters(t *testing.T) {
	var got router.Params
	routes := []router.Route{
		{Path: "/legacy/*rest", Redirect: "/v2/*rest"},
		{Path: "/v2/*rest", Component: testDummy, Guard: func(ctx router.GuardContext) router.GuardResult {
			got = ctx.Params
			return router.Allow()
		}},
	}
	h := router.NewHistory("/v2/x", router.WithRoutes(routes))
	h.Push("/legacy/docs/a%3Fb%23c%25d")
	cur := h.Current().Location
	if cur.RawQuery != "" || got.Get("rest") != "docs/a?b#c%d" {
		t.Fatalf("redirect corrupted wildcard: location=%q rest=%q", cur.String(), got.Get("rest"))
	}
}

// Static segments match percent-encoded and decoded spellings of the same path alike.
func TestStaticSegmentsMatchPercentEncodedPaths(t *testing.T) {
	m := router.NewMatcher([]router.Route{
		{Path: "/café/menu", Name: "cafe", Component: testDummy},
		{Path: "/my docs", Name: "docs", Component: testDummy},
		{Path: "/*rest", Name: "catchall", Component: testDummy},
	})
	for _, p := range []string{"/caf%C3%A9/menu", "/café/menu"} {
		ms, ok := m.Match(p)
		if !ok || ms[len(ms)-1].Name != "cafe" {
			t.Fatalf("Match(%q) = %v, want route cafe", p, ms)
		}
	}
	ms, ok := m.Match("/my%20docs")
	if !ok || ms[len(ms)-1].Name != "docs" {
		t.Fatalf("Match(/my%%20docs) = %+v, want route docs", ms)
	}
	if _, ok := router.MatchPath("/café", "/caf%C3%A9"); !ok {
		t.Fatal("MatchPath(/café, /caf%C3%A9) did not match")
	}
}

// A hidden KeepAlive screen is not re-rendered by navigations elsewhere.
func TestHiddenKeepAliveScreensDoNotRerenderOnNavigation(t *testing.T) {
	var renders atomic.Int64
	kept := func(c *matrix.Ctx) matrix.Node {
		renders.Add(1)
		router.UseNavigate(c) // subscribes to the router contexts a real screen reads
		return matrix.Text("KEPT")
	}
	hist := router.NewHistory("/kept")
	app := func(c *matrix.Ctx) matrix.Node {
		return router.Router(router.RouterProps{
			History: hist,
			Routes: []router.Route{
				{Path: "/kept", KeepAlive: true, Component: kept},
				{Path: "/a/:id", Component: func(c *matrix.Ctx) matrix.Node { return matrix.Text("A" + router.UseParams(c).Get("id")) }},
			},
		})
	}
	h, err := testutil.New(app, 40, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	hist.Push("/a/0")
	h.Flush()
	base := renders.Load()
	for i := 1; i <= 20; i++ {
		hist.Push(fmt.Sprintf("/a/%d", i))
		h.Flush()
	}
	if !h.Contains("A20") {
		t.Fatalf("navigation failed:\n%s", h.ScreenText())
	}
	if extra := renders.Load() - base; extra != 0 {
		t.Fatalf("hidden KeepAlive screen re-rendered %d times during 20 unrelated navigations", extra)
	}
}

// A KeepAlive screen whose route is removed from the route table is dropped, so its state does
// not resurface when a route with the same path is added again.
func TestKeepAliveDroppedWhenRouteRemoved(t *testing.T) {
	account := func(c *matrix.Ctx) matrix.Node {
		n, setN := matrix.UseState(c, 0)
		return matrix.Box(matrix.HostProps{TestID: "acct", Handlers: matrix.EventHandlers{
			OnClick: func(*matrix.SyntheticMouseEvent) { setN(n + 1) },
		}}, matrix.Text(fmt.Sprintf("ACCOUNT=%d", n)))
	}
	var setLoggedIn func(bool)
	hist := router.NewHistory("/account")
	app := func(c *matrix.Ctx) matrix.Node {
		loggedIn, set := matrix.UseState(c, true)
		setLoggedIn = set
		routes := []router.Route{{Path: "/home", Component: func(c *matrix.Ctx) matrix.Node { return matrix.Text("HOME") }}}
		if loggedIn {
			routes = append(routes, router.Route{Path: "/account", KeepAlive: true, Component: account})
		}
		return router.Router(router.RouterProps{History: hist, Routes: routes})
	}
	h, err := testutil.New(app, 40, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.ClickTestID("acct")
	h.ClickTestID("acct")
	if !h.Contains("ACCOUNT=2") {
		t.Fatalf("setup: %s", h.ScreenText())
	}
	hist.Push("/home")
	h.Flush()
	setLoggedIn(false) // logout removes the route
	h.Flush()
	setLoggedIn(true) // a new session adds it again
	h.Flush()
	hist.Push("/account")
	h.Flush()
	if !h.Contains("ACCOUNT=0") {
		t.Fatalf("state of a removed KeepAlive route resurfaced:\n%s", h.ScreenText())
	}
}

// KeepAlive instances of a parameterized route are bounded instead of growing with every
// distinct path ever visited.
func TestKeepAliveInstancesAreBounded(t *testing.T) {
	hist := router.NewHistory("/users/0")
	app := func(c *matrix.Ctx) matrix.Node {
		return router.Router(router.RouterProps{
			History: hist,
			Routes:  []router.Route{{Path: "/users/:id", KeepAlive: true, Component: testKeptUser}},
		})
	}
	h, err := testutil.New(app, 40, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	for i := 1; i <= 200; i++ {
		hist.Push(fmt.Sprintf("/users/%d", i))
		h.Flush()
	}
	if !h.Contains("USER 200") {
		t.Fatalf("navigation failed:\n%s", h.ScreenText())
	}
	if n := countFibersNamed(h.Engine().FiberTreeSnapshot(), "testKeptUser"); n != router.DefaultMaxKeepAlive {
		t.Fatalf("%d kept-alive /users/:id screens are mounted after 201 distinct visits, want DefaultMaxKeepAlive=%d", n, router.DefaultMaxKeepAlive)
	}
}

func testKeptUser(c *matrix.Ctx) matrix.Node {
	n, _ := matrix.UseState(c, 0)
	return matrix.Text(fmt.Sprintf("USER %s %d", router.UseParams(c).Get("id"), n))
}

func countFibersNamed(s *fiber.FiberSnapshot, sub string) int {
	if s == nil {
		return 0
	}
	n := 0
	if strings.Contains(s.Name, sub) {
		n++
	}
	for _, ch := range s.Children {
		n += countFibersNamed(ch, sub)
	}
	return n
}

// Router callbacks may be invoked from any goroutine that navigates the (thread-safe) History
// while the router renders; this must not race.
func TestRouterCallbacksRaceFree(t *testing.T) {
	hist := router.NewHistory("/0")
	var navs atomic.Int64
	app := func(c *matrix.Ctx) matrix.Node {
		return router.Router(router.RouterProps{
			History:    hist,
			OnNavigate: func(from, to router.Location) { navs.Add(1) },
			OnBlocked:  func(string, router.Location) {},
			Routes: []router.Route{
				{Path: "/:n", Component: func(c *matrix.Ctx) matrix.Node { return matrix.Text("N" + router.UseParams(c).Get("n")) }},
			},
		})
	}
	h, err := testutil.New(app, 40, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	var wg sync.WaitGroup
	var done atomic.Bool
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer done.Store(true)
		for i := 1; i <= 2000; i++ {
			hist.Push(fmt.Sprintf("/%d", i))
		}
	}()
	for !done.Load() {
		h.Flush()
	}
	wg.Wait()
	h.Flush()
	if navs.Load() == 0 {
		t.Fatal("OnNavigate never called")
	}
}

// Restored history keeps every entry key unique, including entries pushed afterwards.
func TestRestoredHistoryKeysStayUnique(t *testing.T) {
	src := router.NewHistory("/a")
	src.Push("/b")
	src.Push("/c")
	data, err := src.EncodeState()
	if err != nil {
		t.Fatal(err)
	}
	h := router.NewHistory("/")
	if err := h.RestoreState(data); err != nil {
		t.Fatal(err)
	}
	h.Push("/d")
	h.Push("/e")
	dup := router.Snapshot{Entries: []router.HistoryEntry{
		{Location: router.Location{Path: "/x", Key: "same"}},
		{Location: router.Location{Path: "/y", Key: "same"}},
	}, Index: 1}
	h2 := router.NewHistory("/")
	if err := h2.RestoreSnapshot(dup); err != nil {
		t.Fatal(err)
	}
	for _, hh := range []*router.History{h, h2} {
		seen := map[string]bool{}
		for _, e := range hh.Entries() {
			if e.Location.Key == "" || seen[e.Location.Key] {
				t.Fatalf("duplicate or empty location key %q in %+v", e.Location.Key, hh.Entries())
			}
			seen[e.Location.Key] = true
		}
	}
}

// A navigation started while another one is being evaluated (for example from inside a guard)
// supersedes it: the stale one must not be committed on top, skipping the new screen's
// BeforeLeave.
func TestReentrantNavigationSupersedesPending(t *testing.T) {
	var h *router.History
	routes := []router.Route{
		{Path: "/a", Component: testDummy},
		{Path: "/editor", Component: testDummy, BeforeLeave: func(router.GuardContext) router.GuardResult {
			return router.Deny("unsaved")
		}},
		{Path: "/b", Component: testDummy, Guard: func(router.GuardContext) router.GuardResult {
			h.Push("/editor")
			return router.Allow()
		}},
	}
	h = router.NewHistory("/a", router.WithRoutes(routes))
	h.Push("/b")
	if got := h.Current().Location.Path; got != "/editor" {
		t.Fatalf("stale navigation committed over /editor without asking its BeforeLeave: at %q entries=%v", got, h.Entries())
	}
	if n := len(h.Entries()); n != 2 {
		t.Fatalf("expected [/a /editor], got %d entries: %+v", n, h.Entries())
	}

	// The same applies to Back/Forward.
	var g *router.History
	routes2 := []router.Route{
		{Path: "/x", Component: testDummy, Guard: func(ctx router.GuardContext) router.GuardResult {
			if ctx.Action == router.NavBack {
				g.Replace("/editor")
			}
			return router.Allow()
		}},
		{Path: "/y", Component: testDummy},
		{Path: "/editor", Component: testDummy, BeforeLeave: func(router.GuardContext) router.GuardResult {
			return router.Deny("unsaved")
		}},
	}
	g = router.NewHistory("/x", router.WithRoutes(routes2))
	g.Push("/y")
	g.Back()
	if got := g.Current().Location.Path; got != "/editor" {
		t.Fatalf("stale Back committed over /editor: at %q", got)
	}
}
