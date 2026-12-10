package render3d

import (
	"cmp"
	"math"
	"slices"
)

// WithNormals returns a copy of m with per-vertex normals computed from its faces. Faces that
// share an edge are smoothed together when the angle between them is at most crease radians;
// across sharper edges the vertices are split so each side keeps its own normal. A crease of 0
// gives faceted shading and one of π fully smooth shading. Triangles with out-of-range indices
// are dropped.
func (m *Mesh) WithNormals(crease float64) *Mesh {
	if m == nil {
		return nil
	}
	tris := validTriangles(m.Triangles, len(m.Positions))
	ids := weld(m.Positions)
	faceN, weights := faceNormals(m.Positions, tris)
	cornerN := smoothCorners(ids, tris, faceN, weights, math.Cos(min(max(crease, 0), math.Pi)))
	return rebuildWithNormals(m, tris, cornerN)
}

type vertKey struct {
	v uint32
	n Vec3
}

// rebuildWithNormals keeps every vertex at its index with the normal of its first corner and
// appends a copy for each further normal a vertex needs.
func rebuildWithNormals(m *Mesh, tris [][3]uint32, cornerN []Vec3) *Mesh {
	r := normalBuilder{
		src: m,
		out: &Mesh{
			Name:      m.Name,
			Positions: cloneSlice(m.Positions),
			Normals:   make([]Vec3, len(m.Positions)),
			Triangles: make([][3]uint32, len(tris)),
			Edges:     cloneSlice(m.Edges),
		},
		assigned: make([]bool, len(m.Positions)),
		splits:   make(map[vertKey]uint32),
		colors:   len(m.Colors) == len(m.Positions),
	}
	if r.colors {
		r.out.Colors = cloneSlice(m.Colors)
	}
	for t, tri := range tris {
		for k, v := range tri {
			r.out.Triangles[t][k] = r.vertex(v, cornerN[t*3+k])
		}
	}
	for v, ok := range r.assigned {
		if !ok {
			r.out.Normals[v] = Vec3{Y: 1}
		}
	}
	return r.out
}

type normalBuilder struct {
	src      *Mesh
	out      *Mesh
	assigned []bool
	splits   map[vertKey]uint32
	colors   bool
}

// vertex returns the index of vertex v carrying normal n.
func (r *normalBuilder) vertex(v uint32, n Vec3) uint32 {
	if !r.assigned[v] {
		r.assigned[v], r.out.Normals[v] = true, n
		return v
	}
	if r.out.Normals[v] == n {
		return v
	}
	key := vertKey{v, n}
	if idx, ok := r.splits[key]; ok {
		return idx
	}
	idx := uint32(len(r.out.Positions))
	r.splits[key] = idx
	r.out.Positions = append(r.out.Positions, r.src.Positions[v])
	r.out.Normals = append(r.out.Normals, n)
	if r.colors {
		r.out.Colors = append(r.out.Colors, r.src.Colors[v])
	}
	return idx
}

func validTriangles(tris [][3]uint32, n int) [][3]uint32 {
	out := make([][3]uint32, 0, len(tris))
	for _, t := range tris {
		if int64(t[0]) < int64(n) && int64(t[1]) < int64(n) && int64(t[2]) < int64(n) {
			out = append(out, t)
		}
	}
	return out
}

// faceNormals returns unit face normals and per-corner angle weights.
func faceNormals(ps []Vec3, tris [][3]uint32) ([]Vec3, []float64) {
	normals := make([]Vec3, len(tris))
	weights := make([]float64, len(tris)*3)
	for t, tri := range tris {
		a, b, c := ps[tri[0]], ps[tri[1]], ps[tri[2]]
		normals[t] = b.Sub(a).Cross(c.Sub(a)).Normalize()
		weights[t*3] = angleBetween(b.Sub(a), c.Sub(a))
		weights[t*3+1] = angleBetween(c.Sub(b), a.Sub(b))
		weights[t*3+2] = angleBetween(a.Sub(c), b.Sub(c))
	}
	return normals, weights
}

