package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/dock"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/syntax"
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

func explorerPane(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	b := matrix.UseContext(c, benchCtx)
	v := matrix.UseContext(c, viewCtx)
	ws := b.ws

	return ui.FileBrowser(ui.FileBrowserProps{
		RootDir:    ws.root,
		RevealPath: v.active,
		HideUp:     true,
		HideSize:   true,
		FocusID:    "explorer-tree",
		TestID:     "explorer-tree",
		Style:      style.Style{FlexGrow: 1, Border: style.BorderNone, BG: style.NoColor},
		DecorateRow: func(e ui.FileEntry) ui.FileRowDecoration {
			rel := filepath.ToSlash(e.RelPath)
			dec := ui.FileRowDecoration{
				Icon:   fileGlyph(e.Name, e.IsDir),
				IconFG: glyphColor(th, e.Name, e.IsDir),
			}
			switch {
			case v.dirty[rel]:
				dec.FG = th.Warning
				dec.Badge = "●"
				dec.BadgeFG = th.Warning
			case rel == v.active:
				dec.BG = th.AccentSubtle
				dec.Bold = true
			case v.open[rel]:
				dec.Bold = true
			}
			return dec
		},
		OnOpen: func(e ui.FileEntry) {
			if !e.IsDir {
				b.open(filepath.ToSlash(e.RelPath), openTab, true)
			}
		},
		OnContextMenu: func(e ui.FileEntry, x, y int) {
			b.menu(filepath.ToSlash(e.RelPath), e.IsDir, x, y)
		},
	})
}

