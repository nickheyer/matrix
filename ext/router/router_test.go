package router_test

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/router"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/testutil"
	"github.com/nickheyer/matrix/ui"
)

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
		return router.Router(router.RouterProps{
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

	h, err := testutil.New(app, 80, 12)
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
		return router.Router(router.RouterProps{
			History:       hist2,
			FallbackTitle: "Default App",
			Routes: []router.Route{
				{Path: "/bare", Component: aboutPage},
			},
		})
	}
	h2, err := testutil.New(app2, 40, 6)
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
			ui.Button(ui.ButtonProps{
				Label:   "IncAlpha",
				FocusID: "alpha-1",
				TestID:  "alpha-inc",
				OnClick: func() { setCount(count + 1) },
			}),
			ui.Button(ui.ButtonProps{
				Label:   "GoBeta",
				FocusID: "alpha-2",
				TestID:  "go-beta",
				OnClick: func() { nav("/beta") },
			}),
		)
	}

	betaPage := func(c *matrix.Ctx) matrix.Node {
		r := router.UseRouter(c)
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Gap: 1}},
			matrix.Text("BETA_SCREEN"),
			ui.Button(ui.ButtonProps{
				Label:   "BetaAction",
				FocusID: "beta-1",
				TestID:  "beta-btn",
				OnClick: func() {},
			}),
			ui.Button(ui.ButtonProps{
				Label:   "BackBtn",
				FocusID: "beta-2",
				TestID:  "beta-back",
				OnClick: func() { r.Back() },
			}),
		)
	}

	app := func(c *matrix.Ctx) matrix.Node {
		return router.Router(router.RouterProps{
			InitialPath:       "/alpha",
			EnableHistoryKeys: true,
			Routes: []router.Route{
				{Path: "/alpha", Title: "Alpha", KeepAlive: true, Component: alphaPage},
				{Path: "/beta", Title: "Beta", KeepAlive: true, Component: betaPage},
			},
		})
	}

	h, err := testutil.New(app, 60, 14)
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

func TestRouterHistoryKeysStopPropagation(t *testing.T) {
	hist := router.NewHistory("/one")
	var leaked []string

	earlierWatcher := func(c *matrix.Ctx) matrix.Node {
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Mod == term.ModAlt && (ev.Key == term.KeyLeft || ev.Key == term.KeyRight) {
				leaked = append(leaked, ev.KeyEvent.String())
			}
		})
		return nil
	}

	screen := func(c *matrix.Ctx) matrix.Node {
		r := router.UseRouter(c)
		return matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 2}},
			ui.Button(ui.ButtonProps{Label: "LeftBtn", FocusID: "btn-left"}),
			ui.Button(ui.ButtonProps{Label: "RightBtn", FocusID: "btn-right"}),
			matrix.Text("PAGE:"+r.Location.Path),
		)
	}

	app := func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(
			matrix.HostProps{},
			matrix.FC0(earlierWatcher),
			router.Router(router.RouterProps{
				History:           hist,
				EnableHistoryKeys: true,
				Routes: []router.Route{
					{Path: "/one", Component: screen},
					{Path: "/two", Component: screen},
				},
			}),
		)
	}

	h, err := testutil.NewWithOptions(app, 60, 6, matrix.WithSpatialNavigation())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// At boundary (/one), Alt+Left cannot go back -> does NOT stop propagation,
	// so earlier UseKey receives it and spatial nav moves focus from btn-right -> btn-left.
	h.Engine().SetFocus("btn-right")
	h.Flush()
	h.SendKey(term.KeyEvent{Key: term.KeyLeft, Mod: term.ModAlt})
	if len(leaked) != 1 || leaked[0] != "alt+left" {
		t.Fatalf("expected unhandled alt+left to bubble to UseKey, got %v", leaked)
	}
	if got := h.Engine().ActiveFocusID(); got != "btn-left" {
		t.Fatalf("expected spatial nav to move focus left when Back() did not handle key, got %q", got)
	}

	// Push /two, focus btn-right, then Alt+Left handles Back and MUST call StopPropagation().
	hist.Push("/two")
	h.Flush()
	h.Engine().SetFocus("btn-right")
	h.Flush()
	leaked = nil
	h.SendKey(term.KeyEvent{Key: term.KeyLeft, Mod: term.ModAlt})
	if hist.Current().Location.Path != "/one" {
		t.Fatalf("expected Back to /one, got %q", hist.Current().Location.Path)
	}
	if len(leaked) != 0 {
		t.Fatalf("expected handled alt+left to call StopPropagation, leaked=%v", leaked)
	}

	// Alt+Right handles Forward and MUST call StopPropagation() (and restore btn-right without spatial move).
	h.SendKey(term.KeyEvent{Key: term.KeyRight, Mod: term.ModAlt})
	if hist.Current().Location.Path != "/two" {
		t.Fatalf("expected Forward to /two, got %q", hist.Current().Location.Path)
	}
	if len(leaked) != 0 {
		t.Fatalf("expected handled alt+right to call StopPropagation, leaked=%v", leaked)
	}
	if got := h.Engine().ActiveFocusID(); got != "btn-right" {
		t.Fatalf("expected focus restored to btn-right without spatial nav leak, got %q", got)
	}
}

