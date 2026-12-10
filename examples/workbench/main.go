// Command dock-demo is an IDE workbench on ext/dock over a real directory.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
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
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

func main() {
	gfx := flag.String("graphics", "auto", "image protocol: auto, kitty, sixel, halfblock, quadrant, sextant, braille")
	strict := flag.Bool("strict", false, "StrictMode: double renders and effect remounts")
	sock := flag.String("devtools-sock", "", "serve remote DevTools on this Unix socket")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: dock-demo [flags] [dir|file]")
		flag.PrintDefaults()
	}
	flag.Parse()
	mode, err := parseGraphics(*gfx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dock-demo: %v\n", err)
		os.Exit(2)
	}
	target := "."
	if flag.NArg() > 0 {
		target = flag.Arg(0)
	}
	props, err := resolveTarget(target)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dock-demo: %v\n", err)
		os.Exit(2)
	}
	props.mode = mode
	opts := []matrix.Option{
		matrix.WithTitle("Dock Workbench — " + filepath.Base(props.root)),
		matrix.WithTheme(&style.TokyoNight),
		devtools.Option(),
	}
	if *strict {
		opts = append(opts, matrix.WithStrictMode())
	}
	if *sock != "" {
		opts = append(opts, devtools.WithUnixSocket(*sock))
	}
	if err := matrix.RunWith(func(*matrix.Ctx) matrix.Node { return matrix.FC(App, props) }, opts...); err != nil {
		fmt.Fprintf(os.Stderr, "dock-demo: %v\n", err)
		os.Exit(1)
	}
}

func parseGraphics(v string) (matrix.GraphicsMode, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "auto":
		return matrix.GraphicsAuto, nil
	case "kitty":
		return matrix.GraphicsKitty, nil
	case "sixel":
		return matrix.GraphicsSixel, nil
	case "halfblock":
		return matrix.GraphicsHalfBlock, nil
	case "quadrant":
		return matrix.GraphicsQuadrant, nil
	case "sextant":
		return matrix.GraphicsSextant, nil
	case "braille":
		return matrix.GraphicsBraille, nil
	}
	return matrix.GraphicsAuto, fmt.Errorf("unknown graphics mode %q", v)
}

// a file opens in its parent directory
func resolveTarget(target string) (appProps, error) {
	abs, err := filepath.Abs(target)
	if err != nil {
		return appProps{}, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return appProps{}, err
	}
	if !info.IsDir() {
		return appProps{root: filepath.Dir(abs), file: filepath.Base(abs)}, nil
	}
	return appProps{root: abs, file: firstFile(abs)}, nil
}

type appProps struct {
	root string
	file string // rel opened first
	mode matrix.GraphicsMode
}

type pendingClose struct {
	next   dock.Layout
	files  []string
	saving bool
}

type menuState struct {
	open bool
	x, y int
	rel  string
	dir  bool
}

