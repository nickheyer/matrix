# Matrix Official Extension Modules

Core `github.com/nickheyer/matrix` keeps a minimal dependency footprint (`stdlib`, `golang.org/x/sys`, and `github.com/rivo/uniseg`). Specialized UI systems, highlighters, network transports, routers, and IDE window managers ship as standalone optional Go modules under `ext/`.

| Extension | Module Path | Purpose | Dependencies |
|---|---|---|---|
| **matrix-neo** | `github.com/nickheyer/matrix/ext/neo` | Morphonic OKLCH design system & 30+ components | `matrix` + `rivo/uniseg` |
| **matrix-syntax** | `github.com/nickheyer/matrix/ext/syntax` | Chroma & Tree-sitter syntax highlighting | `matrix` + `chroma/v2` |
| **matrix-ssh** | `github.com/nickheyer/matrix/ext/ssh` | Serve Matrix apps over SSH | `matrix` + `x/crypto/ssh` |
| **matrix-web** | `github.com/nickheyer/matrix/ext/web` | Serve Matrix apps in browsers via WebSocket + xterm.js | `matrix` + `coder/websocket` |
| **matrix-router** | `github.com/nickheyer/matrix/ext/router` | Declarative multi-screen & nested routing | `matrix` + stdlib |
| **matrix-dock** | `github.com/nickheyer/matrix/ext/dock` | IDE-style tiling splits, tabs & floating windows | `matrix` + stdlib |

All six extension modules target `go 1.26.0`, include `doc.go`, full `pkg.go.dev` symbol documentation, runnable `Example*` tests, >= 85% statement coverage under `-race`, and a runnable demo under `cmd/<name>-demo` that the examples gallery (`make dev`) lists. Inside this repository the modules are wired to the core checkout by the root `go.work`.

---

## `matrix-neo` (`github.com/nickheyer/matrix/ext/neo`)

Morphonic UI style and component library featuring OKLCH color math, 4-corner directional lighting (`SourceTopLeft`, `SourceTopRight`, `SourceBottomRight`, `SourceBottomLeft`), raised/inset/pressed/convex/glass/filled surfaces (`Elevation` `-5..+5`), `ThemeProvider`, and 30+ components (`Button`, `Card`, `Input`, `PinInput`, `Range`, `Select`, `Form`, `Tabs`, `Stepper`, `ProgressBar`, `LoadingMatrix`, `Typewriter`, `Dialog`, `Drawer`, `NotificationProvider`, `Tooltip`, `Menu`).

```go
package main

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/style"
)

func App(c *matrix.Ctx) matrix.Node {
	return neo.ThemeProvider(
		neo.ThemeProviderProps{InitialMode: neo.ModeLight},
		neo.Card(
			neo.CardProps{Title: "Morphonic", Elevation: 3, Style: style.Style{Width: style.Cells(32)}},
			matrix.Text("OKLCH directional lighting in the terminal"),
		),
	)
}
```

See [ext/neo/README.md](../ext/neo/README.md) and the runnable demo in [ext/neo/cmd/neo-demo](../ext/neo/cmd/neo-demo/main.go) (`cd ext/neo && go run ./cmd/neo-demo`).

---

## `matrix-syntax` (`github.com/nickheyer/matrix/ext/syntax`)

Pluggable syntax highlighting implementing both `editor.Highlighter` and `editor.DocumentHighlighter` (for `ui/editor.CodeEditor` and `ui.MarkdownWith`), with:
- **Chroma v2 adapter** (`NewChromaHighlighter`) with document-version caching for accurate multi-line block comments, raw strings, and heredocs across 200+ languages.
- **Tree-sitter adapter & S-expression query engine** (`ParseQuery`, `TreeSitterHighlighter`) with pure-Go zero-CGO CST parsers for Go, JSON, and TOML plus clean `Parser`/`SyntaxTree`/`SyntaxNode` interfaces for external CGO/WASM bindings.
- **Guaranteed invariants:** `NormalizeSpans` produces sorted, non-overlapping byte-range `[]editor.TokenSpan` slices.

```go
hl := syntax.ForFile("main.go", syntax.WithTheme(&style.TokyoNight))
md := ui.MarkdownWith(ui.MarkdownProps{
	Source:    "```go\npackage main\n```",
	Highlight: syntax.MarkdownHighlighter(syntax.WithTheme(&style.TokyoNight)),
})
```

See [ext/syntax/README.md](../ext/syntax/README.md) and the runnable demo in [ext/syntax/cmd/syntax-demo](../ext/syntax/cmd/syntax-demo/main.go) (`cd ext/syntax && go run ./cmd/syntax-demo`).

