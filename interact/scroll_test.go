package interact_test

import (
	"testing"

	"github.com/nickheyer/matrix/interact"
)

func TestScrollStateOperationsAndScrollbar(t *testing.T) {
	s := interact.ScrollState{
		ContentW:  120,
		ContentH:  100,
		ViewportW: 40,
		ViewportH: 20,
	}
	if s.MaxX() != 80 || s.MaxY() != 80 {
		t.Fatalf("unexpected Max extents: (%d, %d)", s.MaxX(), s.MaxY())
	}

	s = s.ScrollBy(100, 999)
	if s.OffsetX != 80 || s.OffsetY != 80 {
		t.Fatalf("expected clamped offsets (80,80), got (%d,%d)", s.OffsetX, s.OffsetY)
	}
	s = s.PageUp().ScrollToTop().EnsureVisibleY(50, 5)
	if s.OffsetY != 35 {
		t.Fatalf("EnsureVisibleY(50, 5) = %d, want 35", s.OffsetY)
	}
	geom := s.VerticalScrollbar(12)
	if !geom.HasArrows || geom.TrackStart != 1 || geom.TrackLen != 10 || geom.ThumbLen < 1 {
		t.Fatalf("unexpected scrollbar geometry: %+v", geom)
	}
	off := s.OffsetFromThumbPos(geom.Scrollable, geom.Scrollable)
	if off != s.MaxY() {
		t.Fatalf("OffsetFromThumbPos at bottom = %d, want %d", off, s.MaxY())
	}
}
