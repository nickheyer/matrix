package render3d

import "math"

func (st *renderState) overlayBand(k, worker int) {
	py0 := k * bandRows
	py1 := min(py0+bandRows, st.h)
	n := (py1 - py0) * st.w
	sc := &st.scratch[worker]
	sc.cov = grow(sc.cov, n)
	sc.z = grow(sc.z, n)
	sc.rgb = grow(sc.rgb, n)
	clear(sc.cov)
	points := st.opts.Shading == Points
	for c := range st.segChunks {
		ch := &st.segChunks[c]
		for _, li := range ch.bins[k] {
			s := &ch.segs[li]
			switch {
			case !points:
				st.drawSegment(sc, s, py0, py1)
			case s.visible:
				st.drawPoint(sc, s, py0, py1)
			}
		}
	}
	st.composite(sc, py0, py1)
}

// drawSegment adds the anti-aliased fragments of a wire segment inside rows [py0, py1). Each
// fragment takes the visibility of the nearest point on the segment's center line.
func (st *renderState) drawSegment(sc *bandScratch, s *seg, py0, py1 int) {
	f := fragmenter{st: st, sc: sc, s: s, py0: py0, lastX: -1}
	f.hw = float32(st.lineWidth / 2)
	f.reach = f.hw + 0.5
	f.thin = min(1, 2*f.hw)
	f.dx, f.dy = s.x1-s.x0, s.y1-s.y0
	f.len2 = f.dx*f.dx + f.dy*f.dy
	f.test = len(st.mesh.Triangles) > 0
	for y := max(int(s.minY), py0); y <= min(int(s.maxY), py1-1); y++ {
		yc := float32(y) + 0.5
		xlo, xhi, ok := segmentSpan(s, yc, f.reach, st.w)
		if !ok {
			continue
		}
		for x := xlo; x <= xhi; x++ {
			f.fragment(x, y)
		}
	}
}

// fragmenter rasterizes one wire segment, remembering the visibility of the last center-line
// pixel it looked up.
type fragmenter struct {
	st              *renderState
	sc              *bandScratch
	s               *seg
	py0             int
	hw, reach, thin float32
	dx, dy, len2    float32
	test            bool
	lastX, lastY    int
	lastVisible     bool
}

func (f *fragmenter) fragment(x, y int) {
	s := f.s
	xc, yc := float32(x)+0.5, float32(y)+0.5
	var t float32
	if f.len2 > 0 {
		t = min(max(((xc-s.x0)*f.dx+(yc-s.y0)*f.dy)/f.len2, 0), 1)
	}
	qx, qy := s.x0+f.dx*t, s.y0+f.dy*t
	ex, ey := xc-qx, yc-qy
	cov := min(f.reach-float32(math.Sqrt(float64(ex*ex+ey*ey))), 1) * f.thin
	if cov <= 0 {
		return
	}
	z := s.z0 + (s.z1-s.z0)*t
	if f.test {
		if cx, cy := int(qx), int(qy); cx != f.lastX || cy != f.lastY {
			f.lastX, f.lastY = cx, cy
			f.lastVisible = f.st.visibleAt(float64(qx), float64(qy), z, s.a, s.b)
		}
		if !f.lastVisible {
			return
		}
	}
	blend(f.sc, (y-f.py0)*f.st.w+x, cov, z, f.st.depthColor(z))
}

// segmentSpan returns the columns a segment of half-width reach can touch on row center yc.
func segmentSpan(s *seg, yc, reach float32, w int) (int, int, bool) {
	ta, tb := float32(0), float32(1)
	dy := s.y1 - s.y0
	if dy != 0 {
		t1, t2 := (yc-reach-s.y0)/dy, (yc+reach-s.y0)/dy
		ta, tb = max(0, min(t1, t2)), min(1, max(t1, t2))
	} else if s.y0-yc > reach || yc-s.y0 > reach {
		return 0, 0, false
	}
	if ta > tb {
		return 0, 0, false
	}
	xa, xb := s.x0+(s.x1-s.x0)*ta, s.x0+(s.x1-s.x0)*tb
	lo := max(0, int(math.Floor(float64(min(xa, xb)-reach))))
	hi := min(w-1, int(math.Ceil(float64(max(xa, xb)+reach))))
	return lo, hi, lo <= hi
}

func (st *renderState) drawPoint(sc *bandScratch, s *seg, py0, py1 int) {
	r := float32(st.pointSize / 2)
	reach := r + 0.5
	col := st.depthColor(s.z0)
	y0 := max(py0, int(math.Floor(float64(s.y0-reach))))
	y1 := min(py1-1, int(math.Ceil(float64(s.y0+reach))))
	x0 := max(0, int(math.Floor(float64(s.x0-reach))))
	x1 := min(st.w-1, int(math.Ceil(float64(s.x0+reach))))
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			ex, ey := float32(x)+0.5-s.x0, float32(y)+0.5-s.y0
			cov := min(reach-float32(math.Sqrt(float64(ex*ex+ey*ey))), 1) * min(1, r)
			if cov > 0 {
				blend(sc, (y-py0)*st.w+x, cov, s.z0, col)
			}
		}
	}
}

// depthColor grades from the near color at the front of the bounding sphere to the far color
// at its back.
func (st *renderState) depthColor(z float32) [3]float32 {
	if !(z > 0) {
		return st.light.far
	}
	t := float32((1/float64(z) - (st.view.distance - 1)) / 2)
	t = min(max(t, 0), 1)
	n, f := st.light.near, st.light.far
	return [3]float32{n[0] + (f[0]-n[0])*t, n[1] + (f[1]-n[1])*t, n[2] + (f[2]-n[2])*t}
}

// blend merges a fragment into the overlay: the nearer of two clearly separated depths goes on
// top, fragments at the same depth keep the larger coverage so joints do not double up.
func blend(sc *bandScratch, i int, cov, z float32, col [3]float32) {
	c := sc.cov[i]
	if c == 0 {
		sc.cov[i], sc.z[i], sc.rgb[i] = cov, z, col
		return
	}
	old, zOld := sc.rgb[i], sc.z[i]
	switch {
	case z > zOld*(1+1e-3):
		nc := cov + c*(1-cov)
		k := c * (1 - cov)
		sc.rgb[i] = [3]float32{(col[0]*cov + old[0]*k) / nc, (col[1]*cov + old[1]*k) / nc, (col[2]*cov + old[2]*k) / nc}
		sc.cov[i], sc.z[i] = nc, z
	case z < zOld*(1-1e-3):
		nc := c + cov*(1-c)
		k := cov * (1 - c)
		sc.rgb[i] = [3]float32{(old[0]*c + col[0]*k) / nc, (old[1]*c + col[1]*k) / nc, (old[2]*c + col[2]*k) / nc}
		sc.cov[i] = nc
	case cov > c:
		sc.cov[i], sc.z[i], sc.rgb[i] = cov, z, col
	}
}

// composite lays the band's overlay over the surface already in the output.
func (st *renderState) composite(sc *bandScratch, py0, py1 int) {
	pix := st.dst.Pix
	for i, cov := range sc.cov[:(py1-py0)*st.w] {
		if cov <= 0 {
			continue
		}
		off := (py0*st.w + i) * 4
		da := float32(pix[off+3]) / 255
		k := da * (1 - cov)
		a := cov + k
		col := sc.rgb[i]
		for c := range 3 {
			v := (col[c]*cov + srgbToLinear[pix[off+c]]*k) / a
			pix[off+c] = toSRGB8(v)
		}
		pix[off+3] = uint8(a*255 + 0.5)
	}
}
