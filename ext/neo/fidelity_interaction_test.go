package neo_test

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

// injectNoFlush delivers events back to back without any intermediate render, the way a
// terminal read containing several keys (fast typing, key repeat, bursts) reaches the app.
func injectNoFlush(h *matrixtest.Harness, evs ...term.Event) {
	for _, ev := range evs {
		h.Engine().InjectEvent(ev)
	}
	h.Flush()
}

func runeKeys(s string) []term.Event {
	out := make([]term.Event, 0, len(s))
	for _, r := range s {
		out = append(out, term.KeyEvent{Key: term.KeyRune, Rune: r})
	}
	return out
}

func repeatKey(k term.Key, n int) []term.Event {
	out := make([]term.Event, n)
	for i := range out {
		out[i] = term.KeyEvent{Key: k}
	}
	return out
}

func TestInputKeyBurstWithoutFlush(t *testing.T) {
	for _, controlled := range []bool{true, false} {
		var last string
		app := func(c *matrix.Ctx) matrix.Node {
			val, setVal := matrix.UseState(c, "Grace")
			props := neo.InputProps{FocusID: "burst", AutoFocus: true, TestID: "burst"}
			if controlled {
				props.Value = val
				props.OnChange = func(s string) { last = s; setVal(s) }
			} else {
				props.DefaultValue = "Grace"
				props.OnChange = func(s string) { last = s }
			}
			return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight}, neo.Input(props))
		}
		h, err := matrixtest.New(app, 60, 8)
		if err != nil {
			t.Fatal(err)
		}
		h.Flush()

		injectNoFlush(h, repeatKey(term.KeyBackspace, 5)...)
		if last != "" {
			t.Fatalf("controlled=%v: five rapid Backspaces left %q, want empty", controlled, last)
		}
		injectNoFlush(h, runeKeys("hello")...)
		if last != "hello" {
			t.Fatalf("controlled=%v: typed burst produced %q, want %q", controlled, last, "hello")
		}
		injectNoFlush(h, term.KeyEvent{Key: term.KeyLeft}, term.KeyEvent{Key: term.KeyLeft}, term.KeyEvent{Key: term.KeyRune, Rune: 'X'}, term.KeyEvent{Key: term.KeyRune, Rune: 'Y'})
		if last != "helXYlo" {
			t.Fatalf("controlled=%v: cursor moves in a burst produced %q, want %q", controlled, last, "helXYlo")
		}
		if !h.Contains("helXYlo") {
			t.Fatalf("controlled=%v: screen does not show the burst result:\n%s", controlled, h.ScreenText())
		}
		h.Close()
	}
}

func TestPinKeyBurstWithoutFlush(t *testing.T) {
	var last, completed string
	app := func(c *matrix.Ctx) matrix.Node {
		pin, setPin := matrix.UseState(c, "")
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.PinInput(neo.PinInputProps{
				Value: pin, Count: 4, FocusID: "pin", AutoFocus: true,
				OnChange:   func(s string) { last = s; setPin(s) },
				OnComplete: func(s string) { completed = s },
			}))
	}
	h, err := matrixtest.New(app, 60, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Flush()

	injectNoFlush(h, runeKeys("1234")...)
	if last != "1234" || completed != "1234" {
		t.Fatalf("pin burst = %q (complete %q), want 1234", last, completed)
	}
	injectNoFlush(h, repeatKey(term.KeyBackspace, 4)...)
	if last != "" {
		t.Fatalf("pin backspace burst left %q, want empty", last)
	}
	// Reference NeoPin: ArrowUp/ArrowDown step the active digit.
	injectNoFlush(h, term.KeyEvent{Key: term.KeyUp}, term.KeyEvent{Key: term.KeyUp}, term.KeyEvent{Key: term.KeyDown})
	if last != "1" {
		t.Fatalf("pin arrow stepping = %q, want 1", last)
	}
}

