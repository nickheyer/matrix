# matrix-dock

IDE-style tiling and floating window manager for [Matrix](../../README.md) terminal applications (`github.com/nickheyer/matrix/ext/dock`).

## Features

- **Immutable-friendly layout tree (`model.go`, `ops.go`):** Recursive binary `KindSplit` (`SplitHorizontal` / `SplitVertical`) and tabbed `KindTabs` nodes paired with z-ordered `FloatingWindow` overlays, canonical `Normalize()`, strict `Validate()`, and deep `Clone()`. A floated pane remembers where it was tiled (`FloatingWindow.Home`), and `RedockFloating` puts it back there: into its tab group, or beside the node its own group was split against.
- **JSON persistence (`serialize.go`):** Canonical `EncodeLayout` / `DecodeLayout` plus `MarshalJSON` / `UnmarshalJSON` for saving and restoring full workspace topologies.
- **Pointer-captured drop-zone registry (`dropzone.go`):** `DropRegistry` tracks measured `KindTabs` bounds via `OnLayout` and resolves outer-25% edge zones (`ZoneLeft`, `ZoneRight`, `ZoneTop`, `ZoneBottom`), inner-50% merge (`ZoneCenter`), snap-to-edge docking, and drag-to-tear-off without relying on hit-test bubbling during active Matrix pointer capture.
- **Workspace & floating windows (`workspace.go`, `floating.go`):** Interactive draggable splitters (`│` / `─`), pane component state and scroll offsets preserved across tab switches, splits, moves, float/dock and maximize/restore (pane bodies live in one keyed layer positioned over measured slots, each in a `matrix.Activity`), full-screen maximize/restore, z-ordered floating windows (stacked by `ZIndex` inside the workspace, below application portals, kept within the viewport when the terminal shrinks) with `Layer: true` damage-rect blitting, drag-move, bottom-right resize handle (`◢`), minimize-to-tray (`_`) & 1-click restore, dock-back (`⊞`), close (`×`), and standard `KeymapBindings`.

## Quick Start

```go
package main

import (
	"fmt"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/dock"
)

func App(c *matrix.Ctx) matrix.Node {
	initial := dock.NewLayout(
		dock.PaneSpec{ID: "editor", Title: "main.go", Closable: true, Floatable: true},
		dock.PaneSpec{ID: "readme", Title: "README.md", Closable: true, Floatable: true},
	).SplitPane("editor", dock.SplitVertical, dock.PaneSpec{
		ID: "term", Title: "Terminal", Closable: true, Floatable: true,
	}, false, 0.70)

	layout, setLayout := matrix.UseState(c, initial)
	return dock.Workspace(dock.WorkspaceProps{
		Layout:       layout,
		OnChange:     setLayout,
		ShowMinBar:   true,
		EnableKeymap: true,
		RenderPane: func(_ *matrix.Ctx, pane dock.PaneMeta, active bool) matrix.Node {
			return matrix.Text(fmt.Sprintf("%s (active=%v)", pane.Title, active))
		},
	})
}

func main() {
	if err := matrix.RunWith(App); err != nil {
		panic(err)
	}
}
```

## Example

See [examples/workbench](../../examples/workbench) for a full IDE workbench combining `ext/dock` splits, tabs, and floating windows with `ui/editor` and `ext/syntax`:

```bash
cd examples && go run ./workbench ../..
```

## Verification

```bash
cd ext/dock
go vet ./...
go build ./...
go test -race -count=1 -cover ./...
go test -fuzz=FuzzLayoutOpsAndJSON -fuzztime=2s
```
