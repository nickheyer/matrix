// Command router demonstrates ext/router: nested Outlet layouts, URL params, KeepAlive tabs,
// navigation guards, Breadcrumbs, Link, and Alt+Left/Right history.
package main

import (
	"fmt"
	"os"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/ext/router"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

type service struct {
	ID      string
	Name    string
	Region  string
	Status  string
	Latency string
}

var services = []service{
	{ID: "api-edge", Name: "Edge Gateway", Region: "us-west-2", Status: "healthy", Latency: "4.2ms"},
	{ID: "auth-core", Name: "Auth Core", Region: "us-east-1", Status: "healthy", Latency: "7.8ms"},
	{ID: "billing-q", Name: "Billing Queue", Region: "eu-central-1", Status: "degraded", Latency: "31.4ms"},
	{ID: "ingest-01", Name: "Telemetry Ingest", Region: "ap-northeast-1", Status: "healthy", Latency: "11.0ms"},
}

func main() {
	if err := matrix.RunWith(App,
		matrix.WithTitle("Matrix Router Example"),
		matrix.WithTheme(&style.TokyoNight),
		devtools.Option(),
	); err != nil {
		fmt.Fprintln(os.Stderr, "router:", err)
		os.Exit(1)
	}
}

// App mounts the declarative route tree.
func App(c *matrix.Ctx) matrix.Node {
	dirty, setDirty := matrix.UseState(c, false)
	return router.Router(router.RouterProps{
		InitialPath: "/",
		Routes: []router.Route{
			{
				Path:      "/",
				Title:     "Root",
				Component: shellLayout,
				Children: []router.Route{
					{Path: "", Title: "Overview", Component: overviewPage},
					{Path: "services", Title: "Services", KeepAlive: true, Component: servicesPage},
					{Path: "services/:id", Title: "Service Detail", Component: serviceDetailPage},
					{
						Path:  "settings",
						Title: "Settings",
						BeforeLeave: func(ctx router.GuardContext) router.GuardResult {
							if dirty {
								return router.Deny("Unsaved settings changes block leaving to " + ctx.To.Path)
							}
							return router.Allow()
						},
						Component: func(c *matrix.Ctx) matrix.Node {
							return matrix.FC(settingsPage, settingsProps{dirty: dirty, setDirty: setDirty})
						},
					},
					{Path: "*rest", Title: "Not Found", Component: notFoundPage},
				},
			},
		},
	})
}

func shellLayout(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)
	r := router.UseRouter(c)
	nav := router.UseNavigate(c)
	loc := router.UseLocation(c)

	km := keymap.UseKeymap(c, keymap.MustNewStrict(
		keymap.Binding{ID: "home", Keys: []string{"1"}, Category: "Nav", Title: "Overview", ShortLabel: "Overview", Priority: 90, Run: func() { nav("/") }},
		keymap.Binding{ID: "services", Keys: []string{"2"}, Category: "Nav", Title: "Services", ShortLabel: "Services", Priority: 85, Run: func() { nav("/services") }},
		keymap.Binding{ID: "settings", Keys: []string{"3"}, Category: "Nav", Title: "Settings", ShortLabel: "Settings", Priority: 80, Run: func() { nav("/settings") }},
		keymap.Binding{ID: "back", Keys: []string{"alt+left"}, Category: "History", Title: "Back", ShortLabel: "Back", Priority: 70, Run: func() { r.Back() }},
		keymap.Binding{ID: "fwd", Keys: []string{"alt+right"}, Category: "History", Title: "Forward", ShortLabel: "Forward", Priority: 65, Run: func() { r.Forward() }},
		keymap.Binding{ID: "quit", Keys: []string{"q", "ctrl+q"}, Category: "App", Title: "Quit", ShortLabel: "Quit", Priority: 10, Run: app.Quit},
	))

	navLink := func(to, label string, exact bool) matrix.Node {
		return router.Link(router.LinkProps{
			To:          to,
			Label:       label,
			Exact:       exact,
			Style:       style.Style{Padding: style.PadXY(1, 0), NoShrink: true},
			ActiveStyle: &style.Style{FG: th.Accent, BG: th.AccentSubtle, Padding: style.PadXY(1, 0), Attrs: style.AttrBold, NoShrink: true},
		})
	}

	header := matrix.Row(
		matrix.HostProps{Style: style.Style{Height: style.Cells(1), BG: th.SurfaceElevated, Padding: style.PadXY(1, 0), Gap: 2, AlignItems: style.AlignCenter, NoShrink: true}},
		matrix.Text("◆ MATRIX ROUTER", style.Style{GradientFrom: th.GradientStart, GradientTo: th.GradientEnd, Attrs: style.AttrBold, NoShrink: true}),
		navLink("/", "1 Overview", true),
		navLink("/services", "2 Services", false),
		navLink("/settings", "3 Settings", false),
		matrix.Spacer(),
		matrix.Text(loc.String(), style.Style{FG: th.Accent, TextWrap: style.WrapTruncate}),
	)

	crumbs := matrix.Row(
		matrix.HostProps{Style: style.Style{Height: style.Cells(1), Padding: style.PadXY(1, 0), BG: th.Surface, NoShrink: true}},
		router.Breadcrumbs(router.BreadcrumbsProps{}),
	)

	return matrix.Col(
		matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), BG: th.Canvas}},
		header,
		crumbs,
		matrix.Box(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Padding: style.Pad(1), Overflow: style.OverflowHidden}},
			router.Outlet(c),
		),
		ui.StatusBar(ui.StatusBarProps{Hints: km.Hints(6)}),
	)
}

