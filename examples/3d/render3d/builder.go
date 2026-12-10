package render3d

import (
	"fmt"
	"math"

	"github.com/nickheyer/matrix/style"
)

// earClipBudget bounds the point-in-triangle tests one decode may spend on ear clipping;
// polygons beyond it are fan triangulated.
const earClipBudget = 64 << 20

// builder accumulates a decoded mesh under limits.
type builder struct {
	lim     Limits
	pos     []Vec3
	nrm     []Vec3
	nset    []bool
	col     []style.Color
	withN   int
	withC   int
	tris    [][3]uint32
	outline [][2]uint32
	wires   [][2]uint32
	polys   bool
	budget  int
	pts     [][2]float64
	ring    []int
	local   [][3]int
}

func newBuilder(lim Limits) *builder {
	return &builder{lim: lim, budget: earClipBudget}
}

func limitErr(what string, n, limit int) error {
	return fmt.Errorf("%w: more than %d %s (%d)", ErrLimit, limit, what, n)
}

// reserve checks counts announced by a header before anything is allocated for them.
func (b *builder) reserve(vertices, triangles int) error {
	if vertices > b.lim.MaxVertices {
		return limitErr("vertices", vertices, b.lim.MaxVertices)
	}
	if triangles > b.lim.MaxTriangles {
		return limitErr("triangles", triangles, b.lim.MaxTriangles)
	}
	return nil
}

func (b *builder) vertex(p Vec3) (uint32, error) {
	if len(b.pos) >= b.lim.MaxVertices {
		return 0, limitErr("vertices", len(b.pos)+1, b.lim.MaxVertices)
	}
	if !p.IsFinite() {
		return 0, fmt.Errorf("vertex %d has a non-finite position", len(b.pos))
	}
	b.pos = append(b.pos, p)
	b.nrm = append(b.nrm, Vec3{})
	b.nset = append(b.nset, false)
	b.col = append(b.col, style.Color{})
	return uint32(len(b.pos) - 1), nil
}

func (b *builder) setNormal(i uint32, n Vec3) {
	if !n.IsFinite() {
		return
	}
	if !b.nset[i] {
		b.nset[i] = true
		b.withN++
	}
	b.nrm[i] = n
}

func (b *builder) setColor(i uint32, c style.Color) {
	if b.col[i].Kind == style.ColorNone {
		b.withC++
	}
	b.col[i] = c
}

func (b *builder) triangle(i, j, k uint32) error {
	if len(b.tris) >= b.lim.MaxTriangles {
		return limitErr("triangles", len(b.tris)+1, b.lim.MaxTriangles)
	}
	b.tris = append(b.tris, [3]uint32{i, j, k})
	return nil
}

func (b *builder) line(i, j uint32) {
	b.wires = append(b.wires, [2]uint32{i, j})
}

// polygon triangulates a face given as vertex indices in winding order and records its
// outline as wire edges.
func (b *builder) polygon(idx []uint32) error {
	if len(idx) < 3 {
		return nil
	}
	if len(idx) > 3 {
		b.polys = true
	}
	for i := range idx {
		b.outline = append(b.outline, [2]uint32{idx[i], idx[(i+1)%len(idx)]})
	}
	if len(idx) == 3 {
		return b.triangle(idx[0], idx[1], idx[2])
	}
	for _, t := range b.triangulate(idx) {
		if err := b.triangle(idx[t[0]], idx[t[1]], idx[t[2]]); err != nil {
			return err
		}
	}
	return nil
}

// mesh returns the accumulated mesh. Normals survive only if every vertex has one; colors if
// any vertex has one (the rest turn white). Polygon outlines become wire edges only when some
// polygon was not a triangle.
func (b *builder) mesh() *Mesh {
	m := &Mesh{Positions: b.pos, Triangles: b.tris}
	if len(b.pos) > 0 && b.withN == len(b.pos) {
		m.Normals = b.nrm
	}
	if b.withC > 0 {
		for i, c := range b.col {
			if c.Kind == style.ColorNone {
				b.col[i] = style.RGB(255, 255, 255)
			}
		}
		m.Colors = b.col
	}
	switch {
	case b.polys:
		m.Edges = uniqueEdgeList(append(b.wires, b.outline...), weld(b.pos))
	case len(b.wires) > 0:
		m.Edges = b.wires
	}
	return m
}

// cornerKey identifies a mesh vertex made from a raw file vertex, a raw normal (-1 for none
// or one implied by the vertex) and a color.
type cornerKey struct {
	v, n int32
	c    style.Color
}

// cornerSet maps raw file vertices to mesh vertices, creating each combination once.
type cornerSet struct {
	byKey  map[cornerKey]uint32
	direct []int64
}

