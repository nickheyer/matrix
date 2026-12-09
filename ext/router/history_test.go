package router_test

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/router"
)

func TestHistoryStackOperations(t *testing.T) {
	h := router.NewHistory("/home")
	if h.Current().Location.Path != "/home" || h.Index() != 0 {
		t.Fatalf("unexpected initial entry: %+v", h.Current())
	}
	if h.CanGoBack() || h.CanGoForward() {
		t.Fatal("expected CanGoBack and CanGoForward to be false initially")
	}

	h.Push("/users/1", router.WithState(map[string]string{"role": "admin"}), router.WithKey("k-u1"))
	h.Push("./edit")
	h.Push("?tab=security")
	h.Push("../settings")

	if got := h.Current().Location.String(); got != "/users/1/settings" {
		t.Fatalf("expected /users/1/settings, got %q", got)
	}
	if !h.CanGoBack() || h.CanGoForward() {
		t.Fatal("expected CanGoBack=true, CanGoForward=false")
	}

	if !h.Back() || h.Current().Location.String() != "/users/1/edit?tab=security" {
		t.Fatalf("unexpected after Back: %q", h.Current().Location.String())
	}
	if !h.CanGoForward() {
		t.Fatal("expected CanGoForward=true after Back")
	}
	if !h.Go(-2) || h.Current().Location.Path != "/users/1" {
		t.Fatalf("unexpected after Go(-2): %q", h.Current().Location.Path)
	}
	if h.Current().Location.Key != "k-u1" {
		t.Fatalf("expected custom key k-u1, got %q", h.Current().Location.Key)
	}
	if h.Go(0) || h.Go(-10) || h.Go(100) {
		t.Fatal("expected out-of-bounds or zero Go() to return false")
	}

	// Replace in place preserves forward stack.
	h.Replace("/users/99", router.WithFocusID("btn-save"))
	if h.Current().Location.Path != "/users/99" || !h.CanGoForward() {
		t.Fatalf("expected Replace to keep forward stack: idx=%d len=%d", h.Index(), len(h.Entries()))
	}

	// Push truncates forward stack.
	h.Push("/final")
	if h.CanGoForward() || len(h.Entries()) != 3 {
		t.Fatalf("expected Push to truncate forward history: len=%d", len(h.Entries()))
	}

	if !h.Back() || h.Current().Location.Path != "/users/99" {
		t.Fatal("expected Back to /users/99")
	}
	if !h.Forward() || h.Current().Location.Path != "/final" {
		t.Fatal("expected Forward to /final")
	}
	if h.Forward() {
		t.Fatal("expected Forward at end to return false")
	}
}

