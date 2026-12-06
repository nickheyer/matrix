# Migrating from Bubble Tea to Matrix

[Bubble Tea](https://github.com/charmbracelet/bubbletea) (plus Lip Gloss and Bubbles) is a beloved Go TUI stack built on **The Elm Architecture** (`Model` → `Update(msg)` → `View() string`).

**Matrix** takes a different architectural approach modeled directly on **React's Fiber reconciler**: instead of returning one big ANSI string on every message and manually routing events across nested sub-models, you compose **functional components with typed Hooks**, lay them out with a **retained Flexbox engine**, and let Matrix handle **incremental cell diffing, focus rings, hit-testing, and concurrent priority lanes** automatically.

This guide maps every Bubble Tea concept to its idiomatic Matrix equivalent with side-by-side Go code.

---

## Concept Map

| Bubble Tea / Charm | Matrix Equivalent | Why It Changes |
|---|---|---|
| `type model struct { ... }` | `matrix.UseState`, `UseStateFunc`, `UseReducer` | Local state lives per component instance (preserved by Fiber identity & keys), eliminating monolithic root structs and manual sub-model plumbing. |
| `Init() tea.Cmd` | `matrix.UseEffect(c, fn, matrix.OnMount)` or `matrix.UseAsync` | Side effects run off the UI frame after paint and automatically cancel their `context.Context` when unmounted. |
| `Update(msg tea.Msg)` | Component `EventHandlers`, `matrix.UseKey`, `keymap.UseKeymap` | Mouse clicks, hovers, wheel scrolls, drags, and focused keystrokes route straight to the target node via retained z-ordered hit-testing. |
| `View() string` + `lipgloss.JoinHorizontal/Vertical` | `matrix.Row`, `matrix.Col`, `matrix.Box`, `matrix.Text`, `style.Style` | Retained Flexbox computes exact rectangles, handles clipping/overflow, and diffs only changed terminal cells (`0 B/op` steady-state). |
| `tea.WindowSizeMsg` | `matrix.UseWindowSize(c)` or `matrix.UseMediaQuery(c, q)` | `UseMediaQuery` only re-renders when a breakpoint actually flips (zero wasted renders on intermediate columns). |
| `tea.Tick` / `tea.Every` | `matrix.UseInterval(c, d, fn)` | Uses the runtime `Clock` — supervised OS ticker in production, deterministic `FakeClock` in tests (`h.AdvanceClock`). |
| `chan T` + recursive wait `tea.Cmd` | `matrix.UseStream(c, ch)` | Subscribes off the UI thread with automatic burst coalescing (100k+ msgs/sec never lag input). |
| `harmonica` springs + tick loop | `matrix.UseSpring(c, target, anim.SpringSmooth)` | Drives 60fps physics automatically and drops to 0% idle CPU the instant the spring settles. |
| `bubbles/key` + `bubbles/help` | `keymap.UseKeymap`, `km.Hints(...)`, `km.Commands()`, `keymap.HelpModal` | Single source of truth for multi-key chords (`g g`, `ctrl+x ctrl+s`), modal modes, conflict checks, `StatusBar`, `CommandPalette`, and help overlay. |
| `bubbles/textinput` / `textarea` | `ui.TextInput`, `ui.TextArea` | Built-in undo/redo, mouse click cursor placement, scroll wheel, bracketed paste, and Tab focus ring integration. |
| `bubbles/table` / `list` | `ui.VirtualTable`, `ui.VirtualList` | O(viewport) rendering for 1,000,000+ rows with draggable scrollbars and pointer capture. |
| `bubbles/viewport` | `ui.ScrollView` | Automatic mouse wheel, scrollbar dragging, keyboard navigation, and clipping. |
| `tea.Batch` / `tea.Sequence` | Multiple `UseEffect` / `UseAsync` hooks or `UseTransition` | Concurrent lanes keep urgent input (`SyncLane`) ahead of heavy updates (`TransitionLane`). |
| `teatest` + ANSI string asserts | `testutil.New`, `h.ClickTestID`, `h.AdvanceClock`, `h.AssertSnapshot` | Deterministic headless driver with fake clock, semantic queries, and plain-text + style golden snapshots. |

---

## Side-by-Side Examples

### 1. Basic Interactive Counter

#### Bubble Tea

```go
type model struct{ count int }

func (m model) Init() tea.Cmd { return nil }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "+", "up":
			m.count++
		case "-", "down":
			m.count--
		case "q", "ctrl+c":
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m model) View() string {
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(1, 3).
		Render(fmt.Sprintf("Count: %d\n\n[+] inc  [-] dec  [q] quit", m.count))
}
```

#### Matrix

```go
func CounterApp(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)
	count, setCount := matrix.UseStateFunc(c, 0)

	reg := keymap.MustNewStrict(
		keymap.Binding{ID: "inc", Keys: []string{"+", "up"}, ShortLabel: "Inc", Run: func() { setCount(func(n int) int { return n + 1 }) }},
		keymap.Binding{ID: "dec", Keys: []string{"-", "down"}, ShortLabel: "Dec", Run: func() { setCount(func(n int) int { return n - 1 }) }},
		keymap.Binding{ID: "quit", Keys: []string{"q"}, ShortLabel: "Quit", Run: app.Quit},
	)
	km := keymap.UseKeymap(c, reg)

	return matrix.Col(
		matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), BG: th.Canvas, JustifyContent: style.JustifySpaceBetween}},
		matrix.Box(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, JustifyContent: style.JustifyCenter, AlignItems: style.AlignCenter}},
			ui.Panel(
				ui.PanelProps{Title: "Counter", Style: style.Style{Padding: style.PadXY(3, 1), Gap: 1}},
				matrix.Text(fmt.Sprintf("Count: %d", count), style.Style{FG: th.Accent, Attrs: style.AttrBold}),
				ui.Button(ui.ButtonProps{Label: "+1", Variant: ui.VariantPrimary, OnClick: func() { setCount(func(n int) int { return n + 1 }) }}),
			),
		),
		ui.StatusBar(ui.StatusBarProps{Hints: km.Hints(4)}),
	)
}
```

Notice what you get for free in Matrix: centered full-viewport layout on any resize, clickable mouse buttons, focus ring, themed surface tokens, zero-alloc cell diffing, and an auto-wired `StatusBar` from the same `keymap` registry.

---

### 2. Async Data Loading (`tea.Cmd` → `UseAsync`)

In Bubble Tea, you define custom message structs (`dataLoadedMsg`, `errMsg`), return a closure `tea.Cmd`, and wire cancellation manually if the user navigates away.

In Matrix, `UseAsync` runs in the supervised worker pool and **automatically cancels `ctx`** if dependencies change or the component unmounts:

```go
func RepoStatus(c *matrix.Ctx, repo string) matrix.Node {
	res := matrix.UseAsync(c, func(ctx context.Context) (Status, error) {
		return fetchRepoStatus(ctx, repo) // canceled automatically if repo changes or unmounts
	}, repo)

	if res.Loading {
		return ui.Spinner(ui.SpinnerProps{Label: "Fetching " + repo + "..."})
	}
	if res.Err != nil {
		return ui.Badge(ui.BadgeProps{Label: res.Err.Error(), Variant: ui.VariantDanger})
	}
	return matrix.Text(res.Data.Summary)
}
```

For debounced search-as-you-type, compose `UseDebounce` directly with `UseAsync`:

```go
query, setQuery := matrix.UseState(c, "")
debounced := matrix.UseDebounce(c, query, 250*time.Millisecond)
results := matrix.UseAsync(c, func(ctx context.Context) ([]Item, error) {
	return searchAPI(ctx, debounced)
}, debounced)
```

---

### 3. Streaming Channels (`chan T` → `UseStream`)

In Bubble Tea, consuming a Go channel requires a recursive `waitForActivity(sub)` command re-issued on every `Update`.

In Matrix, `UseStream` reads from the channel off the UI thread and coalesces bursts automatically:

```go
latest, ok := matrix.UseStream(c, logCh)
```

If you have an existing shared store (e.g. a mutex-protected repository cache or event bus) that multiple components subscribe to, use `UseSyncExternalStore`:

```go
snapshot := matrix.UseSyncExternalStore(c, store.Subscribe, store.Snapshot)
```

---

### 4. Keybindings, Chords & Help (`bubbles/key` → `keymap`)

Matrix's `keymap` package validates conflicts at startup (catching both exact duplicates and prefix shadows like `"g"` vs `"g g"`), manages multi-key chord timeouts, supports modal modes (`ModeNormal`, `ModeInsert`, `ModeVisual`), and populates `ui.StatusBar`, `ui.CommandPalette`, and `keymap.HelpModal` from one declaration:

```go
reg := keymap.MustNewStrict(
	keymap.Binding{ID: "top", Keys: []string{"g g"}, Category: "Nav", Title: "Jump to Top", ShortLabel: "Top", Mode: keymap.ModeNormal, Run: jumpTop},
	keymap.Binding{ID: "bottom", Keys: []string{"G"}, Category: "Nav", Title: "Jump to Bottom", ShortLabel: "Bottom", Mode: keymap.ModeNormal, Run: jumpBottom},
	keymap.Binding{ID: "help", Keys: []string{"?"}, Category: "App", Title: "Shortcuts", ShortLabel: "Help", Mode: keymap.ModeNormal, Run: toggleHelp},
)
km := keymap.UseKeymap(c, reg, keymap.WithInitialMode(keymap.ModeNormal))
```

Then wire your UI in three lines:
- `ui.StatusBar(ui.StatusBarProps{Hints: km.Hints(6)})`
- `ui.CommandPalette(ui.CommandPaletteProps{Open: open, Commands: km.Commands(), OnClose: close})`
- `keymap.HelpModal(keymap.HelpModalProps{Open: helpOpen, Handle: km, OnClose: closeHelp})`

---

### 5. Deterministic Testing (`teatest` → `testutil`)

Matrix's `testutil.Harness` runs your entire app in memory with a **deterministic `FakeClock`** by default — no `time.Sleep`, no PTY flakiness, and built-in golden snapshots covering both text and cell colors/attributes:

```go
func TestMyApp(t *testing.T) {
	h, err := testutil.New(MyApp, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	h.Type("ada@matrix.dev")
	h.AdvanceClock(250 * time.Millisecond) // Fires UseDebounce / UseInterval / UseSpring deterministically!
	h.ClickTestID("submit-btn")

	h.AssertSnapshot(t, "submitted") // Verifies both text layout AND colors/bold/borders (-update to refresh)
}
```

---

## Four Rules to Keep in Mind in Matrix

1. **Call Hooks unconditionally in the same order every render.** Never put `UseState` or `UseEffect` inside an `if` branch or loop (same rule as React).
2. **Pass named package-level functions to `matrix.FC` and `matrix.Memo`.** Matrix identifies component types by Go function pointer so state persists across re-renders; avoid anonymous closures inside helper constructors that the Go compiler could inline differently.
3. **Prefer `UseStateFunc` inside async callbacks, intervals, and streams.** `setCount(func(prev int) int { return prev + 1 })` always reads the latest queued state and prevents stale closures.
4. **Pass `matrix.OnMount` for mount-only effects.** Because Go variadic `deps ...any` treats omitted args as "run on every render", pass `matrix.OnMount` when you want an effect to run once on mount and clean up on unmount.

---

## Explore Runnable Examples

Run any example directly from the repository root:

```bash
go run ./examples/counter
go run ./examples/form
go run ./examples/logtail
go run ./examples/kanban
go run ./examples/3d-braille-renderer
go run ./cmd/showcase
```
