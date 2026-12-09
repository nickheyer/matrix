package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/ext/dock"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

func main() {
	if err := matrix.RunWith(App,
		matrix.WithTitle("Matrix Dock Workbench"),
		matrix.WithTheme(&style.TokyoNight),
		devtools.Option(),
	); err != nil {
		fmt.Fprintf(os.Stderr, "dock-demo: %v\n", err)
		os.Exit(1)
	}
}

func layoutFile() string {
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "matrix-dock-demo", "layout.json")
}

func tildePath(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(path, home) {
		return "~" + path[len(home):]
	}
	return path
}

func prettyLayout(l dock.Layout) string {
	data, err := dock.EncodeLayout(l)
	if err != nil {
		return err.Error()
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, data, "", "  "); err != nil {
		return string(data)
	}
	return buf.String() + "\n"
}

func openFile(l dock.Layout, path string) dock.Layout {
	id := fileID(path)
	if _, ok := l.Panes[id]; ok {
		if fid := floatOf(l, id); fid != "" {
			return l.RestoreFloating(fid)
		}
		return l.SelectTab(id)
	}
	return l.AddTab(fileGroup(l.Root), fileSpec(path), true)
}

// first group already holding a file
func fileGroup(n *dock.Node) string {
	if n == nil {
		return ""
	}
	if n.Kind == dock.KindTabs {
		for _, id := range n.Tabs {
			if strings.HasPrefix(id, filePrefix) {
				return n.ID
			}
		}
		return ""
	}
	if g := fileGroup(n.First); g != "" {
		return g
	}
	return fileGroup(n.Second)
}

// as many hints as fit
func fitHints(hints []ui.KeyHint, avail int) []ui.KeyHint {
	used := 0
	for i, h := range hints {
		w := len(h.Key) + len(h.Label) + 3
		if i > 0 {
			w += 2
		}
		if used+w > avail {
			return hints[:i]
		}
		used += w
	}
	return hints
}

type chipProps struct {
	label  string
	keys   string
	testID string
	run    func()
}

// header action, clickable but no focus stop
func chip(c *matrix.Ctx, p chipProps) matrix.Node {
	th := matrix.UseTheme(c)
	hover, setHover := matrix.UseState(c, false)
	bg := style.NoColor
	if hover {
		bg = th.SurfaceHover
	}
	var keys matrix.Node
	if p.keys != "" {
		keys = matrix.Text(p.keys, style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true})
	}
	return matrix.Row(
		matrix.HostProps{
			TestID: p.testID,
			Style:  style.Style{Height: style.Cells(1), Padding: style.PadXY(1, 0), Gap: 1, BG: bg, NoShrink: true},
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					p.run()
				},
				OnMouseEnter: func(*matrix.SyntheticMouseEvent) { setHover(true) },
				OnMouseLeave: func(*matrix.SyntheticMouseEvent) { setHover(false) },
			},
		},
		matrix.Text(p.label, style.Style{FG: th.TextPrimary, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
		keys,
	)
}

func countLayout(l dock.Layout) (groups, floating, tray int) {
	var walk func(n *dock.Node)
	walk = func(n *dock.Node) {
		if n == nil {
			return
		}
		if n.Kind == dock.KindTabs {
			groups++
			return
		}
		walk(n.First)
		walk(n.Second)
	}
	walk(l.Root)
	for _, fw := range l.Floating {
		if fw.Minimized {
			tray++
		} else {
			floating++
		}
	}
	return groups, floating, tray
}

