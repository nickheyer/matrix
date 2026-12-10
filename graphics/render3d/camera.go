package render3d

import "math"

const (
	// DefaultDistance is the camera distance a zero [Camera.Distance] stands for, in radii of
	// the model's bounding sphere.
	DefaultDistance = 3.4
	// DefaultFOV is the field of view a zero [Camera.FOV] stands for, in radians.
	DefaultFOV = 40 * math.Pi / 180

	nearPlane = 0.01
)

// UpAxis names the axis a model treats as up.
type UpAxis uint8

const (
	// UpY is the glTF, OBJ and Matrix convention.
	UpY UpAxis = iota
	// UpZ is the convention of most CAD tools and STL files.
	UpZ
)

// String returns "Y" or "Z".
func (a UpAxis) String() string {
	if a == UpZ {
		return "Z"
	}
	return "Y"
}

// Camera is an orbit camera around a model. The model is first fitted into a unit sphere at
// the origin, so distances do not depend on the model's own units. The zero value looks at
// the model from the front.
type Camera struct {
	Yaw      float64 // Rotation about the up axis in radians; positive moves the camera toward +X
	Pitch    float64 // Elevation in radians; positive looks down from above
	Distance float64 // Distance from Target in bounding-sphere radii; 0 means DefaultDistance
	FOV      float64 // Field of view across the shorter image side in radians; 0 means DefaultFOV
	Target   Vec3    // Orbit center, in bounding-sphere radii from the model's center
}

// DefaultCamera returns a three-quarter view from slightly above.
func DefaultCamera() Camera {
	return Camera{Yaw: 0.6, Pitch: 0.35, Distance: DefaultDistance, FOV: DefaultFOV}
}

func (c Camera) distance() float64 {
	if c.Distance > 0 && finite(c.Distance) {
		return c.Distance
	}
	return DefaultDistance
}

func (c Camera) fov() float64 {
	if c.FOV > 0 && c.FOV < math.Pi && finite(c.FOV) {
		return c.FOV
	}
	return DefaultFOV
}

// view is the transform from fitted model space to camera space: camera at the origin looking
// down -Z with +Y up.
type view struct {
	model    mat4 // model space -> view space
	normal   mat4 // model normals -> view normals
	fx, fy   float64
	sw, sh   float64
	guard    float64
	distance float64
}

func newView(c Camera, center Vec3, radius float64, up UpAxis, sw, sh int, pixelAspect float64) view {
	scale := 1.0
	if radius > 0 && finite(radius) {
		scale = 1 / radius
	}
	fit := scaling(Vec3{scale, scale, scale}).mul(translation(center.Scale(-1)))
	if up == UpZ {
		fit = mat4{1, 0, 0, 0, 0, 0, 1, 0, 0, -1, 0, 0, 0, 0, 0, 1}.mul(fit)
	}
	yaw, pitch := c.Yaw, c.Pitch
	if !finite(yaw) {
		yaw = 0
	}
	if !finite(pitch) {
		pitch = 0
	}
	back := Vec3{math.Cos(pitch) * math.Sin(yaw), math.Sin(pitch), math.Cos(pitch) * math.Cos(yaw)}
	right := Vec3{math.Cos(yaw), 0, -math.Sin(yaw)}
	upv := back.Cross(right)
	target := c.Target
	if !target.IsFinite() {
		target = Vec3{}
	}
	eye := target.Add(back.Scale(c.distance()))
	look := mat4{
		right.X, right.Y, right.Z, -right.Dot(eye),
		upv.X, upv.Y, upv.Z, -upv.Dot(eye),
		back.X, back.Y, back.Z, -back.Dot(eye),
		0, 0, 0, 1,
	}
	v := view{model: look.mul(fit), sw: float64(sw), sh: float64(sh), guard: 4, distance: eye.Len()}
	v.normal = v.model.normalMatrix()
	f := 1 / math.Tan(c.fov()/2)
	aspect := float64(sw) * pixelAspect / float64(sh)
	if aspect >= 1 {
		v.fx, v.fy = f/aspect, f
	} else {
		v.fx, v.fy = f, f*aspect
	}
	return v
}
