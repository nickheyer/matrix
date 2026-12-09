// Package layout implements Matrix's retained host node tree, CSS Flexbox and
// 2D CSS Grid layout solvers, scroll-pinned sticky positioning, z-ordered hit
// testing, and terminal buffer painting.
//
// [ComputeLayout] and [ComputePortalLayout] solve geometry with per-node
// dirty-subtree caching, [HitTest] and [DispatchMouseEvent] route pointer
// events across z-ordered portals, and [Paint] rasterizes borders, backgrounds,
// alpha-blended layers, text, and custom canvases onto a [term.Buffer].
package layout
