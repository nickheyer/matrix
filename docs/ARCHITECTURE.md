# Matrix Architecture Reference

This document records the package boundaries, threading invariants, and performance contracts that govern `github.com/nickheyer/matrix`.

## Package Dependency DAG

```text
internal/vdom ──► internal/layout ──► term ──► style
  ▲                 ▲                  ▲
  │                 │                  │
internal/fiber ─────┴──────────────────┼──► internal/anim
  ▲                                    │
  │                                    │
internal/runtime ──────────────────────┘
  ▲
  │
matrix (top-level public API: components, hooks, options, springs, metrics, Engine)
  ▲
  ├── ui/editor (Red-Black Tree Piece-Table, Document, CodeEditor, Highlighters)
  │     ▲
  ├── ui (widgets built strictly on public matrix + style + term + ui/editor APIs)
  │     ▲
  │     ├── keymap (declarative chords, modes, conflict checks, StatusBar/CommandPalette/Help adapters)
  │     └── devtools (overlay & remote Unix server built on ui + matrix + internal/bridge)
  └── matrixtest (headless deterministic driver built on term.MemoryTerminal + FakeClock + matrix)
```

No circular dependencies exist. `ui`, `ui/editor`, `keymap`, `devtools`, and `matrixtest` dogfood the exact public API exposed to end users.

### Public Boundary Contract
- **All public packages** sit cleanly at the top level: `matrix`, `style`, `term`, `ui`, `ui/editor`, `keymap`, `devtools`, and `matrixtest` (plus the `cmd/matrix-devtools` CLI).
- **Engine internals** (`internal/vdom`, `internal/layout`, `internal/fiber`, `internal/runtime`, `internal/anim`, `internal/bridge`) are unimportable outside `github.com/nickheyer/matrix`, enforcing single-writer Fiber/layout tree invariants at compile time and keeping `pkg.go.dev` clean.
- **Named Extension Seams (used by `ext/*`):**
  - `term.CapabilityProvider`, `term.CapabilityApplier`, `term.AltScreenController`, `term.ClipboardReader`, `term.DetectCapabilitiesFromEnv`, and `term.DetectColorProfileFromEnv` for custom `term.Terminal` transports (`ext/ssh`, `ext/web`).
  - `editor.DocumentHighlighter` (`PrepareDocument(*Document)`) and `ui.MarkdownWith` for multi-line/CST syntax highlighters (`ext/syntax`).
  - `matrix.Activity` (`ActivityVisible`/`ActivityHidden`) and Z-ordered `matrix.Portal` for stateful routing (`ext/router`) and tiling/floating workspaces (`ext/dock`).
  - `matrix.Canvas` / `matrix.PixelCanvas` and `term.Buffer.Retain` / `BeginRegion` / `EndRegion` / `Invalidate` for custom pixel rendering (`ext/neo`).

## Threading & Ownership Model

```text
┌─────────────────────────┐ term.Event (bounded, lossless)  ┌──────────────────────────────┐
│  Input Reader Goroutine │ ──────────────────────────────► │   Main Render / VSync Loop   │
│  (raw fd + InputParser) │                                 │  • Event coalescing          │
└─────────────────────────┘                                 │  • Fiber reconciliation      │
                                                            │  • Flexbox layout & hit-test │
┌─────────────────────────┐  UpdateQueue + Schedule Inbox   │  • Paint + ANSI diff flush   │
│  Supervised Worker Pool │ ──────────────────────────────► └──────────────┬───────────────┘
│  (UseEffect, UseAsync,  │   (mutex-guarded, fiber-safe)                  │ post-paint signal
│   UseStream, UseInterval)│ ◄─────────────────────────────────────────────┘
└─────────────────────────┘
```

