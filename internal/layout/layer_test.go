package layout

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func TestCompositedLayerBlitsWithoutRepaintingOnMove(t *testing.T) {
	root := NewNode(KindBox, "Root")
	root.Style = style.Style{Width: style.Cells(40), Height: style.Cells(12), BG: style.RGB(10, 12, 18)}
	bgText := NewNode(KindText, "BG")
	bgText.Text = "Background Dashboard"
	bgText.Style = style.Style{FG: style.RGB(200, 200, 200)}
	root.AppendChild(bgText)

	portal := NewNode(KindBox, "Portal")
	portal.Style = style.Style{ZIndex: 500, PointerEvents: style.PointerNone}

	win := NewNode(KindBox, "FloatingWin")
	win.Style = style.Style{
		Position:    style.PositionAbsolute,
		Left:        style.IntPtr(2),
		Top:         style.IntPtr(2),
		Width:       style.Cells(18),
		Height:      style.Cells(5),
		BG:          style.RGB(30, 35, 50),
		Border:      style.BorderRounded,
		BorderColor: style.RGB(122, 162, 247),
		Shadow:      true,
		Layer:       true,
	}
	winPaints := 0
	canvas := NewNode(KindCanvas, "Inner")
	canvas.Style = style.Style{FlexGrow: 1}
	canvas.CanvasDraw = func(buf *term.Buffer, r term.Rect) {
		winPaints++
		buf.DrawText(r.X, r.Y, r.W, "Floating", style.RGB(255, 255, 255), style.NoColor, style.NoColor, style.AttrBold, "")
	}
	win.AppendChild(canvas)
	portal.AppendChild(win)

	buf := term.NewBuffer(40, 12)
	ComputeLayout(root, 40, 12)
	ComputePortalLayout(portal, 40, 12)

	res1 := Paint(root, []*Node{portal}, buf, style.RGB(10, 12, 18), nil)
	if res1.LayerRepaints != 1 || res1.LayerHits != 0 {
		t.Fatalf("frame 1: expected 1 repaint (the floating window's layer) and 0 hits, got repaints=%d hits=%d", res1.LayerRepaints, res1.LayerHits)
	}
	if winPaints != 1 {
		t.Fatalf("expected canvas painted once on frame 1, got %d", winPaints)
	}
	if !strings.Contains(buf.PlainText(), "Floating") || !strings.Contains(buf.PlainText(), "Background Dashboard") {
		t.Fatalf("frame 1 missing expected text:\n%s", buf.PlainText())
	}

	// Move the floating window to (12, 4) with MarkLayoutOnlyDirty: its layer is blitted from
	// cache, and only the cells it left and the cells it now covers are painted at all.
	win.Style.Left = style.IntPtr(12)
	win.Style.Top = style.IntPtr(4)
	win.MarkLayoutOnlyDirty()
	ComputeLayout(root, 40, 12)
	ComputePortalLayout(portal, 40, 12)
	for y := range buf.DirtyRows {
		buf.DirtyRows[y] = false // as the diff renderer leaves them after flushing frame 1
	}

	res2 := Paint(root, []*Node{portal}, buf, style.RGB(10, 12, 18), nil)
	if res2.LayerRepaints != 0 || res2.LayerHits != 1 {
		t.Fatalf("frame 2 (drag): expected 0 repaints and 1 layer hit, got repaints=%d hits=%d", res2.LayerRepaints, res2.LayerHits)
	}
	// Rows 2..9 hold the window before and after (with its shadow); nothing else was touched.
	for y, dirty := range buf.DirtyRows {
		if want := y >= 2 && y <= 9; dirty != want {
			t.Fatalf("frame 2 (drag): row %d dirty=%v, want %v", y, dirty, want)
		}
	}
	if winPaints != 1 {
		t.Fatalf("expected floating canvas NOT repainted on position-only drag, got %d", winPaints)
	}
	// Verify text moved to new position (12+1 border, 4+1 border = x=13, y=5).
	if got := buf.At(13, 5).Rune; got != 'F' {
		t.Fatalf("expected 'F' blitted at (13,5), got %q\n%s", got, buf.PlainText())
	}
	// Verify old position (3,3) restored cleanly to background (space).
	if got := buf.At(3, 3).Rune; got != ' ' {
		t.Fatalf("expected vacated old cell (3,3) restored to background space, got %q", got)
	}

	// Mutating inner content repaints the floating window's layer and nothing else.
	canvas.MarkDirty()
	res3 := Paint(root, []*Node{portal}, buf, style.RGB(10, 12, 18), nil)
	if res3.LayerRepaints != 1 || res3.LayerHits != 0 {
		t.Fatalf("frame 3 (inner dirty): expected 1 repaint (win) and 0 hits, got repaints=%d hits=%d", res3.LayerRepaints, res3.LayerHits)
	}
	if winPaints != 2 {
		t.Fatalf("expected winPaints=2 after inner MarkDirty, got %d", winPaints)
	}
}