type infoState struct {
	open   bool
	rel    string
	anchor term.Rect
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

// files whose panes are gone in next
func closedFiles(prev, next dock.Layout) []string {
	var out []string
	for id := range prev.Panes {
		if _, ok := next.Panes[id]; !ok && strings.HasPrefix(id, filePrefix) {
			out = append(out, strings.TrimPrefix(id, filePrefix))
		}
	}
	return out
}

// logChange writes what a layout op did
func logChange(ws *workspace, prev, next dock.Layout) {
	title := func(id string) string {
		if p, ok := next.Panes[id]; ok {
			return p.Title
		}
		return prev.Panes[id].Title
	}
	was := map[string]dock.FloatingWindow{}
	for _, fw := range prev.Floating {
		was[fw.PaneID] = fw
	}
	now := map[string]bool{}
	for _, fw := range next.Floating {
		now[fw.PaneID] = true
		p, ok := was[fw.PaneID]
		switch {
		case !ok:
			ws.logf(logInfo, "float  %s", title(fw.PaneID))
		case !p.Minimized && fw.Minimized:
			ws.logf(logInfo, "tray   %s", title(fw.PaneID))
		case p.Minimized && !fw.Minimized:
			ws.logf(logInfo, "show   %s", title(fw.PaneID))
		}
	}
	for id := range was {
		if _, alive := next.Panes[id]; alive && !now[id] {
			ws.logf(logInfo, "dock   %s", title(id))
		}
	}
	if prev.MaximizedPaneID != next.MaximizedPaneID {
		if next.MaximizedPaneID != "" {
			ws.logf(logInfo, "max    %s", title(next.MaximizedPaneID))
		} else {
			ws.logf(logInfo, "max    off")
		}
	}
	if a, b := groupCount(prev.Root), groupCount(next.Root); a != b {
		ws.logf(logInfo, "split  %d → %d groups", a, b)
	}
}

func groupCount(n *dock.Node) int {
	if n == nil {
		return 0
	}
	if n.Kind == dock.KindTabs {
		return 1
	}
	return groupCount(n.First) + groupCount(n.Second)
}

// as many hints as fit
func fitHints(hints []ui.KeyHint, avail int) []ui.KeyHint {
	used := 0
	for i, h := range hints {
		w := utf8.RuneCountInString(h.Key) + utf8.RuneCountInString(h.Label) + 3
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
	tip    string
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
	return ui.Tooltip(ui.TooltipProps{Text: p.tip, Placement: ui.PlacementBottomStart}, matrix.Row(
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
	))
}

func countLayout(l dock.Layout) (groups, floating, tray int) {
	for _, fw := range l.Floating {
		if fw.Minimized {
			tray++
		} else {
			floating++
		}
	}
	return groupCount(l.Root), floating, tray
}

func App(c *matrix.Ctx, p appProps) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)
	win := matrix.UseWindowSize(c)
	clip := matrix.UseClipboard(c)
	svc := c.Services()
	compact := win.W < 100

	wsRef := matrix.UseRef(c, (*workspace)(nil))
	if wsRef.Current == nil {
		wsRef.Current = newWorkspace(p.root)
		if svc != nil && svc.Clock() != nil {
			wsRef.Current.now = svc.Clock().Now
		}
		wsRef.Current.logf(logInfo, "root   %s", tildePath(p.root))
		wsRef.Current.logf(logInfo, "tip    right-click a file for actions · drag tabs to dock · ctrl+p opens · F1 lists every key")
	}
	ws := wsRef.Current
	bn := matrix.UseMemo(c, func() *bench { return &bench{ws: ws, mode: p.mode} }, matrix.OnMount)
	now := ws.now

	initial := matrix.UseMemo(c, func() dock.Layout { return defaultLayout(win.W, win.H, p.file) }, matrix.OnMount)
	layout, setLayout := matrix.UseState(c, initial)
	ref := matrix.UseRef(c, layout)
	ref.Current = layout
	path := matrix.UseMemo(c, func() string { return layoutFile(p.root) }, matrix.OnMount)

	saved, setSaved := matrix.UseState(c, "") // json last saved or loaded
	mark, setMark := matrix.UseState(c, "")
	toasts, setToasts := matrix.UseState(c, []ui.Toast(nil))
	toastSeq, setToastSeq := matrix.UseStateFunc(c, 0)
	helpOpen, setHelpOpen := matrix.UseState(c, false)
	paletteOpen, setPaletteOpen := matrix.UseState(c, false)
	quickOpen, setQuickOpen := matrix.UseState(c, false)
	menu, setMenu := matrix.UseState(c, menuState{})
	info, setInfo := matrix.UseState(c, infoState{})
	pending, setPending := matrix.UseState(c, (*pendingClose)(nil))
	useRev(c, ws, revBufs)

	// state setters only: safe from save goroutines
	toast := func(v ui.Variant, title, msg string) {
		setToasts([]ui.Toast{{ID: title, Title: title, Message: msg, Variant: v, OnDismiss: func() { setToasts(nil) }}})
		setToastSeq(func(n int) int { return n + 1 })
	}
	matrix.UseEffect(c, func() matrix.Cleanup {
		if toastSeq == 0 || svc == nil || svc.Clock() == nil {
			return nil
		}
		return svc.Clock().AfterFunc(2500*time.Millisecond, func() { setToasts(nil) })
	}, toastSeq)
	matrix.UseEffect(c, func() matrix.Cleanup {
		ws.indexFiles()
		return nil
	}, matrix.OnMount)
	matrix.UseInterval(c, watchEvery, ws.watch)

	dirtyList := ws.dirtyFiles()
	dirty := make(map[string]bool, len(dirtyList))
	for _, rel := range dirtyList {
		dirty[rel] = true
	}
	openFiles := map[string]bool{}
	for id := range layout.Panes {
		if rel, ok := strings.CutPrefix(id, filePrefix); ok {
			openFiles[rel] = true
		}
	}

	apply := func(next dock.Layout) {
		ref.Current = next
		setLayout(next)
	}
	commit := func(prev, next dock.Layout) {
		for _, rel := range closedFiles(prev, next) {
			ws.drop(rel)
			ws.logf(logInfo, "close  %s", rel)
		}
		logChange(ws, prev, next)
		apply(next)
	}
	// emit guards unsaved buffers and keeps marks out of the stored layout
	emit := func(next dock.Layout) {
		prev := ref.Current
		next = decorate(next, nil)
		var unsaved []string
		for _, rel := range closedFiles(prev, next) {
			if ws.isDirty(ws.peek(rel)) {
				unsaved = append(unsaved, rel)
			}
		}
		if len(unsaved) > 0 {
			setPending(&pendingClose{next: next, files: unsaved})
			return
		}
		commit(prev, next)
	}
	// saved buffers let a held close through
	matrix.UseEffect(c, func() matrix.Cleanup {
		if pending == nil || !pending.saving {
			return nil
		}
		for _, rel := range pending.files {
			if dirty[rel] {
				return nil
			}
		}
		setPending(nil)
		commit(ref.Current, pending.next)
		return nil
	}, pending, len(dirtyList))

	floatRect := func(n int) term.Rect {
		w := min(max(48, win.W/2), win.W-4)
		h := min(max(14, win.H/2), win.H-6)
		return term.Rect{X: max(0, (win.W-w)/2+(n%3)*2), Y: 1 + max(0, (win.H-2-h)/2+n%3), W: w, H: h}
	}

	keepFocus := matrix.UseRef(c, "") // explorer keeps focus when it opens files
	focusReq, setFocusReq := matrix.UseStateFunc(c, 0)
	activeID := layout.ActivePaneID
	activeRel, _ := strings.CutPrefix(activeID, filePrefix)
	if !strings.HasPrefix(activeID, filePrefix) {
		activeRel = ""
	}
	loaded := activeRel != "" && ws.peek(activeRel) != nil
	matrix.UseEffect(c, func() matrix.Cleanup {
		if keepFocus.Current == activeID {
			return nil
		}
		keepFocus.Current = ""
		if id := focusTarget(layout, ws); id != "" && svc != nil && svc.ActiveFocusID() != id {
			svc.SetFocus(id)
		}
		return nil
	}, activeID, loaded, focusReq)

	open := func(rel string, how openHow, fromTree bool) {
		l := ref.Current
		id := fileID(rel)
		ws.buffer(rel) // start reading now
		var next dock.Layout
		if _, ok := l.Panes[id]; ok {
			fid := floatOf(l, id)
			switch g := groupOf(l.Root, id); {
			case fid != "":
				next = l.RestoreFloating(fid)
			case how == openFloat:
				next = l.UndockToFloat(id, floatRect(len(l.Floating)))
			case how == openSide && g != nil && len(g.Tabs) > 1:
				next = l.MoveTab(id, g.ID, dock.ZoneRight)
			default:
				next = l.SelectTab(id)
			}
		} else {
			spec := fileSpec(rel)
			side := l.ActivePaneID
			if !strings.HasPrefix(side, filePrefix) || floatOf(l, side) != "" {
				side = ""
				if g := editorGroup(l); g != "" {
					side = groupByID(l.Root, g).Tabs[groupByID(l.Root, g).ActiveTab]
				}
			}
			switch {
			case how == openSide && side != "":
				next = l.SplitPane(side, dock.SplitHorizontal, spec, false, 0.5)
			case how == openFloat:
				next = placeFile(l, spec).UndockToFloat(id, floatRect(len(l.Floating)))
			default:
				next = placeFile(l, spec)
			}
		}
		if fromTree && next.ActivePaneID != l.ActivePaneID {
			keepFocus.Current = next.ActivePaneID
		}
		if !fromTree {
			setFocusReq(func(n int) int { return n + 1 }) // after any overlay hands focus back
		}
		emit(next)
	}
	saveFile := func(rel string) {
		b := ws.peek(rel)
		switch {
		case rel == "":
			toast(ui.VariantWarning, "Nothing to save", "The active pane is not a file")
		case b == nil || b.kind != kindText:
			toast(ui.VariantWarning, "Not a text buffer", rel)
		default:
			ws.save(rel, func(err error) {
				if err != nil {
					toast(ui.VariantDanger, "Save failed", err.Error())
					return
				}
				toast(ui.VariantSuccess, "Saved", rel)
			})
		}
	}
	saveLayout := func() {
		text := prettyLayout(ref.Current)
		err := os.MkdirAll(filepath.Dir(path), 0o755)
		if err == nil {
			err = os.WriteFile(path, []byte(text), 0o644)
		}
		if err != nil {
			toast(ui.VariantDanger, "Layout save failed", err.Error())
			return
		}
		setSaved(text)
		setMark("saved " + now().Format("15:04:05"))
		ws.logf(logOK, "layout saved  %s", tildePath(path))
		toast(ui.VariantSuccess, "Layout saved", tildePath(path))
	}
	loadLayout := func() {
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			toast(ui.VariantWarning, "No saved layout", "ctrl+w s saves this one")
			return
		}
		var l dock.Layout
		if err == nil {
			l, err = dock.DecodeLayout(data)
		}
		if err != nil {
			toast(ui.VariantDanger, "Layout load failed", err.Error())
			return
		}
		emit(l)
		setSaved(prettyLayout(decorate(l, nil)))
		setMark("loaded " + now().Format("15:04:05"))
		ws.logf(logOK, "layout loaded  %d panes", len(l.Panes))
		toast(ui.VariantSuccess, "Layout loaded", fmt.Sprintf("%d panes from %s", len(l.Panes), tildePath(path)))
	}
	resetLayout := func() {
		emit(defaultLayout(win.W, win.H, p.file))
		ws.logf(logInfo, "layout reset")
		toast(ui.VariantInfo, "Default layout", "ctrl+w o loads the saved one")
	}
	toggleFloat := func() {
		l := ref.Current
		id := l.ActivePaneID
		if fid := floatOf(l, id); fid != "" {
			emit(l.RedockFloating(fid))
			return
		}
		if meta, ok := l.Panes[id]; ok && meta.Floatable {
			emit(l.UndockToFloat(id, floatRect(len(l.Floating))))
		}
	}
	showInfo := func(rel string, at term.Rect) {
		setMenu(menuState{})
		setInfo(infoState{open: true, rel: rel, anchor: at})
	}
	copyPath := func(rel string) {
		clip.Copy(rel)
		toast(ui.VariantInfo, "Copied", rel)
	}
	bn.open = open
	bn.toast = toast
	bn.menu = func(rel string, dir bool, x, y int) { setMenu(menuState{open: true, x: x, y: y, rel: rel, dir: dir}) }

	activeOnly := func(fn func(rel string)) func() {
		return func() {
			if rel, ok := strings.CutPrefix(ref.Current.ActivePaneID, filePrefix); ok {
				fn(rel)
			}
		}
	}
	dockKeys := dock.KeymapBindings(func() dock.Layout { return ref.Current }, emit)
	for i := range dockKeys {
		switch dockKeys[i].ID {
		case "dock.maximize":
			dockKeys[i].Priority = 90
		case "dock.float":
			dockKeys[i].Priority, dockKeys[i].Run = 85, toggleFloat
		case "dock.cycle-next":
			dockKeys[i].Priority = 80
		default:
			dockKeys[i].HideFromHints = true
		}
	}
	km := keymap.UseKeymap(c, keymap.MustNewStrict(append(append([]keymap.Binding{
		{ID: "file.save", Keys: []string{"ctrl+s"}, Category: "File", Title: "Save File", ShortLabel: "Save", Priority: 100, Run: func() { saveFile(activeRel) }},
		{ID: "file.open", Keys: []string{"ctrl+p"}, Category: "File", Title: "Quick Open File", ShortLabel: "Open", Priority: 98, Run: func() { setQuickOpen(!quickOpen) }},
		{ID: "file.side", Keys: []string{"ctrl+w v"}, Category: "File", Title: "Open Active File to the Side", ShortLabel: "Side", HideFromHints: true, Run: activeOnly(func(rel string) { open(rel, openSide, false) })},
		{ID: "file.wrap", Keys: []string{"alt+z"}, Category: "File", Title: "Toggle Soft Wrap", ShortLabel: "Wrap", HideFromHints: true, Run: activeOnly(ws.toggleWrap)},
		{ID: "file.info", Keys: []string{"alt+i"}, Category: "File", Title: "File Info", ShortLabel: "Info", HideFromHints: true,
			Run: activeOnly(func(rel string) { showInfo(rel, term.Rect{X: max(0, win.W/2-28), Y: 2, W: 1, H: 1}) })},
		{ID: "file.copy", Keys: []string{"alt+c"}, Category: "File", Title: "Copy Relative Path", ShortLabel: "Copy", HideFromHints: true, Run: activeOnly(copyPath)},
	}, dockKeys...), []keymap.Binding{
		{ID: "layout.save", Keys: []string{"ctrl+w s"}, Category: "Layout", Title: "Save Layout (JSON)", ShortLabel: "Save Layout", Priority: 76, Run: saveLayout},
		{ID: "layout.load", Keys: []string{"ctrl+w o"}, Category: "Layout", Title: "Load Saved Layout", ShortLabel: "Load Layout", Priority: 75, Run: loadLayout},
		{ID: "layout.reset", Keys: []string{"ctrl+w r"}, Category: "Layout", Title: "Reset to Default Layout", ShortLabel: "Reset Layout", Priority: 74, Run: resetLayout},
		{ID: "app.help", Keys: []string{"f1", "?"}, Category: "App", Title: "Shortcuts & Mouse Help", ShortLabel: "Help", Priority: 95, Run: func() { setHelpOpen(!helpOpen) }},
		{ID: "app.palette", Keys: keymap.KeysCommandPalette(), Category: "App", Title: "Command Palette", ShortLabel: "Commands", Priority: 20, HideFromHints: true, Run: func() { setPaletteOpen(!paletteOpen) }},
		{ID: "app.quit", Keys: keymap.KeysQuitCtrl(), Category: "App", Title: "Quit", ShortLabel: "Quit", Priority: 70, Run: app.Quit},
	}...)...))

	shown := decorate(layout, dirty)
	live := prettyLayout(layout)
	groups, floating, tray := countLayout(layout)
	saveState, saveFG := "layout not saved", th.TextMuted
	switch {
	case saved == live:
		saveState, saveFG = "✓ layout "+mark, th.Success
	case saved != "":
		saveState, saveFG = "● layout changed", th.Warning
	}

	title := "◆ DOCK WORKBENCH"
	if compact {
		title = "◆"
	}
	chips := []chipProps{
		{label: "Save", keys: "ctrl+s", testID: "btn-save", tip: "Write the active file to disk", run: func() { saveFile(activeRel) }},
		{label: "Open", keys: "ctrl+p", testID: "btn-open", tip: "Quick open any file in the workspace", run: func() { setQuickOpen(true) }},
		{label: "Layout", keys: "^w s", testID: "btn-layout-save", tip: "Save this layout, open files included", run: saveLayout},
		{label: "Load", keys: "^w o", testID: "btn-layout-load", tip: "Load the saved layout", run: loadLayout},
		{label: "Reset", keys: "^w r", testID: "btn-layout-reset", tip: "Back to the default layout", run: resetLayout},
		{label: "Help", keys: "F1", testID: "btn-help", tip: "Every shortcut and mouse gesture", run: func() { setHelpOpen(true) }},
	}
	chipNodes := make([]matrix.Node, 0, len(chips))
	for _, cp := range chips {
		if compact {
			cp.keys = "" // no room for keys
		}
		chipNodes = append(chipNodes, matrix.FC(chip, cp).WithKey(cp.testID))
	}
	header := matrix.Row(
		matrix.HostProps{Style: style.Style{Height: style.Cells(1), BG: th.SurfaceElevated, Padding: style.PadXY(1, 0), Gap: 1, NoShrink: true, Overflow: style.OverflowHidden}},
		matrix.Text(title, style.Style{GradientFrom: th.GradientStart, GradientTo: th.GradientEnd, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
		matrix.Row(matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}}, chipNodes...),
		matrix.Text(saveState, style.Style{FG: saveFG, TextWrap: style.WrapNone, NoShrink: true}),
	)

	activeLabel := "▸ no pane"
	if pm, ok := shown.Panes[activeID]; ok {
		activeLabel = "▸ " + strings.TrimSpace(pm.Icon+" "+pm.Title)
		if layout.MaximizedPaneID == activeID {
			activeLabel += " ⤢"
		}
	}
	var right []matrix.Node
	if n := len(dirtyList); n > 0 {
		right = append(right, matrix.TextProps(fmt.Sprintf("● %d unsaved", n), matrix.HostProps{TestID: "unsaved", Style: style.Style{FG: th.Warning, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}}))
	}
	summary := ""
	if !compact {
		summary = fmt.Sprintf("%d groups · %d floating · %d in tray", groups, floating, tray)
		right = append(right, matrix.Text(summary, style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true}))
	}
	status := ui.StatusBar(ui.StatusBarProps{
		TestID: "status-bar",
		Left:   []matrix.Node{matrix.Text(activeLabel, style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapTruncate, MaxWidth: max(16, win.W/4)})},
		Hints:  fitHints(km.Hints(0), win.W-8-min(max(16, win.W/4), utf8.RuneCountInString(activeLabel))-utf8.RuneCountInString(summary)-14*min(1, len(dirtyList))),
		Right:  right,
	})

	var overlays []matrix.Node
	if helpOpen {
		overlays = append(overlays, helpModal(th, km, !compact, func() { setHelpOpen(false) }))
	}
	if menu.open {
		rel := menu.rel
		var items []ui.MenuItem
		if !menu.dir {
			items = append(items,
				ui.MenuItem{ID: "open", Label: "Open", Icon: "◈", Shortcut: "Enter", OnSelect: func() { open(rel, openTab, false) }},
				ui.MenuItem{ID: "side", Label: "Open to the Side", Icon: "◫", Shortcut: "^w v", OnSelect: func() { open(rel, openSide, false) }},
				ui.MenuItem{ID: "float", Label: "Open in a Window", Icon: "⧉", OnSelect: func() { open(rel, openFloat, false) }},
				ui.MenuItem{Separator: true},
			)
		}
		items = append(items,
			ui.MenuItem{ID: "copy", Label: "Copy Relative Path", Icon: "⎘", Shortcut: "alt+c", OnSelect: func() { copyPath(rel) }},
			ui.MenuItem{ID: "info", Label: "File Info…", Icon: "ℹ", Shortcut: "alt+i", OnSelect: func() { showInfo(rel, term.Rect{X: menu.x, Y: menu.y, W: 1, H: 1}) }},
		)
		if openFiles[rel] {
			items = append(items, ui.MenuItem{Separator: true}, ui.MenuItem{ID: "close", Label: "Close Tab", Icon: "×", Danger: true, Shortcut: "^w c",
				OnSelect: func() { emit(ref.Current.ClosePane(fileID(rel))) }})
		}
		overlays = append(overlays, ui.ContextMenu(ui.ContextMenuProps{
			Open: true, X: menu.x, Y: menu.y, Items: items, TestID: "explorer-menu",
			OnClose: func() { setMenu(menuState{}) },
		}))
	}
	if info.open {
		overlays = append(overlays, ui.Popover(ui.PopoverProps{
			Open:      true,
			Anchor:    info.anchor,
			Placement: ui.PlacementBottomStart,
			Title:     "File Info — " + filepath.Base(info.rel),
			Width:     style.Cells(min(64, win.W-4)),
			TestID:    "file-info-popover",
			OnClose:   func() { setInfo(infoState{}) },
		}, matrix.FC(fileInfo, info.rel)))
	}
	if quickOpen {
		overlays = append(overlays, matrix.FC(quickOpenModal, quickProps{
			onPick:  func(rel string) { setQuickOpen(false); open(rel, openTab, false) },
			onClose: func() { setQuickOpen(false) },
		}))
	}
	if pending != nil {
		pc := pending
		names := make([]string, len(pc.files))
		for i, rel := range pc.files {
			names[i] = filepath.Base(rel)
		}
		overlays = append(overlays, ui.Modal(ui.ModalProps{
			Open:    true,
			Title:   "Unsaved changes",
			Width:   style.Cells(min(60, win.W-4)),
			TestID:  "close-modal",
			OnClose: func() { setPending(nil) },
			Footer: matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1}},
				ui.Button(ui.ButtonProps{Label: "Cancel", Variant: ui.VariantGhost, TestID: "close-cancel", OnClick: func() { setPending(nil) }}),
				ui.Button(ui.ButtonProps{Label: "Discard", Variant: ui.VariantDanger, TestID: "close-discard", OnClick: func() {
					setPending(nil)
					commit(ref.Current, pc.next)
				}}),
				ui.Button(ui.ButtonProps{Label: "Save", Variant: ui.VariantPrimary, TestID: "close-save", OnClick: func() {
					for _, rel := range pc.files {
						saveFile(rel)
					}
					setPending(&pendingClose{next: pc.next, files: pc.files, saving: true})
				}}),
			),
		},
			matrix.Text(strings.Join(names, ", ")+" has unsaved edits.", style.Style{FG: th.TextPrimary, Attrs: style.AttrBold}),
			matrix.Text("Save before closing, or discard them?", style.Style{FG: th.TextSecondary}),
		))
	}
	overlays = append(overlays,
		ui.CommandPalette(ui.CommandPaletteProps{Open: paletteOpen, Commands: km.Commands(), OnClose: func() { setPaletteOpen(false) }}),
		ui.ToastStack(toasts),
	)

	return matrix.Provider(benchCtx, bn,
		matrix.Provider(viewCtx, view{live: live, saved: saved, path: tildePath(path), active: activeRel, dirty: dirty, open: openFiles},
			matrix.Col(
				matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), BG: th.Canvas}},
				append([]matrix.Node{
					header,
					matrix.Box(
						matrix.HostProps{Style: style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Overflow: style.OverflowHidden}},
						dock.Workspace(dock.WorkspaceProps{
							Layout:     shown,
							OnChange:   emit,
							RenderPane: renderPane,
							ShowMinBar: true,
						}),
					),
					status,
				}, overlays...)...,
			),
		),
	)
}

