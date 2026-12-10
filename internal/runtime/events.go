package runtime

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/nickheyer/matrix/term"
)

// eventQueue carries input events from the reader goroutine to the render loop.
//
// It delivers every event in order and never drops one while the render loop is alive: a key
// press or a paste that arrives during a slow frame is still there when the frame is done.
// Two things keep it from growing without bound, whoever is on the other end of the terminal
// (a person, a script, a remote peer of the SSH or web transport):
//
//   - coalescing: consecutive pointer moves, consecutive drags with the same button and
//     modifiers, and consecutive resizes each collapse into the latest one as they are pushed;
//   - back-pressure: once the queued input weighs more than the limit, offer makes the reader
//     wait until the render loop has taken something. The reader then stops reading the
//     terminal, and the sender is slowed down by the transport itself (the tty buffer, the SSH
//     window, the WebSocket).
type eventQueue struct {
	mu     sync.Mutex
	items  []term.Event
	head   int // items[:head] have been taken
	weight int // approximate bytes held by items[head:]
	limit  int
	taken  uint64 // number of pop/drain calls that removed something
	count  atomic.Int32
	// ready holds one token whenever events may be waiting.
	ready chan struct{}
	// space holds one token whenever events were taken since a producer last waited.
	space chan struct{}
}

const (
	// defaultEventQueueLimit is the weight (roughly: bytes) of queued input above which the
	// reader waits for the render loop.
	defaultEventQueueLimit = 4 << 20
	// eventBaseWeight is what an event costs in the queue besides its payload.
	eventBaseWeight = 48
	// eventQueueCompactMin is the consumed prefix below which pop does not bother to compact.
	eventQueueCompactMin = 1024
	// eventQueueKeepCap is the largest buffer the queue keeps once a burst is over.
	eventQueueKeepCap = 4096
)

func newEventQueue() *eventQueue {
	return &eventQueue{
		limit: defaultEventQueueLimit,
		ready: make(chan struct{}, 1),
		space: make(chan struct{}, 1),
	}
}

func eventWeight(ev term.Event) int {
	if pe, ok := ev.(term.PasteEvent); ok {
		return eventBaseWeight + len(pe.Text)
	}
	return eventBaseWeight
}

// push appends ev (or folds it into the previous event) regardless of the limit. Safe to call
// from any goroutine.
func (q *eventQueue) push(ev term.Event) {
	q.mu.Lock()
	q.appendLocked(ev)
	q.mu.Unlock()
	q.signal()
}

// offer appends ev like push, but first waits while the queue is over its limit. It gives up
// and reports false - the event is not queued - when stop is closed, or when the render loop
// has not taken a single event for as long as patience: a consumer that is not merely slow but
// stuck. With patience <= 0 it does not wait at all.
func (q *eventQueue) offer(ev term.Event, stop <-chan struct{}, patience time.Duration) bool {
	q.mu.Lock()
	var timer *time.Timer
	for q.weight >= q.limit && q.head < len(q.items) && !q.coalescesLocked(ev) {
		if patience <= 0 {
			q.mu.Unlock()
			return false
		}
		taken := q.taken
		q.mu.Unlock()
		if timer == nil {
			timer = time.NewTimer(patience)
			defer timer.Stop()
		}
		select {
		case <-q.space:
			q.mu.Lock()
			if q.taken != taken {
				// The consumer is alive: patience counts from its latest take, not from when
				// this offer began to wait. (A token left over from a take before the wait
				// proves nothing and leaves the timer running.)
				timer.Reset(patience)
			}
			continue
		case <-stop:
			return false
		case <-timer.C:
		}
		q.mu.Lock()
		if q.taken == taken {
			q.mu.Unlock()
			return false
		}
		timer.Reset(patience)
	}
	q.appendLocked(ev)
	q.mu.Unlock()
	q.signal()
	return true
}

func (q *eventQueue) coalescesLocked(ev term.Event) bool {
	n := len(q.items)
	return n > q.head && coalesces(q.items[n-1], ev)
}

