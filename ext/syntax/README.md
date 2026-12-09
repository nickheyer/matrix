# matrix-syntax (`github.com/nickheyer/matrix/ext/syntax`)

Syntax highlighting adapters for Matrix's [`ui/editor`](../../ui/editor) (`editor.Highlighter`, `editor.DocumentHighlighter`) and [`ui.MarkdownWith`](../../ui/dataviz.go), combining **Chroma v2** (200+ languages & themes) with a **zero-CGO Tree-sitter AST/CST & S-expression query engine** (including pure-Go parsers for **Go**, **JSON**, and **TOML**).

## Features

- **Matrix Theme & Chroma Style Palettes (`palette.go`):**
  - `PaletteFromTheme(th *style.Theme)` maps Matrix themes (`TokyoNight`, `CatppuccinMocha`, `RosePine`, `Nord`, `MatrixNeon`, `GitHubLight`, or custom themes) across 17 semantic roles.
  - `PaletteFromChromaStyle(name string)` adapts any built-in Chroma style (`"tokyonight-night"`, `"monokai"`, `"github"`, `"dracula"`, etc.).
  - `NormalizeSpans` guarantees sorted, non-overlapping, clamped `[0, lineLen]` `editor.TokenSpan` slices.
- **Chroma v2 Backend (`chroma.go`):**
  - `ChromaHighlighter` implements both `editor.Highlighter` and `editor.DocumentHighlighter`.
  - Document-version cached tokenization via `chroma.Coalesce` splits multi-line tokens (block comments `/* ... */`, raw strings, Python triple-quoted docstrings, heredocs) accurately across every line.
- **Zero-CGO Tree-sitter Engine (`treesitter.go`, `queries.go`, `builtin_parsers.go`):**
  - Clean `Point`, `InputEdit`, `SyntaxNode`, `SyntaxTree`, `Parser`, and `Language` abstractions matching Tree-sitter semantics so CGO/WASM bindings adapt in ~20 lines.
  - Full S-expression `.scm` parser & executor (`ParseQuery`) supporting nested patterns, field filters (`name: (...)`), negated fields (`!field`), groupings, wildcards (`(_)`, `_`), alternations (`[...]`), anchors (`.`), quantifiers (`?`, `*`, `+`), and predicates (`#eq?`, `#not-eq?`, `#match?`, `#not-match?`, `#any-of?`).
  - Built-in pure-Go CST parsers and default `.scm` queries for **Go**, **JSON**, and **TOML** (`BuiltinLanguage`).
- **Unified Registry & Markdown (`registry.go`, `markdown.go`):**
  - `NewHighlighter`, `ForFile`, `ForLanguage`, `DetectLanguage`, `Languages`, and `MarkdownHighlighter`.

## Demo

[`cmd/syntax-demo`](cmd/syntax-demo): edit the Go, JSON, TOML, Python and Markdown samples, switch engines and colors, and inspect `Tree()` and `Query.Captures` live.

```sh
cd ext/syntax && go run ./cmd/syntax-demo
```

## Usage

### CodeEditor

```go
hl := syntax.ForFile("server.go", syntax.WithTheme(&style.TokyoNight))

editor.CodeEditor(editor.Props{
    Value:       code,
    OnChange:    setCode,
    LineNumbers: true,
    Highlighter: hl,
})
```

### MarkdownWith

```go
ui.MarkdownWith(ui.MarkdownProps{
    Source:    markdownSource,
    Highlight: syntax.MarkdownHighlighter(syntax.WithTheme(&style.CatppuccinMocha)),
})
```

### Adapting an External Tree-sitter Parser

Implement `syntax.SyntaxNode`, `syntax.SyntaxTree`, and `syntax.Parser`, then register or pass a `*syntax.Language`:

```go
rustLang := &syntax.Language{
    Name:         "Rust",
    NewParser:    func() syntax.Parser { return myTreeSitterRustAdapter{} },
    DefaultQuery: `(function_item name: (identifier) @function) ["fn" "let"] @keyword`,
}
syntax.RegisterLanguage(rustLang, ".rs", "rust")
```
