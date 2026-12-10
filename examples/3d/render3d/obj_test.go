package render3d

import (
	"errors"
	"testing"
)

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
