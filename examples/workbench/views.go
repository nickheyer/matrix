package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/dock"
	"github.com/nickheyer/matrix/ext/syntax"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
	"github.com/nickheyer/matrix/ui/editor"
)

type openHow uint8

const (
	openTab openHow = iota
	openSide
	openFloat
)

// bench is stable for the app's life; funcs are refreshed every render
type bench struct {
	ws    *workspace
	mode  matrix.GraphicsMode
	open  func(rel string, how openHow, fromTree bool)
	menu  func(rel string, dir bool, x, y int)
	toast func(v ui.Variant, title, msg string)
}

// view changes with the layout
type view struct {
	live   string
	saved  string
	path   string
	active string // rel of the active file pane
	dirty  map[string]bool
	open   map[string]bool
}

var (
	benchCtx = matrix.NewContext[*bench]("dock-demo.bench", nil)
	viewCtx  = matrix.NewContext("dock-demo.view", view{})
)

// stable func so pane hosts stay memoized
func renderPane(_ *matrix.Ctx, p dock.PaneMeta, active bool) matrix.Node {
	switch {
	case p.ID == paneExplorer:
		return matrix.FC0(explorerPane)
	case p.ID == paneLog:
		return matrix.FC(logPane, active)
	case p.ID == paneJSON:
		return matrix.FC0(jsonPane)
	case strings.HasPrefix(p.ID, filePrefix):
		return matrix.FC(filePane, fileProps{rel: strings.TrimPrefix(p.ID, filePrefix), active: active})
	}
	return matrix.Text("unknown pane "+p.ID, style.Style{Padding: style.PadXY(1, 0)})
}

type treeRow struct {
	abs     string
	rel     string
	name    string
	dir     bool
	open    bool
	loading bool
	err     string
	depth   int
}

func buildTree(ws *workspace, expanded map[string]bool) []treeRow {
	var rows []treeRow
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		l := ws.list(dir)
		switch {
		case !l.ready:
			rows = append(rows, treeRow{depth: depth, loading: true})
			return
		case l.err != "" && len(l.entries) == 0:
			rows = append(rows, treeRow{depth: depth, err: l.err})
			return
		}
		for _, e := range l.entries {
			abs := filepath.Join(dir, e.name)
			r := treeRow{abs: abs, rel: ws.rel(abs), name: e.name, dir: e.dir, open: expanded[abs], depth: depth}
			rows = append(rows, r)
			if r.dir && r.open {
				walk(abs, depth+1)
			}
		}
	}
	walk(ws.root, 0)
	return rows
}

