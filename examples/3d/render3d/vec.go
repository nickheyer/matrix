package render3d

import "math"

// Vec3 is a point or direction in three-dimensional space.
type Vec3 struct {
	X, Y, Z float64
}

// Add returns a + b.
func (a Vec3) Add(b Vec3) Vec3 { return Vec3{a.X + b.X, a.Y + b.Y, a.Z + b.Z} }

// Sub returns a - b.
func (a Vec3) Sub(b Vec3) Vec3 { return Vec3{a.X - b.X, a.Y - b.Y, a.Z - b.Z} }

// Scale returns a multiplied by s.
func (a Vec3) Scale(s float64) Vec3 { return Vec3{a.X * s, a.Y * s, a.Z * s} }

// Dot returns the dot product of a and b.
func (a Vec3) Dot(b Vec3) float64 { return a.X*b.X + a.Y*b.Y + a.Z*b.Z }

// Cross returns the cross product a × b.
func (a Vec3) Cross(b Vec3) Vec3 {
	return Vec3{a.Y*b.Z - a.Z*b.Y, a.Z*b.X - a.X*b.Z, a.X*b.Y - a.Y*b.X}
}

// Len returns the Euclidean length of a.
func (a Vec3) Len() float64 { return math.Sqrt(a.Dot(a)) }

// Normalize returns a scaled to unit length, or the zero vector if a has no length.
func (a Vec3) Normalize() Vec3 {
	l := a.Len()
	if l == 0 || math.IsNaN(l) || math.IsInf(l, 0) {
		return Vec3{}
	}
	return a.Scale(1 / l)
}

// Lerp returns the linear interpolation a + (b - a) * t.
func (a Vec3) Lerp(b Vec3, t float64) Vec3 {
	return Vec3{a.X + (b.X-a.X)*t, a.Y + (b.Y-a.Y)*t, a.Z + (b.Z-a.Z)*t}
}

// Min returns the component-wise minimum of a and b.
func (a Vec3) Min(b Vec3) Vec3 { return Vec3{min(a.X, b.X), min(a.Y, b.Y), min(a.Z, b.Z)} }

// Max returns the component-wise maximum of a and b.
func (a Vec3) Max(b Vec3) Vec3 { return Vec3{max(a.X, b.X), max(a.Y, b.Y), max(a.Z, b.Z)} }

// IsFinite reports whether no component of a is NaN or infinite.
func (a Vec3) IsFinite() bool {
	return finite(a.X) && finite(a.Y) && finite(a.Z)
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// mat4 is a row-major affine transform applied to column vectors.
type mat4 [16]float64

func identity() mat4 {
	return mat4{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}
}

func (m mat4) mul(o mat4) mat4 {
	var r mat4
	for i := range 4 {
		for j := range 4 {
			var s float64
			for k := range 4 {
				s += m[i*4+k] * o[k*4+j]
			}
			r[i*4+j] = s
		}
	}
	return r
}

func (m mat4) point(p Vec3) Vec3 {
	return Vec3{
		m[0]*p.X + m[1]*p.Y + m[2]*p.Z + m[3],
		m[4]*p.X + m[5]*p.Y + m[6]*p.Z + m[7],
		m[8]*p.X + m[9]*p.Y + m[10]*p.Z + m[11],
	}
}

func (m mat4) dir(d Vec3) Vec3 {
	return Vec3{
		m[0]*d.X + m[1]*d.Y + m[2]*d.Z,
		m[4]*d.X + m[5]*d.Y + m[6]*d.Z,
		m[8]*d.X + m[9]*d.Y + m[10]*d.Z,
	}
}

func (m mat4) det3() float64 {
	return m[0]*(m[5]*m[10]-m[6]*m[9]) - m[1]*(m[4]*m[10]-m[6]*m[8]) + m[2]*(m[4]*m[9]-m[5]*m[8])
}

// normalMatrix returns the inverse transpose of the upper 3x3 block, for transforming normals.
func (m mat4) normalMatrix() mat4 {
	d := m.det3()
	if d == 0 || !finite(d) {
		return identity()
	}
	inv := 1 / d
	return mat4{
		(m[5]*m[10] - m[6]*m[9]) * inv, (m[6]*m[8] - m[4]*m[10]) * inv, (m[4]*m[9] - m[5]*m[8]) * inv, 0,
		(m[2]*m[9] - m[1]*m[10]) * inv, (m[0]*m[10] - m[2]*m[8]) * inv, (m[1]*m[8] - m[0]*m[9]) * inv, 0,
		(m[1]*m[6] - m[2]*m[5]) * inv, (m[2]*m[4] - m[0]*m[6]) * inv, (m[0]*m[5] - m[1]*m[4]) * inv, 0,
		0, 0, 0, 1,
	}
}

func translation(t Vec3) mat4 {
	m := identity()
	m[3], m[7], m[11] = t.X, t.Y, t.Z
	return m
}

func scaling(s Vec3) mat4 {
	m := identity()
	m[0], m[5], m[10] = s.X, s.Y, s.Z
	return m
}

// rotationQuat builds a rotation from the unit quaternion (x, y, z, w).
func rotationQuat(x, y, z, w float64) mat4 {
	n := math.Sqrt(x*x + y*y + z*z + w*w)
	if n == 0 || !finite(n) {
		return identity()
	}
	x, y, z, w = x/n, y/n, z/n, w/n
	return mat4{
		1 - 2*(y*y+z*z), 2 * (x*y - z*w), 2 * (x*z + y*w), 0,
		2 * (x*y + z*w), 1 - 2*(x*x+z*z), 2 * (y*z - x*w), 0,
		2 * (x*z - y*w), 2 * (y*z + x*w), 1 - 2*(x*x+y*y), 0,
		0, 0, 0, 1,
	}
}
