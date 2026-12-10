package render3d

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
)

func TestPLYASCIISkipsUnknownElementsAndProperties(t *testing.T) {
	m := load(t, "cube_ascii.ply")
	if len(m.Positions) != 8 || len(m.Triangles) != 12 || len(m.Edges) != 12 {
		t.Fatalf("%d vertices, %d triangles, %d edges", len(m.Positions), len(m.Triangles), len(m.Edges))
	}
	if m.Colors[0] != style.RGBA(255, 0, 0, 255) || m.Colors[7] != style.RGBA(0, 0, 255, 255) {
		t.Fatalf("colors %v", m.Colors)
	}
	if v := signedVolume(m); math.Abs(v-8) > 1e-9 {
		t.Fatalf("volume %v", v)
	}
}

func TestPLYBinaryBothByteOrders(t *testing.T) {
	for _, name := range []string{"cube_le.ply", "cube_be.ply"} {
		m := load(t, name)
		if len(m.Positions) != 8 || len(m.Triangles) != 12 || len(m.Normals) != 8 || len(m.Edges) != 12 {
			t.Fatalf("%s: %d vertices, %d triangles, %d normals, %d edges", name, len(m.Positions), len(m.Triangles), len(m.Normals), len(m.Edges))
		}
		if m.Positions[0] != (Vec3{-1, -1, -1}) || m.Positions[6] != (Vec3{1, 1, 1}) {
			t.Fatalf("%s: shuffled properties misread: %v", name, m.Positions[:2])
		}
		if n := m.Normals[6]; math.Abs(n.X-1/math.Sqrt(3)) > 1e-12 {
			t.Fatalf("%s: double normal %v", name, n)
		}
		if math.Abs(signedVolume(m)-8) > 1e-9 {
			t.Fatalf("%s: volume %v", name, signedVolume(m))
		}
	}
	le, be := load(t, "cube_le.ply"), load(t, "cube_be.ply")
	if le.Colors[7] != style.RGBA(255, 0, 128, 255) {
		t.Fatalf("float colors %v", le.Colors[7])
	}
	if be.Colors[1] != style.RGBA(30, 225, 128, 255) {
		t.Fatalf("uchar colors %v", be.Colors[1])
	}
}

func TestPLYErrors(t *testing.T) {
	head := "ply\nformat ascii 1.0\n"
	cases := []struct{ src, want string }{
		{"plyx\n", "missing ply magic"},
		{"ply\nelement vertex 1\nend_header\n", "no format line"},
		{"ply\nformat ascii 1.0\n", "no end_header"},
		{"ply\nformat utf8 1.0\nend_header\n", `unknown encoding "utf8"`},
		{"ply\nformat ascii 2.0\nend_header\n", "PLY version 2.0"},
		{"ply\nformat\nend_header\n", "needs an encoding"},
		{head + "element vertex -3\nend_header\n", "bad element count"},
		{head + "element vertex\nend_header\n", "needs a name and a count"},
		{head + "property float x\nend_header\n", "property before any element"},
		{head + "element vertex 1\nproperty quad x\nend_header\n", `unknown property type "quad"`},
		{head + "element vertex 1\nproperty float\nend_header\n", "needs a type and a name"},
		{head + "element face 1\nproperty list float int v\nend_header\n", "bad list property types"},
		{head + "colour 3\nend_header\n", `unknown header keyword "colour"`},
		{head + "element vertex 1\nproperty float x\nproperty float y\nend_header\n0 0\n", "vertex element lacks x, y or z"},
		{head + "element vertex 2\nproperty float x\nproperty float y\nproperty float z\nend_header\n0 0 0\n1 1\n", "line 9: unexpected end of data"},
		{head + "element vertex 1\nproperty float x\nproperty float y\nproperty float z\nend_header\n0 0 q\n", `bad number "q"`},
		{head + "element vertex 3\nproperty float x\nproperty float y\nproperty float z\nelement face 1\nproperty list uchar int vertex_indices\nend_header\n0 0 0\n1 0 0\n0 1 0\n3 0 1 7\n", "face 0 references vertex 7 of 3"},
		{head + "element vertex 3\nproperty float x\nproperty float y\nproperty float z\nelement face 1\nproperty list uchar int vertex_indices\nend_header\n0 0 0\n1 0 0\n0 1 0\n3 0 1 x\n", `bad integer "x"`},
		{head + "element vertex 3\nproperty float x\nproperty float y\nproperty float z\nelement face 1\nproperty list uchar int vertex_indices\nend_header\n0 0 0\n1 0 0\n0 1 0\n3 0 1 -2\n", "bad vertex index -2"},
		{head + "element vertex 1\nproperty float x\nproperty float y\nproperty float z\nelement face 1\nproperty int flags\nend_header\n0 0 0\n1\n", "no vertex index list"},
		{head + "element vertex 2\nproperty float x\nproperty float y\nproperty float z\nelement edge 1\nproperty int vertex1\nproperty int vertex2\nend_header\n0 0 0\n1 0 0\n0 4\n", "edge 0-4 out of range"},
		{head + "element vertex 99999999\nproperty float x\nend_header\n", "more than"},
		{head + "element face 99999999\nproperty list uchar int vertex_indices\nend_header\n", "more than"},
		{"ply\nformat binary_little_endian 1.0\nelement vertex 1000\nproperty float x\nproperty float y\nproperty float z\nend_header\n\x00\x00", "announces 1000 records but only 2 bytes remain"},
		{"ply\nformat binary_little_endian 1.0\nelement vertex 1\nproperty float x\nproperty float y\nproperty float z\nend_header\n\x00\x00\x00\x00", "offset 119: unexpected end of data"},
		{head + "element junk 1\nproperty list uchar int stuff\nend_header\n200 1 2\n", "bad list length"},
	}
	for _, c := range cases {
		mustFail(t, FormatPLY, c.src, c.want)
	}
	var big strings.Builder
	big.WriteString(head)
	for range plyMaxElements + 1 {
		big.WriteString("element e 0\n")
	}
	mustFail(t, FormatPLY, big.String()+"end_header\n", "more than 64 elements")
	big.Reset()
	big.WriteString(head)
	big.WriteString("element e 0\n")
	for range plyMaxProperties + 1 {
		big.WriteString("property int p\n")
	}
	mustFail(t, FormatPLY, big.String()+"end_header\n", "more than 256 properties")
}

