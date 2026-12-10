// Package dock provides an IDE-style tiling and floating window manager for
// Matrix terminal applications.
//
// It models a declarative, immutable-friendly [Layout] tree of binary
// [KindSplit] containers and tabbed [KindTabs] groups paired with z-ordered
// [FloatingWindow] overlays, JSON persistence ([EncodeLayout], [DecodeLayout]),
// edge/center drop-zone computation ([DropRegistry]), pointer-captured splitter
// and window dragging ([Workspace]), [matrix.Activity] offscreen tab state
// preservation, and configurable shortcuts ([KeymapBindings]).
package dock
