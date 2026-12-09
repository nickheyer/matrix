// Command router-demo is a multi-screen tour of ext/router.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/router"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

var savePath = defaultSavePath()

func defaultSavePath() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "matrix-router-demo", "history.json")
}

func main() {
	if err := matrix.RunWith(root, matrix.WithTitle("Matrix Router Demo"), matrix.WithTheme(&style.TokyoNight)); err != nil {
		fmt.Fprintf(os.Stderr, "router-demo: %v\n", err)
		os.Exit(1)
	}
}

type profile struct {
	Name   string
	Email  string
	Digest bool
}

type leave struct {
	to     router.Location
	action router.NavAction
}

// demo is app state shared by guards and screens.
type demo struct {
	hist    *router.History
	user    string
	saved   profile
	dirty   bool // settings form has edits
	ask     func(leave)
	refresh func()
	toast   func(title, msg string, v ui.Variant)
	saveRev int
	resumed bool   // history came from disk at launch
	bad     string // save file there but unreadable
}

var demoCtx = matrix.NewContext[*demo]("demo", nil)

func newDemo() *demo {
	s := &demo{hist: router.NewHistory("/"), saved: profile{Digest: true}}
	s.toast = func(string, string, ui.Variant) {}
	s.refresh = func() {}
	data, err := os.ReadFile(savePath)
	if err == nil {
		err = s.hist.RestoreState(data)
	}
	switch {
	case err == nil:
		s.resumed = true
	case !errors.Is(err, fs.ErrNotExist):
		s.bad = err.Error()
	}
	return s
}

func root(c *matrix.Ctx) matrix.Node {
	ref := matrix.UseRef(c, (*demo)(nil))
	if ref.Current == nil {
		ref.Current = newDemo()
	}
	s := ref.Current
	_, bump := matrix.UseStateFunc(c, 0)
	s.refresh = func() { bump(func(n int) int { return n + 1 }) }
	routes := matrix.UseMemo(c, func() []router.Route { return appRoutes(s) }, matrix.OnMount)
	return matrix.Provider(demoCtx, s, router.Router(router.RouterProps{
		History:           s.hist,
		Routes:            routes,
		EnableHistoryKeys: true,
		FallbackTitle:     "Router demo",
	}))
}

func crumb(label string) map[string]any { return map[string]any{"breadcrumb": label} }

func projectCrumb(p router.Params) string {
	if pr, ok := findProject(p.Get("id")); ok {
		return pr.Name
	}
	return "#" + p.Get("id")
}

func docCrumb(p router.Params) string {
	rel := strings.Trim(p.Get("path"), "/")
	if rel == "" {
		return "Docs"
	}
	return rel[strings.LastIndex(rel, "/")+1:]
}

func appRoutes(s *demo) []router.Route {
	return []router.Route{{
		Path: "/", Title: "Home", Component: shell,
		Children: []router.Route{
			{Path: "", Title: "Home", Component: homeScreen},
			{Path: "projects", Title: "Projects", Component: projectsLayout, Children: []router.Route{
				{Path: "", Meta: crumb("Projects"), Component: projectsIndex},
				{Path: ":id", Title: "Project", Meta: map[string]any{"breadcrumb": projectCrumb}, Component: projectLayout, Children: []router.Route{
					{Path: "", Title: "Overview", Component: projectOverview},
					{Path: "tasks", Title: "Tasks", Component: projectTasks},
				}},
			}},
			{Path: "docs", Title: "Docs", Children: []router.Route{
				{Path: "*path", Meta: map[string]any{"breadcrumb": docCrumb}, Component: docsScreen},
			}},
			{Path: "notes", Title: "Notes", KeepAlive: true, Component: notesScreen},
			{Path: "scratch", Title: "Scratch", Component: scratchScreen},
			{Path: "admin", Title: "Admin", Guard: s.requireUser, Component: adminLayout, Children: []router.Route{
				{Path: "", Meta: crumb("Admin"), Component: adminHome},
				{Path: "settings", Title: "Settings", BeforeLeave: s.confirmLeave, Component: settingsScreen},
			}},
			{Path: "login", Title: "Sign in", Component: loginScreen},
			{Path: "session", Title: "Session", Component: sessionScreen},
			{Path: "*", Title: "Not found", Component: notFoundScreen},
		},
	}}
}