func explorerPane(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	b := matrix.UseContext(c, benchCtx)
	v := matrix.UseContext(c, viewCtx)
	ws := b.ws
	rev := useRev(c, ws, revTree)
	expanded, setExpanded := matrix.UseState(c, map[string]bool{})
	sel, setSel := matrix.UseState(c, "")
	rows := matrix.UseMemo(c, func() []treeRow { return buildTree(ws, expanded) }, rev, expanded)

	// reveal the active file: open its folders, select it
	matrix.UseEffect(c, func() matrix.Cleanup {
		if v.active == "" {
			return nil
		}
		next := map[string]bool{}
		changed := false
		for k, on := range expanded {
			next[k] = on
		}
		for dir := filepath.Dir(ws.abs(v.active)); dir != ws.root && strings.HasPrefix(dir, ws.root); dir = filepath.Dir(dir) {
			if !next[dir] {
				next[dir], changed = true, true
			}
		}
		if changed {
			setExpanded(next)
		}
		setSel(v.active)
		return nil
	}, v.active)

	idx := 0
	for i, r := range rows {
		if r.rel == sel && !r.loading {
			idx = i
			break
		}
	}
	toggle := func(r treeRow, want *bool) {
		next := make(map[string]bool, len(expanded)+1)
		for k, on := range expanded {
			next[k] = on
		}
		on := !next[r.abs]
		if want != nil {
			on = *want
		}
		if on {
			ws.reread(r.abs) // expanding picks up disk changes
		}
		next[r.abs] = on
		setExpanded(next)
	}
	activate := func(r treeRow) {
		setSel(r.rel)
		if r.dir {
			toggle(r, nil)
			return
		}
		b.open(r.rel, openTab, true)
	}
	matrix.UseScopedKey(c, "explorer-tree", false, func(ev *matrix.SyntheticKeyEvent) {
		if idx >= len(rows) || rows[idx].loading || ev.Mod != term.ModNone {
			return
		}
		cur := rows[idx]
		switch ev.Key {
		case term.KeyRight:
			if cur.dir {
				ev.StopPropagation()
				t := true
				toggle(cur, &t)
			}
		case term.KeyLeft:
			if cur.dir && cur.open {
				ev.StopPropagation()
				f := false
				toggle(cur, &f)
				return
			}
			for i := idx - 1; i >= 0; i-- {
				if rows[i].dir && rows[i].abs == filepath.Dir(cur.abs) {
					ev.StopPropagation()
					setSel(rows[i].rel)
					return
				}
			}
		}
	})

	count := 0
	for _, r := range rows {
		if !r.loading && r.err == "" {
			count++
		}
	}
	list := ui.VirtualList(ui.VirtualListProps{
		ItemCount:  len(rows),
		Selected:   idx,
		FocusID:    "explorer-tree",
		TestID:     "explorer-tree",
		ShowScroll: true,
		Style:      style.Style{FlexGrow: 1, FlexBasis: style.Cells(0)},
		OnSelect: func(i int) {
			if i >= 0 && i < len(rows) && !rows[i].loading {
				setSel(rows[i].rel)
			}
		},
		OnActivate: func(i int) {
			if i >= 0 && i < len(rows) && !rows[i].loading && rows[i].err == "" {
				activate(rows[i])
			}
		},
		RenderRow: func(i int, selected bool) matrix.Node {
			r := rows[i]
			indent := strings.Repeat("  ", r.depth)
			if r.loading || r.err != "" {
				msg, fg := "⋯ loading…", th.TextMuted
				if r.err != "" {
					msg, fg = "✕ "+r.err, th.Danger
				}
				return matrix.Row(matrix.HostProps{Style: style.Style{Height: style.Cells(1), Padding: style.PadXY(1, 0), NoShrink: true}},
					matrix.Text(indent+"  "+msg, style.Style{FG: fg, Attrs: style.AttrItalic, TextWrap: style.WrapTruncate}))
			}
			chev := "  "
			if r.dir {
				chev = "▸ "
				if r.open {
					chev = "▾ "
				}
			}
			bg, fg, attrs := style.NoColor, th.TextPrimary, style.AttrNone
			glyphFG := glyphColor(th, r.name, r.dir)
			switch {
			case selected:
				bg, fg, glyphFG, attrs = th.SelectionBG, th.SelectionFG, th.SelectionFG, style.AttrBold
			case r.rel == v.active:
				bg, attrs = th.AccentSubtle, style.AttrBold
			case r.dir:
				fg = th.Accent
			}
			var mark matrix.Node
			switch {
			case v.dirty[r.rel]:
				fg = th.Warning
				mark = matrix.Text("●", style.Style{FG: th.Warning, NoShrink: true})
			case v.open[r.rel] && !selected:
				attrs |= style.AttrBold
			}
			return matrix.Row(
				matrix.HostProps{
					Style: style.Style{BG: bg, Height: style.Cells(1), Padding: style.PadXY(1, 0), Gap: 1, NoShrink: true},
					Handlers: matrix.EventHandlers{
						OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
							if ev.Button == term.MouseRight {
								ev.StopPropagation()
								setSel(r.rel)
								b.menu(r.rel, r.dir, ev.X, ev.Y)
							}
						},
						OnClick: func(ev *matrix.SyntheticMouseEvent) {
							ev.StopPropagation()
							activate(r)
						},
					},
				},
				matrix.Text(indent+chev+fileGlyph(r.name, r.dir), style.Style{FG: glyphFG, TextWrap: style.WrapNone, NoShrink: true}),
				matrix.Text(r.name, style.Style{FG: fg, Attrs: attrs, FlexGrow: 1, TextWrap: style.WrapTruncate}),
				mark,
			)
		},
	})
	return matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}},
		matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), Padding: style.PadXY(1, 0), Gap: 1, BG: th.SurfaceElevated, NoShrink: true, Overflow: style.OverflowHidden}},
			matrix.Text(tildePath(ws.root), style.Style{FG: th.TextSecondary, FlexGrow: 1, TextWrap: style.WrapTruncate}),
			matrix.Text(fmt.Sprintf("%d items", count), style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true}),
		),
		list,
	)
}

