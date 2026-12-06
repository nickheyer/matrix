package layout

import (
	"slices"
	"strings"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// PaintResult carries auxiliary info discovered during painting (such as hardware cursor placement).
type PaintResult struct {
	Cursor term.CursorState
}

// Paint renders the root layout tree and all Portal overlay trees into buf, respecting z-index,
// overflow clipping, alpha compositing, borders, drop shadows, and gradients.
func Paint(root *Node, portals []*Node, buf *term.Buffer, baseBG style.Color, highlight *term.Rect) PaintResult {
	buf.Clear(baseBG)
	var res PaintResult

	if root != nil {
		paintNode(root, buf, &res)
	}

	if len(portals) > 0 {
		ordered := make([]*Node, len(portals))
		copy(ordered, portals)
		slices.SortStableFunc(ordered, func(a, b *Node) int {
			return a.Style.ZIndex - b.Style.ZIndex
		})
		for _, p := range ordered {
			if p != nil {
				if len(buf.Images) > 0 {
					demoteOccludedImages(buf, p)
				}
				paintNode(p, buf, &res)
			}
		}
	}

	// DevTools live bounding-box overlay highlight.
	if highlight != nil && !highlight.Empty() {
		buf.DemoteImagesInRect(*highlight)
		hlBG := style.RGBA(122, 162, 247, 70)
		hlFG := style.RGB(122, 162, 247)
		buf.FillRect(*highlight, hlBG, 0)
		buf.DrawBorder(*highlight, style.BorderSingle, style.BorderAll, hlFG, style.NoColor, "", style.TextLeft, hlFG)
	}

	return res
}

// demoteOccludedImages falls back any native Kitty/Sixel image overlapped by visible nodes in
// overlay to HalfBlock cells so overlays, modals, and drop shadows composite cleanly on top.
func demoteOccludedImages(buf *term.Buffer, n *Node) {
	if n == nil || len(buf.Images) == 0 || n.Rect.Empty() {
		return
	}
	if n.Style.BG.IsSet() || n.Style.Border != style.BorderNone || n.Kind != KindBox {
		r := n.Rect
		if n.Style.Shadow {
			r.W += 2
			r.H += 1
		}
		buf.DemoteImagesInRect(r)
	}
	for _, ch := range n.Children {
		demoteOccludedImages(buf, ch)
	}
}

func paintNode(n *Node, buf *term.Buffer, res *PaintResult) {
	if n == nil || n.Rect.Empty() {
		return
	}
	if n.Rect.Intersect(buf.Clip()).Empty() && n.Style.ZIndex == 0 {
		return
	}

	// Draw drop shadow beneath elevated box if requested.
	if n.Style.Shadow {
		sc := n.Style.ShadowColor
		if !sc.IsSet() {
			sc = style.RGBA(0, 0, 0, 140)
		}
		buf.DrawShadow(n.Rect, sc)
	}

	// Fill background (supports translucent alpha overlays!).
	if n.Style.BG.IsSet() {
		if !n.Style.BG.IsOpaque() {
			buf.FillRect(n.Rect, n.Style.BG, 0)
		} else {
			buf.FillRect(n.Rect, n.Style.BG, ' ')
		}
	}

	// Draw border + embedded border title.
	if n.Style.Border != style.BorderNone {
		bfg := n.Style.BorderColor
		if !bfg.IsSet() {
			bfg = n.Style.FG
		}
		if !bfg.IsSet() {
			bfg = style.Default
		}
		titleFG := n.Style.FG
		if !titleFG.IsSet() {
			titleFG = bfg
		}
		buf.DrawBorder(
			n.Rect,
			n.Style.Border,
			n.Style.BorderSides,
			bfg,
			style.NoColor,
			n.Style.BorderTitle,
			n.Style.BorderTitleAlign,
			titleFG,
		)
	}

	// Record hardware cursor request if active on this node.
	if n.Cursor.Active {
		cx := n.ContentRect.X + n.Cursor.X
		cy := n.ContentRect.Y + n.Cursor.Y
		if buf.Clip().Contains(cx, cy) && n.ContentRect.Contains(cx, cy) {
			res.Cursor = term.CursorState{
				X:       cx,
				Y:       cy,
				Visible: true,
				Shape:   n.Cursor.Shape,
			}
		}
	}

	// Push clip for content area when Overflow is Hidden/Scroll or for Text/Canvas.
	pushedClip := false
	if n.Style.Overflow == style.OverflowHidden || n.Style.Overflow == style.OverflowScroll || n.Kind != KindBox {
		buf.PushClip(n.ContentRect)
		pushedClip = true
	}

	switch n.Kind {
	case KindText:
		paintText(n, buf)
	case KindCanvas:
		if n.CanvasDraw != nil && !n.ContentRect.Empty() {
			n.CanvasDraw(buf, n.ContentRect)
		}
	case KindBox:
		paintChildren(n, buf, res)
	}

	if pushedClip {
		buf.PopClip()
	}
}

func paintText(n *Node, buf *term.Buffer) {
	n.Truncated = false
	cr := n.ContentRect
	if cr.Empty() || n.Text == "" {
		return
	}
	fg := n.Style.FG
	if !fg.IsSet() {
		fg = style.Default
	}
	hasGrad := n.Style.GradientFrom.IsSet() && n.Style.GradientTo.IsSet()

	drawLine := func(y int, line string) {
		lw := term.StringWidth(line)
		x := cr.X
		switch n.Style.TextAlign {
		case style.TextCenter:
			if lw < cr.W {
				x = cr.X + (cr.W-lw)/2
			}
		case style.TextRight:
			if lw < cr.W {
				x = cr.X + (cr.W - lw)
			}
		}
		if hasGrad {
			buf.DrawGradientText(x, y, cr.W, line, n.Style.GradientFrom, n.Style.GradientTo, style.NoColor, n.Style.Attrs)
		} else {
			buf.DrawText(x, y, cr.W, line, fg, style.NoColor, n.Style.UnderlineColor, n.Style.Attrs, n.Style.LinkURL)
		}
	}

	// Zero-allocation fast path for single-line text without newlines.
	if !strings.ContainsRune(n.Text, '\n') {
		tw := term.StringWidth(n.Text)
		if tw <= cr.W {
			drawLine(cr.Y, n.Text)
			return
		}
		if n.Style.TextWrap == style.WrapNone {
			n.Truncated = true
			drawLine(cr.Y, n.Text)
			return
		}
		if n.Style.TextWrap == style.WrapTruncate {
			n.Truncated = true
			drawLine(cr.Y, term.Truncate(n.Text, cr.W, "…"))
			return
		}
	}

	if n.Style.TextWrap == style.WrapNone || n.Style.TextWrap == style.WrapTruncate {
		for _, raw := range strings.Split(n.Text, "\n") {
			if term.StringWidth(raw) > cr.W {
				n.Truncated = true
				break
			}
		}
	}

	lines := term.WrapText(n.Text, cr.W, n.Style.TextWrap)
	vertClipped := len(lines) > cr.H
	if vertClipped {
		n.Truncated = true
	}
	for i, line := range lines {
		y := cr.Y + i
		if y >= cr.Y+cr.H {
			break
		}
		// Never silently chop vertically overflowing wrapped text: mark the final visible line with "…".
		if vertClipped && i == cr.H-1 && n.Style.TextWrap != style.WrapNone {
			line = appendEllipsis(line, cr.W)
		}
		drawLine(y, line)
	}
}

func appendEllipsis(line string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	if maxW == 1 {
		return "…"
	}
	if term.StringWidth(line)+1 <= maxW {
		return line + "…"
	}
	return term.Truncate(line, maxW, "…")
}

// PaintOverflowTooltip renders a viewport-clamped, word-wrapped floating card showing the full
// text of a truncated KindText node anchored near anchor.
func PaintOverflowTooltip(buf *term.Buffer, anchor term.Rect, text string, th *style.Theme) {
	if buf == nil || buf.Width < 10 || buf.Height < 4 || strings.TrimSpace(text) == "" {
		return
	}
	if th == nil {
		th = &style.TokyoNight
	}

	maxInnerW := min(64, max(8, buf.Width-6))
	lines := term.WrapText(text, maxInnerW, style.WrapWord)
	if len(lines) == 0 {
		return
	}
	maxInnerH := max(1, buf.Height-4)
	if len(lines) > maxInnerH {
		lines = lines[:maxInnerH]
		lines[maxInnerH-1] = appendEllipsis(lines[maxInnerH-1], maxInnerW)
	}

	contentW := 0
	for _, l := range lines {
		if w := term.StringWidth(l); w > contentW {
			contentW = w
		}
	}
	// Minimum width enough for crisp border title ("Full Text").
	boxW := min(buf.Width-2, max(contentW+4, 15))
	boxH := min(buf.Height-1, len(lines)+2)

	x := anchor.X
	if x+boxW > buf.Width-1 {
		x = buf.Width - 1 - boxW
	}
	if x < 1 {
		x = 1
	}

	// Prefer placing right below the truncated text; flip above if near the bottom edge.
	y := anchor.Y + max(1, anchor.H)
	if y+boxH > buf.Height-1 {
		above := anchor.Y - boxH
		if above >= 0 {
			y = above
		} else {
			y = max(0, buf.Height-boxH)
		}
	}

	box := term.Rect{X: x, Y: y, W: boxW, H: boxH}
	buf.DemoteImagesInRect(term.Rect{X: box.X, Y: box.Y, W: box.W + 2, H: box.H + 1})
	buf.DrawShadow(box, th.Shadow)
	buf.FillRect(box, th.SurfaceOverlay, ' ')
	buf.DrawBorder(box, style.BorderRounded, style.BorderAll, th.BorderFocused, style.NoColor, "Full Text", style.TextLeft, th.Accent)

	innerW := max(1, boxW-4)
	for i, l := range lines {
		buf.DrawText(box.X+2, box.Y+1+i, innerW, l, th.TextPrimary, style.NoColor, style.NoColor, style.AttrNone, "")
	}
}

func paintChildren(parent *Node, buf *term.Buffer, res *PaintResult) {
	if len(parent.Children) == 0 {
		return
	}
	needsSort := false
	for _, ch := range parent.Children {
		if ch.Style.ZIndex != 0 || ch.Style.Position == style.PositionSticky {
			needsSort = true
			break
		}
	}
	if !needsSort {
		for _, ch := range parent.Children {
			paintNode(ch, buf, res)
		}
		return
	}
	ordered := make([]*Node, len(parent.Children))
	copy(ordered, parent.Children)
	slices.SortStableFunc(ordered, compareStackOrder)
	for _, ch := range ordered {
		paintNode(ch, buf, res)
	}
}

func compareStackOrder(a, b *Node) int {
	if a.Style.ZIndex != b.Style.ZIndex {
		return a.Style.ZIndex - b.Style.ZIndex
	}
	// Per CSS Positioned Layout, PositionSticky paints above non-positioned normal-flow siblings.
	sa, sb := 0, 0
	if a.Style.Position == style.PositionSticky {
		sa = 1
	}
	if b.Style.Position == style.PositionSticky {
		sb = 1
	}
	return sa - sb
}
