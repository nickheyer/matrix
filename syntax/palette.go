package syntax

import (
	"container/heap"
	"slices"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui/editor"
)

// TokenStyle defines the foreground color, background color, and text attributes
// assigned to a semantic syntax highlight role.
type TokenStyle struct {
	// FG is the foreground terminal color applied to matching token spans.
	FG style.Color
	// BG is the background terminal color applied to matching token spans.
	BG style.Color
	// Attrs holds text decoration flags such as bold, italic, or underline.
	Attrs style.TextAttr
}

// IsZero reports whether the TokenStyle leaves foreground, background, and attributes unset.
func (ts TokenStyle) IsZero() bool {
	return !ts.FG.IsSet() && !ts.BG.IsSet() && ts.Attrs == style.AttrNone
}

// Span builds an [editor.TokenSpan] for the byte range [start, end) with this style.
func (ts TokenStyle) Span(start, end int) editor.TokenSpan {
	return editor.TokenSpan{
		Start: start,
		End:   end,
		FG:    ts.FG,
		BG:    ts.BG,
		Attrs: ts.Attrs,
	}
}

// Palette maps semantic syntax highlight roles to terminal colors and attributes.
type Palette struct {
	// Name identifies the palette or source theme name.
	Name string
	// Background specifies the default canvas background color associated with the palette.
	Background style.Color
	// Default defines the fallback style for uncategorized text tokens.
	Default TokenStyle

	// Keyword styles language keywords and control-flow directives.
	Keyword TokenStyle
	// Function styles function and method names in declarations and calls.
	Function TokenStyle
	// Type styles type names, structs, interfaces, and namespaces.
	Type TokenStyle
	// String styles string, character, and heredoc literals.
	String TokenStyle
	// Number styles integer, floating-point, and imaginary numeric literals.
	Number TokenStyle
	// Comment styles line, block, and documentation comments.
	Comment TokenStyle
	// Operator styles arithmetic, logical, and assignment operators.
	Operator TokenStyle
	// Property styles struct fields, object keys, and table properties.
	Property TokenStyle
	// Constant styles constant identifiers, booleans, nil, and string escapes.
	Constant TokenStyle
	// Builtin styles language-defined builtin functions, types, and regexes.
	Builtin TokenStyle
	// Variable styles local, global, and parameter variable identifiers.
	Variable TokenStyle
	// Punctuation styles delimiters such as braces, brackets, commas, and colons.
	Punctuation TokenStyle
	// Tag styles markup and template element tag names.
	Tag TokenStyle
	// Attribute styles decorators, annotations, labels, and markup attributes.
	Attribute TokenStyle
	// Error styles syntax error nodes and diagnostic spans.
	Error TokenStyle
	// Heading styles Markdown and markup section headings.
	Heading TokenStyle
	// Link styles hyperlinks and URI spans.
	Link TokenStyle
}

// PaletteFromTheme constructs a semantic [Palette] derived from Matrix theme th.
// If th is nil, [style.TokyoNight] is used.
func PaletteFromTheme(th *style.Theme) Palette {
	if th == nil {
		th = &style.TokyoNight
	}
	return Palette{
		Name:        th.Name,
		Background:  th.Surface,
		Default:     TokenStyle{FG: th.TextPrimary},
		Keyword:     TokenStyle{FG: th.Secondary, Attrs: style.AttrBold},
		Function:    TokenStyle{FG: th.Accent},
		Type:        TokenStyle{FG: th.Info},
		String:      TokenStyle{FG: th.Success},
		Number:      TokenStyle{FG: th.Warning},
		Comment:     TokenStyle{FG: th.TextMuted, Attrs: style.AttrItalic},
		Operator:    TokenStyle{FG: th.AccentHover},
		Property:    TokenStyle{FG: th.Accent},
		Constant:    TokenStyle{FG: th.Warning, Attrs: style.AttrBold},
		Builtin:     TokenStyle{FG: th.Info},
		Variable:    TokenStyle{FG: th.TextPrimary},
		Punctuation: TokenStyle{FG: th.TextSecondary},
		Tag:         TokenStyle{FG: th.Danger},
		Attribute:   TokenStyle{FG: th.Warning, Attrs: style.AttrItalic},
		Error:       TokenStyle{FG: th.Danger, Attrs: style.AttrCurlyUnderline},
		Heading:     TokenStyle{FG: th.Accent, Attrs: style.AttrBold},
		Link:        TokenStyle{FG: th.Info, Attrs: style.AttrUnderline},
	}
}