func (s *demo) requireUser(g router.GuardContext) router.GuardResult {
	if s.user != "" {
		return router.Allow()
	}
	return router.Redirect("/login?next=" + url.QueryEscape(g.To.String()))
}

func (s *demo) confirmLeave(g router.GuardContext) router.GuardResult {
	if !s.dirty {
		return router.Allow()
	}
	if s.ask != nil {
		s.ask(leave{to: g.To, action: g.Action})
	}
	return router.Deny("Settings has unsaved changes")
}

// resume retries a navigation BeforeLeave held back.
func (s *demo) resume(l leave) {
	if l.to.Key != "" {
		for i, e := range s.hist.Entries() {
			if e.Location.Key == l.to.Key {
				s.hist.Go(i - s.hist.Index())
				return
			}
		}
	}
	if l.action == router.NavReplace {
		s.hist.Replace(l.to.String())
		return
	}
	s.hist.Push(l.to.String())
}

func (s *demo) signIn(name string) {
	s.user = name
	if s.saved.Name == "" {
		s.saved.Name = name
		s.saved.Email = strings.ToLower(strings.ReplaceAll(name, " ", ".")) + "@example.com"
	}
	s.refresh()
	s.toast("Signed in", "Welcome, "+name, ui.VariantSuccess)
}

func (s *demo) signOut() {
	s.user = ""
	s.refresh()
	if loc := s.hist.Current().Location; strings.HasPrefix(loc.Path, "/admin") {
		s.hist.Replace("/login?next=" + url.QueryEscape(loc.String()))
	}
	s.toast("Signed out", "Admin is locked again", ui.VariantInfo)
}

func (s *demo) save() {
	data, err := s.hist.EncodeState()
	if err == nil {
		var pretty bytes.Buffer
		if json.Indent(&pretty, data, "", "  ") == nil {
			data = pretty.Bytes()
		}
		err = os.MkdirAll(filepath.Dir(savePath), 0o755)
	}
	if err == nil {
		err = os.WriteFile(savePath, data, 0o644)
	}
	if err != nil {
		s.toast("Save failed", err.Error(), ui.VariantDanger)
		return
	}
	s.saveRev++
	s.toast("Saved", fmt.Sprintf("%d entries written as JSON", len(s.hist.Entries())), ui.VariantSuccess)
}

func (s *demo) load() {
	data, err := os.ReadFile(savePath)
	if err == nil {
		err = s.hist.RestoreState(data)
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		s.toast("Nothing saved", "Press Ctrl+S first", ui.VariantWarning)
	case err != nil:
		s.toast("Restore failed", err.Error(), ui.VariantDanger)
	default:
		s.toast(fmt.Sprintf("Restored %d entries", len(s.hist.Entries())), s.hist.Current().Location.String(), ui.VariantSuccess)
	}
}

func (s *demo) forget() {
	if err := os.Remove(savePath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.toast("Delete failed", err.Error(), ui.VariantDanger)
		return
	}
	s.saveRev++
	s.toast("Forgotten", "Next launch starts fresh", ui.VariantInfo)
}

var mainTabs = []router.TabRoute{
	{To: "/", Label: "Home", Exact: true},
	{To: "/projects", Label: "Projects"},
	{To: "/docs", Label: "Docs"},
	{To: "/notes", Label: "Notes"},
	{To: "/scratch", Label: "Scratch"},
	{To: "/admin", Label: "Admin"},
	{To: "/session", Label: "Session"},
}