func TestHistoryGuardsAndBeforeLeave(t *testing.T) {
	dummy := func(c *matrix.Ctx) matrix.Node { return nil }
	authed := false
	dirty := false
	var navEvents []string
	var blockedEvents []string

	routes := []router.Route{
		{Path: "/home", Component: dummy},
		{Path: "/login", Component: dummy},
		{
			Path:      "/admin",
			Component: dummy,
			Guard: func(ctx router.GuardContext) router.GuardResult {
				if !authed {
					return router.Redirect("/login?next=" + ctx.To.Path)
				}
				return router.Allow()
			},
		},
		{
			Path:      "/secret",
			Component: dummy,
			Guard: func(ctx router.GuardContext) router.GuardResult {
				return router.Deny("forbidden")
			},
		},
		{
			Path:      "/editor/:id",
			Component: dummy,
			BeforeLeave: func(ctx router.GuardContext) router.GuardResult {
				if dirty {
					return router.Deny("unsaved changes")
				}
				return router.Allow()
			},
		},
		{Path: "/legacy/:id", Redirect: "/editor/:id"},
		{Path: "/loop-a", Redirect: "/loop-b"},
		{Path: "/loop-b", Redirect: "/loop-a"},
	}

	h := router.NewHistory("/home",
		router.WithRoutes(routes),
		router.WithOnNavigate(func(from, to router.Location) {
			navEvents = append(navEvents, from.Path+"->"+to.Path)
		}),
		router.WithOnBlocked(func(reason string, to router.Location) {
			blockedEvents = append(blockedEvents, reason+"@"+to.Path)
		}),
	)

	// Guard Redirect.
	h.Push("/admin")
	if h.Current().Location.Path != "/login" || h.Current().Location.Query.Get("next") != "/admin" {
		t.Fatalf("expected redirect to /login?next=/admin, got %q", h.Current().Location.String())
	}

	// Guard Deny.
	h.Push("/secret")
	if h.Current().Location.Path != "/login" || h.BlockedReason() != "forbidden" {
		t.Fatalf("expected blocked at /login with reason 'forbidden', got %q (%q)", h.Current().Location.Path, h.BlockedReason())
	}

	// Declarative Redirect with param interpolation.
	h.Push("/legacy/77")
	if h.Current().Location.Path != "/editor/77" || h.BlockedReason() != "" {
		t.Fatalf("expected /editor/77, got %q", h.Current().Location.Path)
	}

	// BeforeLeave Deny blocks both Push and Back.
	dirty = true
	h.Push("/home")
	if h.Current().Location.Path != "/editor/77" || h.BlockedReason() != "unsaved changes" {
		t.Fatalf("expected BeforeLeave to block Push, got %q", h.Current().Location.Path)
	}
	if h.Back() {
		t.Fatal("expected BeforeLeave to block Back")
	}

	// BeforeLeave allows once clean.
	dirty = false
	authed = true
	h.Push("/admin")
	if h.Current().Location.Path != "/admin" {
		t.Fatalf("expected /admin once authed, got %q", h.Current().Location.Path)
	}

	// Redirect loop guard.
	h.Push("/loop-a")
	if h.Current().Location.Path != "/admin" || h.BlockedReason() == "" {
		t.Fatalf("expected redirect loop to be blocked, got path=%q reason=%q", h.Current().Location.Path, h.BlockedReason())
	}

	if len(navEvents) == 0 || len(blockedEvents) < 3 {
		t.Fatalf("expected navigation and blocked callbacks, got nav=%v blocked=%v", navEvents, blockedEvents)
	}
}

func TestHistorySnapshotAndJSONRoundTrip(t *testing.T) {
	focusID := "input-1"
	h := router.NewHistory("/start", router.WithFocusReader(func() string {
		return focusID
	}))
	h.Push("/step2?filter=active", router.WithState(map[string]any{"count": 3}))
	focusID = "btn-submit"
	h.Push("/unserializable", router.WithState(func() {})) // func cannot marshal to JSON
	h.Back()

	data, err := h.EncodeState()
	if err != nil {
		t.Fatalf("EncodeState failed: %v", err)
	}

	restored := router.NewHistory("/")
	if err := restored.RestoreState(data); err != nil {
		t.Fatalf("RestoreState failed: %v", err)
	}

	if restored.Index() != h.Index() || len(restored.Entries()) != len(h.Entries()) {
		t.Fatalf("snapshot mismatch: idx %d vs %d, len %d vs %d",
			restored.Index(), h.Index(), len(restored.Entries()), len(h.Entries()))
	}
	cur := restored.Current()
	if cur.Location.Path != "/step2" || cur.Location.Query.Get("filter") != "active" {
		t.Fatalf("unexpected restored location: %+v", cur.Location)
	}
	if restored.Entries()[0].FocusID != "input-1" || restored.Entries()[1].FocusID != "btn-submit" {
		t.Fatalf("expected FocusID snapshots preserved, got %+v", restored.Entries())
	}

	if err := restored.RestoreState([]byte("{bad json")); err == nil {
		t.Fatal("expected error on invalid JSON")
	}
	if err := restored.RestoreSnapshot(router.Snapshot{}); err == nil {
		t.Fatal("expected error on empty snapshot")
	}
	if err := restored.RestoreSnapshot(router.Snapshot{Entries: []router.HistoryEntry{{Location: router.ParseLocation("/")}}, Index: 5}); err == nil {
		t.Fatal("expected error on out-of-range snapshot index")
	}
}

func TestHistoryConcurrentAccess(t *testing.T) {
	h := router.NewHistory("/0")
	unsub := h.Subscribe(func() {
		_ = h.Current()
	})
	defer unsub()

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				h.Push("/item")
				_ = h.CanGoBack()
				_ = h.CanGoForward()
				_ = h.Entries()
				h.Back()
				h.Forward()
				_, _ = h.EncodeState()
			}
		}(g)
	}
	wg.Wait()
}

