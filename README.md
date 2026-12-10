# Matrix

Matrix is a concurrent Fiber-reconciled TUI framework for Go — Flexbox & Grid layout, zero-allocation cell diffing, terminal graphics (Kitty, Sixel, half-block), virtualized million-row lists & tables, dockable IDE panes, code editing with pure-Go syntax highlighters, interactive 3D rendering, SSH/Web serving, and built-in DevTools via `-tags devtools`.

## Design Highlights

- **Single Go module (`github.com/nickheyer/matrix`)** with **4 direct dependencies** (`uniseg`, `x/sys`, `x/crypto`, `coder/websocket`).
- **Build-tag DevTools (`-tags devtools`)**: zero binary overhead in normal builds; compile with `-tags devtools` for in-process `F12` inspection or remote tmux/Unix-socket attach via `MATRIX_DEVTOOLS_SOCK` and `MATRIX_DEVTOOLS_ATTACH`.
- **Headless domain primitives**: layout, keybinding registries, virtualization/selection math, charting, image processing, and terminal state tracking live in clean reusable packages before widgets or transports touch them.
- **Transport portable**: run the exact same root component in a local TTY, over SSH (`serve/ssh`), in a browser over WebSocket (`serve/web`), or deterministically in memory (`matrix.NewTestApp`).

## Package Map

| Package | Purpose |
| --- | --- |
| `matrix` | Concurrent Fiber runtime, hooks, Store, `UseKeyMap`, `TestApp`, `-tags devtools` inspector |
| `style` | Themes (`TokyoNight`, `CatppuccinMocha`, `RosePine`, `Nord`, `MatrixNeon`, `GitHubLight`), OKLCH colors, styles |
| `term` / `term/termtest` | Raw TTY I/O, ANSI diffing, capability probing, `MemoryTerminal`, Kitty simulator |
| `layout` | Flexbox & CSS Grid layout engine, sticky offsets, damage tracking, hit testing |
| `input` | Modal keymap registry, chords, host-env conflict warnings, `Command` / `KeyHint` / `HelpGroup` |
| `interact` | `HeightTree`, `ListWindow`, `Selection`, column sizing, generic `TreeState`, `AnchorPosition`, `OverlayStack` |
| `graphics` | `PixelBuffer`, pooling, mode resolution, `graphics/kitty`, `graphics/sixel`, `graphics/image`, `graphics/chart`, `graphics/render3d` |
| `editor` / `editor/syntax` | Piece-table `Document`, `Workspace` tabs, `CodeEditor`, pure-Go highlighters (Go, JSON, TOML, YAML, Markdown, Rust, TS/JS, Python, C/C++, Shell, SQL) |
| `dock` | Binary split & tabbed window workspace with floating panes, drag docking, JSON persistence |
| `router` | Declarative routes, nested `Outlet`, `KeepAlive`, guards, `TabBar` |
| `serve/ssh` / `serve/web` | Multi-session SSH server and HTTP/WebSocket browser host for any Matrix app |
| `ui` | Unified widget library (forms, inputs, virtualized lists/tables, charts, overlays, modals, drawers, file browser) |
| `examples` | Single interactive Gallery binary showcasing Widgets, Code Editor, 1M Telemetry, Dock IDE, and 3D Studio |

## Quick Start

Run the interactive Gallery:

```sh
make demo
# or open a specific view / transport:
go run ./examples --demo editor
go run ./examples --demo 3d
go run ./examples --ssh :2222
go run ./examples --web :8080
```

Launch with built-in DevTools (`F12` in-process overlay + `MATRIX_DEVTOOLS_SOCK` attach pane in tmux):

```sh
make dev
```

Verify everything (`go vet`, `golangci-lint` default & `-tags devtools`, `-race` tests):

```sh
make check
```
