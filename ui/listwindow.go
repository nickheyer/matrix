package ui

// listWindow is the highlighted index and first visible row of a scrolled option list, kept in
// ONE state value so relative moves (wheel notches, key repeats) compose functionally even when
// several are handled before the next render.
type listWindow struct{ sel, top int }

func (w listWindow) clamp(n, visible int) listWindow {
	if n <= 0 {
		return listWindow{}
	}
	visible = max(1, visible)
	w.sel = max(0, min(n-1, w.sel))
	w.top = max(0, min(max(0, n-visible), w.top))
	return w
}

// moveTo highlights sel, scrolling minimally to keep it visible.
func (w listWindow) moveTo(sel, n, visible int) listWindow {
	w.sel = sel
	w = w.clamp(n, visible)
	visible = max(1, visible)
	if w.sel < w.top {
		w.top = w.sel
	} else if w.sel >= w.top+visible {
		w.top = w.sel - visible + 1
	}
	return w
}

func (w listWindow) moveBy(delta, n, visible int) listWindow {
	return w.moveTo(w.clamp(n, visible).sel+delta, n, visible)
}

// scrollTo scrolls the window to top, dragging the highlight along to stay inside it.
func (w listWindow) scrollTo(top, n, visible int) listWindow {
	w = w.clamp(n, visible)
	if n <= 0 {
		return w
	}
	visible = max(1, visible)
	w.top = max(0, min(max(0, n-visible), top))
	if w.sel < w.top {
		w.sel = w.top
	} else if w.sel >= w.top+visible {
		w.sel = min(n-1, w.top+visible-1)
	}
	return w
}
