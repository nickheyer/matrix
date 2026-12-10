# Matrix — Long-Term Vision & Complete Roadmap

This document defines the complete end-state architecture of `github.com/nickheyer/matrix`: what a production-grade, full-featured, zero-lag Virtual DOM TUI platform for Go looks like without time constraints, and the phased milestones to get there from today's codebase.

---

## Design Principles (Non-Negotiable Invariants)

1. **Input never blocks.** Raw terminal reads, escape parsing, and urgent `SyncLane` updates always preempt background work, transitions, and heavy renders.
2. **0% idle CPU.** When no input, animation, or state update is pending, the runtime blocks completely on OS readiness / Go channels.
3. **Zero-allocation steady-state diffing.** Terminal frame diffing and ANSI emission stay zero-alloc in the hot path regardless of terminal resolution.
4. **Minimal core dependency footprint.** Core `matrix` stays restricted to Go stdlib + `golang.org/x/sys` + `github.com/rivo/uniseg`. Heavy integrations (Tree-sitter, SSH servers, SQL/Arrow tables, image decoders) live in optional extension modules.
5. **Single-writer Fiber tree.** Background goroutines enqueue state/lane updates through bounded/coalesced inboxes; only the reconciler goroutine mutates Fiber and layout trees.
6. **Look finished out of the box.** Cohesive semantic design tokens, crisp Unicode geometry, smooth motion, and desktop-grade mouse + keyboard ergonomics are defaults, not add-ons.

---

## The Complete Form (End-State Capabilities)

### 1. Reconciler & Reactive Core (`vdom`, `fiber`)

| Capability | Current Status | Complete End-State |
|---|---|---|
| Double-buffered Fiber tree & keyed diff | Implemented | Pooled element/fiber slabs to drive steady-state render allocs near zero |
| Priority Lanes & time-sliced preemption | Implemented | Automatic lane starvation expiration (low-priority lanes promote after deadline so work never starves under continuous input) |
| `Memo`, early bailout & `Context` piercing | Implemented + `UseSyncExternalStore` | Bitmask-accelerated context propagation |
| `ErrorBoundary` & `Suspense` | Implemented | Nested `SuspenseList` (reveal order: `forwards`, `backwards`, `together`), `Activity` / `Offscreen` boundary (hide tabs/panes while preserving Hook state, scroll offsets, and suspending effects cleanly) |
| Dev-mode correctness checks | Partial | Strict mode opt-in (double-invoke pure render + effect mount/cleanup verification to catch impure components and leaked goroutines during `go test`) |

---

### 2. Layout, Layering & Compositing (`layout`)

- **CSS Flexbox (complete):** Full spec parity including `Order`, `AlignContent`, `AspectRatio`, `min-content` / `max-content` / `fit-content` sizing, and pooled scratch slices (0-alloc cached layout passes).
- **CSS Grid:** Native 2D grid tracks (`GridTemplateColumns`, `GridTemplateRows`, `fr`, `minmax()`, `ColSpan`, `RowSpan`, `GridAutoFlow`) for dense IDE and observability layouts.
- **Sticky Positioning (`PositionSticky`):** Pinned section headers inside `ScrollView`/`VirtualList` and pinned left/right columns inside `VirtualTable`.
- **Composited Offscreen Layer Surfaces:**
  - Independent `term.Buffer` backing stores for high-frequency regions (scrollable viewports, floating windows, overlays).
  - Dragging a floating window or scrolling a pane becomes an O(viewport) cell-blit + dirty-rect composite without re-painting untouched background panes.
- **Damage-Tracked Painting:** Every node remembers where it drew; a frame repaints only the cells that can have changed and the diff only looks at the rows that were repainted, so paint and diff cost follow what changed on screen instead of the size of the screen.
- **Terminal Scroll Regions:** Rows that only moved between two frames are scrolled by the terminal (DECSTBM + delete / insert line); only the lines that came into view are written.
- **Spatial Focus Navigation:** Geometric directional focus (`MoveFocus(Up|Down|Left|Right)`) computed directly from host `Rect`s alongside Tab order and scoped focus traps.

---

### 3. Terminal Engine, Protocols & Graphics (`term`, `runtime`)

- **Active Terminal Capability Negotiation:**
  - Startup query (`DA1`, `XTVERSION`, `DECRQM` for Mode 2026, `CSI ? u` for Kitty keyboard, `OSC 11` background luminance query for automatic Dark/Light theme selection!) with tight timeout fallback so legacy terminals (`Apple_Terminal`, `linux`, `dumb`, older `screen`/`tmux`) degrade cleanly.