func (q *eventQueue) appendLocked(ev term.Event) {
	if n := len(q.items); q.coalescesLocked(ev) {
		if rs, ok := ev.(term.ResizeEvent); ok {
			// A resume that is superseded by a later resize is still a resume.
			if prev, ok := q.items[n-1].(term.ResizeEvent); ok && prev.Resumed {
				rs.Resumed = true
				ev = rs
			}
		}
		q.weight += eventWeight(ev) - eventWeight(q.items[n-1])
		q.items[n-1] = ev
		return
	}
	q.items = append(q.items, ev)
	q.weight += eventWeight(ev)
	q.count.Add(1)
}

// signal makes sure the render loop looks at the queue (again).
func (q *eventQueue) signal() {
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

// pop takes the oldest queued event.
func (q *eventQueue) pop() (term.Event, bool) {
	q.mu.Lock()
	if q.head == len(q.items) {
		q.mu.Unlock()
		return nil, false
	}
	ev := q.items[q.head]
	q.items[q.head] = nil
	q.head++
	q.weight -= eventWeight(ev)
	q.count.Add(-1)
	if q.head == len(q.items) {
		q.items = q.items[:0]
		q.head = 0
		q.weight = 0
		if cap(q.items) > eventQueueKeepCap {
			q.items = nil // a burst is over: do not keep its buffer
		}
	} else if q.head >= eventQueueCompactMin && q.head*2 >= len(q.items) {
		q.compactLocked()
	}
	q.taken++
	q.mu.Unlock()
	select {
	case q.space <- struct{}{}:
	default:
	}
	return ev, true
}

// compactLocked moves the queued events to the front of the buffer, giving up the slots of
// the events already taken. A queue that is never found empty - input keeps arriving a little
// faster than, or exactly as fast as, it is consumed - would otherwise drag every event it ever
// carried along: append only ever grows the buffer. It runs when at least half the buffer is
// consumed prefix, so each event is moved at most once per pop on average.
func (q *eventQueue) compactLocked() {
	live := len(q.items) - q.head
	if cap(q.items) > eventQueueKeepCap && live <= cap(q.items)/4 {
		// What is left of a burst fits a much smaller buffer.
		fresh := make([]term.Event, live, max(2*live, eventQueueCompactMin))
		copy(fresh, q.items[q.head:])
		q.items = fresh
	} else {
		copy(q.items, q.items[q.head:])
		clear(q.items[live:])
		q.items = q.items[:live]
	}
	q.head = 0
}

// drain takes every queued event, in arrival order.
func (q *eventQueue) drain() []term.Event {
	q.mu.Lock()
	var batch []term.Event
	if q.head < len(q.items) {
		batch = append(batch, q.items[q.head:]...)
		clear(q.items)
		q.items = q.items[:0]
		q.head = 0
		q.weight = 0
		q.count.Store(0)
		q.taken++
	}
	q.mu.Unlock()
	if len(batch) > 0 {
		select {
		case q.space <- struct{}{}:
		default:
		}
	}
	return batch
}

// pending reports how many events are waiting.
func (q *eventQueue) pending() int {
	return int(q.count.Load())
}

// coalesces reports whether next supersedes prev, so that only next needs to be delivered.
func coalesces(prev, next term.Event) bool {
	switch n := next.(type) {
	case term.MouseEvent:
		p, ok := prev.(term.MouseEvent)
		if !ok {
			return false
		}
		if n.Action == term.MouseMove && p.Action == term.MouseMove {
			return true
		}
		return n.Action == term.MouseDrag && p.Action == term.MouseDrag &&
			n.Button == p.Button && n.Mod == p.Mod
	case term.ResizeEvent:
		_, ok := prev.(term.ResizeEvent)
		return ok
	}
	return false
}

// isMotion reports whether ev is continuous pointer motion, which is rendered at the frame
// rate, as opposed to discrete input, which is rendered immediately.
func isMotion(ev term.Event) bool {
	mm, ok := ev.(term.MouseEvent)
	return ok && (mm.Action == term.MouseMove || mm.Action == term.MouseDrag)
}
