package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/dock"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
	"github.com/nickheyer/matrix/ui/editor"
)

type actions struct {
	open func(path string)
}

type benchView struct {
	live  string
	saved string
	path  string
}

var (
	actionsCtx = matrix.NewContext[*actions]("dock-demo.actions", nil)
	benchCtx   = matrix.NewContext("dock-demo.bench", benchView{})
)

// stable func so pane hosts stay memoized
func renderPane(_ *matrix.Ctx, p dock.PaneMeta, active bool) matrix.Node {
	switch {
	case p.ID == paneExplorer:
		return matrix.FC0(explorerPane)
	case p.ID == paneTerminal:
		return matrix.FC(terminalPane, active)
	case p.ID == paneJSON:
		return matrix.FC0(jsonPane)
	case p.ID == paneCounter:
		return matrix.FC0(counterPane)
	case p.ID == paneTour:
		return matrix.FC(editorPane, editorProps{id: p.ID, text: tourText, active: active})
	case strings.HasPrefix(p.ID, filePrefix):
		path := strings.TrimPrefix(p.ID, filePrefix)
		return matrix.FC(editorPane, editorProps{id: p.ID, text: sources[path], lang: langOf(path), active: active})
	case strings.HasPrefix(p.ID, scratchID):
		return matrix.FC(editorPane, editorProps{id: p.ID, lang: "text", active: active})
	}
	return matrix.Text("unknown pane "+p.ID, style.Style{Padding: style.PadXY(1, 0)})
}

func langOf(path string) string {
	switch {
	case strings.HasSuffix(path, ".go"):
		return "Go"
	case strings.HasSuffix(path, ".md"):
		return "Markdown"
	case strings.HasSuffix(path, ".json"):
		return "JSON"
	}
	return "text"
}

func explorerPane(c *matrix.Ctx) matrix.Node {
	act := matrix.UseContext(c, actionsCtx)
	sel, setSel := matrix.UseState(c, "README.md")
	return ui.TreeView(ui.TreeViewProps{
		Items:      projectTree,
		SelectedID: sel,
		FocusID:    "explorer-tree",
		TestID:     "explorer-tree",
		Style:      style.Style{FlexGrow: 1},
		OnSelect: func(it ui.TreeItem) {
			setSel(it.ID)
			if _, ok := sources[it.ID]; ok && act != nil {
				act.open(it.ID)
			}
		},
	})
}

type editorProps struct {
	id     string
	text   string
	lang   string
	active bool
}

func editorPane(c *matrix.Ctx, p editorProps) matrix.Node {
	th := matrix.UseTheme(c)
	text, setText := matrix.UseState(c, p.text)
	pos, setPos := matrix.UseState(c, [2]int{})
	hl := matrix.UseMemo(c, func() editor.Highlighter {
		switch p.lang {
		case "Go":
			return editor.GoHighlighter(th)
		case "JSON":
			return editor.JSONHighlighter(th)
		}
		return nil
	}, p.lang, th)

	barBG := th.SurfaceElevated
	if p.active {
		barBG = th.SurfaceActive
	}
	var mod matrix.Node
	if text != p.text {
		mod = matrix.Text("● modified", style.Style{FG: th.Warning, TextWrap: style.WrapNone, NoShrink: true})
	}
	return matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}},
		editor.CodeEditor(editor.Props{
			Value:       text,
			OnChange:    setText,
			OnCursor:    func(ln, col int) { setPos([2]int{ln, col}) },
			LineNumbers: true,
			SoftWrap:    p.lang != "Go",
			TabIndents:  true,
			Highlighter: hl,
			FocusID:     "ed:" + p.id,
			TestID:      "editor-" + p.id,
			Style:       style.Style{FlexGrow: 1, FlexBasis: style.Cells(0)},
		}),
		matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), BG: barBG, Padding: style.PadXY(1, 0), Gap: 2, NoShrink: true, Overflow: style.OverflowHidden}},
			matrix.Text(p.lang, style.Style{FG: th.Accent, TextWrap: style.WrapNone, NoShrink: true}),
			matrix.Text(fmt.Sprintf("Ln %d, Col %d", pos[0]+1, pos[1]+1), style.Style{FG: th.TextSecondary, TextWrap: style.WrapNone, NoShrink: true}),
			mod,
		),
	)
}

type logLine struct {
	seq  int
	kind logKind
	text string
}

type termState struct {
	lines []logLine
	seq   int
	back  int // rows scrolled up from the tail
}

