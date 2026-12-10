package layout

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// A z-index only orders painting among siblings. A node that has one is pruned like any
// other when nothing of it lies inside the region being painted: its canvases are not drawn
// again because something elsewhere on screen changed.
func TestIncrementalPaintPrunesOffDamageZIndexNodes(t *testing.T) {
	if paintVerify {
		t.Skip("MATRIX_PAINT=verify paints every frame a second time, which the counting canvases would see")
	}
	for _, tc := range []struct {
		name            string
		onCanvas, onBox bool
		layer           bool
	}{
		{"canvas with a z-index", true, false, false},
		{"canvas inside a box with a z-index", false, true, false},
		{"canvas inside a layer with a z-index", false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bg := style.RGB(10, 10, 20)
			root := testBox(style.Style{Width: style.Cells(30), Height: style.Cells(8), BG: bg})
			draws := 0
			canvas := NewNode(KindCanvas, "canvas")
			canvas.Style = style.Style{Width: style.Cells(10), Height: style.Cells(2)}
			canvas.CanvasDraw = func(buf *term.Buffer, r term.Rect) {
				draws++
				buf.DrawText(r.X, r.Y, r.W, fmt.Sprintf("draw %d", draws), style.RGB(255, 255, 255), style.NoColor, style.NoColor, 0, "")
			}
			holder := testBox(style.Style{Width: style.Cells(12), Height: style.Cells(3)})
			if tc.onCanvas {
				canvas.Style.ZIndex = 3
			}
			if tc.onBox {
				holder.Style.ZIndex = 3
				holder.Style.Layer = tc.layer
			}
			label := testText("label", style.Style{})
			if tc.onCanvas {
				// Directly below the root, which every paint visits: nothing above the
				// canvas prunes it.
				holder.Style.Height = style.Cells(1)
				root.AppendChild(holder)
				root.AppendChild(canvas)
			} else {
				holder.AppendChild(canvas)
				root.AppendChild(holder)
			}
			root.AppendChild(label)

			buf := term.NewBuffer(30, 8)
			frame := func() PaintResult {
				ComputeLayout(root, 30, 8)
				return Paint(root, nil, buf, bg, nil)
			}
			frame()
			first := draws
			for i := 0; i < 5; i++ {
				label.Text = fmt.Sprintf("label %d", i)
				label.MarkDirty()
				if res := frame(); !res.Incremental {
					t.Fatalf("frame %d was not painted incrementally", i)
				}
			}
			if draws != first {
				t.Fatalf("the canvas was drawn %d more times while only a label elsewhere changed", draws-first)
			}

			// It is still painted when it is what changed, and in its z-order.
			canvas.MarkPaintDirty()
			frame()
			if draws != first+1 {
				t.Fatalf("after MarkPaintDirty the canvas was drawn %d times, want %d", draws, first+1)
			}
			ref := term.NewBuffer(30, 8)
			refRoot := cloneForPaint(root)
			ComputeLayout(refRoot, 30, 8)
			Paint(refRoot, nil, ref, bg, nil)
			// The reference canvas shares the counter: compare everything but its text row.
			for y := 3; y < 8; y++ {
				for x := 0; x < 30; x++ {
					if a, b := buf.At(x, y), ref.At(x, y); !a.Equal(b) {
						t.Fatalf("cell (%d,%d) differs from a paint from scratch: %q vs %q", x, y, a.Rune, b.Rune)
					}
				}
			}
		})
	}
}

// A subtree with a z-index that lies entirely outside the clip is not visited at all, whether
// it is painted directly or through its offscreen layer.
func TestPaintSkipsZIndexSubtreesOutsideTheClip(t *testing.T) {
	for _, layer := range []bool{false, true} {
		draws := 0
		canvas := NewNode(KindCanvas, "canvas")
		canvas.Style = style.Style{Width: style.Cells(4), Height: style.Cells(1)}
		canvas.CanvasDraw = func(buf *term.Buffer, r term.Rect) { draws++ }
		far := testBox(style.Style{Width: style.Cells(6), Height: style.Cells(2), ZIndex: 5, Layer: layer})
		canvas.Style.ZIndex = 2
		far.AppendChild(canvas)
		root := testBox(style.Style{Width: style.Cells(20), Height: style.Cells(10)})
		root.AppendChild(testBox(style.Style{Width: style.Cells(20), Height: style.Cells(6)}))
		root.AppendChild(far) // laid out at rows 6..7

		ComputeLayout(root, 20, 10)
		buf := term.NewBuffer(20, 10)
		buf.Clear(style.Default)
		buf.PushClip(term.Rect{X: 0, Y: 0, W: 20, H: 4})
		var res PaintResult
		paintNode(root, buf, &res, false)
		buf.PopClip()
		if draws != 0 {
			t.Fatalf("layer=%v: a z-index subtree outside the clip was painted (%d canvas draws)", layer, draws)
		}
		if got := len(collectBounds(far, term.Rect{X: 0, Y: 0, W: 20, H: 4})); got != 0 {
			t.Fatalf("layer=%v: overlay bounds list %d rects for a subtree paint skips", layer, got)
		}
	}
}

func collectBounds(n *Node, clip term.Rect) []term.Rect {
	var out []term.Rect
	collectOverlayBounds(n, clip, term.Rect{}, &out)
	return out
}