func TestRouterLinkBreadcrumbsTabRouterAndGuards(t *testing.T) {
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
			router.TabRouter(router.TabRouterProps{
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
		return router.Router(router.RouterProps{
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

	h, err := testutil.New(app, 80, 14)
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

	// Allow leave and navigate via TabRouter click on "Settings (2)".
	blockLeave = false
	if !h.ClickText("Settings (2)") {
		t.Fatal("expected clickable tab 'Settings (2)'")
	}
	if hist.Current().Location.Path != "/settings" || !h.Contains("SETTINGS_BODY") {
		t.Fatalf("expected TabRouter click to navigate to /settings, got %q\n%s", hist.Current().Location.Path, h.ScreenText())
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
		return ui.Button(ui.ButtonProps{Label: "ABtn", FocusID: "a-btn"})
	}
	pageB := func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(
			matrix.HostProps{},
			matrix.Text("PAGE_B:"+router.UseQuery(c).Get("mode")),
			ui.Button(ui.ButtonProps{Label: "BBtn", FocusID: "b-btn"}),
		)
	}

	app := func(c *matrix.Ctx) matrix.Node {
		return matrix.StrictMode(
			router.Router(router.RouterProps{
				InitialHistory: &snap,
				Routes: []router.Route{
					{Path: "/a", Component: pageA},
					{Path: "/b", Component: pageB},
				},
			}),
		)
	}

	h, err := testutil.New(app, 50, 8)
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
	hOut, err := testutil.New(outsideApp, 50, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer hOut.Close()
	if !hOut.Contains("OUT:/:0:0:false:true") {
		t.Fatalf("unexpected outside hooks render:\n%s", hOut.ScreenText())
	}
}

func TestRouterKeepAliveIsolatesDynamicParamInstances(t *testing.T) {
	userPage := func(c *matrix.Ctx) matrix.Node {
		id := router.UseParams(c).Get("id")
		count, setCount := matrix.UseState(c, 0)
		return matrix.Col(
			matrix.HostProps{},
			matrix.Text(fmt.Sprintf("USER=%s COUNT=%d", id, count)),
			ui.Button(ui.ButtonProps{
				Label:   "Bump",
				TestID:  "bump-" + id,
				OnClick: func() { setCount(count + 1) },
			}),
		)
	}

	orgLayout := func(c *matrix.Ctx) matrix.Node {
		org := router.UseParams(c).Get("org")
		orgCount, setOrgCount := matrix.UseState(c, 0)
		return matrix.Col(
			matrix.HostProps{},
			matrix.Text(fmt.Sprintf("ORG=%s ORG_COUNT=%d", org, orgCount)),
			ui.Button(ui.ButtonProps{
				Label:   "BumpOrg",
				TestID:  "bump-org-" + org,
				OnClick: func() { setOrgCount(orgCount + 1) },
			}),
			router.Outlet(c),
		)
	}

	repoPage := func(c *matrix.Ctx) matrix.Node {
		p := router.UseParams(c)
		repo := p.Get("repo")
		repoCount, setRepoCount := matrix.UseState(c, 0)
		return matrix.Col(
			matrix.HostProps{},
			matrix.Text(fmt.Sprintf("REPO=%s REPO_COUNT=%d", repo, repoCount)),
			ui.Button(ui.ButtonProps{
				Label:   "BumpRepo",
				TestID:  "bump-repo-" + p.Get("org") + "-" + repo,
				OnClick: func() { setRepoCount(repoCount + 1) },
			}),
		)
	}

	hist := router.NewHistory("/users/1")
	app := func(c *matrix.Ctx) matrix.Node {
		return router.Router(router.RouterProps{
			History: hist,
			Routes: []router.Route{
				{Path: "/users/:id", KeepAlive: true, Component: userPage},
				{
					Path:      "/orgs/:org",
					KeepAlive: true,
					Component: orgLayout,
					Children: []router.Route{
						{Path: "repos/:repo", KeepAlive: true, Component: repoPage},
					},
				},
			},
		})
	}

	h, err := testutil.New(app, 60, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Increment /users/1 twice -> COUNT=2.
	h.ClickTestID("bump-1")
	h.ClickTestID("bump-1")
	if !h.Contains("USER=1 COUNT=2") {
		t.Fatalf("expected USER=1 COUNT=2, got:\n%s", h.ScreenText())
	}

	// Switch to /users/2 -> MUST have independent state COUNT=0, increment to 1.
	hist.Push("/users/2")
	h.Flush()
	if !h.Contains("USER=2 COUNT=0") {
		t.Fatalf("expected USER=2 COUNT=0 (isolated from /users/1), got:\n%s", h.ScreenText())
	}
	h.ClickTestID("bump-2")
	if !h.Contains("USER=2 COUNT=1") {
		t.Fatalf("expected USER=2 COUNT=1, got:\n%s", h.ScreenText())
	}

	// Back to /users/1 -> MUST still be COUNT=2; then /users/2 -> MUST still be COUNT=1.
	hist.Push("/users/1")
	h.Flush()
	if !h.Contains("USER=1 COUNT=2") {
		t.Fatalf("expected preserved USER=1 COUNT=2, got:\n%s", h.ScreenText())
	}
	hist.Push("/users/2")
	h.Flush()
	if !h.Contains("USER=2 COUNT=1") {
		t.Fatalf("expected preserved USER=2 COUNT=1, got:\n%s", h.ScreenText())
	}

	// Nested KeepAlive dynamic parent + dynamic child isolation.
	hist.Push("/orgs/acme/repos/alpha")
	h.Flush()
	h.ClickTestID("bump-org-acme")
	h.ClickTestID("bump-repo-acme-alpha")
	if !h.Contains("ORG=acme ORG_COUNT=1") || !h.Contains("REPO=alpha REPO_COUNT=1") {
		t.Fatalf("unexpected acme/alpha counts:\n%s", h.ScreenText())
	}

	hist.Push("/orgs/acme/repos/beta")
	h.Flush()
	if !h.Contains("ORG=acme ORG_COUNT=1") || !h.Contains("REPO=beta REPO_COUNT=0") {
		t.Fatalf("expected same acme org state=1 and fresh beta repo state=0:\n%s", h.ScreenText())
	}

	hist.Push("/orgs/other/repos/alpha")
	h.Flush()
	if !h.Contains("ORG=other ORG_COUNT=0") || !h.Contains("REPO=alpha REPO_COUNT=0") {
		t.Fatalf("expected isolated other org and alpha repo state=0:\n%s", h.ScreenText())
	}

	hist.Push("/orgs/acme/repos/alpha")
	h.Flush()
	if !h.Contains("ORG=acme ORG_COUNT=1") || !h.Contains("REPO=alpha REPO_COUNT=1") {
		t.Fatalf("expected preserved acme/alpha state=1:\n%s", h.ScreenText())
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
			return router.Router(router.RouterProps{History: tc.hist, Routes: routes})
		}
		h, err := testutil.New(app, 60, 6)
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
			return router.Router(router.RouterProps{History: hist, Routes: []router.Route{
				{Path: "/:n", Component: func(c *matrix.Ctx) matrix.Node { return matrix.Text("N" + router.UseParams(c).Get("n")) }},
			}})
		}
		h, err := testutil.New(app, 40, 4)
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

// When a Router mounts on a History whose current entry it redirects (or denies), components
// that subscribed to the History earlier are notified like for any other change.
func TestRouterMountResolvingCurrentEntryNotifiesSubscribers(t *testing.T) {
	hist := router.NewHistory("/old")
	var setShow func(bool)
	pathLabel := func(c *matrix.Ctx) matrix.Node {
		p := matrix.UseSyncExternalStore(c, hist.Subscribe, func() string { return hist.Current().Location.Path })
		return matrix.Text("LABEL:" + p)
	}
	app := func(c *matrix.Ctx) matrix.Node {
		show, set := matrix.UseState(c, false)
		setShow = set
		var r matrix.Node
		if show {
			r = router.Router(router.RouterProps{History: hist, Routes: []router.Route{
				{Path: "/old", Redirect: "/new"},
				{Path: "/new", Component: func(c *matrix.Ctx) matrix.Node { return matrix.Text("NEW_PAGE") }},
			}})
		}
		return matrix.Col(matrix.HostProps{}, matrix.FC0(pathLabel), r)
	}
	h, err := testutil.New(app, 40, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if !h.Contains("LABEL:/old") {
		t.Fatalf("setup:\n%s", h.ScreenText())
	}
	setShow(true) // the Router mounts after the label subscribed
	h.Flush()
	if !h.Contains("NEW_PAGE") || !h.Contains("LABEL:/new") {
		t.Fatalf("subscriber not notified of the redirect resolved on mount:\n%s", h.ScreenText())
	}
}

func keptCounterScreen(c *matrix.Ctx) matrix.Node {
	id := router.UseParams(c).Get("id")
	n, setN := matrix.UseState(c, 0)
	return matrix.Row(matrix.HostProps{},
		matrix.Text(fmt.Sprintf("KEPT %s=%d ", id, n)),
		ui.Button(ui.ButtonProps{Label: "+", TestID: "bump-" + id, OnClick: func() { setN(n + 1) }}),
	)
}

// Random navigations between KeepAlive instances and a plain route, checked against an LRU
// model: the MaxKeepAlive most recently shown instances keep their state, older ones start
// afresh, the visible screen is never discarded, and no more than MaxKeepAlive stay mounted.
func TestRouterKeepAliveKeepsMostRecentlyShownInstances(t *testing.T) {
	const limit = 3
	for seed := uint64(1); seed <= 10; seed++ {
		rng := rand.New(rand.NewPCG(seed, 7))
		hist := router.NewHistory("/other")
		app := func(c *matrix.Ctx) matrix.Node {
			return router.Router(router.RouterProps{
				History:      hist,
				MaxKeepAlive: limit,
				Routes: []router.Route{
					{Path: "/users/:id", KeepAlive: true, Component: keptCounterScreen},
					{Path: "/other", Component: func(c *matrix.Ctx) matrix.Node { return matrix.Text("OTHER") }},
				},
			})
		}
		h, err := testutil.New(app, 60, 4)
		if err != nil {
			t.Fatal(err)
		}
		var lru []string // least recently shown first
		counts := map[string]int{}
		for step := 0; step < 60; step++ {
			if rng.IntN(5) == 0 {
				hist.Push("/other")
				h.Flush()
				if !h.Contains("OTHER") {
					t.Fatalf("seed %d step %d: /other not shown:\n%s", seed, step, h.ScreenText())
				}
			} else {
				id := fmt.Sprint(rng.IntN(6))
				hist.Push("/users/" + id)
				h.Flush()
				if i := slices.Index(lru, id); i >= 0 {
					lru = slices.Delete(lru, i, i+1)
				} else {
					counts[id] = 0
				}
				if lru = append(lru, id); len(lru) > limit {
					delete(counts, lru[0])
					lru = lru[1:]
				}
				if want := fmt.Sprintf("KEPT %s=%d ", id, counts[id]); !h.Contains(want) {
					t.Fatalf("seed %d step %d: want %q (most recent last: %v):\n%s", seed, step, want, lru, h.ScreenText())
				}
				if rng.IntN(2) == 0 {
					h.ClickTestID("bump-" + id)
					counts[id]++
				}
			}
			if n := countFibersNamed(h.Engine().FiberTreeSnapshot(), "keptCounterScreen"); n > limit {
				t.Fatalf("seed %d step %d: %d KeepAlive instances mounted, MaxKeepAlive is %d", seed, step, n, limit)
			}
		}
		h.Close()
	}
}
