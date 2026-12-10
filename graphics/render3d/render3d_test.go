package render3d

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
)

func benchKnot() *Mesh { return torusKnot(700, 50) }

func BenchmarkWithNormals(b *testing.B) {
	m := benchKnot()
	m.Normals = nil
	b.ReportAllocs()
	for b.Loop() {
		m.WithNormals(DefaultCrease)
	}
}

func decodeString(t *testing.T, f Format, s string) (*Mesh, error) {
	t.Helper()
	return Decode(strings.NewReader(s), f)
}

func mustFail(t *testing.T, f Format, src, want string) *DecodeError {
	t.Helper()
	_, err := decodeString(t, f, src)
	if err == nil {
		t.Fatalf("%v decode of %q succeeded, want error containing %q", f, src, want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("%v decode error %q, want it to contain %q", f, err, want)
	}
	var de *DecodeError
	if errors.As(err, &de) && de.Format != f && f != FormatAuto {
		t.Fatalf("error names format %v, want %v", de.Format, f)
	}
	return de
}

// gltfDoc builds a one-buffer glTF document. Each accessor is "componentType:type:count:offset"
// over a single buffer view spanning the whole buffer; body is spliced in after the accessors.
func gltfText(buf []byte, accessors []string, body string) string {
	var acc []string
	for _, a := range accessors {
		var ct, count, off int
		var typ string
		fmt.Sscanf(strings.ReplaceAll(a, ":", " "), "%d %s %d %d", &ct, &typ, &count, &off)
		acc = append(acc, fmt.Sprintf(`{"bufferView":0,"byteOffset":%d,"componentType":%d,"count":%d,"type":"%s"}`, off, ct, count, typ))
	}
	return fmt.Sprintf(`{"asset":{"version":"2.0"},
"buffers":[{"byteLength":%d,"uri":"data:application/octet-stream;base64,%s"}],
"bufferViews":[{"buffer":0,"byteLength":%d}],
"accessors":[%s]%s}`, len(buf), base64.StdEncoding.EncodeToString(buf), len(buf), strings.Join(acc, ","), body)
}

func floats(vs ...float32) []byte {
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, vs)
	return b.Bytes()
}

var tetraPos = floats(0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 1)

func tetraDoc(body string) string {
	buf := append(append([]byte{}, tetraPos...), 0, 2, 1, 0, 1, 3, 0, 3, 2, 1, 2, 3)
	return gltfText(buf, []string{"5126:VEC3:4:0", "5121:SCALAR:12:48"}, body)
}

func glbBytes(json, bin []byte, version uint32) []byte {
	for len(json)%4 != 0 {
		json = append(json, ' ')
	}
	var b bytes.Buffer
	total := 12 + 8 + len(json)
	if bin != nil {
		total += 8 + len(bin)
	}
	binary.Write(&b, binary.LittleEndian, []uint32{glbMagic, version, uint32(total), uint32(len(json)), glbChunkJSON})
	b.Write(json)
	if bin != nil {
		binary.Write(&b, binary.LittleEndian, []uint32{uint32(len(bin)), glbChunkBIN})
		b.Write(bin)
	}
	return b.Bytes()
}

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
