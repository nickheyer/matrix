package editor

import (
	"unicode"
	"unicode/utf8"

	"github.com/nickheyer/matrix/style"
)

// TokenSpan styles a byte range [Start, End) within a single document line.
type TokenSpan struct {
	Start int // Inclusive byte offset in lineText
	End   int // Exclusive byte offset in lineText
	FG    style.Color
	BG    style.Color
	Attrs style.TextAttr
}

// Highlighter is the pluggable zero-dependency syntax highlighting interface.
// External modules (e.g. Tree-sitter or Chroma adapters) implement HighlightLine directly.
// Implementations MUST return TokenSpans sorted in ascending Start order and non-overlapping
// within [0, len(lineText)].
type Highlighter interface {
	HighlightLine(lineIdx int, lineText string) []TokenSpan
}

// DocumentHighlighter is an optional extension of Highlighter for stateful or
// multi-line highlighters (such as Tree-sitter or Chroma) that analyze the full
// document before HighlightLine is called for visible lines.
type DocumentHighlighter interface {
	Highlighter
	PrepareDocument(doc *Document)
}

// HighlighterFunc adapts a plain function to the Highlighter interface.
type HighlighterFunc func(lineIdx int, lineText string) []TokenSpan

// HighlightLine invokes f(lineIdx, lineText).
func (f HighlighterFunc) HighlightLine(lineIdx int, lineText string) []TokenSpan {
	if f == nil {
		return nil
	}
	return f(lineIdx, lineText)
}

// DiagnosticSeverity classifies an inline editor diagnostic.
type DiagnosticSeverity uint8

// DiagnosticSeverity constants classify severity levels for inline editor [Diagnostic] markers.
const (
	SeverityError DiagnosticSeverity = iota
	SeverityWarning
	SeverityInfo
	SeverityHint
)

// Diagnostic marks a line/column span with a native terminal curly colored underline (SGR 4:3 + 58:2)
// and an inline message shown when the cursor is on that line.
type Diagnostic struct {
	Line     int // 0-based line index
	StartCol int // 0-based inclusive rune column
	EndCol   int // 0-based exclusive rune column (<=StartCol underlines to end of line)
	Severity DiagnosticSeverity
	Message  string
}

// GutterDiffKind renders a thin git-diff indicator along the editor gutter edge.
type GutterDiffKind uint8

// GutterDiffKind constants identify git diff indicators rendered in the editor gutter.
const (
	DiffNone GutterDiffKind = iota
	DiffAdded
	DiffModified
	DiffDeleted
)

// GutterMark attaches an optional sign icon (e.g. breakpoint '●') and/or git diff marker to a line.
type GutterMark struct {
	Sign      rune
	SignColor style.Color
	Diff      GutterDiffKind
}

var goKeywords = map[string]struct{}{
	"break": {}, "case": {}, "chan": {}, "const": {}, "continue": {},
	"default": {}, "defer": {}, "else": {}, "fallthrough": {}, "for": {},
	"func": {}, "go": {}, "goto": {}, "if": {}, "import": {},
	"interface": {}, "map": {}, "package": {}, "range": {}, "return": {},
	"select": {}, "struct": {}, "switch": {}, "type": {}, "var": {},
}

var goBuiltins = map[string]struct{}{
	"any": {}, "bool": {}, "byte": {}, "comparable": {}, "complex64": {}, "complex128": {},
	"error": {}, "false": {}, "float32": {}, "float64": {}, "int": {}, "int8": {}, "int16": {},
	"int32": {}, "int64": {}, "iota": {}, "nil": {}, "rune": {}, "string": {}, "true": {},
	"uint": {}, "uint8": {}, "uint16": {}, "uint32": {}, "uint64": {}, "uintptr": {},
	"append": {}, "cap": {}, "clear": {}, "close": {}, "copy": {}, "delete": {},
	"len": {}, "make": {}, "max": {}, "min": {}, "new": {}, "panic": {}, "recover": {},
}

