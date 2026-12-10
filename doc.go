// Package matrix is a React Fiber-inspired Virtual DOM TUI framework for Go.
//
// Most applications only need to import this root package along with [style],
// [term], [input], [interact], and [ui]:
//
//   - matrix: component model, hooks, VDOM element constructors, stores, springs, options, runtime engine, and optional -tags devtools support
//   - style: Flexbox/CSS Grid styles, colors, OKLCH blending, borders, and built-in color themes
//   - term: terminal backends, cell buffers, and input events
//   - graphics: PixelBuffer software rasterizer, Kitty/Sixel encoders, and image/3D/chart renderers
//   - layout: Flexbox, CSS Grid, block, sticky, hit-testing, and damage/retain engine
//   - input: headless keyboard sequences, multi-key chord matcher, and command registries
//   - interact: headless lists, tables, trees, scroll models, overlay placement, and drag state
//   - ui: themed widgets built on interact/input
//   - router: declarative nested routing with params, guards, and history
package matrix
