# matrix

A React Fiber-inspired Virtual DOM TUI framework for Go. Build interactive terminal UIs with typed hooks, Flexbox layout, and zero-allocation ANSI frame diffing.

[![Matrix Demo (click to play)](docs/demos/demo.png)](docs/demos/demo.webm)

## Why Matrix

- **Component tree & hooks:** Write functional components with `UseState`, `UseEffect`, `UseAsync`, `UseStream`, `UseSpring`, `Context`, `Portal`, `ErrorBoundary`, and `Suspense`
- **Non-blocking concurrency:** Urgent keyboard and mouse input preempts background renders, streams, and transitions
- **Flexbox & mouse engine:** Flexbox layout with z-ordering, pointer capture for drag-and-drop, scrollbars, focus traps, automatic overflow tooltips, and CSS-style mouse pointer shapes
- **Fast terminal renderer:** Damage-tracked painting (a frame costs what changed on screen, not the size of the screen), scrolling done by the terminal instead of rewriting rows, double-buffered zero-alloc ANSI cell diffing, DEC Mode 2026 sync output, TrueColor with alpha blending, Kitty keyboard protocol, and SGR mouse support on Linux, macOS, and Windows
- **Themes and Components:** 25+ themed widgets (`VirtualTable`, `VirtualList`, `TextArea`, `CommandPalette`, `Modal`, `SplitPane`, `BrailleChart`), declarative `keymap`, `F12` DevTools

## Install

```bash
go get github.com/nickheyer/matrix
```

## Quick Start

```go
package main

import (
	"fmt"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

func App(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	count, setCount := matrix.UseState(c, 0)

	return matrix.Col(
		matrix.HostProps{
			Style: style.Style{
				Width:          style.Pct(100),
				Height:         style.Pct(100),
				BG:             th.Canvas,
				JustifyContent: style.JustifyCenter,
				AlignItems:     style.AlignCenter,
			},
		},
		ui.Panel(
			ui.PanelProps{Title: "Counter", Style: style.Style{Padding: style.PadXY(3, 1), Gap: 1}},
			matrix.Text(fmt.Sprintf("Count: %d", count), style.Style{FG: th.Accent, Attrs: style.AttrBold}),
			ui.Button(ui.ButtonProps{
				Label:   "Increment",
				Variant: ui.VariantPrimary,
				OnClick: func() { setCount(count + 1) },
			}),
		),
	)
}

func main() {
	if err := matrix.RunWith(App,
		matrix.WithTitle("Counter"),
		matrix.WithTheme(&style.TokyoNight),
		devtools.Option(),
	); err != nil {
		panic(err)
	}
}
```

## Virtual DOM Performance

See 1,000,000-rows get mutated live in a lock-free Virtual DOM (`go run ./examples/dom`).

Important figures are `P50`/`P99` frame times, cell diff percentages, layout cache hit rates, and non-blocking query/sort under up to 50,000 mutations/sec:

[![Matrix Virtual DOM Performance (click to play)](docs/demos/dom.png)](docs/demos/dom.webm)

## Demo Suite

```bash
make demo

# OR

go run ./examples/all
```

## Official Extensions (`v1.0.0`)

Optional modules live under `ext/` so core `matrix` stays minimal (`stdlib` + `x/sys` + `uniseg`):

| Extension | Import Path | Description |
|---|---|---|
| **matrix-neo** | `github.com/nickheyer/matrix/ext/neo` | Morphonic OKLCH design system, 4-corner directional lighting, and 30+ components |
| **matrix-syntax** | `github.com/nickheyer/matrix/ext/syntax` | Chroma v2 & zero-CGO Tree-sitter AST/query syntax highlighting |
| **matrix-ssh** | `github.com/nickheyer/matrix/ext/ssh` | Serve any Matrix app over SSH (`golang.org/x/crypto/ssh`) |
| **matrix-web** | `github.com/nickheyer/matrix/ext/web` | Run any Matrix app in a browser over WebSocket + xterm.js |
| **matrix-router** | `github.com/nickheyer/matrix/ext/router` | Declarative nested routing, `KeepAlive`, guards, and deep-link history |
| **matrix-dock** | `github.com/nickheyer/matrix/ext/dock` | IDE-style tiling splits, tabs, floating windows, and JSON layouts |

## Docs

- [Architecture](docs/ARCHITECTURE.md) — package boundaries, threading model, and frame budgets
- [Extensions](docs/EXTENSIONS.md) — installation and quick-start guide for all 6 `ext/*` modules
- [Stability](docs/STABILITY.md) — v1.0.0 Semantic Versioning 2.0.0 guarantee
- [Changelog](CHANGELOG.md) — release notes for v0.1.0 through v1.0.0
- [Roadmap](docs/ROADMAP.md) — milestones and delivered capabilities
- API Reference: `go doc github.com/nickheyer/matrix` / `pkg.go.dev/github.com/nickheyer/matrix`

