package render3d

import "math"

const (
	chunkSegs       = 2048
	maxEdgeDots     = 16
	depthTolerance  = 1e-4
	nearbyTolerance = 0.02
)

// seg is a wire segment, or a point when both ends coincide, in output pixel coordinates.
type seg struct {
	x0, y0, x1, y1 float32
	z0, z1         float32 // 1/w at the ends
	a, b           uint32  // Welded vertex ids of the ends
	minY, maxY     int32
	visible        bool
}

type segChunk struct {
	segs []seg
	bins [][]uint16
}

// bandScratch is one worker's overlay layer for a band: coverage, depth and linear color.
type bandScratch struct {
	cov, z []float32
	rgb    [][3]float32
}

func growSegChunks(cs []segChunk, n, bands int) []segChunk {
	for len(cs) < n {
		cs = append(cs, segChunk{})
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

func (st *renderState) setupSegments(c int) {
	ch := &st.segChunks[c]
	ch.segs = ch.segs[:0]
	for b := range ch.bins {
		ch.bins[b] = ch.bins[b][:0]
	}
	points := st.opts.Shading == Points
	if points {
		for i := c * chunkSegs; i < min((c+1)*chunkSegs, len(st.cache.points)); i++ {
			st.addPoint(ch, st.cache.points[i])
		}
	}
	n := uint32(len(st.verts))
	for i := c * chunkSegs; i < min((c+1)*chunkSegs, len(st.cache.edges)); i++ {
		e := st.cache.edges[i]
		switch {
		case e[0] >= n || e[1] >= n:
		case points:
			st.addEdgeDots(ch, e)
		default:
			st.addSegment(ch, e)
		}
	}
}

// addEdgeDots spaces dots along an edge that is long on screen, so sparse meshes keep their
// shape in the Points shading.
func (st *renderState) addEdgeDots(ch *segChunk, e [2]uint32) {
	a, b := &st.verts[e[0]], &st.verts[e[1]]
	if (a.out|b.out)&(outNear|outGuard) != 0 || a.out&b.out&outView != 0 {
		return
	}
	s := float32(st.s) * sub
	ax, ay, bx, by := float32(a.x)/s, float32(a.y)/s, float32(b.x)/s, float32(b.y)/s
	length := math.Hypot(float64(bx-ax), float64(by-ay))
	dots := min(int(length/st.pointGap), maxEdgeDots)
	r := float32(st.pointSize/2 + 1)
	wa, wb := st.cache.weld[e[0]], st.cache.weld[e[1]]
	for i := 1; i < dots; i++ {
		t := float32(i) / float32(dots)
		x, y, z := ax+(bx-ax)*t, ay+(by-ay)*t, a.iw+(b.iw-a.iw)*t
		st.binSeg(ch, seg{x0: x, y0: y, x1: x, y1: y, z0: z, z1: z, a: wa, b: wb}, r)
	}
}

func (st *renderState) addPoint(ch *segChunk, v uint32) {
	p := &st.verts[v]
	if p.out&(outNear|outGuard) != 0 {
		return
	}
	s := float32(st.s)
	x, y := float32(p.x)/sub/s, float32(p.y)/sub/s
	r := float32(st.pointSize/2 + 1)
	if x < -r || y < -r || x > float32(st.w)+r || y > float32(st.h)+r {
		return
	}
	st.binSeg(ch, seg{x0: x, y0: y, x1: x, y1: y, z0: p.iw, z1: p.iw, a: st.cache.weld[v], b: noTri}, r)
}

func (st *renderState) addSegment(ch *segChunk, e [2]uint32) {
	a, b := st.verts[e[0]], st.verts[e[1]]
	if a.out&b.out&(outView|outNear) != 0 {
		return
	}
	if (a.out|b.out)&(outNear|outGuard) != 0 {
		t0, t1, ok := clipSegment(&a, &b, st.view.guard)
		if !ok {
			return
		}
		a, b = lerpClip(&a, &b, t0), lerpClip(&a, &b, t1)
		st.screen(&a)
		st.screen(&b)
	}
	s := float32(st.s)
	sg := seg{
		x0: float32(a.x) / sub / s, y0: float32(a.y) / sub / s,
		x1: float32(b.x) / sub / s, y1: float32(b.y) / sub / s,
		z0: a.iw, z1: b.iw,
		a: st.cache.weld[e[0]], b: st.cache.weld[e[1]],
	}
	st.binSeg(ch, sg, float32(st.lineWidth/2+1))
}

func (st *renderState) binSeg(ch *segChunk, s seg, pad float32) {
	s.minY = int32(max(0, math.Floor(float64(min(s.y0, s.y1)-pad))))
	s.maxY = int32(min(float64(st.h-1), math.Ceil(float64(max(s.y0, s.y1)+pad))))
	if s.minY > s.maxY || len(ch.segs) >= 1<<16 {
		return
	}
	idx := uint16(len(ch.segs))
	ch.segs = append(ch.segs, s)
	for band := s.minY / bandRows; band <= s.maxY/bandRows; band++ {
		ch.bins[band] = append(ch.bins[band], idx)
	}
}

// clipSegment returns the parameter range of segment ab inside the near plane and guard band.
func clipSegment(a, b *pvert, g float64) (t0, t1 float64, ok bool) {
	t0, t1 = 0, 1
	for plane := range clipPlanes {
		da, db := planeDist(a, plane, g), planeDist(b, plane, g)
		switch {
		case da < 0 && db < 0:
			return 0, 0, false
		case da < 0:
			t0 = max(t0, da/(da-db))
		case db < 0:
			t1 = min(t1, da/(da-db))
		}
	}
	return t0, t1, t0 < t1
}

func lerpClip(a, b *pvert, t float64) pvert {
	return pvert{cx: a.cx + (b.cx-a.cx)*t, cy: a.cy + (b.cy-a.cy)*t, cw: a.cw + (b.cw-a.cw)*t}
}

func (st *renderState) pointVisibility(c int) {
	ch := &st.segChunks[c]
	for i := range ch.segs {
		s := &ch.segs[i]
		s.visible = st.visibleAt(float64(s.x0), float64(s.y0), s.z0, s.a, s.b)
	}
}

// visibleAt reports whether a wire point at output pixel (x, y) with depth z, lying on the
// edge between welded vertices a and b (b is noTri for a vertex), is not hidden by the
// surface: nothing in its pixel is nearer, or a face touching it shows there or, when the
// surface in its pixel is almost as far as the point, in a neighboring pixel.
func (st *renderState) visibleAt(x, y float64, z float32, a, b uint32) bool {
	px := min(max(int(x), 0), st.w-1)
	py := min(max(int(y), 0), st.h-1)
	front, touched := st.pixelFront(px, py, a, b)
	switch {
	case touched || z >= front*(1-depthTolerance):
		return true
	case z < front*(1-nearbyTolerance):
		return false
	}
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			nx, ny := px+dx, py+dy
			if (dx == 0 && dy == 0) || nx < 0 || ny < 0 || nx >= st.w || ny >= st.h {
				continue
			}
			if _, t := st.pixelFront(nx, ny, a, b); t {
				return true
			}
		}
	}
	return false
}

// pixelFront returns the nearest depth among a pixel's samples and whether any of them shows
// a face touching a and b.
func (st *renderState) pixelFront(px, py int, a, b uint32) (float32, bool) {
	s := st.s
	base := py*s*st.sw + px*s
	var front float32
	for sy := range s {
		row := base + sy*st.sw
		for sx := range s {
			id := st.ids[row+sx]
			if id == noTri {
				continue
			}
			if st.touches(id, a, b) {
				return 0, true
			}
			front = max(front, st.depth[row+sx])
		}
	}
	return front, false
}

func (st *renderState) touches(id, a, b uint32) bool {
	r := &st.chunks[id>>16].recs[id&0xFFFF]
	t := st.mesh.Triangles[r.src]
	w := st.cache.weld
	hasA := w[t[0]] == a || w[t[1]] == a || w[t[2]] == a
	if b == noTri {
		return hasA
	}
	return hasA && (w[t[0]] == b || w[t[1]] == b || w[t[2]] == b)
}
