package ui

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui/editor"
	"github.com/rivo/uniseg"
)

// MarkdownProps configures rich Markdown rendering with optional syntax highlighting.
type MarkdownProps struct {
	Source    string
	Highlight func(lang string) editor.Highlighter
	TestID    string
	Style     style.Style // style of the column the blocks are laid out in
}

// Markdown renders clean styled Markdown (headings, code blocks, quotes, lists, dividers).
func Markdown(source string) matrix.Node {
	return MarkdownWith(MarkdownProps{Source: source})
}

// MarkdownWith renders styled Markdown configured by props, supporting optional fenced
// code block syntax highlighting via Highlight.
func MarkdownWith(props MarkdownProps) matrix.Node {
	return matrix.FC(markdownComponent, props)
}

func markdownComponent(c *matrix.Ctx, props MarkdownProps) matrix.Node {
	th := matrix.UseTheme(c)
	// Parsing and syntax highlighting depend only on the source, theme and highlighter, so they
	// are not redone when an ancestor re-renders for unrelated reasons.
	nodes := matrix.UseMemo(c, func() []matrix.Node {
		return buildMarkdownNodes(th, props)
	}, props.Source, th, props.Highlight)
	return matrix.Col(matrix.HostProps{Style: props.Style, TestID: props.TestID}, nodes...)
}

func buildMarkdownNodes(th *style.Theme, props MarkdownProps) []matrix.Node {
	normalized := strings.ReplaceAll(props.Source, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")
	var nodes []matrix.Node
	inCode := false
	codeLang := ""
	var codeLines []string

	flushCode := func(idx int) {
		if len(codeLines) == 0 {
			return
		}
		var inner []matrix.Node
		if codeLang != "" {
			inner = append(inner, matrix.Text(codeLang, style.Style{FG: th.Accent, Attrs: style.AttrDim}))
		}
		var hl editor.Highlighter
		if props.Highlight != nil {
			hl = props.Highlight(codeLang)
			if dh, ok := hl.(editor.DocumentHighlighter); ok {
				dh.PrepareDocument(editor.NewDocument(strings.Join(codeLines, "\n")))
			}
		}
		for li, cl := range codeLines {
			key := fmt.Sprintf("cl-%d", li)
			if hl == nil {
				inner = append(inner, matrix.Text(expandCodeTabs(cl), style.Style{FG: th.Success, TextWrap: style.WrapTruncate}).WithKey(key))
				continue
			}
			if cl == "" {
				inner = append(inner, matrix.Text("", style.Style{FG: th.TextPrimary, TextWrap: style.WrapTruncate}).WithKey(key))
				continue
			}
			spans := hl.HighlightLine(li, cl)
			if len(spans) == 0 {
				inner = append(inner, matrix.Text(expandCodeTabs(cl), style.Style{FG: th.TextPrimary, TextWrap: style.WrapTruncate}).WithKey(key))
				continue
			}
			inner = append(inner, renderHighlightedCodeLine(cl, spans, th).WithKey(key))
		}
		nodes = append(nodes, matrix.Box(
			matrix.HostProps{
				Style: style.Style{
					BG:          th.SurfaceElevated,
					Border:      style.BorderSingle,
					BorderSides: style.BorderLeft,
					BorderColor: th.Accent,
					Padding:     style.PadXY(1, 0),
					Margin:      style.PadXY(0, 1),
				},
			},
			inner...,
		).WithKey(fmt.Sprintf("md-code-%d", idx)))
		codeLines = nil
		codeLang = ""
	}

	var open mdFence // The fence that opened the code block being collected
	for i, raw := range lines {
		trim := strings.TrimSpace(raw)
		if inCode {
			// Only a fence of the same character, at least as long, without an info string and
			// not indented (much) deeper than the opening one closes the block; anything else -
			// shorter fences included - is code.
			if f, ok := parseMarkdownFence(raw); ok && f.char == open.char && f.length >= open.length && f.info == "" && f.indent <= open.indent+3 {
				inCode = false
				flushCode(i)
				continue
			}
			codeLines = append(codeLines, raw)
			continue
		}
		if f, ok := parseMarkdownFence(raw); ok {
			inCode, open = true, f
			codeLang = f.info
			continue
		}
		key := fmt.Sprintf("md-%d", i)
		switch {
		case trim == "":
			nodes = append(nodes, matrix.Box(matrix.HostProps{Style: style.Style{Height: style.Cells(1)}}).WithKey(key))
		case strings.HasPrefix(trim, "### "):
			nodes = append(nodes, matrix.Text(strings.TrimPrefix(trim, "### "), style.Style{FG: th.Secondary, Attrs: style.AttrBold}).WithKey(key))
		case strings.HasPrefix(trim, "## "):
			nodes = append(nodes, matrix.Text(strings.TrimPrefix(trim, "## "), style.Style{FG: th.Accent, Attrs: style.AttrBold}).WithKey(key))
		case strings.HasPrefix(trim, "# "):
			nodes = append(nodes, matrix.Text(strings.TrimPrefix(trim, "# "), style.Style{
				GradientFrom: th.GradientStart,
				GradientTo:   th.GradientEnd,
				Attrs:        style.AttrBold,
			}).WithKey(key))
		case strings.HasPrefix(trim, "> "):
			nodes = append(nodes, matrix.Box(
				matrix.HostProps{Style: style.Style{
					Border:      style.BorderHeavy,
					BorderSides: style.BorderLeft,
					BorderColor: th.Secondary,
					Padding:     style.PadXY(1, 0),
				}},
				matrix.Text(strings.TrimPrefix(trim, "> "), style.Style{FG: th.TextSecondary, Attrs: style.AttrItalic, TextWrap: style.WrapWord}),
			).WithKey(key))
		case strings.HasPrefix(trim, "- "), strings.HasPrefix(trim, "* "):
			nodes = append(nodes, matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 1}},
				matrix.Text("•", style.Style{FG: th.Accent, Attrs: style.AttrBold, NoShrink: true}),
				renderInlineMarkdown(th, trim[2:]),
			).WithKey(key))
		case trim == "---" || trim == "***":
			nodes = append(nodes, Divider(""))
		default:
			nodes = append(nodes, renderInlineMarkdown(th, raw).WithKey(key))
		}
	}
	if inCode {
		flushCode(len(lines))
	}
	return nodes
}