func groupByID(n *dock.Node, id string) *dock.Node {
	if n == nil {
		return nil
	}
	if n.ID == id {
		return n
	}
	if g := groupByID(n.First, id); g != nil {
		return g
	}
	return groupByID(n.Second, id)
}

type quickProps struct {
	onPick  func(rel string)
	onClose func()
}

func quickOpenModal(c *matrix.Ctx, p quickProps) matrix.Node {
	b := matrix.UseContext(c, benchCtx)
	rev := useRev(c, b.ws, revIndex)
	files, ready := b.ws.files()
	cmds := matrix.UseMemo(c, func() []ui.Command {
		out := make([]ui.Command, 0, len(files))
		for _, rel := range files {
			out = append(out, ui.Command{ID: rel, Title: rel, Run: func() { p.onPick(rel) }})
		}
		return out
	}, rev)
	title := fmt.Sprintf("Quick Open · %d files", len(files))
	if !ready {
		b.ws.indexFiles()
		title = "Quick Open · indexing…"
	} else if len(files) >= indexCap {
		title = fmt.Sprintf("Quick Open · first %d files", indexCap)
	}
	return ui.CommandPalette(ui.CommandPaletteProps{
		Open:        true,
		Commands:    cmds,
		OnClose:     p.onClose,
		Placeholder: "type to fuzzy-find a file…",
		Empty:       "No file matches",
		TestID:      "quick-open",
		Style:       style.Style{BorderTitle: title},
	})
}
