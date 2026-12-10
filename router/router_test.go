package router_test

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/router"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func testBtn(label, focusID, testID string, onClick func()) matrix.Node {
	return matrix.FC0(func(c *matrix.Ctx) matrix.Node {
		f := matrix.UseFocus(c, matrix.FocusOpts{ID: focusID})
		return matrix.Box(
			matrix.HostProps{
				FocusID:   f.ID,
				Focusable: true,
				TestID:    testID,
				Style:     style.Style{Height: style.Cells(1)},
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if onClick != nil {
							onClick()
						}
					},
					OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
						if (ev.Key == term.KeyEnter || ev.Key == term.KeySpace) && onClick != nil {
							ev.StopPropagation()
							onClick()
						}
					},
				},
			},
			matrix.Text(label),
		)
	})
}

func TestRouterNestedOutletTitleRedirectNotFound(t *testing.T) {
	shellLayout := func(c *matrix.Ctx) matrix.Node {
		loc := router.UseLocation(c)
		q := router.UseQuery(c)
		_, isUsers := router.UseMatch(c, "/users/:id")
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.Text(fmt.Sprintf("LOC:%s TAB:%s MATCH_USER:%v", loc.Path, q.Default("tab", "none"), isUsers)),
			router.Breadcrumbs(router.BreadcrumbsProps{TestID: "crumbs"}),
			router.Outlet(c),
		)
	}

	usersLayout := func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(
			matrix.HostProps{},
			matrix.Text("USERS_LAYOUT"),
			router.Outlet(c),
		)
	}

	userDetail := func(c *matrix.Ctx) matrix.Node {
		p := router.UseParams(c)
		return matrix.Text("USER_DETAIL:" + p.Get("id"))
	}

	homePage := func(c *matrix.Ctx) matrix.Node {
		return matrix.Text("HOME_PAGE")
	}

	aboutPage := func(c *matrix.Ctx) matrix.Node {
		return matrix.Text("ABOUT_PAGE")
	}

	hist := router.NewHistory("/old-home")
	app := func(c *matrix.Ctx) matrix.Node {
		return router.Router(router.Props{
			History:       hist,
			FallbackTitle: "Matrix Fallback",
			Routes: []router.Route{
				{
					Path:      "/",
					Title:     "Root",
					Component: shellLayout,
					Children: []router.Route{
						{Path: "", Title: "Home", Component: homePage},
						{Path: "old-home", Redirect: "/"},
						{Path: "about", Component: aboutPage}, // no Title -> FallbackTitle or parent "Root"
						{
							Path:      "users",
							Title:     "Users",
							Component: usersLayout,
							Children: []router.Route{
								{Path: ":id", Title: "Profile", Component: userDetail},
							},
						},
					},
				},
			},
			NotFound: func(c *matrix.Ctx) matrix.Node {
				return matrix.Text("CUSTOM_404:" + router.UseLocation(c).Path)
			},
		})
	}

	h, err := matrix.NewTestApp(app, 80, 12)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Initial /old-home redirected to / -> Home.
	if !h.Contains("HOME_PAGE") || !h.Contains("LOC:/ ") {
		t.Fatalf("expected redirected home screen, got:\n%s", h.ScreenText())
	}
	if got := h.Terminal().Title(); got != "Home" {
		t.Fatalf("expected title 'Home', got %q", got)
	}

	// Navigate to nested user detail with query param.
	hist.Push("/users/42?tab=activity")
	h.Flush()
	if !h.Contains("USERS_LAYOUT") || !h.Contains("USER_DETAIL:42") || !h.Contains("TAB:activity") || !h.Contains("MATCH_USER:true") {
		t.Fatalf("unexpected nested output:\n%s", h.ScreenText())
	}
	if !h.Contains("Root / Users / Profile") {
		t.Fatalf("expected derived breadcrumbs 'Root / Users / Profile', got:\n%s", h.ScreenText())
	}
	if got := h.Terminal().Title(); got != "Profile" {
		t.Fatalf("expected title 'Profile', got %q", got)
	}

	// Click breadcrumb "Users" to navigate back up to /users.
	if !h.ClickText("Users") {
		t.Fatal("expected clickable Users breadcrumb")
	}
	if hist.Current().Location.Path != "/users" || !h.Contains("USERS_LAYOUT") {
		t.Fatalf("expected breadcrumb click to navigate to /users, got %q", hist.Current().Location.Path)
	}

	// Navigate to unmatched route -> NotFound.
	hist.Push("/does-not-exist")
	h.Flush()
	if !h.Contains("CUSTOM_404:/does-not-exist") {
		t.Fatalf("expected NotFound screen, got:\n%s", h.ScreenText())
	}
	if got := h.Terminal().Title(); got != "Matrix Fallback" {
		t.Fatalf("expected FallbackTitle on NotFound, got %q", got)
	}

	// Test FallbackTitle when route has no Title on standalone top-level router.
	hist2 := router.NewHistory("/bare")
	app2 := func(c *matrix.Ctx) matrix.Node {
		return router.Router(router.Props{
			History:       hist2,
			FallbackTitle: "Default App",
			Routes: []router.Route{
				{Path: "/bare", Component: aboutPage},
			},
		})
	}
	h2, err := matrix.NewTestApp(app2, 40, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()
	if got := h2.Terminal().Title(); got != "Default App" {
		t.Fatalf("expected FallbackTitle 'Default App', got %q", got)
	}
}

