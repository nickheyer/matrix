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
  ├── ui (widgets built strictly on public matrix + style + term APIs)
  ├── devtools (overlay built on ui + runtime snapshots)
  └── testutil (headless deterministic driver built on term.MemoryTerminal + runtime)
```

No circular dependencies exist; `ui` and `devtools` dogfood the exact public API exposed to end users.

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
1. **Single-writer Fiber & Layout trees:** Only the render loop goroutine reads or mutates `fiber.Fiber` and `layout.Node` fields. Background goroutines calling `SetState` write only to `UpdateQueue.pending` (guarded by `UpdateQueue.mu`) and `Reconciler.pendingSchedules` (guarded by `Reconciler.mu`).
2. **Rollback-safe concurrent queues:** `UpdateQueue` retains pending updates until `commitRoot` clears the committed lanes. If a `TransitionLane` render yields to an urgent `SyncLane` input event and is discarded, zero state updates are lost.
3. **Off-UI passive effects:** `UseEffect` callbacks and cleanups run on a dedicated goroutine after the terminal frame has been flushed, so slow user I/O inside an effect never delays frame delivery.
4. **Emergency exit at the input boundary:** Double `Ctrl+C` (<400ms) is detected inside the raw input goroutine before reaching user components, guaranteeing clean terminal restoration even if user code misbehaves.

## Rendering Pipeline & Performance Budgets

Target budget per active frame (60fps = `16.67ms` total):

| Stage | Responsibility | Target Budget | Key Optimization |
|---|---|---|---|
| **Reconcile** | Diff VDOM into `workInProgress` Fiber tree | `< 1.0ms` | Double-buffered Fiber reuse (`Alternate`), `ClonedWithoutUpdate` O(1) early bailout, `Memo`, `ContextDeps` targeted propagation, 4ms time-sliced concurrent yielding |
| **Commit** | Apply host mutations, swap `Current`, run `UseLayoutEffect` | `< 0.1ms` | Direct `Style.Equal` (zero reflection), `SubtreeFlags` pruning, Portal collection |
| **Layout** | Compute `Rect`, `ContentRect`, `ClipRect` | `< 0.2ms` | Per-node `(constraints, origin, clip, scroll)` dirty-subtree cache; single-line text fast path |
| **Paint** | Rasterize borders, shadows, alpha blends, text, canvases | `< 0.5ms` | Clip intersection pruning, ASCII fast path, z-ordered Portal pass |
| **Diff & Flush** | Encode minimal ANSI delta into single `write()` | `< 0.3ms` | Front/back `Cell` grid, per-row dirty flags, cursor/SGR elision, DEC 2026 sync output, **0 B/op** steady-state |

## Testing & Verification Contracts

Every PR and release must satisfy:
- `go vet ./...` — zero diagnostics
- `go test -race -count=1 ./...` — zero data races across all packages and showcase end-to-end tests
- Cross-platform compilation: `linux/amd64`, `darwin/arm64`, `windows/amd64`
- Zero-alloc assertion on `term.BenchmarkDiffIncremental240x80` and `term.BenchmarkDiffFull240x80`
