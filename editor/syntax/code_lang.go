package syntax

import (
	"strings"
	"unicode"

	"github.com/nickheyer/matrix/editor"
	"github.com/nickheyer/matrix/style"
)

type langSpec struct {
	lineComment    string
	altLineComment string
	blockComments  bool
	backtickStr    bool
	hashAttribute  bool
	atDecorator    bool
	keywords       map[string]struct{}
	builtins       map[string]struct{}
}

func wordSet(words ...string) map[string]struct{} {
	m := make(map[string]struct{}, len(words))
	for _, w := range words {
		m[w] = struct{}{}
	}
	return m
}

var (
	rustSpec = langSpec{
		lineComment:   "//",
		blockComments: true,
		hashAttribute: true,
		keywords: wordSet(
			"as", "async", "await", "break", "const", "continue", "crate", "dyn",
			"else", "enum", "extern", "fn", "for", "if", "impl", "in", "let",
			"loop", "match", "mod", "move", "mut", "pub", "ref", "return", "self",
			"Self", "static", "struct", "super", "trait", "type", "unsafe", "use",
			"where", "while",
		),
		builtins: wordSet(
			"bool", "char", "str", "u8", "u16", "u32", "u64", "usize", "i8", "i16",
			"i32", "i64", "isize", "f32", "f64", "Option", "Result", "Some", "None",
			"Ok", "Err", "Vec", "String", "Box", "true", "false",
		),
	}

	tsSpec = langSpec{
		lineComment:   "//",
		blockComments: true,
		backtickStr:   true,
		atDecorator:   true,
		keywords: wordSet(
			"as", "async", "await", "break", "case", "catch", "class", "const",
			"continue", "default", "delete", "do", "else", "enum", "export",
			"extends", "finally", "for", "from", "function", "if", "implements",
			"import", "in", "instanceof", "interface", "let", "new", "of",
			"private", "protected", "public", "readonly", "return", "static",
			"switch", "throw", "try", "type", "typeof", "var", "void", "while",
			"yield",
		),
		builtins: wordSet(
			"any", "boolean", "number", "string", "symbol", "unknown", "never",
			"object", "undefined", "null", "true", "false", "Promise", "Array",
			"Record", "Map", "Set", "console", "Math",
		),
	}

	pythonSpec = langSpec{
		lineComment: "#",
		atDecorator: true,
		keywords: wordSet(
			"and", "as", "assert", "async", "await", "break", "class", "continue",
			"def", "del", "elif", "else", "except", "finally", "for", "from",
			"global", "if", "import", "in", "is", "lambda", "nonlocal", "not",
			"or", "pass", "raise", "return", "try", "while", "with", "yield",
			"match", "case",
		),
		builtins: wordSet(
			"True", "False", "None", "self", "int", "float", "str", "bool",
			"list", "dict", "set", "tuple", "len", "range", "print", "enumerate",
			"isinstance", "type",
		),
	}

	cSpec = langSpec{
		lineComment:   "//",
		blockComments: true,
		hashAttribute: true,
		keywords: wordSet(
			"auto", "break", "case", "class", "const", "constexpr", "continue",
			"default", "delete", "do", "else", "enum", "explicit", "extern",
			"for", "friend", "goto", "if", "inline", "namespace", "new",
			"noexcept", "operator", "override", "private", "protected", "public",
			"register", "return", "sizeof", "static", "struct", "switch",
			"template", "this", "throw", "try", "typedef", "typename", "union",
			"using", "virtual", "volatile", "while",
		),
		builtins: wordSet(
			"bool", "char", "double", "float", "int", "long", "short", "signed",
			"unsigned", "void", "size_t", "uint8_t", "uint16_t", "uint32_t",
			"uint64_t", "int32_t", "int64_t", "true", "false", "nullptr", "NULL",
		),
	}

	shellSpec = langSpec{
		lineComment: "#",
		backtickStr: true,
		keywords: wordSet(
			"if", "then", "elif", "else", "fi", "case", "esac", "for", "select",
			"while", "until", "do", "done", "in", "function", "time", "return",
			"exit", "export", "local", "readonly", "unset",
		),
		builtins: wordSet(
			"echo", "printf", "cd", "pwd", "ls", "test", "true", "false", "read",
			"grep", "sed", "awk", "find",
		),
	}

	sqlSpec = langSpec{
		lineComment:    "--",
		altLineComment: "#",
		blockComments:  true,
		keywords: wordSet(
			"SELECT", "FROM", "WHERE", "INSERT", "INTO", "VALUES", "UPDATE", "SET",
			"DELETE", "CREATE", "TABLE", "ALTER", "DROP", "JOIN", "INNER", "LEFT",
			"RIGHT", "ON", "GROUP", "BY", "ORDER", "ASC", "DESC", "LIMIT",
			"OFFSET", "HAVING", "AS", "AND", "OR", "NOT", "IN", "IS", "NULL",
			"DISTINCT", "UNION", "ALL", "CASE", "WHEN", "THEN", "ELSE", "END",
			"select", "from", "where", "insert", "into", "values", "update", "set",
			"delete", "create", "table", "alter", "drop", "join", "inner", "left",
			"right", "on", "group", "by", "order", "asc", "desc", "limit",
			"offset", "having", "as", "and", "or", "not", "in", "is", "null",
			"distinct", "union", "all", "case", "when", "then", "else", "end",
		),
		builtins: wordSet(
			"COUNT", "SUM", "AVG", "MIN", "MAX", "INT", "INTEGER", "TEXT",
			"VARCHAR", "BOOLEAN", "TIMESTAMP", "TRUE", "FALSE",
			"count", "sum", "avg", "min", "max", "int", "integer", "text",
			"varchar", "boolean", "timestamp", "true", "false",
		),
	}
)

