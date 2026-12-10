package render3d

import (
	"math"

	"github.com/nickheyer/matrix/style"
)

const lutSize = 4096

var (
	srgbToLinear  = buildSRGBToLinear()
	linearToSRGB8 = buildLinearToSRGB()
)

func buildSRGBToLinear() [256]float32 {
	var t [256]float32
	for i := range t {
		v := float64(i) / 255
		if v <= 0.04045 {
			t[i] = float32(v / 12.92)
		} else {
			t[i] = float32(math.Pow((v+0.055)/1.055, 2.4))
		}
	}
	return t
}

func buildLinearToSRGB() [lutSize + 1]uint8 {
	var t [lutSize + 1]uint8
	for i := range t {
		t[i] = uint8(math.Round(linearToSRGB(float64(i)/lutSize) * 255))
	}
	return t
}

func toSRGB8(v float32) uint8 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return linearToSRGB8[int(v*lutSize+0.5)]
}

func linearColor(c style.Color) [3]float32 {
	r, g, b := c.ResolveRGB()
	return [3]float32{srgbToLinear[r], srgbToLinear[g], srgbToLinear[b]}
}

// lighting is a camera-fixed rig in view space: a warm key light above left, a cool fill from
// the right, a back light for rims, and a sky/ground hemisphere.
type lighting struct {
	base      [3]float32
	near, far [3]float32
	bg        [4]float32
	hasBG     bool
	keyDir    [3]float32
	fillDir   [3]float32
	backDir   [3]float32
	keyCol    [3]float32
	fillCol   [3]float32
	backCol   [3]float32
	sky       [3]float32
	ground    [3]float32
}

func newLighting(o Options) lighting {
	l := lighting{
		base:    linearColor(colorOr(o.Base, style.RGB(200, 204, 212))),
		near:    linearColor(colorOr(o.Near, style.RGB(255, 255, 255))),
		far:     linearColor(colorOr(o.Far, style.RGB(90, 96, 110))),
		keyDir:  unit3(-0.55, 0.65, 0.55),
		fillDir: unit3(0.8, 0.05, 0.45),
		backDir: unit3(0.3, 0.5, -0.8),
		keyCol:  [3]float32{0.92, 0.88, 0.82},
		fillCol: [3]float32{0.22, 0.25, 0.30},
		backCol: [3]float32{0.45, 0.45, 0.48},
		sky:     [3]float32{0.20, 0.22, 0.26},
		ground:  [3]float32{0.08, 0.075, 0.07},
	}
	if o.Shading == SolidWire {
		for k := range 3 {
			l.near[k], l.far[k] = l.base[k]*0.12, l.base[k]*0.2
		}
		if o.Near.IsSet() {
			l.near = linearColor(o.Near)
		}
		if o.Far.IsSet() {
			l.far = linearColor(o.Far)
		}
	}
	if o.Background.IsSet() {
		c := linearColor(o.Background)
		a := float32(1)
		if o.Background.Kind == style.ColorRGB {
			a = float32(o.Background.A) / 255
		}
		l.bg, l.hasBG = [4]float32{c[0], c[1], c[2], a}, true
	}
	return l
}

func unit3(x, y, z float64) [3]float32 {
	v := Vec3{x, y, z}.Normalize()
	return [3]float32{float32(v.X), float32(v.Y), float32(v.Z)}
}

func (st *renderState) background() [4]uint8 {
	if !st.light.hasBG {
		return [4]uint8{}
	}
	bg := st.light.bg
	return [4]uint8{toSRGB8(bg[0]), toSRGB8(bg[1]), toSRGB8(bg[2]), uint8(bg[3]*255 + 0.5)}
}

// shade lights the surface of triangle id at sample coordinates (x, y), returning linear RGB.
func (st *renderState) shade(id uint32, x, y float32) [3]float32 {
	ch := &st.chunks[id>>16]
	r := &ch.recs[id&0xFFFF]
	b := perspectiveWeights(r, x, y)
	va, vb, vc := st.vert(ch, r.v[0]), st.vert(ch, r.v[1]), st.vert(ch, r.v[2])
	var n, p, c [3]float32
	for k := range 3 {
		n[k] = b[0]*va.n[k] + b[1]*vb.n[k] + b[2]*vc.n[k]
		p[k] = b[0]*va.p[k] + b[1]*vb.p[k] + b[2]*vc.p[k]
		c[k] = b[0]*va.c[k] + b[1]*vb.c[k] + b[2]*vc.c[k]
	}
	if !st.hasNormals {
		n = r.fn
	}
	if r.back {
		n = [3]float32{-n[0], -n[1], -n[2]}
	}
	return st.light.apply(normalize3(n), normalize3([3]float32{-p[0], -p[1], -p[2]}), c)
}

// perspectiveWeights returns perspective-correct barycentric weights at sample coordinates.
func perspectiveWeights(r *rtri, x, y float32) [3]float32 {
	if r.invArea == 0 {
		return [3]float32{1, 0, 0}
	}
	w0 := (r.dx21*(y-r.by1) - r.dy21*(x-r.bx1)) * r.invArea
	w1 := (r.dx02*(y-r.by2) - r.dy02*(x-r.bx2)) * r.invArea
	w2 := 1 - w0 - w1
	q0 := max(w0, 0) * r.z[0]
	q1 := max(w1, 0) * r.z[1]
	q2 := max(w2, 0) * r.z[2]
	s := q0 + q1 + q2
	if !(s > 0) {
		return [3]float32{1, 0, 0}
	}
	inv := 1 / s
	return [3]float32{q0 * inv, q1 * inv, q2 * inv}
}