// GoHighlighter returns a fast, zero-dependency Go syntax highlighter styled with th.
func GoHighlighter(th *style.Theme) Highlighter {
	if th == nil {
		th = &style.TokyoNight
	}
	return HighlighterFunc(func(_ int, line string) []TokenSpan {
		var spans []TokenSpan
		n := len(line)
		for i := 0; i < n; {
			ch := line[i]
			// Line comment: //...
			if ch == '/' && i+1 < n && line[i+1] == '/' {
				spans = append(spans, TokenSpan{Start: i, End: n, FG: th.TextMuted, Attrs: style.AttrItalic})
				break
			}
			// Quoted string / rune / raw string
			if ch == '"' || ch == '\'' || ch == '`' {
				quote := ch
				start := i
				i++
				for i < n {
					if quote != '`' && line[i] == '\\' && i+1 < n {
						i += 2
						continue
					}
					if line[i] == quote {
						i++
						break
					}
					i++
				}
				spans = append(spans, TokenSpan{Start: start, End: i, FG: th.Success})
				continue
			}
			// Number literal
			if ch >= '0' && ch <= '9' {
				start := i
				for i < n && (isAlphaNumByte(line[i]) || line[i] == '.' || line[i] == '_') {
					i++
				}
				spans = append(spans, TokenSpan{Start: start, End: i, FG: th.Warning})
				continue
			}
			// Identifier / keyword / builtin / function call
			r, sz := utf8.DecodeRuneInString(line[i:])
			if unicode.IsLetter(r) || r == '_' {
				start := i
				i += sz
				for i < n {
					nr, nsz := utf8.DecodeRuneInString(line[i:])
					if !unicode.IsLetter(nr) && !unicode.IsDigit(nr) && nr != '_' {
						break
					}
					i += nsz
				}
				word := line[start:i]
				if _, ok := goKeywords[word]; ok {
					spans = append(spans, TokenSpan{Start: start, End: i, FG: th.Secondary, Attrs: style.AttrBold})
				} else if _, ok := goBuiltins[word]; ok {
					spans = append(spans, TokenSpan{Start: start, End: i, FG: th.Info})
				} else if i < n && line[i] == '(' {
					spans = append(spans, TokenSpan{Start: start, End: i, FG: th.Accent})
				}
				continue
			}
			i += sz
		}
		return spans
	})
}

// JSONHighlighter returns a fast, zero-dependency JSON syntax highlighter styled with th.
func JSONHighlighter(th *style.Theme) Highlighter {
	if th == nil {
		th = &style.TokyoNight
	}
	return HighlighterFunc(func(_ int, line string) []TokenSpan {
		var spans []TokenSpan
		n := len(line)
		for i := 0; i < n; {
			ch := line[i]
			if ch == '"' {
				start := i
				i++
				for i < n {
					if line[i] == '\\' && i+1 < n {
						i += 2
						continue
					}
					if line[i] == '"' {
						i++
						break
					}
					i++
				}
				// Peek past spaces: if followed by ':', this string is an object key!
				j := i
				for j < n && (line[j] == ' ' || line[j] == '\t') {
					j++
				}
				if j < n && line[j] == ':' {
					spans = append(spans, TokenSpan{Start: start, End: i, FG: th.Accent})
				} else {
					spans = append(spans, TokenSpan{Start: start, End: i, FG: th.Success})
				}
				continue
			}
			if (ch >= '0' && ch <= '9') || (ch == '-' && i+1 < n && line[i+1] >= '0' && line[i+1] <= '9') {
				start := i
				i++
				for i < n && (isAlphaNumByte(line[i]) || line[i] == '.' || line[i] == '+' || line[i] == '-') {
					i++
				}
				spans = append(spans, TokenSpan{Start: start, End: i, FG: th.Warning})
				continue
			}
			if ch >= 'a' && ch <= 'z' {
				start := i
				for i < n && line[i] >= 'a' && line[i] <= 'z' {
					i++
				}
				w := line[start:i]
				if w == "true" || w == "false" || w == "null" {
					spans = append(spans, TokenSpan{Start: start, End: i, FG: th.Secondary, Attrs: style.AttrBold})
				}
				continue
			}
			i++
		}
		return spans
	})
}

func isAlphaNumByte(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
