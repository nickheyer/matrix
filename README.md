# matrix

A React Fiber-inspired Virtual DOM TUI framework for Go. Build interactive terminal UIs with typed hooks, Flexbox/CSS Grid layout, and zero-allocation ANSI frame diffing.

## Why Matrix

- **Component tree & hooks:** Write functional components with `UseState`, `UseEffect`, `UseAsync`, `UseStream`, `UseSpring`, `Context`, `Portal`, `ErrorBoundary`, and `Suspense`
- **Non-blocking concurrency:** Urgent keyboard and mouse input preempts background renders, streams, and transitions
- **Flexbox & CSS Grid layout:** Pointer capture for drag-and-drop, scrollbars, focus traps, automatic overflow tooltips, and CSS-style mouse pointer shapes
- **Fast terminal renderer:** Damage-tracked painting (a frame costs what changed on screen, not the size of the screen), terminal scroll regions, double-buffered zero-alloc ANSI cell diffing, DEC Mode 2026 sync output, TrueColor with alpha blending, Kitty Graphics Protocol, DEC Sixel, and subcell Unicode graphics on Linux, macOS, and Windows
- **Batteries included:** 25+ themed widgets (`VirtualTable`, `VirtualList`, `TextArea`, `CodeEditor`, `CommandPalette`, `Modal`, `SplitPane`, `BrailleChart`), declarative `keymap`, `F12` DevTools, and `matrixtest`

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

## Virtual DOM

See 1,000,000 rows get mutated at up to 50,000 mutations/sec in a lock-free Virtual DOM, filtered and sorted off the UI thread with live Fiber DevTools (`cd examples && go run ./vdom`).

## Packages

Core `github.com/nickheyer/matrix` keeps a minimal dependency footprint (`stdlib`, `golang.org/x/sys`, and `github.com/rivo/uniseg`):

| Package | Purpose |
|---|---|
| `github.com/nickheyer/matrix` | Root entrypoints (`RunWith`, `NewEngine`), VDOM constructors, hooks, springs, options, and metrics |
| `github.com/nickheyer/matrix/style` | Flexbox/CSS Grid `Style`, TrueColor/ANSI colors, borders, and built-in themes |
| `github.com/nickheyer/matrix/term` | `Terminal` backends, `Buffer`, `PixelBuffer`, Kitty/Sixel/subcell graphics, and input parser |
| `github.com/nickheyer/matrix/ui` | Standard widgets (`Panel`, `Button`, `TextInput`, `VirtualList`, `VirtualTable`, `Modal`, `FileBrowser`) |
| `github.com/nickheyer/matrix/ui/editor` | Piece-table `CodeEditor`, `Document`, soft wrapping, search, and `Highlighter` interface |
| `github.com/nickheyer/matrix/keymap` | Declarative key bindings, chords, modal sequences, and `HelpModal` |
| `github.com/nickheyer/matrix/devtools` | Live `F12` DevTools Pro overlay and remote Unix-socket inspector |
| `github.com/nickheyer/matrix/matrixtest` | Deterministic headless `Harness`, `FakeClock`, `KittySim`, and golden snapshots |
| `github.com/nickheyer/matrix/cmd/matrix-devtools` | Standalone CLI to attach DevTools in another terminal (`make devtools`) |

## Extensions

Optional domain-specific libraries live in standalone Go modules under `ext/` so core users never inherit extra dependencies:

| Extension | Module Path | Description |
|---|---|---|
| **matrix-neo** | `github.com/nickheyer/matrix/ext/neo` | Morphonic OKLCH design system, 4-corner directional lighting, and 30+ components |
| **matrix-dock** | `github.com/nickheyer/matrix/ext/dock` | IDE-style tiling splits, tabs, drop-zone previews, and floating windows |
| **matrix-router** | `github.com/nickheyer/matrix/ext/router` | Declarative nested routing, `:params`, `KeepAlive`, guards, and history |
| **matrix-syntax** | `github.com/nickheyer/matrix/ext/syntax` | Chroma v2 & zero-CGO Tree-sitter AST/query syntax highlighting |
| **matrix-ssh** | `github.com/nickheyer/matrix/ext/ssh` | Serve any Matrix app over SSH (`golang.org/x/crypto/ssh`) |
| **matrix-web** | `github.com/nickheyer/matrix/ext/web` | Run any Matrix app in a browser over WebSocket + xterm.js |

## Examples

Runnable applications live in the standalone [examples](examples) module (`examples/go.mod`):

| Example | Run | What it shows |
|---|---|---|
| **Counter** | `cd examples && go run ./counter` | Minimal 40-line starter |
| **1M-Row VDOM** | `cd examples && go run ./vdom` | 1,000,000 live-mutating rows, off-thread filter/sort, and live Fiber DevTools |
| **NEO-DOS** | `cd examples && go run ./neodos` | Digital rain canvas with mouse bursts and figure-8 trace |
| **Neo Showcase** | `cd examples && go run ./neo` | OKLCH morphonic surfaces (raised, inset, convex, glass), directional lighting, and components |
| **3D Model Viewer** | `cd examples && go run ./3d` | Parallel software 3D renderer (OBJ/STL/PLY/OFF/glTF) across Kitty, Sixel, half blocks, Braille, and ASCII |
| **Dock Workbench** | `cd examples && go run ./workbench ..` | IDE workbench combining `ext/dock` splits/floats, `ui/editor`, `ext/syntax`, `FileBrowser`, and image/hex viewers |
| **Router** | `cd examples && go run ./router` | Nested `Outlet` layouts, `:id` params, `KeepAlive`, `BeforeLeave` guards, and history |
| **Kanban** | `cd examples && go run ./kanban` | Pointer-captured drag-and-drop board with keymap chords |
| **SSH Server** | `cd examples && go run ./ssh` | Multi-user lobby served over SSH |
| **Web Server** | `cd examples && go run ./web` | Multi-user lobby served in any browser over WebSocket + xterm.js |

## Environment

| Variable | Effect |
|---|---|
| `MATRIX_GRAPHICS=off` / `kitty` / `sixel` | Overrides pixel graphics detection (`off` draws cell glyphs) |
| `MATRIX_SCROLL=off` | Writes scrolled rows in full instead of terminal scroll regions |
| `MATRIX_PAINT=full` / `verify` | Paints every frame from scratch, or verifies incremental paint against full paint |
| `MATRIX_DEVTOOLS_SOCK=<path>` | Exposes the app to `matrix-devtools attach <path>` |
| `NO_COLOR` | Disables colors |

## Docs

- [Architecture](docs/ARCHITECTURE.md) — package boundaries, threading model, and frame budgets
- [Extensions](docs/EXTENSIONS.md) — guide for all 6 `ext/*` modules
- [Stability](docs/STABILITY.md) — v1.0.0 Semantic Versioning 2.0.0 guarantee
- [Changelog](CHANGELOG.md) — release notes
- [Roadmap](docs/ROADMAP.md) — milestones and delivered capabilities
