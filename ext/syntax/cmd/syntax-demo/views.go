package main

import (
	"fmt"
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/syntax"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui/editor"
)

type pillProps struct {
	label   string
	on      bool
	tone    style.Color
	testID  string
	onClick func(ev *matrix.SyntheticMouseEvent)
}

func pill(p pillProps) matrix.Node { return matrix.FC(pillView, p) }

func pillView(c *matrix.Ctx, p pillProps) matrix.Node {
	th := matrix.UseTheme(c)
	hover, setHover := matrix.UseState(c, false)
	fg, bg, attrs := th.TextSecondary, style.NoColor, style.AttrNone
	switch {
	case p.on:
		fg, bg, attrs = th.SelectionFG, th.SelectionBG, style.AttrBold
		if p.tone.IsSet() {
			fg, bg = th.TextInverse, p.tone
		}
	case hover:
		fg, bg = th.TextPrimary, th.SurfaceHover
	}
	return matrix.Box(
		matrix.HostProps{
			TestID: p.testID,
			Style:  style.Style{BG: bg, Padding: style.PadXY(1, 0), Height: style.Cells(1), NoShrink: true},
			Handlers: matrix.EventHandlers{
				OnMouseEnter: func(*matrix.SyntheticMouseEvent) { setHover(true) },
				OnMouseLeave: func(*matrix.SyntheticMouseEvent) { setHover(false) },
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					if p.onClick != nil {
						p.onClick(ev)
					}
				},
			},
		},
		matrix.Text(p.label, style.Style{FG: fg, Attrs: attrs, TextWrap: style.WrapNone, NoShrink: true}),
	)
}

func label(th *style.Theme, s string) matrix.Node {
	return matrix.Text(s, style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true})
}

func bar(bg style.Color, children ...matrix.Node) *matrix.Element {
	return matrix.Row(
		matrix.HostProps{Style: style.Style{
			BG:             bg,
			Height:         style.Cells(1),
			Padding:        style.PadXY(1, 0),
			Gap:            2,
			AlignItems:     style.AlignCenter,
			JustifyContent: style.JustifySpaceBetween,
			Overflow:       style.OverflowHidden,
			NoShrink:       true,
		}},
		children...,
	)
}

func group(gap int, children ...matrix.Node) matrix.Node {
	return matrix.Row(matrix.HostProps{Style: style.Style{Gap: gap, AlignItems: style.AlignCenter, Overflow: style.OverflowHidden}}, children...)
}

// chroma styles bring their own canvas
func codeTheme(th *style.Theme, pal syntax.Palette, useChroma bool) *style.Theme {
	bg := pal.Background
	if !useChroma || !bg.IsSet() {
		return th
	}
	base := th
	if light := bg.Luminance() > 0.5; light == th.IsDark {
		base = &style.TokyoNight
		if light {
			base = &style.GitHubLight
		}
	}
	t := *base
	t.Canvas, t.Surface = bg, bg
	if fg := pal.Default.FG; fg.IsSet() {
		t.TextPrimary = fg
	}
	t.SurfaceElevated = bg.Lerp(t.TextPrimary, 0.08)
	t.SurfaceHover = bg.Lerp(t.TextPrimary, 0.14)
	return &t
}

type treeRow struct {
	depth  int
	field  string
	kind   string
	named  bool
	sb, eb int
	sp, ep syntax.Point
}

func flattenTree(h *syntax.TreeSitterHighlighter, anon bool) []treeRow {
	if h == nil {
		return nil
	}
	t := h.Tree()
	if t == nil {
		return nil
	}
	var rows []treeRow
	var walk func(n syntax.SyntaxNode, field string, depth int)
	walk = func(n syntax.SyntaxNode, field string, depth int) {
		if n == nil {
			return
		}
		if anon || n.IsNamed() {
			rows = append(rows, treeRow{
				depth: depth, field: field, kind: n.Type(), named: n.IsNamed(),
				sb: int(n.StartByte()), eb: int(n.EndByte()),
				sp: n.StartPoint(), ep: n.EndPoint(),
			})
			depth++
		}
		for i := range n.ChildCount() {
			walk(n.Child(i), n.FieldNameForChild(i), depth)
		}
	}
	walk(t.RootNode(), "", 0)
	return rows
}

// deepest node under the caret
func nodeAt(rows []treeRow, off int) int {
	best := -1
	for i, r := range rows {
		if r.sb <= off && off < r.eb {
			best = i
		}
	}
	if best < 0 && len(rows) > 0 {
		best = 0
	}
	return best
}

// walk back up for the ancestor chain
func nodePath(rows []treeRow, i int) string {
	if i < 0 || i >= len(rows) {
		return ""
	}
	parts := []string{rows[i].kind}
	d := rows[i].depth
	for j := i - 1; j >= 0 && d > 0; j-- {
		if rows[j].depth < d {
			parts = append(parts, rows[j].kind)
			d = rows[j].depth
		}
	}
	return strings.Join(parts, " ‹ ")
}

func pointSpan(a, b syntax.Point) string {
	return fmt.Sprintf("%d:%d-%d:%d", a.Row, a.Column, b.Row, b.Column)
}

