package render3d

import (
	"math"

	"github.com/nickheyer/matrix/graphics"
)

const (
	subBits    = 8
	sub        = 1 << subBits
	chunkTris  = 2048
	chunkVerts = 4096
	bandRows   = 8
	extraBit   = 1 << 31
	noTri      = math.MaxUint32
)

type phase uint8

const (
	phaseVertices phase = iota
	phaseTriangles
	phaseSegments
	phaseRaster
	phasePointVisibility
	phaseOverlay
)

const (
	outNear uint8 = 1 << iota
	outLeft
	outRight
	outBottom
	outTop
	outGuard
	outView = outLeft | outRight | outBottom | outTop
)

// pvert is a vertex after the view transform.
type pvert struct {
	cx, cy, cw float64 // Clip coordinates
	x, y       int32   // Fixed-point sample coordinates, valid without outNear and outGuard
	iw         float32 // 1 / w
	n, p, c    [3]float32
	out        uint8
}

// rtri is a triangle ready to rasterize: counter-clockwise in sample space.
type rtri struct {
	x, y       [3]int32
	z          [3]float32
	v          [3]uint32 // Vertex indices; extraBit marks the chunk's clipped vertices
	fn         [3]float32
	bx1, by1   float32
	bx2, by2   float32
	dx21, dy21 float32
	dx02, dy02 float32
	invArea    float32
	src        uint32
	minX, maxX int32
	minY, maxY int32
	back       bool
}

type triChunk struct {
	recs  []rtri
	extra []pvert
	bins  [][]uint16
	poly  []pvert
	tmp   []pvert
}

type renderState struct {
	poolSync
	dst        *graphics.PixelBuffer
	mesh       *Mesh
	opts       Options
	w, h, s    int
	sw, sh     int
	workers    int
	bands      int
	view       view
	cache      meshCache
	verts      []pvert
	chunks     []triChunk
	segChunks  []segChunk
	depth      []float32
	ids        []uint32
	scratch    []bandScratch
	light      lighting
	lineWidth  float64
	pointSize  float64
	pointGap   float64
	hasNormals bool
	hasColors  bool
}

func (st *renderState) begin(dst *graphics.PixelBuffer, m *Mesh, cam Camera, opts Options, samples, workers int) {
	st.dst, st.mesh, st.opts = dst, m, opts
	st.w, st.h, st.s = dst.Width, dst.Height, samples
	st.sw, st.sh = st.w*samples, st.h*samples
	st.workers = workers
	if st.sw*st.sh < 1<<16 && (m == nil || len(m.Triangles) < 4096) {
		st.workers = 1
	}
	st.bands = (st.h + bandRows - 1) / bandRows
	st.light = newLighting(opts)
	if m == nil || len(m.Positions) == 0 {
		return
	}
	st.cache.update(m, st.overlay(), opts.Shading == Points)
	st.view = newView(cam, st.cache.center, st.cache.radius, opts.Up, st.sw, st.sh, finiteOr(opts.PixelAspect, 1))
	st.hasNormals = len(m.Normals) == len(m.Positions)
	st.hasColors = len(m.Colors) == len(m.Positions)
	st.pointGap = max(6, 4*st.pointSize)
	st.lineWidth = finiteOr(opts.LineWidth, autoLineWidth(st.w, st.h))
	if opts.Shading == SolidWire && opts.LineWidth <= 0 {
		st.lineWidth *= 0.75
	}
	st.pointSize = finiteOr(opts.PointSize, autoPointSize(st.w, st.h))
	st.verts = grow(st.verts, len(m.Positions))
	st.chunks = growChunks(st.chunks, (len(m.Triangles)+chunkTris-1)/chunkTris, st.bands)
	st.depth = grow(st.depth, st.sw*st.sh)
	st.ids = grow(st.ids, st.sw*st.sh)
	if len(st.scratch) < st.workers {
		st.scratch = append(st.scratch, make([]bandScratch, st.workers-len(st.scratch))...)
	}
	if st.overlay() {
		n := len(st.cache.edges)
		if opts.Shading == Points {
			n = max(n, len(st.cache.points))
		}
		st.segChunks = growSegChunks(st.segChunks, (n+chunkSegs-1)/chunkSegs, st.bands)
	}
}

