// Command pixel-canvas renders a 60fps animated PixelCanvas (GraphicsAuto: Kitty -> Sixel -> HalfBlock)
// with a toggleable, draggable translucent Portal inspector overlay demonstrating automatic
// 4-piece native image occlusion, zero-React-rerender UseFrame animation, full 1:1 subpixel plasma,
// an interactive 4,096-triangle Z-buffered 3D Torus mesh, and live FrameStats telemetry.
package main

import (
	"fmt"
	"log"
	"math"
	"sync"
	"sync/atomic"
	"time"

	ui "github.com/nickheyer/matrix"
)

var modes = []ui.GraphicsMode{
	ui.GraphicsAuto,
	ui.GraphicsHalfBlock,
	ui.GraphicsQuadrant,
	ui.GraphicsSextant,
	ui.GraphicsBraille,
	ui.GraphicsASCII,
}

var sceneNames = []string{
	"OKLCH Plasma",
	"3D Torus (4,096 tris)",
}

var qualities = []ui.BlitQuality{
	ui.BlitAuto,
	ui.BlitCompact,
	ui.BlitBalanced,
	ui.BlitExact,
}

const (
	plasmaLightBands = 32
	plasmaHueSteps   = 360
	overlayWidth     = 54
)

// Precomputed OKLCH lookup tables so the 60fps 1:1 subpixel plasma loop performs O(1) array lookups
// instead of computing OKLCH -> sRGB conversions per pixel every frame.
var (
	plasmaLUT [plasmaLightBands][plasmaHueSteps]ui.Color
	orbLUT    [plasmaHueSteps]ui.Color
)

func init() {
	for li := range plasmaLightBands {
		light := 0.24 + 0.14*float64(li)/float64(plasmaLightBands-1)
		for hi := range plasmaHueSteps {
			plasmaLUT[li][hi] = ui.OKLCH(light, 0.11, float64(hi))
		}
	}
	for hi := range plasmaHueSteps {
		orbLUT[hi] = ui.OKLCH(0.86, 0.18, float64(hi))
	}
}

type telemetrySnapshot struct {
	stats      ui.FrameStats
	fps        float64
	frameCount uint64
	maxRTT     time.Duration
	skipped    uint64
}

type frameTelemetry struct {
	mu           sync.Mutex
	latest       ui.FrameStats
	fps          float64
	windowStart  time.Time
	windowFrames int
	windowMaxRTT time.Duration
	lastMaxRTT   time.Duration
	totalFrames  uint64
	totalSkipped uint64
}

func (ft *frameTelemetry) Record(stats ui.FrameStats) {
	now := time.Now()
	ft.mu.Lock()
	ft.latest = stats
	ft.totalFrames++
	ft.totalSkipped += uint64(max(0, stats.SkippedFrames))
	if stats.TerminalRTT > ft.windowMaxRTT {
		ft.windowMaxRTT = stats.TerminalRTT
	}
	if ft.windowStart.IsZero() {
		ft.windowStart = now
		ft.windowFrames = 0
	} else {
		ft.windowFrames++
		if elapsed := now.Sub(ft.windowStart); elapsed >= 250*time.Millisecond {
			instantFPS := float64(ft.windowFrames) / elapsed.Seconds()
			if ft.fps == 0 {
				ft.fps = instantFPS
			} else {
				ft.fps = ft.fps*0.6 + instantFPS*0.4
			}
			ft.lastMaxRTT = ft.windowMaxRTT
			ft.windowMaxRTT = 0
			ft.windowStart = now
			ft.windowFrames = 0
		}
	}
	ft.mu.Unlock()
}

func (ft *frameTelemetry) Snapshot(animFrames uint64) telemetrySnapshot {
	ft.mu.Lock()
	maxRTT := max(ft.lastMaxRTT, ft.windowMaxRTT)
	snap := telemetrySnapshot{
		stats:      ft.latest,
		fps:        ft.fps,
		frameCount: animFrames,
		maxRTT:     maxRTT,
		skipped:    ft.totalSkipped,
	}
	if snap.frameCount == 0 {
		snap.frameCount = ft.totalFrames
	}
	ft.mu.Unlock()
	return snap
}

