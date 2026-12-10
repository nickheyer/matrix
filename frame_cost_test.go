package matrix_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

// Showing and hiding the overflow tooltip, and moving the DevTools highlight, change a small
// rectangle of the screen. The frames that do it repaint and rewrite that rectangle, not the
// screen.
func TestTooltipAndHighlightFramesRepaintOnlyTheirRectangle(t *testing.T) {
	long := "upstream connection pool exhausted on cluster-us-west-2b after 3 retries"
	app := func(c *matrix.Ctx) matrix.Node {
		rows := []matrix.Node{
			matrix.Box(
				matrix.HostProps{Style: style.Style{Width: style.Cells(30), Height: style.Cells(1)}},
				matrix.TextProps(long, matrix.HostProps{TestID: "line", Style: style.Style{TextWrap: style.WrapTruncate}}),
			),
		}
		for i := 0; i < 30; i++ {
			rows = append(rows, matrix.Text(fmt.Sprintf("row %02d %s", i, strings.Repeat("=", 100))))
		}
		return matrix.Col(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}}, rows...)
	}
	h, err := matrixtest.New(app, 120, 40)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	const screen = 120 * 40
	frames := func() uint64 { return h.Engine().MetricsSnapshot().FrameCount }
	// small asserts that exactly one more frame was painted since before, and that it repainted
	// and rewrote a fraction of the screen.
	small := func(what string, before uint64) {
		t.Helper()
		snap := h.Engine().MetricsSnapshot()
		if snap.FrameCount != before+1 {
			t.Fatalf("%s: %d frames were painted, want 1", what, snap.FrameCount-before)
		}
		if f := snap.LastFrame; f.CellsChanged == 0 || f.CellsChanged > screen/4 || f.CellsPainted > screen/4 {
			t.Fatalf("%s: the frame repainted %d and rewrote %d of %d cells", what, f.CellsPainted, f.CellsChanged, screen)
		}
	}

	line := h.FindByTestID("line")
	h.Hover(line.Rect.X+2, line.Rect.Y)
	before := frames()
	h.AdvanceClock(250 * time.Millisecond)
	if !h.Contains("Full Text") || !h.Contains("cluster-us-west-2b") {
		t.Fatalf("the tooltip did not appear:\n%s", h.ScreenText())
	}
	small("showing the tooltip", before)

	before = frames()
	h.Hover(100, 35)
	if h.Contains("Full Text") || !h.Contains("row 00 ====") || !h.Contains("row 05 ====") {
		t.Fatalf("the tooltip was not painted over:\n%s", h.ScreenText())
	}
	small("hiding the tooltip", before)

	plain := h.CellAt(4, 10)
	before = frames()
	h.Engine().SetHighlightRect(&term.Rect{X: 4, Y: 10, W: 20, H: 3})
	h.Flush()
	if got := h.CellAt(4, 10); got.Equal(plain) {
		t.Fatalf("the highlight did not change the cell at its corner: %+v", got)
	}
	small("showing the highlight", before)

	before = frames()
	h.Engine().SetHighlightRect(nil)
	h.Flush()
	if got := h.CellAt(4, 10); !got.Equal(plain) {
		t.Fatalf("the highlight was not painted over: %+v at its corner, want %+v", got, plain)
	}
	small("hiding the highlight", before)
}

