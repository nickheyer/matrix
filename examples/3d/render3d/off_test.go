package render3d

import (
	"math"
	"testing"

	"github.com/nickheyer/matrix/style"
)

func TestOFFQuadsAndColors(t *testing.T) {
	cube := load(t, "cube.off")
	if len(cube.Positions) != 8 || len(cube.Triangles) != 12 || len(cube.Edges) != 12 {
		t.Fatalf("cube: %d vertices, %d triangles, %d edges", len(cube.Positions), len(cube.Triangles), len(cube.Edges))
	}
	if v := signedVolume(cube); math.Abs(v-8) > 1e-9 {
		t.Fatalf("cube volume %v", v)
	}
	tetra := load(t, "tetra.coff")
	if len(tetra.Colors) != 4 {
		t.Fatalf("COFF colors %v", tetra.Colors)
	}
	for i, p := range tetra.Positions {
		if p == (Vec3{1, 0, 0}) && tetra.Colors[i] != style.RGBA(0, 255, 0, 255) {
			t.Fatalf("vertex %v has color %v, want green", p, tetra.Colors[i])
		}
	}
	faces := load(t, "faces.off")
	if len(faces.Positions) != 12 || len(faces.Colors) != 12 {
		t.Fatalf("face colors split into %d vertices", len(faces.Positions))
	}
	want := map[style.Color]int{
		style.RGBA(255, 0, 0, 255): 3, style.RGBA(0, 255, 0, 255): 3,
		style.RGBA(0, 0, 255, 128): 3, style.RGB(255, 255, 255): 3,
	}
	got := map[style.Color]int{}
	for _, c := range faces.Colors {
		got[c]++
	}
	for c, n := range want {
		if got[c] != n {
			t.Fatalf("face colors %v, want %v", got, want)
		}
	}
}

func TestOFFNormalsAndPointClouds(t *testing.T) {
	m, err := decodeString(t, FormatOFF, "NOFF\n3 1 0\n0 0 0 0 0 1\n1 0 0 0 0 1\n0 1 0 0 0 1\n3 0 1 2\n")
	if err != nil || len(m.Normals) != 3 {
		t.Fatalf("NOFF: %v", err)
	}
	m, err = decodeString(t, FormatOFF, "CNOFF\n1 0 0\n0 0 0 0 1 0 0.5 0.5 0.5\n")
	if err != nil || len(m.Positions) != 1 || m.Colors[0] != style.RGBA(128, 128, 128, 255) {
		t.Fatalf("CNOFF point: %v %v", err, m)
	}
}

func TestOFFErrors(t *testing.T) {
	cases := []struct{ src, want string }{
		{"", "empty file"},
		{"PLY\n", "missing OFF keyword"},
		{"OFF\n", "missing vertex and face counts"},
		{"OFF\n3\n", "counts line needs"},
		{"OFF\n-1 0 0\n", "bad counts"},
		{"OFF\n3 1 0\n0 0 0\n", "file ends after 1 of 3 vertices"},
		{"OFF\n3 1 0\n0 0 0\n1 0 0\n0 1 0\n", "file ends after 0 of 1 faces"},
		{"OFF\n3 1 0\n0 0 0\n1 0 0\n0 1 0\n3 0 1 5\n", "out of range"},
		{"OFF\n3 1 0\n0 0 0\n1 0 0\n0 1 0\n2 0 1\n", "face needs at least 3"},
		{"OFF\n3 1 0\n0 0 0\n1 0 0\n0 1 0\n9 0 1 2\n", "bad face vertex count"},
		{"COFF\n1 0 0\n0 0 0 1 1\n", "color needs 3"},
		{"COFF\n1 0 0\n0 0 0 1 x 1\n", "bad number"},
		{"NOFF\n1 0 0\n0 0 0 1\n", "expected 3 numbers"},
		{"OFF\n3 1 0\n0 0 0\n1 0 0\n0 1 0\n3 0 1 2 1 1 z\n", "bad number"},
		{"OFF\n99999999 0 0\n", "more than"},
	}
	for _, c := range cases {
		mustFail(t, FormatOFF, c.src, c.want)
	}
}
