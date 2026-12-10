package main

import (
	"runtime"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/examples/3d/render3d"
	"github.com/nickheyer/matrix/internal/harness"
)

func Test3DExampleBoundedHeapAndRender(t *testing.T) {
	store, err := render3d.NewStore("")
	if err != nil {
		t.Fatal(err)
	}
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		return matrix.FC(App, appProps{store: store})
	}, 120, 36)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.WaitFor(3*time.Second, func() bool { return h.Contains("Torus") && h.Contains("Cube") }) {
		t.Fatalf("expected 3D model viewer UI:\n%s", h.ScreenText())
	}
	// Toggle spin and step a few frames, then toggle compare view (6 viewports).
	h.Type(" ")
	h.AdvanceClock(200 * time.Millisecond)
	h.Type("c")
	h.AdvanceClock(200 * time.Millisecond)

	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	if ms.HeapAlloc > 128<<20 {
		t.Fatalf("unexpectedly high HeapAlloc after 6-pane compare: %d MB", ms.HeapAlloc>>20)
	}
	t.Logf("HeapAlloc after 6-pane compare: %.1f MB", float64(ms.HeapAlloc)/(1<<20))
}