- **Unified Graphics Surface on `Canvas`:**
  - **Kitty Graphics Protocol** (true pixel RGBA images, alpha blending, animations).
  - **Sixel** fallback for xterm/mlterm/foot/WezTerm.
  - **Sub-cell Software Framebuffer** (`HalfBlock` 1×2 RGBA, `Quadrant`/`Sextant` 2×3, and `Braille` 2×4) with built-in 2D raster primitives (lines, circles, filled polygons, image downscaler) so charts, image previews, and real-time 2D/3D canvases run smoothly in *any* terminal.
- **Full Modern Protocol Suite:**
  - Kitty Keyboard Protocol (press/repeat/release, unambiguous modifiers, functional keys).
  - SGR 1006 Mouse (press, release, drag, hover, horizontal/vertical wheel, pointer capture, double/triple click synthesis) and OSC 22 mouse pointer shapes (`Style.MouseShape`).
  - Bracketed Paste, Focus In/Out, OSC 52 Clipboard (both write and async read), OSC 8 Hyperlinks, OSC 9/99 Desktop Notifications, OSC 7 CWD reporting.
  - Unix `SIGWINCH`, `SIGTSTP`/`SIGCONT` suspend-resume; Windows Virtual Terminal + native console resize/input events.
- **Dual Rendering Modes:**
  - **AltScreen Mode** (full-viewport apps).
  - **Inline Mode** (renders dynamically sized interactive components directly beneath the shell prompt while preserving terminal scrollback — ideal for CLIs, installers, wizards, and progress UIs).
- **Pluggable Transport Backends (`term.Terminal`):**
  - Local TTY (Linux, macOS, BSD, Windows).
  - In-memory deterministic backend (`term.MemoryTerminal` for `matrixtest`).
  - Optional extension adapters: **SSH Server Backend** (serve any Matrix app over SSH via `golang.org/x/crypto/ssh`) and **WebSocket / xterm.js Backend** (run the exact same TUI in a browser!).

---

### 4. Text Editing, Typography & Rich Content (`ui/editor`, `ui`)

- **Piece-Table / Rope Text Engine:**
  - O(log N) editing on 10MB+ files without whole-file string copies.
  - Multi-cursor, Shift+Arrow & mouse drag text selection, word/line double/triple-click selection, clipboard copy/cut/paste, grouped undo/redo transactions, soft-wrap, code folding, incremental regex find & replace.
  - Gutter slots (line numbers, git diff markers, breakpoints) and inline diagnostic squiggles using native terminal curly/colored underlines (`SGR 4:3` + `58:2`).
  - Pluggable syntax highlighter interface (zero-dep core; optional `matrix-syntax` extension wrapping Chroma or Tree-sitter).
- **Rich Markdown & Document Viewer:**
  - Full CommonMark + GFM tables, task lists, nested blockquotes, clickable OSC 8 links, inline code/bold/italic/strikethrough spans, fenced code blocks with copy button, and embedded `Canvas` images.

---

### 5. Enterprise Widget Suite & Window Management (`ui`)

- **Virtual DataGrid Pro:**
  - Variable-height virtualized rows (measured & cached Fenwick/prefix-sum height tree for O(log N) scroll offset lookup across millions of rows).
  - Mouse-draggable column resizing and column reordering, pinned left/right columns, multi-row selection, inline cell editing, grouped/collapsible sections, streaming data source adapter.
- **Docking & Floating Window Manager (`ext/dock`, `dock.Workspace`):**
  - Tiling splits, tabbed pane groups, tear-off floating draggable/resizable windows with snap-to-edge drop zones, maximize/minimize, and JSON layout persistence (enables IDE-class multi-pane TUIs).
- **Declarative Keymap & Command System (`keymap`):**
  - Single source of truth binding chords (`g g`, `ctrl+x ctrl+s`), modal modes (Normal/Insert/Visual), and contextual scopes (`when` predicates) — automatically populates `StatusBar` hints, `CommandPalette`, and help overlays with compile/startup conflict detection.
- **Data Visualization Suite:**
  - High-res Braille & Half-Block Line, Area, Scatter, Candlestick, Stacked Bar, Histogram, Heatmap, Gauge, Flamegraph, and DAG/Node Graph widgets with mouse hover tooltips and pan/zoom.
