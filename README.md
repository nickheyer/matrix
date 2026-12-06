# matrix

A Virtual DOM TUI framework for Go modeled on React's Fiber architecture, designed for large interactive terminal applications.


## Features

- **Fiber Reconciler (`vdom`, `fiber`):** double-buffered `current`/`workInProgress` trees, two-pass keyed reconciliation, priority lanes (`SyncLane`, `InputContinuousLane`, `DefaultLane`, `TransitionLane`, `IdleLane`), time-sliced concurrent rendering, `Memo` & early-bailout skipping, `Context` propagation through `Memo`, `Portal`, `ErrorBoundary`, and `Suspense`.
- **Hooks (`matrix`):** `UseState`, `UseStateFunc`, `UseReducer`, `UseRef`, `UseMemo`, `UseCallback`, `UseEffect`, `UseLayoutEffect`, `UseContext`, `UseTransition`, `UseDeferredValue`, `UseId`, `UseAsync`, `UseResource`, `UseStream`, `UseInterval`, `UseSpring`, `UseFocus`, `UseKey`, `UseScopedKey`, `UseMeasure`, `UseWindowSize`, `UseTheme`.
- **Runtime (`runtime`):** dedicated raw input goroutine, event coalescing (mouse move, resize, channel bursts), pointer capture for drags, focus ring with modal focus traps, off-UI worker pool for passive effects and async tasks, event-driven frame pacer (sleeps when idle), and inline (non-AltScreen) mode.
- **Layout (`layout`):** retained Flexbox engine (`Row`/`Column`/`Reverse`, `FlexGrow`/`Shrink`/`Basis`, `FlexWrap`, `JustifyContent`, `AlignItems`/`AlignSelf`, `Gap`, `Padding`/`Margin`/`Border`, `PositionAbsolute`, `ZIndex`, `PointerEvents`, `OverflowScroll`) with dirty-subtree caching and z-ordered mouse hit-testing.
- **Terminal & Diff Renderer (`term`):** double-buffered zero-alloc cell diffing, DEC Mode 2026 synchronized output, Unicode grapheme width handling (`uniseg`), 24-bit TrueColor with alpha compositing and 256/16/`NO_COLOR` fallback, Kitty keyboard protocol, SGR 1006 mouse, bracketed paste, OSC 52 clipboard, OSC 8 hyperlinks, and Unix `SIGTSTP`/`SIGCONT` + Windows resize handling.
- **Widgets & Themes (`ui`, `style`, `anim`):** 6 built-in themes (`TokyoNight`, `CatppuccinMocha`, `RosePine`, `Nord`, `MatrixNeon`, `GitHubLight`), spring animations, and widgets (`VirtualList`, `VirtualTable`, `Scrollbar`, `TextInput`, `TextArea`, `CommandPalette`, `Modal`, `ToastStack`, `SplitPane`, `TreeView`, `Tabs`, `ScrollView`, `Select`, `BrailleChart`, `Sparkline`, `BarChart`, `ProgressBar`, `Spinner`, `Markdown`, `Button`, `Checkbox`, `Toggle`, `Badge`, `Panel`, `StatusBar`).
- **Tooling (`devtools`, `testutil`):** toggleable draggable `F12` DevTools overlay (frame timings, cell-diff ratio, layout cache hits, slow-render log, Fiber tree inspector with bounding-box highlight) and deterministic in-memory test harness (`testutil.New`).
- **Dependencies:** There are only two of them: `golang.org/x/sys` and `github.com/rivo/uniseg`.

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
				Gap:            1,
			},
		},
		ui.Panel(
			ui.PanelProps{Title: "Matrix Counter", Style: style.Style{Padding: style.PadXY(3, 1), Gap: 1}},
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
		matrix.WithTitle("Matrix Counter"),
		matrix.WithTheme(&style.TokyoNight),
		devtools.Option(),
	); err != nil {
		panic(err)
	}
}
```

## Showcase

```bash
go run ./cmd/showcase
```

Includes a 100,000-row virtualized table, live log stream, Braille telemetry charts, split-pane Markdown/code editor, `Ctrl+K` command palette, theme switcher, modal/toast portals, ErrorBoundary/Suspense demos, and `F12` DevTools.

## Tests & Benchmarks

```bash
go test -race -v ./...
go test -bench=. -benchmem ./...
```

## Documentation

- [Architecture Reference](docs/ARCHITECTURE.md) — package DAG, threading invariants, and frame budgets
- [Roadmap & Vision](docs/ROADMAP.md) — complete end-state specification and release milestones (`v0.1` → `v1.0`)
