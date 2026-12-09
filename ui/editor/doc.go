// Package editor implements a Piece-Table-backed text editing engine and
// multi-cursor code editor widget for Matrix.
//
// [PieceTable] stores large documents in a Red-Black Tree for O(log P) edits,
// [Document] adds multi-cursor selections, grouped undo/redo transactions, and
// navigation, [FindAll] / [ReplaceAll] provide literal and regex search,
// [WrapLine] computes soft-wrapping, and [CodeEditor] renders a complete editor
// with gutter diff marks, inline curly diagnostics, and pluggable [Highlighter]
// implementations such as [GoHighlighter] and [JSONHighlighter].
package editor