type codeHighlighter struct {
	spec    langSpec
	th      *style.Theme
	docVer  uint64
	cached  [][]editor.TokenSpan
	hasPrep bool
}

func newCodeHighlighter(spec langSpec, th *style.Theme) editor.Highlighter {
	if th == nil {
		th = &style.TokyoNight
	}
	return &codeHighlighter{spec: spec, th: th}
}

func (h *codeHighlighter) PrepareDocument(doc *editor.Document) {
	if doc == nil {
		h.cached = nil
		h.hasPrep = false
		return
	}
	ver := doc.Version()
	if h.hasPrep && ver == h.docVer {
		return
	}
	n := doc.LineCount()
	out := make([][]editor.TokenSpan, n)
	inBlock := false
	for i := 0; i < n; i++ {
		out[i], inBlock = h.highlightOne(doc.Line(i), inBlock)
	}
	h.cached = out
	h.docVer = ver
	h.hasPrep = true
}

func (h *codeHighlighter) HighlightLine(lineIdx int, lineText string) []editor.TokenSpan {
	if h.hasPrep && lineIdx >= 0 && lineIdx < len(h.cached) {
		return h.cached[lineIdx]
	}
	spans, _ := h.highlightOne(lineText, false)
	return spans
}

func (h *codeHighlighter) highlightOne(line string, inBlock bool) ([]editor.TokenSpan, bool) {
	var spans []editor.TokenSpan
	n := len(line)
	i := 0

	if inBlock {
		if end := strings.Index(line, "*/"); end >= 0 {
			spans = append(spans, editor.TokenSpan{Start: 0, End: end + 2, FG: h.th.TextMuted, Attrs: style.AttrItalic})
			i = end + 2
			inBlock = false
		} else {
			if n > 0 {
				spans = append(spans, editor.TokenSpan{Start: 0, End: n, FG: h.th.TextMuted, Attrs: style.AttrItalic})
			}
			return spans, true
		}
	}

	for i < n {
		if h.spec.lineComment != "" && strings.HasPrefix(line[i:], h.spec.lineComment) {
			spans = append(spans, editor.TokenSpan{Start: i, End: n, FG: h.th.TextMuted, Attrs: style.AttrItalic})
			break
		}
		if h.spec.altLineComment != "" && strings.HasPrefix(line[i:], h.spec.altLineComment) {
			spans = append(spans, editor.TokenSpan{Start: i, End: n, FG: h.th.TextMuted, Attrs: style.AttrItalic})
			break
		}
		if h.spec.blockComments && strings.HasPrefix(line[i:], "/*") {
			if end := strings.Index(line[i+2:], "*/"); end >= 0 {
				endIdx := i + 2 + end + 2
				spans = append(spans, editor.TokenSpan{Start: i, End: endIdx, FG: h.th.TextMuted, Attrs: style.AttrItalic})
				i = endIdx
				continue
			}
			spans = append(spans, editor.TokenSpan{Start: i, End: n, FG: h.th.TextMuted, Attrs: style.AttrItalic})
			return spans, true
		}

		ch := line[i]
		if ch == '"' || ch == '\'' || (h.spec.backtickStr && ch == '`') {
			q := ch
			start := i
			i++
			for i < n {
				if q != '`' && line[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if line[i] == q {
					i++
					break
				}
				i++
			}
			spans = append(spans, editor.TokenSpan{Start: start, End: i, FG: h.th.Success})
			continue
		}

		if (h.spec.hashAttribute && ch == '#' && i == 0) || (h.spec.atDecorator && ch == '@') {
			start := i
			i++
			for i < n && (isIdentPart(line[i]) || line[i] == '.' || line[i] == '_') {
				i++
			}
			spans = append(spans, editor.TokenSpan{Start: start, End: i, FG: h.th.Secondary})
			continue
		}

		if isDigit(ch) {
			start := i
			for i < n && (isIdentPart(line[i]) || line[i] == '.') {
				i++
			}
			spans = append(spans, editor.TokenSpan{Start: start, End: i, FG: h.th.Warning})
			continue
		}

		if isIdentStart(ch) {
			start := i
			for i < n && isIdentPart(line[i]) {
				i++
			}
			word := line[start:i]
			if _, ok := h.spec.keywords[word]; ok {
				spans = append(spans, editor.TokenSpan{Start: start, End: i, FG: h.th.Accent, Attrs: style.AttrBold})
			} else if _, ok := h.spec.builtins[word]; ok {
				spans = append(spans, editor.TokenSpan{Start: start, End: i, FG: h.th.Info})
			} else if unicode.IsUpper(rune(word[0])) {
				spans = append(spans, editor.TokenSpan{Start: start, End: i, FG: h.th.Secondary})
			}
			continue
		}

		i++
	}
	return spans, inBlock
}
