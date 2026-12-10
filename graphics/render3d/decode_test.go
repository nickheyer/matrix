package render3d

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nickheyer/matrix/style"
)

func TestFormatDetection(t *testing.T) {
	for name, want := range map[string]Format{
		"cube.obj": FormatOBJ, "forms.obj": FormatOBJ, "tetra_ascii.stl": FormatSTL, "tetra_binary.stl": FormatSTL,
		"cube_ascii.ply": FormatPLY, "cube_le.ply": FormatPLY, "cube.off": FormatOFF, "tetra.coff": FormatOFF,
		"tri.gltf": FormatGLTF, "box.glb": FormatGLTF,
	} {
		data, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if got := DetectFormat(data); got != want {
			t.Errorf("DetectFormat(%s) = %v, want %v", name, got, want)
		}
		if got := FormatOf(strings.ToUpper(name)); got != want && !strings.HasSuffix(name, ".coff") {
			t.Errorf("FormatOf(%s) = %v, want %v", name, got, want)
		}
	}
	if DetectFormat([]byte("hello")) != FormatAuto || DetectFormat(nil) != FormatAuto {
		t.Fatal("detected a format in plain text")
	}
	if FormatOf("model.fbx") != FormatAuto {
		t.Fatal("FormatOf accepted .fbx")
	}
	if got := len(Extensions()); got != 6 {
		t.Fatalf("Extensions() lists %d", got)
	}
	for _, f := range []Format{FormatAuto, FormatOBJ, FormatSTL, FormatPLY, FormatOFF, FormatGLTF} {
		if f.String() == "" || parseFormat(f.String()) != f {
			t.Errorf("format %d does not round-trip through its name %q", f, f)
		}
	}
	if _, err := Decode(strings.NewReader("nothing to see"), FormatAuto); !errors.Is(err, ErrFormat) {
		t.Fatalf("undetectable data: %v", err)
	}
}

func TestLoadFileFallsBackToDetectedFormat(t *testing.T) {
	dir := t.TempDir()
	data, _ := os.ReadFile("testdata/cube_ascii.ply")
	path := filepath.Join(dir, "mislabelled.obj")
	os.WriteFile(path, data, 0o644)
	m, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Triangles) != 12 || m.Name != "mislabelled" {
		t.Fatalf("decoded %d triangles named %q", len(m.Triangles), m.Name)
	}
	if _, err := LoadFile(dir); err == nil {
		t.Fatal("loaded a directory")
	}
	if _, err := LoadFile(filepath.Join(dir, "missing.obj")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
}

func TestDecoderLimits(t *testing.T) {
	data, _ := os.ReadFile("testdata/cube.obj")
	d := Decoder{Limits: Limits{MaxBytes: 64}}
	if _, err := d.Decode(strings.NewReader(string(data)), FormatOBJ); !errors.Is(err, ErrLimit) {
		t.Fatalf("byte limit: %v", err)
	}
	d = Decoder{Limits: Limits{MaxVertices: 5}}
	if _, err := d.Decode(strings.NewReader(string(data)), FormatOBJ); !errors.Is(err, ErrLimit) {
		t.Fatalf("vertex limit: %v", err)
	}
	d = Decoder{Limits: Limits{MaxTriangles: 3}}
	if _, err := d.Decode(strings.NewReader(string(data)), FormatOBJ); !errors.Is(err, ErrLimit) {
		t.Fatalf("triangle limit: %v", err)
	}
	d = Decoder{Limits: Limits{MaxBytes: 1200}}
	if _, err := d.LoadFile("testdata/cube.obj"); err != nil {
		t.Fatalf("material file within the budget: %v", err)
	}
	d = Decoder{Limits: Limits{MaxBytes: 400}}
	m, err := d.LoadFile("testdata/cube.obj")
	if err != nil || len(m.Colors) != 0 {
		t.Fatalf("material library over the budget should be skipped: %v, %d colors", err, len(m.Colors))
	}
}

func TestReferencedFilesResolveThroughFS(t *testing.T) {
	obj, _ := os.ReadFile("testdata/cube.obj")
	mtl, _ := os.ReadFile("testdata/cube.mtl")
	fsys := fstest.MapFS{"cube.mtl": {Data: mtl}}
	d := Decoder{FS: fsys}
	m, err := d.Decode(strings.NewReader(string(obj)), FormatOBJ)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Colors) == 0 || m.Colors[0] != style.RGBA(255, 0, 0, 255) {
		t.Fatalf("materials not applied: %v", m.Colors)
	}
	escaping := strings.Replace(string(obj), "mtllib cube.mtl", "mtllib ../../elsewhere/cube.mtl", 1)
	if m, err := d.Decode(strings.NewReader(escaping), FormatOBJ); err != nil || len(m.Colors) == 0 {
		t.Fatalf("a reference outside the directory falls back to its base name: %v", err)
	}
}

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

func BenchmarkDecodeOBJ(b *testing.B) { benchDecode(b, FormatOBJ, objBytes(benchKnot())) }

func BenchmarkDecodeSTL(b *testing.B) { benchDecode(b, FormatSTL, stlBytes(benchKnot())) }

func BenchmarkDecodePLY(b *testing.B) { benchDecode(b, FormatPLY, plyBytes(benchKnot())) }

func BenchmarkDecodeOFF(b *testing.B) { benchDecode(b, FormatOFF, offBytes(benchKnot())) }

func BenchmarkDecodeGLTF(b *testing.B) { benchDecode(b, FormatGLTF, glbOf(benchKnot())) }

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