func App(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)
	win := matrix.UseWindowSize(c)
	compact := win.W < 100

	initial := matrix.UseMemo(c, func() dock.Layout { return defaultLayout(win.W, win.H) }, matrix.OnMount)
	layout, setLayout := matrix.UseState(c, initial)
	ref := matrix.UseRef(c, layout)
	ref.Current = layout
	emit := matrix.UseCallback(c, func(next dock.Layout) {
		ref.Current = next
		setLayout(next)
	}, matrix.OnMount)
	path := matrix.UseMemo(c, layoutFile, matrix.OnMount)

	saved, setSaved := matrix.UseState(c, "") // json last saved or loaded
	mark, setMark := matrix.UseState(c, "")
	toasts, setToasts := matrix.UseState(c, []ui.Toast(nil))
	helpOpen, setHelpOpen := matrix.UseState(c, false)
	paletteOpen, setPaletteOpen := matrix.UseState(c, false)

	svc := c.Services()
	now := time.Now
	if svc != nil && svc.Clock() != nil {
		now = svc.Clock().Now
	}
	toastStop := matrix.UseRef(c, matrix.Cleanup(nil))
	matrix.UseEffect(c, func() matrix.Cleanup {
		return func() {
			if stop := toastStop.Current; stop != nil {
				stop()
			}
		}
	}, matrix.OnMount)
	toast := func(v ui.Variant, title, msg string) {
		if stop := toastStop.Current; stop != nil {
			stop()
		}
		setToasts([]ui.Toast{{ID: title, Title: title, Message: msg, Variant: v, OnDismiss: func() { setToasts(nil) }}})
		if svc != nil && svc.Clock() != nil {
			toastStop.Current = svc.Clock().AfterFunc(2500*time.Millisecond, func() { setToasts(nil) })
		}
	}

	save := func() {
		text := prettyLayout(ref.Current)
		err := os.MkdirAll(filepath.Dir(path), 0o755)
		if err == nil {
			err = os.WriteFile(path, []byte(text), 0o644)
		}
		if err != nil {
			toast(ui.VariantDanger, "Save failed", err.Error())
			return
		}
		setSaved(text)
		setMark("saved " + now().Format("15:04:05"))
		toast(ui.VariantSuccess, "Layout saved", tildePath(path))
	}
	load := func() {
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			toast(ui.VariantWarning, "Nothing saved yet", "ctrl+s saves this layout")
			return
		}
		var l dock.Layout
		if err == nil {
			l, err = dock.DecodeLayout(data)
		}
		if err != nil {
			toast(ui.VariantDanger, "Load failed", err.Error())
			return
		}
		emit(l)
		setSaved(prettyLayout(l))
		setMark("loaded " + now().Format("15:04:05"))
		toast(ui.VariantSuccess, "Layout loaded", fmt.Sprintf("%d panes from %s", len(l.Panes), tildePath(path)))
	}
	reset := func() {
		emit(defaultLayout(win.W, win.H))
		toast(ui.VariantInfo, "Default layout", "ctrl+o loads the saved one")
	}
	newScratch := func() {
		l := ref.Current
		n := 1
		for ; ; n++ {
			if _, ok := l.Panes[fmt.Sprint(scratchID, n)]; !ok {
				break
			}
		}
		emit(l.AddTab("", dock.PaneSpec{ID: fmt.Sprint(scratchID, n), Title: fmt.Sprint("scratch ", n), Icon: "✎", Closable: true, Floatable: true}, true))
	}
	// keys follow active pane; explorer keeps focus when it opens files
	keepFocus := matrix.UseRef(c, "")
	activeID := layout.ActivePaneID
	matrix.UseEffect(c, func() matrix.Cleanup {
		skip := keepFocus.Current == activeID
		keepFocus.Current = ""
		if id := focusTarget(activeID); !skip && id != "" && svc != nil && svc.ActiveFocusID() != id {
			svc.SetFocus(id)
		}
		return nil
	}, activeID)
	acts := matrix.UseMemo(c, func() *actions {
		return &actions{open: func(p string) {
			next := openFile(ref.Current, p)
			if next.ActivePaneID != ref.Current.ActivePaneID {
				keepFocus.Current = next.ActivePaneID
			}
			emit(next)
		}}
	}, matrix.OnMount)

	appBindings := []keymap.Binding{
		{ID: "app.help", Keys: []string{"f1", "?"}, Category: "App", Title: "Shortcuts & Mouse Help", ShortLabel: "Help", Priority: 100, Run: func() { setHelpOpen(!helpOpen) }},
		{ID: "app.quit", Keys: keymap.KeysQuitCtrl(), Category: "App", Title: "Quit", ShortLabel: "Quit", Priority: 95, Run: app.Quit},
		{ID: "app.save", Keys: keymap.KeysSave(), Category: "Layout", Title: "Save Layout (JSON)", ShortLabel: "Save", Priority: 70, Run: save},
		{ID: "app.load", Keys: []string{"ctrl+o"}, Category: "Layout", Title: "Load Saved Layout", ShortLabel: "Load", Priority: 65, Run: load},
		{ID: "app.reset", Keys: []string{"ctrl+r"}, Category: "Layout", Title: "Reset to Default Layout", ShortLabel: "Reset", Priority: 60, Run: reset},
		{ID: "app.scratch", Keys: []string{"ctrl+n"}, Category: "Layout", Title: "New Scratch Tab", ShortLabel: "New", Priority: 30, HideFromHints: true, Run: newScratch},
		{ID: "app.palette", Keys: keymap.KeysCommandPalette(), Category: "App", Title: "Command Palette", ShortLabel: "Commands", Priority: 20, HideFromHints: true, Run: func() { setPaletteOpen(!paletteOpen) }},
	}
	keymap.UseKeymap(c, keymap.MustNewStrict(appBindings...))

	// dock keys run inside Workspace; this copy only lists them
	dockBindings := dock.KeymapBindings(func() dock.Layout { return ref.Current }, emit)
	for i := range dockBindings {
		switch dockBindings[i].ID {
		case "dock.maximize":
			dockBindings[i].Priority = 90
		case "dock.float":
			dockBindings[i].Priority = 85
		case "dock.cycle-next":
			dockBindings[i].Priority = 80
		default:
			dockBindings[i].HideFromHints = true
		}
	}
	help := keymap.UseKeymap(c, keymap.MustNewStrict(append(dockBindings, appBindings...)...), keymap.WithEnabled(false))

	live := prettyLayout(layout)
	groups, floating, tray := countLayout(layout)

	saveState, saveFG := "not saved", th.TextMuted
	switch {
	case saved == live:
		saveState, saveFG = "✓ "+mark, th.Success
	case saved != "":
		saveState, saveFG = "● unsaved changes", th.Warning
	}

	title := "◆ DOCK WORKBENCH"
	if compact {
		title = "◆ DOCK"
	}
	chips := []chipProps{
		{label: "Save", keys: "ctrl+s", testID: "btn-save", run: save},
		{label: "Load", keys: "ctrl+o", testID: "btn-load", run: load},
		{label: "Reset", keys: "ctrl+r", testID: "btn-reset", run: reset},
		{label: "New", keys: "ctrl+n", testID: "btn-new", run: newScratch},
		{label: "Help", keys: "F1", testID: "btn-help", run: func() { setHelpOpen(true) }},
	}
	chipNodes := make([]matrix.Node, 0, len(chips))
	for _, p := range chips {
		if compact {
			p.keys = "" // no room for keys
		}
		chipNodes = append(chipNodes, matrix.FC(chip, p).WithKey(p.testID))
	}
	header := matrix.Row(
		matrix.HostProps{Style: style.Style{Height: style.Cells(1), BG: th.SurfaceElevated, Padding: style.PadXY(1, 0), Gap: 1, NoShrink: true, Overflow: style.OverflowHidden}},
		matrix.Text(title, style.Style{GradientFrom: th.GradientStart, GradientTo: th.GradientEnd, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
		matrix.Row(matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}}, chipNodes...),
		matrix.Text(saveState, style.Style{FG: saveFG, TextWrap: style.WrapNone, NoShrink: true}),
	)

	activeLabel := "▸ no pane"
	if p, ok := layout.Panes[layout.ActivePaneID]; ok {
		activeLabel = "▸ " + p.Title
		if layout.MaximizedPaneID == p.ID {
			activeLabel += " ⤢"
		}
	}
	summary := ""
	if !compact {
		summary = fmt.Sprintf("%d groups · %d floating · %d in tray", groups, floating, tray)
	}
	status := ui.StatusBar(ui.StatusBarProps{
		TestID: "status-bar",
		Left:   []matrix.Node{matrix.Text(activeLabel, style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true})},
		Hints:  fitHints(help.Hints(0), win.W-6-utf8.RuneCountInString(activeLabel+summary)),
		Right:  []matrix.Node{matrix.Text(summary, style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true})},
	})

	var helpNode matrix.Node
	if helpOpen {
		helpNode = helpModal(th, help, !compact, func() { setHelpOpen(false) })
	}

	return matrix.Provider(actionsCtx, acts,
		matrix.Provider(benchCtx, benchView{live: live, saved: saved, path: tildePath(path)},
			matrix.Col(
				matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), BG: th.Canvas}},
				header,
				matrix.Box(
					matrix.HostProps{Style: style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Overflow: style.OverflowHidden}},
					dock.Workspace(dock.WorkspaceProps{
						Layout:       layout,
						OnChange:     emit,
						RenderPane:   renderPane,
						ShowMinBar:   true,
						EnableKeymap: true,
					}),
				),
				status,
				helpNode,
				ui.CommandPalette(ui.CommandPaletteProps{Open: paletteOpen, Commands: help.Commands(), OnClose: func() { setPaletteOpen(false) }}),
				ui.ToastStack(toasts),
			),
		),
	)
}
