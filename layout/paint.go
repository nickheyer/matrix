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
				paintNode(p, buf, &res)
			}
		}
	}

	// DevTools live bounding-box overlay highlight.
	if highlight != nil && !highlight.Empty() {
		hlBG := style.RGBA(122, 162, 247, 70)
		hlFG := style.RGB(122, 162, 247)
		buf.FillRect(*highlight, hlBG, 0)
		buf.DrawBorder(*highlight, style.BorderSingle, style.BorderAll, hlFG, style.NoColor, "", style.TextLeft, hlFG)
	}

	return res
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
		if n.Style.TextWrap == style.WrapNone || term.StringWidth(n.Text) <= cr.W {
			drawLine(cr.Y, n.Text)
			return
		}
		if n.Style.TextWrap == style.WrapTruncate {
			drawLine(cr.Y, term.Truncate(n.Text, cr.W, "…"))
			return
		}
	}

	lines := term.WrapText(n.Text, cr.W, n.Style.TextWrap)
	for i, line := range lines {
		y := cr.Y + i
		if y >= cr.Y+cr.H {
			break
		}
		drawLine(y, line)
	}
}

func paintChildren(parent *Node, buf *term.Buffer, res *PaintResult) {
	if len(parent.Children) == 0 {
		return
	}
	needsSort := false
	for _, ch := range parent.Children {
		if ch.Style.ZIndex != 0 {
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
	slices.SortStableFunc(ordered, func(a, b *Node) int {
		return a.Style.ZIndex - b.Style.ZIndex
	})
	for _, ch := range ordered {
		paintNode(ch, buf, res)
	}
}