func (l *lighting) apply(n, v, albedo [3]float32) [3]float32 {
	ndv := max(dot3(n, v), 0)
	hemi := 0.5 + 0.5*n[1]
	kd := max(dot3(n, l.keyDir), 0)
	fd := max(dot3(n, l.fillDir), 0)
	bd := max(dot3(n, l.backDir), 0)
	var ks, fs float32
	if kd > 0 {
		ks = specular(n, l.keyDir, v) * 0.32
	}
	if fd > 0 {
		fs = specular(n, l.fillDir, v) * 0.06
	}
	rim := 1 - ndv
	rim = rim * rim * rim * 0.18
	var out [3]float32
	for k := range 3 {
		amb := l.ground[k] + (l.sky[k]-l.ground[k])*hemi
		diffuse := amb + kd*l.keyCol[k] + fd*l.fillCol[k] + bd*l.backCol[k]
		out[k] = shoulder(albedo[k]*diffuse + ks*l.keyCol[k] + fs + rim*l.sky[k]*3)
	}
	return out
}

// specular is a Blinn-Phong lobe with exponent 40 (caller guarantees dot3(n, light) > 0).
func specular(n, light, v [3]float32) float32 {
	h := normalize3([3]float32{light[0] + v[0], light[1] + v[1], light[2] + v[2]})
	x := max(dot3(n, h), 0)
	x2 := x * x
	x4 := x2 * x2
	x8 := x4 * x4
	x32 := x8 * x8 * x8 * x8
	return x32 * x8
}

// shoulder compresses highlights above 0.8 smoothly toward 1 instead of clipping them.
func shoulder(v float32) float32 {
	const knee = 0.8
	if v <= knee {
		return max(v, 0)
	}
	d := (v - knee) / (1 - knee)
	return knee + (1-knee)*(d/(1+d))
}

func dot3(a, b [3]float32) float32 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

func normalize3(v [3]float32) [3]float32 {
	l := dot3(v, v)
	if !(l > 0) {
		return [3]float32{0, 0, 1}
	}
	inv := float32(1 / math.Sqrt(float64(l)))
	return [3]float32{v[0] * inv, v[1] * inv, v[2] * inv}
}

func (st *renderState) resolveBand(k int) {
	py0 := k * bandRows
	py1 := min(py0+bandRows, st.h)
	bg := st.background()
	pix := st.dst.Pix
	for py := py0; py < py1; py++ {
		for px := range st.w {
			off := (py*st.w + px) * 4
			if !st.surface() {
				copy(pix[off:off+4], bg[:])
				continue
			}
			st.resolvePixel(px, py, pix[off:off+4:off+4], bg)
		}
	}
}

// resolvePixel averages a pixel's samples in linear light with premultiplied alpha, shading
// each distinct triangle once at the centroid of the samples it covers.
func (st *renderState) resolvePixel(px, py int, out []byte, bg [4]uint8) {
	s := st.s
	base := py*s*st.sw + px*s
	first := st.ids[base]
	uniform := true
	for sy := 0; sy < s && uniform; sy++ {
		for _, id := range st.ids[base+sy*st.sw : base+sy*st.sw+s] {
			if id != first {
				uniform = false
				break
			}
		}
	}
	if uniform {
		if first == noTri {
			copy(out, bg[:])
			return
		}
		c := st.shade(first, float32(px*s)+float32(s)*0.5, float32(py*s)+float32(s)*0.5)
		out[0], out[1], out[2], out[3] = toSRGB8(c[0]), toSRGB8(c[1]), toSRGB8(c[2]), 255
		return
	}
	var (
		ids        [MaxSamples * MaxSamples]uint32
		cnt        [MaxSamples * MaxSamples]float32
		sumX, sumY [MaxSamples * MaxSamples]float32
		n          int
	)
	for sy := range s {
		for sx := range s {
			id := st.ids[base+sy*st.sw+sx]
			j := 0
			for j < n && ids[j] != id {
				j++
			}
			if j == n {
				ids[j], n = id, n+1
			}
			cnt[j]++
			sumX[j] += float32(px*s+sx) + 0.5
			sumY[j] += float32(py*s+sy) + 0.5
		}
	}
	var acc [3]float32
	var alpha float32
	for j := range n {
		if ids[j] == noTri {
			if st.light.hasBG {
				a := st.light.bg[3] * cnt[j]
				acc[0], acc[1], acc[2] = acc[0]+st.light.bg[0]*a, acc[1]+st.light.bg[1]*a, acc[2]+st.light.bg[2]*a
				alpha += a
			}
			continue
		}
		c := st.shade(ids[j], sumX[j]/cnt[j], sumY[j]/cnt[j])
		acc[0], acc[1], acc[2] = acc[0]+c[0]*cnt[j], acc[1]+c[1]*cnt[j], acc[2]+c[2]*cnt[j]
		alpha += cnt[j]
	}
	if !(alpha > 0) {
		out[0], out[1], out[2], out[3] = 0, 0, 0, 0
		return
	}
	inv := 1 / alpha
	out[0], out[1], out[2] = toSRGB8(acc[0]*inv), toSRGB8(acc[1]*inv), toSRGB8(acc[2]*inv)
	out[3] = uint8(alpha/float32(s*s)*255 + 0.5)
}