func TestPLYTypesAndColorScales(t *testing.T) {
	src := "ply\r\nformat ascii 1.0\r\nelement vertex 3\r\nproperty int8 x\r\nproperty int16 y\r\nproperty uint z\r\nproperty ushort r\r\nproperty ushort g\r\nproperty ushort b\r\nproperty ushort a\r\nelement face 1\r\nproperty list int8 uint vertex_index\r\nend_header\r\n-1 0 0 65535 0 0 65535\r\n1 0 0 0 65535 0 65535\r\n0 1 0 0 0 65535 0\r\n3 0 1 2\r\n"
	m, err := decodeString(t, FormatPLY, src)
	if err != nil {
		t.Fatal(err)
	}
	if m.Colors[0] != style.RGBA(255, 0, 0, 255) || m.Colors[2] != style.RGBA(0, 0, 255, 0) {
		t.Fatalf("16-bit colors %v", m.Colors)
	}
	cloud, err := decodeString(t, FormatPLY, "ply\nformat ascii 1.0\nelement vertex 2\nproperty double x\nproperty double y\nproperty double z\nend_header\n0 0 0\n1 1 1\n")
	if err != nil || len(cloud.Positions) != 2 || len(cloud.Triangles) != 0 {
		t.Fatalf("point cloud: %v", err)
	}
}

func TestEncodeRoundTripsExactly(t *testing.T) {
	colored := Cube()
	for i := range colored.Positions {
		colored.Colors = append(colored.Colors, style.RGBA(uint8(i*10), 255-uint8(i), 7, uint8(100+i)))
	}
	irrational := Torus().Normalized()
	irrational.Name = "torus\nwith a newline"
	meshes := append(Builtins(), colored, irrational, &Mesh{Positions: []Vec3{{0.1, 0.2, 0.3}}},
		&Mesh{Name: " spaced ", Positions: []Vec3{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}}, Triangles: [][3]uint32{{0, 0, 1}}, Edges: [][2]uint32{{0, 1}, {0, 1}}})
	for _, m := range meshes {
		var buf bytes.Buffer
		if err := Encode(&buf, m); err != nil {
			t.Fatal(err)
		}
		got, err := Decode(bytes.NewReader(buf.Bytes()), FormatAuto)
		if err != nil {
			t.Fatalf("%q: %v", m.Name, err)
		}
		wantName := strings.ReplaceAll(m.Name, "\n", " ")
		if got.Name != wantName || !equalSlices(got.Positions, m.Positions) || !equalSlices(got.Normals, m.Normals) ||
			!equalSlices(got.Colors, m.Colors) || !equalSlices(got.Triangles, m.Triangles) || !equalSlices(got.Edges, m.Edges) {
			t.Fatalf("%q did not round-trip", m.Name)
		}
	}
	if err := Encode(&bytes.Buffer{}, &Mesh{}); err == nil {
		t.Fatal("encoded an invalid mesh")
	}
	if err := Encode(failWriter{}, Cube()); !errors.Is(err, errWrite) {
		t.Fatalf("write error: %v", err)
	}
}

var errWrite = errors.New("write failed")

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errWrite }

func equalSlices[T comparable](a, b []T) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
