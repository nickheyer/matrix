package interact

import (
	"maps"
)

// ListWindow tracks the highlighted index (Sel) and first visible row (Top) of
// a scrolled list as a single immutable value so repeated key or wheel actions
// compose cleanly before the next render.
type ListWindow struct {
	Sel int
	Top int
}

// Clamp keeps Sel inside [0, n-1] and Top inside [0, max(0, n-visible)].
func (w ListWindow) Clamp(n, visible int) ListWindow {
	if n <= 0 {
		return ListWindow{}
	}
	visible = max(1, visible)
	w.Sel = max(0, min(n-1, w.Sel))
	w.Top = max(0, min(max(0, n-visible), w.Top))
	return w
}

// MoveTo highlights sel, scrolling minimally to keep it inside [Top, Top+visible).
func (w ListWindow) MoveTo(sel, n, visible int) ListWindow {
	w.Sel = sel
	w = w.Clamp(n, visible)
	if n <= 0 {
		return w
	}
	visible = max(1, visible)
	if w.Sel < w.Top {
		w.Top = w.Sel
	} else if w.Sel >= w.Top+visible {
		w.Top = w.Sel - visible + 1
	}
	return w
}

// MoveBy shifts Sel by delta, scrolling minimally to keep it visible.
func (w ListWindow) MoveBy(delta, n, visible int) ListWindow {
	return w.MoveTo(w.Clamp(n, visible).Sel+delta, n, visible)
}

// ScrollTo moves Top directly, pulling Sel into [Top, Top+visible) if it fell outside.
func (w ListWindow) ScrollTo(top, n, visible int) ListWindow {
	w = w.Clamp(n, visible)
	if n <= 0 {
		return w
	}
	visible = max(1, visible)
	w.Top = max(0, min(max(0, n-visible), top))
	if w.Sel < w.Top {
		w.Sel = w.Top
	} else if w.Sel >= w.Top+visible {
		w.Sel = min(n-1, w.Top+visible-1)
	}
	return w
}

// VisibleRange returns the half-open row slice [start, end) to render.
func (w ListWindow) VisibleRange(n, visible int) (start, end int) {
	if n <= 0 {
		return 0, 0
	}
	w = w.Clamp(n, visible)
	visible = max(1, visible)
	return w.Top, min(n, w.Top+visible)
}

// Selection tracks single-cursor and optional multi-row selection state with a
// pivot Anchor for Shift+Click / Shift+Arrow range selection.
type Selection struct {
	Cursor   int
	Anchor   int
	Multi    bool
	Selected map[int]bool
}

// NewSelection constructs a [Selection] initialized at cursor 0.
func NewSelection(multi bool) Selection {
	return Selection{
		Cursor:   0,
		Anchor:   0,
		Multi:    multi,
		Selected: make(map[int]bool),
	}
}

// Clone returns a copy of s with an independent Selected map.
func (s Selection) Clone() Selection {
	out := s
	if s.Selected != nil {
		out.Selected = maps.Clone(s.Selected)
	}
	return out
}

// IsSelected reports whether index idx is currently selected.
func (s Selection) IsSelected(idx int) bool {
	if idx < 0 {
		return false
	}
	if !s.Multi {
		return idx == s.Cursor
	}
	return s.Selected[idx]
}

// Indices returns all selected indices in ascending order up to n.
func (s Selection) Indices(n int) []int {
	if n <= 0 {
		return nil
	}
	if !s.Multi {
		if s.Cursor < 0 || s.Cursor >= n {
			return nil
		}
		return []int{s.Cursor}
	}
	var out []int
	for i := range n {
		if s.Selected[i] {
			out = append(out, i)
		}
	}
	return out
}

// Clamp clamps Cursor, Anchor, and Selected entries against n items.
func (s Selection) Clamp(n int) Selection {
	out := s.Clone()
	if n <= 0 {
		out.Cursor = 0
		out.Anchor = 0
		out.Selected = nil
		return out
	}
	out.Cursor = max(0, min(n-1, out.Cursor))
	out.Anchor = max(0, min(n-1, out.Anchor))
	for k := range out.Selected {
		if k < 0 || k >= n {
			delete(out.Selected, k)
		}
	}
	return out
}

// Select moves Cursor and Anchor to idx (and replaces Selected in Multi mode).
func (s Selection) Select(idx, n int) Selection {
	if n <= 0 {
		return s.Clamp(0)
	}
	idx = max(0, min(n-1, idx))
	out := s.Clone()
	out.Cursor = idx
	out.Anchor = idx
	if out.Multi {
		out.Selected = map[int]bool{idx: true}
	}
	return out
}

// Move moves Cursor by delta without clearing Multi selection unless keepRange is false.
func (s Selection) Move(delta, n int, extend bool) Selection {
	if n <= 0 {
		return s.Clamp(0)
	}
	next := max(0, min(n-1, s.Cursor+delta))
	if extend && s.Multi {
		return s.SelectRange(next, n)
	}
	return s.Select(next, n)
}

// Toggle flips selection membership of idx (in Multi mode) and updates Cursor/Anchor.
func (s Selection) Toggle(idx, n int) Selection {
	if n <= 0 {
		return s.Clamp(0)
	}
	idx = max(0, min(n-1, idx))
	if !s.Multi {
		return s.Select(idx, n)
	}
	out := s.Clone()
	if out.Selected == nil {
		out.Selected = make(map[int]bool)
	}
	if out.Selected[idx] {
		delete(out.Selected, idx)
	} else {
		out.Selected[idx] = true
	}
	out.Cursor = idx
	out.Anchor = idx
	return out
}

// SelectRange selects [min(Anchor, idx), max(Anchor, idx)] and moves Cursor to idx.
func (s Selection) SelectRange(idx, n int) Selection {
	if n <= 0 {
		return s.Clamp(0)
	}
	idx = max(0, min(n-1, idx))
	if !s.Multi {
		return s.Select(idx, n)
	}
	anchor := max(0, min(n-1, s.Anchor))
	lo, hi := min(anchor, idx), max(anchor, idx)
	out := s.Clone()
	out.Selected = make(map[int]bool, hi-lo+1)
	for i := lo; i <= hi; i++ {
		out.Selected[i] = true
	}
	out.Cursor = idx
	out.Anchor = anchor
	return out
}
