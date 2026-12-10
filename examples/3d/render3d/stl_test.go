package render3d

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"testing"
)

func binarySTL(header string, tris [][3]Vec3, trailing int) []byte {
	var b bytes.Buffer
	h := make([]byte, 80)
	copy(h, header)
	b.Write(h)
	binary.Write(&b, binary.LittleEndian, uint32(len(tris)))
	for _, t := range tris {
		binary.Write(&b, binary.LittleEndian, [3]float32{})
		for _, v := range t {
			binary.Write(&b, binary.LittleEndian, [3]float32{float32(v.X), float32(v.Y), float32(v.Z)})
		}
		b.Write([]byte{0, 0})
	}
	b.Write(make([]byte, trailing))
	return b.Bytes()
}

func TestSTLASCIIAndBinaryWeldToTheSameMesh(t *testing.T) {
	ascii := load(t, "tetra_ascii.stl")
	bin := load(t, "tetra_binary.stl")
	for _, m := range []*Mesh{ascii, bin} {
		if len(m.Positions) != 4 || len(m.Triangles) != 4 {
			t.Fatalf("%q: %d vertices, %d triangles (not welded)", m.Name, len(m.Positions), len(m.Triangles))
		}
		if v := signedVolume(m); math.Abs(v-1.0/6) > 1e-6 {
			t.Fatalf("%q: volume %v", m.Name, v)
		}
		if len(m.Normals) != 0 || len(m.Edges) != 0 {
			t.Fatal("facet normals or edges kept")
		}
		if s := m.Stats(); s.Edges != 6 {
			t.Fatalf("welded tetrahedron has %d edges", s.Edges)
		}
	}
	if ascii.Name != "tetra" || bin.Name != "tetra exported as binary" {
		t.Fatalf("names %q and %q", ascii.Name, bin.Name)
	}
}

func TestSTLBinaryEdgeCases(t *testing.T) {
	tri := [][3]Vec3{{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}}}
	if m, err := Decode(bytes.NewReader(binarySTL("model", tri, 7)), FormatSTL); err != nil || len(m.Triangles) != 1 {
		t.Fatalf("trailing bytes: %v", err)
	}
	if m, err := Decode(bytes.NewReader(binarySTL("\x00\x01", tri, 0)), FormatAuto); err != nil || m.Name != "" {
		t.Fatalf("binary name: %v %q", err, m.Name)
	}
	data := binarySTL("solid but binary", tri, 0)
	var de *DecodeError
	if _, err := Decode(bytes.NewReader(data[:len(data)-10]), FormatSTL); !errors.As(err, &de) || de.Offset != int64(len(data)-10) {
		t.Fatalf("truncated file: %v", err)
	}
	if _, err := Decode(bytes.NewReader(binarySTL("x", nil, 0)), FormatSTL); err == nil || !strings.Contains(err.Error(), "no triangles") {
		t.Fatalf("empty file: %v", err)
	}
	if _, err := Decode(bytes.NewReader(make([]byte, 40)), FormatSTL); err == nil {
		t.Fatal("short header accepted")
	}
	huge := binarySTL("x", tri, 0)
	binary.LittleEndian.PutUint32(huge[80:], 1<<30)
	if _, err := Decode(bytes.NewReader(huge), FormatSTL); !errors.Is(err, ErrLimit) {
		t.Fatalf("absurd triangle count: %v", err)
	}
	nan := binarySTL("x", [][3]Vec3{{{math.NaN(), 0, 0}, {1, 0, 0}, {0, 1, 0}}}, 0)
	if _, err := Decode(bytes.NewReader(nan), FormatSTL); err == nil {
		t.Fatal("NaN vertex accepted")
	}
}

func TestSTLASCIIErrorsAndPolygons(t *testing.T) {
	mustFail(t, FormatSTL, "solid x\nvertex 0 0 0\nendsolid\n", "line 2: vertex outside of an outer loop")
	mustFail(t, FormatSTL, "solid x\nendloop\n", "endloop without outer loop")
	mustFail(t, FormatSTL, "solid x\nfacet normal 0 0 1\nouter loop\nvertex 0 0\n", "line 4")
	mustFail(t, FormatSTL, "solid x\nbanana\n", `unexpected "banana"`)
	mustFail(t, FormatSTL, "solid x\nendsolid x\n", "no triangles")
	quad := "solid q\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 1 1 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid q\n"
	m, err := decodeString(t, FormatSTL, quad)
	if err != nil || len(m.Triangles) != 2 || len(m.Edges) != 4 {
		t.Fatalf("quad facet: %v", err)
	}
}
