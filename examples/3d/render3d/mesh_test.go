package render3d

import (
	"math"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
)

func TestVec3(t *testing.T) {
	a, b := Vec3{1, 2, 3}, Vec3{4, -5, 6}
	if a.Add(b) != (Vec3{5, -3, 9}) || a.Sub(b) != (Vec3{-3, 7, -3}) || a.Scale(2) != (Vec3{2, 4, 6}) {
		t.Fatal("arithmetic")
	}
	if a.Dot(b) != 12 || a.Cross(b) != (Vec3{27, 6, -13}) {
		t.Fatal("products")
	}
	if (Vec3{3, 4, 0}).Len() != 5 || (Vec3{0, 0, 2}).Normalize() != (Vec3{0, 0, 1}) || (Vec3{}).Normalize() != (Vec3{}) {
		t.Fatal("length")
	}
	if a.Lerp(b, 0.5) != (Vec3{2.5, -1.5, 4.5}) || a.Min(b) != (Vec3{1, -5, 3}) || a.Max(b) != (Vec3{4, 2, 6}) {
		t.Fatal("lerp, min, max")
	}
	if !a.IsFinite() || (Vec3{math.Inf(1), 0, 0}).IsFinite() || (Vec3{0, math.NaN(), 0}).IsFinite() {
		t.Fatal("IsFinite")
	}
	if (Vec3{math.Inf(1), 0, 0}).Normalize() != (Vec3{}) {
		t.Fatal("infinite vector normalized")
	}
}

func TestMatrices(t *testing.T) {
	r := rotationQuat(0, 0, math.Sin(math.Pi/4), math.Cos(math.Pi/4))
	if p := r.point(Vec3{1, 0, 0}); math.Abs(p.Y-1) > 1e-12 || math.Abs(p.X) > 1e-12 {
		t.Fatalf("quarter turn about Z maps +X to %v", p)
	}
	if rotationQuat(0, 0, 0, 0) != identity() {
		t.Fatal("zero quaternion")
	}
	s := scaling(Vec3{2, 2, 2})
	if n := s.normalMatrix().dir(Vec3{0, 1, 0}); n != (Vec3{0, 0.5, 0}) {
		t.Fatalf("normal matrix %v", n)
	}
	if (mat4{}).normalMatrix() != identity() {
		t.Fatal("singular normal matrix")
	}
}

func TestBuiltins(t *testing.T) {
	want := []struct {
		name string
		s    Stats
	}{
		{"Torus", Stats{2592, 5184, 1296}}, {"Cube", Stats{8, 12, 12}},
		{"Octahedron", Stats{6, 8, 12}}, {"Bunny", Stats{187, 370, 555}},
	}
	for i, m := range Builtins() {
		if err := m.Validate(); err != nil {
			t.Fatal(err)
		}
		if m.Name != want[i].name || m.Stats() != want[i].s {
			t.Fatalf("%s: %+v, want %s %+v", m.Name, m.Stats(), want[i].name, want[i].s)
		}
		if signedVolume(m) <= 0 {
			t.Fatalf("%s is wound inward", m.Name)
		}
		if len(m.Normals) != len(m.Positions) {
			t.Fatalf("%s has no normals", m.Name)
		}
	}
	if n := len(Cube().Positions); n != 24 {
		t.Fatalf("faceted cube has %d vertices, want 24", n)
	}
	if n := len(Bunny().Positions); n <= 187 {
		t.Fatalf("faceted bunny shares vertices across faces: %d", n)
	}
}

func TestValidate(t *testing.T) {
	ok := &Mesh{Positions: []Vec3{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}}, Triangles: [][3]uint32{{0, 1, 2}}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		m    *Mesh
		want string
	}{
		{nil, "nil mesh"},
		{&Mesh{}, "no vertices"},
		{&Mesh{Positions: ok.Positions, Normals: []Vec3{{}}}, "1 normals for 3"},
		{&Mesh{Positions: ok.Positions, Colors: []style.Color{{}}}, "1 colors for 3"},
		{&Mesh{Positions: []Vec3{{math.NaN(), 0, 0}}}, "non-finite position"},
		{&Mesh{Positions: ok.Positions, Normals: []Vec3{{}, {}, {0, math.Inf(-1), 0}}}, "non-finite normal"},
		{&Mesh{Positions: ok.Positions, Triangles: [][3]uint32{{0, 1, 3}}}, "references vertex 3 of 3"},
		{&Mesh{Positions: ok.Positions, Edges: [][2]uint32{{9, 0}}}, "edge 0 references vertex 9"},
	}
	for _, c := range cases {
		if err := c.m.Validate(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("got %v, want %q", err, c.want)
		}
	}
}