- **Forms & Navigation:**
  - Schema-validated Forms, Date/Time picker, File/Directory browser, Combobox/MultiSelect, Breadcrumbs, Stepper/Wizard, Accordion, Context Menu (right-click via Portal), Popover, and Tooltip (hover-delayed via Portal).
- **Screen Router (optional `matrix-router`):**
  - Stack/tab/nested route navigation, typed route params, transitions, deep-link state restoration.

---

### 6. Developer Experience, DevTools Pro & Testing (`devtools`, `matrixtest`)

- **DevTools Pro:**
  - **Live Performance & Flamegraph:** Phase timings, frame-time sparkline, per-commit Fiber flamegraph.
  - **Paint Flashing Mode:** Temporarily tints every cell redrawn in the previous frame so developers immediately spot accidental over-rendering.
  - **Live Hook & Props Inspector:** Expand any mounted Fiber to inspect current `UseState`/`UseReducer`/`UseContext` values, render count, and bounding rect.
  - **Event & Focus Trace Log:** Live stream of dispatched key/mouse/focus events showing which node handled or stopped propagation.
  - **Remote Out-of-Process DevTools:** Expose a Unix domain socket (`MATRIX_DEVTOOLS_SOCK`) so a second terminal can run `matrix-devtools attach` without covering a single cell of the app under inspection.
- **Testing & Quality (`matrixtest`):**
  - Deterministic virtual terminal (`matrixtest.New`), synthetic key/mouse/drag/wheel/paste/resize drivers, semantic queries (`FindByTestID`, `FindByText`, `ClickText`), deterministic fake clock (`AdvanceClock`) for testing `UseInterval`/`UseSpring`/`UseDebounce` without real sleeps.
  - **Golden Snapshot Testing:** `h.AssertSnapshot(t, "name")` comparing plain text + ANSI style diffs with `-matrix.update` flag.
  - **Fuzzing & Benchmark Gates:** Continuous fuzzing of the ANSI input parser, Flexbox layout solver, and keyed reconciler; `benchstat` regression gates in CI.
- **Accessibility & Graceful Degradation:**
  - Full keyboard-only operation for every widget, high-contrast light/dark themes, `NO_COLOR` compliance, and non-TTY fallback rendering for piped/CI output.

---

## Phased Delivery Roadmap

### `v0.1` — Core Foundation *(Complete)*
- Literal React Fiber concurrent reconciler (`Lanes`, time-slicing, keyed diff, `Memo`, early bailout, `Context` piercing `Memo`, `Portal`, `ErrorBoundary`, `Suspense`).
- Full generic Hook suite (`UseState` through `UseSpring` / `UseStream` / `UseAsync`).
- Retained Flexbox layout with dirty-subtree cache, z-ordered hit-testing, `PointerEvents`, and pointer capture.
- Zero-alloc double-buffered ANSI diff renderer with DEC 2026, `uniseg` grapheme clusters, alpha compositing, Unix `SIGTSTP`/`SIGCONT`, Windows resize watcher, capability detection, inline mode.
- 6 themes, 20+ widgets (including 1M-row `VirtualTable`, interactive draggable `Scrollbar`, `TextInput`/`TextArea` with undo/redo & scroll, `CommandPalette`, `Modal`, `ToastStack`, `SplitPane`, `TreeView`, `BrailleChart`, `Markdown`).
- Draggable `F12` DevTools, headless `matrixtest` harness, 1M-row live VDOM benchmark (`examples/vdom`), cross-platform CI.

### `v0.2` — Adoption & Ergonomics *(Complete)*
- Package boundary review & root API freeze: unexported internal reconciler state (`hook`, `effect`, `updateQueue`, `fiberRoot`, internal Fiber constructors), added `UseApp`, `Clock`/`FakeClock`, and canonical Shift/uppercase `KeyEvent` matching while keeping extension packages cleanly importable.
- Declarative `keymap` package: multi-key chords (`g g`, `ctrl+x ctrl+s`, `space f f`), modal modes (`ModeNormal`/`ModeInsert`/`ModeVisual`), focus scopes, `When` predicates, startup conflict validation (`NewStrict`), host-interception awareness (VS Code/tmux/screen), and automatic `StatusBar`, `CommandPalette`, and `HelpModal` adapters.
- Tested example applications (`examples/{counter,vdom,neodos,neo,3d,workbench,router,kanban,ssh,web}`).
- Additional Hooks: `UseDebounce`, `UseThrottle`, `UseClipboard`, `UseMediaQuery`, `UseSyncExternalStore` (+ `UseSyncExternalStoreWithEqual`), `UseApp`, and deterministic Clock-backed `UseInterval`.
- `matrixtest` golden snapshot testing (`AssertSnapshot` / `AssertPlainSnapshot` with `MATRIX_UPDATE_SNAPSHOTS=1` / `-matrix.update`), semantic queries (`FindByText`, `ClickText`, `FindAllByTestID`, `WaitFor`), and deterministic `FakeClock` (`AdvanceClock`).