func TestRouterKeepAliveStateFocusIsolationAndRestoration(t *testing.T) {
	alphaPage := func(c *matrix.Ctx) matrix.Node {
		count, setCount := matrix.UseState(c, 0)
		nav := router.UseNavigate(c)
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Gap: 1}},
			matrix.Text(fmt.Sprintf("ALPHA_COUNT:%d", count)),
			testBtn("IncAlpha", "alpha-1", "alpha-inc", func() { setCount(count + 1) }),
			testBtn("GoBeta", "alpha-2", "go-beta", func() { nav("/beta") }),
		)
	}

	betaPage := func(c *matrix.Ctx) matrix.Node {
		r := router.UseRouter(c)
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Gap: 1}},
			matrix.Text("BETA_SCREEN"),
			testBtn("BetaAction", "beta-1", "beta-btn", func() {}),
			testBtn("BackBtn", "beta-2", "beta-back", func() { r.Back() }),
		)
	}

	app := func(c *matrix.Ctx) matrix.Node {
		return router.Router(router.Props{
			InitialPath:       "/alpha",
			EnableHistoryKeys: true,
			Routes: []router.Route{
				{Path: "/alpha", Title: "Alpha", KeepAlive: true, Component: alphaPage},
				{Path: "/beta", Title: "Beta", KeepAlive: true, Component: betaPage},
			},
		})
	}

	h, err := matrix.NewTestApp(app, 60, 14)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Increment Alpha counter twice via clicks.
	h.ClickTestID("alpha-inc")
	h.ClickTestID("alpha-inc")
	if !h.Contains("ALPHA_COUNT:2") {
		t.Fatalf("expected ALPHA_COUNT:2, got:\n%s", h.ScreenText())
	}

	// Move focus to alpha-2 via Tab, then activate via Enter (or click) so alpha-2 is focused when leaving!
	h.Press(term.KeyTab)
	if got := h.Engine().ActiveFocusID(); got != "alpha-2" {
		t.Fatalf("expected focus on alpha-2 before leaving, got %q", got)
	}

	// Activate GoBeta via Enter key -> navigates to /beta, saving FocusID="alpha-2".
	h.Press(term.KeyEnter)
	if !h.Contains("BETA_SCREEN") {
		t.Fatalf("expected BETA_SCREEN after Enter on GoBeta, got:\n%s", h.ScreenText())
	}

	// Verify hidden /alpha focus targets do NOT pollute Tab focus ring on /beta!
	seenFocus := map[string]bool{}
	for i := 0; i < 4; i++ {
		fid := h.Engine().ActiveFocusID()
		seenFocus[fid] = true
		if strings.HasPrefix(fid, "alpha-") {
			t.Fatalf("hidden KeepAlive route leaked focus ID %q into FocusManager", fid)
		}
		h.Press(term.KeyTab)
	}
	if !seenFocus["beta-1"] || !seenFocus["beta-2"] {
		t.Fatalf("expected beta-1 and beta-2 in active focus ring, got %v", seenFocus)
	}

	// Press Alt+Left to go Back -> restores /alpha, preserves ALPHA_COUNT:2, restores focus alpha-2!
	h.SendKey(term.KeyEvent{Key: term.KeyLeft, Mod: term.ModAlt})
	if !h.Contains("ALPHA_COUNT:2") {
		t.Fatalf("expected KeepAlive to preserve ALPHA_COUNT:2, got:\n%s", h.ScreenText())
	}
	if got := h.Engine().ActiveFocusID(); got != "alpha-2" {
		t.Fatalf("expected focus restored to alpha-2 on Back, got %q", got)
	}

	// Press Alt+Right to go Forward -> returns to /beta and restores focus on beta!
	h.SendKey(term.KeyEvent{Key: term.KeyRight, Mod: term.ModAlt})
	if !h.Contains("BETA_SCREEN") {
		t.Fatalf("expected BETA_SCREEN after Alt+Right Forward, got:\n%s", h.ScreenText())
	}
}

