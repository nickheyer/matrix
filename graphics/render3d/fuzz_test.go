package render3d

import (
	"bytes"
	"os"
	"testing"

	"github.com/nickheyer/matrix/graphics"
)

var fuzzLimits = Limits{MaxBytes: 1 << 20, MaxVertices: 1 << 14, MaxTriangles: 1 << 15}

// fuzzDecode checks that a decoder never panics or hangs, and that whatever it accepts is a
// valid mesh that encodes, decodes back unchanged, and renders.
func fuzzDecode(f *testing.F, format Format, files []string, inline ...string) {
	for _, name := range files {
		data, err := os.ReadFile("testdata/" + name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	for _, s := range inline {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		d := Decoder{Limits: fuzzLimits}
		m, err := d.Decode(bytes.NewReader(data), format)
		if err != nil {
			return
		}
		if err := m.Validate(); err != nil {
			t.Fatalf("decoder returned an invalid mesh: %v", err)
		}
		var buf bytes.Buffer
		if err := Encode(&buf, m); err != nil {
			t.Fatalf("encode: %v", err)
		}
		back, err := Decode(&buf, FormatPLY)
		if err != nil {
			t.Fatalf("decode of encoded mesh: %v", err)
		}
		if !equalSlices(back.Positions, m.Positions) || !equalSlices(back.Triangles, m.Triangles) ||
			!equalSlices(back.Normals, m.Normals) || !equalSlices(back.Colors, m.Colors) || !equalSlices(back.Edges, m.Edges) {
			t.Fatal("PLY round trip changed the mesh")
		}
		_ = m.WithNormals(DefaultCrease).Normalized().Stats()
		var r Renderer
		pb := graphics.NewPixelBuffer(24, 16)
		for _, sh := range Shadings() {
			r.Render(pb, m, DefaultCamera(), Options{Shading: sh, Samples: 2, Workers: 1})
		}
	})
}

func FuzzDecodeOBJ(f *testing.F) {
	fuzzDecode(f, FormatOBJ, []string{"cube.obj", "forms.obj", "concave.obj", "lines.obj", "points.obj"},
		"v 0 0 0\nv 1 0 0\nv 0 1 0\nf -3/1/1 -2//1 -1\n", "v 1 1 1 \\\nf 1 1 1\n", "o x\nusemtl a\nf 1 2 3 4 5 6 7 8\n")
}

func FuzzDecodeSTL(f *testing.F) {
	fuzzDecode(f, FormatSTL, []string{"tetra_ascii.stl", "tetra_binary.stl"},
		"solid\nfacet\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 1 1 0\nvertex 0 1 0\nendloop\nendsolid\n")
}

func FuzzDecodePLY(f *testing.F) {
	fuzzDecode(f, FormatPLY, []string{"cube_ascii.ply", "cube_le.ply", "cube_be.ply"},
		"ply\nformat ascii 1.0\nelement vertex 3\nproperty float x\nproperty float y\nproperty float z\nelement face 1\nproperty list uchar int vertex_indices\nelement edge 1\nproperty int vertex1\nproperty int vertex2\nend_header\n0 0 0\n1 0 0\n0 1 0\n3 0 1 2\n0 2\n")
}

func FuzzDecodeOFF(f *testing.F) {
	fuzzDecode(f, FormatOFF, []string{"cube.off", "tetra.coff", "faces.off"}, "CNOFF 1 0 0\n0 0 0 0 0 1 1 1 1\n")
}

func FuzzDecodeGLTF(f *testing.F) {
	fuzzDecode(f, FormatGLTF, []string{"tri.gltf", "box.glb", "quad.gltf"},
		tetraDoc(`,"meshes":[{"primitives":[{"attributes":{"POSITION":0},"indices":1,"mode":5}]}],"nodes":[{"mesh":0,"matrix":[1,0,0,0,0,1,0,0,0,0,-1,0,0,0,0,1]}]`))
}
