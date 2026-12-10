package render3d

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"testing"
)

func benchKnot() *Mesh { return torusKnot(700, 50) }

func objBytes(m *Mesh) []byte {
	var b bytes.Buffer
	for _, p := range m.Positions {
		fmt.Fprintf(&b, "v %.6f %.6f %.6f\n", p.X, p.Y, p.Z)
	}
	for _, n := range m.Normals {
		fmt.Fprintf(&b, "vn %.5f %.5f %.5f\n", n.X, n.Y, n.Z)
	}
	for _, t := range m.Triangles {
		fmt.Fprintf(&b, "f %d//%d %d//%d %d//%d\n", t[0]+1, t[0]+1, t[1]+1, t[1]+1, t[2]+1, t[2]+1)
	}
	return b.Bytes()
}

func stlBytes(m *Mesh) []byte {
	tris := make([][3]Vec3, len(m.Triangles))
	for i, t := range m.Triangles {
		tris[i] = [3]Vec3{m.Positions[t[0]], m.Positions[t[1]], m.Positions[t[2]]}
	}
	return binarySTL("knot", tris, 0)
}

func plyBytes(m *Mesh) []byte {
	var b bytes.Buffer
	if err := Encode(&b, m); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func offBytes(m *Mesh) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "OFF\n%d %d 0\n", len(m.Positions), len(m.Triangles))
	for _, p := range m.Positions {
		fmt.Fprintf(&b, "%.6f %.6f %.6f\n", p.X, p.Y, p.Z)
	}
	for _, t := range m.Triangles {
		fmt.Fprintf(&b, "3 %d %d %d\n", t[0], t[1], t[2])
	}
	return b.Bytes()
}

func glbOf(m *Mesh) []byte {
	var bin bytes.Buffer
	for _, p := range m.Positions {
		binary.Write(&bin, binary.LittleEndian, [3]float32{float32(p.X), float32(p.Y), float32(p.Z)})
	}
	posLen := bin.Len()
	for _, t := range m.Triangles {
		binary.Write(&bin, binary.LittleEndian, t)
	}
	doc := fmt.Sprintf(`{"asset":{"version":"2.0"},"buffers":[{"byteLength":%d}],
"bufferViews":[{"buffer":0,"byteLength":%d},{"buffer":0,"byteOffset":%d,"byteLength":%d}],
"accessors":[{"bufferView":0,"componentType":5126,"count":%d,"type":"VEC3"},{"bufferView":1,"componentType":5125,"count":%d,"type":"SCALAR"}],
"meshes":[{"primitives":[{"attributes":{"POSITION":0},"indices":1}]}]}`,
		bin.Len(), posLen, posLen, bin.Len()-posLen, len(m.Positions), 3*len(m.Triangles))
	return glbBytes([]byte(doc), bin.Bytes(), 2)
}

func benchDecode(b *testing.B, f Format, data []byte) {
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Decode(bytes.NewReader(data), f); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeOBJ(b *testing.B)  { benchDecode(b, FormatOBJ, objBytes(benchKnot())) }
func BenchmarkDecodeSTL(b *testing.B)  { benchDecode(b, FormatSTL, stlBytes(benchKnot())) }
func BenchmarkDecodePLY(b *testing.B)  { benchDecode(b, FormatPLY, plyBytes(benchKnot())) }
func BenchmarkDecodeOFF(b *testing.B)  { benchDecode(b, FormatOFF, offBytes(benchKnot())) }
func BenchmarkDecodeGLTF(b *testing.B) { benchDecode(b, FormatGLTF, glbOf(benchKnot())) }

func BenchmarkEncode(b *testing.B) {
	m := benchKnot()
	b.ReportAllocs()
	for b.Loop() {
		if err := Encode(&bytes.Buffer{}, m); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWithNormals(b *testing.B) {
	m := benchKnot()
	m.Normals = nil
	b.ReportAllocs()
	for b.Loop() {
		m.WithNormals(DefaultCrease)
	}
}

func TestBenchmarkFixturesDecode(t *testing.T) {
	m := torusKnot(40, 12)
	for f, data := range map[Format][]byte{FormatOBJ: objBytes(m), FormatSTL: stlBytes(m), FormatPLY: plyBytes(m), FormatOFF: offBytes(m), FormatGLTF: glbOf(m)} {
		got, err := Decode(bytes.NewReader(data), f)
		if err != nil || len(got.Triangles) != len(m.Triangles) {
			t.Fatalf("%v: %v", f, err)
		}
		lo, hi := got.Bounds()
		if math.IsNaN(lo.X) || hi.X <= lo.X {
			t.Fatalf("%v bounds", f)
		}
	}
}