type fileProps struct {
	rel    string
	active bool
}

func toolbar(th *style.Theme, active bool, left, right []matrix.Node) matrix.Node {
	bg := th.SurfaceElevated
	if active {
		bg = th.SurfaceActive
	}
	return matrix.Row(
		matrix.HostProps{Style: style.Style{Height: style.Cells(1), BG: bg, Padding: style.PadXY(1, 0), Gap: 2, NoShrink: true, Overflow: style.OverflowHidden}},
		matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1, FlexGrow: 1, AlignItems: style.AlignCenter, Overflow: style.OverflowHidden}}, left...),
		matrix.Row(matrix.HostProps{Style: style.Style{Gap: 2, NoShrink: true}}, right...),
	)
}

func muted(th *style.Theme, s string) matrix.Node {
	return matrix.Text(s, style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true})
}

func filePane(c *matrix.Ctx, p fileProps) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)
	b := matrix.UseContext(c, benchCtx)
	ws := b.ws
	useRev(c, ws, revBufs)
	pos, setPos := matrix.UseState(c, [2]int{})
	onMeasure, box := matrix.UseMeasure(c)
	fit, setFit := matrix.UseState(c, ui.FitContain)
	kitty, setKitty := matrix.UseState(c, true)
	hl := matrix.UseMemo(c, func() editor.Highlighter {
		return syntax.ForFile(p.rel, syntax.WithTheme(th))
	}, p.rel, th)
	buf := ws.buffer(p.rel)
	if buf == nil {
		return matrix.Col(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, AlignItems: style.AlignCenter, JustifyContent: style.JustifyCenter}},
			ui.Spinner(ui.SpinnerProps{Label: "Reading " + p.rel + "…"}),
		)
	}
	tip := func(text string, n matrix.Node) matrix.Node { return ui.Tooltip(ui.TooltipProps{Text: text}, n) }

	switch buf.kind {
	case kindImage:
		caps := app.Capabilities()
		req := b.mode
		if req == matrix.GraphicsAuto && caps.KittyGraphics {
			req = matrix.GraphicsSixel
			if kitty {
				req = matrix.GraphicsKitty
			}
		}
		proto := strings.ToUpper(term.ResolveGraphicsMode(req, caps).String())
		if b.mode == matrix.GraphicsAuto && caps.KittyGraphics && !kitty && !caps.Sixel {
			proto = "HALFBLOCK (NO SIXEL)"
		}
		fitBtn := func(label string, f ui.ImageFit, hint string) matrix.Node {
			v := ui.VariantGhost
			if fit == f {
				v = ui.VariantPrimary
			}
			return tip(hint, ui.Button(ui.ButtonProps{Label: label, Variant: v, TestID: "fit-" + strings.ToLower(label), OnClick: func() { setFit(f) }}))
		}
		left := []matrix.Node{
			fitBtn("Contain", ui.FitContain, "Whole image, letterboxed"),
			fitBtn("Cover", ui.FitCover, "Fill the pane, crop the overflow"),
			fitBtn("Fill", ui.FitFill, "Stretch to the pane"),
		}
		if b.mode == matrix.GraphicsAuto && caps.KittyGraphics {
			left = append(left, tip("Native Kitty graphics, or DEC Sixel when off",
				ui.Toggle(ui.ToggleProps{Label: "Kitty", Value: kitty, TestID: "kitty-toggle", OnChange: setKitty})))
		}
		right := []matrix.Node{ui.Badge(ui.BadgeProps{Label: proto, Variant: ui.VariantPrimary, TestID: "proto-badge"})}
		if box.W >= 76 {
			right = append([]matrix.Node{muted(th, describe(buf))}, right...)
		}
		return matrix.Col(
			matrix.HostProps{OnLayout: onMeasure, Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}},
			toolbar(th, p.active, left, right),
			ui.Image(ui.ImageProps{Pixels: buf.pixels, Mode: req, Fit: fit, BG: th.Canvas, TestID: "image:" + p.rel,
				Style: style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Width: style.Pct(100)}}),
		)

	case kindBinary:
		per := 4
		switch {
		case box.W >= 82:
			per = 16
		case box.W >= 49:
			per = 8
		}
		return matrix.Col(
			matrix.HostProps{OnLayout: onMeasure, Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}},
			toolbar(th, p.active,
				[]matrix.Node{matrix.Text("Binary file · read-only hex preview", style.Style{FG: th.Warning, Attrs: style.AttrBold, TextWrap: style.WrapTruncate})},
				[]matrix.Node{muted(th, fmt.Sprintf("%s · first %s", fmtBytes(buf.size), fmtBytes(min(buf.size, hexBytes))))}),
			editor.CodeEditor(editor.Props{
				Value:    hexDump(buf.head, per),
				ReadOnly: true,
				FocusID:  "hex:" + p.rel,
				TestID:   "hex:" + p.rel,
				Style:    style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Border: style.BorderHidden, BorderSides: style.BorderLeft},
			}),
		)

	case kindError:
		return matrix.Col(
			matrix.HostProps{TestID: "error:" + p.rel, Style: style.Style{FlexGrow: 1, AlignItems: style.AlignCenter, JustifyContent: style.JustifyCenter, Gap: 1, Padding: style.PadXY(2, 1)}},
			matrix.Text("✕ "+buf.err, style.Style{FG: th.Danger, Attrs: style.AttrBold, TextAlign: style.TextCenter}),
			matrix.Text(p.rel, style.Style{FG: th.TextMuted, TextAlign: style.TextCenter, TextWrap: style.WrapChar}),
		)
	}

	var state matrix.Node
	switch {
	case ws.isDirty(buf):
		state = tip("Write to disk (ctrl+s)", ui.Button(ui.ButtonProps{Label: "● Save", Variant: ui.VariantPrimary, TestID: "save:" + p.rel, OnClick: func() { ws.save(p.rel, nil) }}))
	case ws.saveCount(buf) > 0:
		state = matrix.Text("✓ saved", style.Style{FG: th.Success, TextWrap: style.WrapNone, NoShrink: true})
	}
	left := []matrix.Node{
		tip("Soft-wrap long lines (alt+z)", ui.Toggle(ui.ToggleProps{Label: "Wrap", Value: ws.wrapped(p.rel), TestID: "wrap:" + p.rel,
			OnChange: func(bool) { ws.toggleWrap(p.rel) }})),
		state,
	}
	if buf.stale {
		left = append(left, tip("Drop your edits and load what is on disk", ui.Button(ui.ButtonProps{
			Label: "Changed on disk: reload", Variant: ui.VariantDanger, TestID: "reload:" + p.rel, OnClick: func() { ws.reload(p.rel) },
		})))
	}
	return matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}},
		toolbar(th, p.active, left, []matrix.Node{
			muted(th, fmt.Sprintf("%s · %d lines", language(p.rel), buf.doc.LineCount())),
			matrix.Text(fmt.Sprintf("Ln %d, Col %d", pos[0]+1, pos[1]+1), style.Style{FG: th.TextSecondary, TextWrap: style.WrapNone, NoShrink: true}),
		}),
		editor.CodeEditor(editor.Props{
			Document:    buf.doc,
			LineNumbers: true,
			SoftWrap:    ws.wrapped(p.rel),
			TabIndents:  true,
			Highlighter: hl,
			FocusID:     "ed:" + p.rel,
			TestID:      "editor:" + p.rel,
			OnCursor: func(ln, col int) {
				setPos([2]int{ln, col})
				ws.touched(buf)
			},
			Style: style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Border: style.BorderHidden, BorderSides: style.BorderLeft},
		}),
	)
}

