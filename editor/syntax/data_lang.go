package syntax

import (
	"strings"
	"unicode"

	"github.com/nickheyer/matrix/editor"
	"github.com/nickheyer/matrix/style"
)

func newJSONHighlighter(th *style.Theme) editor.Highlighter {
	if th == nil {
		th = &style.TokyoNight
	}
	return editor.HighlighterFunc(func(_ int, line string) []editor.TokenSpan {
		var spans []editor.TokenSpan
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
				j := i
				for j < n && (line[j] == ' ' || line[j] == '\t') {
					j++
				}
				fg := th.Success
				attrs := style.AttrNone
				if j < n && line[j] == ':' {
					fg = th.Info
					attrs = style.AttrBold
				}
				spans = append(spans, editor.TokenSpan{Start: start, End: i, FG: fg, Attrs: attrs})
				continue
			}
			if ch == '-' || (ch >= '0' && ch <= '9') {
				start := i
				i++
				for i < n && (isDigit(line[i]) || line[i] == '.' || line[i] == 'e' || line[i] == 'E' || line[i] == '+' || line[i] == '-') {
					i++
				}
				spans = append(spans, editor.TokenSpan{Start: start, End: i, FG: th.Warning})
				continue
			}
			if isASCIIAlpha(ch) {
				start := i
				for i < n && isASCIIAlpha(line[i]) {
					i++
				}
				word := line[start:i]
				if word == "true" || word == "false" || word == "null" {
					spans = append(spans, editor.TokenSpan{Start: start, End: i, FG: th.Accent, Attrs: style.AttrBold})
				}
				continue
			}
			if ch == ':' || ch == '{' || ch == '}' || ch == '[' || ch == ']' || ch == ',' {
				spans = append(spans, editor.TokenSpan{Start: i, End: i + 1, FG: th.TextMuted})
			}
			i++
		}
		return spans
	})
}

func newTOMLHighlighter(th *style.Theme) editor.Highlighter {
	if th == nil {
		th = &style.TokyoNight
	}
	return editor.HighlighterFunc(func(_ int, line string) []editor.TokenSpan {
		var spans []editor.TokenSpan
		n := len(line)
		i := 0
		for i < n && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		if i < n && line[i] == '[' {
			end := strings.IndexByte(line[i:], ']')
			if end >= 0 {
				spans = append(spans, editor.TokenSpan{Start: i, End: i + end + 1, FG: th.Accent, Attrs: style.AttrBold})
				i += end + 1
			}
		}
		for i < n {
			ch := line[i]
			if ch == '#' {
				spans = append(spans, editor.TokenSpan{Start: i, End: n, FG: th.TextMuted, Attrs: style.AttrItalic})
				break
			}
			if ch == '"' || ch == '\'' {
				q := ch
				start := i
				i++
				for i < n {
					if q == '"' && line[i] == '\\' && i+1 < n {
						i += 2
						continue
					}
					if line[i] == q {
						i++
						break
					}
					i++
				}
				spans = append(spans, editor.TokenSpan{Start: start, End: i, FG: th.Success})
				continue
			}
			if isIdentStart(ch) {
				start := i
				for i < n && (isIdentPart(line[i]) || line[i] == '-') {
					i++
				}
				word := line[start:i]
				j := i
				for j < n && (line[j] == ' ' || line[j] == '\t') {
					j++
				}
				switch {
				case j < n && line[j] == '=':
					spans = append(spans, editor.TokenSpan{Start: start, End: i, FG: th.Info, Attrs: style.AttrBold})
				case word == "true" || word == "false":
					spans = append(spans, editor.TokenSpan{Start: start, End: i, FG: th.Accent, Attrs: style.AttrBold})
				}
				continue
			}
			if isDigit(ch) {
				start := i
				for i < n && (isDigit(line[i]) || line[i] == '.' || line[i] == '_' || line[i] == '-' || line[i] == ':') {
					i++
				}
				spans = append(spans, editor.TokenSpan{Start: start, End: i, FG: th.Warning})
				continue
			}
			i++
		}
		return spans
	})
}

