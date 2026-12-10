package neo_test

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/neo"
	"github.com/nickheyer/matrix/term"
)

// toastHarness mounts a NotificationProvider at the reference default placement (bottom-end)
// with a memory terminal whose output can be inspected for idle frames.
func toastHarness(t *testing.T, dur time.Duration) (*harness.Harness, *term.MemoryTerminal, *neo.NotificationHandle) {
	t.Helper()
	var handle neo.NotificationHandle
	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.NotificationProvider(neo.NotificationProviderProps{DefaultDur: dur, StackTestID: "stack"},
				matrix.FC0(func(c *matrix.Ctx) matrix.Node {
					handle = neo.UseNotifications(c)
					return matrix.Text("page")
				})))
	}
	mem := term.NewMemoryTerminal(80, 24)
	h, err := harness.NewWithOptions(app, 80, 24, matrix.WithTerminal(mem))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	h.Flush()
	return h, mem, &handle
}

// advance steps the fake clock in frame-sized slices so intervals registered by renders
// inside the advance keep their cadence (one long AdvanceClock only ticks a freshly mounted
// interval once).
func advance(h *harness.Harness, d time.Duration) {
	for d > 0 {
		step := min(d, 50*time.Millisecond)
		h.AdvanceClock(step)
		d -= step
	}
}

// TestToastPauseResumeConcurrentWithPushDismiss races hover-driven pause/resume against
// pushes, dismissals and clears from other goroutines (run with -race).
func TestToastPauseResumeConcurrentWithPushDismiss(t *testing.T) {
	h, _, n := toastHarness(t, 40*time.Millisecond)
	handle := *n
	done := make(chan struct{})
	for g := 0; g < 4; g++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for i := 0; i < 20; i++ {
				id := handle.Push(neo.NotificationItem{Title: "R", Content: "R", Duration: 20 * time.Millisecond, OnDismiss: func(string) {}})
				if i%3 == 0 {
					handle.Dismiss(id)
					handle.Dismiss(id)
				}
			}
		}()
	}
	for i := 0; i < 12; i++ {
		if i%2 == 0 {
			h.Hover(60, 20)
		} else {
			h.Hover(0, 0)
		}
		advance(h, 30*time.Millisecond)
	}
	for g := 0; g < 4; g++ {
		<-done
	}
	handle.Clear()
	h.Hover(0, 0)
	advance(h, 3*time.Second)
	if h.FindByTestID("stack") != nil {
		t.Fatalf("all toasts must have left and the stack unmounted:\n%s", h.ScreenText())
	}
}