func logPane(c *matrix.Ctx, active bool) matrix.Node {
	th := matrix.UseTheme(c)
	b := matrix.UseContext(c, benchCtx)
	v := matrix.UseContext(c, viewCtx)
	ws := b.ws
	useRev(c, ws, revLog)
	back, setBack := matrix.UseState(c, 0) // rows scrolled up from the tail
	now, setNow := matrix.UseState(c, ws.now())
	onMeasure, rect := matrix.UseMeasure(c)
	// clock ticks only while shown; lines and scroll stay when hidden
	matrix.UseInterval(c, time.Second, func() { setNow(ws.now()) })

	lines := ws.logLines()
	h := max(1, rect.H)
	n := len(lines)
	back = min(back, max(0, n-h))
	end := n - back
	rows := make([]matrix.Node, 0, h)
	for _, ln := range lines[max(0, end-h):end] {
		fg := th.TextSecondary
		switch ln.kind {
		case logOK:
			fg = th.Success
		case logWatch:
			fg = th.Info
		case logWarn:
			fg = th.Warning
		}
		rows = append(rows, matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), Gap: 2, NoShrink: true}},
			muted(th, fmt.Sprintf("%04d %s", ln.seq, ln.at.Format("15:04:05"))),
			matrix.Text(ln.text, style.Style{FG: fg, TextWrap: style.WrapTruncate}),
		).WithKey(fmt.Sprint(ln.seq)))
	}
	scroll := func(d int) { setBack(max(0, min(back+d, n-h))) }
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
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), Padding: style.PadXY(1, 0), Gap: 2, BG: th.SurfaceElevated, NoShrink: true, Overflow: style.OverflowHidden}},
			matrix.Text("●", style.Style{FG: dot, NoShrink: true}),
			matrix.Text(fmt.Sprintf("workbench · %d open · watching disk", len(v.open)), style.Style{FG: th.TextPrimary, TextWrap: style.WrapTruncate, FlexGrow: 1}),
			matrix.TextProps(now.Format("15:04:05"), matrix.HostProps{TestID: "log-clock", Style: style.Style{FG: th.Accent, TextWrap: style.WrapNone, NoShrink: true}}),
			muted(th, follow),
		),
		matrix.Col(
			matrix.HostProps{
				TestID:    "log-view",
				FocusID:   "log-view",
				Focusable: true,
				OnLayout:  onMeasure,
				Style:     style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden},
				Handlers: matrix.EventHandlers{
					OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
						d := map[term.Key]int{term.KeyUp: 1, term.KeyDown: -1, term.KeyPageUp: h, term.KeyPageDown: -h, term.KeyEnd: -maxLog, term.KeyHome: maxLog}[ev.Key]
						if d != 0 {
							ev.StopPropagation()
							scroll(d)
						}
					},
					OnWheel: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						switch ev.Action {
						case term.MouseWheelUp:
							scroll(3)
						case term.MouseWheelDown:
							scroll(-3)
						}
					},
				},
			},
			rows...,
		),
	)
}

