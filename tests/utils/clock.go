// Package utils provides what Matrix applications need to be tested without a physical TTY: a
// deterministic virtual [Clock], an in-memory [Terminal], a React-Testing-Library-style [Harness]
// that drives a mounted root synchronously, a [Stage] for drawing straight onto the screen, a
// [Live] runner for the real event loop, and the terminal emulators [VT] and [KittySim] that
// interpret what the application writes.
package utils

import (
	"container/heap"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nickheyer/matrix"
)

// DefaultEpoch is the starting timestamp used by [NewClock] when given a zero [time.Time].
var DefaultEpoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

type scheduledTimer struct {
	deadline time.Time
	interval time.Duration
	seq      uint64
	fn       func()
	canceled atomic.Bool
	heapIdx  int
}

type timerHeap []*scheduledTimer

func (h timerHeap) Len() int { return len(h) }

func (h timerHeap) Less(i, j int) bool {
	if !h[i].deadline.Equal(h[j].deadline) {
		return h[i].deadline.Before(h[j].deadline)
	}
	return h[i].seq < h[j].seq
}

func (h timerHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].heapIdx = i
	h[j].heapIdx = j
}

func (h *timerHeap) Push(x any) {
	t := x.(*scheduledTimer)
	t.heapIdx = len(*h)
	*h = append(*h, t)
}

func (h *timerHeap) Pop() any {
	old := *h
	n := len(old)
	t := old[n-1]
	old[n-1] = nil
	t.heapIdx = -1
	*h = old[:n-1]
	return t
}

// Clock is a thread-safe deterministic virtual [matrix.Clock] backed by a min-heap of
// scheduled timers and repeating tickers. Time advances only when [Clock.Advance] is called.
type Clock struct {
	mu     sync.Mutex
	now    time.Time
	seq    uint64
	timers timerHeap
}

// NewClock constructs a deterministic [Clock] starting at start (or [DefaultEpoch] if start.IsZero()).
func NewClock(start time.Time) *Clock {
	if start.IsZero() {
		start = DefaultEpoch
	}
	return &Clock{now: start}
}

// Now returns the virtual clock's current timestamp.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// AfterFunc schedules fn to run once virtual time reaches Now().Add(d) and returns a cancellation [matrix.Cleanup].
func (c *Clock) AfterFunc(d time.Duration, fn func()) matrix.Cleanup {
	if fn == nil {
		return func() {}
	}
	if d < 0 {
		d = 0
	}
	c.mu.Lock()
	c.seq++
	t := &scheduledTimer{
		deadline: c.now.Add(d),
		seq:      c.seq,
		fn:       fn,
	}
	heap.Push(&c.timers, t)
	c.mu.Unlock()
	return func() { c.cancel(t) }
}

// Every schedules fn to run repeatedly at intervals of d and returns a cancellation [matrix.Cleanup].
func (c *Clock) Every(d time.Duration, fn func()) matrix.Cleanup {
	if fn == nil || d <= 0 {
		return func() {}
	}
	c.mu.Lock()
	c.seq++
	t := &scheduledTimer{
		deadline: c.now.Add(d),
		interval: d,
		seq:      c.seq,
		fn:       fn,
	}
	heap.Push(&c.timers, t)
	c.mu.Unlock()
	return func() { c.cancel(t) }
}

func (c *Clock) cancel(t *scheduledTimer) {
	t.canceled.Store(true)
	c.mu.Lock()
	if i := t.heapIdx; i >= 0 && i < len(c.timers) && c.timers[i] == t {
		heap.Remove(&c.timers, i)
	}
	t.fn = nil
	c.mu.Unlock()
}

// NextDeadline reports the earliest pending timer deadline, or (time.Time{}, false) when none are queued.
func (c *Clock) NextDeadline() (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneCanceledLocked()
	if len(c.timers) == 0 {
		return time.Time{}, false
	}
	return c.timers[0].deadline, true
}

// PendingCount returns the number of active one-shot timers and repeating intervals currently scheduled.
func (c *Clock) PendingCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, t := range c.timers {
		if !t.canceled.Load() {
			n++
		}
	}
	return n
}

// Advance moves virtual time forward by d, firing every timer and repeating interval whose deadline
// is <= Now().Add(d) in exact chronological order (including timers scheduled by callbacks during Advance).
func (c *Clock) Advance(d time.Duration) {
	if d < 0 {
		return
	}
	c.mu.Lock()
	target := c.now.Add(d)
	c.mu.Unlock()

	const maxFires = 100_000
	for range maxFires {
		c.mu.Lock()
		c.pruneCanceledLocked()
		if len(c.timers) == 0 || c.timers[0].deadline.After(target) {
			c.now = target
			c.mu.Unlock()
			return
		}
		entry := heap.Pop(&c.timers).(*scheduledTimer)
		c.now = entry.deadline
		fn := entry.fn
		if entry.interval > 0 && !entry.canceled.Load() {
			c.seq++
			entry.deadline = entry.deadline.Add(entry.interval)
			entry.seq = c.seq
			heap.Push(&c.timers, entry)
		}
		c.mu.Unlock()

		if fn != nil && !entry.canceled.Load() {
			fn()
		}
	}
	c.mu.Lock()
	c.now = target
	c.mu.Unlock()
}

func (c *Clock) pruneCanceledLocked() {
	for len(c.timers) > 0 && c.timers[0].canceled.Load() {
		heap.Pop(&c.timers)
	}
}