func TestRelativeLocationsAndBeforeLeaveParentGuards(t *testing.T) {
	// 1. resolveRelativeLocation via History.Push for ".?k=v", "..?k=v", and bare relative paths.
	hRel := router.NewHistory("/users/42")
	hRel.Push(".?k=v")
	if got := hRel.Current().Location.String(); got != "/users/42?k=v" {
		t.Fatalf("expected .?k=v -> /users/42?k=v, got %q", got)
	}
	hRel.Push("..?k=v")
	if got := hRel.Current().Location.String(); got != "/users?k=v" {
		t.Fatalf("expected ..?k=v -> /users?k=v, got %q", got)
	}
	hRel.Push("42")
	if got := hRel.Current().Location.String(); got != "/users/42" {
		t.Fatalf("expected bare relative '42' -> /users/42, got %q", got)
	}
	hRel.Push("edit?mode=full")
	if got := hRel.Current().Location.String(); got != "/users/42/edit?mode=full" {
		t.Fatalf("expected bare relative 'edit?mode=full' -> /users/42/edit?mode=full, got %q", got)
	}

	// 2. BeforeLeave leaf GuardRedirect resolves relative to from.Path, still runs ancestor
	//    BeforeLeave guards (GuardDeny wins), and validates destination enter guards.
	dummy := func(c *matrix.Ctx) matrix.Node { return nil }
	parentDeny := true
	destDeny := false

	routes := []router.Route{
		{
			Path:      "/org/:org",
			Component: dummy,
			BeforeLeave: func(ctx router.GuardContext) router.GuardResult {
				if parentDeny {
					return router.Deny("org locked")
				}
				return router.Allow()
			},
			Children: []router.Route{
				{
					Path:      "edit",
					Component: dummy,
					BeforeLeave: func(ctx router.GuardContext) router.GuardResult {
						if ctx.To.Path == "/home" {
							return router.Redirect("../review")
						}
						if ctx.To.Path == "/escape" {
							return router.Redirect("/confirm")
						}
						return router.Allow()
					},
				},
				{Path: "review", Component: dummy},
			},
		},
		{Path: "/home", Component: dummy},
		{Path: "/escape", Component: dummy},
		{
			Path:      "/confirm",
			Component: dummy,
			Guard: func(ctx router.GuardContext) router.GuardResult {
				if destDeny {
					return router.Deny("confirm blocked")
				}
				return router.Allow()
			},
		},
	}

	h := router.NewHistory("/org/acme/edit", router.WithRoutes(routes))

	// Leaf redirects "../review" relative to from.Path (/org/acme/edit -> /org/acme/review),
	// staying inside /org/acme so parent BeforeLeave is not triggered.
	h.Push("/home")
	if got := h.Current().Location.Path; got != "/org/acme/review" {
		t.Fatalf("expected relative leaf BeforeLeave redirect to /org/acme/review, got %q", got)
	}

	// Reset to /org/acme/edit and navigate to /escape -> leaf redirects to /confirm (exits /org/acme),
	// parent BeforeLeave MUST still run and GuardDeny wins!
	h.Push("/org/acme/edit")
	h.Push("/escape")
	if h.Current().Location.Path != "/org/acme/edit" || h.BlockedReason() != "org locked" {
		t.Fatalf("expected ancestor GuardDeny to win over leaf GuardRedirect, path=%q reason=%q",
			h.Current().Location.Path, h.BlockedReason())
	}

	// Allow parent BeforeLeave, but block destination /confirm via enter Guard -> destination validated!
	parentDeny = false
	destDeny = true
	h.Push("/escape")
	if h.Current().Location.Path != "/org/acme/edit" || h.BlockedReason() != "confirm blocked" {
		t.Fatalf("expected destination enter guard to validate redirected target, path=%q reason=%q",
			h.Current().Location.Path, h.BlockedReason())
	}

	// Allow destination too -> navigation succeeds to /confirm.
	destDeny = false
	h.Push("/escape")
	if h.Current().Location.Path != "/confirm" || h.BlockedReason() != "" {
		t.Fatalf("expected successful redirect to /confirm, path=%q reason=%q",
			h.Current().Location.Path, h.BlockedReason())
	}
}