### Strict Invariants
1. **Single-writer Fiber & Layout trees:** Only the render loop goroutine reads or mutates `fiber.Fiber` and `layout.Node` fields. Background goroutines calling `SetState` write only to the unexported `updateQueue.pending` (guarded by `updateQueue.mu`) and `Reconciler.pendingSchedules` (guarded by `Reconciler.mu`).
2. **Rollback-safe, order-preserving update queues:** `updateQueue` retains pending updates, in dispatch order, until the render pass that applied them commits. If a `TransitionLane` render yields to an urgent `SyncLane` input event and is discarded, zero state updates are lost; and an update that a higher-priority render had to skip is later replayed in its original position (React's update rebasing), so functional updaters and reducers always compose in the order they were dispatched. Every update made inside one `StartTransition` shares a lane and commits atomically, and pending transitions are rendered as one batch.
3. **Deterministic Clock boundary:** All time-dependent Hooks (`UseInterval`, `UseDebounce`, `UseThrottle`) and `keymap` chord timers schedule against `fiber.Clock` (supervised OS timers in production; deterministic min-heap `FakeClock` in `testutil`).
4. **Off-UI passive effects:** `UseEffect` callbacks and cleanups run on a dedicated goroutine after the terminal frame has been flushed, so slow user I/O inside an effect never delays frame delivery. Each commit's passive effects are handed over as one batch once its layout effects have run, and within a batch (as within a commit's layout effects) every cleanup runs before any new effect callback. A panic in any effect callback or cleanup is routed to the nearest `ErrorBoundary` by the render goroutine (and is fatal, like a render panic, when there is none).
5. **Emergency exit at the input boundary:** Double `Ctrl+C` (<400ms) is detected inside the raw input goroutine before reaching user components. It requests a regular shutdown, and if the render goroutine has not finished it within two seconds (it is stuck in user code and will never reach its event loop) the input side closes and restores the terminal itself, guaranteeing clean terminal restoration even if user code misbehaves.
6. **Lossless, bounded input:** the reader goroutine hands events to the render loop through a queue that never drops discrete input (keys, clicks, pastes) while the render loop is alive; floods of pointer motion and resizes are coalesced to their latest value as they are queued. The queue holds about 4 MiB of input: beyond that the reader stops reading the terminal until the render loop has caught up, which pushes back on the sender through the transport (tty buffer, SSH window, WebSocket), so a remote peer or a pipe cannot grow the process without limit. A render loop that takes nothing at all for two seconds is treated as stuck: from then on input that does not fit is dropped, so the reader keeps reading and can still see the emergency double Ctrl+C. A paste larger than 1 MiB is delivered as consecutive `PasteEvent`s rather than buffered whole.
7. **One commit per discrete event:** when several input events arrive together, the urgent updates of each are committed and laid out before the next is dispatched, so every handler runs against the state, handlers and geometry its predecessor left behind. The frame is painted once, after the batch; a batch that takes longer than one frame interval is worked off in slices with a paint between them.
8. **Bounded shutdown:** on `Quit` the terminal's modes are restored first (the user has a working terminal whatever user code does next); background workers, the effect runner and effect cleanups then get a short grace period each, and one that ignores its cancelled context is abandoned rather than allowed to keep `Run` from returning. The transport is closed only after the cleanups, so a cleanup can still put the window title back or set the clipboard, also over SSH or a WebSocket.

## Rendering Pipeline & Performance Budgets

Target budget per active frame (60fps = `16.67ms` total):

| Stage | Responsibility | Target Budget | Key Optimization |
|---|---|---|---|
| **Reconcile** | Diff VDOM into `workInProgress` Fiber tree | `< 1.0ms` | Double-buffered Fiber reuse (`Alternate`), `ClonedWithoutUpdate` O(1) early bailout, `Memo`, `ContextDeps` targeted propagation, state updates that change nothing skip the render (at dispatch when the queue is idle, otherwise after the component function ran), 4ms time-sliced concurrent yielding with back-to-back slices until the next frame tick |
| **Commit** | Apply host mutations, swap `Current`, run `UseLayoutEffect` | `< 0.1ms` | Proportional to what the pass changed, never to tree size: only the update queues the pass consumed are committed, only host parents whose children were placed/deleted/revealed are resynchronized, Portals are collected along `PortalStatic` subtree flags, and bailed-out subtrees are not visited at all; direct `Style.Equal` (zero reflection); re-rendered closures (event handlers, `OnLayout`, canvas callbacks) are swapped in place without invalidating layout or cached paint |
| **Layout** | Compute `Rect`, `ContentRect`, `ClipRect` | `< 0.2ms` | Flexbox + 2D CSS Grid + `PositionSticky`; per-node `(constraints, origin, clip, scroll)` dirty-subtree cache; single-line text fast path; state set by `OnLayout` / `UseMeasure` is reconciled and laid out again before paint (at most 4 passes) |
| **Paint** | Rasterize borders, shadows, alpha blends, text, canvases | `< 0.5ms` for a full screen, proportional to the damage otherwise | **Damage tracking** (below): only the cells that can have changed are blanked and repainted, with drawing clipped to them; clip intersection pruning; rune-by-rune text path for ASCII and the other narrow blocks (Latin, box drawing, Braille, icon fonts); z-ordered Portal pass that crops native Kitty/Sixel placements around the opaque cells of overlays; placements indexed by id and row |
| **Diff & Flush** | Encode minimal ANSI delta + native graphics into single `write()` | `< 0.3ms` for a full screen, proportional to the dirty rows otherwise | Front/back `Cell` grid, per-row dirty flags (set only for repainted rows), in-place cell comparison, cursor-forward and gap rewriting instead of absolute addressing within a row, attributes switched off individually (SGR 22-29) so colours are not re-sent, cursor/SGR elision, rows that only moved are scrolled by the terminal (scroll margins + delete / insert line) instead of being written again, content-addressed Kitty image store (each unique image uploaded once, then placed by id; changed placements are replaced before the old one is deleted), uploads written before all placement changes, diffed Sixel placements, DEC 2026 sync output (held open between frames on Konsole, which otherwise paints frames half-applied), **0 B/op** steady-state text path |

