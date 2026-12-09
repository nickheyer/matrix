// Command syntax-demo tours matrix-syntax: engines, colors, and the Tree-sitter inspector.
package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/ext/syntax"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
	"github.com/nickheyer/matrix/ui/editor"
)

func main() {
	err := matrix.RunWith(appRoot,
		matrix.WithTitle("matrix-syntax"),
		matrix.WithAutoTheme(nil, nil),
		devtools.Option(),
	)
	if err != nil {
		fmt.Fprintln(os.Stderr, "syntax-demo:", err)
		os.Exit(1)
	}
}

const (
	tabTree     = "tree"
	tabCaptures = "captures"
	tabPreview  = "preview"
)

var tabs = []struct{ id, label string }{
	{tabTree, "Tree"},
	{tabCaptures, "Captures"},
	{tabPreview, "Preview"},
}

var engines = []struct {
	kind  syntax.EngineKind
	id    string
	label string
}{
	{syntax.EngineAuto, "auto", "Auto"},
	{syntax.EngineTreeSitter, "treesitter", "Tree-sitter"},
	{syntax.EngineChroma, "chroma", "Chroma"},
}

type built struct {
	hl  editor.DocumentHighlighter
	err error
}

type menuState struct {
	open bool
	x, y int
}

func colorOption(useChroma bool, th *style.Theme, name string) syntax.Option {
	if useChroma {
		return syntax.WithChromaStyle(name)
	}
	return syntax.WithTheme(th)
}