func (st *renderState) end() {
	st.dst, st.mesh = nil, nil
	st.cache.mesh = nil
	n := st.sw * st.sh
	if cap(st.depth) > 4*n && cap(st.depth) > 2<<20 {
		st.depth = nil
	}
	if cap(st.ids) > 4*n && cap(st.ids) > 2<<20 {
		st.ids = nil
	}
}

func (st *renderState) empty() bool {
	return st.mesh == nil || len(st.mesh.Positions) == 0
}

func (st *renderState) overlay() bool {
	return st.opts.Shading != Solid
}

func (st *renderState) surface() bool {
	return st.opts.Shading == Solid || st.opts.Shading == SolidWire
}

func (st *renderState) counts() (tris, lines, points int) {
	for i := range st.chunks {
		tris += len(st.chunks[i].recs)
	}
	for i := range st.segChunks {
		if !st.overlay() {
			break
		}
		for _, s := range st.segChunks[i].segs {
			if st.opts.Shading != Points || s.visible {
				lines++
			}
		}
	}
	if st.opts.Shading == Points {
		return tris, 0, lines
	}
	return tris, lines, 0
}

func (st *renderState) clearOutput() {
	bg := st.background()
	for i := 0; i < len(st.dst.Pix); i += 4 {
		copy(st.dst.Pix[i:i+4], bg[:])
	}
}

func (st *renderState) vertexJobs() int {
	return (len(st.mesh.Positions) + chunkVerts - 1) / chunkVerts
}

func (st *renderState) do(p phase, i, worker int) {
	switch p {
	case phaseVertices:
		st.transform(i)
	case phaseTriangles:
		st.setupTriangles(i)
	case phaseSegments:
		st.setupSegments(i)
	case phaseRaster:
		st.rasterBand(i)
	case phasePointVisibility:
		st.pointVisibility(i)
	case phaseOverlay:
		st.overlayBand(i, worker)
	}
}

func (st *renderState) transform(job int) {
	m := st.mesh
	lo, hi := job*chunkVerts, min((job+1)*chunkVerts, len(m.Positions))
	base := st.light.base
	for i := lo; i < hi; i++ {
		p := st.view.model.point(m.Positions[i])
		v := &st.verts[i]
		v.cx, v.cy, v.cw = p.X*st.view.fx, p.Y*st.view.fy, -p.Z
		v.p = [3]float32{float32(p.X), float32(p.Y), float32(p.Z)}
		if st.hasNormals {
			n := st.view.normal.dir(m.Normals[i]).Normalize()
			v.n = [3]float32{float32(n.X), float32(n.Y), float32(n.Z)}
		}
		v.c = base
		if st.hasColors {
			v.c = linearColor(m.Colors[i])
		}
		st.project(v)
	}
}

// project computes the outcode and, inside the guard band, the fixed-point sample position.
func (st *renderState) project(v *pvert) {
	g := st.view.guard
	v.out = 0
	switch {
	case !(v.cw >= nearPlane) || !finite(v.cx) || !finite(v.cy):
		v.out |= outNear
	case math.Abs(v.cx) > g*v.cw || math.Abs(v.cy) > g*v.cw:
		v.out |= outGuard
	}
	if v.cx < -v.cw {
		v.out |= outLeft
	}
	if v.cx > v.cw {
		v.out |= outRight
	}
	if v.cy < -v.cw {
		v.out |= outBottom
	}
	if v.cy > v.cw {
		v.out |= outTop
	}
	if v.out&(outNear|outGuard) == 0 {
		st.place(v, v.cw)
	}
}

func (st *renderState) setupTriangles(c int) {
	ch := &st.chunks[c]
	ch.recs, ch.extra = ch.recs[:0], ch.extra[:0]
	for b := range ch.bins {
		ch.bins[b] = ch.bins[b][:0]
	}
	n := uint32(len(st.verts))
	lo, hi := c*chunkTris, min((c+1)*chunkTris, len(st.mesh.Triangles))
	for t := lo; t < hi; t++ {
		tri := st.mesh.Triangles[t]
		if tri[0] >= n || tri[1] >= n || tri[2] >= n {
			continue
		}
		a, b, d := &st.verts[tri[0]], &st.verts[tri[1]], &st.verts[tri[2]]
		if a.out&b.out&d.out&(outView|outNear) != 0 {
			continue
		}
		if (a.out|b.out|d.out)&(outNear|outGuard) == 0 {
			st.addTri(ch, tri, uint32(t))
			continue
		}
		st.clipTri(ch, tri, uint32(t))
	}
}

