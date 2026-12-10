package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/examples/3d/render3d"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

type headerProps struct {
	model     render3d.Model
	busy      int
	busyName  string
	compare   bool
	onOpen    func()
	onCompare func()
	onHelp    func()
}

func header(c *matrix.Ctx, p headerProps) matrix.Node {
	th := matrix.UseTheme(c)
	var busy matrix.Node
	if p.busy > 0 {
		label := "importing " + p.busyName
		if p.busy > 1 {
			label = fmt.Sprintf("importing %d files", p.busy)
		}
		busy = matrix.Text("⟳ "+label+"…", style.Style{FG: th.Warning, Attrs: style.AttrBold, TextWrap: style.WrapTruncate, MouseShape: style.MouseShapeProgress})
	}
	compareLabel := "Compare"
	if p.compare {
		compareLabel = "Single"
	}
	return matrix.Row(
		matrix.HostProps{Style: style.Style{Height: style.Cells(1), BG: th.SurfaceElevated, Padding: style.PadXY(1, 0), Gap: 2, NoShrink: true}},
		matrix.Text("◆ MATRIX 3D", style.Style{GradientFrom: th.GradientStart, GradientTo: th.GradientEnd, Attrs: style.AttrBold, NoShrink: true}),
		matrix.Text(p.model.Name, style.Style{FG: th.TextPrimary, TextWrap: style.WrapTruncate}),
		busy,
		matrix.Spacer(),
		matrix.FC(chip, chipProps{label: "Open model", keys: "o", testID: "open", run: p.onOpen}),
		matrix.FC(chip, chipProps{label: compareLabel, keys: "c", testID: "compare", active: p.compare, run: p.onCompare}),
		matrix.FC(chip, chipProps{label: "Help", keys: "?", testID: "help", run: p.onHelp}),
	)
}

type chipProps struct {
	label    string
	keys     string
	testID   string
	active   bool
	compact  bool
	disabled string
	run      func()
}

// clickable label, no focus stop
func chip(c *matrix.Ctx, p chipProps) matrix.Node {
	th := matrix.UseTheme(c)
	hover, setHover := matrix.UseState(c, false)
	st := style.Style{Height: style.Cells(1), Padding: style.PadXY(1, 0), Gap: 1, NoShrink: true, MouseShape: style.MouseShapePointer}
	if p.compact {
		st.Padding = style.PadXY(0, 0)
	}
	fg := th.TextSecondary
	switch {
	case p.disabled != "":
		fg, st.MouseShape = th.TextMuted, style.MouseShapeNotAllowed
	case p.active:
		fg, st.BG = th.Accent, th.AccentSubtle
	case hover:
		st.BG = th.SurfaceHover
	}
	var keys matrix.Node
	if p.keys != "" {
		keys = matrix.Text(p.keys, style.Style{FG: th.TextMuted, TextWrap: style.WrapNone, NoShrink: true})
	}
	attrs := style.AttrNone
	if p.active {
		attrs = style.AttrBold
	}
	if p.disabled != "" {
		attrs = style.AttrStrikethrough
	}
	node := matrix.Row(
		matrix.HostProps{
			TestID: p.testID,
			Style:  st,
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					if p.disabled == "" && p.run != nil {
						p.run()
					}
				},
				OnMouseEnter: func(*matrix.SyntheticMouseEvent) { setHover(true) },
				OnMouseLeave: func(*matrix.SyntheticMouseEvent) { setHover(false) },
			},
		},
		matrix.Text(p.label, style.Style{FG: fg, Attrs: attrs, TextWrap: style.WrapNone, NoShrink: true}),
		keys,
	)
	if p.disabled == "" {
		return node
	}
	return ui.Tooltip(ui.TooltipProps{Text: p.disabled, Placement: ui.PlacementTopCenter}, node)
}

type pickerProps struct {
	store    *render3d.Store
	models   []render3d.Model
	selected int
	narrow   bool
	ups      map[string]render3d.UpAxis
	onSelect func(int)
	onOpen   func()
	onRename func()
	onRemove func()
}