### `v0.3` — Rich Graphics, Grid & Editor Engine *(Complete)*
- Active terminal capability probing (`term/probe.go`, `term/parser.go`, `runtime/engine.go`): single-reader DA1-fenced startup queries (`DECRQM 2026/2031`, `OSC 11`, `CSI ? u`, `XTVERSION`, `CSI 16 t`, `KittyGraphics`, `DA1`), live DEC Mode 2031 dark/light notifications, `WithAutoTheme`, and 2-byte Alt-key escape disambiguation.
- Unified `Canvas` graphics (`term/graphics.go`, `term/kitty.go`, `term/sixel.go`, `ui/graphics.go`): `PixelBuffer` with 2D raster primitives & box/bilinear scaling, 4 sub-cell software blitters (`HalfBlock`, `Quadrant`, `Sextant`, `Braille`), Kitty Graphics Protocol & median-cut RLE DEC Sixel encoders with frame-diffed placement caching and automatic Portal/tooltip occlusion demotion, plus `matrix.PixelCanvas` and `ui.Image`.
- CSS Grid layout, `PositionSticky` & spatial focus (`style/grid.go`, `layout/grid.go`, `layout/sticky.go`, `runtime/focus.go`): 2D track sizing (`fr`, `minmax()`, `Repeat`, `ColSpan`/`RowSpan`, sparse/dense `GridAutoFlow`), scroll-pinned sticky headers/columns with containing-block push-out & stacking elevation, and geometric W3C spatial focus navigation (`MoveFocus` + optional `WithSpatialNavigation()`).
- Piece-Table text engine (`ui/editor`): O(log P) Red-Black Tree Piece-Table (~79 ns/op inserts on 10MB+ files), multi-cursor (`Ctrl+D`, `Ctrl+Alt+Up/Down`), selections, grouped delta undo/redo, lazy soft-wrap, inline literal/regex Find & Replace, gutter marks (signs + git diff), pluggable `Highlighter` (+ Go/JSON), native curly diagnostic underlines (`SGR 4:3` + `58:2`), `editor.CodeEditor`, and Piece-Table-backed `ui.TextArea`.

### `v0.5` — Enterprise Scale & DevTools Pro *(Complete)*
- Variable-height `VirtualList` & `VirtualTable` (draggable column resize/reorder, pinned columns, inline editing).
- `Activity`/`Offscreen` Fiber boundary (hidden tabs preserve state & scroll cleanly) + lane starvation expiration + StrictMode dev checks.
- Composited offscreen layer surfaces for fast floating-window blitting.
- DevTools Pro: Paint Flashing, Commit Flamegraph, live Hook state viewer, and remote Unix-socket attach.
- Context Menu, Tooltip, Popover, Combobox, and File Browser widgets.

### `v1.0-rc` — Feature-Complete Pre-Merge Baseline
- Full `pkg.go.dev` documentation coverage (`doc.go`, 100% exported symbol GoDoc enforced by `doccheck_test.go`, runnable `Example*` tests), >=85% test coverage across all 13 core packages, 11 core fuzz suites, and SemVer 2.0.0 stability guarantee ([docs/STABILITY.md](STABILITY.md)).
- Official optional extension modules under `ext/` ([docs/EXTENSIONS.md](EXTENSIONS.md)):
  - `matrix-neo` (`ext/neo`): Opinionated morphonic UI style and component library derived from Neo (`oklch`, directional lighting, `-5..+5` surfaces, 30+ components).
  - `matrix-syntax` (`ext/syntax`): Chroma v2 multi-line document highlighting + zero-CGO Tree-sitter AST/query engine with built-in Go/JSON/TOML CST parsers.
  - `matrix-ssh` (`ext/ssh`): Serve Matrix apps over SSH via `golang.org/x/crypto/ssh`.
  - `matrix-web` (`ext/web`): WebSocket + embedded xterm.js browser transport via `github.com/coder/websocket`.
  - `matrix-router` (`ext/router`): Declarative multi-screen & nested routing with `KeepAlive`, guards, and deep-link history.
  - `matrix-dock` (`ext/dock`): IDE-style tiling splits, `Activity`-preserved tab groups, in-workspace floating windows, and JSON layout persistence.

