package main

import (
	"fmt"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/graphics/render3d"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

func studio3dView(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	meshes := matrix.UseMemo(c, render3d.Builtins, matrix.OnMount)
	meshIdx, setMeshIdx := matrix.UseState(c, 0)
	methodIdx, setMethodIdx := matrix.UseState(c, 0)
	shadingIdx, setShadingIdx := matrix.UseState(c, 0)
	spin, setSpin := matrix.UseState(c, true)
	stats, setStats := matrix.UseState(c, render3d.ViewportStats{})

	methods := []render3d.Method{
		render3d.MethodAuto,
		render3d.MethodHalfBlock,
		render3d.MethodQuadrant,
		render3d.MethodSextant,
		render3d.MethodBraille,
		render3d.MethodASCII,
	}
	shadings := render3d.Shadings()

	modelOpts := make([]ui.SegmentedOption, len(meshes))
	for i, m := range meshes {
		modelOpts[i] = ui.SegmentedOption{ID: fmt.Sprintf("%d", i), Label: m.Name}
	}
	methodOpts := make([]ui.SegmentedOption, len(methods))
	for i, m := range methods {
		methodOpts[i] = ui.SegmentedOption{ID: fmt.Sprintf("%d", i), Label: m.String()}
	}
	shadeOpts := make([]ui.SegmentedOption, len(shadings))
	for i, s := range shadings {
		shadeOpts[i] = ui.SegmentedOption{ID: fmt.Sprintf("%d", i), Label: s.String()}
	}

	spinSpeed := 0.0
	if spin {
		spinSpeed = 0.7
	}

	controls := matrix.Row(
		matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter, NoShrink: true}},
		ui.Segmented(ui.SegmentedProps{
			Options:  modelOpts,
			Selected: meshIdx,
			OnChange: setMeshIdx,
		}),
		ui.Segmented(ui.SegmentedProps{
			Options:  methodOpts,
			Selected: methodIdx,
			OnChange: setMethodIdx,
		}),
		ui.Segmented(ui.SegmentedProps{
			Options:  shadeOpts,
			Selected: shadingIdx,
			OnChange: setShadingIdx,
		}),
		ui.Toggle(ui.ToggleProps{Label: "Spin", Value: spin, OnChange: setSpin}),
	)

	curMesh := meshes[meshIdx%len(meshes)]
	status := matrix.Text(
		fmt.Sprintf("%s · %s · %s · Drag to orbit, wheel/+/- zoom, r reset", curMesh.Name, stats.Method, shadings[shadingIdx]),
		style.Style{FG: th.TextMuted, NoShrink: true},
	)

	return matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 1, Padding: style.Pad(1)}},
		controls,
		render3d.Viewport(render3d.ViewportProps{
			Mesh:      curMesh,
			Method:    methods[methodIdx%len(methods)],
			Shading:   shadings[shadingIdx%len(shadings)],
			Spin:      spinSpeed,
			AutoFocus: true,
			OnStats:   setStats,
			Style:     style.Style{FlexGrow: 1},
		}),
		status,
	)
}