func picker(c *matrix.Ctx, p pickerProps) matrix.Node {
	th := matrix.UseTheme(c)
	width := 34
	if p.narrow {
		width = 26
	}
	sel := p.models[p.selected]
	editable := ""
	if sel.Builtin {
		editable = "built-in models stay as they are"
	}
	where := "in memory"
	if dir := p.store.Dir(); dir != "" {
		where = tildePath(dir)
	}
	return ui.Panel(ui.PanelProps{
		Title:    "Models",
		Subtitle: where,
		TestID:   "picker",
		Style:    style.Style{Width: style.Cells(width), NoShrink: true, FlexDirection: style.Column},
	},
		ui.VirtualList(ui.VirtualListProps{
			ItemCount:  len(p.models),
			ItemKey:    func(i int) string { return p.models[i].ID },
			RowHeight:  3,
			Selected:   p.selected,
			FocusID:    "models",
			ShowScroll: true,
			TestID:     "model-list",
			Style:      style.Style{FlexGrow: 1},
			RenderRow: func(i int, selected bool) matrix.Node {
				m := p.models[i]
				up := m.Up
				if m.Builtin {
					up = p.ups[m.ID]
				}
				return matrix.FC(modelRow, rowProps{store: p.store, model: m, up: up, selected: selected, narrow: p.narrow})
			},
			OnSelect:   p.onSelect,
			OnActivate: p.onSelect,
		}),
		matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), BG: th.SurfaceElevated, NoShrink: true}},
			matrix.FC(chip, chipProps{label: "+ Open", testID: "picker-open", run: p.onOpen}),
			matrix.FC(chip, chipProps{label: "Rename", testID: "picker-rename", disabled: editable, run: p.onRename}),
			matrix.FC(chip, chipProps{label: "Remove", testID: "picker-remove", disabled: editable, run: p.onRemove}),
		),
	)
}

type rowProps struct {
	store    *render3d.Store
	model    render3d.Model
	up       render3d.UpAxis
	selected bool
	narrow   bool
}

func modelRow(c *matrix.Ctx, p rowProps) matrix.Node {
	th := matrix.UseTheme(c)
	res := matrix.UseAsync(c, func(context.Context) (*render3d.Mesh, error) { return p.store.Mesh(p.model.ID) }, p.model.ID)
	bg, fg := style.NoColor, th.TextPrimary
	if p.selected {
		bg, fg = th.SelectionBG, th.SelectionFG
	}
	thumbW := 8
	if p.narrow {
		thumbW = 6
	}
	thumb := matrix.Node(matrix.Text(" ⋯", style.Style{Width: style.Cells(thumbW), FG: th.TextMuted, NoShrink: true}))
	if res.Data != nil {
		thumb = render3d.Viewport(render3d.ViewportProps{
			Mesh: res.Data, Up: p.up, Static: true, Cull: true, Camera: &thumbCamera,
			Style: style.Style{Width: style.Cells(thumbW), Height: style.Cells(3), NoShrink: true},
		})
	}
	tag := source(p.model)
	if !p.model.Builtin && p.model.File != "" {
		tag = p.model.File
	}
	return matrix.Row(
		matrix.HostProps{TestID: "row-" + p.model.ID, Style: style.Style{Height: style.Cells(3), BG: bg, Gap: 1}},
		thumb,
		matrix.Col(
			matrix.HostProps{Style: style.Style{FlexGrow: 1}},
			matrix.Text(p.model.Name, style.Style{FG: fg, Attrs: style.AttrBold, TextWrap: style.WrapTruncate}),
			matrix.Text(statsLine(p.model), style.Style{FG: th.TextSecondary, TextWrap: style.WrapTruncate}),
			matrix.Text(p.up.String()+"-up · "+tag, style.Style{FG: th.TextMuted, TextWrap: style.WrapTruncate}),
		),
	)
}

var thumbCamera = render3d.Camera{Yaw: 0.6, Pitch: 0.35, Distance: 2.9}

type viewState struct {
	model       render3d.Model
	mesh        *render3d.Mesh
	method      render3d.Method
	shading     render3d.Shading
	up          render3d.UpAxis
	cam         render3d.Camera
	spin        bool
	compare     bool
	statsRef    *atomic.Pointer[render3d.ViewportStats]
	caps        term.Capabilities
	narrow      bool
	setCam      func(render3d.Camera)
	setMethod   func(render3d.Method)
	setShading  func(render3d.Shading)
	setSpinning func(bool)
	flipUp      func()
	reset       func()
}

// viewport or compare grid, controls under it
func stage(c *matrix.Ctx, v viewState) matrix.Node {
	th := matrix.UseTheme(c)
	var body matrix.Node
	if v.compare {
		body = compareGrid(th, v)
	} else {
		resolved := v.method.Resolve(v.caps)
		body = pane(th, v, v.method, true, fmt.Sprintf("%s · %s · %s", v.model.Name, shortShading(v.shading), resolved), "viewport")
	}
	return matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 0}},
		body,
		controls(c, v),
		matrix.Text("drag to orbit · wheel or +/- to zoom · arrows orbit when focused · drop files here to import",
			style.Style{FG: th.TextMuted, TextWrap: style.WrapTruncate, Height: style.Cells(1), NoShrink: true}),
	)
}

