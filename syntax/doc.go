// Package syntax provides Chroma and Tree-sitter syntax highlighting adapters
// for Matrix's [github.com/nickheyer/matrix/ui/editor.Highlighter],
// [github.com/nickheyer/matrix/ui/editor.DocumentHighlighter], and
// [github.com/nickheyer/matrix/ui.MarkdownWith].
//
// It offers:
//   - [Palette], [PaletteFromTheme], [PaletteFromChromaStyle], and [NormalizeSpans]
//     for semantic token styling and strict span normalization.
//   - [ChromaHighlighter] backed by Chroma v2 with document-version caching and
//     accurate multi-line token splitting across line boundaries.
//   - Zero-CGO Tree-sitter-compatible AST/CST interfaces ([Point], [InputEdit],
//     [SyntaxNode], [SyntaxTree], [Parser], [Language]), a full S-expression query
//     engine ([ParseQuery], [Query]), [TreeSitterHighlighter], and pure-Go built-in
//     parsers for Go, JSON, and TOML ([BuiltinLanguage]).
//   - Unified discovery and Markdown helpers ([NewHighlighter], [ForFile],
//     [ForLanguage], [DetectLanguage], [Languages], [MarkdownHighlighter]).
package syntax