func treeRowView(th *style.Theme, r treeRow, sel bool, indent int) matrix.Node {
	bg, kindFG, muted := style.NoColor, th.TextPrimary, th.TextMuted
	kind := r.kind
	switch {
	case kind == "ERROR" || kind == "MISSING":
		kindFG = th.Danger
	case !r.named:
		kind, kindFG = fmt.Sprintf("%q", kind), th.TextSecondary
	}
	attrs := style.AttrNone
	if sel {
		bg, kindFG, muted, attrs = th.SelectionBG, th.SelectionFG, th.SelectionFG, style.AttrBold
	}
	field := ""
	if r.field != "" {
		field = r.field + ": "
	}
	return matrix.Row(
		matrix.HostProps{Style: style.Style{BG: bg, Height: style.Cells(1), Padding: style.PadXY(1, 0), Gap: 1, JustifyContent: style.JustifySpaceBetween, NoShrink: true}},
		matrix.Row(
			matrix.HostProps{Style: style.Style{Overflow: style.OverflowHidden}},
			matrix.Text(strings.Repeat(" ", r.depth*indent)+field, style.Style{FG: muted, TextWrap: style.WrapNone, NoShrink: true}),
			matrix.Text(kind, style.Style{FG: kindFG, Attrs: attrs, TextWrap: style.WrapTruncate}),
		),
		matrix.Text(pointSpan(r.sp, r.ep), style.Style{FG: muted, TextWrap: style.WrapNone, NoShrink: true}),
	)
}

type capRow struct {
	name   string
	kind   string
	sb, eb int
	sp     syntax.Point
	text   string
}

type capsResult struct {
	rows  []capRow
	names int
	err   string
}

func runQuery(h *syntax.TreeSitterHighlighter, doc *editor.Document, scm string) capsResult {
	if h == nil {
		return capsResult{}
	}
	q := h.Query()
	if strings.TrimSpace(scm) != "" {
		custom, err := syntax.ParseQuery(scm)
		if err != nil {
			return capsResult{err: err.Error()}
		}
		q = custom
	}
	t := h.Tree()
	if t == nil || t.RootNode() == nil {
		return capsResult{}
	}
	src := doc.Text()
	caps := q.Captures(t.RootNode(), []byte(src))
	out := capsResult{rows: make([]capRow, 0, len(caps))}
	seen := map[string]bool{}
	for _, cp := range caps {
		sb, eb := int(cp.Node.StartByte()), int(cp.Node.EndByte())
		text := src[min(sb, len(src)):min(eb, len(src))]
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[:i] + " …"
		}
		text = strings.NewReplacer("\t", " ", "\r", "").Replace(text)
		out.rows = append(out.rows, capRow{name: cp.Name, kind: cp.Node.Type(), sb: sb, eb: eb, sp: cp.Node.StartPoint(), text: text})
		if !seen[cp.Name] {
			seen[cp.Name] = true
			out.names++
		}
	}
	return out
}

// innermost capture under the caret, else the next one
func capAt(rows []capRow, off int) int {
	best, next := -1, -1
	for i, r := range rows {
		if r.sb > off {
			next = i
			break
		}
		if off < r.eb {
			best = i
		}
	}
	switch {
	case best >= 0:
		return best
	case next >= 0:
		return next
	}
	return len(rows) - 1
}

func capRowView(th *style.Theme, pal syntax.Palette, r capRow, sel bool) matrix.Node {
	ts, _ := pal.StyleForCapture(r.name)
	capFG, capAttrs := ts.FG, ts.Attrs
	if !capFG.IsSet() {
		capFG = th.TextPrimary
	}
	bg, muted := style.NoColor, th.TextMuted
	if sel {
		bg, muted = th.SelectionBG, th.SelectionFG
	}
	return matrix.Row(
		matrix.HostProps{Style: style.Style{BG: bg, Height: style.Cells(1), Padding: style.PadXY(1, 0), Gap: 1, NoShrink: true}},
		matrix.Text(fmt.Sprintf("%-6s", fmt.Sprintf("%d:%d", r.sp.Row, r.sp.Column)), style.Style{FG: muted, TextWrap: style.WrapNone, NoShrink: true}),
		matrix.Text("@"+r.name, style.Style{FG: capFG, Attrs: capAttrs, TextWrap: style.WrapNone, NoShrink: true}),
		matrix.Text(r.text, style.Style{FG: muted, TextWrap: style.WrapTruncate}),
	)
}

func emptyState(th *style.Theme, title, detail string) matrix.Node {
	return matrix.Col(
		matrix.HostProps{TestID: "inspector-empty", Style: style.Style{
			FlexGrow:       1,
			Width:          style.Pct(100),
			BG:             th.Surface,
			Border:         th.BorderPreset,
			BorderColor:    th.Border,
			Padding:        style.PadXY(2, 1),
			Gap:            1,
			JustifyContent: style.JustifyCenter,
			AlignItems:     style.AlignCenter,
		}},
		matrix.Text(title, style.Style{FG: th.Warning, Attrs: style.AttrBold, TextAlign: style.TextCenter}),
		matrix.Text(detail, style.Style{FG: th.TextMuted, TextAlign: style.TextCenter}),
	)
}

// fences grouped by the engine they got
func fenceEngines(src string, mk func(string) editor.Highlighter, compact bool) string {
	names := []string{"Tree-sitter", "Chroma", "plain"}
	if compact {
		names[0] = "TS"
	}
	groups := make([][]string, len(names))
	seen := map[string]bool{}
	for _, line := range strings.Split(src, "\n") {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(t, "```") && !strings.HasPrefix(t, "~~~") {
			continue
		}
		lang := strings.TrimSpace(strings.TrimLeft(t, "`~"))
		if lang == "" || seen[lang] {
			continue
		}
		seen[lang] = true
		g := 2
		switch mk(lang).(type) {
		case *syntax.TreeSitterHighlighter:
			g = 0
		case *syntax.ChromaHighlighter:
			g = 1
		}
		groups[g] = append(groups[g], lang)
	}
	var parts []string
	for i, langs := range groups {
		if len(langs) > 0 {
			parts = append(parts, names[i]+" "+strings.Join(langs, " "))
		}
	}
	return strings.Join(parts, " · ")
}
