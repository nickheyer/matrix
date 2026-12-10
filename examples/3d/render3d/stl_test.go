package render3d

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"testing"
)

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