func renderInlineMarkdown(th *style.Theme, line string) *matrix.Element {
	if !strings.Contains(line, "**") {
		return matrix.Text(line, style.Style{FG: th.TextPrimary, TextWrap: style.WrapWord, FlexGrow: 1})
	}
	runs := parseInlineBold(line)
	if len(runs) == 0 || (len(runs) == 1 && !runs[0].bold) {
		return matrix.Text(runsText(runs), style.Style{FG: th.TextPrimary, TextWrap: style.WrapWord, FlexGrow: 1})
	}
	return matrix.FC(inlineRunsComponent, runs)
}

// mdRun is one contiguous run of inline Markdown text sharing a style.
type mdRun struct {
	text string
	bold bool
}

func runsText(runs []mdRun) string {
	var sb strings.Builder
	for _, r := range runs {
		sb.WriteString(r.text)
	}
	return sb.String()
}

// parseInlineBold splits line on ** delimiters into plain/bold runs. Delimiters pair left to
// right; an unmatched trailing delimiter stays literal text.
func parseInlineBold(line string) []mdRun {
	parts := strings.Split(line, "**")
	if len(parts)%2 == 0 {
		last := len(parts) - 1
		parts[last-1] += "**" + parts[last]
		parts = parts[:last]
	}
	runs := make([]mdRun, 0, len(parts))
	for i, part := range parts {
		if part != "" {
			runs = append(runs, mdRun{text: part, bold: i%2 == 1})
		}
	}
	return runs
}