---

## Pre-v1.0 Architecture & Polish

1. **Internal/Public Boundary:** Engine internals (`internal/anim`, `internal/bridge`, `internal/fiber`, `internal/layout`, `internal/runtime`, `internal/vdom`) live under `internal/`, leaving a flat, idiomatic public package surface (`matrix`, `style`, `term`, `ui`, `ui/editor`, `keymap`, `devtools`, `matrixtest`, and `cmd/matrix-devtools`).
2. **Decoupled Extensions (`ext/*`):** Six pure library modules (`ext/neo`, `ext/dock`, `ext/router`, `ext/syntax`, `ext/ssh`, `ext/web`) with zero embedded demo binaries.
3. **Standalone `examples/` Module (`examples/go.mod`):** Ten runnable examples (`counter`, `vdom`, `neodos`, `neo`, `3d`, `workbench`, `router`, `kanban`, `ssh`, `web`) wired via root `go.work`.

---

## Post-v1.0 R&D — Lossless Ultra-Performance Minimum Requirements

Ideas to push Matrix into the most losslessly performant TUI engine in existence without sacrificing visual or input accuracy:

1. **Zero-Pointer 16-Byte POD `Cell` + SIMD/SWAR Diffing (`AVX2`/`NEON`):** Pack rune or interned-grapheme handle, RGBA `FG`/`BG`, attrs, `StyleID`, and `LinkID` into a pointer-free 16-byte struct so Go's GC spends **0 ns** scanning screen buffers, then diff front vs. back at 2–4 cells per cycle using SIMD equality masks and `bits.TrailingZeros64` sparse jumps.
2. **Double-Buffered Handle Arenas (Data-Oriented VDOM/Fiber/Layout Slabs):** Replace heap-allocated pointer graphs with contiguous typed slabs (`ArenaA` / `ArenaB` flipped on commit) indexed by `uint32` handles — yielding O(1) bulk arena resets, zero GC tracing of transient VDOM nodes, and tight L1/L2 cache-line locality.
3. **Interned Style Table + Pre-Baked SGR Byte-Delta Cache:** Assign each active attribute/color pair a dense `uint16 StyleID` indexing a `(prevStyleID, nextStyleID) -> []byte` delta cache so ANSI emission copies pre-encoded escape bytes via `memcpy` with zero `strconv.AppendInt` formatting in the hot loop.
4. **Signal-to-Cell "Fast-Path Wormhole":** Allow fixed-geometry, unoccluded leaf nodes bound to a `Signal[T]` to patch `Back.Cells` directly in `< 500 ns`, bypassing VDOM, Fiber, and Layout completely while automatically falling back on any geometry change or overlay overlap.
5. **2D Hardware Pane Scrolling (`DECSLRM` Mode 69) + Optimal Wire-Byte DP (`CSI b` REP):** Enable `CSI ? 69 h` horizontal left/right margins on VT420+/Kitty/Ghostty/WezTerm/xterm to hardware-scroll individual split panes without rewriting adjacent sidebars, paired with per-row shortest-byte-path DP emitting `CSI n b` (`REP`) to collapse repeated spaces/borders by 5–10× losslessly.
6. **Kernel-Queue-Aware Terminal VSync (`TIOCOUTQ` + `writev`/`io_uring` + Speculative Triple-Buffering):** Sample kernel PTY send-queue depth (`TIOCOUTQ`) and terminal ACK fences to pace flushes at the terminal's real drain rate (eliminating PTY buffer bloat and scroll lag), while speculatively pre-rendering the next scroll slice or spring tick on an idle core into a triple buffer.
7. **Zero-Copy Local Kitty Graphics via POSIX Shared Memory (`t=s`) + Dirty Tile Patching:** Stream local RGBA frames through recycled `shm_open` segments (`t=s`) instead of base64 over the PTY pipe (shrinking multi-MB 4K frames to ~40-byte control frames at 120fps+), combined with 16×16 pixel tile hashing to upload only changed tiles.
8. **Static Subtree Hoisting & Pre-Baked Buffer Stamps (`matrix.Static`):** Compile/hoist constant UI chrome subtrees into cached `term.Buffer` stamps so painting static panels, borders, and headers reduces to a single SIMD `memcpy` blit.