func newYAMLHighlighter(th *style.Theme) editor.Highlighter {
	if th == nil {
		th = &style.TokyoNight
	}
	return editor.HighlighterFunc(func(_ int, line string) []editor.TokenSpan {
		var spans []editor.TokenSpan
		n := len(line)
		for i := 0; i < n; {
			ch := line[i]
			if ch == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
				spans = append(spans, editor.TokenSpan{Start: i, End: n, FG: th.TextMuted, Attrs: style.AttrItalic})
				break
			}
			if ch == '"' || ch == '\'' {
				q := ch
				start := i
				i++
				for i < n {
					if q == '"' && line[i] == '\\' && i+1 < n {
						i += 2
						continue
					}
					if line[i] == q {
						i++
						break
					}
					i++
				}
				spans = append(spans, editor.TokenSpan{Start: start, End: i, FG: th.Success})
				continue
			}
			if isIdentStart(ch) {
				start := i
				for i < n && (isIdentPart(line[i]) || line[i] == '-' || line[i] == '.') {
					i++
				}
				word := line[start:i]
				switch {
				case i < n && line[i] == ':' && (i+1 == n || line[i+1] == ' ' || line[i+1] == '\t'):
					spans = append(spans, editor.TokenSpan{Start: start, End: i, FG: th.Info, Attrs: style.AttrBold})
				case word == "true" || word == "false" || word == "null" || word == "~":
					spans = append(spans, editor.TokenSpan{Start: start, End: i, FG: th.Accent, Attrs: style.AttrBold})
				}
				continue
			}
			if isDigit(ch) && (i == 0 || !isIdentPart(line[i-1])) {
				start := i
				for i < n && (isDigit(line[i]) || line[i] == '.') {
					i++
				}
				spans = append(spans, editor.TokenSpan{Start: start, End: i, FG: th.Warning})
				continue
			}
			if ch == '-' && i+1 < n && line[i+1] == ' ' {
				spans = append(spans, editor.TokenSpan{Start: i, End: i + 1, FG: th.Accent})
			}
			i++
		}
		return spans
	})
}

func newMarkdownHighlighter(th *style.Theme) editor.Highlighter {
	if th == nil {
		th = &style.TokyoNight
	}
	return editor.HighlighterFunc(func(_ int, line string) []editor.TokenSpan {
		trimmed := strings.TrimLeftFunc(line, unicode.IsSpace)
		lead := len(line) - len(trimmed)
		if trimmed == "" {
			return nil
		}
		if strings.HasPrefix(trimmed, "#") {
			return []editor.TokenSpan{{Start: lead, End: len(line), FG: th.Accent, Attrs: style.AttrBold}}
		}
		if strings.HasPrefix(trimmed, "```") {
			return []editor.TokenSpan{{Start: lead, End: len(line), FG: th.Secondary, Attrs: style.AttrDim}}
		}
		if strings.HasPrefix(trimmed, ">") {
			return []editor.TokenSpan{{Start: lead, End: len(line), FG: th.TextMuted, Attrs: style.AttrItalic}}
		}

		var spans []editor.TokenSpan
		n := len(line)
		i := 0
		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") {
			spans = append(spans, editor.TokenSpan{Start: lead, End: lead + 1, FG: th.Accent, Attrs: style.AttrBold})
			i = lead + 1
		}
		for i < n {
			if line[i] == '`' {
				end := strings.IndexByte(line[i+1:], '`')
				if end >= 0 {
					spans = append(spans, editor.TokenSpan{Start: i, End: i + 1 + end + 1, FG: th.Success})
					i += 1 + end + 1
					continue
				}
			}
			if line[i] == '[' {
				closeBr := strings.IndexByte(line[i+1:], ']')
				if closeBr >= 0 {
					after := i + 1 + closeBr + 1
					if after < n && line[after] == '(' {
						closeParen := strings.IndexByte(line[after+1:], ')')
						if closeParen >= 0 {
							end := after + 1 + closeParen + 1
							spans = append(spans, editor.TokenSpan{Start: i, End: end, FG: th.Info, Attrs: style.AttrUnderline})
							i = end
							continue
						}
					}
				}
			}
			i++
		}
		return spans
	})
}

func isDigit(b byte) bool      { return b >= '0' && b <= '9' }
func isASCIIAlpha(b byte) bool { return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') }
func isIdentStart(b byte) bool { return isASCIIAlpha(b) || b == '_' }
func isIdentPart(b byte) bool  { return isIdentStart(b) || isDigit(b) }