// inlineRunsComponent flows styled runs as one word-wrapped paragraph at its measured width
// (the layout re-runs within the same frame once the width is known, so nothing unwrapped is
// ever painted).
func inlineRunsComponent(c *matrix.Ctx, runs []mdRun) matrix.Node {
	th := matrix.UseTheme(c)
	onMeasure, rect := matrix.UseMeasure(c)
	// The paragraph is split into words once; both its natural width and its lines at the
	// measured width come from them.
	words := splitStyledWords(runs)
	lines := wrapStyledWords(words, rect.W)
	rows := make([]matrix.Node, 0, len(lines)+1)
	// A zero-height strut as wide as the unwrapped paragraph gives the column its natural
	// width, so a content-sized parent (a Row, a shrink-to-fit box) still has room for the text
	// before and after it is wrapped, while a narrower parent simply shrinks the column.
	natural := naturalWidth(words)
	rows = append(rows, matrix.Box(matrix.HostProps{Style: style.Style{
		Width: style.Cells(natural), Height: style.Cells(0), NoShrink: true,
	}}).WithKey("strut"))
	for i, ln := range lines {
		pieces := make([]matrix.Node, 0, len(ln))
		for _, pc := range ln {
			// Body text in the color every other paragraph has (one without any bold is
			// plain TextPrimary text); bold is told apart by its weight alone.
			st := style.Style{FG: th.TextPrimary, TextWrap: style.WrapNone, NoShrink: true}
			if pc.bold {
				st.Attrs = style.AttrBold
			}
			pieces = append(pieces, matrix.Text(pc.text, st))
		}
		rows = append(rows, matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), NoShrink: true}},
			pieces...,
		).WithKey(fmt.Sprintf("ln-%d", i)))
	}
	return matrix.Col(matrix.HostProps{OnLayout: onMeasure, Style: style.Style{FlexGrow: 1}}, rows...)
}

type mdWord struct {
	pieces []mdRun
	w      int
}

// mdRunBuilder accumulates styled text into runs, merging consecutive text of the same style.
// The trailing run is built in a strings.Builder so that appending n fragments costs O(total
// length), not O(n * length) as repeated string concatenation would.
type mdRunBuilder struct {
	runs     []mdRun
	open     strings.Builder
	openBold bool
	w        int
}

func (b *mdRunBuilder) add(text string, bold bool) {
	if b.open.Len() > 0 && b.openBold != bold {
		b.closeRun()
	}
	b.open.WriteString(text)
	b.openBold = bold
	b.w += term.StringWidth(text)
}

func (b *mdRunBuilder) closeRun() {
	if b.open.Len() > 0 {
		b.runs = append(b.runs, mdRun{text: b.open.String(), bold: b.openBold})
		b.open.Reset()
	}
}

func (b *mdRunBuilder) empty() bool { return b.open.Len() == 0 && len(b.runs) == 0 }

// lastBold reports the style of the last text added (b must not be empty).
func (b *mdRunBuilder) lastBold() bool {
	if b.open.Len() > 0 {
		return b.openBold
	}
	return b.runs[len(b.runs)-1].bold
}

// take returns the accumulated runs and their width, and resets b.
func (b *mdRunBuilder) take() mdWord {
	b.closeRun()
	wd := mdWord{pieces: b.runs, w: b.w}
	b.runs, b.w = nil, 0
	return wd
}

// wrapStyledRuns greedily word-wraps runs into lines of at most maxW cells, collapsing
// whitespace like WrapWord and hard-breaking over-long words at grapheme boundaries.
// It returns nil until a width is known.
func wrapStyledRuns(runs []mdRun, maxW int) [][]mdRun {
	if maxW <= 0 {
		return nil
	}
	return wrapStyledWords(splitStyledWords(runs), maxW)
}

// naturalWidth is the width of words laid out on one line: the words and a space between
// each two (what wrapStyledWords makes of them when nothing has to wrap).
func naturalWidth(words []mdWord) int {
	w := max(0, len(words)-1)
	for _, wd := range words {
		w += wd.w
	}
	return w
}

// splitStyledWords splits runs into the words between their whitespace. A word can span runs
// (a bold part inside a word) and so is a sequence of styled pieces.
func splitStyledWords(runs []mdRun) []mdWord {
	var words []mdWord
	var cur mdRunBuilder
	for _, r := range runs {
		s := r.text
		for s != "" {
			i := strings.IndexFunc(s, unicode.IsSpace)
			if i < 0 {
				cur.add(s, r.bold)
				break
			}
			if i > 0 {
				cur.add(s[:i], r.bold)
			}
			if !cur.empty() {
				words = append(words, cur.take())
			}
			_, sz := utf8.DecodeRuneInString(s[i:])
			s = s[i+sz:]
		}
	}
	if !cur.empty() {
		words = append(words, cur.take())
	}
	return words
}