func shell(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)
	s := matrix.UseContext(c, demoCtx)
	r := router.UseRouter(c)
	win := matrix.UseWindowSize(c)
	toasts, setToasts := matrix.UseState(c, []ui.Toast(nil))
	timer := matrix.UseRef(c, matrix.Cleanup(nil))

	s.toast = func(title, msg string, v ui.Variant) {
		if timer.Current != nil {
			timer.Current()
		}
		setToasts([]ui.Toast{{ID: title, Title: title, Message: msg, Variant: v, OnDismiss: func() { setToasts(nil) }}})
		if svc := c.Services(); svc != nil && svc.Clock() != nil {
			timer.Current = svc.Clock().AfterFunc(3*time.Second, func() { setToasts(nil) })
		}
	}
	matrix.UseEffect(c, func() matrix.Cleanup {
		switch {
		case s.resumed:
			s.toast("Session restored", "Back where you saved. Session tab to forget it.", ui.VariantInfo)
		case s.bad != "":
			s.toast("Saved history ignored", s.bad, ui.VariantWarning)
		}
		return func() {
			if timer.Current != nil {
				timer.Current()
			}
		}
	}, matrix.OnMount)

	bindings := []keymap.Binding{
		{ID: "save", Keys: []string{"ctrl+s"}, Category: "History", Title: "Save history as JSON", ShortLabel: "Save", Priority: 90, Run: s.save},
		{ID: "load", Keys: []string{"ctrl+o"}, Category: "History", Title: "Load saved history", ShortLabel: "Load", Priority: 80, Run: s.load},
		{ID: "quit", Keys: []string{"ctrl+q"}, Category: "App", Title: "Quit", ShortLabel: "Quit", Priority: 95, Run: app.Quit},
	}
	for i, t := range mainTabs {
		bindings = append(bindings, keymap.Binding{
			ID: "tab-" + strconv.Itoa(i+1), Keys: []string{strconv.Itoa(i + 1)}, Category: "Tabs",
			Title: "Go to " + t.Label, HideFromHints: true,
			Run: func() {
				if r.Location.Canonical() != t.To {
					r.Navigate(t.To)
				}
			},
		})
	}
	km := keymap.UseKeymap(c, keymap.MustNewStrict(bindings...))

	// compact status bar for narrow terms
	hints := []ui.KeyHint{{Key: "Alt+←/→", Label: "History"}}
	hints = append(hints, km.Hints(min(3, max(1, (win.W-60)/14)))...)

	link := style.Style{FG: th.Accent, Attrs: style.AttrUnderline}
	arrow := func(glyph string, on bool, fn func() bool) matrix.Node {
		st := style.Style{FG: th.TextMuted, Attrs: style.AttrBold}
		if on {
			st.FG = th.Accent
		}
		return clickText(glyph, st, func() { fn() })
	}
	who := row(1, text("○ guest", th.TextMuted), clickText("sign in", link, func() { r.Navigate("/login") }))
	if s.user != "" {
		who = row(1, text("● "+s.user, th.Success, style.AttrBold), clickText("sign out", link, s.signOut))
	}

	left := []matrix.Node{matrix.Text(r.Location.String(), style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true})}
	if r.BlockedReason != "" {
		left = append(left, ui.Badge(ui.BadgeProps{Label: "✕ " + r.BlockedReason, Variant: ui.VariantDanger, TestID: "blocked"}))
	}

	return matrix.Col(
		matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), BG: th.Canvas}},
		matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(2), BG: th.Surface, Gap: 1, Padding: style.PadXY(1, 0), NoShrink: true}},
			matrix.Text("◆ ROUTER", style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
			router.TabRouter(router.TabRouterProps{Tabs: mainTabs, TestID: "main"}),
		),
		matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), Gap: 1, Padding: style.PadXY(1, 0), NoShrink: true}},
			arrow("◀", r.CanGoBack, r.Back),
			arrow("▶", r.CanGoForward, r.Forward),
			router.Breadcrumbs(router.BreadcrumbsProps{Separator: " › ", TestID: "crumbs"}),
			matrix.Spacer(),
			who,
		),
		matrix.Box(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden}},
			router.Outlet(c),
		),
		ui.StatusBar(ui.StatusBarProps{
			Left:  left,
			Hints: hints,
			Right: []matrix.Node{matrix.Text(fmt.Sprintf("%d/%d", s.hist.Index()+1, len(s.hist.Entries())), style.Style{FG: th.TextMuted, TextWrap: style.WrapNone})},
		}),
		ui.ToastStack(toasts),
	)
}

func clickText(label string, st style.Style, fn func()) matrix.Node {
	st.TextWrap = style.WrapNone
	return matrix.Box(
		matrix.HostProps{
			Style: style.Style{Height: style.Cells(1), NoShrink: true},
			Handlers: matrix.EventHandlers{OnClick: func(ev *matrix.SyntheticMouseEvent) {
				ev.StopPropagation()
				fn()
			}},
		},
		matrix.Text(label, st),
	)
}