---

## `matrix-ssh` (`github.com/nickheyer/matrix/ext/ssh`)

Serves any Matrix app over SSH via `golang.org/x/crypto/ssh`, implementing `term.Terminal`, `term.CapabilityProvider`, `term.CapabilityApplier`, `term.AltScreenController`, and `term.ClipboardReader` over `ssh.Channel`. Handles `pty-req`, `env` capability detection (`term.DetectCapabilitiesFromEnv`), `window-change` resizes, `exec`/`shell` sessions, `AuthorizedKeysCallback`, `MaxSessions`, `MaxConnections`, `IdleTimeout`, per-session crash isolation, and graceful `Shutdown(ctx)`.

```go
srv, err := matrixssh.NewServer(
	matrixssh.StaticHandler(App, matrix.WithTitle("Matrix SSH")),
	matrixssh.Config{
		Addr:                ":2222",
		AutoGenerateHostKey: true,
		NoClientAuth:        true, // or set PublicKeyCallback / PasswordCallback
		MaxSessions:         64,
		MaxConnections:      256,
	},
)
```

See [ext/ssh/README.md](../ext/ssh/README.md) and the runnable demo in [ext/ssh/cmd/ssh-demo](../ext/ssh/cmd/ssh-demo/main.go) (`cd ext/ssh && go run ./cmd/ssh-demo`, then connect with the `ssh` command it prints).

---

## `matrix-web` (`github.com/nickheyer/matrix/ext/web`)

Serves any Matrix app in a browser over WebSockets (`github.com/coder/websocket`) with an embedded self-contained xterm.js client (`assets/index.html`, `assets/client.js`). Binary frames stream raw ANSI terminal I/O; JSON text frames carry `resize`, `theme` (`prefers-color-scheme`), `clipboard`, `title`, `ping`/`pong`, and `exit` control messages.

```go
cfg := web.DefaultConfig()
cfg.Addr = ":8080"
cfg.PageTitle = "Matrix Web App"
srv, err := web.NewServer(web.StaticHandler(App), cfg)
```

See [ext/web/README.md](../ext/web/README.md) and the runnable demo in [ext/web/cmd/web-demo](../ext/web/cmd/web-demo/main.go) (`cd ext/web && go run ./cmd/web-demo`, then open the URL it prints).

---

## `matrix-router` (`github.com/nickheyer/matrix/ext/router`)

Declarative multi-screen router supporting static, parameterized (`:id`), optional (`:section?`), and wildcard (`*filepath`) paths with specificity ranking, nested `Outlet` layouts, `KeepAlive` route state preservation via `matrix.Activity`, `Guard` / `BeforeLeave` navigation hooks, per-entry focus restoration, `Alt+Left`/`Alt+Right` history navigation, `Link`, `Breadcrumbs`, `TabRouter`, and JSON deep-link snapshots.

```go
router.Router(router.RouterProps{
	Routes: []router.Route{
		{Path: "/", Component: Layout, Children: []router.Route{
			{Path: "", Title: "Home", Component: Home},
			{Path: "users/:id", Title: "Profile", KeepAlive: true, Component: Profile},
		}},
	},
})
```

See [ext/router/README.md](../ext/router/README.md) and the runnable demo in [ext/router/cmd/router-demo](../ext/router/cmd/router-demo/main.go) (`cd ext/router && go run ./cmd/router-demo`).

---

## `matrix-dock` (`github.com/nickheyer/matrix/ext/dock`)

IDE-style tiling split and floating window manager featuring recursive `KindSplit` / `KindTabs` layouts, pointer-captured draggable dividers, `Activity`-preserved tab groups and maximize/restore, tear-off floating windows stacked inside the workspace (`Style.Layer` + `Style.Shadow` + opaque surface; clipped to the workspace and below application portals), `DropRegistry` snap-to-edge drop-zone previews (`Left`, `Right`, `Top`, `Bottom`, `Center`), minimized tray bar, `KeymapBindings`, and JSON layout serialization (`EncodeLayout` / `DecodeLayout`).

```go
dock.Workspace(dock.WorkspaceProps{
	Layout:       layout,
	OnChange:     setLayout,
	ShowMinBar:   true,
	EnableKeymap: true,
	RenderPane: func(c *matrix.Ctx, pane dock.PaneMeta, active bool) matrix.Node {
		return matrix.Text(pane.Title)
	},
})
```

See [ext/dock/README.md](../ext/dock/README.md) and the runnable demo in [ext/dock/cmd/dock-demo](../ext/dock/cmd/dock-demo/main.go) (`cd ext/dock && go run ./cmd/dock-demo`).
