package main

import (
	"fmt"
	"math"
	"os"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/anim"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

type meshKind uint8

const (
	meshTorus meshKind = iota
	meshCube
	meshOctahedron
)

func (m meshKind) Name() string {
	switch m {
	case meshTorus:
		return "Torus"
	case meshCube:
		return "Cube"
	case meshOctahedron:
		return "Octahedron"
	default:
		return "Torus"
	}
}

type vec3 struct{ x, y, z float64 }
type edge struct{ a, b int }

var brailleBits = [4][2]rune{
	{0x01, 0x08},
	{0x02, 0x10},
	{0x04, 0x20},
	{0x40, 0x80},
}

func main() {
	if err := matrix.RunWith(App,
		matrix.WithTitle("Matrix 3D Braille Renderer"),
		matrix.WithTheme(&style.TokyoNight),
		devtools.Option(),
	); err != nil {
		fmt.Fprintf(os.Stderr, "matrix error: %v\n", err)
		os.Exit(1)
	}
}

type rotState struct {
	ax, ay float64
}

type dragOrbit struct {
	active bool
	lastX  int
	lastY  int
}

// App renders a real-time 3D software engine into a 2x4 sub-cell Braille Canvas with
// spring camera zoom, mouse-drag orbit, and keymap controls.
func App(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)

	mesh, setMesh := matrix.UseState(c, meshTorus)
	wireframe, setWireframe := matrix.UseState(c, true)
	spinning, setSpinning := matrix.UseState(c, true)
	targetZoom, setTargetZoom := matrix.UseState(c, 1.0)
	rot, setRot := matrix.UseStateFunc(c, rotState{ax: 0.55, ay: 0.35})
	drag, setDrag := matrix.UseState(c, dragOrbit{})

	zoom := matrix.UseSpring(c, targetZoom, anim.SpringSmooth)

	spinInterval := 16 * time.Millisecond
	if !spinning || drag.active {
		spinInterval = 0
	}
	matrix.UseInterval(c, spinInterval, func() {
		setRot(func(r rotState) rotState {
			return rotState{ax: r.ax + 0.024, ay: r.ay + 0.038}
		})
	})

	zoomIn := func() { setTargetZoom(min(2.0, targetZoom+0.2)) }
	zoomOut := func() { setTargetZoom(max(0.4, targetZoom-0.2)) }
	resetCam := func() {
		setTargetZoom(1.0)
		setRot(func(rotState) rotState { return rotState{ax: 0.55, ay: 0.35} })
	}

	reg := keymap.MustNewStrict(
		keymap.Binding{ID: "mesh-torus", Keys: []string{"1"}, Category: "Mesh", Title: "Torus", ShortLabel: "Torus", Priority: 90, Run: func() { setMesh(meshTorus) }},
		keymap.Binding{ID: "mesh-cube", Keys: []string{"2"}, Category: "Mesh", Title: "Cube", ShortLabel: "Cube", Priority: 85, Run: func() { setMesh(meshCube) }},
		keymap.Binding{ID: "mesh-octa", Keys: []string{"3"}, Category: "Mesh", Title: "Octahedron", ShortLabel: "Octa", Priority: 80, Run: func() { setMesh(meshOctahedron) }},
		keymap.Binding{ID: "spin", Keys: []string{"space"}, Category: "Camera", Title: "Pause / Resume Spin", ShortLabel: "Spin", Priority: 75, Run: func() { setSpinning(!spinning) }},
		keymap.Binding{ID: "wire", Keys: []string{"w"}, Category: "Render", Title: "Toggle Wireframe / Point Cloud", ShortLabel: "Mode", Priority: 70, Run: func() { setWireframe(!wireframe) }},
		keymap.Binding{ID: "zoom-in", Keys: []string{"+", "="}, Category: "Camera", Title: "Zoom In (Spring)", ShortLabel: "Zoom+", Priority: 65, Run: zoomIn},
		keymap.Binding{ID: "zoom-out", Keys: []string{"-"}, Category: "Camera", Title: "Zoom Out (Spring)", ShortLabel: "Zoom-", Priority: 60, Run: zoomOut},
		keymap.Binding{ID: "reset", Keys: []string{"r"}, Category: "Camera", Title: "Reset Camera", ShortLabel: "Reset", Priority: 50, Run: resetCam},
		keymap.Binding{ID: "quit", Keys: []string{"q", "ctrl+q"}, Category: "App", Title: "Quit", ShortLabel: "Quit", Priority: 10, Run: app.Quit},
	)
	km := keymap.UseKeymap(c, reg)

	modeLabel := "WIREFRAME"
	if !wireframe {
		modeLabel = "POINTS"
	}

	viewport := matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		renderMesh3D(buf, r, mesh, wireframe, rot.ax, rot.ay, zoom, th)
	}, matrix.HostProps{
		TestID: "viewport-3d",
		Style: style.Style{
			FlexGrow:    1,
			Border:      th.BorderPreset,
			BorderColor: th.Border,
			BorderTitle: fmt.Sprintf("%s • %s • Zoom %.2fx (drag to orbit)", mesh.Name(), modeLabel, zoom),
			BG:          th.Surface,
		},
		Handlers: matrix.EventHandlers{
			OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
				if ev.Button == term.MouseLeft {
					setDrag(dragOrbit{active: true, lastX: ev.X, lastY: ev.Y})
				}
			},
			OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
				if drag.active && ev.Action == term.MouseDrag {
					dx := ev.X - drag.lastX
					dy := ev.Y - drag.lastY
					setDrag(dragOrbit{active: true, lastX: ev.X, lastY: ev.Y})
					setRot(func(r rotState) rotState {
						return rotState{ax: r.ax + float64(dy)*0.08, ay: r.ay + float64(dx)*0.08}
					})
				}
			},
			OnMouseUp: func(_ *matrix.SyntheticMouseEvent) {
				if drag.active {
					setDrag(dragOrbit{})
				}
			},
			OnWheel: func(ev *matrix.SyntheticMouseEvent) {
				if ev.Action == term.MouseWheelUp {
					zoomIn()
				} else if ev.Action == term.MouseWheelDown {
					zoomOut()
				}
			},
		},
	})

	return matrix.Col(
		matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), BG: th.Canvas}},
		matrix.Row(
			matrix.HostProps{
				Style: style.Style{
					Height:         style.Cells(1),
					BG:             th.SurfaceElevated,
					Padding:        style.PadXY(1, 0),
					JustifyContent: style.JustifySpaceBetween,
					NoShrink:       true,
				},
			},
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 1}},
				matrix.Text("◆ MATRIX 3D BRAILLE RENDERER", style.Style{
					GradientFrom: th.GradientStart,
					GradientTo:   th.GradientEnd,
					Attrs:        style.AttrBold,
				}),
				ui.Badge(ui.BadgeProps{Label: mesh.Name(), Variant: ui.VariantPrimary}),
				ui.Badge(ui.BadgeProps{Label: modeLabel, Variant: ui.VariantInfo}),
			),
			matrix.Text(fmt.Sprintf("rot=(%.2f, %.2f) zoom=%.2fx", rot.ax, rot.ay, zoom), style.Style{FG: th.TextMuted}),
		),
		matrix.Box(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Padding: style.PadXY(1, 0), Overflow: style.OverflowHidden}},
			viewport,
		),
		ui.StatusBar(ui.StatusBarProps{
			Left: []matrix.Node{
				ui.Badge(ui.BadgeProps{
					Label: func() string {
						if spinning {
							return "60Hz SPIN"
						}
						return "PAUSED"
					}(),
					Variant: func() ui.Variant {
						if spinning {
							return ui.VariantSuccess
						}
						return ui.VariantWarning
					}(),
				}),
			},
			Hints: km.Hints(7),
		}),
	)
}

