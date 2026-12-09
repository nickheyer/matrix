package ui

import (
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui/editor"
)

var sparkBlocks = []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

// SparklineProps configures a compact 1-line Unicode vertical sparkline.
type SparklineProps struct {
	Data         []float64
	GradientFrom style.Color
	GradientTo   style.Color
	Height       int
	TestID       string
	Style        style.Style // laid over the sparkline's own style (a Height here wins over Height above)
}

// Sparkline renders a crisp gradient-colored Unicode block sparkline.
func Sparkline(props SparklineProps) matrix.Node {
	return matrix.FC(sparklineComponent, props)
}

func sparklineComponent(c *matrix.Ctx, p SparklineProps) matrix.Node {
	th := matrix.UseTheme(c)
	from := p.GradientFrom
	to := p.GradientTo
	if !from.IsSet() {
		from = th.GradientStart
	}
	if !to.IsSet() {
		to = th.GradientEnd
	}
	h := p.Height
	if h <= 0 {
		h = 1
	}
	return matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		if r.Empty() || len(p.Data) == 0 {
			return
		}
		data := p.Data
		if len(data) > r.W {
			data = data[len(data)-r.W:]
		}
		// Scale over finite samples only: NaN/±Inf are gaps, never part of the range.
		minV, maxV, ok := finiteRange(data)
		if !ok {
			return
		}
		offsetX := r.W - len(data)
		for i, v := range data {
			if !isFinite(v) {
				continue
			}
			norm := normalize(v, minV, maxV)
			t := 0.0
			if len(data) > 1 {
				t = float64(i) / float64(len(data)-1)
			}
			fg := from.Lerp(to, t)
			levels := norm * float64(r.H*8)
			if v > 0 && levels < 1 {
				levels = 1
			}
			for row := 0; row < r.H; row++ {
				y := r.Y + r.H - 1 - row
				cellLevel := levels - float64(row*8)
				if cellLevel <= 0 {
					continue
				}
				idx := int(math.Ceil(cellLevel)) - 1
				if idx < 0 {
					idx = 0
				}
				if idx > 7 {
					idx = 7
				}
				buf.SetCell(r.X+offsetX+i, y, term.Cell{Rune: sparkBlocks[idx], Width: 1, FG: fg})
			}
		}
	}, matrix.HostProps{
		TestID: p.TestID,
		Style:  style.Style{Height: style.Cells(h), FlexGrow: 1}.Merge(p.Style),
	})
}

// BrailleSeries defines one plotted line series in a high-res BrailleChart.
type BrailleSeries struct {
	Label string
	Data  []float64
	Color style.Color
}

// BrailleChartProps configures a high-resolution 2x4 subpixel Unicode Braille line chart.
type BrailleChartProps struct {
	Title  string
	Series []BrailleSeries
	MinY   *float64
	MaxY   *float64
	Unit   string
	Style  style.Style
	TestID string
}

// Unicode Braille dot bit layout per 2x4 cell:
// (0,0)=0x01  (1,0)=0x08
// (0,1)=0x02  (1,1)=0x10
// (0,2)=0x04  (1,2)=0x20
// (0,3)=0x40  (1,3)=0x80
var brailleBit = [4][2]rune{
	{0x01, 0x08},
	{0x02, 0x10},
	{0x04, 0x20},
	{0x40, 0x80},
}

// BrailleChart renders multi-series real-time telemetry with 2x4 subpixel Braille resolution!
func BrailleChart(props BrailleChartProps) matrix.Node {
	return matrix.FC(brailleChartComponent, props)
}

