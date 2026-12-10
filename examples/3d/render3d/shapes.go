package render3d

import "math"

const (
	torusMajor   = 1.05
	torusMinor   = 0.42
	torusRings   = 72
	torusSides   = 36
	torusWireGap = 4
)

// Builtins returns fresh copies of the built-in shapes in display order: [Torus], [Cube],
// [Octahedron] and [Bunny].
func Builtins() []*Mesh {
	return []*Mesh{Torus(), Cube(), Octahedron(), Bunny()}
}

// Torus returns a smooth ring torus lying in the XZ plane, with a quad-grid wireframe.
func Torus() *Mesh {
	m := &Mesh{Name: "Torus"}
	for u := range torusRings {
		theta := 2 * math.Pi * float64(u) / torusRings
		ct, st := math.Cos(theta), math.Sin(theta)
		for v := range torusSides {
			phi := 2 * math.Pi * float64(v) / torusSides
			cp, sp := math.Cos(phi), math.Sin(phi)
			ring := torusMajor + torusMinor*cp
			m.Positions = append(m.Positions, Vec3{ring * ct, torusMinor * sp, ring * st})
			m.Normals = append(m.Normals, Vec3{cp * ct, sp, cp * st})
		}
	}
	at := func(u, v int) uint32 {
		return uint32((u%torusRings)*torusSides + v%torusSides)
	}
	for u := range torusRings {
		for v := range torusSides {
			a, b, c, d := at(u, v), at(u, v+1), at(u+1, v+1), at(u+1, v)
			m.Triangles = append(m.Triangles, [3]uint32{a, b, c}, [3]uint32{a, c, d})
			if u%torusWireGap == 0 {
				m.Edges = append(m.Edges, [2]uint32{a, b})
			}
			if v%torusWireGap == 0 {
				m.Edges = append(m.Edges, [2]uint32{a, d})
			}
		}
	}
	return m
}

// Cube returns a faceted cube spanning -1 to 1 on every axis, with its twelve outline edges.
func Cube() *Mesh {
	m := &Mesh{
		Name: "Cube",
		Positions: []Vec3{
			{-1, -1, -1}, {1, -1, -1}, {1, 1, -1}, {-1, 1, -1},
			{-1, -1, 1}, {1, -1, 1}, {1, 1, 1}, {-1, 1, 1},
		},
		Edges: [][2]uint32{
			{0, 1}, {1, 2}, {2, 3}, {3, 0},
			{4, 5}, {5, 6}, {6, 7}, {7, 4},
			{0, 4}, {1, 5}, {2, 6}, {3, 7},
		},
	}
	for _, q := range [][4]uint32{
		{4, 5, 6, 7}, {1, 0, 3, 2}, {5, 1, 2, 6},
		{0, 4, 7, 3}, {7, 6, 2, 3}, {0, 1, 5, 4},
	} {
		m.Triangles = append(m.Triangles, [3]uint32{q[0], q[1], q[2]}, [3]uint32{q[0], q[2], q[3]})
	}
	return m.WithNormals(0)
}

// Octahedron returns a faceted octahedron, slightly taller than it is wide.
func Octahedron() *Mesh {
	m := &Mesh{
		Name: "Octahedron",
		Positions: []Vec3{
			{0, 1.35, 0}, {0, -1.35, 0},
			{1.2, 0, 0}, {-1.2, 0, 0},
			{0, 0, 1.2}, {0, 0, -1.2},
		},
		Triangles: [][3]uint32{
			{0, 4, 2}, {0, 2, 5}, {0, 5, 3}, {0, 3, 4},
			{1, 2, 4}, {1, 5, 2}, {1, 3, 5}, {1, 4, 3},
		},
	}
	return m.WithNormals(0)
}

// Bunny returns a low-poly faceted rabbit: 187 vertices and 370 triangles, closed and facing
// +Z.
func Bunny() *Mesh {
	m := &Mesh{
		Name:      "Bunny",
		Positions: cloneSlice(bunnyPositions),
		Triangles: cloneSlice(bunnyTriangles),
	}
	return m.WithNormals(0)
}