func TestNotificationPileCollapsesAndExpandsOnHover(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.NotificationProvider(neo.NotificationProviderProps{StackTestID: "pile"},
				matrix.FC0(func(c *matrix.Ctx) matrix.Node {
					n := neo.UseNotifications(c)
					return neo.Button(neo.ButtonProps{Label: "Push", TestID: "push", OnClick: func() {
						n.Success("First", "FirstBody")
						n.Info("Second", "SecondBody")
						n.Warning("Third", "ThirdBody")
					}})
				})))
	}
	h, err := matrixtest.New(app, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.ClickTestID("push")
	h.AdvanceClock(650 * time.Millisecond)
	front := h.FindByText("ThirdBody")
	if front == nil || h.Contains("FirstBody") || h.Contains("SecondBody") {
		t.Fatalf("collapsed pile must show only the newest toast:\n%s", h.ScreenText())
	}
	if front.Rect.Y+front.Rect.H < 18 {
		t.Fatalf("default placement must be bottom-end, front at %+v:\n%s", front.Rect, h.ScreenText())
	}
	h.Hover(front.Rect.X+1, front.Rect.Y)
	if !h.Contains("FirstBody") || !h.Contains("SecondBody") || !h.Contains("ThirdBody") {
		t.Fatalf("hovered pile must expand:\n%s", h.ScreenText())
	}
}

