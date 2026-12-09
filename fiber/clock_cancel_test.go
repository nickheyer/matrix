package fiber

import (
	"testing"
	"time"
)

// Canceling a FakeClock timer removes it from the clock at once, wherever it sits in the heap.
func TestFakeClockCancelRemovesTimerImmediately(t *testing.T) {
	c := NewFakeClock(time.Time{})
	keep := 0
	c.AfterFunc(time.Second, func() { keep++ }) // earliest: canceled timers are never at the top
	var stops []Cleanup
	for i := 0; i < 1000; i++ {
		stops = append(stops, c.AfterFunc(time.Hour+time.Duration(i)*time.Second, func() { t.Error("canceled AfterFunc fired") }))
		stops = append(stops, c.Every(time.Hour+time.Duration(i)*time.Second, func() { t.Error("canceled Every fired") }))
	}
	for _, stop := range stops {
		stop()
		stop() // idempotent
	}
	c.mu.Lock()
	n := len(c.timers)
	c.mu.Unlock()
	if n != 1 {
		t.Fatalf("%d timers still held after canceling 2000 of 2001, want 1", n)
	}
	c.Advance(3 * time.Hour)
	if keep != 1 || c.PendingCount() != 0 {
		t.Fatalf("surviving timer fired %d times, %d pending", keep, c.PendingCount())
	}
}

// A repeating timer can be canceled after it has been rescheduled, including from inside its
// own callback, and timers keep firing in order around cancellations.
func TestFakeClockCancelRepeatingTimerAfterReschedule(t *testing.T) {
	c := NewFakeClock(time.Time{})
	var log []string
	var stopA Cleanup
	fires := 0
	stopA = c.Every(10*time.Millisecond, func() {
		fires++
		log = append(log, "a")
		if fires == 3 {
			stopA()
		}
	})
	stopB := c.Every(15*time.Millisecond, func() { log = append(log, "b") })
	c.Advance(100 * time.Millisecond)
	if fires != 3 {
		t.Fatalf("self-canceling ticker fired %d times, want 3", fires)
	}
	stopB()
	c.mu.Lock()
	n := len(c.timers)
	c.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d timers left after canceling both tickers", n)
	}
	before := len(log)
	c.Advance(time.Second)
	if len(log) != before {
		t.Fatalf("canceled tickers kept firing: %v", log[before:])
	}
	// 10a 15b 20a 30b 30a(stop) 45b ...: at 30ms b goes first, it was rescheduled earlier.
	want := "ababab"
	if got := joinFirst(log, len(want)); got != want {
		t.Fatalf("fire order %q, want prefix %q", got, want)
	}
}

func joinFirst(log []string, n int) string {
	out := ""
	for i := 0; i < len(log) && i < n; i++ {
		out += log[i]
	}
	return out
}
