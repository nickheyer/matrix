# matrix-router

Declarative multi-screen routing for [Matrix](../../README.md) terminal applications (`github.com/nickheyer/matrix/ext/router`).

## Features

- **Specificity-ranked pattern matching:** Static segments (`/users/settings`), named parameters (`/users/:id`), optional parameters (`/docs/:section?`), catch-all wildcards (`/files/*filepath`), and nested route trees (`""` / `"/"` index routes) where `static > param > optional > wildcard` regardless of declaration order.
- **Nested layouts with `Outlet`:** Compose multi-level shell layouts and render child screens cleanly via `router.Outlet(c)`.
- **`KeepAlive` via `matrix.Activity`:** Keep visited screens mounted offscreen while preserving React hook state (`UseState`, `UseRef`, scroll offsets) without polluting `FocusManager`. Each `Outlet` level keeps at most `RouterProps.MaxKeepAlive` instances (default 10, negative for no bound) and discards the least recently shown first.
- **History stack, guards & focus restoration:** Thread-safe `History` (`Push`, `Replace`, `Back`, `Forward`, `Go`), enter `Guard` and `BeforeLeave` hooks (`Allow`, `Deny`, `Redirect`), per-entry `FocusID` snapshots restored on `Back`/`Forward`, optional `Alt+Left`/`Alt+Right` shortcuts (`EnableHistoryKeys`), and automatic terminal window title syncing (`Route.Title` / `FallbackTitle`).
- **Deep-link persistence:** JSON `Snapshot` serialization (`EncodeState` / `RestoreState`) and `InitialHistory` restore.
- **Hooks & navigation widgets:** `UseRouter`, `UseLocation`, `UseParams`, `UseQuery`, `UseMatch`, `UseNavigate`, `Link`, `Breadcrumbs`, and `TabRouter` (backed by `ui.Tabs`).

## Quick Start

```go
package main

import (
	"fmt"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/router"
	"github.com/nickheyer/matrix/style"
)

func AppLayout(c *matrix.Ctx) matrix.Node {
	return matrix.Col(
		matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Gap: 1}},
		router.TabRouter(router.TabRouterProps{
			Tabs: []router.TabRoute{
				{To: "/", Label: "Home", Exact: true},
				{To: "/users/42", Label: "Profile"},
				{To: "/settings", Label: "Settings"},
			},
		}),
		router.Breadcrumbs(router.BreadcrumbsProps{}),
		router.Outlet(c),
	)
}

func HomePage(c *matrix.Ctx) matrix.Node {
	return matrix.Col(
		matrix.HostProps{},
		matrix.Text("Welcome!"),
		router.Link(router.LinkProps{To: "/users/42?tab=repos", Label: "Open User 42"}),
	)
}

func UserPage(c *matrix.Ctx) matrix.Node {
	params := router.UseParams(c)
	query := router.UseQuery(c)
	return matrix.Text(fmt.Sprintf("User #%s (tab=%s)", params.Get("id"), query.Default("tab", "overview")))
}

func SettingsPage(c *matrix.Ctx) matrix.Node {
	return matrix.Text("Settings (KeepAlive)")
}

func Root(c *matrix.Ctx) matrix.Node {
	return router.Router(router.RouterProps{
		InitialPath:       "/",
		EnableHistoryKeys: true,
		FallbackTitle:     "Matrix App",
		Routes: []router.Route{
			{
				Path:      "/",
				Title:     "Home",
				Component: AppLayout,
				Children: []router.Route{
					{Path: "", Title: "Overview", Component: HomePage},
					{Path: "users/:id", Title: "User Profile", Component: UserPage},
					{Path: "settings", Title: "Settings", KeepAlive: true, Component: SettingsPage},
				},
			},
		},
	})
}

func main() {
	if err := matrix.RunWith(Root); err != nil {
		panic(err)
	}
}
```

## Example

See [examples/router](../../examples/router) for a multi-screen routed application demonstrating nested `Outlet` layouts, `:id` params, `KeepAlive` routes, `BeforeLeave` guards, `Breadcrumbs`, `Link`, and `Alt+←`/`Alt+→` history:

```bash
cd examples && go run ./router
```

## Verification

```bash
cd ext/router
go vet ./...
go build ./...
go test -race -count=1 -cover ./...
go test -fuzz=FuzzRouteMatcher -fuzztime=2s
```
