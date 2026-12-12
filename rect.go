package matrix

// Rect defines an axis-aligned rectangle in terminal cell coordinates.
type Rect struct {
	X, Y, W, H int
}

// Empty reports whether the rectangle has zero or negative area.
func (r Rect) Empty() bool { return r.W <= 0 || r.H <= 0 }

// Right returns the exclusive right edge X + W.
func (r Rect) Right() int { return r.X + r.W }

// Bottom returns the exclusive bottom edge Y + H.
func (r Rect) Bottom() int { return r.Y + r.H }

// Contains reports whether cell coordinate (x, y) lies within r.
func (r Rect) Contains(x, y int) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

// Intersect returns the overlapping rectangle of r and o, or the zero [Rect] if disjoint.
func (r Rect) Intersect(o Rect) Rect {
	x1 := max(r.X, o.X)
	y1 := max(r.Y, o.Y)
	x2 := min(r.X+r.W, o.X+o.W)
	y2 := min(r.Y+r.H, o.Y+o.H)
	if x2 <= x1 || y2 <= y1 {
		return Rect{}
	}
	return Rect{X: x1, Y: y1, W: x2 - x1, H: y2 - y1}
}

// Union returns the smallest bounding rectangle enclosing both r and o. Empty operands are ignored.
func (r Rect) Union(o Rect) Rect {
	if r.Empty() {
		return o
	}
	if o.Empty() {
		return r
	}
	x1 := min(r.X, o.X)
	y1 := min(r.Y, o.Y)
	x2 := max(r.X+r.W, o.X+o.W)
	y2 := max(r.Y+r.H, o.Y+o.H)
	return Rect{X: x1, Y: y1, W: x2 - x1, H: y2 - y1}
}

// Inset shrinks r by edge insets e, clamping width and height to zero.
func (r Rect) Inset(e Edges) Rect {
	return Rect{
		X: r.X + e.Left,
		Y: r.Y + e.Top,
		W: max(0, r.W-e.Horizontal()),
		H: max(0, r.H-e.Vertical()),
	}
}

// InsetAll shrinks r uniformly by n cells on all four sides, clamping width and height to zero.
func (r Rect) InsetAll(n int) Rect {
	return r.Inset(Pad(n))
}
