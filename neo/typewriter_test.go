package neo_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/neo"
)

// A Typewriter whose Lines are replaced by fewer or shorter lines keeps running instead of
// indexing past the new ones.
func TestTypewriterSurvivesShorterLines(t *testing.T) {
	for _, mode := range []neo.TypewriterMode{neo.TypewriterWrite, neo.TypewriterDelete} {
		var setLines func([]string)
		shrunk, typed := false, ""
		h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
			lines, sl := matrix.UseState(c, []string{"one", "two", "a longer third line"})
			setLines = sl
			return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
				neo.Typewriter(neo.TypewriterProps{Lines: lines, Mode: mode, Infinite: true,
					Speed: 10 * time.Millisecond, DeleteSpeed: 10 * time.Millisecond, TestID: "tw",
					OnType: func(_ int, s string) {
						if shrunk && !strings.HasPrefix("x", s) {
							typed = s
						}
					}}))
		}, 60, 6)
		if err != nil {
			t.Fatal(err)
		}
		h.Flush()
		// Into the third line: writing has typed a few of its characters, deleting has
		// removed only a few of them.
		h.AdvanceClock(115 * time.Millisecond)
		setLines([]string{"x"})
		shrunk = true
		h.Flush()
		h.AdvanceClock(100 * time.Millisecond)
		if typed != "" {
			t.Fatalf("mode %d: OnType reported %q, which is not part of the new line", mode, typed)
		}
		if !h.Contains("x") && mode == neo.TypewriterWrite {
			t.Fatalf("mode %d: the new line is not being typed:\n%s", mode, h.ScreenText())
		}
		h.Close()
	}
}

// A Typewriter whose Lines go from some to none and back keeps rendering (it runs the same
// hooks with and without lines), and lines given after none play from their start.
func TestTypewriterLinesEmptiedAndRefilled(t *testing.T) {
	for _, mode := range []neo.TypewriterMode{neo.TypewriterWrite, neo.TypewriterDelete} {
		var setLines func([]string)
		var renderErr error
		h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
			lines, set := matrix.UseState(c, []string(nil))
			setLines = set
			return matrix.ErrorBoundary(matrix.ErrorBoundaryProps{
				Fallback: func(err error, _ string, _ func()) matrix.Node {
					renderErr = err
					return matrix.Text("render failed")
				},
			}, neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
				neo.Typewriter(neo.TypewriterProps{Lines: lines, Mode: mode, Infinite: true,
					Speed: 10 * time.Millisecond, DeleteSpeed: 10 * time.Millisecond,
					PauseDuration: time.Second, CaretChar: "|"})))
		}, 40, 4)
		if err != nil {
			t.Fatal(err)
		}

		for i, lines := range [][]string{{"abc"}, nil, {"xyz"}, {}, {"xyz"}} {
			setLines(lines)
			h.Flush()
			if renderErr != nil {
				t.Fatalf("mode %d, step %d (lines %q): %v", mode, i, lines, renderErr)
			}
			if len(lines) == 0 {
				if h.Contains("abc") || h.Contains("xyz") || h.Contains("|") {
					t.Fatalf("mode %d, step %d: a typewriter without lines shows text:\n%s", mode, i, h.ScreenText())
				}
				h.AdvanceClock(50 * time.Millisecond)
				continue
			}
			want := lines[0] + "|"
			if mode == neo.TypewriterWrite {
				// Writing starts from nothing and has typed the whole line after three ticks.
				if h.Contains(lines[0]) {
					t.Fatalf("mode %d, step %d: the line did not start from its beginning:\n%s", mode, i, h.ScreenText())
				}
				h.AdvanceClock(35 * time.Millisecond)
			}
			// Deleting starts from the whole line.
			if !h.Contains(want) {
				t.Fatalf("mode %d, step %d: want %q on screen:\n%s", mode, i, want, h.ScreenText())
			}
		}
		h.Close()
	}
}

func TestTypewriterKeepLinesTranscriptAndLinger(t *testing.T) {
	completed := false
	h, err := harness.New(func(*matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeDark},
			neo.Typewriter(neo.TypewriterProps{
				Lines:         []string{"hi", "go"},
				Speed:         10 * time.Millisecond,
				PauseDuration: 30 * time.Millisecond,
				Linger:        40 * time.Millisecond,
				KeepLines:     true,
				LinePrefix:    ">",
				TestID:        "transcript",
				OnComplete:    func() { completed = true },
			}),
		)
	}, 40, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Type first line ("hi" = 2 ticks -> 25ms) and rest before second line.
	h.AdvanceClock(25 * time.Millisecond)
	if !h.Contains("> hi") {
		t.Fatalf("expected first line typed with prefix:\n%s", h.ScreenText())
	}
	// Advance past pause (30ms) + second line (20ms), still lingering before OnComplete.
	h.AdvanceClock(55 * time.Millisecond)
	if !h.Contains("> hi") || !h.Contains("> go") {
		t.Fatalf("expected both lines visible stacked:\n%s", h.ScreenText())
	}
	if completed {
		t.Fatalf("OnComplete fired before Linger elapsed")
	}
	h.AdvanceClock(60 * time.Millisecond)
	if !completed {
		t.Fatalf("expected OnComplete after Linger elapsed")
	}
}
