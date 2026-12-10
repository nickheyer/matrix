package render3d

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"math"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

var updateGolden = flag.Bool("update", false, "rewrite testdata/golden.txt")

// icosphere returns a unit sphere made by subdividing an icosahedron n times.
func icosphere(n int) *Mesh {
	t := (1 + math.Sqrt(5)) / 2
	m := &Mesh{Name: "Sphere", Positions: []Vec3{
		{-1, t, 0}, {1, t, 0}, {-1, -t, 0}, {1, -t, 0}, {0, -1, t}, {0, 1, t},
		{0, -1, -t}, {0, 1, -t}, {t, 0, -1}, {t, 0, 1}, {-t, 0, -1}, {-t, 0, 1},
	}, Triangles: [][3]uint32{
		{0, 11, 5}, {0, 5, 1}, {0, 1, 7}, {0, 7, 10}, {0, 10, 11}, {1, 5, 9}, {5, 11, 4},
		{11, 10, 2}, {10, 7, 6}, {7, 1, 8}, {3, 9, 4}, {3, 4, 2}, {3, 2, 6}, {3, 6, 8},
		{3, 8, 9}, {4, 9, 5}, {2, 4, 11}, {6, 2, 10}, {8, 6, 7}, {9, 8, 1},
	}}
	for i := range m.Positions {
		m.Positions[i] = m.Positions[i].Normalize()
	}
	for range n {
		mid := map[[2]uint32]uint32{}
		at := func(a, b uint32) uint32 {
			k := [2]uint32{min(a, b), max(a, b)}
			if v, ok := mid[k]; ok {
				return v
			}
			m.Positions = append(m.Positions, m.Positions[a].Add(m.Positions[b]).Normalize())
			mid[k] = uint32(len(m.Positions) - 1)
			return mid[k]
		}
		var next [][3]uint32
		for _, tr := range m.Triangles {
			a, b, c := at(tr[0], tr[1]), at(tr[1], tr[2]), at(tr[2], tr[0])
			next = append(next, [3]uint32{tr[0], a, c}, [3]uint32{tr[1], b, a}, [3]uint32{tr[2], c, b}, [3]uint32{a, b, c})
		}
		m.Triangles = next
	}
	m.Normals = append([]Vec3(nil), m.Positions...)
	return m
}

func render(m *Mesh, w, h int, cam Camera, o Options) (*term.PixelBuffer, *Renderer) {
	r := &Renderer{}
	pb := term.NewPixelBuffer(w, h)
	r.Render(pb, m, cam, o)
	return pb, r
}

func alphaAt(pb *term.PixelBuffer, x, y int) uint8 {
	if x < 0 || y < 0 || x >= pb.Width || y >= pb.Height {
		return 0
	}
	return pb.Pix[(y*pb.Width+x)*4+3]
}

// A closed convex mesh with back faces culled covers every sample of its silhouette exactly
// once at one sample per pixel: shared edges leave neither cracks nor double coverage.
func TestRasterizerIsWatertightWithoutOverlap(t *testing.T) {
	cams := []Camera{DefaultCamera(), {Yaw: 0.31, Pitch: -0.7, Distance: 2.6}, {Yaw: 2.2, Pitch: 1.2}, {Pitch: 0.001}}
	for _, m := range []*Mesh{Cube(), Octahedron(), icosphere(2)} {
		for ci, cam := range cams {
			pb, r := render(m, 173, 117, cam, Options{Cull: true, Workers: 1})
			st := r.st
			counts := make([]int, st.sw*st.sh)
			for c := range st.chunks {
				for i := range st.chunks[c].recs {
					st.chunks[c].recs[i].spans(0, int32(st.sh), func(y, lo, hi int64) {
						for x := lo; x <= hi; x++ {
							counts[int(y)*st.sw+int(x)]++
						}
					})
				}
			}
			for i, n := range counts {
				if n > 1 {
					t.Fatalf("%s cam %d: sample %d covered %d times", m.Name, ci, i, n)
				}
				covered := n > 0
				if (pb.Pix[i*4+3] > 0) != covered {
					t.Fatalf("%s cam %d: sample %d coverage %d but alpha %d", m.Name, ci, i, n, pb.Pix[i*4+3])
				}
			}
			for y := range st.sh {
				runs, in := 0, false
				for x := range st.sw {
					c := counts[y*st.sw+x] > 0
					if c && !in {
						runs++
					}
					in = c
				}
				if runs > 1 {
					t.Fatalf("%s cam %d: row %d has %d covered runs (a crack)", m.Name, ci, y, runs)
				}
			}
		}
	}
}

