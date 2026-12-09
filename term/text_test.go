package term

import (
	"reflect"
	"testing"

	"github.com/nickheyer/matrix/style"
)

// Word wrapping must never break a line at a no-break space (U+00A0, U+202F, U+2007), nor turn
// one into an ordinary space: "100 km", "12 €", and figure-aligned numbers stay on one line.
func TestWrapWordKeepsNoBreakSpaces(t *testing.T) {
	cases := []struct {
		in   string
		w    int
		want []string
	}{
		{"total 100\u00a0km", 9, []string{"total", "100\u00a0km"}},
		{"prix 12\u202f€ net", 8, []string{"prix", "12\u202f€ net"}},
		{"n =\u2007\u20077", 4, []string{"n", "=\u2007\u20077"}},
		{"a b\tc", 3, []string{"a b", "c"}},
	}
	for _, tc := range cases {
		if got := WrapText(tc.in, tc.w, style.WrapWord); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("WrapText(%q, %d) = %q, want %q", tc.in, tc.w, got, tc.want)
		}
	}
}