func jsonPane(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	v := matrix.UseContext(c, viewCtx)
	hl := matrix.UseMemo(c, func() editor.Highlighter { return syntax.ForFile("layout.json", syntax.WithTheme(th)) }, th)
	state, fg := "not saved yet", th.TextMuted
	switch {
	case v.saved == v.live:
		state, fg = "✓ matches saved", th.Success
	case v.saved != "":
		state, fg = "● changed since save", th.Warning
	}
	return matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}},
		matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), Padding: style.PadXY(1, 0), Gap: 2, BG: th.SurfaceElevated, NoShrink: true, Overflow: style.OverflowHidden}},
			matrix.Text(fmt.Sprintf("live  %.1f KB", float64(len(v.live))/1024), style.Style{FG: th.Accent, TextWrap: style.WrapNone, NoShrink: true}),
			matrix.Text(state, style.Style{FG: fg, TextWrap: style.WrapNone, NoShrink: true}),
			matrix.Text(v.path, style.Style{FG: th.TextMuted, TextWrap: style.WrapTruncate}),
		),
		editor.CodeEditor(editor.Props{
			Value:       v.live,
			ReadOnly:    true,
			LineNumbers: true,
			Highlighter: hl,
			FocusID:     "layout-json",
			TestID:      "layout-json",
			Style:       style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Border: style.BorderHidden, BorderSides: style.BorderLeft},
		}),
	)
}