// PaletteFromChromaStyle converts a built-in Chroma style by name (for example,
// "tokyonight-night", "monokai", "github", or "dracula") into a [Palette].
// It returns false when no matching registered Chroma style exists.
func PaletteFromChromaStyle(name string) (Palette, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		return Palette{}, false
	}
	st, ok := styles.Registry[key]
	if !ok || st == nil {
		return Palette{}, false
	}

	bgEntry := st.Get(chroma.Background)
	bgColour := bgEntry.Background
	var bgColor style.Color
	if bgColour.IsSet() {
		bgColor = chromaColourToMatrix(bgColour)
	}

	pick := func(types ...chroma.TokenType) TokenStyle {
		for _, tt := range types {
			ts := chromaEntryToTokenStyle(st.Get(tt), bgColour)
			if !ts.IsZero() {
				return ts
			}
		}
		return TokenStyle{}
	}

	def := pick(chroma.Text, chroma.Background)
	if def.IsZero() && bgEntry.Colour.IsSet() {
		def = TokenStyle{FG: chromaColourToMatrix(bgEntry.Colour)}
	}

	p := Palette{
		Name:        st.Name,
		Background:  bgColor,
		Default:     def,
		Keyword:     pick(chroma.Keyword),
		Function:    pick(chroma.NameFunction, chroma.NameFunctionMagic),
		Type:        pick(chroma.KeywordType, chroma.NameClass),
		String:      pick(chroma.LiteralString, chroma.LiteralStringDouble),
		Number:      pick(chroma.LiteralNumber, chroma.LiteralNumberInteger),
		Comment:     pick(chroma.Comment, chroma.CommentSingle),
		Operator:    pick(chroma.Operator, chroma.OperatorWord),
		Property:    pick(chroma.NameProperty, chroma.NameAttribute, chroma.NameOther),
		Constant:    pick(chroma.NameConstant, chroma.KeywordConstant),
		Builtin:     pick(chroma.NameBuiltin, chroma.NameBuiltinPseudo),
		Variable:    pick(chroma.NameVariable, chroma.Name),
		Punctuation: pick(chroma.Punctuation, chroma.TextPunctuation, chroma.Text),
		Tag:         pick(chroma.NameTag, chroma.KeywordNamespace),
		Attribute:   pick(chroma.NameAttribute, chroma.NameDecorator),
		Error:       pick(chroma.Error, chroma.GenericError),
		Heading:     pick(chroma.GenericHeading, chroma.GenericSubheading),
		Link:        pick(chroma.GenericUnderline, chroma.NameLabel, chroma.LiteralStringOther),
	}

	// Fill any unstyled roles from Default so callers always get valid colors.
	if p.Punctuation.IsZero() {
		p.Punctuation = p.Default
	}
	if p.Variable.IsZero() {
		p.Variable = p.Default
	}
	if p.Link.IsZero() {
		p.Link = TokenStyle{FG: p.Function.FG, Attrs: style.AttrUnderline}
	}
	return p, true
}

// StyleForCapture resolves a semantic role or Tree-sitter capture name (such as
// "function.method", "keyword.return", or "type.builtin") to a [TokenStyle].
// Capture names beginning with '_' are treated as internal predicate-only captures
// and return (TokenStyle{}, false).
func (p Palette) StyleForCapture(capture string) (TokenStyle, bool) {
	name := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(capture)), "@")
	if name == "" || strings.HasPrefix(name, "_") {
		return TokenStyle{}, false
	}

	for cur := name; cur != ""; {
		if ts, ok := p.exactCapture(cur); ok {
			return ts, true
		}
		idx := strings.LastIndexByte(cur, '.')
		if idx < 0 {
			break
		}
		cur = cur[:idx]
	}
	return TokenStyle{}, false
}

func (p Palette) exactCapture(name string) (TokenStyle, bool) {
	switch name {
	case "keyword":
		return p.Keyword, true
	case "keyword.operator":
		return p.Operator, true
	case "keyword.type":
		return p.Type, true
	case "function", "method", "function.call", "function.method":
		return p.Function, true
	case "function.builtin", "type.builtin", "variable.builtin", "builtin":
		return p.Builtin, true
	case "type", "constructor", "namespace", "module":
		return p.Type, true
	case "string", "character", "char":
		return p.String, true
	case "string.escape", "string.special", "string.special.symbol", "boolean":
		return p.Constant, true
	case "string.regex", "string.regexp":
		return p.Builtin, true
	case "number", "float", "integer":
		return p.Number, true
	case "comment":
		return p.Comment, true
	case "operator":
		return p.Operator, true
	case "property", "field":
		return p.Property, true
	case "constant", "constant.builtin":
		return p.Constant, true
	case "variable", "parameter", "variable.parameter":
		return p.Variable, true
	case "punctuation":
		return p.Punctuation, true
	case "tag":
		return p.Tag, true
	case "attribute", "annotation", "decorator", "label":
		return p.Attribute, true
	case "error", "text.danger", "markup.deleted":
		return p.Error, true
	case "heading", "title", "text.title", "markup.heading":
		return p.Heading, true
	case "link", "uri", "url", "text.uri", "markup.link":
		return p.Link, true
	case "text", "none", "default":
		return p.Default, true
	default:
		return TokenStyle{}, false
	}
}

func chromaColourToMatrix(c chroma.Colour) style.Color {
	if !c.IsSet() {
		return style.NoColor
	}
	return style.RGB(c.Red(), c.Green(), c.Blue())
}

