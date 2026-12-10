package render3d

import (
	"bytes"
	"math"
	"testing"

	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func render(m *Mesh, w, h int, cam Camera, o Options) (*graphics.PixelBuffer, *Renderer) {
	r := &Renderer{}
	pb := graphics.NewPixelBuffer(w, h)
	r.Render(pb, m, cam, o)
	return pb, r
}

func alphaAt(pb *graphics.PixelBuffer, x, y int) uint8 {
	if x < 0 || y < 0 || x >= pb.Width || y >= pb.Height {
		return 0
	}
	return pb.Pix[(y*pb.Width+x)*4+3]
}

func TestSphereSilhouetteIsRoundForEveryMethodAspect(t *testing.T) {
	sphere := icosphere(4)
	for _, caps := range []term.Capabilities{{KittyGraphics: true, Sixel: true}, {KittyGraphics: true, CellWidthPx: 9, CellHeightPx: 20}} {
		for _, method := range Methods() {
			aspect := method.PixelAspect(caps)
			sx, sy := method.Subcells(caps)
			w, h := 30*sx, 12*sy
			if method.Native() {
				w, h = 360, 220
			}
			pb, _ := render(sphere, w, h, Camera{Distance: 3}, Options{Samples: 4, PixelAspect: aspect})
			var across, down float64
			for x := range w {
				across += float64(alphaAt(pb, x, h/2)) / 255
			}
			for y := range h {
				down += float64(alphaAt(pb, w/2, y)) / 255
			}
			wide, tall := across*aspect, down
			if tol := max(1, aspect); math.Abs(wide-tall) > tol {
				t.Errorf("%v (aspect %.3f, %dx%d): sphere is %.2f wide and %.2f tall", method, aspect, w, h, wide, tall)
			}
		}
	}
}

func coloredQuad(z float64, c style.Color, flip bool) *Mesh {
	m := &Mesh{
		Positions: []Vec3{{-1, -1, z}, {1, -1, z}, {1, 1, z}, {-1, 1, z}},
		Colors:    []style.Color{c, c, c, c},
		Triangles: [][3]uint32{{0, 1, 2}, {0, 2, 3}},
	}
	if flip {
		m.Triangles = [][3]uint32{{0, 2, 1}, {0, 3, 2}}
	}
	return m
}

// With the camera inside a closed mesh every ray hits a wall: near-plane clipping must leave
// no pixel uncovered and produce no garbage.
func TestCameraInsideClosedMeshCoversEveryPixel(t *testing.T) {
	for _, dist := range []float64{0.5, 0.2, 0.05, 1e-3} {
		for _, sh := range Shadings() {
			cam := Camera{Yaw: 0.4, Pitch: 0.3, Distance: dist, FOV: 1.6}
			pb, r := render(Cube(), 120, 90, cam, Options{Shading: sh, Samples: 2})
			if sh == Solid {
				for i := 3; i < len(pb.Pix); i += 4 {
					if pb.Pix[i] != 255 {
						t.Fatalf("distance %v: pixel %d not covered (alpha %d)", dist, i/4, pb.Pix[i])
					}
				}
			}
			if tris, _, _ := r.st.counts(); tris == 0 {
				t.Fatalf("distance %v %v: nothing rasterized", dist, sh)
			}
		}
	}
}

func TestDegenerateCamerasDoNotPanic(t *testing.T) {
	cams := []Camera{
		{Pitch: math.Pi / 2}, {Pitch: -math.Pi / 2}, {Yaw: math.NaN(), Pitch: math.Inf(1)},
		{Distance: math.Inf(1)}, {FOV: 4}, {Target: Vec3{math.NaN(), 0, 0}}, {Distance: 1e9},
	}
	for _, cam := range cams {
		for _, sh := range Shadings() {
			render(Bunny(), 64, 48, cam, Options{Shading: sh, Samples: 2})
		}
	}
}

func TestRenderOptions(t *testing.T) {
	bg := style.RGB(10, 20, 30)
	pb, _ := render(Cube(), 64, 48, DefaultCamera(), Options{Background: bg})
	if c := pb.Pixel(0, 0); c != bg {
		t.Fatalf("background pixel %v, want %v", c, bg)
	}
	pb, _ = render(Cube(), 64, 48, DefaultCamera(), Options{Background: style.RGBA(10, 20, 30, 128), Samples: 2})
	if a := alphaAt(pb, 0, 0); a != 128 {
		t.Fatalf("translucent background alpha %d", a)
	}
	open := coloredQuad(0, style.RGB(200, 200, 200), true)
	if pb, _ := render(open, 64, 48, Camera{}, Options{Cull: true}); alphaAt(pb, 32, 24) != 0 {
		t.Fatal("culling kept a back face")
	}
	if pb, _ := render(open, 64, 48, Camera{}, Options{}); alphaAt(pb, 32, 24) != 255 {
		t.Fatal("two-sided lighting dropped a back face")
	}
	flat := &Mesh{Positions: Cube().Positions, Triangles: Cube().Triangles}
	pb, _ = render(flat, 64, 48, DefaultCamera(), Options{Base: style.RGB(255, 0, 0)})
	if c := pb.Pixel(32, 24); c.R <= c.G || c.R <= c.B {
		t.Fatalf("base color not applied: %v", c)
	}
	up, _ := render(Torus(), 64, 64, Camera{}, Options{Up: UpZ})
	side, _ := render(Torus(), 64, 64, Camera{}, Options{})
	if bytes.Equal(up.Pix, side.Pix) {
		t.Fatal("UpZ did not change the view")
	}
	thick, _ := render(Cube(), 64, 48, DefaultCamera(), Options{Shading: Wireframe, LineWidth: 4})
	thin, _ := render(Cube(), 64, 48, DefaultCamera(), Options{Shading: Wireframe, LineWidth: 1})
	if coverage(thick) <= coverage(thin) {
		t.Fatal("LineWidth had no effect")
	}
	big, _ := render(Cube(), 64, 48, DefaultCamera(), Options{Shading: Points, PointSize: 8})
	small, _ := render(Cube(), 64, 48, DefaultCamera(), Options{Shading: Points, PointSize: 2})
	if coverage(big) <= coverage(small) {
		t.Fatal("PointSize had no effect")
	}
}

func coverage(pb *graphics.PixelBuffer) int {
	n := 0
	for i := 3; i < len(pb.Pix); i += 4 {
		n += int(pb.Pix[i])
	}
	return n
}

func TestRenderDegenerateInput(t *testing.T) {
	var r Renderer
	if s := r.Render(nil, Cube(), Camera{}, Options{}); s.Width != 0 {
		t.Fatal("nil buffer rendered")
	}
	if s := r.Render(graphics.NewPixelBuffer(0, 5), Cube(), Camera{}, Options{}); s.Width != 0 {
		t.Fatal("empty buffer rendered")
	}
	pb := graphics.NewPixelBuffer(8, 8)
	pb.Clear(style.RGB(1, 2, 3))
	r.Render(pb, nil, Camera{}, Options{})
	if alphaAt(pb, 3, 3) != 0 {
		t.Fatal("nil mesh left old pixels")
	}
	r.Render(pb, &Mesh{}, Camera{}, Options{Background: style.RGB(9, 9, 9)})
	if pb.Pixel(3, 3) != style.RGB(9, 9, 9) {
		t.Fatal("empty mesh did not clear to the background")
	}
	bad := &Mesh{
		Positions: []Vec3{{0, 0, 0}, {1, 0, 0}, {math.NaN(), 1, 0}, {0, math.Inf(1), 0}},
		Triangles: [][3]uint32{{0, 1, 2}, {0, 1, 9}, {1, 2, 3}},
		Edges:     [][2]uint32{{0, 7}, {0, 1}},
	}
	for _, sh := range Shadings() {
		r.Render(graphics.NewPixelBuffer(32, 32), bad, DefaultCamera(), Options{Shading: sh})
	}
	cloud := &Mesh{Positions: []Vec3{{0, 0, 0}, {1, 1, 1}, {-1, 0.5, 0}}}
	pb = graphics.NewPixelBuffer(64, 64)
	if s := r.Render(pb, cloud, DefaultCamera(), Options{Shading: Points}); s.Points != 3 {
		t.Fatalf("point cloud drew %d points", s.Points)
	}
	lines := &Mesh{Positions: cloud.Positions, Edges: [][2]uint32{{0, 1}, {1, 2}}}
	if s := r.Render(pb, lines, DefaultCamera(), Options{Shading: Wireframe}); s.Lines != 2 {
		t.Fatalf("polyline drew %d lines", s.Lines)
	}
}

func benchRender(b *testing.B, m *Mesh, w, h int, opts Options) {
	var r Renderer
	pb := graphics.NewPixelBuffer(w, h)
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
