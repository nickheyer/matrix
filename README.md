# Matrix

**React 19 for the terminal, in Go — one import, zero compromises.**

Matrix brings the full React 19 concurrent component model (`Component`, `Memo`, `UseState`, `UseEffect`, `Use`, `Suspense`, `UseAsyncTransition`, `UseOptimistic`, `Portal`, `ErrorBoundary`, and DOM-style capture/bubble events) together with a real CSS Flexbox & 2D CSS Grid layout solver, perceptual OKLCH color blending, retained regional damage painting, VT102 `DECSTBM` hardware scroll optimization, and native Kitty/Sixel pixel graphics — all under a **single import**.

```bash
go get github.com/nickheyer/matrix
```

---

## Quickstart (Single Import, ~30 Lines)

```go
package main

import (
	"log"

	ui "github.com/nickheyer/matrix"
)

var Counter = ui.Component0(func(c *ui.Ctx) ui.Node {
	count, setCount := ui.UseState(c, 0)
	theme := ui.Use(c, ui.ThemeContext)
	app := ui.UseApp(c)

	ui.UseKey(c, func(e *ui.KeyEvent) {
		switch {
		case e.Matches("up"), e.Matches("k"):
			setCount(count + 1)
		case e.Matches("down"), e.Matches("j"):
			setCount(count - 1)
		case e.Matches("q"), e.Matches("ctrl+c"):
			app.Quit()
		}
	})

	return ui.Col(ui.Props{Style: ui.Style{
		Padding: ui.PadXY(2, 1),
		Gap:     1,
		Border:  ui.BorderRounded,
	}},
		ui.Textf(ui.Style{FG: theme.Accent, Attrs: ui.AttrBold}, "Count: %d", count),
		ui.Text("up/k +1   down/j -1   q quit", ui.Style{FG: theme.TextMuted}),
	)
})

func main() {
	if err := ui.Run(Counter(), ui.WithTitle("counter")); err != nil {
		log.Fatal(err)
	}
}
```

---

## Why Matrix?

- **One Import (`github.com/nickheyer/matrix`)**: Components, hooks, styling, CSS Flexbox & Grid tracks, OKLCH colors, themes, key/mouse constants, pixel framebuffers, and SSH/stream adapters live in one cohesive package.
- **True Concurrent Fiber Reconciler**: Time-sliced priority lanes keep typing and pointer dragging at 60fps while heavy background renders yield mid-tree; `Suspense`, `Resource[T]`, `UseAsyncTransition`, and `UseOptimistic` make streaming AI & async CLIs effortless.
- **Real CSS Flexbox, 2D CSS Grid & Sticky Headers**: Fractional `Fr(1)` and `MinMax` grid tracks, `PositionSticky` scrollport clamping, `PositionAbsolute` z-stacked layers, and a 4-slot `widthRange` intrinsic cache.
- **Native Kitty + Sixel + Subcell Pixel Graphics**: `PixelCanvas` automatically negotiates Kitty Graphics -> DEC Sixel -> Unicode `HalfBlock` (plus `Quadrant`, `Sextant`, `Braille`, `ASCII`) and **automatically crops native images around overlapping `Portal` modals** without flicker.
- **Inline Below-Prompt OR Full-Screen Alt-Screen**: Pass `ui.WithInlineMode()` to render interactive streaming blocks directly under the user's shell prompt without clearing scrollback, or run full-screen apps locally and over SSH/WebSockets via `ui.NewStreamTerminal`.
- **Zero-TTY Deterministic Component Testing (`matrix/tests/utils`)**: Inspired by `net/http/httptest` and React Testing Library — mount any component, type keys, click coordinates, advance virtual timers, and assert screen text in microseconds.

---

## React 19 to Matrix Cheatsheet

