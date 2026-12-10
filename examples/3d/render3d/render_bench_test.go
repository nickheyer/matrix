package render3d

import (
	"math"
	"testing"

	"github.com/nickheyer/matrix/term"
)

// torusKnot returns a smooth (p, q) torus knot tube with rings x sides quads.
func torusKnot(rings, sides int) *Mesh {
	const p, q, tube = 2, 3, 0.22
	curve := func(t float64) Vec3 {
		r := 0.75 + 0.25*math.Cos(q*t)
		return Vec3{r * math.Cos(p*t), 0.25 * math.Sin(q*t), r * math.Sin(p*t)}
	}
	m := &Mesh{Name: "Knot"}
	for i := range rings {
		t := 2 * math.Pi * float64(i) / float64(rings)
		c, next := curve(t), curve(t+1e-3)
		tangent := next.Sub(c).Normalize()
		normal := tangent.Cross(Vec3{Y: 1}).Normalize()
		binormal := normal.Cross(tangent)
		for j := range sides {
			a := 2 * math.Pi * float64(j) / float64(sides)
			n := normal.Scale(math.Cos(a)).Add(binormal.Scale(math.Sin(a)))
			m.Positions = append(m.Positions, c.Add(n.Scale(tube)))
			m.Normals = append(m.Normals, n)
		}
	}
	at := func(i, j int) uint32 { return uint32((i%rings)*sides + j%sides) }
	for i := range rings {
		for j := range sides {
			a, b, c, d := at(i, j), at(i+1, j), at(i+1, j+1), at(i, j+1)
			m.Triangles = append(m.Triangles, [3]uint32{a, b, c}, [3]uint32{a, c, d})
		}
	}
	return m
}

func benchRender(b *testing.B, m *Mesh, w, h int, opts Options) {
	var r Renderer
	pb := term.NewPixelBuffer(w, h)
	r.Render(pb, m, DefaultCamera(), opts)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		r.Render(pb, m, DefaultCamera(), opts)
	}
}

func BenchmarkRenderBunnySolid(b *testing.B) {
	benchRender(b, Bunny(), 1280, 800, Options{Samples: 2})
}

func BenchmarkRenderKnot70kSolid(b *testing.B) {
	m := torusKnot(700, 50)
	if len(m.Triangles) != 70000 {
		b.Fatalf("knot has %d triangles", len(m.Triangles))
	}
	benchRender(b, m, 1280, 800, Options{Samples: 2})
}

func BenchmarkRenderTorusSolidWire(b *testing.B) {
	benchRender(b, Torus(), 1280, 800, Options{Shading: SolidWire, Samples: 2})
}

func BenchmarkRenderBunnyWireframe(b *testing.B) {
	benchRender(b, Bunny(), 1280, 800, Options{Shading: Wireframe, Samples: 2})
}

func BenchmarkRenderTorusPoints(b *testing.B) {
	benchRender(b, Torus(), 1280, 800, Options{Shading: Points, Samples: 2})
}

func BenchmarkRenderBunnySolidSerial(b *testing.B) {
	benchRender(b, Bunny(), 1280, 800, Options{Samples: 2, Workers: 1})
}