func TestRouterLinkBreadcrumbsTabBarAndGuards(t *testing.T) {
	blockLeave := true
	var blockedMsg string

	homeScreen := func(c *matrix.Ctx) matrix.Node {
		r := router.UseRouter(c)
		return matrix.Col(
			matrix.HostProps{},
			matrix.Text("HOME_BODY"),
			matrix.Text("BLOCKED:"+r.BlockedReason),
		)
	}

	settingsScreen := func(c *matrix.Ctx) matrix.Node {
		return matrix.Text("SETTINGS_BODY")
	}

	guardedScreen := func(c *matrix.Ctx) matrix.Node {
		return matrix.Text("GUARDED_BODY")
	}

	rootLayout := func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Gap: 1}},
			router.TabBar(router.TabProps{
				TestID: "main-tabs",
				Tabs: []router.TabRoute{
					{To: "/", Label: "Home", Exact: true},
					{To: "/settings", Label: "Settings", Badge: "2"},
					{To: "/guarded", Label: "Guarded"},
				},
			}),
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 2}},
				router.Link(router.LinkProps{
					To:      "/",
					Label:   "L-Home",
					FocusID: "link-home",
					TestID:  "link-home",
					Exact:   true,
				}),
				router.Link(router.LinkProps{
					To:      "/settings",
					Label:   "L-Settings",
					FocusID: "link-settings",
					TestID:  "link-settings",
				}),
				router.Link(router.LinkProps{
					To:       "/guarded",
					Label:    "L-Disabled",
					FocusID:  "link-dis",
					TestID:   "link-dis",
					Disabled: true,
				}),
			),
			router.Breadcrumbs(router.BreadcrumbsProps{
				Separator: " > ",
				Items: []router.BreadcrumbItem{
					{Label: "App", To: "/"},
					{Label: "Section", Active: true},
				},
			}),
			router.Outlet(c),
		)
	}

	hist := router.NewHistory("/")
	app := func(c *matrix.Ctx) matrix.Node {
		return router.Router(router.Props{
			History: hist,
			OnBlocked: func(reason string, to router.Location) {
				blockedMsg = reason
			},
			Routes: []router.Route{
				{
					Path:      "/",
					Component: rootLayout,
					Children: []router.Route{
						{
							Path:      "",
							Component: homeScreen,
							BeforeLeave: func(ctx router.GuardContext) router.GuardResult {
								if blockLeave {
									return router.Deny("save first")
								}
								return router.Allow()
							},
						},
						{Path: "settings", Component: settingsScreen},
						{Path: "guarded", Component: guardedScreen},
					},
				},
			},
		})
	}

	h, err := matrix.NewTestApp(app, 80, 14)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("HOME_BODY") || !h.Contains("App > Section") || !h.Contains("Settings (2)") {
		t.Fatalf("unexpected initial render:\n%s", h.ScreenText())
	}

	// Disabled link does not navigate.
	h.ClickTestID("link-dis")
	if hist.Current().Location.Path != "/" {
		t.Fatal("disabled link should not navigate")
	}

	// BeforeLeave blocks navigation via Link click.
	h.ClickTestID("link-settings")
	if hist.Current().Location.Path != "/" || blockedMsg != "save first" || !h.Contains("BLOCKED:save first") {
		t.Fatalf("expected BeforeLeave block, path=%q blocked=%q\n%s", hist.Current().Location.Path, blockedMsg, h.ScreenText())
	}

	// Allow leave and navigate via TabBar click on "Settings (2)".
	blockLeave = false
	if !h.ClickText("Settings (2)") {
		t.Fatal("expected clickable tab 'Settings (2)'")
	}
	if hist.Current().Location.Path != "/settings" || !h.Contains("SETTINGS_BODY") {
		t.Fatalf("expected TabBar click to navigate to /settings, got %q\n%s", hist.Current().Location.Path, h.ScreenText())
	}

	// Focus link-home and activate via Space key.
	h.Engine().SetFocus("link-home")
	h.Flush()
	h.Press(term.KeySpace)
	if hist.Current().Location.Path != "/" || !h.Contains("HOME_BODY") {
		t.Fatalf("expected Space on Link to navigate to '/', got %q", hist.Current().Location.Path)
	}
}

