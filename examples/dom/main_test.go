package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/testutil"
)

func assertDomPerformance(t *testing.T, eng *matrix.Engine, phase string) {
	t.Helper()
	snap := eng.MetricsSnapshot()
	totalNodes := snap.LastFrame.LayoutVisited + snap.LastFrame.LayoutSkipped
	if totalNodes <= 0 || totalNodes >= 2000 {
		t.Fatalf("%s: expected O(viewport) layout nodes (<2000) for 1M rows, got %d (visited=%d skipped=%d)",
			phase, totalNodes, snap.LastFrame.LayoutVisited, snap.LastFrame.LayoutSkipped)
	}
	// `go test -race ./...` in parallel, occasional 10-25ms OS preemption / GC stalls on GH runners
	if snap.P50FrameTime > 50*time.Millisecond {
		t.Fatalf("%s: expected fast median frame time, got P50=%v (P99=%v, slow=%+v)",
			phase, snap.P50FrameTime, snap.P99FrameTime, snap.SlowRenders)
	}
}

func TestDomMillionRowBenchmarkEndToEnd(t *testing.T) {
	var eng *matrix.Engine
	h, err := testutil.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.FC(DomApp, eng)
	}, 140, 44)
	if err != nil {
		t.Fatal(err)
	}
	eng = h.Engine()
	defer h.Close()

	// Wait for off-UI 1,000,000-row hydration to complete cleanly.
	if !h.WaitFor(10*time.Second, func() bool {
		return h.Contains("1,000,000 / 1,000,000")
	}) {
		t.Fatalf("expected 1,000,000 rows hydrated cleanly:\n%s", h.ScreenText())
	}
	screen := h.ScreenText()
	if !h.Contains("MATRIX VDOM") || !h.Contains("Slow ") || !h.Contains("Mutation Rate") || !h.Contains("Mutate Rows") || !h.Contains("(vis)") {
		t.Fatalf("expected VDOM header, mutation controls, and Slow telemetry:\n%s", screen)
	}
	lower := strings.ToLower(screen)
	if strings.Contains(lower, "fps") || strings.Contains(lower, "storm") {
		t.Fatalf("expected FPS and storm wording removed from UI:\n%s", screen)
	}
	assertDomPerformance(t, eng, "after hydrating 1M rows")

	// Verify Mutation Rate slowly sweeps automatically over time.
	beforeSweep := h.ScreenText()
	h.AdvanceClock(2500 * time.Millisecond)
	afterSweep := h.ScreenText()
	if beforeSweep == afterSweep {
		t.Fatalf("expected Mutation Rate slider and mutations to advance automatically")
	}
	assertDomPerformance(t, eng, "during live mutations")

	// Manually set Mutation Rate slider all the way right (50.0k/s) and verify it holds manually.
	rateSlider := h.FindByTestID("mutation-rate-slider")
	if rateSlider == nil {
		t.Fatalf("mutation-rate-slider not found:\n%s", h.ScreenText())
	}
	h.Click(rateSlider.Rect.X+rateSlider.Rect.W-1, rateSlider.Rect.Y)
	if !h.Contains("50.0k/s") {
		t.Fatalf("expected manual Mutation Rate set to 50.0k/s:\n%s", h.ScreenText())
	}
	h.AdvanceClock(2000 * time.Millisecond)
	if !h.Contains("50.0k/s") {
		t.Fatalf("expected manual Mutation Rate to stay at 50.0k/s instead of auto-sweeping:\n%s", h.ScreenText())
	}

	// Manually drag Mutate Rows slider all the way right (1.00M rows), then snap back to visible rows.
	rowsSlider := h.FindByTestID("mutate-rows-slider")
	if rowsSlider == nil {
		t.Fatalf("mutate-rows-slider not found:\n%s", h.ScreenText())
	}
	h.Click(rowsSlider.Rect.X+rowsSlider.Rect.W-1, rowsSlider.Rect.Y)
	if !h.Contains("1.00M rows") {
		t.Fatalf("expected Mutate Rows slider to target 1.00M rows:\n%s", h.ScreenText())
	}
	if !h.ClickTestID("mutate-rows-vis") {
		t.Fatal("mutate-rows-vis chip not found")
	}
	if !h.Contains("(vis)") {
		t.Fatalf("expected Mutate Rows to snap back to visible rows:\n%s", h.ScreenText())
	}

	// Toggle 3-choice Target Rows slider: Random -> Bottom -> Top.
	if !h.ClickTestID("target-random") || !h.Contains("● Random") {
		t.Fatalf("expected ● Random selected:\n%s", h.ScreenText())
	}
	if !h.ClickTestID("target-bottom") || !h.Contains("● Bottom") {
		t.Fatalf("expected ● Bottom selected:\n%s", h.ScreenText())
	}
	if !h.ClickTestID("target-top") || !h.Contains("● Top") {
		t.Fatalf("expected ● Top selected:\n%s", h.ScreenText())
	}

	// Jump to row #1,000,000 ('G') and back to top ('g').
	h.Type("G")
	if !h.Contains("#1000000") {
		t.Fatalf("expected jump to row #1000000:\n%s", h.ScreenText())
	}
	h.Type("g")
	if !h.Contains("#0000001") {
		t.Fatalf("expected jump back to row #0000001:\n%s", h.ScreenText())
	}

	// Non-blocking search across 1,000,000 live rows ('/' -> "critical eu-central" -> Enter).
	h.Type("/")
	h.Type("critical eu-central")
	h.Press(term.KeyEnter)
	if !h.WaitFor(10*time.Second, func() bool {
		return h.Contains("matches") && h.Contains("eu-central-1") && h.Contains("CRITICAL")
	}) {
		t.Fatalf("expected filtered critical eu-central-1 matches:\n%s", h.ScreenText())
	}
	assertDomPerformance(t, eng, "after 1M-row filter")

	// Cycle sort ('s') -> CPU descending.
	h.Type("s")
	if !h.WaitFor(10*time.Second, func() bool {
		return h.Contains("CPU % ▼")
	}) {
		t.Fatalf("expected CPU descending sort indicator:\n%s", h.ScreenText())
	}

	// Toggle DevTools ('d') and close with Escape.
	h.Type("d")
	if h.FindByTestID("devtools-dragbar") == nil {
		t.Fatalf("expected DevTools overlay open after 'd':\n%s", h.ScreenText())
	}
	h.Press(term.KeyEscape)
	if h.FindByTestID("devtools-dragbar") != nil {
		t.Fatalf("expected DevTools overlay closed after Escape")
	}
}

