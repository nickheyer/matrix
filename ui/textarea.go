package ui

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui/editor"
)

// TextAreaProps configures a multi-line editable code/text view backed by the Piece-Table editor engine.
type TextAreaProps struct {
	Value         string
	Document      *editor.Document // Optional direct Piece-Table Document for zero-copy large-file editing
	LineNumbers   bool
	SoftWrap      bool
	ReadOnly      bool
	TabSize       int  // Width of a tab stop in cells (the editor's default when 0)
	TabIndents    bool // Tab inserts indentation instead of moving focus to the next widget
	FocusID       string
	AutoFocus     bool
	TestID        string
	Style         style.Style
	HighlightLine func(lineIdx int, text string) style.Color
	Highlighter   editor.Highlighter
	Diagnostics   []editor.Diagnostic
	GutterMarks   map[int]editor.GutterMark
	OnChange      func(string)
	OnCursor      func(line, runeCol int) // Called when the primary caret moves
}

// TextArea renders a multi-line scrollable text/code editor powered by the O(log N) Piece-Table
// engine, supporting selections, multi-cursor, grouped undo/redo, soft-wrap, inline regex
// Find & Replace, diagnostics, and mouse drag/double/triple-click selection.
func TextArea(props TextAreaProps) matrix.Node {
	hl := props.Highlighter
	if hl == nil && props.HighlightLine != nil {
		fn := props.HighlightLine
		hl = editor.HighlighterFunc(func(lineIdx int, text string) []editor.TokenSpan {
			if col := fn(lineIdx, text); col.IsSet() {
				return []editor.TokenSpan{{Start: 0, End: len(text), FG: col}}
			}
			return nil
		})
	}
	return editor.CodeEditor(editor.Props{
		Document:    props.Document,
		Value:       props.Value,
		OnChange:    props.OnChange,
		OnCursor:    props.OnCursor,
		ReadOnly:    props.ReadOnly,
		LineNumbers: props.LineNumbers,
		SoftWrap:    props.SoftWrap,
		TabSize:     props.TabSize,
		TabIndents:  props.TabIndents,
		Highlighter: hl,
		Diagnostics: props.Diagnostics,
		GutterMarks: props.GutterMarks,
		FocusID:     props.FocusID,
		AutoFocus:   props.AutoFocus,
		Style:       props.Style,
		TestID:      props.TestID,
	})
}