type fileProps struct {
	rel    string
	active bool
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
		left := []matrix.Node{
			ui.Segmented(ui.SegmentedProps{
				Selected: int(fit),
				Options: []ui.SegmentedOption{
					{ID: "contain", Label: "Contain", Tooltip: "Whole image, letterboxed", TestID: "fit-contain"},
					{ID: "cover", Label: "Cover", Tooltip: "Fill the pane, crop the overflow", TestID: "fit-cover"},
					{ID: "fill", Label: "Fill", Tooltip: "Stretch to the pane", TestID: "fit-fill"},
				},
				OnChange: func(i int) { setFit(ui.ImageFit(i)) },
			}),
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
			ui.Toolbar(ui.ToolbarProps{Active: p.active, Left: left, Right: right}),
			ui.Image(ui.ImageProps{Pixels: buf.pixels, Mode: req, Fit: fit, BG: th.Canvas, TestID: "image:" + p.rel,
				Style: style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Width: style.Pct(100)}}),
		)

	case kindBinary:
		return matrix.Col(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}},
			ui.Toolbar(ui.ToolbarProps{
				Active: p.active,
				Left:   []matrix.Node{matrix.Text("Binary file · read-only hex preview", style.Style{FG: th.Warning, Attrs: style.AttrBold, TextWrap: style.WrapTruncate})},
				Right:  []matrix.Node{muted(th, fmt.Sprintf("%s · first %s", ui.FormatBytes(buf.size), ui.FormatBytes(min(buf.size, hexBytes))))},
			}),
			ui.HexView(ui.HexViewProps{
				Data:    buf.head,
				FocusID: "hex:" + p.rel,
				TestID:  "hex:" + p.rel,
				Style:   style.Style{FlexGrow: 1, FlexBasis: style.Cells(0)},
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
		ui.Toolbar(ui.ToolbarProps{
			Active: p.active,
			Left:   left,
			Right: []matrix.Node{
				muted(th, fmt.Sprintf("%s · %d lines", language(p.rel), buf.doc.LineCount())),
				matrix.Text(fmt.Sprintf("Ln %d, Col %d", pos[0]+1, pos[1]+1), style.Style{FG: th.TextSecondary, TextWrap: style.WrapNone, NoShrink: true}),
			},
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
	back, setBack := matrix.UseState(c, 0)
	now, setNow := matrix.UseState(c, ws.now())
	matrix.UseInterval(c, time.Second, func() { setNow(ws.now()) })

	lines := ws.logLines()
	entries := make([]ui.LogEntry, len(lines))
	for i, ln := range lines {
		variant := ui.VariantDefault
		fg := th.TextSecondary
		switch ln.kind {
		case logOK:
			variant = ui.VariantSuccess
			fg = style.NoColor
		case logWatch:
			variant = ui.VariantInfo
			fg = style.NoColor
		case logWarn:
			variant = ui.VariantWarning
			fg = style.NoColor
		}
		entries[i] = ui.LogEntry{
			Key:       fmt.Sprint(ln.seq),
			Timestamp: fmt.Sprintf("%04d %s", ln.seq, ln.at.Format("15:04:05")),
			Text:      ln.text,
			Variant:   variant,
			FG:        fg,
		}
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
		ui.Toolbar(ui.ToolbarProps{
			Left: []matrix.Node{
				matrix.Text("●", style.Style{FG: dot, NoShrink: true}),
				matrix.Text(fmt.Sprintf("workbench · %d open · watching disk", len(v.open)), style.Style{FG: th.TextPrimary, TextWrap: style.WrapTruncate, FlexGrow: 1}),
			},
			Right: []matrix.Node{
				matrix.TextProps(now.Format("15:04:05"), matrix.HostProps{TestID: "log-clock", Style: style.Style{FG: th.Accent, TextWrap: style.WrapNone, NoShrink: true}}),
				muted(th, follow),
			},
		}),
		ui.LogView(ui.LogViewProps{
			Entries:        entries,
			FocusID:        "log-view",
			TestID:         "log-view",
			Style:          style.Style{FlexGrow: 1, FlexBasis: style.Cells(0)},
			OnScrollChange: setBack,
		}),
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
		ui.Toolbar(ui.ToolbarProps{
			Left: []matrix.Node{
				matrix.Text(fmt.Sprintf("live  %.1f KB", float64(len(v.live))/1024), style.Style{FG: th.Accent, TextWrap: style.WrapNone, NoShrink: true}),
				matrix.Text(state, style.Style{FG: fg, TextWrap: style.WrapNone, NoShrink: true}),
				matrix.Text(v.path, style.Style{FG: th.TextMuted, TextWrap: style.WrapTruncate}),
			},
		}),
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
	items := []ui.KeyValueItem{{Key: "Path", Value: rel, FG: th.TextPrimary}}
	switch {
	case st.Loading:
		items = append(items, ui.KeyValueItem{Key: "", Value: "reading…", FG: th.TextMuted})
	case st.Err != nil:
		items = append(items, ui.KeyValueItem{Key: "Error", Value: st.Err.Error(), FG: th.Danger})
	default:
		kind := language(rel)
		if isImage(rel) {
			kind = "Image"
		}
		if st.Data.IsDir() {
			kind = "Directory"
		}
		items = append(items,
			ui.KeyValueItem{Key: "Kind", Value: kind, FG: th.TextSecondary},
			ui.KeyValueItem{Key: "Size", Value: ui.FormatBytes(st.Data.Size()), FG: th.TextSecondary},
			ui.KeyValueItem{Key: "Mode", Value: st.Data.Mode().String(), FG: th.TextSecondary},
			ui.KeyValueItem{Key: "Modified", Value: st.Data.ModTime().Format("2006-01-02 15:04:05"), FG: th.TextSecondary},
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
	items = append(items, ui.KeyValueItem{Key: "Tab", Value: tab, FG: th.Accent})
	return ui.KeyValueList(ui.KeyValueListProps{KeyWidth: 9, TestID: "file-info", Items: items})
}

var mouseHelpGroup = keymap.HelpGroup{
	Category: "Mouse",
	Entries: []keymap.HelpEntry{
		{Title: "Open a file", Keys: "click it in Explorer"},
		{Title: "File actions", Keys: "right-click an entry"},
		{Title: "Split a group", Keys: "drag tab to an edge"},
		{Title: "Merge into a group", Keys: "drag tab to a center"},
		{Title: "Float a tab", Keys: "⧉ or drag into its body"},
		{Title: "Move a window", Keys: "drag its title"},
		{Title: "Snap a window", Keys: "drag title to an edge"},
		{Title: "Dock a window", Keys: "⊞ click, or drag to a zone"},
		{Title: "Resize / minimize", Keys: "◢ / _"},
		{Title: "Restore from tray", Keys: "click the tray item"},
		{Title: "Maximize / restore", Keys: "⤢"},
		{Title: "Resize a split", Keys: "drag │ or ─"},
	},
}

func tildePath(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(path, home) {
		return "~" + path[len(home):]
	}
	return path
}