// wrapStyledWords lays words out in lines of at most maxW cells (see wrapStyledRuns). It
// returns nil until a width is known.
func wrapStyledWords(words []mdWord, maxW int) [][]mdRun {
	if maxW <= 0 {
		return nil
	}
	var lines [][]mdRun
	var line mdRunBuilder
	newLine := func() {
		lines = append(lines, line.take().pieces)
	}
	for _, wd := range words {
		if line.w > 0 && line.w+1+wd.w > maxW {
			newLine()
		}
		if line.w > 0 {
			// The separating space joins a bold run only when both neighbours are bold.
			line.add(" ", line.lastBold() && wd.pieces[0].bold)
		}
		if line.w+wd.w <= maxW {
			for _, pc := range wd.pieces {
				line.add(pc.text, pc.bold)
			}
			continue
		}
		for _, pc := range wd.pieces {
			gr := uniseg.NewGraphemes(pc.text)
			for gr.Next() {
				if cw := gr.Width(); line.w > 0 && line.w+cw > maxW {
					newLine()
				}
				line.add(gr.Str(), pc.bold)
			}
		}
	}
	if !line.empty() {
		newLine()
	}
	return lines
}

// mdFence is a code fence line: its indentation in columns, the fence character (backtick or
// tilde), how many of them, and the info string after them.
type mdFence struct {
	indent int
	char   byte
	length int
	info   string
}

// parseMarkdownFence parses line as a CommonMark code fence: three or more backticks or tildes
// after the indentation, then an optional info string (which, for a backtick fence, contains no
// backtick). Indentation is not limited to three columns, because this renderer has no notion
// of the list item or quote a fence may sit in.
func parseMarkdownFence(line string) (mdFence, bool) {
	i, indent := 0, 0
	for ; i < len(line); i++ {
		if line[i] == ' ' {
			indent++
		} else if line[i] == '\t' {
			indent += 4 - indent%4
		} else {
			break
		}
	}
	if i >= len(line) || (line[i] != '`' && line[i] != '~') {
		return mdFence{}, false
	}
	f := mdFence{indent: indent, char: line[i]}
	start := i
	for i < len(line) && line[i] == f.char {
		i++
	}
	if f.length = i - start; f.length < 3 {
		return mdFence{}, false
	}
	f.info = strings.TrimSpace(line[i:])
	if f.char == '`' && strings.IndexByte(f.info, '`') >= 0 {
		return mdFence{}, false // e.g. inline code: ```x``` is not a fence
	}
	return f, true
}

func expandCodeTabs(s string) string {
	if !strings.ContainsRune(s, '\t') {
		return s
	}
	return strings.ReplaceAll(s, "\t", "    ")
}

func renderHighlightedCodeLine(line string, spans []editor.TokenSpan, th *style.Theme) *matrix.Element {
	parts := make([]matrix.Node, 0, len(spans)*2)
	pos := 0
	n := len(line)
	for _, sp := range spans {
		s := max(pos, min(n, sp.Start))
		e := max(s, min(n, sp.End))
		if s > pos {
			parts = append(parts, matrix.Text(expandCodeTabs(line[pos:s]), style.Style{FG: th.TextPrimary, TextWrap: style.WrapNone, NoShrink: true}))
		}
		if e > s {
			fg := sp.FG
			if !fg.IsSet() {
				fg = th.TextPrimary
			}
			parts = append(parts, matrix.Text(expandCodeTabs(line[s:e]), style.Style{
				FG:       fg,
				BG:       sp.BG,
				Attrs:    sp.Attrs,
				TextWrap: style.WrapNone,
				NoShrink: true,
			}))
		}
		pos = e
	}
	if pos < n {
		parts = append(parts, matrix.Text(expandCodeTabs(line[pos:]), style.Style{FG: th.TextPrimary, TextWrap: style.WrapNone, NoShrink: true}))
	}
	return matrix.Row(matrix.HostProps{Style: style.Style{Height: style.Cells(1), Overflow: style.OverflowHidden}}, parts...)
}
