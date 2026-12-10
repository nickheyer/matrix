package main

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"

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
	return ui.Toolbar(ui.ToolbarProps{
		Left: []matrix.Node{
			matrix.Text("◆ MATRIX 3D", style.Style{GradientFrom: th.GradientStart, GradientTo: th.GradientEnd, Attrs: style.AttrBold, NoShrink: true}),
			matrix.Text(p.model.Name, style.Style{FG: th.TextPrimary, TextWrap: style.WrapTruncate}),
			busy,
		},
		Right: []matrix.Node{
			ui.Chip(ui.ChipProps{Label: "Open model", Keys: "o", TestID: "open", OnClick: p.onOpen}),
			ui.Chip(ui.ChipProps{Label: compareLabel, Keys: "c", TestID: "compare", Active: p.compare, OnClick: p.onCompare}),
			ui.Chip(ui.ChipProps{Label: "Help", Keys: "?", TestID: "help", OnClick: p.onHelp}),
		},
	})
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
			ui.Chip(ui.ChipProps{Label: "+ Open", TestID: "picker-open", OnClick: p.onOpen}),
			ui.Chip(ui.ChipProps{Label: "Rename", TestID: "picker-rename", Disabled: editable, OnClick: p.onRename}),
			ui.Chip(ui.ChipProps{Label: "Remove", TestID: "picker-remove", Disabled: editable, OnClick: p.onRemove}),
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
		methods = append(methods, ui.Chip(ui.ChipProps{
			Label: name, TestID: "method-" + strings.ToLower(shortMethod(m)), Active: m == v.method && !v.compare, Compact: v.narrow,
			Disabled: reason, OnClick: func() { v.setMethod(m) },
		}))
	}
	shadings := []matrix.Node{label("Shading")}
	for _, s := range render3d.Shadings() {
		name := shortShading(s)
		if v.narrow && s == render3d.Wireframe {
			name = "Wire"
		}
		shadings = append(shadings, ui.Chip(ui.ChipProps{
			Label: name, TestID: "shading-" + strings.ToLower(strings.ReplaceAll(shortShading(s), "+", "-")),
			Active: s == v.shading, Compact: v.narrow, OnClick: func() { v.setShading(s) },
		}))
	}
	spinLabel := "Spin"
	if !v.spin {
		spinLabel = "Spin off"
	}
	shadings = append(shadings, matrix.Spacer(),
		ui.Chip(ui.ChipProps{Label: spinLabel, TestID: "spin", Active: v.spin, Compact: v.narrow, OnClick: func() { v.setSpinning(!v.spin) }}),
		ui.Chip(ui.ChipProps{Label: v.up.String() + "-up", TestID: "up", Compact: v.narrow, OnClick: v.flipUp}),
		ui.Chip(ui.ChipProps{Label: "Reset", TestID: "reset", Compact: v.narrow, OnClick: v.reset}),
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