var liveTelemetry frameTelemetry

type vec3 struct {
	x, y, z float32
}

type triIdx struct {
	a, b, c int32
}

type torusRenderer struct {
	verts []vec3
	norms []vec3
	tris  []triIdx
	projX []float32
	projY []float32
	projZ []float32
	rotN  []vec3
	zbuf  []float32
	bgR   uint8
	bgG   uint8
	bgB   uint8
}

func newTorusRenderer() *torusRenderer {
	const (
		segU      = 64
		segV      = 32
		majorR    = 1.15
		minorR    = 0.44
		vertCount = segU * segV
		triCount  = segU * segV * 2 // 4,096 triangles
	)
	verts := make([]vec3, vertCount)
	norms := make([]vec3, vertCount)
	tris := make([]triIdx, 0, triCount)

	for u := range segU {
		theta := float64(u) * (2 * math.Pi / segU)
		ct, st := math.Cos(theta), math.Sin(theta)
		for v := range segV {
			phi := float64(v) * (2 * math.Pi / segV)
			cp, sp := math.Cos(phi), math.Sin(phi)
			r := majorR + minorR*cp
			idx := u*segV + v
			verts[idx] = vec3{
				x: float32(r * ct),
				y: float32(minorR * sp),
				z: float32(r * st),
			}
			norms[idx] = vec3{
				x: float32(cp * ct),
				y: float32(sp),
				z: float32(cp * st),
			}
		}
	}

	for u := range segU {
		un := (u + 1) % segU
		for v := range segV {
			vn := (v + 1) % segV
			i00 := int32(u*segV + v)
			i10 := int32(un*segV + v)
			i01 := int32(u*segV + vn)
			i11 := int32(un*segV + vn)
			// Outward-facing winding (screen-space area > 0 for front faces).
			tris = append(tris,
				triIdx{a: i00, b: i11, c: i10},
				triIdx{a: i00, b: i01, c: i11},
			)
		}
	}

	return &torusRenderer{
		verts: verts,
		norms: norms,
		tris:  tris,
		projX: make([]float32, vertCount),
		projY: make([]float32, vertCount),
		projZ: make([]float32, vertCount),
		rotN:  make([]vec3, vertCount),
		bgR:   12,
		bgG:   15,
		bgB:   26,
	}
}

