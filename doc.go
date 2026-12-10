// Package matrix is a React Fiber-inspired Virtual DOM TUI framework for Go.
//
// Most applications only need to import this root package along with [style],
// [term], [ui], and [keymap]:
//
//   - matrix: component model, hooks, VDOM element constructors, springs, options, and runtime engine
//   - style: Flexbox/CSS Grid styles, colors, borders, and built-in color themes
//   - term: terminal backends, cell buffers, Kitty/Sixel/subcell pixel buffers, and input events
//   - ui: themed widgets (Panel, Button, TextInput, VirtualList, VirtualTable, Modal, FileBrowser)
//   - ui/editor: piece-table CodeEditor with soft wrapping, search, and pluggable highlighting
//   - keymap: declarative key bindings, chords, sequences, and help modal
//   - devtools: live F12 / remote Unix-socket Fiber & performance inspector
//   - neo: morphonic OKLCH design system with directional lighting and 30+ components
//   - dock: IDE-style tiling splits, tabs, and floating windows
//   - router: declarative nested routing with params, guards, and history
package matrix