// Scrolling a pane moves most of its rows a few lines. The terminal is told to move them, and
// only the lines that come into view are written.
func TestScrollingAPaneMovesItsRowsInTheTerminal(t *testing.T) {
	line := func(i int) string {
		var sb strings.Builder
		fmt.Fprintf(&sb, "line %04d ", i)
		for j := 0; j < 100; j++ {
			sb.WriteByte(byte('a' + (i*7+j*3+j*j*i)%26))
		}
		return sb.String()
	}
	var scrollTo func(int)
	app := func(c *matrix.Ctx) matrix.Node {
		top, setTop := matrix.UseState(c, 0)
		scrollTo = setTop
		rows := make([]matrix.Node, 0, 200)
		for i := 0; i < 200; i++ {
			rows = append(rows, matrix.Text(line(i), style.Style{TextWrap: style.WrapNone, Height: style.Cells(1), NoShrink: true}))
		}
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.Text("title", style.Style{Height: style.Cells(1), NoShrink: true}),
			matrix.Col(matrix.HostProps{
				TestID:  "pane",
				ScrollY: top,
				Style:   style.Style{Height: style.Cells(28), NoShrink: true, Overflow: style.OverflowScroll},
			}, rows...),
			matrix.Text("status", style.Style{Height: style.Cells(1), NoShrink: true}),
		)
	}
	h, err := matrixtest.New(app, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if !h.Contains("line 0000") || !h.Contains("line 0027") || !h.Contains("status") {
		t.Fatalf("unexpected first frame:\n%s", h.ScreenText())
	}

	for _, step := range []struct{ to, moved int }{{3, 25}, {4, 27}, {1, 25}, {0, 27}} {
		scrollTo(step.to)
		h.Flush()
		if !h.Contains(fmt.Sprintf("line %04d", step.to)) || !h.Contains(fmt.Sprintf("line %04d", step.to+27)) ||
			h.Contains(fmt.Sprintf("line %04d", step.to+28)) || !h.Contains("title") || !h.Contains("status") {
			t.Fatalf("scrolled to line %d:\n%s", step.to, h.ScreenText())
		}
		f := h.Engine().MetricsSnapshot().LastFrame
		if f.RowsScrolled != step.moved {
			t.Fatalf("scrolling to line %d moved %d rows in the terminal, want %d", step.to, f.RowsScrolled, step.moved)
		}
		if lines := 28 - step.moved; f.CellsChanged > lines*100 {
			t.Fatalf("scrolling to line %d wrote %d cells for %d new lines of 100", step.to, f.CellsChanged, lines)
		}
	}
}

func TestWithoutScrollRegionsWritesScrolledRowsInFull(t *testing.T) {
	var scrollTo func(int)
	app := func(c *matrix.Ctx) matrix.Node {
		top, setTop := matrix.UseState(c, 0)
		scrollTo = setTop
		rows := make([]matrix.Node, 0, 20)
		for y := 0; y < 20; y++ {
			rows = append(rows, matrix.Text(strings.Repeat(string(rune('a'+(top+y)%26)), 80), style.Style{Height: style.Cells(1), NoShrink: true}))
		}
		return matrix.Col(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}}, rows...)
	}
	for _, off := range []bool{false, true} {
		var opts []matrix.Option
		if off {
			opts = append(opts, matrix.WithoutScrollRegions())
		}
		h, err := matrixtest.NewWithOptions(app, 80, 20, opts...)
		if err != nil {
			t.Fatal(err)
		}
		scrollTo(2)
		h.Flush()
		f := h.Engine().MetricsSnapshot().LastFrame
		if !h.Contains(strings.Repeat("c", 80)) || h.Contains(strings.Repeat("a", 80)) {
			t.Fatalf("off=%v: the rows did not scroll:\n%s", off, h.ScreenText())
		}
		if scrolled := f.RowsScrolled > 0; scrolled == off {
			t.Fatalf("off=%v: %d rows were scrolled by the terminal, %d cells written", off, f.RowsScrolled, f.CellsChanged)
		}
		h.Close()
	}
}

// Flush finishes a render that would normally take several time slices, so a test sees the new
// frame whether the machine is idle or overloaded.
func TestFlushFinishesATimeSlicedRender(t *testing.T) {
	var set func(int)
	app := func(c *matrix.Ctx) matrix.Node {
		n, setN := matrix.UseState(c, 0)
		set = setN
		rows := make([]matrix.Node, 0, 300)
		for i := 0; i < 300; i++ {
			rows = append(rows, matrix.Text(fmt.Sprintf("row %d shows %d", i, n)))
		}
		return matrix.Col(matrix.HostProps{}, rows...)
	}
	// A slice so short that every one of them renders a single element.
	h, err := matrixtest.NewWithOptions(app, 40, 10, func(o *matrix.Options) { o.TimeSlice = time.Nanosecond })
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	set(7) // from outside an event handler: not urgent, rendered in time slices
	h.Flush()
	if !h.Contains("row 0 shows 7") || !h.Contains("row 9 shows 7") {
		t.Fatalf("the screen after Flush still shows the old state:\n%s", h.ScreenText())
	}
}