const maxLog = 400

func terminalPane(c *matrix.Ctx, active bool) matrix.Node {
	th := matrix.UseTheme(c)
	st, setSt := matrix.UseStateFunc(c, termState{lines: []logLine{
		{text: "$ make dev"},
		{text: "go run ./cmd/app"},
		{kind: logOK, text: "listening on :8080"},
	}})
	onMeasure, rect := matrix.UseMeasure(c)

	// ticks only while shown; state stays when hidden
	matrix.UseInterval(c, 800*time.Millisecond, func() {
		setSt(func(s termState) termState {
			ev := logEvents[s.seq%len(logEvents)]
			s.seq++
			start := max(0, len(s.lines)+1-maxLog)
			next := make([]logLine, 0, len(s.lines)-start+1)
			next = append(next, s.lines[start:]...)
			s.lines = append(next, logLine{seq: s.seq, kind: ev.kind, text: ev.text})
			if s.back > 0 {
				s.back++ // keep scrolled view still
			}
			return s
		})
	})

	h := max(1, rect.H)
	n := len(st.lines)
	back := min(st.back, max(0, n-h))
	end := n - back
	rows := make([]matrix.Node, 0, h)
	for _, ln := range st.lines[max(0, end-h):end] {
		rows = append(rows, logRow(th, ln))
	}
	scroll := func(d int) {
		setSt(func(s termState) termState {
			s.back = max(0, min(s.back+d, len(s.lines)-h))
			return s
		})
	}
	onKey := func(ev *matrix.SyntheticKeyEvent) {
		d := 0
		switch ev.Key {
		case term.KeyUp:
			d = 1
		case term.KeyDown:
			d = -1
		case term.KeyPageUp:
			d = h
		case term.KeyPageDown:
			d = -h
		case term.KeyEnd:
			d = -maxLog
		default:
			return
		}
		ev.StopPropagation()
		scroll(d)
	}

	follow := "following"
	if back > 0 {
		follow = fmt.Sprintf("↑ %d", back)
	}
	dot := th.TextMuted
	if active {
		dot = th.Success
	}
	return matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}},
		matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), Padding: style.PadXY(1, 0), Gap: 1, BG: th.SurfaceElevated, NoShrink: true}},
			matrix.Text("●", style.Style{FG: dot, NoShrink: true}),
			matrix.Text(fmt.Sprintf("dev server  #%04d", st.seq), style.Style{FG: th.TextPrimary, TextWrap: style.WrapTruncate, FlexGrow: 1}),
			matrix.Text(follow, style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true}),
		),
		matrix.Col(
			matrix.HostProps{
				TestID:    "terminal-log",
				FocusID:   "terminal-log",
				Focusable: true,
				OnLayout:  onMeasure,
				Style:     style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden},
				Handlers: matrix.EventHandlers{
					OnKeyDown: onKey,
					OnWheel: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if ev.Action == term.MouseWheelUp {
							scroll(3)
						} else if ev.Action == term.MouseWheelDown {
							scroll(-3)
						}
					},
				},
			},
			rows...,
		),
	)
}

func logRow(th *style.Theme, ln logLine) matrix.Node {
	fg := th.TextSecondary
	switch ln.kind {
	case logOK:
		fg = th.Success
	case logWatch:
		fg = th.Info
	case logWarn:
		fg = th.Warning
	}
	seq := "    "
	if ln.seq > 0 {
		seq = fmt.Sprintf("%04d", ln.seq)
	}
	return matrix.Row(
		matrix.HostProps{Style: style.Style{Height: style.Cells(1), Gap: 2, NoShrink: true}},
		matrix.Text(seq, style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true}),
		matrix.Text(ln.text, style.Style{FG: fg, TextWrap: style.WrapTruncate}),
	)
}

func jsonPane(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	bv := matrix.UseContext(c, benchCtx)
	hl := matrix.UseMemo(c, func() editor.Highlighter { return editor.JSONHighlighter(th) }, th)

	state, fg := "not saved yet", th.TextMuted
	switch {
	case bv.saved == bv.live:
		state, fg = "✓ matches saved", th.Success
	case bv.saved != "":
		state, fg = "● changed since save", th.Warning
	}
	return matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}},
		matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), Padding: style.PadXY(1, 0), Gap: 2, BG: th.SurfaceElevated, NoShrink: true, Overflow: style.OverflowHidden}},
			matrix.Text(fmt.Sprintf("live  %.1f KB", float64(len(bv.live))/1024), style.Style{FG: th.Accent, TextWrap: style.WrapNone, NoShrink: true}),
			matrix.Text(state, style.Style{FG: fg, TextWrap: style.WrapNone, NoShrink: true}),
			matrix.Text(bv.path, style.Style{FG: th.TextMuted, TextWrap: style.WrapTruncate}),
		),
		editor.CodeEditor(editor.Props{
			Value:       bv.live,
			ReadOnly:    true,
			LineNumbers: true,
			Highlighter: hl,
			FocusID:     "layout-json",
			TestID:      "layout-json",
			Style:       style.Style{FlexGrow: 1, FlexBasis: style.Cells(0)},
		}),
	)
}