func (tr *torusRenderer) draw(pb *ui.PixelBuffer, angle float64) {
	w, h := pb.Width, pb.Height
	if w <= 0 || h <= 0 {
		return
	}
	pb.Clear(ui.RGB(tr.bgR, tr.bgG, tr.bgB))

	need := w * h
	if cap(tr.zbuf) < need {
		tr.zbuf = make([]float32, need)
	}
	zbuf := tr.zbuf[:need]
	for i := range zbuf {
		zbuf[i] = 1e9
	}

	yaw := angle
	pitch := angle*0.63 + 0.45
	roll := angle * 0.31
	cy, sy := float32(math.Cos(yaw)), float32(math.Sin(yaw))
	cp, sp := float32(math.Cos(pitch)), float32(math.Sin(pitch))
	cr, sr := float32(math.Cos(roll)), float32(math.Sin(roll))

	// Combined rotation matrix R = Rz(roll) * Rx(pitch) * Ry(yaw).
	r00 := cr*cy - sr*sp*sy
	r01 := -sr * cp
	r02 := cr*sy + sr*sp*cy
	r10 := sr*cy + cr*sp*sy
	r11 := cr * cp
	r12 := sr*sy - cr*sp*cy
	r20 := -cp * sy
	r21 := sp
	r22 := cp * cy

	halfW := float32(w) * 0.5
	halfH := float32(h) * 0.5
	scale := float32(min(w, h)) * 0.85
	const camDist = float32(3.6)

	for i, v := range tr.verts {
		rx := r00*v.x + r01*v.y + r02*v.z
		ry := r10*v.x + r11*v.y + r12*v.z
		rz := r20*v.x + r21*v.y + r22*v.z + camDist
		invZ := float32(1.0) / rz
		tr.projX[i] = halfW + rx*scale*invZ
		tr.projY[i] = halfH - ry*scale*invZ
		tr.projZ[i] = rz

		n := tr.norms[i]
		tr.rotN[i] = vec3{
			x: r00*n.x + r01*n.y + r02*n.z,
			y: r10*n.x + r11*n.y + r12*n.z,
			z: r20*n.x + r21*n.y + r22*n.z,
		}
	}

	// Normalized directional key light, cool rim fill light, and half-vector for Blinn-Phong specular.
	const (
		lx, ly, lz    = float32(0.55), float32(0.62), float32(-0.56)
		rx2, ry2, rz2 = float32(-0.60), float32(-0.35), float32(-0.72)
		hx, hy, hz    = float32(0.32), float32(0.36), float32(-0.87)
	)
	pix := pb.Pix
	stride := w * 4

	for _, t := range tr.tris {
		x0, y0, z0 := tr.projX[t.a], tr.projY[t.a], tr.projZ[t.a]
		x1, y1, z1 := tr.projX[t.b], tr.projY[t.b], tr.projZ[t.b]
		x2, y2, z2 := tr.projX[t.c], tr.projY[t.c], tr.projZ[t.c]

		area := (x1-x0)*(y2-y0) - (y1-y0)*(x2-x0)
		if area <= 0 {
			continue
		}

		minXf := min(x0, min(x1, x2))
		maxXf := max(x0, max(x1, x2))
		minYf := min(y0, min(y1, y2))
		maxYf := max(y0, max(y1, y2))
		minX := max(0, int(minXf))
		maxX := min(w-1, int(maxXf)+1)
		minY := max(0, int(minYf))
		maxY := min(h-1, int(maxYf)+1)
		if minX > maxX || minY > maxY {
			continue
		}

		// Face normal from averaged vertex normals for smooth Blinn-Phong shading.
		na, nb, nc := tr.rotN[t.a], tr.rotN[t.b], tr.rotN[t.c]
		nx := (na.x + nb.x + nc.x) * (1.0 / 3.0)
		ny := (na.y + nb.y + nc.y) * (1.0 / 3.0)
		nz := (na.z + nb.z + nc.z) * (1.0 / 3.0)

		diff := nx*lx + ny*ly + nz*lz
		if diff < 0 {
			diff = 0
		}
		fill := nx*rx2 + ny*ry2 + nz*rz2
		if fill < 0 {
			fill = 0
		}
		specDot := nx*hx + ny*hy + nz*hz
		var spec float32
		if specDot > 0 {
			s2 := specDot * specDot
			s4 := s2 * s2
			spec = s4 * s4 * 0.78
		}

		// Iridescent teal-to-violet base albedo with warm key, cool fill, and specular highlight.
		tint := 0.5 + 0.5*ny
		baseR := 56 + 130*tint
		baseG := 138 + 72*(1-tint)
		baseB := 232 - 40*tint
		lit := float32(0.16) + diff*0.84
		cr := clampU8(baseR*lit + 28*fill + 255*spec)
		cg := clampU8(baseG*lit + 54*fill + 245*spec)
		cb := clampU8(baseB*lit + 96*fill + 235*spec)

		invArea := float32(1.0) / area
		// Hoist incremental barycentric edge derivatives across scanlines.
		dw0dx := (y1 - y2) * invArea
		dw0dy := (x2 - x1) * invArea
		dw1dx := (y2 - y0) * invArea
		dw1dy := (x0 - x2) * invArea
		fx0 := float32(minX) + 0.5
		fy0 := float32(minY) + 0.5
		w0Row := ((x1-fx0)*(y2-fy0) - (y1-fy0)*(x2-fx0)) * invArea
		w1Row := ((x2-fx0)*(y0-fy0) - (y2-fy0)*(x0-fx0)) * invArea

		for py := minY; py <= maxY; py++ {
			w0 := w0Row
			w1 := w1Row
			rowZ := py * w
			rowP := py * stride
			for px := minX; px <= maxX; px++ {
				if w0 >= 0 && w1 >= 0 && w0+w1 <= 1 {
					w2 := 1 - w0 - w1
					z := w0*z0 + w1*z1 + w2*z2
					zi := rowZ + px
					if z < zbuf[zi] {
						zbuf[zi] = z
						off := rowP + px*4
						pix[off] = cr
						pix[off+1] = cg
						pix[off+2] = cb
						pix[off+3] = 255
					}
				}
				w0 += dw0dx
				w1 += dw1dx
			}
			w0Row += dw0dy
			w1Row += dw1dy
		}
	}
}