func brailleChartComponent(c *matrix.Ctx, p BrailleChartProps) matrix.Node {
	th := matrix.UseTheme(c)
	palette := []style.Color{th.Accent, th.Secondary, th.Success, th.Warning, th.Danger}

	var legend []matrix.Node
	if p.Title != "" {
		legend = append(legend, matrix.Text(p.Title, style.Style{FG: th.TextPrimary, Attrs: style.AttrBold}))
	}
	for i, s := range p.Series {
		col := s.Color
		if !col.IsSet() {
			col = palette[i%len(palette)]
		}
		latest := ""
		if len(s.Data) > 0 {
			latest = fmt.Sprintf(" %5.1f%s", s.Data[len(s.Data)-1], p.Unit)
		}
		legend = append(legend, matrix.Text("● "+s.Label+latest, style.Style{FG: col, Attrs: style.AttrBold}))
	}

	canvas := matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		if r.W < 4 || r.H < 2 || len(p.Series) == 0 {
			return
		}
		// Auto-scale over finite samples only; NaN/±Inf samples are plotted as gaps and
		// non-finite explicit bounds are ignored.
		minV, maxV, found := 0.0, 0.0, false
		for _, s := range p.Series {
			if lo, hi, ok := finiteRange(s.Data); ok {
				if !found || lo < minV {
					minV = lo
				}
				if !found || hi > maxV {
					maxV = hi
				}
				found = true
			}
		}
		if !found {
			minV, maxV = 0, 100
		}
		if p.MinY != nil && isFinite(*p.MinY) {
			minV = *p.MinY
		}
		if p.MaxY != nil && isFinite(*p.MaxY) {
			maxV = *p.MaxY
		}
		if maxV <= minV {
			maxV = minV + 1
		}

		labelW := 6
		plotX := r.X + labelW
		plotW := r.W - labelW
		if plotW < 2 {
			return
		}
		buf.DrawText(r.X, r.Y, labelW-1, fmt.Sprintf("%5.0f", maxV), th.TextMuted, style.NoColor, style.NoColor, style.AttrDim, "")
		buf.DrawText(r.X, r.Y+r.H-1, labelW-1, fmt.Sprintf("%5.0f", minV), th.TextMuted, style.NoColor, style.NoColor, style.AttrDim, "")
		for y := r.Y; y < r.Y+r.H; y++ {
			buf.SetCell(plotX-1, y, term.Cell{Rune: '│', Width: 1, FG: th.BorderSubtle})
		}

		pixW := plotW * 2
		pixH := r.H * 4
		masks := make([]rune, plotW*r.H)
		colors := make([]style.Color, plotW*r.H)

		setPixel := func(px, py int, col style.Color) {
			if px < 0 || px >= pixW || py < 0 || py >= pixH {
				return
			}
			cx := px / 2
			cy := py / 4
			idx := cy*plotW + cx
			masks[idx] |= brailleBit[py%4][px%2]
			colors[idx] = col
		}

		drawLine := func(x0, y0, x1, y1 int, col style.Color) {
			dx := absInt(x1 - x0)
			dy := -absInt(y1 - y0)
			sx := -1
			if x0 < x1 {
				sx = 1
			}
			sy := -1
			if y0 < y1 {
				sy = 1
			}
			err := dx + dy
			for {
				setPixel(x0, y0, col)
				if x0 == x1 && y0 == y1 {
					break
				}
				e2 := 2 * err
				if e2 >= dy {
					err += dy
					x0 += sx
				}
				if e2 <= dx {
					err += dx
					y0 += sy
				}
			}
		}

		for si, s := range p.Series {
			n := len(s.Data)
			if n == 0 {
				continue
			}
			col := s.Color
			if !col.IsSet() {
				col = palette[si%len(palette)]
			}
			prevX, prevY := -1, -1
			for i, v := range s.Data {
				if !isFinite(v) {
					prevX = -1 // gap: the line resumes at the next finite sample
					continue
				}
				px := 0
				if n > 1 {
					px = int(math.Round(float64(i) * float64(pixW-1) / float64(n-1)))
				}
				norm := max(0, min(1, normalize(v, minV, maxV)))
				py := int(math.Round((1.0 - norm) * float64(pixH-1)))
				if prevX >= 0 {
					drawLine(prevX, prevY, px, py, col)
				} else {
					setPixel(px, py, col)
				}
				prevX, prevY = px, py
			}
		}

		for cy := 0; cy < r.H; cy++ {
			for cx := 0; cx < plotW; cx++ {
				m := masks[cy*plotW+cx]
				if m != 0 {
					buf.SetCell(plotX+cx, r.Y+cy, term.Cell{
						Rune:  0x2800 | m,
						Width: 1,
						FG:    colors[cy*plotW+cx],
					})
				}
			}
		}
	}, matrix.HostProps{Style: style.Style{FlexGrow: 1}})

	st := p.Style
	st.FlexDirection = style.Column
	st.Gap = 0
	return matrix.Box(
		matrix.HostProps{Style: st, TestID: p.TestID},
		matrix.Row(matrix.HostProps{Style: style.Style{Height: style.Cells(1), Gap: 2, NoShrink: true}}, legend...),
		canvas,
	)
}

// BarItem defines one entry in a horizontal BarChart.
type BarItem struct {
	Label string
	Value float64
	Color style.Color
}

// BarChart renders a crisp horizontal labeled bar chart with sub-cell precision.
func BarChart(items []BarItem) matrix.Node {
	return matrix.FC(barChartComponent, items)
}

func barChartComponent(c *matrix.Ctx, list []BarItem) matrix.Node {
	th := matrix.UseTheme(c)
	maxV := 1.0
	maxLbl := 4
	for _, it := range list {
		if isFinite(it.Value) && it.Value > maxV {
			maxV = it.Value
		}
		if w := term.StringWidth(it.Label); w > maxLbl {
			maxLbl = w
		}
	}
	rows := make([]matrix.Node, 0, len(list))
	for i, it := range list {
		col := it.Color
		if !col.IsSet() {
			col = th.Accent
		}
		rows = append(rows, matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), Gap: 1, NoShrink: true}},
			matrix.Text(it.Label, style.Style{Width: style.Cells(maxLbl), FG: th.TextSecondary, NoShrink: true}),
			matrix.Box(
				matrix.HostProps{Style: style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Height: style.Cells(1)}},
				ProgressBar(ProgressBarProps{
					Value: it.Value / maxV,
					Color: col,
				}),
			),
			matrix.Text(fmt.Sprintf("%5.1f", it.Value), style.Style{FG: th.TextPrimary, Width: style.Cells(5), TextAlign: style.TextRight, NoShrink: true}),
		).WithKey(fmt.Sprintf("bar-%d", i)))
	}
	return matrix.Col(matrix.HostProps{Style: style.Style{Gap: 0}}, rows...)
}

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

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// finiteRange returns the min and max over the finite values of data (ok=false if none).
func finiteRange(data []float64) (lo, hi float64, ok bool) {
	for _, v := range data {
		if !isFinite(v) {
			continue
		}
		if !ok {
			lo, hi, ok = v, v, true
			continue
		}
		lo = min(lo, v)
		hi = max(hi, v)
	}
	return lo, hi, ok
}

// normalize maps v from [lo, hi] to [0, 1] (0 for an empty span), without overflowing to
// Inf/NaN when hi-lo exceeds the float64 range.
func normalize(v, lo, hi float64) float64 {
	span := hi - lo
	if span == 0 {
		return 0
	}
	if math.IsInf(span, 0) {
		return (v/2 - lo/2) / (hi/2 - lo/2)
	}
	return (v - lo) / span
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