func pane(th *style.Theme, v viewState, method render3d.Method, primary bool, title, id string) matrix.Node {
	spin := 0.0
	if v.spin && primary {
		spin = spinRate
	}
	var onStats func(render3d.ViewportStats)
	if primary && v.statsRef != nil {
		ref := v.statsRef
		onStats = func(st render3d.ViewportStats) {
			cp := st
			ref.Store(&cp)
		}
	}
	return matrix.Box(
		matrix.HostProps{TestID: id + "-pane", Style: style.Style{FlexGrow: 1, Border: th.BorderPreset, BorderColor: th.Border, BorderTitle: title, BG: th.Surface}},
		render3d.Viewport(render3d.ViewportProps{
			Mesh: v.mesh, Method: method, Shading: v.shading, Up: v.up, Camera: &v.cam, Spin: spin, Cull: true,
			OnCamera: v.setCam, OnStats: onStats, FocusID: id, AutoFocus: primary, TestID: id,
		}),
	)
}

func compareGrid(th *style.Theme, v viewState) matrix.Node {
	methods := []render3d.Method{render3d.MethodAuto, render3d.MethodHalfBlock, render3d.MethodQuadrant, render3d.MethodSextant, render3d.MethodBraille, render3d.MethodASCII}
	panes := make([]matrix.Node, len(methods))
	for i, m := range methods {
		title := m.String()
		if m == render3d.MethodAuto {
			title = "Auto: " + m.Resolve(v.caps).String()
		}
		panes[i] = pane(th, v, m, i == 0, title, "compare-"+strings.ToLower(shortMethod(m)))
	}
	row := func(ns ...matrix.Node) matrix.Node {
		return matrix.Row(matrix.HostProps{Style: style.Style{FlexGrow: 1}}, ns...)
	}
	return matrix.Col(matrix.HostProps{TestID: "compare-grid", Style: style.Style{FlexGrow: 1}},
		row(panes[0], panes[1], panes[2]), row(panes[3], panes[4], panes[5]))
}

func controls(c *matrix.Ctx, v viewState) matrix.Node {
	th := matrix.UseTheme(c)
	label := func(s string) matrix.Node {
		if v.narrow {
			return nil
		}
		return matrix.Text(s, style.Style{FG: th.TextMuted, Width: style.Cells(8), NoShrink: true})
	}
	methods := []matrix.Node{label("Method")}
	for _, m := range methodChoices() {
		reason := ""
		if err := m.Available(v.caps); err != nil {
			reason = strings.TrimPrefix(err.Error(), render3d.ErrMethodUnavailable.Error()+"\n")
		}
		name := m.String()
		if v.narrow {
			name = shortMethod(m)
		}
		methods = append(methods, matrix.FC(chip, chipProps{
			label: name, testID: "method-" + strings.ToLower(shortMethod(m)), active: m == v.method && !v.compare, compact: v.narrow,
			disabled: reason, run: func() { v.setMethod(m) },
		}))
	}
	shadings := []matrix.Node{label("Shading")}
	for _, s := range render3d.Shadings() {
		name := shortShading(s)
		if v.narrow && s == render3d.Wireframe {
			name = "Wire"
		}
		shadings = append(shadings, matrix.FC(chip, chipProps{
			label: name, testID: "shading-" + strings.ToLower(strings.ReplaceAll(shortShading(s), "+", "-")),
			active: s == v.shading, compact: v.narrow, run: func() { v.setShading(s) },
		}))
	}
	spinLabel := "Spin"
	if !v.spin {
		spinLabel = "Spin off"
	}
	shadings = append(shadings, matrix.Spacer(),
		matrix.FC(chip, chipProps{label: spinLabel, testID: "spin", active: v.spin, compact: v.narrow, run: func() { v.setSpinning(!v.spin) }}),
		matrix.FC(chip, chipProps{label: v.up.String() + "-up", testID: "up", compact: v.narrow, run: v.flipUp}),
		matrix.FC(chip, chipProps{label: "Reset", testID: "reset", compact: v.narrow, run: v.reset}),
	)
	gap := 0
	if v.narrow {
		gap = 1
	}
	row := func(ns ...matrix.Node) matrix.Node {
		return matrix.Row(matrix.HostProps{Style: style.Style{Height: style.Cells(1), Gap: gap, NoShrink: true, Overflow: style.OverflowHidden}}, ns...)
	}
	return matrix.Col(matrix.HostProps{TestID: "controls", Style: style.Style{NoShrink: true}}, row(methods...), row(shadings...))
}

type openProps struct {
	open     bool
	onClose  func()
	onImport func([]string)
}