func clampU8(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v)
}

func drawPlasmaScene(pb *ui.PixelBuffer, t float64) {
	w, h := pb.Width, pb.Height
	if w <= 0 || h <= 0 {
		return
	}
	invW := 1.0 / float64(max(1, w))
	invH := 1.0 / float64(max(1, h))
	hueShift := 230.0 + t*22.0
	pix := pb.Pix
	stride := w * 4

	// Full 1:1 subpixel OKLCH plasma field using precomputed LUT and direct pixel writes.
	for y := range h {
		fy := float64(y) * invH
		cosY := math.Cos(fy*5.0 - t*0.8)
		rowOff := y * stride
		for x := range w {
			fx := float64(x) * invW
			v := math.Sin(fx*6.0+t) + cosY + math.Sin((fx+fy)*4.5+t*0.6)
			hi := int(hueShift+v*48.0) % plasmaHueSteps
			if hi < 0 {
				hi += plasmaHueSteps
			}
			li := int((0.5 + 0.5*math.Sin(v)) * float64(plasmaLightBands-1))
			if li < 0 {
				li = 0
			} else if li >= plasmaLightBands {
				li = plasmaLightBands - 1
			}
			col := plasmaLUT[li][hi]
			off := rowOff + x*4
			pix[off] = col.R
			pix[off+1] = col.G
			pix[off+2] = col.B
			pix[off+3] = 255
		}
	}

	// Anti-aliased orbiting vector rings & nodes.
	cx, cy := float64(w)*0.5, float64(h)*0.5
	rx, ry := float64(w)*0.32, float64(h)*0.34
	pb.DrawCircle(int(cx), int(cy), int(min(rx, ry)*0.65), ui.RGBA(255, 255, 255, 90))

	var pts [5][2]float64
	for i := range pts {
		ang := t*1.1 + float64(i)*(2*math.Pi/5)
		pts[i] = [2]float64{
			cx + math.Cos(ang)*rx,
			cy + math.Sin(ang*1.3)*ry,
		}
	}
	for i := range pts {
		next := pts[(i+2)%len(pts)]
		pb.DrawLineAA(pts[i][0], pts[i][1], next[0], next[1], orbLUT[(i*72)%plasmaHueSteps])
	}
	radius := max(2, min(w, h)/28)
	for i, p := range pts {
		hi := int(float64(i*72)+t*40.0) % plasmaHueSteps
		if hi < 0 {
			hi += plasmaHueSteps
		}
		pb.FillCircle(int(p[0]), int(p[1]), radius, orbLUT[hi])
	}
}

type animState struct {
	animTimeBits atomic.Uint64
	frameCount   atomic.Uint64
	torus        *torusRenderer
}

func (a *animState) advance(dt time.Duration) {
	if dt <= 0 {
		dt = 16 * time.Millisecond
	} else if dt > 100*time.Millisecond {
		dt = 100 * time.Millisecond
	}
	t := math.Float64frombits(a.animTimeBits.Load()) + dt.Seconds()*2.7
	a.animTimeBits.Store(math.Float64bits(t))
	a.frameCount.Add(1)
}