| React 19 Concept | Matrix API (`ui "github.com/nickheyer/matrix"`) |
| :--- | :--- |
| Function component | `var Card = ui.Component(func(c *ui.Ctx, p CardProps) ui.Node { ... })` |
| Props-free component | `var Header = ui.Component0(func(c *ui.Ctx) ui.Node { ... })` |
| `React.memo` | `ui.Memo(fn, optionalEq...)` / `ui.Memo0(fn)` |
| `props.children` | `c.Children()` |
| `useState` / `useReducer` | `ui.UseState(c, init)` / `ui.UseStateFunc(c, init)` / `ui.UseReducer(c, fn, init)` |
| `useEffect` / `useLayoutEffect` | `ui.UseEffect(c, fn, deps...)` (`ui.OnMount`, `ui.EveryRender`, or explicit values) |
| `use(Context)` / `use(Promise)` | `ui.Use(c, ThemeContext)` / `ui.Use(c, resource)` |
| `useTransition` / `useOptimistic` | `ui.UseTransition(c)` / `ui.UseAsyncTransition(c)` / `ui.UseOptimistic(c, base, fn)` |
| `createPortal` | `ui.Portal(ui.PortalProps{ZIndex: 100, FocusTrap: true}, children...)` |
| `<Suspense>` / `<ErrorBoundary>` | `ui.Suspense(fallback, children...)` / `ui.ErrorBoundary(props, children...)` |
| DOM Capture & Bubble Events | `Props{OnKeyDown, OnKeyDownCapture, OnClick, OnMouseMove, OnFocus, OnPaste, ...}` |
| Timers & App Controls | `ui.UseInterval(c, d, fn)` / `ui.UseTimeout(c, d, fn)` / `ui.UseApp(c)` |

---

## Deterministic Component Testing (`tests/utils`)

`github.com/nickheyer/matrix/tests/utils` follows Go's standard `net/http/httptest` pattern so your production binary never imports test helpers while your `_test.go` suite tests interactive components without a physical TTY:

```go
func TestCounter(t *testing.T) {
	h := utils.Render(t, Counter(), utils.WithSize(40, 8))
	h.ExpectText("Count: 0")

	h.Press("up")
	h.Press("k")
	h.ExpectText("Count: 2")
}
```

---

## Runnable Showcase Examples

`examples/` is isolated in its own Go module so `pkg.go.dev` stays clean. Run any demo directly from `examples/`:

| Example | Command | Highlights |
| :--- | :--- | :--- |
| **Counter** | `cd examples && go run ./counter` | Minimal ~30-line single-import quickstart |
| **Inline Agent** | `cd examples && go run ./inline-agent` | Below-prompt streaming AI agent (`WithInlineMode`, `Suspense`, `UseAsyncTransition`, `UseOptimistic`) |
| **Workbench** | `cd examples && go run ./workbench` | CSS Grid DevOps dashboard, draggable split divider, sticky log header, `Portal` modal & live theme cycling |
| **Pixel Canvas** | `cd examples && go run ./pixel-canvas` | 60fps OKLCH `PixelCanvas` (Kitty -> Sixel -> HalfBlock) with draggable translucent `Portal` overlay occlusion |

---

## Packages

| Import Path | Purpose |
| :--- | :--- |
| `github.com/nickheyer/matrix` | Complete runtime, components, hooks, CSS Flexbox/Grid layout, OKLCH styling/themes, pixel canvas & terminal drivers |
| `github.com/nickheyer/matrix/tests/utils` | Deterministic virtual `Clock`, in-memory `Terminal`, `Harness` and live event-loop runner for headless component tests, plus the `VT` and `KittySim` terminal emulators |

---

## Development

```bash
make check   # go vet, golangci-lint (with GoDoc checks), go test -race, and examples build
make fuzz    # every fuzz target for FUZZTIME (default 5s) each
```

The library is tested through its exported API only:

| Directory | Contents |
| :--- | :--- |
| `tests/unit` | One test file per source file (`color.go` -> `tests/unit/color_test.go`) |
| `tests/integration` | Cross-cutting properties, such as a re-rendered application matching a fresh mount of the same tree |
| `tests/utils` | The test utilities both of them, and applications built on Matrix, use |
