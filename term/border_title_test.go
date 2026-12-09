package term

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
)

// A title embedded in the top border never touches the corner glyphs, for every alignment and
// every title length up to far longer than the box is wide.
func TestDrawBorderTitleNeverOverwritesCorners(t *testing.T) {
	g := style.BorderRounded.Glyphs()
	for _, align := range []style.TextAlign{style.TextLeft, style.TextCenter, style.TextRight} {
		for w := 3; w <= 14; w++ {
			for n := 1; n <= 20; n++ {
				b := NewBuffer(20, 3)
				b.Clear(style.Default)
				r := Rect{X: 2, Y: 0, W: w, H: 3}
				b.DrawBorder(r, style.BorderRounded, style.BorderAll, style.Default, style.Default, strings.Repeat("T", n), align, style.NoColor)
				if got := b.At(r.X, 0).Rune; got != g.TopLeft {
					t.Fatalf("align %v, width %d, title %d: top-left corner is %q", align, w, n, got)
				}
				if got := b.At(r.X+w-1, 0).Rune; got != g.TopRight {
					t.Fatalf("align %v, width %d, title %d: top-right corner is %q", align, w, n, got)
				}
				if got := b.At(r.X+w, 0).Rune; got != ' ' {
					t.Fatalf("align %v, width %d, title %d: title ran past the box (%q)", align, w, n, got)
				}
				if got := b.At(r.X-1, 0).Rune; got != ' ' {
					t.Fatalf("align %v, width %d, title %d: title ran before the box (%q)", align, w, n, got)
				}
			}
		}
	}

	// Without a right border there is no corner, but the title still ends with the box.
	b := NewBuffer(20, 3)
	b.Clear(style.Default)
	b.DrawBorder(Rect{X: 0, Y: 0, W: 8, H: 3}, style.BorderRounded, style.BorderTop|style.BorderLeft, style.Default, style.Default, "a long title", style.TextLeft, style.NoColor)
	if got := b.At(8, 0).Rune; got != ' ' {
		t.Fatalf("title ran past a box without a right border (%q)", got)
	}

	// A title that fits is still placed where it was: one cell in from the left corner.
	b = NewBuffer(20, 3)
	b.Clear(style.Default)
	b.DrawBorder(Rect{X: 0, Y: 0, W: 12, H: 3}, style.BorderRounded, style.BorderAll, style.Default, style.Default, "ab", style.TextLeft, style.NoColor)
	if row := b.PlainText(); !strings.HasPrefix(row, string(g.TopLeft)+string(g.Top)+" ab "+string(g.Top)) {
		t.Fatalf("left-aligned title moved: %q", strings.SplitN(row, "\n", 2)[0])
	}
}