func renderMesh3D(buf *term.Buffer, r term.Rect, kind meshKind, wireframe bool, ax, ay, zoom float64, th *style.Theme) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	pixW := r.W * 2
	pixH := r.H * 4
	nCells := r.W * r.H
	masks := make([]rune, nCells)
	zbuf := make([]float64, nCells)
	for i := range zbuf {
		zbuf[i] = -1e9
	}

	sinX, cosX := math.Sin(ax), math.Cos(ax)
	sinY, cosY := math.Sin(ay), math.Cos(ay)
	scale := float64(min(pixW, pixH)) * 0.42 * zoom
	cx := float64(pixW) / 2.0
	cy := float64(pixH) / 2.0

	plot := func(px, py int, z float64) {
		if px < 0 || px >= pixW || py < 0 || py >= pixH {
			return
		}
		cellIdx := (py/4)*r.W + (px / 2)
		masks[cellIdx] |= brailleBits[py%4][px%2]
		if z > zbuf[cellIdx] {
			zbuf[cellIdx] = z
		}
	}

	drawLine := func(x0, y0 int, z0 float64, x1, y1 int, z1 float64) {
		dx := absInt(x1 - x0)
		dy := absInt(y1 - y0)
		sx := 1
		if x0 > x1 {
			sx = -1
		}
		sy := 1
		if y0 > y1 {
			sy = -1
		}
		steps := max(dx, dy)
		err := dx - dy
		for i := 0; ; i++ {
			t := 0.0
			if steps > 0 {
				t = float64(i) / float64(steps)
			}
			plot(x0, y0, z0+(z1-z0)*t)
			if x0 == x1 && y0 == y1 {
				break
			}
			e2 := 2 * err
			if e2 > -dy {
				err -= dy
				x0 += sx
			}
			if e2 < dx {
				err += dx
				y0 += sy
			}
		}
	}

	project := func(p vec3) (int, int, float64) {
		// Rotate around Y then X.
		x1 := p.x*cosY + p.z*sinY
		z1 := -p.x*sinY + p.z*cosY
		y2 := p.y*cosX - z1*sinX
		z2 := p.y*sinX + z1*cosX

		const camDist = 3.8
		persp := camDist / (camDist - z2)
		sx := int(math.Round(cx + x1*persp*scale))
		sy := int(math.Round(cy - y2*persp*scale))
		return sx, sy, z2
	}

	switch kind {
	case meshTorus:
		const (
			R     = 1.05
			rTube = 0.42
			uSegs = 28
			vSegs = 14
		)
		pts := make([][3]float64, uSegs*vSegs)
		projX := make([]int, uSegs*vSegs)
		projY := make([]int, uSegs*vSegs)
		projZ := make([]float64, uSegs*vSegs)
		for u := 0; u < uSegs; u++ {
			theta := float64(u) * 2 * math.Pi / uSegs
			ct, st := math.Cos(theta), math.Sin(theta)
			for v := 0; v < vSegs; v++ {
				phi := float64(v) * 2 * math.Pi / vSegs
				cp, sp := math.Cos(phi), math.Sin(phi)
				idx := u*vSegs + v
				p := vec3{
					x: (R + rTube*cp) * ct,
					y: rTube * sp,
					z: (R + rTube*cp) * st,
				}
				pts[idx] = [3]float64{p.x, p.y, p.z}
				projX[idx], projY[idx], projZ[idx] = project(p)
			}
		}
		for u := 0; u < uSegs; u++ {
			un := (u + 1) % uSegs
			for v := 0; v < vSegs; v++ {
				vn := (v + 1) % vSegs
				i0 := u*vSegs + v
				if wireframe {
					if u%2 == 0 {
						i1 := u*vSegs + vn
						drawLine(projX[i0], projY[i0], projZ[i0], projX[i1], projY[i1], projZ[i1])
					}
					if v%2 == 0 {
						i2 := un*vSegs + v
						drawLine(projX[i0], projY[i0], projZ[i0], projX[i2], projY[i2], projZ[i2])
					}
				} else {
					plot(projX[i0], projY[i0], projZ[i0])
				}
			}
		}

	case meshCube:
		verts := []vec3{
			{-1, -1, -1}, {1, -1, -1}, {1, 1, -1}, {-1, 1, -1},
			{-1, -1, 1}, {1, -1, 1}, {1, 1, 1}, {-1, 1, 1},
		}
		edges := []edge{
			{0, 1}, {1, 2}, {2, 3}, {3, 0},
			{4, 5}, {5, 6}, {6, 7}, {7, 4},
			{0, 4}, {1, 5}, {2, 6}, {3, 7},
		}
		px := make([]int, len(verts))
		py := make([]int, len(verts))
		pz := make([]float64, len(verts))
		for i, v := range verts {
			px[i], py[i], pz[i] = project(v)
		}
		for _, e := range edges {
			if wireframe {
				drawLine(px[e.a], py[e.a], pz[e.a], px[e.b], py[e.b], pz[e.b])
			} else {
				for s := 0; s <= 12; s++ {
					t := float64(s) / 12.0
					p := vec3{
						x: verts[e.a].x + (verts[e.b].x-verts[e.a].x)*t,
						y: verts[e.a].y + (verts[e.b].y-verts[e.a].y)*t,
						z: verts[e.a].z + (verts[e.b].z-verts[e.a].z)*t,
					}
					x, y, z := project(p)
					plot(x, y, z)
				}
			}
		}

	case meshOctahedron:
		verts := []vec3{
			{0, 1.35, 0}, {0, -1.35, 0},
			{1.2, 0, 0}, {-1.2, 0, 0},
			{0, 0, 1.2}, {0, 0, -1.2},
		}
		edges := []edge{
			{0, 2}, {0, 3}, {0, 4}, {0, 5},
			{1, 2}, {1, 3}, {1, 4}, {1, 5},
			{2, 4}, {4, 3}, {3, 5}, {5, 2},
		}
		px := make([]int, len(verts))
		py := make([]int, len(verts))
		pz := make([]float64, len(verts))
		for i, v := range verts {
			px[i], py[i], pz[i] = project(v)
		}
		for _, e := range edges {
			if wireframe {
				drawLine(px[e.a], py[e.a], pz[e.a], px[e.b], py[e.b], pz[e.b])
			} else {
				for s := 0; s <= 10; s++ {
					t := float64(s) / 10.0
					p := vec3{
						x: verts[e.a].x + (verts[e.b].x-verts[e.a].x)*t,
						y: verts[e.a].y + (verts[e.b].y-verts[e.a].y)*t,
						z: verts[e.a].z + (verts[e.b].z-verts[e.a].z)*t,
					}
					x, y, z := project(p)
					plot(x, y, z)
				}
			}
		}
	}

	// Flush Braille bitmasks into term.Buffer with TrueColor depth shading.
	for cyCell := 0; cyCell < r.H; cyCell++ {
		for cxCell := 0; cxCell < r.W; cxCell++ {
			idx := cyCell*r.W + cxCell
			if masks[idx] == 0 {
				continue
			}
			// Normalize depth z in roughly [-1.5, +1.5] -> [0, 1] for smooth gradient shading.
			shade := anim.Clamp((zbuf[idx]+1.5)/3.0, 0, 1)
			fg := th.GradientStart.Lerp(th.GradientEnd, shade)
			attrs := style.AttrNone
			if shade > 0.72 {
				attrs = style.AttrBold
			} else if shade < 0.25 {
				attrs = style.AttrDim
			}
			buf.SetCell(r.X+cxCell, r.Y+cyCell, term.Cell{
				Rune:  0x2800 | masks[idx],
				Width: 1,
				FG:    fg,
				Attrs: attrs,
			})
		}
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
