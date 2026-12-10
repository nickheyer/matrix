package render3d

// meshCache holds what a renderer derives from a mesh, kept while the same mesh is drawn.
type meshCache struct {
	key    cacheKey
	mesh   *Mesh
	center Vec3
	radius float64
	weld   []uint32
	edges  [][2]uint32
	points []uint32
	welded bool
	wired  bool
	dotted bool
}

type cacheKey struct {
	mesh  *Mesh
	pos   *Vec3
	tri   *[3]uint32
	edge  *[2]uint32
	npos  int
	ntri  int
	nedge int
}

func keyOf(m *Mesh) cacheKey {
	k := cacheKey{mesh: m, npos: len(m.Positions), ntri: len(m.Triangles), nedge: len(m.Edges)}
	if k.npos > 0 {
		k.pos = &m.Positions[0]
	}
	if k.ntri > 0 {
		k.tri = &m.Triangles[0]
	}
	if k.nedge > 0 {
		k.edge = &m.Edges[0]
	}
	return k
}

func (c *meshCache) update(m *Mesh, edges, points bool) {
	c.mesh = m
	if key := keyOf(m); key != c.key {
		*c = meshCache{key: key, mesh: m, weld: c.weld[:0], edges: c.edges[:0], points: c.points[:0]}
		c.center, c.radius = boundingSphere(m.Positions)
	}
	if (edges || points) && !c.welded {
		c.weld, c.welded = weld(m.Positions), true
	}
	if edges && !c.wired {
		c.wired = true
		if len(m.Edges) > 0 {
			c.edges = m.Edges
		} else {
			c.edges = uniqueEdges(m.Triangles, c.weld)
		}
	}
	if points && !c.dotted {
		c.dotted = true
		for i, id := range c.weld {
			if int(id) == i {
				c.points = append(c.points, uint32(i))
			}
		}
	}
}
