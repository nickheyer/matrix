# Matrix v1.0.0 API Stability & Compatibility Policy

This document defines the Semantic Versioning ([SemVer 2.0.0](https://semver.org/)) stability guarantees for `github.com/nickheyer/matrix` starting with `v1.0.0`.

---

## 1. SemVer 2.0.0 Guarantee

Beginning at `v1.0.0`, all public Go APIs across the covered core packages follow Semantic Versioning 2.0.0:

- **Patch releases (`v1.0.x`):** Bug fixes, performance improvements, documentation updates, and internal optimizations with zero breaking API or behavioral changes.
- **Minor releases (`v1.x.0`):** Backwards-compatible new features, new widgets, new functional options, new exported fields on configuration/props structs, and new optional extension interfaces.
- **Major releases (`v2.0.0`):** Reserved exclusively for breaking changes to covered exported APIs.

---

## 2. Covered Core Packages

### Application-Author Packages

These packages form the primary surface for TUI application development and are covered in full by the `v1.x` stability promise:

| Package | Scope |
|---|---|
| `github.com/nickheyer/matrix` | Top-level VDOM constructors, typed hooks, springs, options, metrics, and `Run*` / `NewEngine*` entrypoints |
| `github.com/nickheyer/matrix/devtools` | Live DevTools Pro overlay (`Option`, `Attach`, `Overlay`, `WithUnixSocket`) and remote Unix-socket attach |
| `github.com/nickheyer/matrix/keymap` | Declarative keybinding `Registry`, modal `Matcher`, host interception checks, `UseKeymap`, and `HelpModal` |
| `github.com/nickheyer/matrix/matrixtest` | Headless deterministic `Harness`, synthetic input/clock drivers, semantic queries, `KittySim`, and golden snapshot assertions |
| `github.com/nickheyer/matrix/style` | `Style`, `Color`, `Edges`, `Dimension`, `GridTrack`, `Theme`, and built-in theme tokens |
| `github.com/nickheyer/matrix/term` | `Terminal` interfaces, `Buffer`, `Cell`, `Rect`, `DiffRenderer`, `InputParser`, capability detection, and `PixelBuffer` graphics |
| `github.com/nickheyer/matrix/ui` | Built-in widget suite (`Button`, `Panel`, `TextInput`, `TextArea`, `VirtualList`, `VirtualTable`, `Modal`, `CommandPalette`, overlays, charts, etc.) |
| `github.com/nickheyer/matrix/ui/editor` | `PieceTable`, `Document`, `CodeEditor`, soft-wrapping, regex/literal search, diagnostics, and `Highlighter` APIs |

### Internal & Non-Contract Surfaces

- Packages under `internal/` (`internal/anim`, `internal/bridge`, `internal/fiber`, `internal/layout`, `internal/runtime`, `internal/vdom`) are private engine implementation details and are not importable externally.
- The `cmd/matrix-devtools` CLI flags/UI layout and the standalone applications under `examples/` are not covered as stable Go library APIs.
- Golden snapshot output formatting (`matrixtest.AssertSnapshot`) is kept deterministic within minor versions; visual theme adjustments or widget polish in minor versions may intentionally alter rendered frames when documented in release notes.

---

## 3. Struct-Literal & Interface Compatibility Notes

### Always Use Keyed Struct Literals

**Unkeyed struct literals are explicitly excluded from backwards-compatibility guarantees.**

Adding new exported fields to props, options, style, or event structs (such as `style.Style`, `matrix.HostProps`, `matrix.Options`, `term.Capabilities`, `ui.VirtualTableProps`, `ui/editor.Props`, or `keymap.Binding`) is a routine, backwards-compatible minor-version change (`v1.x.0`). Always initialize structs using named fields:

```go
// Supported across v1.x:
_ = style.Style{Width: style.Pct(100), Border: style.BorderRounded}

// Unsupported — may fail to compile when fields are added in v1.x:
_ = term.Rect{0, 0, 80, 24}
```

### Interface Evolution

- **Sealed interfaces** (`matrix.Node`, `term.Event`) carry unexported marker methods and are not intended for external implementation; new concrete implementations may be added in minor releases.
- **Open extension interfaces** (`term.Terminal`, `editor.Highlighter`, `matrix.Clock`) will not gain required methods in `v1.x` minor releases. New optional backend capabilities are introduced via separate opt-in interfaces discovered through type assertions—matching the pattern used by `term.CapabilityProvider`, `term.CapabilityApplier`, `term.AltScreenController`, and `term.ClipboardReader`.
- **`matrix.RuntimeServices`** is provided by `matrix.Engine` and test doubles; external consumers should prefer embedding or wrapping an existing `RuntimeServices` or using `matrixtest.New` / `matrix.NewEngine` rather than implementing the full interface directly if future minor releases extend runtime hooks.

---

## 4. Deprecation Policy

1. Any exported symbol scheduled for replacement in a future major release will first be marked with a standard Go `// Deprecated: ...` doc comment naming the replacement and migration path.
2. Deprecated symbols remain compiled, tested, and functional throughout the entire `v1.x` release line and will **not** be removed prior to `v2.0.0`.
3. Deprecations will be highlighted in release notes with at least one minor release notice before any major-version removal.

---

## 5. Go Version Support Policy

`github.com/nickheyer/matrix` follows the upstream Go release support policy, targeting the two most recent stable Go toolchains:

- The `go` directive in `go.mod` (currently `go 1.26.0`) establishes the minimum supported Go version for a release.
- Minimum Go toolchain bumps occur only when required by language features, standard library APIs, or critical security/OS fixes, and are called out explicitly in release notes.

---

## 6. Minimal Core Dependency Invariant

Core `github.com/nickheyer/matrix` maintains a strict minimal dependency footprint:

- Go standard library
- `github.com/rivo/uniseg` (Unicode UAX #29 grapheme cluster segmentation and display width)
- `golang.org/x/sys` (cross-platform raw TTY `termios`/signals and Windows Console Virtual Terminal syscalls)

No additional third-party runtime dependencies will be added to the root `go.mod` in `v1.x`.

---

## 7. `ext/*` Optional Extension Module Versioning

Heavy or domain-specific ecosystem integrations (such as Tree-sitter/Chroma syntax highlighters, SSH server transports, WebSocket/browser transports, screen routers, docking window managers, or specialized UI component libraries) live in optional extension modules under `ext/*` rather than the root module:

- Each `ext/<name>` package is its own standalone Go module (`ext/<name>/go.mod`) so core users never inherit transitive dependencies they do not use.
- Each `ext/*` module carries its own independent SemVer tag stream (`ext/<name>/vX.Y.Z`) and may mature on its own `v0.x` -> `v1.0.0` cadence independently of core `v1.0.0`.
- `ext/*` modules depend strictly on public `v1.x` core packages (`matrix`, `style`, `term`, `ui`, `ui/editor`, `keymap`) and follow each module's own documented stability status.