func (a *animState) time() float64 {
	return math.Float64frombits(a.animTimeBits.Load())
}

func formatDurationShort(d time.Duration) string {
	if d < time.Millisecond {
		return fmt.Sprintf("%dµs", d.Microseconds())
	}
	return fmt.Sprintf("%.2fms", float64(d.Microseconds())/1000.0)
}

var PixelShowcase = ui.Component0(func(c *ui.Ctx) ui.Node {
	theme := ui.Use(c, ui.ThemeContext)
	app := ui.UseApp(c)
	ws := ui.UseWindowSize(c)

	modeIdx, setModeIdx := ui.UseState(c, 0)
	sceneIdx, setSceneIdx := ui.UseState(c, 0)
	qualityIdx, setQualityIdx := ui.UseState(c, 0)
	showOverlay, setShowOverlay := ui.UseState(c, true)
	paused, setPaused := ui.UseState(c, false)
	winPos, setWinPos := ui.UseState(c, [2]int{8, 4})
	dragOff, setDragOff := ui.UseState(c, [2]int{0, 0})
	hud, setHUD := ui.UseState(c, telemetrySnapshot{})

	animRef := ui.UseRef(c, (*animState)(nil))
	if animRef.Current == nil {
		animRef.Current = &animState{torus: newTorusRenderer()}
	}
	canvasRef := ui.UseRef[*ui.HostNode](c, nil)

	// Drive animation via UseFrame + HostNode.Invalidate() for 0 React re-renders per frame.
	ui.UseFrame(c, !paused, func(dt time.Duration) {
		animRef.Current.advance(dt)
		if node := canvasRef.Current; node != nil {
			node.Invalidate()
		}
	})

	// Update the Portal Inspector HUD on a throttled 250ms cadence without triggering canvas repaints.
	ui.UseInterval(c, 250*time.Millisecond, func() {
		if showOverlay {
			setHUD(liveTelemetry.Snapshot(animRef.Current.frameCount.Load()))
		}
	})

	ui.UseKey(c, func(e *ui.KeyEvent) {
		switch {
		case e.Matches("q"), e.Matches("ctrl+c"), e.Key == ui.KeyEscape:
			app.Quit()
		case e.Key == ui.KeySpace:
			setShowOverlay(!showOverlay)
		case e.Matches("p"):
			setPaused(!paused)
		case e.Matches("m"):
			setModeIdx((modeIdx + 1) % len(modes))
		case e.Matches("s"):
			setSceneIdx((sceneIdx + 1) % len(sceneNames))
		case e.Matches("b"):
			setQualityIdx((qualityIdx + 1) % len(qualities))
		case e.Key == ui.KeyLeft:
			setWinPos([2]int{max(1, winPos[0]-2), winPos[1]})
		case e.Key == ui.KeyRight:
			setWinPos([2]int{min(max(1, ws.W-overlayWidth), winPos[0]+2), winPos[1]})
		case e.Key == ui.KeyUp:
			setWinPos([2]int{winPos[0], max(2, winPos[1]-1)})
		case e.Key == ui.KeyDown:
			setWinPos([2]int{winPos[0], min(max(2, ws.H-13), winPos[1]+1)})
		}
	})

	mode := modes[modeIdx]
	scene := sceneIdx
	quality := qualities[qualityIdx]
	caps := app.Capabilities()
	anim := animRef.Current

	var overlay ui.Node
	if showOverlay {
		st := hud.stats
		kbPerFrame := float64(st.BytesWritten) / 1024.0
		qualityLabel := quality.String()
		if quality == ui.BlitAuto && st.EffectiveBlitQuality != ui.BlitDefault {
			qualityLabel = fmt.Sprintf("auto→%s", st.EffectiveBlitQuality)
		}
		overlay = ui.Portal(ui.PortalProps{ZIndex: 50},
			ui.Col(ui.Props{
				OnMouseDown: func(ev *ui.MouseEvent) {
					setDragOff([2]int{ev.X - winPos[0], ev.Y - winPos[1]})
				},
				OnMouseMove: func(ev *ui.MouseEvent) {
					if ev.Action == ui.MouseDrag {
						nx := max(1, min(max(1, ws.W-overlayWidth), ev.X-dragOff[0]))
						ny := max(2, min(max(2, ws.H-13), ev.Y-dragOff[1]))
						setWinPos([2]int{nx, ny})
					}
				},
				Style: ui.Style{
					Position:    ui.PositionAbsolute,
					Left:        ui.Int(winPos[0]),
					Top:         ui.Int(winPos[1]),
					Width:       ui.Cells(overlayWidth),
					BG:          theme.SurfaceOverlay,
					Border:      ui.BorderRounded,
					BorderColor: theme.Accent,
					BorderTitle: " Inspector Overlay (drag me) ",
					Padding:     ui.PadXY(2, 1),
					Shadow:      true,
					Layer:       true,
					MouseShape:  ui.MouseShapeMove,
				},
			},
				ui.Textf(ui.Style{FG: theme.Accent, Attrs: ui.AttrBold}, "Scene: %s (s)", sceneNames[scene]),
				ui.Textf(ui.Style{FG: theme.Accent}, "Mode: %s (m) · Quality: %s (b)", mode, qualityLabel),
				ui.Textf(ui.Style{FG: theme.TextPrimary}, "Kitty=%v Sixel=%v", caps.KittyGraphics, caps.Sixel),
				ui.Textf(ui.Style{FG: theme.TextSecondary}, "FPS: %.1f · Skip: %d · Frame #%d", hud.fps, hud.skipped, hud.frameCount),
				ui.Textf(ui.Style{FG: theme.TextPrimary}, "Go: Paint %s · Diff %s · Write %s",
					formatDurationShort(st.PaintDuration),
					formatDurationShort(st.DiffDuration),
					formatDurationShort(st.FlushDuration),
				),
				ui.Textf(ui.Style{FG: theme.TextSecondary}, "Term RTT: %s (max %s) · %.1f KB/f",
					formatDurationShort(st.TerminalRTT),
					formatDurationShort(hud.maxRTT),
					kbPerFrame,
				),
				ui.Textf(ui.Style{FG: theme.TextMuted}, "CanvasOnly=%v · LayoutVisited=%d", st.CanvasOnlyPaint, st.LayoutVisited),
			),
		)
	}

	return ui.Col(ui.Props{
		Style: ui.Style{Width: ui.Cells(ws.W), Height: ui.Cells(ws.H), BG: theme.Canvas},
	},
		ui.Row(ui.Props{
			Style: ui.Style{
				Height:         ui.Cells(1),
				BG:             theme.SurfaceElevated,
				Padding:        ui.PadXY(2, 0),
				JustifyContent: ui.JustifySpaceBetween,
			},
		},
			ui.Text("MATRIX PIXEL CANVAS", ui.Style{FG: theme.Accent, Attrs: ui.AttrBold}),
			ui.Text("s scene · m mode · b quality · p pause · Space overlay · q quit", ui.Style{FG: theme.TextMuted}),
		),
		ui.PixelCanvas(mode, func(pb *ui.PixelBuffer) {
			if scene == 1 {
				anim.torus.draw(pb, anim.time()*0.55)
				return
			}
			drawPlasmaScene(pb, anim.time())
		}, ui.Props{
			BlitQuality:   quality,
			CanvasVersion: uint64((modeIdx*len(sceneNames)+scene)*len(qualities) + qualityIdx + 1),
			Ref: func(n *ui.HostNode) {
				canvasRef.Current = n
			},
			Style: ui.Style{FlexGrow: 1},
		}),
		overlay,
	)
})

func main() {
	if err := ui.Run(
		PixelShowcase(),
		ui.WithTitle("Matrix Pixel Canvas"),
		ui.WithFPS(60),
		ui.WithFrameStats(liveTelemetry.Record),
	); err != nil {
		log.Fatal(err)
	}
}