func (cs *cornerSet) vertex(b *builder, key cornerKey, raw int, p Vec3, n Vec3, hasN bool) (uint32, error) {
	plain := key.n < 0 && !key.c.IsSet()
	if plain {
		for len(cs.direct) < raw {
			cs.direct = append(cs.direct, -1)
		}
		if idx := cs.direct[key.v]; idx >= 0 {
			return uint32(idx), nil
		}
	} else if idx, ok := cs.byKey[key]; ok {
		return idx, nil
	}
	idx, err := b.vertex(p)
	if err != nil {
		return 0, err
	}
	if hasN {
		b.setNormal(idx, n)
	}
	if key.c.IsSet() {
		b.setColor(idx, key.c)
	}
	if plain {
		cs.direct[key.v] = int64(idx)
		return idx, nil
	}
	if cs.byKey == nil {
		cs.byKey = make(map[cornerKey]uint32)
	}
	cs.byKey[key] = idx
	return idx, nil
}

func uniqueEdgeList(edges [][2]uint32, ids []uint32) [][2]uint32 {
	seen := make(map[[2]uint32]struct{}, len(edges))
	out := edges[:0]
	for _, e := range edges {
		a, c := ids[e[0]], ids[e[1]]
		if a == c {
			continue
		}
		key := [2]uint32{min(a, c), max(a, c)}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, e)
	}
	return out
}

// triangulate splits a polygon into triangles of local corner indices by ear clipping in the
// polygon's dominant plane, falling back to a fan for degenerate input.
func (b *builder) triangulate(idx []uint32) [][3]int {
	n := len(idx)
	b.local = b.local[:0]
	normal := newellNormal(b.pos, idx)
	if normal.Len() == 0 || b.budget <= 0 {
		return b.fan(n)
	}
	b.pts = b.pts[:0]
	for _, v := range idx {
		b.pts = append(b.pts, project2D(b.pos[v], normal))
	}
	if signedArea(b.pts) < 0 {
		for i := range b.pts {
			b.pts[i][0] = -b.pts[i][0]
		}
	}
	b.ring = b.ring[:0]
	for i := range n {
		b.ring = append(b.ring, i)
	}
	for len(b.ring) > 3 {
		ear := b.findEar()
		k := len(b.ring)
		b.local = append(b.local, [3]int{b.ring[(ear+k-1)%k], b.ring[ear], b.ring[(ear+1)%k]})
		b.ring = append(b.ring[:ear], b.ring[ear+1:]...)
	}
	return append(b.local, [3]int{b.ring[0], b.ring[1], b.ring[2]})
}

func (b *builder) fan(n int) [][3]int {
	for i := 1; i+1 < n; i++ {
		b.local = append(b.local, [3]int{0, i, i + 1})
	}
	return b.local
}

// findEar returns the ring position of a convex corner whose triangle holds no other corner,
// or of the first corner when the polygon has none (self-intersecting input).
func (b *builder) findEar() int {
	k := len(b.ring)
	for i := range k {
		a, p, c := b.pts[b.ring[(i+k-1)%k]], b.pts[b.ring[i]], b.pts[b.ring[(i+1)%k]]
		if cross2(a, p, c) <= 0 {
			continue
		}
		if b.emptyTriangle(a, p, c) {
			return i
		}
		if b.budget <= 0 {
			return i
		}
	}
	return 0
}

func (b *builder) emptyTriangle(a, p, c [2]float64) bool {
	for _, r := range b.ring {
		q := b.pts[r]
		b.budget--
		if q == a || q == p || q == c {
			continue
		}
		if cross2(a, p, q) >= 0 && cross2(p, c, q) >= 0 && cross2(c, a, q) >= 0 {
			return false
		}
	}
	return true
}

func newellNormal(ps []Vec3, idx []uint32) Vec3 {
	var n Vec3
	for i := range idx {
		a, c := ps[idx[i]], ps[idx[(i+1)%len(idx)]]
		n.X += (a.Y - c.Y) * (a.Z + c.Z)
		n.Y += (a.Z - c.Z) * (a.X + c.X)
		n.Z += (a.X - c.X) * (a.Y + c.Y)
	}
	if !n.IsFinite() {
		return Vec3{}
	}
	return n
}

func project2D(p, n Vec3) [2]float64 {
	ax, ay, az := math.Abs(n.X), math.Abs(n.Y), math.Abs(n.Z)
	switch {
	case az >= ax && az >= ay:
		return [2]float64{p.X, p.Y}
	case ay >= ax:
		return [2]float64{p.Z, p.X}
	default:
		return [2]float64{p.Y, p.Z}
	}
}

func signedArea(pts [][2]float64) float64 {
	var a float64
	for i := range pts {
		p, q := pts[i], pts[(i+1)%len(pts)]
		a += p[0]*q[1] - q[0]*p[1]
	}
	return a / 2
}

func cross2(a, b, c [2]float64) float64 {
	return (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
}