// toastHarness mounts a NotificationProvider at the reference default placement (bottom-end)
// with a memory terminal whose output can be inspected for idle frames.
func toastHarness(t *testing.T, dur time.Duration) (*matrixtest.Harness, *term.MemoryTerminal, *neo.NotificationHandle) {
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
	h, err := matrixtest.NewWithOptions(app, 80, 24, matrix.WithTerminal(mem))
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
func advance(h *matrixtest.Harness, d time.Duration) {
	for d > 0 {
		step := min(d, 50*time.Millisecond)
		h.AdvanceClock(step)
		d -= step
	}
}

func TestToastExitMotionDismissOnceAndUnmount(t *testing.T) {
	h, mem, n := toastHarness(t, 10*time.Second)
	var dismissed atomic.Int32
	id := n.Push(neo.NotificationItem{Type: neo.NotificationSuccess, Title: "Bye", Content: "ByeBody", OnDismiss: func(string) { dismissed.Add(1) }})
	advance(h, 1000*time.Millisecond)
	rest := h.FindByText("ByeBody")
	if rest == nil {
		t.Fatalf("toast not shown:\n%s", h.ScreenText())
	}
	// Settled toast: no frames at all.
	mem.ResetOutput()
	advance(h, 500*time.Millisecond)
	if got := len(mem.Output()); got != 0 {
		t.Fatalf("a settled toast must not produce frames, got %d bytes", got)
	}

	restY := h.FindByText("ByeBody").Rect.Y // layout nodes are updated in place: keep the value
	n.Dismiss(id)
	n.Dismiss(id) // a leaving toast cannot be dismissed twice
	advance(h, 450*time.Millisecond)
	mid := h.FindByText("ByeBody")
	if mid == nil || mid.Rect.Y < restY+2 {
		t.Fatalf("mid-exit the toast must be moving out past its resting row %d, got %v:\n%s", restY, mid.Rect, h.ScreenText())
	}
	if dismissed.Load() != 1 {
		t.Fatalf("OnDismiss fired %d times, want once", dismissed.Load())
	}
	advance(h, 250*time.Millisecond)
	if h.Contains("ByeBody") || h.FindByTestID("stack") != nil {
		t.Fatalf("after the 600ms exit the toast and the stack portal must be gone:\n%s", h.ScreenText())
	}
	if dismissed.Load() != 1 {
		t.Fatalf("OnDismiss fired %d times after the exit, want once", dismissed.Load())
	}
	mem.ResetOutput()
	advance(h, time.Second)
	if got := len(mem.Output()); got != 0 {
		t.Fatalf("no toast on screen must mean no frames, got %d bytes", got)
	}

	// Expiry takes the same exit, and the timer does not restart while leaving.
	n.Push(neo.NotificationItem{Title: "Exp", Content: "ExpBody", Duration: 700 * time.Millisecond, OnDismiss: func(string) { dismissed.Add(1) }})
	advance(h, 1000*time.Millisecond)
	if !h.Contains("ExpBody") || dismissed.Load() != 2 {
		t.Fatalf("expired toast must still be leaving with OnDismiss fired once (%d):\n%s", dismissed.Load(), h.ScreenText())
	}
	advance(h, 400*time.Millisecond)
	if h.Contains("ExpBody") || dismissed.Load() != 2 {
		t.Fatalf("expired toast must be gone after its exit (dismissed %d):\n%s", dismissed.Load(), h.ScreenText())
	}
}

func TestToastPileClosesUpAfterFrontLeaves(t *testing.T) {
	h, _, n := toastHarness(t, 10*time.Second)
	a := n.Push(neo.NotificationItem{Title: "A", Content: "ABody"})
	b := n.Push(neo.NotificationItem{Title: "B", Content: "BBody"})
	c := n.Push(neo.NotificationItem{Title: "C", Content: "CBody"})
	advance(h, 650*time.Millisecond)
	if h.FindByTestID(a+"-behind") == nil || h.FindByTestID(b+"-behind") == nil || !h.Contains("CBody") {
		t.Fatalf("expected a three-toast pile with C in front:\n%s", h.ScreenText())
	}
	n.Dismiss(c)
	advance(h, 300*time.Millisecond)
	if !h.Contains("CBody") {
		t.Fatalf("mid-exit the leaving front must still show:\n%s", h.ScreenText())
	}
	advance(h, 400*time.Millisecond)
	if h.Contains("CBody") || !h.Contains("BBody") || h.FindByTestID(a+"-behind") == nil || h.FindByTestID(b+"-behind") != nil {
		t.Fatalf("after the exit the pile must close up with B in front and A behind:\n%s", h.ScreenText())
	}
	// A toast leaving from behind the front fades in place (reference y 0): it keeps its slot
	// for the exit, then the pile closes up.
	n.Dismiss(a)
	advance(h, 300*time.Millisecond)
	if h.FindByTestID(a+"-behind") == nil || !h.Contains("BBody") {
		t.Fatalf("a toast leaving from behind must hold its slot mid-exit:\n%s", h.ScreenText())
	}
	advance(h, 400*time.Millisecond)
	if h.FindByTestID(a+"-behind") != nil || !h.Contains("BBody") {
		t.Fatalf("after its exit the pile must close up to B alone:\n%s", h.ScreenText())
	}
}

func TestToastPauseOnHoverResumesWithRemainingTime(t *testing.T) {
	h, _, n := toastHarness(t, time.Second)
	n.Push(neo.NotificationItem{Title: "Hold", Content: "HoldBody"})
	advance(h, 650*time.Millisecond) // 350ms left
	front := h.FindByText("HoldBody")
	if front == nil {
		t.Fatalf("toast not shown:\n%s", h.ScreenText())
	}
	h.Hover(front.Rect.X+1, front.Rect.Y)
	advance(h, 3*time.Second)
	if !h.Contains("HoldBody") {
		t.Fatalf("hovering the stack must hold the toast past its duration:\n%s", h.ScreenText())
	}
	h.Hover(0, 0)
	// Timers resume 900ms after the pointer leaves (reference debounce) with the 350ms left.
	advance(h, 1200*time.Millisecond)
	if !h.Contains("HoldBody") {
		t.Fatalf("toast expired before its remaining time ran out:\n%s", h.ScreenText())
	}
	advance(h, 750*time.Millisecond)
	if h.Contains("HoldBody") {
		t.Fatalf("toast must expire with its remaining time after the pointer leaves:\n%s", h.ScreenText())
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

// Dismissing the hovered front toast must not strand the stack in its hover pause: the pointer
// leaving afterwards still resumes the timers.
func TestToastHoverPauseSurvivesDismissingHoveredToast(t *testing.T) {
	h, _, n := toastHarness(t, 2*time.Second)
	n.Push(neo.NotificationItem{Title: "A", Content: "ABody"})
	b := n.Push(neo.NotificationItem{Title: "B", Content: "BBody", Sticky: true})
	advance(h, 700*time.Millisecond)
	front := h.FindByText("BBody")
	if front == nil {
		t.Fatalf("missing front toast:\n%s", h.ScreenText())
	}
	h.Hover(front.Rect.X+1, front.Rect.Y)
	if !h.ClickTestID(b + "-close") {
		t.Fatalf("missing close button of the hovered toast:\n%s", h.ScreenText())
	}
	h.Hover(0, 0)
	advance(h, 900*time.Millisecond+1300*time.Millisecond+700*time.Millisecond)
	if h.Contains("ABody") || h.FindByTestID("stack") != nil {
		t.Fatalf("A must expire once the pointer has left after dismissing B:\n%s", h.ScreenText())
	}
}
