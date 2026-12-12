package matrix_test

import (
	"math"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

type vec3 struct {
	x, y, z float32
}

type tri3D struct {
	a, b, c int32
}

type mesh3D struct {
	verts []vec3
	tris  []tri3D
}

// buildTorusMesh generates a parametric torus with majorSegs * minorSegs * 2 triangles.
// With 64x32 segments this produces exactly 4,096 triangles.
func buildTorusMesh(majorSegs, minorSegs int, majorR, minorR float32) mesh3D {
	verts := make([]vec3, 0, majorSegs*minorSegs)
	for i := range majorSegs {
		u := float64(i) * (2 * math.Pi / float64(majorSegs))
		cu, su := float32(math.Cos(u)), float32(math.Sin(u))
		for j := range minorSegs {
			v := float64(j) * (2 * math.Pi / float64(minorSegs))
			cv, sv := float32(math.Cos(v)), float32(math.Sin(v))
			r := majorR + minorR*cv
			verts = append(verts, vec3{
				x: r * cu,
				y: minorR * sv,
				z: r * su,
			})
		}
	}

	tris := make([]tri3D, 0, majorSegs*minorSegs*2)
	for i := range majorSegs {
		ni := (i + 1) % majorSegs
		for j := range minorSegs {
			nj := (j + 1) % minorSegs
			v00 := int32(i*minorSegs + j)
			v10 := int32(ni*minorSegs + j)
			v11 := int32(ni*minorSegs + nj)
			v01 := int32(i*minorSegs + nj)
			tris = append(tris,
				tri3D{a: v00, b: v11, c: v10},
				tri3D{a: v00, b: v01, c: v11},
			)
		}
	}
	return mesh3D{verts: verts, tris: tris}
}

// rasterizer3D is a zero-allocation (after warmup) Z-buffered 3D triangle rasterizer
// writing directly into a *ui.PixelBuffer.
type rasterizer3D struct {
	mesh mesh3D

	// Transformed view-space coordinates and projected screen coordinates.
	vx, vy, vz []float32
	sx, sy, sz []float32

	// Reusable depth buffer sized to width * height.
	zbuf []float32
	w, h int
}

func newRasterizer3D() *rasterizer3D {
	mesh := buildTorusMesh(64, 32, 1.35, 0.52)
	n := len(mesh.verts)
	return &rasterizer3D{
		mesh: mesh,
		vx:   make([]float32, n),
		vy:   make([]float32, n),
		vz:   make([]float32, n),
		sx:   make([]float32, n),
		sy:   make([]float32, n),
		sz:   make([]float32, n),
	}
}

func (r *rasterizer3D) ensureZBuf(w, h int) {
	need := w * h
	if len(r.zbuf) < need {
		r.zbuf = make([]float32, need)
	}
	r.w = w
	r.h = h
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

// Render clears pb with a subtle space gradient, rotates and projects the 4,096-triangle torus,
// performs back-face culling + Lambertian/specular lighting, and scanline-rasterizes with Z-buffering.
func (r *rasterizer3D) Render(pb *ui.PixelBuffer, yaw, pitch, roll float32) {
	w, h := pb.Width, pb.Height
	if w <= 0 || h <= 0 {
		return
	}
	r.ensureZBuf(w, h)
	zbuf := r.zbuf[:w*h]
	pix := pb.Pix

	// Clear Z-buffer and paint a dark vertical background gradient directly into pb.Pix.
	const farZ = float32(1e9)
	invH := float32(1.0) / float32(max(1, h-1))
	for y := range h {
		t := float32(y) * invH
		bgR := uint8(10 + 14*t)
		bgG := uint8(14 + 18*t)
		bgB := uint8(24 + 28*t)
		rowZ := zbuf[y*w : (y+1)*w]
		rowPix := pix[y*w*4 : (y+1)*w*4]
		for x := range w {
			rowZ[x] = farZ
			o := x * 4
			rowPix[o] = bgR
			rowPix[o+1] = bgG
			rowPix[o+2] = bgB
			rowPix[o+3] = 255
		}
	}

	// Build 3x3 rotation matrix (Rz * Rx * Ry).
	cy, sy := float32(math.Cos(float64(yaw))), float32(math.Sin(float64(yaw)))
	cp, sp := float32(math.Cos(float64(pitch))), float32(math.Sin(float64(pitch)))
	cr, sr := float32(math.Cos(float64(roll))), float32(math.Sin(float64(roll)))

	m00 := cr*cy + sr*sp*sy
	m01 := -sr * cp
	m02 := cr*sy - sr*sp*cy
	m10 := sr*cy - cr*sp*sy
	m11 := cr * cp
	m12 := sr*sy + cr*sp*cy
	m20 := -cp * sy
	m21 := -sp
	m22 := cp * cy

	const camZ = float32(4.2)
	halfW := float32(w) * 0.5
	halfH := float32(h) * 0.5
	scale := float32(min(w, h)) * 0.92

	for i, v := range r.mesh.verts {
		tx := m00*v.x + m01*v.y + m02*v.z
		ty := m10*v.x + m11*v.y + m12*v.z
		tz := m20*v.x + m21*v.y + m22*v.z + camZ
		r.vx[i] = tx
		r.vy[i] = ty
		r.vz[i] = tz

		invZ := float32(1.0) / tz
		r.sx[i] = halfW + tx*scale*invZ
		r.sy[i] = halfH - ty*scale*invZ
		r.sz[i] = tz
	}

	// Normalized directional key light and view vector (looking down +Z).
	const (
		lx = float32(0.48507125)
		ly = float32(0.72760688)
		lz = float32(-0.48507125)
		// Halfway vector between key light and camera view (0, 0, -1).
		hx = float32(0.28005602)
		hy = float32(0.42008403)
		hz = float32(-0.86327440)
	)

	for _, tri := range r.mesh.tris {
		ia, ib, ic := tri.a, tri.b, tri.c
		x0, y0, z0 := r.sx[ia], r.sy[ia], r.sz[ia]
		x1, y1, z1 := r.sx[ib], r.sy[ib], r.sz[ib]
		x2, y2, z2 := r.sx[ic], r.sy[ic], r.sz[ic]

		// Back-face culling in screen space.
		if (x1-x0)*(y2-y0)-(y1-y0)*(x2-x0) <= 0 {
			continue
		}

		// Compute flat face normal in view space.
		ax, ay, az := r.vx[ib]-r.vx[ia], r.vy[ib]-r.vy[ia], r.vz[ib]-r.vz[ia]
		bx, by, bz := r.vx[ic]-r.vx[ia], r.vy[ic]-r.vy[ia], r.vz[ic]-r.vz[ia]
		nx := ay*bz - az*by
		ny := az*bx - ax*bz
		nz := ax*by - ay*bx
		nLenSq := nx*nx + ny*ny + nz*nz
		if nLenSq <= 1e-12 {
			continue
		}
		invLen := float32(1.0 / math.Sqrt(float64(nLenSq)))
		nx *= invLen
		ny *= invLen
		nz *= invLen

		// Ensure normal faces the camera.
		if nz > 0 {
			nx, ny, nz = -nx, -ny, -nz
		}

		diff := nx*lx + ny*ly + nz*lz
		if diff < 0 {
			diff = 0
		}
		ndh := nx*hx + ny*hy + nz*hz
		var spec float32
		if ndh > 0 {
			s2 := ndh * ndh
			s4 := s2 * s2
			spec = s4 * s4 * 0.65
		}

		// Normal-modulated iridescent albedo + Lambertian + specular highlights.
		baseR := 95 + 115*(0.5+0.5*nx)
		baseG := 110 + 110*(0.5+0.5*ny)
		baseB := 155 + 95*(0.5-0.5*nz)
		shade := 0.22 + 0.78*diff
		cr := clampU8(baseR*shade + 255*spec)
		cg := clampU8(baseG*shade + 245*spec)
		cb := clampU8(baseB*shade + 255*spec)

		r.rasterizeTriangle(pix, zbuf, w, h, x0, y0, z0, x1, y1, z1, x2, y2, z2, cr, cg, cb)
	}
}

func (r *rasterizer3D) rasterizeTriangle(
	pix []byte, zbuf []float32, w, h int,
	x0, y0, z0, x1, y1, z1, x2, y2, z2 float32,
	cr, cg, cb uint8,
) {
	// Sort vertices by ascending y: y0 <= y1 <= y2.
	if y0 > y1 {
		x0, x1 = x1, x0
		y0, y1 = y1, y0
		z0, z1 = z1, z0
	}
	if y1 > y2 {
		x1, x2 = x2, x1
		y1, y2 = y2, y1
		z1, z2 = z2, z1
	}
	if y0 > y1 {
		x0, x1 = x1, x0
		y0, y1 = y1, y0
		z0, z1 = z1, z0
	}

	totalH := y2 - y0
	if totalH < 1e-4 {
		return
	}

	minY := max(0, int(math.Ceil(float64(y0))))
	maxY := min(h-1, int(math.Floor(float64(y2))))
	if minY > maxY {
		return
	}

	invTotalH := 1.0 / totalH
	seg1H := y1 - y0
	seg2H := y2 - y1

	for y := minY; y <= maxY; y++ {
		fy := float32(y)
		alpha := (fy - y0) * invTotalH
		ax := x0 + (x2-x0)*alpha
		az := z0 + (z2-z0)*alpha

		var bx, bz float32
		if fy < y1 && seg1H > 1e-4 {
			beta := (fy - y0) / seg1H
			bx = x0 + (x1-x0)*beta
			bz = z0 + (z1-z0)*beta
		} else if seg2H > 1e-4 {
			beta := (fy - y1) / seg2H
			bx = x1 + (x2-x1)*beta
			bz = z1 + (z2-z1)*beta
		} else {
			bx = x1
			bz = z1
		}

		if ax > bx {
			ax, bx = bx, ax
			az, bz = bz, az
		}

		startX := max(0, int(math.Ceil(float64(ax))))
		endX := min(w-1, int(math.Floor(float64(bx))))
		if startX > endX {
			continue
		}

		span := bx - ax
		var dz float32
		if span > 1e-4 {
			dz = (bz - az) / span
		}
		z := az + (float32(startX)-ax)*dz
		rowOff := y * w
		for x := startX; x <= endX; x++ {
			idx := rowOff + x
			if z < zbuf[idx] {
				zbuf[idx] = z
				o := idx * 4
				pix[o] = cr
				pix[o+1] = cg
				pix[o+2] = cb
				pix[o+3] = 255
			}
			z += dz
		}
	}
}

type scene3DState struct {
	rast    *rasterizer3D
	angle   atomic.Uint64 // math.Float64bits of current animation angle
	frames  atomic.Int64
	renders atomic.Int64
	node    atomic.Pointer[ui.HostNode]
}

func newScene3DState() *scene3DState {
	return &scene3DState{
		rast: newRasterizer3D(),
	}
}

func (s *scene3DState) setAngle(a float64) {
	s.angle.Store(math.Float64bits(a))
}

func (s *scene3DState) getAngle() float64 {
	return math.Float64frombits(s.angle.Load())
}

func build3DApp(state *scene3DState, mode ui.GraphicsMode, useFrame bool) ui.Node {
	comp := ui.Component0(func(c *ui.Ctx) ui.Node {
		state.renders.Add(1)

		if useFrame {
			ui.UseFrame(c, true, func(dt time.Duration) {
				step := 0.05
				if dt > 0 {
					step = min(0.15, max(0.02, dt.Seconds()*2.4))
				}
				state.setAngle(state.getAngle() + step)
				state.frames.Add(1)
				if n := state.node.Load(); n != nil {
					n.Invalidate()
				}
			})
		}

		return ui.Col(ui.Props{
			Style: ui.Style{Width: ui.Cells(200), Height: ui.Cells(55)},
		},
			ui.Row(ui.Props{
				Style: ui.Style{
					Height: ui.Cells(1),
					FG:     ui.RGB(240, 244, 255),
					BG:     ui.RGB(20, 24, 38),
				},
			},
				ui.Text("MATRIX 3D ENGINE · 4096 TRIANGLES · 200x55", ui.Style{
					FG: ui.RGB(240, 244, 255),
					BG: ui.RGB(20, 24, 38),
				}),
			),
			ui.PixelCanvas(mode, func(pb *ui.PixelBuffer) {
				ang := float32(state.getAngle())
				state.rast.Render(pb, ang, ang*0.63+0.4, ang*0.31)
			}, ui.Props{
				CanvasVersion: 1,
				Ref: func(n *ui.HostNode) {
					state.node.Store(n)
				},
				Style: ui.Style{FlexGrow: 1},
			}),
		)
	})
	return comp()
}

type atlasKey struct {
	str string
	fg  utils.VTColor
	bg  utils.VTColor
}

type cellAtlasKey struct {
	r  rune
	fg ui.Color
	bg ui.Color
}

func collectVTAtlasKeys(vt *utils.VT, seen map[atlasKey]struct{}) {
	for _, c := range vt.Cells {
		if c.W == 0 || c.Str == "" || c.Str == " " {
			continue
		}
		seen[atlasKey{str: c.Str, fg: c.FG, bg: c.BG}] = struct{}{}
	}
}

func collectBufferAtlasKeys(buf *ui.Buffer, seen map[cellAtlasKey]struct{}) {
	for y := range buf.Height {
		for x := range buf.Width {
			c := buf.At(x, y)
			if c.Width == 0 || c.Rune == 0 || c.Rune == ' ' {
				continue
			}
			seen[cellAtlasKey{r: c.Rune, fg: c.FG, bg: c.BG}] = struct{}{}
		}
	}
}

func TestUseFrame3DCanvasZeroReactRenders(t *testing.T) {
	state := newScene3DState()
	if got := len(state.rast.mesh.tris); got != 4096 {
		t.Fatalf("expected 4096 triangles in procedural 3D mesh, got %d", got)
	}

	l := utils.Run(t,
		build3DApp(state, ui.GraphicsHalfBlock, true),
		utils.WithSize(200, 55),
		utils.WithCapabilities(ui.Capabilities{
			ColorProfile: ui.ProfileTrueColor,
			InVSCode:     true,
			SyncOutput:   true,
		}),
		utils.WithRootOptions(ui.WithFPS(120)),
	)

	l.WaitFor(func() bool {
		return state.frames.Load() >= 30 && l.Root().LastFrameStats().CanvasOnlyPaint
	}, 5*time.Second)

	renders := state.renders.Load()
	frames := state.frames.Load()
	stats := l.Root().LastFrameStats()

	t.Logf("UseFrame 3D live run: frames=%d renders=%d canvasOnly=%v layoutVisited=%d bytesWritten=%d paint=%v diff=%v flush=%v",
		frames, renders, stats.CanvasOnlyPaint, stats.LayoutVisited, stats.BytesWritten,
		stats.PaintDuration, stats.DiffDuration, stats.FlushDuration)

	if renders != 1 {
		t.Fatalf("React component render count = %d, want 1 (0 React re-renders across %d animation frames)", renders, frames)
	}
	if !stats.CanvasOnlyPaint {
		t.Fatalf("LastFrameStats().CanvasOnlyPaint = false, want true")
	}
	if stats.LayoutVisited != 0 {
		t.Fatalf("LastFrameStats().LayoutVisited = %d, want 0", stats.LayoutVisited)
	}
	if stats.BytesWritten <= 0 {
		t.Fatalf("LastFrameStats().BytesWritten = %d, want > 0", stats.BytesWritten)
	}
}

func TestBlitQuality3DFrameBudgetAndBoundedAtlas(t *testing.T) {
	const (
		width  = 200
		height = 55
		frames = 60
	)

	type runResult struct {
		initialOut     string
		totalBytes     int
		avgBytes       float64
		uniqueAtlas    int
		headerCellFG   utils.VTColor
		headerCellBG   utils.VTColor
		canvasHas256   bool
		canvasHasTrueC bool
	}

	runQuality := func(quality ui.BlitQuality) runResult {
		state := newScene3DState()
		caps := ui.Capabilities{
			ColorProfile: ui.ProfileTrueColor,
			SyncOutput:   true,
		}
		h := utils.Render(t,
			build3DApp(state, ui.GraphicsHalfBlock, false),
			utils.WithSize(width, height),
			utils.WithCapabilities(caps),
			utils.WithRootOptions(ui.WithBlitQuality(quality)),
		)

		vt := utils.NewVT(width, height)
		initialOut := h.Terminal().TakeOutput()
		vt.Feed(initialOut)

		atlas := make(map[atlasKey]struct{}, 4096)
		collectVTAtlasKeys(vt, atlas)

		node := state.node.Load()
		if node == nil {
			t.Fatalf("canvas HostNode ref was not populated (quality=%s)", quality)
		}

		res := runResult{
			initialOut:   initialOut,
			headerCellFG: vt.At(0, 0).FG,
			headerCellBG: vt.At(0, 0).BG,
		}

		for i := range frames {
			state.setAngle(float64(i+1) * 0.08)
			node.Invalidate()
			h.Flush()

			out := h.Terminal().TakeOutput()
			vt.Feed(out)
			collectVTAtlasKeys(vt, atlas)

			res.totalBytes += len(out)
			if strings.Contains(out, "38;5;") || strings.Contains(out, "48;5;") {
				res.canvasHas256 = true
			}
			if strings.Contains(out, "38;2;") || strings.Contains(out, "48;2;") {
				res.canvasHasTrueC = true
			}
		}

		res.avgBytes = float64(res.totalBytes) / float64(frames)
		res.uniqueAtlas = len(atlas)
		return res
	}

	compact := runQuality(ui.BlitCompact)
	balanced := runQuality(ui.BlitBalanced)
	exact := runQuality(ui.BlitExact)

	compactRatio := compact.avgBytes / exact.avgBytes
	balancedRatio := balanced.avgBytes / exact.avgBytes
	t.Logf("BlitCompact  3D (60 frames): avg=%.1f B/frame (%.1f KB), unique_atlas_keys=%d (%.1f%% of exact)",
		compact.avgBytes, compact.avgBytes/1024.0, compact.uniqueAtlas, float64(compact.uniqueAtlas)*100.0/float64(max(1, exact.uniqueAtlas)))
	t.Logf("BlitBalanced 3D (60 frames): avg=%.1f B/frame (%.1f KB), unique_atlas_keys=%d (%.1f%% of exact)",
		balanced.avgBytes, balanced.avgBytes/1024.0, balanced.uniqueAtlas, float64(balanced.uniqueAtlas)*100.0/float64(max(1, exact.uniqueAtlas)))
	t.Logf("BlitExact    3D (60 frames): avg=%.1f B/frame (%.1f KB), unique_atlas_keys=%d",
		exact.avgBytes, exact.avgBytes/1024.0, exact.uniqueAtlas)

	wantHeaderFG := utils.VTColor{Kind: 1, R: 240, G: 244, B: 255}
	wantHeaderBG := utils.VTColor{Kind: 1, R: 20, G: 24, B: 38}
	for _, tc := range []struct {
		name string
		res  runResult
	}{
		{"compact", compact},
		{"balanced", balanced},
		{"exact", exact},
	} {
		if !strings.Contains(tc.res.initialOut, "38;2;") {
			t.Fatalf("%s: expected UI header to emit TrueColor (38;2;)", tc.name)
		}
		if tc.res.headerCellFG != wantHeaderFG || tc.res.headerCellBG != wantHeaderBG {
			t.Fatalf("%s: header cell colors = (FG=%+v, BG=%+v), want exact TrueColor", tc.name, tc.res.headerCellFG, tc.res.headerCellBG)
		}
		if tc.res.canvasHas256 || !tc.res.canvasHasTrueC {
			t.Fatalf("%s: canvasHas256=%v canvasHasTrueC=%v, want uniform TrueColor without ANSI-256 fallback",
				tc.name, tc.res.canvasHas256, tc.res.canvasHasTrueC)
		}
	}

	if compactRatio >= 0.85 {
		t.Fatalf("BlitCompact avg bytes/frame (%.1f) not meaningfully smaller than BlitExact (%.1f): ratio=%.3f",
			compact.avgBytes, exact.avgBytes, compactRatio)
	}
	if balancedRatio >= 0.88 {
		t.Fatalf("BlitBalanced avg bytes/frame (%.1f) not meaningfully smaller than BlitExact (%.1f): ratio=%.3f",
			balanced.avgBytes, exact.avgBytes, balancedRatio)
	}
	if compact.uniqueAtlas >= exact.uniqueAtlas/10 || compact.uniqueAtlas > 1500 {
		t.Fatalf("BlitCompact unique atlas keys = %d (exact=%d), want < %d and <= 1500",
			compact.uniqueAtlas, exact.uniqueAtlas, exact.uniqueAtlas/10)
	}
	if balanced.uniqueAtlas >= exact.uniqueAtlas/4 {
		t.Fatalf("BlitBalanced unique atlas keys = %d (exact=%d), want < %d",
			balanced.uniqueAtlas, exact.uniqueAtlas, exact.uniqueAtlas/4)
	}
}

func Benchmark3DScene200x55(b *testing.B) {
	cases := []struct {
		name    string
		mode    ui.GraphicsMode
		quality ui.BlitQuality
		caps    ui.Capabilities
	}{
		{
			name:    "compact-halfblock",
			mode:    ui.GraphicsHalfBlock,
			quality: ui.BlitCompact,
			caps: ui.Capabilities{
				ColorProfile: ui.ProfileTrueColor,
				SyncOutput:   true,
			},
		},
		{
			name:    "balanced-halfblock",
			mode:    ui.GraphicsHalfBlock,
			quality: ui.BlitBalanced,
			caps: ui.Capabilities{
				ColorProfile: ui.ProfileTrueColor,
				SyncOutput:   true,
			},
		},
		{
			name:    "exact-halfblock",
			mode:    ui.GraphicsHalfBlock,
			quality: ui.BlitExact,
			caps: ui.Capabilities{
				ColorProfile: ui.ProfileTrueColor,
				SyncOutput:   true,
			},
		},
		{
			name:    "compact-sextant",
			mode:    ui.GraphicsSextant,
			quality: ui.BlitCompact,
			caps: ui.Capabilities{
				ColorProfile: ui.ProfileTrueColor,
				SyncOutput:   true,
			},
		},
		{
			name:    "compact-braille",
			mode:    ui.GraphicsBraille,
			quality: ui.BlitCompact,
			caps: ui.Capabilities{
				ColorProfile: ui.ProfileTrueColor,
				SyncOutput:   true,
			},
		},
		{
			name:    "sixel",
			mode:    ui.GraphicsSixel,
			quality: ui.BlitExact,
			caps: ui.Capabilities{
				ColorProfile: ui.ProfileTrueColor,
				Sixel:        true,
				SyncOutput:   true,
			},
		},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			state := newScene3DState()
			h := utils.Render(b,
				build3DApp(state, tc.mode, false),
				utils.WithSize(200, 55),
				utils.WithCapabilities(tc.caps),
				utils.WithRootOptions(ui.WithBlitQuality(tc.quality)),
			)
			node := state.node.Load()
			if node == nil {
				b.Fatalf("canvas HostNode ref was nil for %s", tc.name)
			}

			// Warm up once to allocate reusable Z-buffer and diff buffers.
			state.setAngle(0.05)
			node.Invalidate()
			h.Flush()
			h.Terminal().ResetOutput()

			var totalBytes int64
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				state.setAngle(float64(i+2) * 0.05)
				node.Invalidate()
				h.Flush()
				totalBytes += int64(h.Root().LastFrameStats().BytesWritten)
				h.Terminal().ResetOutput()
			}
			b.StopTimer()

			// Sample 30 rotating frames outside the timed loop to report unique atlas keys.
			atlasKeys := make(map[cellAtlasKey]struct{}, 4096)
			for i := range 30 {
				state.setAngle(float64(i+1) * 0.08)
				node.Invalidate()
				h.Flush()
				collectBufferAtlasKeys(h.Screen(), atlasKeys)
				h.Terminal().ResetOutput()
			}

			avgBytes := float64(totalBytes) / float64(max(1, b.N))
			b.ReportMetric(avgBytes, "bytes/frame")
			b.ReportMetric(float64(len(atlasKeys)), "unique_atlas_keys/op")
		})
	}
}
