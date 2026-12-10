package ui_test

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
	"github.com/nickheyer/matrix/ui/editor"
)

// renderWithin mounts root in a w x h harness on a separate goroutine and fails the test if
// the initial render does not complete within d (an infinite loop on the UI goroutine).
func renderWithin(t *testing.T, d time.Duration, w, h int, root func(c *matrix.Ctx) matrix.Node) *matrixtest.Harness {
	t.Helper()
	type result struct {
		h   *matrixtest.Harness
		err error
	}
	done := make(chan result, 1)
	go func() {
		hh, err := matrixtest.New(root, w, h)
		done <- result{hh, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatal(r.err)
		}
		return r.h
	case <-time.After(d):
		t.Fatalf("render did not finish within %v (UI goroutine is stuck)", d)
		return nil
	}
}

// A single non-finite sample (NaN from 0/0, ±Inf from a division by zero) must not hang the
// render goroutine: plotted as a pixel row it converts to y=MinInt64, and the Bresenham walk
// towards it never returns.
func TestBrailleChartNonFiniteSamplesDoNotHang(t *testing.T) {
	cases := map[string][]float64{
		"nan":    {1, 2, math.NaN(), 4, 5},
		"posInf": {1, 2, math.Inf(1), 4, 5},
		"negInf": {1, 2, math.Inf(-1), 4, 5},
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			h := renderWithin(t, 3*time.Second, 40, 10, func(c *matrix.Ctx) matrix.Node {
				return ui.BrailleChart(ui.BrailleChartProps{
					Series: []ui.BrailleSeries{{Label: "cpu", Data: data}},
					Style:  style.Style{Width: style.Pct(100), Height: style.Pct(100)},
				})
			})
			defer h.Close()
			// The finite samples must still be plotted (braille dots present).
			if !strings.ContainsFunc(h.ScreenText(), func(r rune) bool { return r > 0x2800 && r <= 0x28FF }) {
				t.Fatalf("expected finite samples to be plotted:\n%s", h.ScreenText())
			}
		})
	}
}

// An explicit NaN axis bound is ignored (auto-scaled) instead of blanking the whole plot.
func TestBrailleChartNaNAxisBoundIsIgnored(t *testing.T) {
	nan := math.NaN()
	h := renderWithin(t, 3*time.Second, 40, 10, func(c *matrix.Ctx) matrix.Node {
		return ui.BrailleChart(ui.BrailleChartProps{
			Series: []ui.BrailleSeries{{Label: "x", Data: []float64{1, 5, 3}}},
			MaxY:   &nan,
			Style:  style.Style{Width: style.Pct(100), Height: style.Pct(100)},
		})
	})
	defer h.Close()
	if !strings.ContainsFunc(h.ScreenText(), func(r rune) bool { return r > 0x2800 && r <= 0x28FF }) {
		t.Fatalf("NaN MaxY blanked the plot:\n%s", h.ScreenText())
	}
}

// A series with exactly one sample is valid data and must be plotted as a dot.
func TestBrailleChartSinglePointSeriesIsPlotted(t *testing.T) {
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.BrailleChart(ui.BrailleChartProps{
			Series: []ui.BrailleSeries{{Label: "x", Data: []float64{42}}},
			Style:  style.Style{Width: style.Pct(100), Height: style.Pct(100)},
		})
	}, 40, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if !strings.ContainsFunc(h.ScreenText(), func(r rune) bool { return r > 0x2800 && r <= 0x28FF }) {
		t.Fatalf("single-sample series rendered no dot:\n%s", h.ScreenText())
	}
}

// sparkRow returns the sparkline glyphs on row y of the screen.
func sparkRow(h *matrixtest.Harness, y, w int) []rune {
	out := make([]rune, w)
	for x := 0; x < w; x++ {
		out[x] = h.CellAt(x, y).Rune
	}
	return out
}

// A NaN sample must not turn the whole sparkline into full-height bars, and ±Inf must not
// collapse the scale of every finite sample.
func TestSparklineNonFiniteSamples(t *testing.T) {
	render := func(data []float64) []rune {
		h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
			return ui.Sparkline(ui.SparklineProps{Data: data})
		}, len(data), 1)
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		return sparkRow(h, 0, len(data))
	}
	want := render([]float64{1, 2, 3, 4, 5, 6, 7, 8})

	for name, data := range map[string][]float64{
		"leadingNaN": {math.NaN(), 1, 2, 3, 4, 5, 6, 7, 8},
		"middleNaN":  {1, 2, 3, 4, math.NaN(), 5, 6, 7, 8},
		"posInf":     {1, 2, 3, 4, math.Inf(1), 5, 6, 7, 8},
		"negInf":     {1, 2, 3, 4, math.Inf(-1), 5, 6, 7, 8},
	} {
		t.Run(name, func(t *testing.T) {
			got := render(data)
			var finite []rune
			for i, v := range data {
				if math.IsNaN(v) || math.IsInf(v, 0) {
					if got[i] == '█' {
						t.Fatalf("non-finite sample at %d drawn as a full bar: %q", i, string(got))
					}
					continue
				}
				finite = append(finite, got[i])
			}
			if string(finite) != string(want) {
				t.Fatalf("finite samples mis-scaled: got %q want %q (full row %q)", string(finite), string(want), string(got))
			}
		})
	}
}