func appRoot(c *matrix.Ctx) matrix.Node {
	app := matrix.UseApp(c)
	th := matrix.UseTheme(c)
	win := matrix.UseWindowSize(c)
	svc := c.Services()
	themes := style.AllThemes()

	cur, setCur := matrix.UseState(c, 0)
	eng, setEng := matrix.UseState(c, 0)
	useChroma, setUseChroma := matrix.UseState(c, false)
	styleIdx, setStyleIdx := matrix.UseState(c, 0)
	tab, setTab := matrix.UseState(c, tabTree)
	anon, setAnon := matrix.UseState(c, false)
	query, setQuery := matrix.UseState(c, "")
	pick, setPick := matrix.UseState(c, -1)
	ratio, setRatio := matrix.UseState(c, 0.56)
	menu, setMenu := matrix.UseState(c, menuState{})
	help, setHelp := matrix.UseState(c, false)
	_, setTick := matrix.UseStateFunc(c, 0)

	// one live doc per sample, edits survive switching
	docs := matrix.UseRef[[]*editor.Document](c, nil)
	if docs.Current == nil {
		for _, s := range samples {
			docs.Current = append(docs.Current, editor.NewDocument(s.src))
		}
	}
	doc := docs.Current[cur]
	smp := samples[cur]
	engine := engines[eng].kind
	styleName := chromaStyles[styleIdx]
	compact := win.W < 110

	themeIdx := 0
	for i, t := range themes {
		if t == th || t.Name == th.Name {
			themeIdx = i
		}
	}

	b := matrix.UseMemo(c, func() built {
		hl, err := syntax.NewHighlighter(smp.file, syntax.WithEngine(engine), colorOption(useChroma, th, styleName))
		return built{hl, err}
	}, cur, engine, useChroma, th, styleName)
	var hl editor.Highlighter
	if b.hl != nil {
		hl = b.hl
	}
	editorTS, _ := b.hl.(*syntax.TreeSitterHighlighter)

	// inspector reuses the editor's parser, else parses on its own
	lang, _ := syntax.LookupLanguage(smp.file)
	insp := matrix.UseMemo(c, func() *syntax.TreeSitterHighlighter {
		if editorTS != nil {
			return editorTS
		}
		if lang == nil {
			return nil
		}
		ts, err := syntax.NewTreeSitterHighlighter(lang)
		if err != nil {
			return nil
		}
		return ts
	}, editorTS, lang)
	if insp != nil {
		insp.PrepareDocument(doc)
	}
	ver := doc.Version()
	rows := matrix.UseMemo(c, func() []treeRow { return flattenTree(insp, anon) }, insp, doc, ver, anon)
	caps := matrix.UseMemo(c, func() capsResult { return runQuery(insp, doc, query) }, insp, doc, ver, query)

	pal := matrix.UseMemo(c, func() syntax.Palette {
		if useChroma {
			p, _ := syntax.PaletteFromChromaStyle(styleName)
			return p
		}
		return syntax.PaletteFromTheme(th)
	}, useChroma, th, styleName)
	codeTh := matrix.UseMemo(c, func() *style.Theme { return codeTheme(th, pal, useChroma) }, th, useChroma, styleName)
	mdHL := matrix.UseMemo(c, func() func(string) editor.Highlighter {
		return syntax.MarkdownHighlighter(syntax.WithEngine(engine), colorOption(useChroma, th, styleName))
	}, engine, useChroma, th, styleName)
	mdSrc := matrix.UseMemo(c, func() string {
		if smp.fence == "markdown" {
			return doc.Text()
		}
		return "## " + smp.file + "\n\n````" + smp.fence + "\n" + strings.TrimRight(doc.Text(), "\n") + "\n````\n"
	}, cur, doc, ver)

	off := doc.PrimaryCursor().Active
	ln, col := doc.PrimaryLineCol()
	treeSel, capSel := nodeAt(rows, off), capAt(caps.rows, off)
	if pick >= 0 && tab == tabTree && pick < len(rows) {
		treeSel = pick
	}
	if pick >= 0 && tab == tabCaptures && pick < len(caps.rows) {
		capSel = pick
	}

	// inspector keeps focus across remounts
	refocus := matrix.UseRef(c, false)
	holdFocus := func() {
		if svc != nil {
			id := svc.ActiveFocusID()
			refocus.Current = id == "inspector" || id == "preview" || id == "query"
		}
	}

	// actions
	pickSample := func(i int) {
		holdFocus()
		setCur(i)
		setPick(-1)
		setQuery("")
		if samples[i].fence == "markdown" {
			setTab(tabPreview)
		} else if smp.fence == "markdown" && tab == tabPreview {
			setTab(tabTree)
		}
	}
	pickTab := func(id string) {
		holdFocus()
		setTab(id)
		setPick(-1)
	}
	pickTheme := func(i int) {
		setUseChroma(false)
		app.SetTheme(themes[i])
	}
	pickStyle := func(i int) {
		setUseChroma(true)
		setStyleIdx(i)
	}
	nextTheme := func() {
		if useChroma {
			pickTheme(themeIdx)
			return
		}
		pickTheme((themeIdx + 1) % len(themes))
	}
	nextStyle := func() {
		if !useChroma {
			pickStyle(styleIdx)
			return
		}
		pickStyle((styleIdx + 1) % len(chromaStyles))
	}
	nextTab := func() {
		for i, t := range tabs {
			if t.id == tab {
				pickTab(tabs[(i+1)%len(tabs)].id)
				return
			}
		}
	}
	inspFocus := ""
	switch {
	case tab == tabPreview:
		inspFocus = "preview"
	case insp != nil:
		inspFocus = "inspector"
	}
	matrix.UseEffect(c, func() matrix.Cleanup {
		if refocus.Current && svc != nil && inspFocus != "" {
			svc.SetFocus(inspFocus)
		}
		refocus.Current = false
		return nil
	}, cur, tab)
	switchPane := func() {
		if svc == nil {
			return
		}
		if svc.ActiveFocusID() != "editor" || inspFocus == "" {
			svc.SetFocus("editor")
			return
		}
		svc.SetFocus(inspFocus)
	}

	bindings := []keymap.Binding{
		{ID: "sample", Keys: []string{"alt+n"}, Category: "Sample", Title: "Next sample", ShortLabel: "Sample", Priority: 100,
			Run: func() { pickSample((cur + 1) % len(samples)) }},
		{ID: "engine", Keys: []string{"alt+e"}, Category: "Highlight", Title: "Cycle engine", ShortLabel: "Engine", Priority: 90,
			Run: func() { setEng((eng + 1) % len(engines)) }},
		{ID: "colors", Keys: []string{"alt+c"}, Category: "Highlight", Title: "Theme / Chroma colors", ShortLabel: "Colors", Priority: 80,
			Run: func() { setUseChroma(!useChroma) }},
		{ID: "theme", Keys: []string{"alt+t"}, Category: "Highlight", Title: "Next Matrix theme", ShortLabel: "Theme", Priority: 70, Run: nextTheme},
		{ID: "style", Keys: []string{"alt+s"}, Category: "Highlight", Title: "Next Chroma style", ShortLabel: "Style", Priority: 60, Run: nextStyle},
		{ID: "inspect", Keys: []string{"alt+i"}, Category: "Inspector", Title: "Next inspector tab", ShortLabel: "Inspect", Priority: 50, Run: nextTab},
		{ID: "anon", Keys: []string{"alt+a"}, Category: "Inspector", Title: "Show anonymous nodes", HideFromHints: true,
			Run: func() { setAnon(!anon); setPick(-1) }},
		{ID: "pane", Keys: []string{"f6", "alt+o"}, Category: "Inspector", Title: "Editor / inspector focus", ShortLabel: "Pane", Priority: 40, Run: switchPane},
		{ID: "help", Keys: []string{"f1", "alt+h"}, Category: "App", Title: "All keys", ShortLabel: "Keys", Priority: 75,
			Run: func() { setHelp(!help) }},
		{ID: "quit", Keys: []string{"ctrl+q"}, Category: "App", Title: "Quit", ShortLabel: "Quit", Priority: 10, Run: app.Quit},
	}
	for i, s := range samples {
		bindings = append(bindings, keymap.Binding{
			ID: "sample-" + s.fence, Keys: []string{fmt.Sprintf("alt+%d", i+1)}, Category: "Sample",
			Title: s.name + " sample", HideFromHints: true, Run: func() { pickSample(i) },
		})
	}
	km := keymap.UseKeymap(c, keymap.MustNewStrict(bindings...))

	// header: samples
	samplePills := make([]matrix.Node, 0, len(samples))
	for i, s := range samples {
		samplePills = append(samplePills, pill(pillProps{
			label: s.name, on: i == cur, testID: "sample-" + s.name,
			onClick: func(*matrix.SyntheticMouseEvent) { pickSample(i) },
		}))
	}
	header := bar(th.SurfaceElevated,
		group(2,
			matrix.Text("matrix-syntax", style.Style{GradientFrom: th.GradientStart, GradientTo: th.GradientEnd, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
			group(0, samplePills...),
		),
		label(th, "alt+1…5"),
	)

	// toolbar: engine + colors
	var enginePills []matrix.Node
	for i, e := range engines {
		enginePills = append(enginePills, pill(pillProps{
			label: e.label, on: i == eng, testID: "engine-" + e.id,
			onClick: func(*matrix.SyntheticMouseEvent) { setEng(i) },
		}))
	}
	pickerLabel := themes[themeIdx].Name
	if useChroma {
		pickerLabel = styleName
	}
	toolbar := bar(th.Surface,
		group(1, label(th, "Engine"), group(0, enginePills...)),
		group(1,
			label(th, "Colors"),
			group(0,
				pill(pillProps{label: "Theme", on: !useChroma, testID: "colors-theme", onClick: func(*matrix.SyntheticMouseEvent) { setUseChroma(false) }}),
				pill(pillProps{label: "Chroma", on: useChroma, testID: "colors-chroma", onClick: func(*matrix.SyntheticMouseEvent) { setUseChroma(true) }}),
			),
			pill(pillProps{label: pickerLabel + " ▾", on: true, tone: th.Accent, testID: "picker",
				onClick: func(ev *matrix.SyntheticMouseEvent) { setMenu(menuState{open: true, x: ev.X, y: ev.Y}) }}),
		),
	)

	// editor pane
	status, tone := "", codeTh.Warning
	switch h := b.hl.(type) {
	case *syntax.TreeSitterHighlighter:
		status, tone = "Tree-sitter · "+h.Language().Name, codeTh.Success
	case *syntax.ChromaHighlighter:
		status, tone = "Chroma · "+h.LexerName(), codeTh.Info
	default:
		status = "plain text · no Tree-sitter parser"
		if compact {
			status = "no Tree-sitter parser"
		}
	}
	editorPane := matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Width: style.Pct(100), Height: style.Pct(100), Overflow: style.OverflowHidden}},
		bar(codeTh.SurfaceElevated,
			group(1,
				matrix.Text(smp.file, style.Style{FG: codeTh.TextPrimary, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
				matrix.TextProps(status, matrix.HostProps{TestID: "engine-status", Style: style.Style{FG: tone, TextWrap: style.WrapTruncate}}),
			),
			matrix.Text(fmt.Sprintf("Ln %d, Col %d", ln+1, col+1), style.Style{FG: codeTh.TextMuted, TextWrap: style.WrapNone, NoShrink: true}),
		),
		editor.CodeEditor(editor.Props{
			Document:    doc,
			LineNumbers: true,
			TabIndents:  true,
			Highlighter: hl,
			FocusID:     "editor",
			AutoFocus:   true,
			TestID:      "code-editor",
			OnChange:    func(string) { setTick(func(n int) int { return n + 1 }) },
			OnCursor: func(int, int) {
				setPick(-1)
				setTick(func(n int) int { return n + 1 })
			},
			Style: style.Style{FlexGrow: 1, Width: style.Pct(100)},
		}),
	)

	// inspector pane
	tabPills := make([]matrix.Node, 0, len(tabs))
	for _, t := range tabs {
		tabPills = append(tabPills, pill(pillProps{
			label: t.label, on: t.id == tab, testID: "tab-" + t.id,
			onClick: func(*matrix.SyntheticMouseEvent) { pickTab(t.id) },
		}))
	}
	indent := 2
	if compact {
		indent = 1
	}
	listStyle := style.Style{FlexGrow: 1, Width: style.Pct(100), BG: codeTh.Surface, Border: codeTh.BorderPreset}
	count := func(id string, n int, unit string) matrix.Node {
		txt := fmt.Sprintf("%d %s", n, unit)
		if compact {
			txt = fmt.Sprint(n)
		}
		return matrix.TextProps(txt, matrix.HostProps{TestID: id, Style: style.Style{FG: codeTh.TextMuted, TextWrap: style.WrapNone, NoShrink: true}})
	}
	var info, footer, extra, body matrix.Node
	switch {
	case tab == tabPreview:
		if !compact {
			info = label(codeTh, "ui.MarkdownWith")
		}
		footer = matrix.TextProps(fenceEngines(mdSrc, mdHL, compact), matrix.HostProps{TestID: "fence-engines", Style: style.Style{FG: codeTh.TextSecondary, TextWrap: style.WrapTruncate}})
		body = matrix.Keyed("preview-"+smp.name, ui.ScrollView(
			ui.ScrollViewProps{FocusID: "preview", TestID: "preview", Style: listStyle.Merge(style.Style{Padding: style.PadXY(1, 0)})},
			ui.MarkdownWith(ui.MarkdownProps{Source: mdSrc, Highlight: mdHL}),
		))
	case insp == nil:
		detail := "Built-in parsers: Go · JSON · TOML. Chroma highlights the rest."
		if b.err != nil {
			detail = b.err.Error()
		}
		body = emptyState(codeTh, "No Tree-sitter parser for "+smp.name, detail)
	case tab == tabTree:
		info = count("tree-count", len(rows), "nodes")
		extra = pill(pillProps{label: "anon", on: anon, testID: "anon", onClick: func(*matrix.SyntheticMouseEvent) { setAnon(!anon); setPick(-1) }})
		footer = matrix.TextProps(nodePath(rows, treeSel), matrix.HostProps{TestID: "tree-path", Style: style.Style{FG: codeTh.TextSecondary, TextWrap: style.WrapTruncate}})
		body = matrix.Keyed("tree-"+smp.name, ui.VirtualList(ui.VirtualListProps{
			ItemCount: len(rows),
			Selected:  treeSel,
			FocusID:   "inspector",
			TestID:    "tree",
			Style:     listStyle,
			OnSelect:  setPick,
			RenderRow: func(i int, sel bool) matrix.Node { return treeRowView(codeTh, rows[i], sel, indent) },
		}))
	default:
		info = count("caps-count", len(caps.rows), fmt.Sprintf("captures · %d names", caps.names))
		if capSel >= 0 && capSel < len(caps.rows) {
			r := caps.rows[capSel]
			footer = matrix.TextProps(fmt.Sprintf("@%s · %s · bytes %d-%d", r.name, r.kind, r.sb, r.eb),
				matrix.HostProps{TestID: "caps-detail", Style: style.Style{FG: codeTh.TextSecondary, TextWrap: style.WrapTruncate}})
		}
		hint := "empty runs the highlight query · try (comment) @c"
		if compact {
			hint = "try (comment) @c"
		}
		var errLine matrix.Node
		if caps.err != "" {
			errLine = matrix.TextProps(caps.err, matrix.HostProps{TestID: "query-error", Style: style.Style{FG: codeTh.Danger, Padding: style.PadXY(1, 0), TextWrap: style.WrapTruncate, NoShrink: true}})
		}
		body = matrix.Col(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Width: style.Pct(100), Overflow: style.OverflowHidden}},
			ui.TextInput(ui.TextInputProps{
				Value: query, Prefix: "query ", Placeholder: hint,
				FocusID: "query", TestID: "query", OnChange: func(s string) { setQuery(s); setPick(-1) },
				Style: style.Style{NoShrink: true},
			}),
			errLine,
			matrix.Keyed("caps-"+smp.name, ui.VirtualList(ui.VirtualListProps{
				ItemCount: len(caps.rows),
				Selected:  capSel,
				FocusID:   "inspector",
				TestID:    "captures",
				Style:     listStyle,
				OnSelect:  setPick,
				RenderRow: func(i int, sel bool) matrix.Node { return capRowView(codeTh, pal, caps.rows[i], sel) },
			})),
		)
	}
	inspectorPane := matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Width: style.Pct(100), Height: style.Pct(100), Overflow: style.OverflowHidden}},
		bar(codeTh.SurfaceElevated, group(0, tabPills...), info),
		body,
		bar(codeTh.SurfaceElevated, footer, extra),
	)

	// menu lists whichever color source is active
	var items []ui.MenuItem
	if useChroma {
		for i, n := range chromaStyles {
			items = append(items, ui.MenuItem{ID: n, Label: n, Icon: mark(i == styleIdx), OnSelect: func() { pickStyle(i) }})
		}
	} else {
		for i, t := range themes {
			items = append(items, ui.MenuItem{ID: t.Name, Label: t.Name, Icon: mark(i == themeIdx), OnSelect: func() { pickTheme(i) }})
		}
	}

	// only hints that fit
	var hints []ui.KeyHint
	room := win.W - 4
	for _, h := range km.Hints(0) {
		if room -= len(h.Key) + len(h.Label) + 5; room < 0 {
			break
		}
		hints = append(hints, h)
	}
	return matrix.Fragment(
		matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), BG: th.Canvas}},
			header,
			toolbar,
			matrix.Provider(matrix.ThemeContext, codeTh,
				ui.SplitPane(ui.SplitPaneProps{
					Direction:     style.Row,
					InitialRatio:  0.56,
					Ratio:         ratio,
					OnRatioChange: setRatio,
					MinRatio:      0.3,
					MaxRatio:      0.75,
					First:         editorPane,
					Second:        inspectorPane,
					Style:         style.Style{FlexGrow: 1, Width: style.Pct(100)},
				}),
			),
			ui.StatusBar(ui.StatusBarProps{Hints: hints}),
		),
		ui.ContextMenu(ui.ContextMenuProps{
			Open: menu.open, X: menu.x, Y: menu.y, Items: items, TestID: "picker-menu",
			OnClose: func() { setMenu(menuState{}) },
		}),
		keymap.HelpModal(keymap.HelpModalProps{Open: help, Title: "matrix-syntax keys", Handle: km, OnClose: func() { setHelp(false) }}),
	)
}

func mark(on bool) string {
	if on {
		return "✓"
	}
	return " "
}