func angleBetween(u, v Vec3) float64 {
	return math.Atan2(u.Cross(v).Len(), u.Dot(v))
}

type cornerLink struct {
	nbr    uint32
	corner int32
}

// smoothCorners computes the normal of every triangle corner by merging the faces around each
// vertex that are joined by edges flatter than the crease.
func smoothCorners(ids []uint32, tris [][3]uint32, faceN []Vec3, weights []float64, cosCrease float64) []Vec3 {
	start, corners := vertexCorners(ids, tris)
	cornerN := make([]Vec3, len(tris)*3)
	var links []cornerLink
	var parent []int32
	var sums []Vec3
	for w := 0; w+1 < len(start); w++ {
		cs := corners[start[w]:start[w+1]]
		if len(cs) == 0 {
			continue
		}
		parent, links = groupCorners(cs, ids, tris, faceN, cosCrease, links[:0], parent[:0])
		sums = slices.Grow(sums[:0], len(cs))[:len(cs)]
		clear(sums)
		var all Vec3
		for i, c := range cs {
			contrib := faceN[c/3].Scale(weights[c])
			sums[find(parent, int32(i))] = sums[find(parent, int32(i))].Add(contrib)
			all = all.Add(contrib)
		}
		fallback := all.Normalize()
		if fallback == (Vec3{}) {
			fallback = Vec3{Y: 1}
		}
		for i, c := range cs {
			n := sums[find(parent, int32(i))].Normalize()
			if n == (Vec3{}) {
				n = fallback
			}
			cornerN[c] = n
		}
	}
	return cornerN
}

// vertexCorners lists the triangle corners (t*3+k) around every welded vertex in CSR form.
func vertexCorners(ids []uint32, tris [][3]uint32) ([]int32, []int32) {
	start := make([]int32, len(ids)+1)
	for _, tri := range tris {
		for _, v := range tri {
			start[ids[v]+1]++
		}
	}
	for i := 1; i < len(start); i++ {
		start[i] += start[i-1]
	}
	fill := slices.Clone(start)
	corners := make([]int32, len(tris)*3)
	for t, tri := range tris {
		for k, v := range tri {
			w := ids[v]
			corners[fill[w]] = int32(t*3 + k)
			fill[w]++
		}
	}
	return start, corners
}

func groupCorners(cs []int32, ids []uint32, tris [][3]uint32, faceN []Vec3, cosCrease float64, links []cornerLink, parent []int32) ([]int32, []cornerLink) {
	for i, c := range cs {
		parent = append(parent, int32(i))
		tri := tris[c/3]
		k := c % 3
		self := ids[tri[k]]
		next, prev := ids[tri[(k+1)%3]], ids[tri[(k+2)%3]]
		if next == self || prev == self || next == prev {
			continue
		}
		links = append(links, cornerLink{next, int32(i)}, cornerLink{prev, int32(i)})
	}
	slices.SortFunc(links, func(a, b cornerLink) int {
		if c := cmp.Compare(a.nbr, b.nbr); c != 0 {
			return c
		}
		return cmp.Compare(a.corner, b.corner)
	})
	for j := 1; j < len(links); j++ {
		a, b := links[j-1], links[j]
		if a.nbr != b.nbr || a.corner == b.corner {
			continue
		}
		if faceN[cs[a.corner]/3].Dot(faceN[cs[b.corner]/3]) >= cosCrease-1e-9 {
			union(parent, a.corner, b.corner)
		}
	}
	return parent, links
}

func find(parent []int32, i int32) int32 {
	for parent[i] != i {
		parent[i] = parent[parent[i]]
		i = parent[i]
	}
	return i
}

func union(parent []int32, a, b int32) {
	ra, rb := find(parent, a), find(parent, b)
	if ra != rb {
		parent[max(ra, rb)] = min(ra, rb)
	}
}
