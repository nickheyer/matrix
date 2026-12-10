package interact

import "math"

// ScrollState represents normalized viewport scroll extents and offsets.
type ScrollState struct {
	OffsetX   int
	OffsetY   int
	ContentW  int
	ContentH  int
	ViewportW int
	ViewportH int
}

// ScrollbarGeom describes the track and thumb layout for a vertical or horizontal scrollbar.
type ScrollbarGeom struct {
	HasArrows  bool
	TrackStart int
	TrackLen   int
	ThumbStart int
	ThumbLen   int
	Scrollable int
}

// MaxX returns the maximum horizontal scroll offset (>= 0).
func (s ScrollState) MaxX() int {
	return max(0, s.ContentW-max(0, s.ViewportW))
}

// MaxY returns the maximum vertical scroll offset (>= 0).
func (s ScrollState) MaxY() int {
	return max(0, s.ContentH-max(0, s.ViewportH))
}

// Clamp restricts OffsetX and OffsetY to valid [0, MaxX] / [0, MaxY] bounds.
func (s ScrollState) Clamp() ScrollState {
	s.OffsetX = max(0, min(s.MaxX(), s.OffsetX))
	s.OffsetY = max(0, min(s.MaxY(), s.OffsetY))
	return s
}

// ScrollBy shifts the scroll offsets by (dx, dy) and clamps to valid bounds.
func (s ScrollState) ScrollBy(dx, dy int) ScrollState {
	s.OffsetX += dx
	s.OffsetY += dy
	return s.Clamp()
}

// ScrollToY sets OffsetY to y clamped within [0, MaxY].
func (s ScrollState) ScrollToY(y int) ScrollState {
	s.OffsetY = y
	return s.Clamp()
}

// PageUp scrolls up by max(1, ViewportH-1) lines.
func (s ScrollState) PageUp() ScrollState {
	step := max(1, s.ViewportH-1)
	return s.ScrollBy(0, -step)
}

// PageDown scrolls down by max(1, ViewportH-1) lines.
func (s ScrollState) PageDown() ScrollState {
	step := max(1, s.ViewportH-1)
	return s.ScrollBy(0, step)
}

// ScrollToTop resets OffsetY to 0.
func (s ScrollState) ScrollToTop() ScrollState {
	s.OffsetY = 0
	return s.Clamp()
}

// ScrollToBottom sets OffsetY to MaxY.
func (s ScrollState) ScrollToBottom() ScrollState {
	s.OffsetY = s.MaxY()
	return s.Clamp()
}

// EnsureVisibleY minimally adjusts OffsetY so the span [top, top+height) is
// visible inside [OffsetY, OffsetY+ViewportH).
func (s ScrollState) EnsureVisibleY(top, height int) ScrollState {
	s = s.Clamp()
	if s.ViewportH <= 0 {
		return s
	}
	if height <= 0 {
		height = 1
	}
	if top < s.OffsetY {
		s.OffsetY = top
	} else if top+height > s.OffsetY+s.ViewportH {
		s.OffsetY = top + height - s.ViewportH
	}
	return s.Clamp()
}

// VerticalScrollbar computes scrollbar track and thumb geometry for a bar of
// length barLen cells (stepper arrows are enabled when barLen >= 5).
func (s ScrollState) VerticalScrollbar(barLen int) ScrollbarGeom {
	if barLen <= 0 || s.ContentH <= s.ViewportH || s.ViewportH <= 0 {
		return ScrollbarGeom{}
	}
	hasArrows := barLen >= 5
	trackStart := 0
	trackLen := barLen
	if hasArrows {
		trackStart = 1
		trackLen = barLen - 2
	}
	thumbLen := max(1, int(math.Round(float64(trackLen)*float64(s.ViewportH)/float64(s.ContentH))))
	if thumbLen > trackLen {
		thumbLen = trackLen
	}
	scrollable := trackLen - thumbLen
	maxOff := max(1, s.MaxY())
	off := max(0, min(maxOff, s.OffsetY))
	thumbPos := 0
	if scrollable > 0 {
		thumbPos = int(math.Round(float64(off) / float64(maxOff) * float64(scrollable)))
	}
	return ScrollbarGeom{
		HasArrows:  hasArrows,
		TrackStart: trackStart,
		TrackLen:   trackLen,
		ThumbStart: trackStart + thumbPos,
		ThumbLen:   thumbLen,
		Scrollable: scrollable,
	}
}

// OffsetFromThumbPos maps a thumb track-relative coordinate pos in [0, Scrollable]
// back to a vertical scroll offset in [0, MaxY].
func (s ScrollState) OffsetFromThumbPos(pos, scrollable int) int {
	maxOff := s.MaxY()
	if maxOff <= 0 || scrollable <= 0 {
		return 0
	}
	pos = max(0, min(scrollable, pos))
	ratio := float64(pos) / float64(scrollable)
	return max(0, min(maxOff, int(math.Round(ratio*float64(maxOff)))))
}
