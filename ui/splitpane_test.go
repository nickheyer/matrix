package ui_test

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

// Dragging a SplitPane divider must put the divider under the pointer, for every position the
// ratio limits allow, in both directions, and also when the pane has a border or padding.
func TestSplitPaneDividerFollowsThePointer(t *testing.T) {
	cases := []struct {
		name string
		dir  style.FlexDirection
		st   style.Style
	}{
		{"row", style.Row, style.Style{Width: style.Cells(100), Height: style.Cells(30)}},
		{"row-odd", style.Row, style.Style{Width: style.Cells(73), Height: style.Cells(30)}},
		{"row-border", style.Row, style.Style{Width: style.Cells(80), Height: style.Cells(30), Border: style.BorderRounded}},
		{"row-padding", style.Row, style.Style{Width: style.Cells(80), Height: style.Cells(30), Padding: style.PadXY(6, 2)}},
		{"column", style.Column, style.Style{Width: style.Cells(60), Height: style.Cells(37)}},
		{"column-padding", style.Column, style.Style{Width: style.Cells(60), Height: style.Cells(36), Padding: style.PadXY(2, 5)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := func(c *matrix.Ctx) matrix.Node {
				return matrix.Box(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
					ui.SplitPane(ui.SplitPaneProps{
						Direction: tc.dir,
						Style:     tc.st,
						MinRatio:  0.1,
						MaxRatio:  0.9,
						First:     matrix.Text("first"),
						Second:    matrix.Text("second"),
					}),
				)
			}
			h, err := harness.New(app, 120, 44)
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			h.Flush()
			div := h.FindByTestID("split-divider")
			if div == nil {
				t.Fatal("no divider")
			}
			isRow := tc.dir == style.Row
			pos := func() int {
				d := h.FindByTestID("split-divider")
				if isRow {
					return d.Rect.X
				}
				return d.Rect.Y
			}
			outer := div.Parent
			lo, hi := outer.ContentRect.X, outer.ContentRect.X+outer.ContentRect.W
			if !isRow {
				lo, hi = outer.ContentRect.Y, outer.ContentRect.Y+outer.ContentRect.H
			}
			extent := hi - lo
			var bad []string
			// Stay clear of the ratio limits (10%..90% of the pane) by a couple of cells.
			for target := lo + extent/10 + 3; target < hi-extent/10-3; target++ {
				cur := pos()
				if isRow {
					h.Drag(cur, div.Rect.Y+1, target, div.Rect.Y+1)
				} else {
					h.Drag(div.Rect.X+1, cur, div.Rect.X+1, target)
				}
				h.Flush()
				if got := pos(); got != target {
					bad = append(bad, fmt.Sprintf("%d->%d", target, got))
				}
			}
			if len(bad) > 0 {
				t.Fatalf("divider did not land under the pointer for %d positions (pointer->divider): %v", len(bad), bad)
			}
		})
	}
}

// Only the left button drags a SplitPane's divider.
func TestSplitPaneDividerIgnoresNonLeftButtons(t *testing.T) {
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		return ui.SplitPane(ui.SplitPaneProps{
			Direction: style.Row,
			Style:     style.Style{Width: style.Cells(80), Height: style.Cells(20)},
			First:     matrix.Text("first"), Second: matrix.Text("second"),
		})
	}, 80, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	divX := func() int { return h.FindByTestID("split-divider").Rect.X }
	start := divX()
	if start < 10 || start > 60 {
		t.Fatalf("test setup: divider at x=%d", start)
	}
	eng := h.Engine()
	for _, btn := range []term.MouseButton{term.MouseRight, term.MouseMiddle} {
		eng.InjectEvent(term.MouseEvent{X: start, Y: 5, Button: btn, Action: term.MousePress})
		h.Flush()
		eng.InjectEvent(term.MouseEvent{X: start + 15, Y: 5, Button: btn, Action: term.MouseDrag})
		h.Flush()
		eng.InjectEvent(term.MouseEvent{X: start + 15, Y: 5, Button: btn, Action: term.MouseRelease})
		h.Flush()
		if got := divX(); got != start {
			t.Fatalf("dragging with button %v moved the divider from x=%d to x=%d", btn, start, got)
		}
	}
	h.Drag(start, 5, start+15, 5)
	h.Flush()
	if got := divX(); got != start+15 {
		t.Fatalf("dragging with the left button moved the divider to x=%d, want %d", got, start+15)
	}
}
