# Matrix Architecture Reference

This document records the package boundaries, threading invariants, and performance contracts that govern `github.com/nickheyer/matrix`.

## Package Dependency DAG

```text
vdom  ──► layout ──► term ──► style
  ▲         ▲          ▲
  │         │          │
fiber ──────┴──────────┼──► anim
  ▲                    │
  │                    │
runtime ───────────────┘
  ▲
  │
matrix (top-level public API)
  ▲
  ├── ui/editor (Red-Black Tree Piece-Table, Document, CodeEditor, Highlighters)
  │     ▲
  ├── ui (widgets built strictly on public matrix + style + term + ui/editor APIs)
  │     ▲
  │     ├── keymap (declarative chords, modes, conflict checks, StatusBar/CommandPalette/Help adapters)
  │     └── devtools (overlay built on ui + runtime snapshots)
  └── testutil (headless deterministic driver built on term.MemoryTerminal + FakeClock + runtime)
```

No circular dependencies exist. `ui`, `ui/editor`, `keymap`, and `devtools` dogfood the exact public API exposed to end users.

### Public Boundary Contract
- **Application authors** need only `matrix`, `style`, `term`, `ui`, `ui/editor`, `keymap`, `anim`, `devtools`, and `testutil`.
- **Ecosystem extensions** (custom transports like SSH/WebSocket, routers, syntax highlighters, dock managers) may also import `vdom`, `fiber`, `layout`, and `runtime` while internal Fiber mutation primitives (`hook`, `effect`, `updateQueue`, `fiberRoot`, internal Fiber constructors) remain unexported to enforce the single-writer invariant at compile time.

## Threading & Ownership Model

```text
┌─────────────────────────┐      term.Event (chan 512)      ┌──────────────────────────────┐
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
2. **Rollback-safe concurrent queues:** `updateQueue` retains pending updates until `commitRoot` clears the committed lanes. If a `TransitionLane` render yields to an urgent `SyncLane` input event and is discarded, zero state updates are lost.
3. **Deterministic Clock boundary:** All time-dependent Hooks (`UseInterval`, `UseDebounce`, `UseThrottle`) and `keymap` chord timers schedule against `fiber.Clock` (supervised OS timers in production; deterministic min-heap `FakeClock` in `testutil`).
4. **Off-UI passive effects:** `UseEffect` callbacks and cleanups run on a dedicated goroutine after the terminal frame has been flushed, so slow user I/O inside an effect never delays frame delivery.
5. **Emergency exit at the input boundary:** Double `Ctrl+C` (<400ms) is detected inside the raw input goroutine before reaching user components, guaranteeing clean terminal restoration even if user code misbehaves.

## Rendering Pipeline & Performance Budgets

Target budget per active frame (60fps = `16.67ms` total):

| Stage | Responsibility | Target Budget | Key Optimization |
|---|---|---|---|
| **Reconcile** | Diff VDOM into `workInProgress` Fiber tree | `< 1.0ms` | Double-buffered Fiber reuse (`Alternate`), `ClonedWithoutUpdate` O(1) early bailout, `Memo`, `ContextDeps` targeted propagation, 4ms time-sliced concurrent yielding |
| **Commit** | Apply host mutations, swap `Current`, run `UseLayoutEffect` | `< 0.1ms` | Direct `Style.Equal` (zero reflection), `SubtreeFlags` pruning, Portal collection |
| **Layout** | Compute `Rect`, `ContentRect`, `ClipRect` | `< 0.2ms` | Flexbox + 2D CSS Grid + `PositionSticky`; per-node `(constraints, origin, clip, scroll)` dirty-subtree cache; single-line text fast path |
| **Paint** | Rasterize borders, shadows, alpha blends, text, canvases | `< 0.5ms` | Clip intersection pruning, ASCII fast path, z-ordered Portal pass with automatic Kitty/Sixel occlusion demotion |
| **Diff & Flush** | Encode minimal ANSI delta + native graphics into single `write()` | `< 0.3ms` | Front/back `Cell` grid, per-row dirty flags, cursor/SGR elision, diffed Kitty/Sixel placements, DEC 2026 sync output, **0 B/op** steady-state text path |

## Testing & Verification Contracts

Every PR and release must satisfy:
- `go vet ./...` — zero diagnostics
- `go test -race -count=1 ./...` — zero data races across all packages and showcase end-to-end tests
- Cross-platform compilation: `linux/amd64`, `darwin/arm64`, `windows/amd64`
- Zero-alloc assertion on `term.BenchmarkDiffIncremental240x80` and `term.BenchmarkDiffFull240x80`
