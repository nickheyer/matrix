package matrixtest

import "testing"

func TestSanitizeSnapshotName(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{in: "initial", want: "initial"},
		{in: "card/initial", want: "card/initial"},
		{in: `card\initial`, want: "card/initial"},
		{in: "a/b//c/", want: "a/b/c"},
		{in: "card/./initial", want: "card/initial"},
		{in: "card/../initial", want: "initial"},
		{in: "card/my state (1)", want: "card/my_state__1_"},
	}

	for _, tc := range valid {
		got, err := sanitizeSnapshotName(tc.in)
		if err != nil {
			t.Fatalf("sanitizeSnapshotName(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("sanitizeSnapshotName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	invalid := []string{
		"",
		"   ",
		".",
		"./",
		"..",
		"../escape",
		`..\escape`,
		"card/../../escape",
		"/absolute/path",
		`\absolute\path`,
	}

	for _, name := range invalid {
		if got, err := sanitizeSnapshotName(name); err == nil {
			t.Fatalf("sanitizeSnapshotName(%q) = %q, want error", name, got)
		}
	}
}