// file info, stat off the UI goroutine
func fileInfo(c *matrix.Ctx, rel string) matrix.Node {
	th := matrix.UseTheme(c)
	b := matrix.UseContext(c, benchCtx)
	v := matrix.UseContext(c, viewCtx)
	st := matrix.UseAsync(c, func(context.Context) (os.FileInfo, error) { return os.Stat(b.ws.abs(rel)) }, rel)
	line := func(k, val string, fg style.Color) matrix.Node {
		return matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}},
			matrix.Text(k, style.Style{FG: th.TextMuted, Width: style.Cells(9), NoShrink: true}),
			matrix.Text(val, style.Style{FG: fg, TextWrap: style.WrapTruncate}),
		)
	}
	rows := []matrix.Node{line("Path", rel, th.TextPrimary)}
	switch {
	case st.Loading:
		rows = append(rows, line("", "reading…", th.TextMuted))
	case st.Err != nil:
		rows = append(rows, line("Error", st.Err.Error(), th.Danger))
	default:
		kind := language(rel)
		if isImage(rel) {
			kind = "Image"
		}
		if st.Data.IsDir() {
			kind = "Directory"
		}
		rows = append(rows,
			line("Kind", kind, th.TextSecondary),
			line("Size", fmtBytes(st.Data.Size()), th.TextSecondary),
			line("Mode", st.Data.Mode().String(), th.TextSecondary),
			line("Modified", st.Data.ModTime().Format("2006-01-02 15:04:05"), th.TextSecondary),
		)
	}
	tab := "not open"
	if v.open[rel] {
		tab = "open · editor state kept by the dock"
		if buf := b.ws.peek(rel); buf != nil && buf.kind == kindText {
			tab = fmt.Sprintf("open · %d lines · state kept by the dock", buf.doc.LineCount())
		}
		if v.dirty[rel] {
			tab += " · unsaved"
		}
	}
	return matrix.Col(matrix.HostProps{TestID: "file-info"}, append(rows, line("Tab", tab, th.Accent))...)
}

var mouseHelp = [][2]string{
	{"Open a file", "click it in Explorer"},
	{"File actions", "right-click an entry"},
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
	groups := km.HelpGroups()
	rank := map[string]int{"File": 0, "Window": 1, "Layout": 2, "App": 3}
	slices.SortStableFunc(groups, func(a, b keymap.HelpGroup) int { return rank[a.Category] - rank[b.Category] })
	for _, g := range groups {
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
		width, body = 104, matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 4}},
			matrix.Col(matrix.HostProps{Style: col}, keys...),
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

func tildePath(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(path, home) {
		return "~" + path[len(home):]
	}
	return path
}