func TestDatasetMutateBatchTargetModes(t *testing.T) {
	const n = 200
	const pool = 20

	t.Run("top targets only first pool rows", func(t *testing.T) {
		ds := newDataset(n)
		ds.mutateBatch(500, pool, mutateTop, nil, 7)
		hits := 0
		for i := range n {
			if ds.rowAt(i).epoch == 7 {
				if i >= pool {
					t.Fatalf("mutateTop mutated row %d outside [0, %d)", i, pool)
				}
				hits++
			}
		}
		if hits == 0 {
			t.Fatal("expected mutateTop to mutate rows in top pool")
		}
	})

	t.Run("bottom targets only last pool rows", func(t *testing.T) {
		ds := newDataset(n)
		ds.mutateBatch(500, pool, mutateBottom, nil, 9)
		hits := 0
		for i := range n {
			if ds.rowAt(i).epoch == 9 {
				if i < n-pool {
					t.Fatalf("mutateBottom mutated row %d outside [%d, %d)", i, n-pool, n)
				}
				hits++
			}
		}
		if hits == 0 {
			t.Fatal("expected mutateBottom to mutate rows in bottom pool")
		}
	})

	t.Run("random scatters pool rows across full range", func(t *testing.T) {
		ds := newDataset(n)
		ds.mutateBatch(800, pool, mutateRandom, nil, 11)
		hits := 0
		inFirstHalf := 0
		inSecondHalf := 0
		for i := range n {
			if ds.rowAt(i).epoch == 11 {
				hits++
				if i < n/2 {
					inFirstHalf++
				} else {
					inSecondHalf++
				}
			}
		}
		if hits > pool || hits < pool-2 {
			t.Fatalf("expected ~%d distinct rows mutated in random pool, got %d", pool, hits)
		}
		if inFirstHalf == 0 || inSecondHalf == 0 {
			t.Fatalf("expected random pool scattered across both halves, got first=%d second=%d", inFirstHalf, inSecondHalf)
		}
	})
}

func TestDatasetQueryAndSortFiltersCorrectly(t *testing.T) {
	ds := newDataset(2000)

	idxs, _, err := ds.queryAndSort(context.Background(), "critical eu-central", "id", false)
	if err != nil {
		t.Fatalf("queryAndSort failed: %v", err)
	}
	if len(idxs) == 0 {
		t.Fatal("expected matches for 'critical eu-central'")
	}
	for _, idx := range idxs {
		row := ds.rowAt(idx)
		if row.regionName() != "eu-central-1" || statusNames[row.statusIdx] != "CRITICAL" {
			t.Fatalf("unexpected row matched 'critical eu-central': %+v", row)
		}
	}

	idMatches, _, err := ds.queryAndSort(context.Background(), "#1234", "id", false)
	if err != nil {
		t.Fatalf("queryAndSort(#1234) failed: %v", err)
	}
	if len(idMatches) != 1 || ds.rowAt(idMatches[0]).id != 1234 {
		t.Fatalf("expected single match for #1234, got %v", idMatches)
	}
}
