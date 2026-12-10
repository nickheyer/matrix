package neo_test

import (
	"math"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/neo"
	"github.com/nickheyer/matrix/style"
)

// A NaN value (an unknown total, 0/0) shows an empty bar that settles like any other: it must
// not re-render every frame or keep its tween timer running.
func TestProgressNaNValueSettles(t *testing.T) {
	renders := 0
	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialRenderMode: neo.RenderText},
			matrix.Col(
				matrix.HostProps{},
				matrix.FC0(func(c *matrix.Ctx) matrix.Node {
					renders++
					return neo.Progress(neo.ProgressProps{Value: math.NaN(), Buffer: math.NaN(), ShowPercent: true, Width: style.Cells(20)})
				}),
			),
		)
	}
	h, err := harness.New(app, 30, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.AdvanceClock(2 * time.Second)
	if n := h.Clock().PendingCount(); n != 0 {
		t.Fatalf("a NaN progress bar keeps %d timers armed after settling", n)
	}
	m0 := h.Engine().MetricsSnapshot().FrameCount
	h.Flush()
	h.AdvanceClock(time.Second)
	if m1 := h.Engine().MetricsSnapshot().FrameCount; m1 != m0 {
		t.Fatalf("an idle NaN progress bar rendered %d more frames", m1-m0)
	}
	if !h.Contains("0%") || renders != 1 {
		t.Fatalf("expected an empty bar reading 0%% (parent renders %d):\n%s", renders, h.ScreenText())
	}
}

// A mounted Progress can switch between indeterminate and determinate: it runs the same hooks
// either way, and the determinate value shows again (and settles) after the switch back.
func TestProgressTogglesIndeterminateOnTheSameInstance(t *testing.T) {
	for _, startIndet := range []bool{false, true} {
		var setIndet func(bool)
		var renderErr error
		h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
			indet, set := matrix.UseState(c, startIndet)
			setIndet = set
			return matrix.ErrorBoundary(matrix.ErrorBoundaryProps{
				Fallback: func(err error, _ string, _ func()) matrix.Node {
					renderErr = err
					return matrix.Text("render failed")
				},
			}, neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
				neo.Progress(neo.ProgressProps{Value: 40, Indeterminate: indet, ShowPercent: true, Width: style.Cells(20)})))
		}, 40, 4)
		if err != nil {
			t.Fatal(err)
		}
		for i, indet := range []bool{!startIndet, startIndet, !startIndet, startIndet} {
			setIndet(indet)
			h.Flush()
			h.AdvanceClock(1500 * time.Millisecond)
			if renderErr != nil {
				t.Fatalf("start indeterminate=%v, step %d (indeterminate=%v): %v", startIndet, i, indet, renderErr)
			}
			want := " 40%"
			if indet {
				want = "..."
			}
			if !h.Contains(want) {
				t.Fatalf("start indeterminate=%v, step %d (indeterminate=%v): want %q on screen:\n%s", startIndet, i, indet, want, h.ScreenText())
			}
		}
		h.Close()
	}
}

// Track and Elevation change how a Progress bar is drawn, in text and pixel mode alike. A nil
// Track is the default track and Track false draws the bars alone (with no track there is
// nothing to raise or carve). Elevation 0 is the default carved track (-2); a negative
// elevation carves the track that deep and a positive one raises it, clamped to the shallow
// range. ProgressBar passes its Elevation on.
func TestProgressTrackAndElevationAreDrawn(t *testing.T) {
	on, off := true, false
	for _, rm := range widgetRenderModes {
		for _, mode := range []neo.Mode{neo.ModeLight, neo.ModeDark} {
			look := func(p neo.ProgressProps) string {
				p.Value, p.Buffer, p.Width = 40, 70, style.Cells(20)
				return widgetLook(t, rm, mode, neo.Progress(p))
			}
			base := look(neo.ProgressProps{})
			if look(neo.ProgressProps{Track: &on}) != base {
				t.Errorf("%s/%s: Track true must draw the default bar", rm, mode)
			}
			bare := look(neo.ProgressProps{Track: &off})
			if bare == base {
				t.Errorf("%s/%s: Track false does not change the bar", rm, mode)
			}
			if look(neo.ProgressProps{Track: &off, Elevation: 3}) != bare {
				t.Errorf("%s/%s: Elevation changed a bar without a track", rm, mode)
			}
			looks := map[string]int{base: 2}
			for _, e := range []int{-3, -1, 1, 2, 3} {
				got := look(neo.ProgressProps{Elevation: e})
				if prev, dup := looks[got]; dup {
					t.Errorf("%s/%s: Elevation %d draws the same bar as elevation %d", rm, mode, e, -prev)
				}
				looks[got] = -e
			}
			if look(neo.ProgressProps{Elevation: -2}) != base {
				t.Errorf("%s/%s: Elevation -2 must draw the default bar", rm, mode)
			}
			if look(neo.ProgressProps{Elevation: -8}) != look(neo.ProgressProps{Elevation: -3}) ||
				look(neo.ProgressProps{Elevation: 8}) != look(neo.ProgressProps{Elevation: 3}) {
				t.Errorf("%s/%s: elevations beyond the shallow range are not clamped", rm, mode)
			}
			bar := func(e int) string {
				return widgetLook(t, rm, mode, neo.ProgressBar(neo.ProgressBarProps{Value: 40, Elevation: e, Width: style.Cells(20)}))
			}
			if bar(3) == bar(0) {
				t.Errorf("%s/%s: ProgressBar Elevation does not change the bar", rm, mode)
			}
		}
	}
}