func TestBoundsNormalizedClone(t *testing.T) {
	m := &Mesh{Positions: []Vec3{{10, 10, 10}, {14, 10, 10}, {10, 13, 10}}}
	lo, hi := m.Bounds()
	if lo != (Vec3{10, 10, 10}) || hi != (Vec3{14, 13, 10}) {
		t.Fatalf("bounds %v %v", lo, hi)
	}
	n := m.Normalized()
	var r float64
	for _, p := range n.Positions {
		r = max(r, p.Len())
	}
	if math.Abs(r-1) > 1e-12 {
		t.Fatalf("farthest vertex at %v", r)
	}
	if lo, hi := n.Bounds(); math.Abs(lo.Add(hi).Len()) > 1e-12 {
		t.Fatalf("not centered: %v %v", lo, hi)
	}
	if m.Positions[0] != (Vec3{10, 10, 10}) {
		t.Fatal("Normalized changed its receiver")
	}
	var nilMesh *Mesh
	if nilMesh.Clone() != nil || nilMesh.Normalized() != nil || nilMesh.WithNormals(1) != nil || nilMesh.WireEdges() != nil || nilMesh.Stats() != (Stats{}) {
		t.Fatal("nil mesh")
	}
	if lo, hi := nilMesh.Bounds(); lo != hi {
		t.Fatal("nil bounds")
	}
	point := (&Mesh{Positions: []Vec3{{3, 3, 3}}}).Normalized()
	if point.Positions[0] != (Vec3{}) {
		t.Fatalf("single point normalized to %v", point.Positions[0])
	}
	c := Cube()
	cl := c.Clone()
	cl.Positions[0].X = 99
	if c.Positions[0].X == 99 {
		t.Fatal("Clone shares positions")
	}
}

func TestWithNormalsCrease(t *testing.T) {
	flat := &Mesh{Positions: Cube().Positions, Triangles: Cube().Triangles, Edges: Cube().Edges}
	welded := &Mesh{Positions: []Vec3{}, Triangles: nil}
	ids := weld(flat.Positions)
	index := map[uint32]uint32{}
	for i, id := range ids {
		if int(id) == i {
			index[id] = uint32(len(welded.Positions))
			welded.Positions = append(welded.Positions, flat.Positions[i])
		}
	}
	for _, tr := range flat.Triangles {
		welded.Triangles = append(welded.Triangles, [3]uint32{index[ids[tr[0]]], index[ids[tr[1]]], index[ids[tr[2]]]})
	}
	if n := len(welded.WithNormals(math.Pi).Positions); n != 8 {
		t.Fatalf("smooth cube has %d vertices, want 8", n)
	}
	sharp := welded.WithNormals(DefaultCrease)
	if n := len(sharp.Positions); n != 24 {
		t.Fatalf("creased cube has %d vertices, want 24", n)
	}
	for i, n := range sharp.Normals {
		if math.Abs(n.Len()-1) > 1e-9 || math.Abs(math.Abs(n.X)+math.Abs(n.Y)+math.Abs(n.Z)-1) > 1e-9 {
			t.Fatalf("vertex %d normal %v is not a face normal", i, n)
		}
	}
	torus := Torus()
	smooth := (&Mesh{Positions: torus.Positions, Triangles: torus.Triangles}).WithNormals(DefaultCrease)
	if len(smooth.Positions) != len(torus.Positions) {
		t.Fatalf("smooth torus split into %d vertices", len(smooth.Positions))
	}
	for i := range smooth.Normals {
		if smooth.Normals[i].Dot(torus.Normals[i]) < 0.995 {
			t.Fatalf("vertex %d normal %v differs from the analytic %v", i, smooth.Normals[i], torus.Normals[i])
		}
	}
	odd := &Mesh{
		Positions: []Vec3{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}, {5, 5, 5}, {2, 0, 0}},
		Colors:    make([]style.Color, 5),
		Triangles: [][3]uint32{{0, 1, 2}, {0, 1, 4}, {0, 1, 9}, {0, 0, 2}},
		Edges:     [][2]uint32{{0, 3}, {0, 4}},
	}
	out := odd.WithNormals(DefaultCrease)
	if err := out.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(out.Triangles) != 3 || len(out.Edges) != 2 || len(out.Colors) != len(out.Positions) {
		t.Fatalf("degenerate input: %d triangles, %d edges", len(out.Triangles), len(out.Edges))
	}
}

func TestWireEdges(t *testing.T) {
	if n := len(Cube().WireEdges()); n != 12 {
		t.Fatalf("cube outline has %d edges", n)
	}
	flat := &Mesh{Positions: Cube().Positions, Triangles: Cube().Triangles}
	if n := len(flat.WireEdges()); n != 18 {
		t.Fatalf("triangulated cube has %d unique edges, want 18", n)
	}
	if s := flat.Stats(); s.Vertices != 8 || s.Edges != 18 {
		t.Fatalf("stats %+v", s)
	}
	bad := &Mesh{Positions: []Vec3{{0, 0, 0}}, Triangles: [][3]uint32{{0, 0, 7}}}
	if n := len(bad.WireEdges()); n != 0 {
		t.Fatalf("out-of-range triangle produced %d edges", n)
	}
}