func (st *renderState) vert(ch *triChunk, i uint32) *pvert {
	if i&extraBit != 0 {
		return &ch.extra[i&^extraBit]
	}
	return &st.verts[i]
}

func (st *renderState) addTri(ch *triChunk, v [3]uint32, src uint32) {
	a, b, c := st.vert(ch, v[0]), st.vert(ch, v[1]), st.vert(ch, v[2])
	area := int64(b.x-a.x)*int64(c.y-a.y) - int64(b.y-a.y)*int64(c.x-a.x)
	if area == 0 || len(ch.recs) >= 1<<16 {
		return
	}
	back := area > 0
	if back && st.opts.Cull {
		return
	}
	if !back {
		v[1], v[2] = v[2], v[1]
		b, c = c, b
	}
	r := rtri{v: v, src: src, back: back}
	r.x = [3]int32{a.x, b.x, c.x}
	r.y = [3]int32{a.y, b.y, c.y}
	r.z = [3]float32{a.iw, b.iw, c.iw}
	x0, y0 := float32(a.x)/sub, float32(a.y)/sub
	x1, y1 := float32(b.x)/sub, float32(b.y)/sub
	x2, y2 := float32(c.x)/sub, float32(c.y)/sub
	triArea := (x1-x0)*(y2-y0) - (y1-y0)*(x2-x0)
	if triArea != 0 {
		r.bx1, r.by1 = x1, y1
		r.bx2, r.by2 = x2, y2
		r.dx21, r.dy21 = x2-x1, y2-y1
		r.dx02, r.dy02 = x0-x2, y0-y2
		r.invArea = 1 / triArea
	}
	r.minX = sampleLo(min(a.x, b.x, c.x))
	r.maxX = sampleHi(max(a.x, b.x, c.x), st.sw)
	r.minY = sampleLo(min(a.y, b.y, c.y))
	r.maxY = sampleHi(max(a.y, b.y, c.y), st.sh)
	if r.minX > r.maxX || r.minY > r.maxY {
		return
	}
	if !st.hasNormals {
		r.fn = faceNormal(a.p, b.p, c.p, back)
	}
	idx := uint16(len(ch.recs))
	ch.recs = append(ch.recs, r)
	rows := int32(bandRows * st.s)
	for band := r.minY / rows; band <= r.maxY/rows; band++ {
		ch.bins[band] = append(ch.bins[band], idx)
	}
}

// sampleLo and sampleHi convert a fixed-point extent into the range of sample centers inside
// it, clamped to [0, n).
func sampleLo(v int32) int32 {
	return int32(max(0, ceilDiv(int64(v)-sub/2, sub)))
}

func sampleHi(v int32, n int) int32 {
	return int32(min(int64(n-1), floorDiv(int64(v)-sub/2, sub)))
}

func faceNormal(a, b, c [3]float32, back bool) [3]float32 {
	u := Vec3{float64(b[0] - a[0]), float64(b[1] - a[1]), float64(b[2] - a[2])}
	w := Vec3{float64(c[0] - a[0]), float64(c[1] - a[1]), float64(c[2] - a[2])}
	n := u.Cross(w).Normalize()
	if !back {
		n = n.Scale(-1)
	}
	return [3]float32{float32(n.X), float32(n.Y), float32(n.Z)}
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && a < 0 {
		q--
	}
	return q
}

func ceilDiv(a, b int64) int64 { return -floorDiv(-a, b) }

func grow[T any](s []T, n int) []T {
	if cap(s) >= n {
		return s[:n]
	}
	return make([]T, n, n+n/4)
}

