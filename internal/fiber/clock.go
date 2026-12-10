package fiber

import (
	"container/heap"
	"sync"
	"sync/atomic"
	"time"
)

// Clock abstracts wall-clock time and scheduled timers so time-dependent Hooks
// (UseInterval, UseDebounce, UseThrottle) and keymap chord timeouts run on real
// OS timers in production and deterministically in headless tests.
type Clock interface {
	// Now returns the current clock time.
	Now() time.Time
	// AfterFunc schedules fn to run once after d and returns an idempotent stop Cleanup.
	// If d <= 0, fn runs immediately (or on the next Advance(0) for a FakeClock).
	AfterFunc(d time.Duration, fn func()) Cleanup
	// Every schedules fn to run repeatedly every d (must be > 0) until the returned Cleanup is called.
	Every(d time.Duration, fn func()) Cleanup
}

type realClock struct{}

// RealClock returns a Clock backed by Go's standard time package.
func RealClock() Clock { return realClock{} }

// Now returns the current OS wall-clock time.
func (realClock) Now() time.Time { return time.Now() }

// AfterFunc schedules fn to run once after duration d via [time.AfterFunc].
func (realClock) AfterFunc(d time.Duration, fn func()) Cleanup {
	if fn == nil {
		return func() {}
	}
	if d < 0 {
		d = 0
	}
	var stopped atomic.Bool
	t := time.AfterFunc(d, func() {
		if stopped.Load() {
			return
		}
		fn()
	})
	return func() {
		stopped.Store(true)
		t.Stop()
	}
}

// Every schedules fn to execute repeatedly every duration d until stopped.
func (realClock) Every(d time.Duration, fn func()) Cleanup {
	if fn == nil || d <= 0 {
		return func() {}
	}
	done := make(chan struct{})
	var once sync.Once
	go func() {
		ticker := time.NewTicker(d)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				fn()
			}
		}
	}()
	return func() {
		once.Do(func() { close(done) })
	}
}

// DefaultFakeEpoch is the deterministic starting timestamp used by NewFakeClock(time.Time{}).
var DefaultFakeEpoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

type fakeTimer struct {
	deadline time.Time
	interval time.Duration // 0 for one-shot AfterFunc; >0 for repeating Every
	seq      uint64
	fn       func()
	canceled atomic.Bool
	heapIdx  int // position in the heap, -1 while not scheduled
}

type fakeTimerHeap []*fakeTimer

// Len returns the number of scheduled timers in the heap.
func (h fakeTimerHeap) Len() int { return len(h) }

// Less orders timers chronologically by deadline, breaking ties by sequence number.
func (h fakeTimerHeap) Less(i, j int) bool {
	if !h[i].deadline.Equal(h[j].deadline) {
		return h[i].deadline.Before(h[j].deadline)
	}
	return h[i].seq < h[j].seq
}

// Swap exchanges two timer entries and updates their heap indices.
func (h fakeTimerHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].heapIdx = i
	h[j].heapIdx = j
}

// Push appends a timer entry to the heap.
func (h *fakeTimerHeap) Push(x any) {
	t := x.(*fakeTimer)
	t.heapIdx = len(*h)
	*h = append(*h, t)
}

// Pop removes and returns the earliest timer entry from the heap.
func (h *fakeTimerHeap) Pop() any {
	old := *h
	n := len(old)
	t := old[n-1]
	old[n-1] = nil
	t.heapIdx = -1
	*h = old[:n-1]
	return t
}

// FakeClock is a thread-safe, deterministic Clock for unit and integration tests.
// Timers fire strictly in chronological order (FIFO on equal deadlines) only when
// Advance is called, eliminating real sleeps and test flakiness.
type FakeClock struct {
	mu     sync.Mutex
	now    time.Time
	seq    uint64
	timers fakeTimerHeap
}

// NewFakeClock creates a deterministic FakeClock initialized at start
// (or DefaultFakeEpoch if start is zero).
func NewFakeClock(start time.Time) *FakeClock {
	if start.IsZero() {
		start = DefaultFakeEpoch
	}
	return &FakeClock{now: start}
}

// Now returns the current simulated time.
func (c *FakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// AfterFunc schedules fn to fire once at Now()+max(0, d).
func (c *FakeClock) AfterFunc(d time.Duration, fn func()) Cleanup {
	if fn == nil {
		return func() {}
	}
	if d < 0 {
		d = 0
	}
	c.mu.Lock()
	c.seq++
	t := &fakeTimer{
		deadline: c.now.Add(d),
		seq:      c.seq,
		fn:       fn,
	}
	heap.Push(&c.timers, t)
	c.mu.Unlock()

	return func() { c.cancel(t) }
}

// cancel stops t and takes it out of the heap right away: a timer that is canceled long
// before its deadline (every keystroke re-arming a debounce, say) must not sit there, pinning
// its callback, until Advance finally gets past it.
func (c *FakeClock) cancel(t *fakeTimer) {
	t.canceled.Store(true)
	c.mu.Lock()
	if i := t.heapIdx; i >= 0 && i < len(c.timers) && c.timers[i] == t {
		heap.Remove(&c.timers, i)
	}
	t.fn = nil
	c.mu.Unlock()
}

// Every schedules fn to fire periodically every d until the returned Cleanup is called.
func (c *FakeClock) Every(d time.Duration, fn func()) Cleanup {
	if fn == nil || d <= 0 {
		return func() {}
	}
	c.mu.Lock()
	c.seq++
	t := &fakeTimer{
		deadline: c.now.Add(d),
		interval: d,
		seq:      c.seq,
		fn:       fn,
	}
	heap.Push(&c.timers, t)
	c.mu.Unlock()

	return func() { c.cancel(t) }
}

// NextDeadline returns the earliest scheduled uncanceled timer deadline, if any.
func (c *FakeClock) NextDeadline() (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneCanceledLocked()
	if len(c.timers) == 0 {
		return time.Time{}, false
	}
	return c.timers[0].deadline, true
}

// PendingCount returns the number of currently active (uncanceled) timers.
func (c *FakeClock) PendingCount() int {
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

// Advance moves the simulated clock forward by d (must be >= 0), firing all due
// timers in exact chronological order. Safe for timer callbacks to inspect Now(),
// schedule new timers, or cancel existing timers without deadlocking.
func (c *FakeClock) Advance(d time.Duration) {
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
		entry := heap.Pop(&c.timers).(*fakeTimer)
		c.now = entry.deadline
		fn := entry.fn
		if entry.interval > 0 && !entry.canceled.Load() {
			// A repeating timer is rescheduled as the same entry, so the Cleanup handed out
			// by Every always finds it in the heap.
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

func (c *FakeClock) pruneCanceledLocked() {
	for len(c.timers) > 0 && c.timers[0].canceled.Load() {
		heap.Pop(&c.timers)
	}
}