func overviewPage(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	return ui.Panel(
		ui.PanelProps{Title: "Cluster Overview", Style: style.Style{FlexGrow: 1, Padding: style.Pad(1), Gap: 1}},
		matrix.Text("Declarative nested routes, KeepAlive state, BeforeLeave guards, and Alt+←/→ history.", style.Style{FG: th.TextPrimary, TextWrap: style.WrapWord}),
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 2, Padding: style.PadXY(0, 1)}},
			router.Link(router.LinkProps{To: "/services", FocusID: "go-services", Label: "Browse Services →"}),
			router.Link(router.LinkProps{To: "/services/billing-q", FocusID: "go-billing", Label: "Inspect Degraded Service"}),
		),
	)
}

func servicesPage(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	nav := router.UseNavigate(c)
	selected, setSelected := matrix.UseState(c, 0)

	return ui.Panel(
		ui.PanelProps{Title: "Services (KeepAlive preserves selection)", Subtitle: "Enter opens /services/:id", Style: style.Style{FlexGrow: 1}},
		ui.VirtualList(ui.VirtualListProps{
			ItemCount:  len(services),
			RowHeight:  1,
			Selected:   selected,
			AutoFocus:  true,
			FocusID:    "services-list",
			OnSelect:   setSelected,
			OnActivate: func(i int) { nav("/services/" + services[i].ID) },
			Style:      style.Style{FlexGrow: 1},
			RenderRow: func(i int, sel bool) matrix.Node {
				s := services[i]
				bg, fg := style.NoColor, th.TextPrimary
				if sel {
					bg, fg = th.SelectionBG, th.SelectionFG
				}
				return matrix.Row(
					matrix.HostProps{Style: style.Style{BG: bg, Padding: style.PadXY(1, 0), Gap: 2}},
					matrix.Text(s.ID, style.Style{FG: fg, Width: style.Cells(14), Attrs: style.AttrBold}),
					matrix.Text(s.Name, style.Style{FG: fg, Width: style.Cells(20)}),
					matrix.Text(s.Region, style.Style{FG: th.TextMuted, Width: style.Cells(16)}),
					matrix.Text(s.Status, style.Style{FG: th.Success, Width: style.Cells(10)}),
					matrix.Text(s.Latency, style.Style{FG: th.Accent}),
				)
			},
		}),
	)
}

func serviceDetailPage(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	params := router.UseParams(c)
	r := router.UseRouter(c)
	nav := router.UseNavigate(c)
	id := params.Get("id")

	var found *service
	for i := range services {
		if services[i].ID == id {
			found = &services[i]
			break
		}
	}
	if found == nil {
		return ui.Panel(
			ui.PanelProps{Title: "Service Not Found", Style: style.Style{FlexGrow: 1, Padding: style.Pad(1), Gap: 1}},
			matrix.Text("No service matches id "+id, style.Style{FG: th.Danger}),
			ui.Button(ui.ButtonProps{Label: "← Back to Services", OnClick: func() { nav("/services") }}),
		)
	}
	return ui.Panel(
		ui.PanelProps{Title: found.Name + " (" + found.ID + ")", Style: style.Style{FlexGrow: 1, Padding: style.Pad(1), Gap: 1}},
		matrix.Text("Region: "+found.Region, style.Style{FG: th.TextPrimary}),
		matrix.Text("Status: "+found.Status, style.Style{FG: th.TextPrimary}),
		matrix.Text("P95 Latency: "+found.Latency, style.Style{FG: th.Accent}),
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 2, Padding: style.PadTRBL(1, 0, 0, 0)}},
			ui.Button(ui.ButtonProps{Label: "← Back", FocusID: "detail-back", OnClick: func() { r.Back() }}),
		),
	)
}

type settingsProps struct {
	dirty    bool
	setDirty func(bool)
}

func settingsPage(c *matrix.Ctx, p settingsProps) matrix.Node {
	th := matrix.UseTheme(c)
	r := router.UseRouter(c)
	note, setNote := matrix.UseState(c, "production-cluster")

	return ui.Panel(
		ui.PanelProps{Title: "Settings (Route.BeforeLeave Guard)", Style: style.Style{FlexGrow: 1, Padding: style.Pad(1), Gap: 1}},
		matrix.Text("Cluster Alias", style.Style{FG: th.TextMuted}),
		ui.TextInput(ui.TextInputProps{
			Placeholder: "cluster-name",
			Value:       note,
			AutoFocus:   true,
			FocusID:     "settings-alias",
			OnChange: func(v string) {
				setNote(v)
				p.setDirty(true)
			},
		}),
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 2}},
			ui.Button(ui.ButtonProps{Label: "Save (Clear Guard)", Variant: ui.VariantPrimary, OnClick: func() { p.setDirty(false) }}),
		),
		func() matrix.Node {
			if r.BlockedReason != "" {
				return matrix.Text(r.BlockedReason, style.Style{FG: th.Warning, TextWrap: style.WrapWord})
			}
			return nil
		}(),
	)
}

func notFoundPage(c *matrix.Ctx) matrix.Node {
	loc := router.UseLocation(c)
	return ui.Panel(
		ui.PanelProps{Title: "404 — Not Found", Style: style.Style{FlexGrow: 1, Padding: style.Pad(1), Gap: 1}},
		matrix.Text("No route matched "+loc.Path),
		router.Link(router.LinkProps{To: "/", Label: "Go Home"}),
	)
}