func TestBufferBlitHandlesTransparencyLinksAndClipping(t *testing.T) {
	dst := term.NewBuffer(10, 4)
	dst.Clear(style.RGB(10, 20, 30))
	dst.DrawText(0, 0, 10, "0123456789", style.RGB(255, 255, 255), style.NoColor, style.NoColor, style.AttrNone, "")

	src := term.NewBuffer(4, 2)
	src.ClearTransparent()
	src.DrawText(1, 0, 3, "HI", style.RGB(0, 255, 0), style.RGB(40, 40, 40), style.NoColor, style.AttrBold, "https://example.com")

	dst.Blit(src, 2, 0)

	// (2,0) was transparent in src -> dst '2' must be preserved!
	if got := dst.At(2, 0).Rune; got != '2' {
		t.Fatalf("expected transparent cell preserved as '2', got %q", got)
	}
	// (3,0) and (4,0) should be 'H' and 'I' with link remapped into dst!
	ch := dst.At(3, 0)
	if ch.Rune != 'H' || dst.LinkURL(ch.LinkID) != "https://example.com" {
		t.Fatalf("expected 'H' with remapped link, got rune=%q link=%q", ch.Rune, dst.LinkURL(ch.LinkID))
	}
}

func BenchmarkCompositedFloatingWindowDrag(b *testing.B) {
	root := NewNode(KindBox, "Root")
	root.Style = style.Style{Width: style.Cells(160), Height: style.Cells(48), BG: style.RGB(16, 18, 26)}
	for i := 0; i < 40; i++ {
		row := NewNode(KindText, "Row")
		row.Text = strings.Repeat("telemetry-cell-data ", 6)
		row.Style = style.Style{Height: style.Cells(1), FG: style.RGB(180, 190, 210)}
		root.AppendChild(row)
	}

	portal := NewNode(KindBox, "Portal")
	portal.Style = style.Style{ZIndex: 500, PointerEvents: style.PointerNone}
	win := NewNode(KindBox, "Win")
	win.Style = style.Style{
		Position: style.PositionAbsolute,
		Left:     style.IntPtr(10),
		Top:      style.IntPtr(5),
		Width:    style.Cells(50),
		Height:   style.Cells(16),
		BG:       style.RGB(28, 32, 46),
		Border:   style.BorderRounded,
		Shadow:   true,
		Layer:    true,
	}
	for i := 0; i < 12; i++ {
		t := NewNode(KindText, "Line")
		t.Text = "Floating window row content"
		t.Style = style.Style{Height: style.Cells(1)}
		win.AppendChild(t)
	}
	portal.AppendChild(win)

	buf := term.NewBuffer(160, 48)
	ComputeLayout(root, 160, 48)
	ComputePortalLayout(portal, 160, 48)
	Paint(root, []*Node{portal}, buf, style.RGB(16, 18, 26), nil)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		x := 10 + (i % 80)
		win.Style.Left = style.IntPtr(x)
		win.MarkLayoutOnlyDirty()
		ComputePortalLayout(portal, 160, 48)
		Paint(root, []*Node{portal}, buf, style.RGB(16, 18, 26), nil)
	}
}
