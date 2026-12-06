# matrix

A React Fiber-inspired Virtual DOM TUI framework for Go. Build interactive, mouse-first terminal UIs with typed hooks, Flexbox layout, and zero-allocation ANSI frame diffing.

## Why Matrix

- **Component tree & hooks:** Write functional components with `UseState`, `UseEffect`, `UseAsync`, `UseStream`, `UseSpring`, `Context`, `Portal`, `ErrorBoundary`, and `Suspense`.
- **Non-blocking concurrency:** Urgent keyboard and mouse input preempts background renders, streams, and transitions. Sleeps at 0% CPU when idle.
- **Flexbox & mouse engine:** Retained Flexbox layout with z-ordered hit-testing, pointer capture for drag-and-drop, scrollbars, focus traps, and automatic overflow tooltips.
- **Fast terminal renderer:** Double-buffered zero-alloc ANSI cell diffing, DEC Mode 2026 sync output, TrueColor with alpha blending, Kitty keyboard protocol, and SGR mouse support on Linux, macOS, and Windows.
- **Themes and Components:** 25+ themed widgets (`VirtualTable`, `VirtualList`, `TextArea`, `CommandPalette`, `Modal`, `SplitPane`, `BrailleChart`), host-aware declarative `keymap` chords, live `F12` DevTools, and a deterministic `testutil` harness with fake clock and golden snapshots.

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

## More Examples

```bash
go run ./cmd/showcase                  # 100k-row virtual table, charts, editor, F12 DevTools
go run ./examples/counter              # minimal starter with keymap + theme switching
go run ./examples/form                 # debounced validation, select, checkboxes, modal
go run ./examples/logtail              # live channel stream, virtual list, "/" search, clipboard
go run ./examples/kanban               # drag-and-drop cards, chords, responsive layout
go run ./examples/3d-braille-renderer  # 60Hz 3D Braille torus/cube with spring zoom & mouse orbit
go run ./examples/explorer             # file tree, Piece-Table code editor, Kitty/Sixel image viewer
```

## Docs

- [Architecture](docs/ARCHITECTURE.md) — package boundaries, threading model, and frame budgets
- [Migrating from Bubble Tea](docs/MIGRATING_FROM_BUBBLE_TEA.md) — Elm Architecture to Matrix hooks side by side
- [Roadmap](docs/ROADMAP.md) — milestones and planned capabilities

