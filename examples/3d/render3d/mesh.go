package render3d

import (
	"errors"
	"fmt"
	"math"

	"github.com/nickheyer/matrix/style"
)

// Mesh is an indexed triangle mesh in GPU layout: right-handed, Y up, counter-clockwise front
// faces.
//
// Normals and Colors are either empty or hold one entry per position. Edges optionally lists
// the wire edges to draw (polygon outlines, polylines); when it is empty, wireframes use the
// unique edges of Triangles.
type Mesh struct {
	Name      string
	Positions []Vec3
	Normals   []Vec3
	Colors    []style.Color
	Triangles [][3]uint32
	Edges     [][2]uint32
}

// Stats summarizes the size of a mesh.
type Stats struct {
	Vertices  int // Distinct positions
	Triangles int
	Edges     int // Wire edges drawn by the Wireframe shading
}

// DefaultCrease is the crease angle in radians that [Mesh.WithNormals] callers use when they
// have no better value: faces meeting at a sharper angle are shaded as separate facets.
const DefaultCrease = 40 * math.Pi / 180

// Clone returns a deep copy of m.
func (m *Mesh) Clone() *Mesh {
	if m == nil {
		return nil
	}
	return &Mesh{
		Name:      m.Name,
		Positions: cloneSlice(m.Positions),
		Normals:   cloneSlice(m.Normals),
		Colors:    cloneSlice(m.Colors),
		Triangles: cloneSlice(m.Triangles),
		Edges:     cloneSlice(m.Edges),
	}
}

// Validate reports the first structural problem of m: attribute counts that do not match the
// positions, indices out of range, or non-finite coordinates.
func (m *Mesh) Validate() error {
	if m == nil {
		return errors.New("matrix3d: nil mesh")
	}
	n := len(m.Positions)
	if n == 0 {
		return errors.New("matrix3d: mesh has no vertices")
	}
	if len(m.Normals) != 0 && len(m.Normals) != n {
		return fmt.Errorf("matrix3d: mesh has %d normals for %d vertices", len(m.Normals), n)
	}
	if len(m.Colors) != 0 && len(m.Colors) != n {
		return fmt.Errorf("matrix3d: mesh has %d colors for %d vertices", len(m.Colors), n)
	}
	for i, p := range m.Positions {
		if !p.IsFinite() {
			return fmt.Errorf("matrix3d: vertex %d has a non-finite position %v", i, p)
		}
	}
	for i, p := range m.Normals {
		if !p.IsFinite() {
			return fmt.Errorf("matrix3d: vertex %d has a non-finite normal %v", i, p)
		}
	}
	for i, t := range m.Triangles {
		for _, v := range t {
			if int64(v) >= int64(n) {
				return fmt.Errorf("matrix3d: triangle %d references vertex %d of %d", i, v, n)
			}
		}
	}
	for i, e := range m.Edges {
		if int64(e[0]) >= int64(n) || int64(e[1]) >= int64(n) {
			return fmt.Errorf("matrix3d: edge %d references vertex %d of %d", i, max(e[0], e[1]), n)
		}
	}
	return nil
}

// Bounds returns the corners of the axis-aligned box enclosing every position, or two zero
// vectors for a mesh without positions.
func (m *Mesh) Bounds() (lo, hi Vec3) {
	if m == nil || len(m.Positions) == 0 {
		return Vec3{}, Vec3{}
	}
	lo, hi = m.Positions[0], m.Positions[0]
	for _, p := range m.Positions[1:] {
		lo = lo.Min(p)
		hi = hi.Max(p)
	}
	return lo, hi
}

// Normalized returns a copy of m translated so its bounding box is centered on the origin and
// scaled so that its farthest vertex lies on the unit sphere.
func (m *Mesh) Normalized() *Mesh {
	out := m.Clone()
	if out == nil || len(out.Positions) == 0 {
		return out
	}
	center, radius := boundingSphere(out.Positions)
	scale := 1.0
	if radius > 0 {
		scale = 1 / radius
	}
	for i, p := range out.Positions {
		out.Positions[i] = p.Sub(center).Scale(scale)
	}
	return out
}

// WireEdges returns the edges the Wireframe shading draws: Edges when it is set, otherwise
// every distinct triangle edge (vertices at the same position count as one).
func (m *Mesh) WireEdges() [][2]uint32 {
	if m == nil {
		return nil
	}
	if len(m.Edges) > 0 {
		return cloneSlice(m.Edges)
	}
	return uniqueEdges(m.Triangles, weld(m.Positions))
}

// Stats counts the distinct positions, triangles and wire edges of m.
func (m *Mesh) Stats() Stats {
	if m == nil {
		return Stats{}
	}
	ids := weld(m.Positions)
	distinct := 0
	for i, id := range ids {
		if int(id) == i {
			distinct++
		}
	}
	edges := len(m.Edges)
	if edges == 0 {
		edges = len(uniqueEdges(m.Triangles, ids))
	}
	return Stats{Vertices: distinct, Triangles: len(m.Triangles), Edges: edges}
}

func boundingSphere(ps []Vec3) (center Vec3, radius float64) {
	lo, hi := ps[0], ps[0]
	for _, p := range ps[1:] {
		lo = lo.Min(p)
		hi = hi.Max(p)
	}
	center = lo.Add(hi).Scale(0.5)
	var r2 float64
	for _, p := range ps {
		d := p.Sub(center)
		r2 = max(r2, d.Dot(d))
	}
	return center, math.Sqrt(r2)
}

// weld maps every vertex to the lowest index holding the same position.
func weld(ps []Vec3) []uint32 {
	ids := make([]uint32, len(ps))
	seen := make(map[Vec3]uint32, len(ps))
	for i, p := range ps {
		if id, ok := seen[p]; ok {
			ids[i] = id
			continue
		}
		seen[p] = uint32(i)
		ids[i] = uint32(i)
	}
	return ids
}

func uniqueEdges(tris [][3]uint32, ids []uint32) [][2]uint32 {
	seen := make(map[[2]uint32]struct{}, len(tris)*3/2)
	out := make([][2]uint32, 0, len(tris)*3/2)
	for _, t := range tris {
		for k := range 3 {
			a, b := t[k], t[(k+1)%3]
			if int(a) >= len(ids) || int(b) >= len(ids) {
				continue
			}
			ka, kb := ids[a], ids[b]
			if ka == kb {
				continue
			}
			key := [2]uint32{min(ka, kb), max(ka, kb)}
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, [2]uint32{a, b})
		}
	}
	return out
}

func cloneSlice[T any](s []T) []T {
	if s == nil {
		return nil
	}
	return append(make([]T, 0, len(s)), s...)
}