func TestRouterInitialHistorySnapshotAndHooksOutsideRouter(t *testing.T) {
	snap := router.Snapshot{
		Entries: []router.HistoryEntry{
			{Location: router.ParseLocation("/a"), FocusID: "a-btn"},
			{Location: router.ParseLocation("/b?mode=edit"), FocusID: "b-btn"},
		},
		Index: 1,
	}

	pageA := func(c *matrix.Ctx) matrix.Node {
		return testBtn("ABtn", "a-btn", "", nil)
	}
	pageB := func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(
			matrix.HostProps{},
			matrix.Text("PAGE_B:"+router.UseQuery(c).Get("mode")),
			testBtn("BBtn", "b-btn", "", nil),
		)
	}

	app := func(c *matrix.Ctx) matrix.Node {
		return matrix.StrictMode(
			router.Router(router.Props{
				InitialHistory: &snap,
				Routes: []router.Route{
					{Path: "/a", Component: pageA},
					{Path: "/b", Component: pageB},
				},
			}),
		)
	}

	h, err := matrix.NewTestApp(app, 50, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("PAGE_B:edit") {
		t.Fatalf("expected restored /b?mode=edit, got:\n%s", h.ScreenText())
	}
	if got := h.Engine().ActiveFocusID(); got != "b-btn" {
		t.Fatalf("expected restored initial FocusID b-btn, got %q", got)
	}

	// Verify hooks called outside Router do not panic.
	outsideApp := func(c *matrix.Ctx) matrix.Node {
		rh := router.UseRouter(c)
		loc := router.UseLocation(c)
		params := router.UseParams(c)
		q := router.UseQuery(c)
		m, ok := router.UseMatch(c, "/x")
		nav := router.UseNavigate(c)
		nav("/y")
		rh.Replace("/z")
		_ = rh.Back()
		_ = rh.Forward()
		_ = rh.Go(-1)
		_ = router.Outlet(c)
		return matrix.Text(fmt.Sprintf("OUT:%s:%d:%d:%v:%v", loc.Path, params.Len(), q.Len(), ok, m == nil))
	}
	hOut, err := matrix.NewTestApp(outsideApp, 50, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer hOut.Close()
	if !hOut.Contains("OUT:/:0:0:false:true") {
		t.Fatalf("unexpected outside hooks render:\n%s", hOut.ScreenText())
	}
}

// A History navigated before any Router is bound to it (for example a startup deep link pushed
// from command-line arguments) has not run any enter guard yet: the Router that mounts on it
// must still keep a denied screen from rendering.
func TestRouterGuardsLocationNavigatedBeforeMount(t *testing.T) {
	routes := []router.Route{
		{Path: "/", Component: func(c *matrix.Ctx) matrix.Node { return matrix.Text("HOME") }},
		{Path: "/other", Component: func(c *matrix.Ctx) matrix.Node { return matrix.Text("OTHER") }},
		{
			Path:      "/admin",
			Component: func(c *matrix.Ctx) matrix.Node { return matrix.Text("ADMIN_SECRET") },
			Guard:     func(router.GuardContext) router.GuardResult { return router.Deny("forbidden") },
		},
	}
	pushed := router.NewHistory("/")
	pushed.Push("/admin")
	walked := router.NewHistory("/")
	walked.Push("/admin")
	walked.Push("/other")
	walked.Back()

	for _, tc := range []struct {
		name string
		hist *router.History
	}{{"push", pushed}, {"back", walked}} {
		app := func(c *matrix.Ctx) matrix.Node {
			return router.Router(router.Props{History: tc.hist, Routes: routes})
		}
		h, err := matrix.NewTestApp(app, 60, 6)
		if err != nil {
			t.Fatal(err)
		}
		if h.Contains("ADMIN_SECRET") || tc.hist.BlockedReason() != "forbidden" {
			t.Errorf("%s: location reached before mount bypassed its guard (blocked=%q):\n%s", tc.name, tc.hist.BlockedReason(), h.ScreenText())
		}
		h.Close()
	}
}

// A navigation must not cost work proportional to the number of entries in the history stack:
// a long-running session would otherwise slow down with every screen it has ever visited.
func TestRouterNavigationCostIndependentOfHistoryLength(t *testing.T) {
	allocsPerNavigation := func(entries int) float64 {
		hist := router.NewHistory("/0")
		app := func(c *matrix.Ctx) matrix.Node {
			return router.Router(router.Props{History: hist, Routes: []router.Route{
				{Path: "/:n", Component: func(c *matrix.Ctx) matrix.Node { return matrix.Text("N" + router.UseParams(c).Get("n")) }},
			}})
		}
		h, err := matrix.NewTestApp(app, 40, 4)
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		for i := 0; i < entries; i++ {
			hist.Push(fmt.Sprintf("/%d?q=%d", i, i))
		}
		h.Flush()
		i := 0
		return testing.AllocsPerRun(10, func() {
			i++
			hist.Replace(fmt.Sprintf("/r%d?q=1", i%2))
			h.Flush()
		})
	}
	small, large := allocsPerNavigation(10), allocsPerNavigation(2000)
	if large > 2*small {
		t.Fatalf("a navigation allocates %.0f times with 2000 history entries but %.0f with 10", large, small)
	}
}

func TestCoverageBreadcrumbKeyboardAndDefaultLinkLabel(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		return router.Router(router.Props{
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

	h, err := matrix.NewTestApp(app, 60, 8)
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

func testDummy(c *matrix.Ctx) matrix.Node { return nil }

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
		return router.Router(router.Props{History: hist, Routes: routes})
	}
	h, err := matrix.NewTestApp(app, 40, 4)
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
		return router.Router(router.Props{
			History: hist,
			Routes:  []router.Route{{Path: "/users/:id", KeepAlive: true, Component: testKeptUser}},
		})
	}
	h, err := matrix.NewTestApp(app, 40, 4)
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
	if n := h.CountFibersNamed("testKeptUser"); n != router.DefaultMaxKeepAlive {
		t.Fatalf("%d kept-alive /users/:id screens are mounted after 201 distinct visits, want DefaultMaxKeepAlive=%d", n, router.DefaultMaxKeepAlive)
	}
}

func testKeptUser(c *matrix.Ctx) matrix.Node {
	n, _ := matrix.UseState(c, 0)
	return matrix.Text(fmt.Sprintf("USER %s %d", router.UseParams(c).Get("id"), n))
}

// Router callbacks may be invoked from any goroutine that navigates the (thread-safe) History
// while the router renders; this must not race.
func TestRouterCallbacksRaceFree(t *testing.T) {
	hist := router.NewHistory("/0")
	var navs atomic.Int64
	app := func(c *matrix.Ctx) matrix.Node {
		return router.Router(router.Props{
			History:    hist,
			OnNavigate: func(from, to router.Location) { navs.Add(1) },
			OnBlocked:  func(string, router.Location) {},
			Routes: []router.Route{
				{Path: "/:n", Component: func(c *matrix.Ctx) matrix.Node { return matrix.Text("N" + router.UseParams(c).Get("n")) }},
			},
		})
	}
	h, err := matrix.NewTestApp(app, 40, 4)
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