func counterPane(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	n, setN := matrix.UseState(c, 0)
	return matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, AlignItems: style.AlignCenter, JustifyContent: style.JustifyCenter, Gap: 1}},
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1}},
			matrix.Text(fmt.Sprint(n), style.Style{FG: th.Accent, Attrs: style.AttrBold, NoShrink: true}),
			matrix.Text("clicks", style.Style{FG: th.TextMuted, NoShrink: true}),
		),
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1}},
			ui.Button(ui.ButtonProps{Label: "−", TestID: "counter-dec", OnClick: func() { setN(n - 1) }}),
			ui.Button(ui.ButtonProps{Label: "+", TestID: "counter-inc", FocusID: "counter-inc", Variant: ui.VariantPrimary, OnClick: func() { setN(n + 1) }}),
			ui.Button(ui.ButtonProps{Label: "0", TestID: "counter-zero", Variant: ui.VariantGhost, OnClick: func() { setN(0) }}),
		),
	)
}

var mouseHelp = [][2]string{
	{"Split a group", "drag tab to an edge"},
	{"Merge into a group", "drag tab to a center"},
	{"Float a tab", "⧉ or drag into its body"},
	{"Move a window", "drag its title"},
	{"Snap a window", "drag title to an edge"},
	{"Dock a window", "⊞ click, or drag to a zone"},
	{"Resize / minimize", "◢ / _"},
	{"Restore from tray", "click the tray item"},
	{"Maximize / restore", "⤢"},
	{"Resize a split", "drag │ or ─"},
}

func helpSection(th *style.Theme, title string, rows [][2]string) matrix.Node {
	nodes := make([]matrix.Node, 0, len(rows)+1)
	nodes = append(nodes, matrix.Text(strings.ToUpper(title), style.Style{FG: th.Accent, Attrs: style.AttrBold}))
	for i, r := range rows {
		nodes = append(nodes, matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), JustifyContent: style.JustifySpaceBetween, Gap: 2, NoShrink: true}},
			matrix.Text(r[0], style.Style{FG: th.TextPrimary, TextWrap: style.WrapTruncate}),
			matrix.Box(
				matrix.HostProps{Style: style.Style{BG: th.SurfaceElevated, Padding: style.PadXY(1, 0), Height: style.Cells(1), NoShrink: true}},
				matrix.Text(r[1], style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone}),
			),
		).WithKey(fmt.Sprintf("%s-%d", title, i)))
	}
	return matrix.Col(matrix.HostProps{Style: style.Style{Padding: style.PadTRBL(0, 0, 1, 0), NoShrink: true}}, nodes...)
}

func helpModal(th *style.Theme, km keymap.Handle, wide bool, onClose func()) matrix.Node {
	var keys []matrix.Node
	for _, g := range km.HelpGroups() {
		rows := make([][2]string, 0, len(g.Entries))
		for _, e := range g.Entries {
			rows = append(rows, [2]string{e.Title, e.Keys})
		}
		keys = append(keys, helpSection(th, g.Category, rows))
	}
	mouse := helpSection(th, "Mouse", mouseHelp)
	width, body := 64, matrix.Col(matrix.HostProps{}, append(keys, mouse)...)
	if wide {
		// keys left, mouse right
		col := style.Style{FlexGrow: 1, FlexBasis: style.Cells(0)}
		width, body = 96, matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 4}},
			matrix.Col(matrix.HostProps{Style: col}, keys[:len(keys):len(keys)]...),
			matrix.Col(matrix.HostProps{Style: col}, mouse),
		)
	}
	return ui.Modal(ui.ModalProps{
		Open:    true,
		Title:   "Workbench Shortcuts",
		Width:   style.Cells(width),
		TestID:  "help-modal",
		OnClose: onClose,
	}, body)
}
