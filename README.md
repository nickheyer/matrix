# matrix

A React Fiber-inspired Virtual DOM TUI framework for Go. Build interactive terminal UIs with typed hooks, Flexbox layout, and zero-allocation ANSI frame diffing.

![Matrix Demo](docs/demos/demo.gif)

## Why Matrix

- **Component tree & hooks:** Write functional components with `UseState`, `UseEffect`, `UseAsync`, `UseStream`, `UseSpring`, `Context`, `Portal`, `ErrorBoundary`, and `Suspense`
- **Non-blocking concurrency:** Urgent keyboard and mouse input preempts background renders, streams, and transitions
- **Flexbox & mouse engine:** Flexbox layout with z-ordering, pointer capture for drag-and-drop, scrollbars, focus traps, and automatic overflow tooltips
- **Fast terminal renderer:** Double-buffered zero-alloc ANSI cell diffing, DEC Mode 2026 sync output, TrueColor with alpha blending, Kitty keyboard protocol, and SGR mouse support on Linux, macOS, and Windows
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

![Matrix Virtual DOM Performance](docs/demos/dom.gif)

## Demo Suite

```bash
make demo

# OR

go run ./examples/all
```

## Docs

- [Architecture](docs/ARCHITECTURE.md) — package boundaries, threading model, and frame budgets
- [Roadmap](docs/ROADMAP.md) — milestones and planned capabilities