func openDialog(c *matrix.Ctx, p openProps) matrix.Node {
	path, setPath := matrix.UseState(c, "")
	picked, setPicked := matrix.UseState(c, "")
	cwd := matrix.UseMemo(c, func() string {
		dir, err := os.Getwd()
		if err != nil {
			return "."
		}
		return dir
	}, matrix.OnMount)
	submit := func() {
		target := strings.TrimSpace(path)
		if target == "" {
			target = picked
		}
		if target == "" {
			return
		}
		setPath("")
		paths := droppedPaths(target)
		if len(paths) == 0 {
			paths = []string{expandHome(target)}
		}
		p.onImport(paths)
	}
	return ui.Modal(ui.ModalProps{
		Open: p.open, Title: "Open model  " + strings.Join(render3d.Extensions(), " "), Width: style.Pct(80), Height: style.Pct(90),
		OnClose: p.onClose, TestID: "open-dialog",
	},
		ui.FileBrowser(ui.FileBrowserProps{
			RootDir: cwd, Extensions: render3d.Extensions(), AutoFocus: true, FocusID: "open-files", TestID: "open-files",
			Style:    style.Style{FlexGrow: 1, MinHeight: 4},
			OnSelect: func(e ui.FileEntry) { setPicked(fileOnly(e)) },
			OnOpen: func(e ui.FileEntry) {
				if !e.IsDir {
					p.onImport([]string{e.Path})
				}
			},
		}),
		matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1, AlignItems: style.AlignCenter, NoShrink: true}},
			ui.TextInput(ui.TextInputProps{
				Value: path, Placeholder: "or type, paste or drop a path", FocusID: "open-path", TestID: "open-path",
				Style: style.Style{FlexGrow: 1}, OnChange: setPath, OnSubmit: func(string) { submit() },
			}),
			ui.Button(ui.ButtonProps{Label: "Import", Variant: ui.VariantPrimary, TestID: "open-import", Style: style.Style{AlignSelf: style.AlignCenter, HasAlignSelf: true}, OnClick: submit}),
		),
	)
}

func fileOnly(e ui.FileEntry) string {
	if e.IsDir {
		return ""
	}
	return e.Path
}

type renameProps struct {
	open     bool
	model    render3d.Model
	onClose  func()
	onRename func(string)
}

func renameDialog(c *matrix.Ctx, p renameProps) matrix.Node {
	name, setName := matrix.UseState(c, "")
	matrix.UseEffect(c, func() matrix.Cleanup {
		if p.open {
			setName(p.model.Name)
		}
		return nil
	}, p.open, p.model.ID)
	return ui.Modal(ui.ModalProps{
		Open: p.open, Title: "Rename " + p.model.Name, Width: style.Cells(50), OnClose: p.onClose, TestID: "rename-dialog",
		Footer: matrix.Row(matrix.HostProps{Style: style.Style{Gap: 2, JustifyContent: style.JustifyEnd}},
			ui.Button(ui.ButtonProps{Label: "Cancel", Variant: ui.VariantGhost, OnClick: p.onClose}),
			ui.Button(ui.ButtonProps{Label: "Rename", Variant: ui.VariantPrimary, TestID: "rename-ok", OnClick: func() { p.onRename(name) }}),
		),
	},
		ui.TextInput(ui.TextInputProps{Value: name, AutoFocus: true, FocusID: "rename-name", TestID: "rename-name", OnChange: setName, OnSubmit: p.onRename}),
	)
}

type removeProps struct {
	open     bool
	model    render3d.Model
	onClose  func()
	onRemove func()
}

func removeDialog(c *matrix.Ctx, p removeProps) matrix.Node {
	th := matrix.UseTheme(c)
	return ui.Modal(ui.ModalProps{
		Open: p.open, Title: "Remove model", Width: style.Cells(52), OnClose: p.onClose, TestID: "remove-dialog",
		Footer: matrix.Row(matrix.HostProps{Style: style.Style{Gap: 2, JustifyContent: style.JustifyEnd}},
			ui.Button(ui.ButtonProps{Label: "Cancel", Variant: ui.VariantGhost, FocusID: "remove-cancel", OnClick: p.onClose}),
			ui.Button(ui.ButtonProps{Label: "Remove", Variant: ui.VariantDanger, TestID: "remove-ok", OnClick: p.onRemove}),
		),
	},
		matrix.Text(fmt.Sprintf("Remove %q from the library? Its stored copy is deleted; the original file stays.", p.model.Name),
			style.Style{FG: th.TextPrimary}),
	)
}

// as many hints as fit
func fitHints(hints []ui.KeyHint, avail int) []ui.KeyHint {
	used := 0
	for i, h := range hints {
		w := utf8.RuneCountInString(h.Key) + utf8.RuneCountInString(h.Label) + 3
		if i > 0 {
			w += 2 // gap between hints
		}
		if used+w > avail {
			return hints[:i]
		}
		used += w
	}
	return hints
}