func chromaEntryToTokenStyle(entry chroma.StyleEntry, baseBG chroma.Colour) TokenStyle {
	var ts TokenStyle
	if entry.Colour.IsSet() {
		ts.FG = chromaColourToMatrix(entry.Colour)
	}
	// Preserve token-specific backgrounds while keeping global editor canvas transparent.
	if entry.Background.IsSet() && entry.Background != baseBG {
		ts.BG = chromaColourToMatrix(entry.Background)
	}
	if entry.Bold == chroma.Yes {
		ts.Attrs |= style.AttrBold
	}
	if entry.Italic == chroma.Yes {
		ts.Attrs |= style.AttrItalic
	}
	if entry.Underline == chroma.Yes {
		ts.Attrs |= style.AttrUnderline
	}
	return ts
}

// NormalizeSpans clamps spans to [0, lineLen], drops empty/inverted spans, resolves
// overlaps by giving priority to narrower spans (breaking equal-width ties in favor of
// spans appearing later in the input slice), splits outer spans around inner spans,
// and coalesces adjacent spans with identical styling.
//
// The returned slice strictly satisfies [editor.Highlighter]'s sorted, non-overlapping
// contract within [0, lineLen].
func NormalizeSpans(lineLen int, spans []editor.TokenSpan) []editor.TokenSpan {
	if lineLen <= 0 || len(spans) == 0 {
		return nil
	}

	type indexedSpan struct {
		span  editor.TokenSpan
		width int
		idx   int
	}

	cleaned := make([]indexedSpan, 0, len(spans))
	alreadySorted := true
	prevEnd := 0

	for i, sp := range spans {
		s := max(0, sp.Start)
		e := min(lineLen, sp.End)
		if s >= e {
			continue
		}
		sp.Start = s
		sp.End = e
		if s < prevEnd {
			alreadySorted = false
		}
		prevEnd = e
		cleaned = append(cleaned, indexedSpan{
			span:  sp,
			width: e - s,
			idx:   i,
		})
	}
	if len(cleaned) == 0 {
		return nil
	}

	if alreadySorted {
		out := make([]editor.TokenSpan, 0, len(cleaned))
		for _, item := range cleaned {
			out = appendCoalescedSpan(out, item.span)
		}
		return out
	}

	// Collect all unique boundary points for an O(M log M) sweep-line.
	pts := make([]int, 0, len(cleaned)*2)
	for _, item := range cleaned {
		pts = append(pts, item.span.Start, item.span.End)
	}
	slices.Sort(pts)
	pts = slices.Compact(pts)

	// Sort spans by Start ascending so we can activate them monotonically.
	slices.SortStableFunc(cleaned, func(a, b indexedSpan) int {
		if a.span.Start != b.span.Start {
			return a.span.Start - b.span.Start
		}
		if a.width != b.width {
			return a.width - b.width
		}
		return a.idx - b.idx
	})

	active := make(spanHeap, 0, 8)
	out := make([]editor.TokenSpan, 0, len(cleaned))
	nextSpan := 0

	for k := 0; k < len(pts)-1; k++ {
		x0, x1 := pts[k], pts[k+1]
		for nextSpan < len(cleaned) && cleaned[nextSpan].span.Start <= x0 {
			if cleaned[nextSpan].span.End > x0 {
				heap.Push(&active, activeSpanItem{
					span:  cleaned[nextSpan].span,
					width: cleaned[nextSpan].width,
					idx:   cleaned[nextSpan].idx,
				})
			}
			nextSpan++
		}
		for len(active) > 0 && active[0].span.End <= x0 {
			heap.Pop(&active)
		}
		if len(active) == 0 {
			continue
		}
		win := active[0].span
		out = appendCoalescedSpan(out, editor.TokenSpan{
			Start: x0,
			End:   x1,
			FG:    win.FG,
			BG:    win.BG,
			Attrs: win.Attrs,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func appendCoalescedSpan(out []editor.TokenSpan, sp editor.TokenSpan) []editor.TokenSpan {
	if n := len(out); n > 0 {
		last := &out[n-1]
		if last.End == sp.Start && last.FG == sp.FG && last.BG == sp.BG && last.Attrs == sp.Attrs {
			last.End = sp.End
			return out
		}
	}
	return append(out, sp)
}

type activeSpanItem struct {
	span  editor.TokenSpan
	width int
	idx   int
}

// spanHeap orders spans with narrower width first, breaking ties by larger original index.
type spanHeap []activeSpanItem

// Len returns the number of active items in the heap.
func (h spanHeap) Len() int { return len(h) }

// Less orders narrower spans ahead of wider spans, breaking ties by larger original index.
func (h spanHeap) Less(i, j int) bool {
	if h[i].width != h[j].width {
		return h[i].width < h[j].width
	}
	return h[i].idx > h[j].idx
}

// Swap exchanges elements i and j in the heap.
func (h spanHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }

// Push appends x onto the heap.
func (h *spanHeap) Push(x any) { *h = append(*h, x.(activeSpanItem)) }

// Pop removes and returns the minimum element from the heap.
func (h *spanHeap) Pop() any { old := *h; n := len(old); item := old[n-1]; *h = old[:n-1]; return item }