// The torus is not convex, but its front faces still never overlap one another more than the
// geometry does: each sample is covered by at most two front faces (near and far sides).
func TestRasterizerTorusFrontFacesAtMostTwoDeep(t *testing.T) {
	_, r := render(Torus(), 200, 140, DefaultCamera(), Options{Cull: true, Workers: 1})
	st := r.st
	counts := make([]int, st.sw*st.sh)
	for c := range st.chunks {
		for i := range st.chunks[c].recs {
			st.chunks[c].recs[i].spans(0, int32(st.sh), func(y, lo, hi int64) {
				for x := lo; x <= hi; x++ {
					counts[int(y)*st.sw+int(x)]++
				}
			})
		}
	}
	for i, n := range counts {
		if n > 2 {
			t.Fatalf("sample %d covered by %d front faces", i, n)
		}
	}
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

func merge(ms ...*Mesh) *Mesh {
	out := &Mesh{}
	for _, m := range ms {
		base := uint32(len(out.Positions))
		out.Positions = append(out.Positions, m.Positions...)
		out.Colors = append(out.Colors, m.Colors...)
		for _, t := range m.Triangles {
			out.Triangles = append(out.Triangles, [3]uint32{t[0] + base, t[1] + base, t[2] + base})
		}
	}
	return out
}

func TestNearerSurfaceWinsRegardlessOfOrder(t *testing.T) {
	red, green := style.RGB(255, 0, 0), style.RGB(0, 255, 0)
	near := coloredQuad(0.5, red, false)
	far := coloredQuad(-0.5, green, true)
	far.Positions = []Vec3{{0, 0, -0.5}, {2, 0, -0.5}, {2, 2, -0.5}, {0, 2, -0.5}}
	for _, m := range []*Mesh{merge(near, far), merge(far, near)} {
		pb, _ := render(m, 200, 200, Camera{Distance: 4}, Options{Samples: 2})
		c := pb.Pixel(100, 100)
		if c.R < 128 || c.G > 64 {
			t.Fatalf("overlap shows %v, want the nearer red quad", c)
		}
		if c := pb.Pixel(110, 60); c.G < 64 || c.R > 64 {
			t.Fatalf("far quad outside the overlap shows %v, want green", c)
		}
	}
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

func TestHiddenWireEdgesAreHidden(t *testing.T) {
	cam := DefaultCamera()
	pb, r := render(Cube(), 400, 300, cam, Options{Shading: Wireframe, Samples: 2, Workers: 1})
	st := r.st
	near, far := -1, -1
	for i, v := range st.verts {
		if near < 0 || v.iw > st.verts[near].iw {
			near = i
		}
		if far < 0 || v.iw < st.verts[far].iw {
			far = i
		}
	}
	at := func(i int) (int, int) {
		v := st.verts[i]
		return int(float64(v.x) / sub / float64(st.s)), int(float64(v.y) / sub / float64(st.s))
	}
	if x, y := at(near); alphaAt(pb, x, y) == 0 {
		t.Fatalf("front corner at %d,%d is not drawn", x, y)
	}
	x, y := at(far)
	for dy := -2; dy <= 2; dy++ {
		for dx := -2; dx <= 2; dx++ {
			if a := alphaAt(pb, x+dx, y+dy); a != 0 {
				t.Fatalf("hidden back corner at %d,%d is drawn (alpha %d)", x+dx, y+dy, a)
			}
		}
	}
}

func TestOutputIsIdenticalForAnyWorkerCount(t *testing.T) {
	for _, m := range append(Builtins(), icosphere(3)) {
		for _, sh := range Shadings() {
			one, _ := render(m, 400, 300, DefaultCamera(), Options{Shading: sh, Samples: 2, Workers: 1})
			for _, n := range []int{2, 7, 24} {
				many, _ := render(m, 400, 300, DefaultCamera(), Options{Shading: sh, Samples: 2, Workers: n})
				if !bytes.Equal(one.Pix, many.Pix) {
					t.Fatalf("%s %v: %d workers render differently from one", m.Name, sh, n)
				}
			}
		}
	}
}

func TestRendererReusesItsMemory(t *testing.T) {
	m := Bunny()
	pb := term.NewPixelBuffer(256, 160)
	for _, sh := range Shadings() {
		var r Renderer
		o := Options{Shading: sh, Samples: 2}
		r.Render(pb, m, DefaultCamera(), o)
		if n := testing.AllocsPerRun(20, func() { r.Render(pb, m, DefaultCamera(), o) }); n != 0 {
			t.Fatalf("%v: %v allocations per frame", sh, n)
		}
	}
}

func TestGoldenImages(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("golden hashes are recorded on amd64, where Go never fuses multiply-adds")
	}
	var lines []string
	for _, m := range Builtins() {
		for _, sh := range Shadings() {
			pb, _ := render(m, 96, 72, DefaultCamera(), Options{Shading: sh, Samples: 2, Workers: 3})
			lines = append(lines, fmt.Sprintf("%s %s %016x", m.Name, strings.ReplaceAll(sh.String(), " ", ""), pb.ContentHash()))
		}
	}
	got := strings.Join(lines, "\n") + "\n"
	if *updateGolden {
		if err := os.WriteFile("testdata/golden.txt", []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile("testdata/golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != got {
		sc := bufio.NewScanner(strings.NewReader(got))
		for sc.Scan() {
			if !strings.Contains(string(want), sc.Text()) {
				t.Errorf("golden mismatch: %s", sc.Text())
			}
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

func coverage(pb *term.PixelBuffer) int {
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
	if s := r.Render(term.NewPixelBuffer(0, 5), Cube(), Camera{}, Options{}); s.Width != 0 {
		t.Fatal("empty buffer rendered")
	}
	pb := term.NewPixelBuffer(8, 8)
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
		r.Render(term.NewPixelBuffer(32, 32), bad, DefaultCamera(), Options{Shading: sh})
	}
	cloud := &Mesh{Positions: []Vec3{{0, 0, 0}, {1, 1, 1}, {-1, 0.5, 0}}}
	pb = term.NewPixelBuffer(64, 64)
	if s := r.Render(pb, cloud, DefaultCamera(), Options{Shading: Points}); s.Points != 3 {
		t.Fatalf("point cloud drew %d points", s.Points)
	}
	lines := &Mesh{Positions: cloud.Positions, Edges: [][2]uint32{{0, 1}, {1, 2}}}
	if s := r.Render(pb, lines, DefaultCamera(), Options{Shading: Wireframe}); s.Lines != 2 {
		t.Fatalf("polyline drew %d lines", s.Lines)
	}
}

func TestConcurrentRenderersShareThePool(t *testing.T) {
	want, _ := render(Bunny(), 300, 200, DefaultCamera(), Options{Shading: SolidWire, Samples: 2, Workers: 1})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 3 {
				got, _ := render(Bunny(), 300, 200, DefaultCamera(), Options{Shading: SolidWire, Samples: 2, Workers: 6})
				if !bytes.Equal(got.Pix, want.Pix) {
					t.Error("a concurrent render differs")
				}
			}
		})
	}
	wg.Wait()
}