### Damage-Tracked Painting

`layout.Paint` leaves a complete frame in its buffer, and the engine's back buffer keeps it between frames. When the same tree is painted into that buffer again, Paint works out which cells can differ, blanks just those, and draws the frame as usual with drawing clipped to them. Rows it does not touch are never marked dirty, so the diff does not look at them either. A keystroke in an input or a ticking label costs a few microseconds of paint and diff on a screen of any size; a frame in which nothing visible changed costs nothing and writes nothing.

- **What counts as changed.** Every node records where it drew in the last frame. A node is compared with that record when `MarkDirty` / `MarkPaintDirty` was called on it (its look, scroll offset or child order changed: its whole rect is repainted), when layout visited it (it may have moved, resized or be clipped differently: what it draws, before and after), or when it was detached (the cells its subtree drew are handed to the tree root and repainted with whatever is there now). A flag set on the way up leads Paint from the root to exactly these nodes, so finding them costs no more than the layout pass before it. Overlays (Portals) are trees of their own in the same scheme; opening, closing or restacking one repaints what it covers.
- **Repainting a region is a full paint, clipped.** Every node that intersects a damaged rectangle is drawn, in paint order, so overlap, z-order and translucency come out exactly as when painting from scratch. Rectangles are merged when repainting their bounding box is cheaper than another pass over the tree (at most twelve passes per frame); when more than half the screen is damaged the frame is painted from scratch.
- **Wide glyphs and canvases that look around.** A region never cuts a wide glyph: `term.Buffer.BeginRegion` widens it around glyphs of the retained frame, and `EndRegion` asks for a wider region when one was drawn across its edge. It does the same when a canvas reads cells outside the region through `Buffer.At` (to blend with its backdrop, say): there the buffer still holds the previous frame, so the cells that were read are repainted first. A canvas that reads the buffer must do so through `At`, or stay inside `Buffer.Clip()`.
- **When a canvas is drawn.** A `Canvas` draw callback runs when its region is repainted: when the element is rendered again (the reconciler marks it), when something that overlaps it changes, or on a full paint. It is not called just because something elsewhere on screen changed, so what it draws must follow from state that re-renders it.
- **What is drawn over a finished frame.** The overflow tooltip is drawn on top of the frame after Paint. It declares the rectangle it covered with `term.Buffer.Invalidate`, and the next Paint repaints that rectangle with the rest of its damage. Showing or hiding the tooltip, and moving the DevTools highlight box, therefore cost a frame that repaints and rewrites one small rectangle; neither forces the screen to be redrawn.
- **When the frame is painted from scratch instead.** The buffer was cleared or resized, another painter used it, something wrote all over it and said so (`Buffer.ExternalDirty`: DevTools paint flashing, a forced redraw), the theme canvas colour or the terminal capabilities changed, native pixel images (Kitty / Sixel) are on screen, or more than one node asks for the hardware cursor. With images on screen the root tree is still composited through its cached offscreen layer below overlays, as before.
- **Checking it.** `MATRIX_PAINT=verify` compares every incrementally painted frame with a paint from scratch of the same tree and panics on the first differing cell (run a whole test suite under it); `MATRIX_PAINT=full` paints every frame from scratch. DevTools shows the share of the screen each frame repainted (`Painted`).

### Scrolling With the Terminal

When a list, a log or an editor scrolls, most rows of the new frame are rows of the last one a few lines further up or down. Instead of writing them again, the diff renderer has the terminal move them: it sets the scroll margins around the rows (DECSTBM), deletes or inserts lines at the top margin (DL / IL, which every VT102-compatible terminal has; this is how vim and less scroll), resets the margins, and then writes only the lines that scrolled into view. A one-line scroll of a full page on a 240x67 terminal is 0.3 KB instead of 15.6 KB.

