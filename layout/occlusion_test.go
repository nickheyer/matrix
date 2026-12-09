package layout

import (
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// A floating overlay canvas normally cuts every native image beneath its whole rect. With a
// CanvasOcclude callback only the cells it reports are cut, so a translucent shadow margin can
// blend over the image underneath.
func TestOverlayCanvasOcclusionCallback(t *testing.T) {
	const (
		whole = iota
		interior
		nothing
	)
	build := func(mode int) (*term.Buffer, int) {
		root := NewNode(KindBox, "root")
		root.Style = style.Style{Width: style.Cells(20), Height: style.Cells(8)}
		under := NewNode(KindCanvas, "under")
		under.Style = style.Style{Width: style.Cells(20), Height: style.Cells(8)}
		under.CanvasDraw = func(buf *term.Buffer, r term.Rect) {
			pb := term.NewPixelBuffer(r.W*2, r.H*2)
			pb.Clear(style.RGB(0, 200, 100))
			buf.DrawImageWithID(11, r, pb, term.GraphicsKitty)
		}
		root.AppendChild(under)

		// The portal root spans the viewport; the floating canvas is its absolute child.
		portal := NewNode(KindBox, "portal")
		overlay := NewNode(KindCanvas, "overlay")
		portal.AppendChild(overlay)
		overlay.Style = style.Style{
			Position: style.PositionAbsolute,
			Left:     style.IntPtr(4),
			Top:      style.IntPtr(2),
			Width:    style.Cells(10),
			Height:   style.Cells(4),
		}
		overlay.CanvasDraw = func(buf *term.Buffer, r term.Rect) {}
		asked := 0
		switch mode {
		case interior:
			// Only the interior is opaque; the 1-cell margin is translucent.
			overlay.CanvasOcclude = func(_ *term.Buffer, r term.Rect) term.Rect {
				asked++
				return term.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}
			}
		case nothing:
			overlay.CanvasOcclude = func(_ *term.Buffer, r term.Rect) term.Rect {
				asked++
				return term.Rect{}
			}
		}

		buf := term.NewBuffer(20, 8)
		buf.Caps = term.Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 2, CellHeightPx: 2}
		ComputeLayout(root, 20, 8)
		ComputePortalLayout(portal, 20, 8)
		Paint(root, []*Node{portal}, buf, style.RGB(10, 10, 15), nil)
		return buf, asked
	}

	covered := func(buf *term.Buffer, x, y int) bool {
		for _, img := range buf.Images {
			if img.Rect.Contains(x, y) {
				return true
			}
		}
		return false
	}

	auto, _ := build(whole)
	// Default: the image is cut away under the whole overlay rect, margin included.
	if covered(auto, 4, 2) || covered(auto, 8, 3) {
		t.Fatalf("a plain canvas must cut the underlying image under its whole rect: %+v", auto.Images)
	}
	if !covered(auto, 0, 0) || !covered(auto, 19, 7) {
		t.Fatalf("the image must survive outside the overlay: %+v", auto.Images)
	}

	inner, calls := build(interior)
	if calls != 1 {
		t.Fatalf("CanvasOcclude ran %d times, want 1", calls)
	}
	// The 1-cell margin keeps the live image, only the reported interior is cut.
	if !covered(inner, 4, 2) || !covered(inner, 13, 5) {
		t.Fatalf("the image must stay live under the overlay margin: %+v", inner.Images)
	}
	if covered(inner, 8, 3) {
		t.Fatalf("the reported interior must be cut: %+v", inner.Images)
	}

	none, _ := build(nothing)
	if len(none.Images) != 1 || none.Images[0].Rect != (term.Rect{X: 0, Y: 0, W: 20, H: 8}) {
		t.Fatalf("an empty occlusion rect must leave the underlying image whole: %+v", none.Images)
	}
}

// Sixel pixels cannot blend with what is painted over them and are emitted after the cell grid,
// so a Sixel image beneath an overlay whose CanvasOcclude reports only its opaque interior must
// still be cut away under the overlay's WHOLE rect (translucent margin included); only Kitty
// placements, which composite per pixel, may stay live under the margin.
func TestOverlayCanvasOcclusionCutsSixelUnderTranslucentMargin(t *testing.T) {
	root := NewNode(KindBox, "root")
	root.Style = style.Style{Width: style.Cells(20), Height: style.Cells(8)}
	under := NewNode(KindCanvas, "under")
	under.Style = style.Style{Width: style.Cells(20), Height: style.Cells(8)}
	under.CanvasDraw = func(buf *term.Buffer, r term.Rect) {
		kitty := term.NewPixelBuffer(r.W*2, 4*6)
		kitty.Clear(style.RGB(0, 200, 100))
		buf.DrawImageWithID(11, term.Rect{X: r.X, Y: r.Y, W: r.W, H: 4}, kitty, term.GraphicsKitty)
		sixel := term.NewPixelBuffer(r.W*2, 4*6)
		sixel.Clear(style.RGB(200, 100, 0))
		buf.DrawImageWithID(12, term.Rect{X: r.X, Y: r.Y + 4, W: r.W, H: 4}, sixel, term.GraphicsSixel)
	}
	root.AppendChild(under)

	portal := NewNode(KindBox, "portal")
	overlay := NewNode(KindCanvas, "overlay")
	portal.AppendChild(overlay)
	overlay.Style = style.Style{
		Position: style.PositionAbsolute,
		Left:     style.IntPtr(4),
		Top:      style.IntPtr(1),
		Width:    style.Cells(10),
		Height:   style.Cells(6),
	}
	overlay.CanvasDraw = func(buf *term.Buffer, r term.Rect) {}
	overlay.CanvasOcclude = func(_ *term.Buffer, r term.Rect) term.Rect {
		return term.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}
	}

	buf := term.NewBuffer(20, 8)
	buf.Caps = term.Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, Sixel: true, CellWidthPx: 2, CellHeightPx: 6}
	ComputeLayout(root, 20, 8)
	ComputePortalLayout(portal, 20, 8)
	Paint(root, []*Node{portal}, buf, style.RGB(10, 10, 15), nil)

	coveredBy := func(proto term.GraphicsMode, x, y int) bool {
		for _, img := range buf.Images {
			if img.Protocol == proto && img.Rect.Contains(x, y) {
				return true
			}
		}
		return false
	}
	// Overlay rect is x 4..13, y 1..6; its margin is the outer ring, its interior x 5..12, y 2..5.
	if !coveredBy(term.GraphicsKitty, 4, 1) || !coveredBy(term.GraphicsKitty, 13, 3) {
		t.Fatalf("the Kitty image must stay live under the translucent margin: %+v", buf.Images)
	}
	if coveredBy(term.GraphicsKitty, 8, 3) {
		t.Fatalf("the Kitty image must be cut under the opaque interior: %+v", buf.Images)
	}
	if coveredBy(term.GraphicsSixel, 4, 6) || coveredBy(term.GraphicsSixel, 13, 5) || coveredBy(term.GraphicsSixel, 8, 6) {
		t.Fatalf("the Sixel image must be cut under the whole overlay rect, margin included: %+v", buf.Images)
	}
	if !coveredBy(term.GraphicsSixel, 0, 4) || !coveredBy(term.GraphicsSixel, 19, 7) || !coveredBy(term.GraphicsSixel, 8, 7) {
		t.Fatalf("the Sixel image must survive outside the overlay: %+v", buf.Images)
	}
}
