package render3d

import "math"

const clipPlanes = 5

// clipTri clips a triangle against the near plane and the guard band in clip space and
// rasterizes the remaining polygon as a fan of the chunk's own vertices.
func (st *renderState) clipTri(ch *triChunk, tri [3]uint32, src uint32) {
	ch.poly = append(ch.poly[:0], st.verts[tri[0]], st.verts[tri[1]], st.verts[tri[2]])
	for plane := range clipPlanes {
		ch.tmp = clipPoly(ch.poly, plane, st.view.guard, ch.tmp[:0])
		ch.poly, ch.tmp = ch.tmp, ch.poly
		if len(ch.poly) < 3 {
			return
		}
	}
	base := uint32(len(ch.extra))
	for i := range ch.poly {
		v := ch.poly[i]
		st.screen(&v)
		ch.extra = append(ch.extra, v)
	}
	for i := uint32(1); int(i)+1 < len(ch.poly); i++ {
		st.addTri(ch, [3]uint32{extraBit | base, extraBit | (base + i), extraBit | (base + i + 1)}, src)
	}
}

// screen computes the fixed-point sample position of a vertex already known to be in front of
// the near plane and inside the guard band.
func (st *renderState) screen(v *pvert) {
	v.out = 0
	st.place(v, max(v.cw, nearPlane/2))
}

func (st *renderState) place(v *pvert, w float64) {
	inv := 1 / w
	v.iw = float32(inv)
	v.x = int32(math.Round((v.cx*inv*0.5 + 0.5) * st.view.sw * sub))
	v.y = int32(math.Round((0.5 - v.cy*inv*0.5) * st.view.sh * sub))
}

func planeDist(v *pvert, plane int, g float64) float64 {
	switch plane {
	case 0:
		return v.cw - nearPlane
	case 1:
		return g*v.cw - v.cx
	case 2:
		return g*v.cw + v.cx
	case 3:
		return g*v.cw - v.cy
	}
	return g*v.cw + v.cy
}

// clipPoly keeps the part of a convex polygon on the inner side of one plane
// (Sutherland-Hodgman).
func clipPoly(in []pvert, plane int, g float64, out []pvert) []pvert {
	for i := range in {
		a, b := &in[i], &in[(i+1)%len(in)]
		da, db := planeDist(a, plane, g), planeDist(b, plane, g)
		if da >= 0 {
			out = append(out, *a)
		}
		if (da >= 0) != (db >= 0) {
			out = append(out, intersect(a, b, da, db))
		}
	}
	return out
}

// intersect interpolates the crossing of edge ab with a plane. The endpoints are put in a
// canonical order first so both triangles sharing the edge compute the same point.
func intersect(a, b *pvert, da, db float64) pvert {
	if clipLess(b, a) {
		a, b, da, db = b, a, db, da
	}
	t := da / (da - db)
	tf := float32(t)
	v := pvert{
		cx: a.cx + (b.cx-a.cx)*t,
		cy: a.cy + (b.cy-a.cy)*t,
		cw: a.cw + (b.cw-a.cw)*t,
	}
	for k := range 3 {
		v.n[k] = a.n[k] + (b.n[k]-a.n[k])*tf
		v.p[k] = a.p[k] + (b.p[k]-a.p[k])*tf
		v.c[k] = a.c[k] + (b.c[k]-a.c[k])*tf
	}
	return v
}

func clipLess(a, b *pvert) bool {
	if a.cx != b.cx {
		return a.cx < b.cx
	}
	if a.cy != b.cy {
		return a.cy < b.cy
	}
	return a.cw < b.cw
}