// ProgressBar must treat a NaN fraction (0/0 progress) as 0%, not print "NaN%".
func TestProgressBarNaN(t *testing.T) {
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.ProgressBar(ui.ProgressBarProps{Value: math.NaN(), ShowPercent: true})
	}, 30, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	txt := h.ScreenText()
	if strings.Contains(txt, "NaN") || !strings.Contains(txt, "0%") {
		t.Fatalf("NaN progress rendered %q", txt)
	}
}

func screenLines(h *matrixtest.Harness) []string {
	lines := strings.Split(h.ScreenText(), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	return lines
}

// Inline **bold** must flow as ordinary paragraph text: no gaps between the bold run and its
// neighbours, and long paragraphs containing bold must word-wrap as one paragraph.
func TestMarkdownInlineBoldFlowsAsParagraph(t *testing.T) {
	src := "This is **bold** text\n" +
		"- item **b** end\n" +
		"alpha beta gamma delta **epsilon zeta** eta theta iota kappa lambda mu"
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.Markdown(src)
	}, 30, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	lines := screenLines(h)
	if lines[0] != "This is bold text" {
		t.Fatalf("line 0 = %q, want %q\n%s", lines[0], "This is bold text", h.ScreenText())
	}
	if lines[1] != "• item b end" {
		t.Fatalf("line 1 = %q, want %q\n%s", lines[1], "• item b end", h.ScreenText())
	}
	want := []string{
		"alpha beta gamma delta epsilon",
		"zeta eta theta iota kappa",
		"lambda mu",
	}
	for i, w := range want {
		if lines[2+i] != w {
			t.Fatalf("paragraph line %d = %q, want %q\n%s", i, lines[2+i], w, h.ScreenText())
		}
	}
	// The bold run keeps its bold attribute.
	if n := h.FindByText("epsilon"); n == nil || n.Style.Attrs&style.AttrBold == 0 {
		t.Fatalf("bold run lost its bold attribute")
	}
}

// An unmatched ** delimiter is literal text (CommonMark), not a silent bold toggle.
func TestMarkdownUnmatchedBoldDelimiterIsLiteral(t *testing.T) {
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return ui.Markdown("**a** b **c")
	}, 30, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if got := screenLines(h)[0]; got != "a b **c" {
		t.Fatalf("got %q, want %q", got, "a b **c")
	}
}

type testKeywordHighlighter struct{}

func (testKeywordHighlighter) HighlightLine(_ int, line string) []editor.TokenSpan {
	if i := strings.Index(line, "func"); i >= 0 {
		return []editor.TokenSpan{{Start: i, End: i + 4, FG: style.RGB(255, 0, 0)}}
	}
	return nil
}

func testMarkdownDoc(blocks int) string {
	var sb strings.Builder
	for i := 0; i < blocks; i++ {
		fmt.Fprintf(&sb, "## Section %d\nSome **bold** prose for section %d.\n- item one\n- item two\n```go\nfunc f%d() int {\n\treturn %d\n}\n```\n", i, i, i, i)
	}
	return sb.String()
}

var testHL = func(string) editor.Highlighter { return testKeywordHighlighter{} }

// BenchmarkMarkdownParentRerender measures a re-render of a parent whose state is unrelated
// to a large highlighted Markdown child (e.g. a status bar clock or a keystroke elsewhere).
// Parsing and highlighting are memoized on the source, so such a render redoes neither.
func BenchmarkMarkdownParentRerender(b *testing.B) {
	src := testMarkdownDoc(60) // ~600 lines
	var bump func(func(int) int)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		n, set := matrix.UseStateFunc(c, 0)
		bump = set
		return matrix.Col(matrix.HostProps{},
			matrix.Text(fmt.Sprintf("tick %d", n)),
			ui.MarkdownWith(ui.MarkdownProps{Source: src, Highlight: testHL}),
		)
	}, 80, 40)
	if err != nil {
		b.Fatal(err)
	}
	defer h.Close()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bump(func(v int) int { return v + 1 })
		h.Flush()
	}
}