func growChunks(cs []triChunk, n, bands int) []triChunk {
	for len(cs) < n {
		cs = append(cs, triChunk{})
	}
	cs = cs[:n]
	for i := range cs {
		if len(cs[i].bins) < bands {
			cs[i].bins = append(cs[i].bins, make([][]uint16, bands-len(cs[i].bins))...)
		}
		cs[i].bins = cs[i].bins[:bands]
	}
	return cs
}

func (st *renderState) rasterBand(k int) {
	y0 := k * bandRows * st.s
	y1 := min(y0+bandRows*st.s, st.sh)
	clear(st.depth[y0*st.sw : y1*st.sw])
	ids := st.ids[y0*st.sw : y1*st.sw]
	for i := range ids {
		ids[i] = noTri
	}
	for c := range st.chunks {
		ch := &st.chunks[c]
		for _, li := range ch.bins[k] {
			st.rasterTri(&ch.recs[li], uint32(c)<<16|uint32(li), int32(y0), int32(y1))
		}
	}
	st.resolveBand(k)
}

// rasterTri writes the triangle's id into every sample of rows [y0, y1) whose center it
// covers and whose depth it beats.
func (st *renderState) rasterTri(r *rtri, id uint32, y0, y1 int32) {
	zx64, zy64, z064 := depthPlane(r)
	zx, zy, z0 := float32(zx64), float32(zy64), float32(z064)
	r.spans(y0, y1, func(y, lo, hi int64) {
		row := int(y) * st.sw
		z := z0 + zx*(float32(lo)+0.5) + zy*(float32(y)+0.5)
		for x := int(lo); x <= int(hi); x++ {
			if z > st.depth[row+x] {
				st.depth[row+x] = z
				st.ids[row+x] = id
			}
			z += zx
		}
	})
}

// spans calls fn with the samples [lo, hi] of each row in [y0, y1) whose centers the triangle
// covers under the top-left rule, so triangles sharing an edge never both cover a sample.
func (r *rtri) spans(y0, y1 int32, fn func(y, lo, hi int64)) {
	ys, ye := max(r.minY, y0), min(r.maxY, y1-1)
	if ys > ye {
		return
	}
	var e, stepX, stepY [3]int64
	px := int64(r.minX)*sub + sub/2
	py := int64(ys)*sub + sub/2
	for k := range 3 {
		ax, ay := int64(r.x[(k+1)%3]), int64(r.y[(k+1)%3])
		bx, by := int64(r.x[(k+2)%3]), int64(r.y[(k+2)%3])
		dx, dy := bx-ax, by-ay
		e[k] = dx*(py-ay) - dy*(px-ax)
		if !(dy < 0 || (dy == 0 && dx > 0)) {
			e[k]--
		}
		stepX[k], stepY[k] = -dy*sub, dx*sub
	}
	for y := int64(ys); y <= int64(ye); y++ {
		lo, hi := int64(r.minX), int64(r.maxX)
		for k := range 3 {
			switch {
			case stepX[k] > 0:
				lo = max(lo, int64(r.minX)+ceilDiv(-e[k], stepX[k]))
			case stepX[k] < 0:
				hi = min(hi, int64(r.minX)+floorDiv(e[k], -stepX[k]))
			case e[k] < 0:
				hi = lo - 1
			}
			e[k] += stepY[k]
		}
		if lo <= hi {
			fn(y, lo, hi)
		}
	}
}

// depthPlane returns the 1/w plane z(x, y) = z0 + zx*x + zy*y over sample coordinates.
func depthPlane(r *rtri) (zx, zy, z0 float64) {
	x0, y0 := float64(r.x[0])/sub, float64(r.y[0])/sub
	x1, y1 := float64(r.x[1])/sub, float64(r.y[1])/sub
	x2, y2 := float64(r.x[2])/sub, float64(r.y[2])/sub
	a := (x1-x0)*(y2-y0) - (x2-x0)*(y1-y0)
	if a == 0 {
		return 0, 0, float64(r.z[0])
	}
	d1, d2 := float64(r.z[1]-r.z[0]), float64(r.z[2]-r.z[0])
	zx = (d1*(y2-y0) - d2*(y1-y0)) / a
	zy = (d2*(x1-x0) - d1*(x2-x0)) / a
	return zx, zy, float64(r.z[0]) - zx*x0 - zy*y0
}
