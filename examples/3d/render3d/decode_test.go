package render3d

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nickheyer/matrix/style"
)

func load(t *testing.T, name string) *Mesh {
	t.Helper()
	m, err := LoadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("LoadFile(%s): %v", name, err)
	}
	return m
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

// signedVolume is positive for a closed mesh wound counter-clockwise seen from outside.
func signedVolume(m *Mesh) float64 {
	var v float64
	for _, t := range m.Triangles {
		a, b, c := m.Positions[t[0]], m.Positions[t[1]], m.Positions[t[2]]
		v += a.Dot(b.Cross(c)) / 6
	}
	return v
}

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

func TestDecodeErrorFormatting(t *testing.T) {
	cases := []struct {
		err  DecodeError
		want string
	}{
		{DecodeError{Format: FormatOBJ, Line: 3, Offset: -1, Err: errors.New("bad")}, "OBJ line 3: bad"},
		{DecodeError{Format: FormatSTL, Offset: 84, Err: errors.New("short")}, "STL offset 84: short"},
		{DecodeError{Format: FormatGLTF, Offset: -1, Err: errors.New("x")}, "glTF: x"},
	}
	for _, c := range cases {
		if got := c.err.Error(); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
		if !errors.Is(&c.err, c.err.Err) {
			t.Errorf("%q does not unwrap", c.want)
		}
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
