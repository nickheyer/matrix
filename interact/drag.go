package interact

import "math"

// DragState tracks pointer drag coordinates and grab offsets.
type DragState struct {
	Active bool
	StartX int
	StartY int
	X      int
	Y      int
	GrabX  int
	GrabY  int
}

// Begin starts a drag operation at (x, y) with local grab offset (grabX, grabY).
func (d DragState) Begin(x, y, grabX, grabY int) DragState {
	return DragState{
		Active: true,
		StartX: x,
		StartY: y,
		X:      x,
		Y:      y,
		GrabX:  grabX,
		GrabY:  grabY,
	}
}

// Move updates the current drag position when Active.
func (d DragState) Move(x, y int) DragState {
	if !d.Active {
		return d
	}
	d.X = x
	d.Y = y
	return d
}

// End stops the active drag, returning the cleared state and final total delta.
func (d DragState) End() (DragState, int, int) {
	dx, dy := d.Delta()
	return DragState{}, dx, dy
}

// Delta returns the net (dx, dy) displacement since Begin while Active.
func (d DragState) Delta() (int, int) {
	if !d.Active {
		return 0, 0
	}
	return d.X - d.StartX, d.Y - d.StartY
}

// Origin returns the top-left origin for a floating item dragged by GrabX/GrabY,
// clamped inside a viewport of (winW, winH) for an item of size (w, h).
func (d DragState) Origin(w, h, winW, winH int) (int, int) {
	ox := d.X - d.GrabX
	oy := d.Y - d.GrabY
	if winW > 0 {
		ox = max(0, min(max(0, winW-max(1, w)), ox))
	}
	if winH > 0 {
		oy = max(0, min(max(0, winH-max(1, h)), oy))
	}
	return ox, oy
}

// SplitState computes clamped pane sizes and divider drag ratios for a two-pane split.
type SplitState struct {
	Ratio float64
	MinA  int
	MinB  int
}

// ClampRatio ensures Ratio lies within [0.05, 0.95] or defaults to 0.5 when unset/NaN.
func (s SplitState) ClampRatio() float64 {
	r := s.Ratio
	if math.IsNaN(r) || math.IsInf(r, 0) || r <= 0 {
		r = 0.5
	}
	if r < 0.05 {
		return 0.05
	}
	if r > 0.95 {
		return 0.95
	}
	return r
}

// Sizes splits total available cells (excluding dividerW) into integer pane sizes
// respecting MinA and MinB where space allows.
func (s SplitState) Sizes(total, dividerW int) (first, second int) {
	usable := max(0, total-max(0, dividerW))
	if usable == 0 {
		return 0, 0
	}
	r := s.ClampRatio()
	first = int(math.Round(float64(usable) * r))
	minA := max(0, s.MinA)
	minB := max(0, s.MinB)
	if minA+minB <= usable {
		if first < minA {
			first = minA
		} else if usable-first < minB {
			first = usable - minB
		}
	} else {
		first = max(0, min(usable, first))
	}
	return first, usable - first
}

// RatioAt converts a pointer offset pos along total cells (with dividerW) into
// a clamped split ratio in [0.05, 0.95], respecting MinA and MinB when usable.
func (s SplitState) RatioAt(pos, total, dividerW int) float64 {
	usable := total - max(0, dividerW)
	if usable <= 0 {
		return s.ClampRatio()
	}
	first := max(0, min(usable, pos))
	minA := max(0, s.MinA)
	minB := max(0, s.MinB)
	if minA+minB <= usable {
		first = max(minA, min(usable-minB, first))
	}
	out := SplitState{Ratio: float64(first) / float64(usable), MinA: minA, MinB: minB}
	return out.ClampRatio()
}