- **Finding the shift.** In every band of four or more adjoining dirty rows, a few rows that changed are looked for elsewhere in the last frame. A shift two of them agree on is then costed: how many cells need writing with the rows where they are, and how many after the move (lines that come into view arrive blank in the terminal's default colours and are costed in full). The terminal moves whole lines, so whatever stands beside the scrolled area and did not move, a sidebar or a scrollbar, has to be written again after the move and is part of the count: a wide pane next to a narrow sidebar scrolls, a narrow pane next to a wide one is written in place. Frames with few changes never get this far; on a frame that repaints a large area without scrolling the search costs a few microseconds.
- **It cannot show a wrong frame.** The shift is only a guess at what is cheap. Once the scroll is written, the model of the terminal's screen (`DiffRenderer.Front`) is shifted the same way and the frame is diffed against that, cell by cell, as always.
- **Where it is not used.** Inline blocks (their position on the screen is not known), frames with native images on screen (placements are tracked separately from the cell grid and are not moved with it), and forced full redraws. `matrix.WithoutScrollRegions()` (`DiffRenderer.NoScrollRegions`) turns it off for an application and `MATRIX_SCROLL=off` in the environment for any, for a terminal that turns out to mishandle scroll margins. `FrameSample.RowsScrolled` / `DiffStats.RowsScrolled` report the rows moved per frame.

### Mouse Pointer Shapes

`style.Style.MouseShape` gives the mouse pointer a shape while it is over a node or its descendants, like the CSS `cursor` property (`MouseShapePointer` over something clickable, `MouseShapeText` over an input, `MouseShapeResizeEW` over a divider). The engine resolves the shape of the hovered node (during a drag: of the node being dragged) and sends it with OSC 22 when it changes, and hands the terminal its own pointer back on exit. kitty, Ghostty and foot take the CSS keywords; xterm takes names of the X11 cursor font and ignores the empty "reset" name, so `term.FormatMouseShape` speaks both dialects. Terminals without the capability (`Capabilities.MouseShapes`, from the environment and the XTVERSION reply) are sent nothing. `ui.Button`, `Checkbox`, `Toggle`, `TextInput` and the `SplitPane` divider set shapes out of the box.

### Native Graphics Protocols

`Canvas` images, `matrix.PixelCanvas` and `ui.Image` are sent as true pixels when the terminal has a pixel protocol and as cell glyphs otherwise: `term.ResolveGraphicsMode` picks Kitty Graphics, then DEC Sixel, then half blocks, from `term.Capabilities`. `KittyGraphics` and `Sixel` start as hints from the environment (`KITTY_WINDOW_ID`, `TERM`, `TERM_PROGRAM`) and are settled by the startup probe: a Kitty graphics query, and attribute 4 of the DA1 reply for Sixel.

Detection can be wrong in both directions: something between the application and the terminal can keep a protocol's answer from arriving, and a terminal can report a protocol whose images never reach the viewer (recorded through VHS, an application sees Sixel in the DA1 reply, and the recording shows none of the images). `MATRIX_GRAPHICS` in the environment the capabilities are read from (the process's, or a session's own over SSH) decides instead of detection: `off` for cell glyphs only, `kitty` or `sixel` for that protocol. `Capabilities.GraphicsPinned` records that it did, and the probe leaves pinned protocols as they are (the Kitty graphics query is not sent).

### Inline Mode

`WithInlineMode` renders the application as a block of rows in the terminal's normal screen, starting on the line the cursor is on, instead of taking over the alternate screen. The block is as tall as the application's root content (1 row up to the terminal height) and grows or shrinks with it; everything above it - the prompt, earlier output, the scrollback - is left alone, and the block stays on screen when the program exits, with the cursor handed back on the line below. Because the block's position on the screen is unknown and moves whenever the screen scrolls, the renderer never uses absolute cursor addressing in this mode: every move is relative to the block row the cursor is known to be on (`DiffRenderer.Inline`). Mouse reporting stays off (reports could not be mapped to the block, and capturing the mouse would take text selection and scrollback away from the terminal); after a resize the block is repainted from its first row, and after a suspend/resume (`ResizeEvent.Resumed`) a new block starts at the cursor. Every inline frame leaves the cursor on the block's last row, or - when it shows the cursor inside the block - saves that row (DECSC), and the terminal backend returns to it before it hands the screen to the shell on suspend: the shell's message always starts below the block.

## Testing & Verification Contracts

Every PR and release must satisfy:
- `make vet` (`go vet ./...`) — zero diagnostics across root and all `ext/*` modules
- `make test` (`MATRIX_PAINT=verify go test -race ./...`) — zero data races and full incremental-vs-full paint verification across all core packages, all 6 `ext/*` modules, and `examples/`
- **>= 85% statement coverage** across every core package and extension module
- **100% exported GoDoc coverage** (`TestAllExportedSymbolsDocumented`) and runnable `Example*` tests
- Cross-platform compilation: `linux/amd64`, `darwin/arm64`, `windows/amd64`
- Zero-alloc assertion on `term.BenchmarkDiffIncremental240x80` and `term.BenchmarkDiffFull240x80`
- `make verify-paint` — every test of the root and all `ext/*` modules under `MATRIX_PAINT=verify`: each incrementally painted frame equals a paint from scratch of the same tree
- Root `go.mod` limited strictly to `golang.org/x/sys` and `github.com/rivo/uniseg`
