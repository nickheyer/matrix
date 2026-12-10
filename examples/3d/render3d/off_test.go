package render3d

import "testing"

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
