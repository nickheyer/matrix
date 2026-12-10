package render3d

import (
	"errors"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
)

func TestOBJCubeWithMaterialsNormalsAndQuads(t *testing.T) {
	m := load(t, "cube.obj")
	if m.Name != "Cube" {
		t.Fatalf("name %q, want the o statement's", m.Name)
	}
	if len(m.Triangles) != 12 || len(m.Positions) != 24 || len(m.Normals) != 24 {
		t.Fatalf("got %d triangles, %d vertices, %d normals", len(m.Triangles), len(m.Positions), len(m.Normals))
	}
	if len(m.Edges) != 12 {
		t.Fatalf("quad outlines give %d wire edges, want 12 (no diagonals)", len(m.Edges))
	}
	if v := signedVolume(m); math.Abs(v-8) > 1e-9 {
		t.Fatalf("signed volume %v, want 8 (outward winding)", v)
	}
	red, blue := style.RGBA(255, 0, 0, 255), style.RGBA(0, 0, 255, 255)
	counts := map[style.Color]int{}
	for _, c := range m.Colors {
		counts[c]++
	}
	if counts[red] != 16 || counts[blue] != 8 {
		t.Fatalf("material colors %v", counts)
	}
	for i, n := range m.Normals {
		p := m.Positions[i]
		if p.Dot(n) <= 0 {
			t.Fatalf("normal %v at %v points inward", n, p)
		}
	}
	bare, err := Decode(strings.NewReader(mustRead(t, "testdata/cube.obj")), FormatOBJ)
	if err != nil {
		t.Fatal(err)
	}
	if len(bare.Colors) != 0 {
		t.Fatal("materials were read without a file system")
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestOBJIndexFormsAndCRLF(t *testing.T) {
	m := load(t, "forms.obj")
	if len(m.Triangles) != 4 {
		t.Fatalf("%d triangles", len(m.Triangles))
	}
	if len(m.Normals) != 0 {
		t.Fatal("normals kept although some corners have none")
	}
	if len(m.Positions) != 8 {
		t.Fatalf("%d vertices, want 8 (4 plain + 4 with a normal)", len(m.Positions))
	}
	want := [][3]Vec3{
		{{0, 0, 0}, {1, 0, 0}, {1, 1, 0}},
		{{0, 0, 0}, {1, 1, 0}, {0, 1, 0}},
		{{0, 0, 0}, {1, 0, 0}, {1, 1, 0}},
		{{0, 0, 0}, {1, 1, 0}, {0, 1, 0}},
	}
	for i, tri := range m.Triangles {
		for k := range 3 {
			if got := m.Positions[tri[k]]; got != want[i][k] {
				t.Fatalf("triangle %d corner %d at %v, want %v", i, k, got, want[i][k])
			}
		}
	}
}

func TestOBJConcavePolygonStaysInside(t *testing.T) {
	m := load(t, "concave.obj")
	if len(m.Triangles) != 4 || len(m.Edges) != 6 {
		t.Fatalf("%d triangles, %d edges", len(m.Triangles), len(m.Edges))
	}
	var area float64
	for _, tri := range m.Triangles {
		a, b, c := m.Positions[tri[0]], m.Positions[tri[1]], m.Positions[tri[2]]
		cross := b.Sub(a).Cross(c.Sub(a))
		if cross.Z <= 0 {
			t.Fatalf("triangle %v is wound against the polygon", tri)
		}
		area += cross.Z / 2
		centroid := a.Add(b).Add(c).Scale(1.0 / 3)
		if centroid.X > 1 && centroid.Y > 1 {
			t.Fatalf("triangle %v lies in the L's notch", tri)
		}
	}
	if math.Abs(area-3) > 1e-9 {
		t.Fatalf("triangles cover %v, the L has area 3", area)
	}
}

func TestOBJPolylinesAndPointClouds(t *testing.T) {
	lines := load(t, "lines.obj")
	if len(lines.Triangles) != 0 || len(lines.Edges) != 4 {
		t.Fatalf("polylines: %d triangles, %d edges", len(lines.Triangles), len(lines.Edges))
	}
	pts := load(t, "points.obj")
	if len(pts.Positions) != 4 || len(pts.Colors) != 4 {
		t.Fatalf("point cloud: %d vertices, %d colors", len(pts.Positions), len(pts.Colors))
	}
	if pts.Colors[1] != style.RGBA(0, 255, 0, 255) {
		t.Fatalf("vertex color %v", pts.Colors[1])
	}
}

func TestOBJErrors(t *testing.T) {
	cases := []struct{ src, want string }{
		{"v 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 9\n", "line 4: vertex index 9 out of range"},
		{"v 0 0 0\nv 1 0 0\nv 0 1 0\nf 0 1 2\n", "index 0 is invalid"},
		{"v 0 0 0\nv 1 0 0\nv 0 1 0\nf -4 1 2\n", "out of range"},
		{"v 0 0\n", "vertex needs 3 coordinates"},
		{"v 0 x 0\n", "bad number"},
		{"v nan 0 0\n", "bad number"},
		{"vn 0 1\n", "normal needs 3 components"},
		{"v 0 0 0\nf 1\n", "face needs at least 3 vertices"},
		{"v 0 0 0\nv 1 0 0\nv 0 1 0\nvn 0 0 1\nf 1//2 2//1 3//1\n", "normal index 2 out of range"},
		{"v 0 0 0\nf a 1 1\n", "bad vertex index"},
		{"# nothing\n", "no vertices"},
		{"v 0 0 0\nl 1 \\\n 5\n", "line 2: vertex index 5"},
	}
	for _, c := range cases {
		mustFail(t, FormatOBJ, c.src, c.want)
	}
}

func TestOBJTolerance(t *testing.T) {
	src := "v 0 0 0\nv 1 0 0\nv 0 1 0\nusemtl nothing\nmtllib none.mtl\nvt 0 0\ns off\ng a b\nf 1 2\nf 1 2 3 # comment\ncstype bezier\n"
	m, err := decodeString(t, FormatOBJ, src)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Triangles) != 1 || len(m.Edges) != 1 {
		t.Fatalf("%d triangles, %d edges", len(m.Triangles), len(m.Edges))
	}
	if _, err := decodeString(t, FormatOBJ, "v 0 0 0 \\"); err != nil {
		t.Fatalf("continuation at end of file: %v", err)
	}
	var de *DecodeError
	if _, err := decodeString(t, FormatOBJ, "v 0 0 0\nf 1 2 3\n"); !errors.As(err, &de) || de.Line != 2 {
		t.Fatalf("error %v does not name line 2", err)
	}
}

func TestPolygonTriangulationFallsBackOnDegenerateInput(t *testing.T) {
	b := newBuilder(DefaultLimits)
	for _, p := range []Vec3{{0, 0, 0}, {1, 0, 0}, {2, 0, 0}, {3, 0, 0}} {
		b.vertex(p)
	}
	if err := b.polygon([]uint32{0, 1, 2, 3}); err != nil || len(b.tris) != 2 {
		t.Fatalf("collinear polygon: %v, %d triangles", err, len(b.tris))
	}
	b = newBuilder(DefaultLimits)
	for _, p := range []Vec3{{0, 0, 0}, {2, 0, 0}, {0, 2, 0}, {2, 2, 0}} {
		b.vertex(p)
	}
	if err := b.polygon([]uint32{0, 1, 2, 3}); err != nil || len(b.tris) != 2 {
		t.Fatalf("self-intersecting polygon: %v, %d triangles", err, len(b.tris))
	}
	b.budget = 0
	if err := b.polygon([]uint32{0, 1, 3, 2}); err != nil || len(b.tris) != 4 {
		t.Fatalf("polygon after the ear budget: %v, %d triangles", err, len(b.tris))
	}
	for _, n := range []Vec3{{1, 0, 0}, {0, 1, 0}, {0, 0, -1}} {
		if p := project2D(Vec3{1, 2, 3}, n); p == ([2]float64{}) {
			t.Fatal("projection lost the point")
		}
	}
}
