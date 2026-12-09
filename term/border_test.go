package term

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix/style"
)

// Drawing a border costs what is visible of it. A box far larger than the screen (scrolled
// content, a runaway Width) must not make DrawBorder walk every cell of its edges.
func TestDrawBorderIsBoundedByTheClip(t *testing.T) {
	b := NewBuffer(20, 6)
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.DrawBorder(Rect{X: -5, Y: -3, W: 1 << 40, H: 1 << 40}, style.BorderSingle, style.BorderAll, style.Default, style.Default, "", style.TextLeft, style.Default)
		b.DrawBorder(Rect{X: 2, Y: 1, W: 1 << 40, H: 4}, style.BorderSingle, style.BorderAll, style.Default, style.Default, "title", style.TextLeft, style.Default)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("DrawBorder did not return: it walks the whole border of an off-screen box")
	}
	// The visible part of the second box is drawn exactly as for a box that fits.
	if got := b.At(2, 1).Rune; got != '┌' {
		t.Fatalf("top-left corner = %q", got)
	}
	if got := b.At(2, 2).Rune; got != '│' {
		t.Fatalf("left edge = %q", got)
	}
	if got := b.At(19, 1).Rune; got != '─' {
		t.Fatalf("top edge at the last visible column = %q", got)
	}
	if got := b.At(10, 4).Rune; got != '─' {
		t.Fatalf("bottom edge = %q", got)
	}
}