// When an older navigation commits while a newer one is still running its guards, the newer
// one is re-evaluated against the location the older one reached instead of being dropped:
// the most recent navigation request wins, and it asks the BeforeLeave of the screen it
// actually leaves.
func TestHistoryNewerNavigationWinsOverOlderCommit(t *testing.T) {
	aEntered := make(chan struct{})
	releaseA := make(chan struct{})
	bEntered := make(chan struct{}, 2)
	releaseB := make(chan struct{})
	var leftA []string
	dummy := func(c *matrix.Ctx) matrix.Node { return nil }
	routes := []router.Route{
		{Path: "/", Component: dummy},
		{
			Path:      "/a",
			Component: dummy,
			Guard: func(router.GuardContext) router.GuardResult {
				close(aEntered)
				<-releaseA
				return router.Allow()
			},
			BeforeLeave: func(ctx router.GuardContext) router.GuardResult {
				leftA = append(leftA, ctx.To.Path)
				return router.Allow()
			},
		},
		{Path: "/b", Component: dummy, Guard: func(router.GuardContext) router.GuardResult {
			bEntered <- struct{}{}
			<-releaseB
			return router.Allow()
		}},
	}
	h := router.NewHistory("/", router.WithRoutes(routes))

	aDone, bDone := make(chan struct{}), make(chan struct{})
	go func() { defer close(aDone); h.Push("/a") }()
	<-aEntered
	go func() { defer close(bDone); h.Push("/b") }()
	<-bEntered
	close(releaseA) // the older navigation commits while the newer one's guard still runs
	<-aDone
	close(releaseB)
	<-bDone

	if got := h.Current().Location.Path; got != "/b" {
		t.Fatalf("newer navigation to /b was lost: at %q, entries=%+v", got, h.Entries())
	}
	if n := len(h.Entries()); n != 3 {
		t.Fatalf("expected [/ /a /b], got %+v", h.Entries())
	}
	if len(leftA) != 1 || leftA[0] != "/b" {
		t.Fatalf("BeforeLeave of /a asked with %v, want [/b]", leftA)
	}
}

// Random sequences of navigations, guard decisions and JSON round trips keep the stack
// consistent: the index stays in range, every entry has a unique key, and no entry is left on
// a route that redirects.
func TestHistoryRandomOperationsKeepStackConsistent(t *testing.T) {
	dummy := func(c *matrix.Ctx) matrix.Node { return nil }
	for seed := uint64(1); seed <= 100; seed++ {
		rng := rand.New(rand.NewPCG(seed, 9))
		deny := map[string]bool{}
		routes := []router.Route{
			{Path: "/", Component: dummy},
			{Path: "/r/:n", Redirect: "/p/:n"},
			{
				Path:      "/p/:n",
				Component: dummy,
				Guard: func(ctx router.GuardContext) router.GuardResult {
					if deny[ctx.Params.Get("n")] {
						return router.Deny("denied")
					}
					return router.Allow()
				},
				BeforeLeave: func(ctx router.GuardContext) router.GuardResult {
					if ctx.Params.Get("n") == "3" && ctx.To.Path == "/" {
						return router.Redirect("/r/4")
					}
					return router.Allow()
				},
			},
			{Path: "/loop", Redirect: "/loop"},
		}
		h := router.NewHistory("/", router.WithRoutes(routes))
		for step := 0; step < 80; step++ {
			n := fmt.Sprint(rng.IntN(6))
			switch rng.IntN(10) {
			case 0:
				h.Push("/p/" + n)
			case 1:
				h.Push("/r/" + n)
			case 2:
				h.Replace("/p/" + n)
			case 3:
				h.Push("/")
			case 4:
				h.Back()
			case 5:
				h.Forward()
			case 6:
				h.Go(rng.IntN(5) - 2)
			case 7:
				deny[n] = !deny[n]
			case 8:
				h.Push("/loop")
			case 9:
				data, err := h.EncodeState()
				if err != nil {
					t.Fatal(err)
				}
				if err := h.RestoreState(data); err != nil {
					t.Fatal(err)
				}
			}
			entries := h.Entries()
			if h.Index() < 0 || h.Index() >= len(entries) {
				t.Fatalf("seed %d step %d: index %d out of range [0, %d)", seed, step, h.Index(), len(entries))
			}
			seen := map[string]bool{}
			for _, e := range entries {
				if e.Location.Key == "" || seen[e.Location.Key] {
					t.Fatalf("seed %d step %d: empty or duplicate key %q in %+v", seed, step, e.Location.Key, entries)
				}
				seen[e.Location.Key] = true
				if e.Location.Path == "/loop" || strings.HasPrefix(e.Location.Path, "/r/") {
					t.Fatalf("seed %d step %d: entry left on redirecting route %q", seed, step, e.Location.Path)
				}
			}
		}
	}
}
