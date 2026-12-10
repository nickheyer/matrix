package runtime

import (
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix/term"
)

// A queue that never quite runs empty (the producer always has the next event in before the
// consumer takes the last one) must still give the consumed part of its buffer back.
func TestEventQueueReclaimsConsumedPrefixWhileNeverEmpty(t *testing.T) {
	q := newEventQueue()
	key := func(i int) term.Event { return term.KeyEvent{Rune: rune('a' + i%26)} }
	const backlog = 8
	for i := 0; i < backlog; i++ {
		q.push(key(i))
	}
	maxCap := 0
	for i := backlog; i < 500_000; i++ {
		q.push(key(i))
		ev, ok := q.pop()
		if !ok {
			t.Fatalf("pop %d: queue empty", i)
		}
		if want := key(i - backlog); ev != want {
			t.Fatalf("pop %d: got %v, want %v (order lost)", i, ev, want)
		}
		q.mu.Lock()
		if c := cap(q.items); c > maxCap {
			maxCap = c
		}
		head, n := q.head, len(q.items)
		q.mu.Unlock()
		if n-head != backlog {
			t.Fatalf("after %d: %d events queued, want %d", i, n-head, backlog)
		}
	}
	if maxCap > 8192 {
		t.Fatalf("buffer grew to %d slots for a backlog that never exceeded %d events", maxCap, backlog+1)
	}
	if got := q.pending(); got != backlog {
		t.Fatalf("pending() = %d, want %d", got, backlog)
	}
	rest := q.drain()
	if len(rest) != backlog || rest[0] != key(500_000-backlog) {
		t.Fatalf("drain returned %d events starting with %v", len(rest), rest[0])
	}
}

// offer gives up only when the consumer has taken nothing for as long as patience. A consumer
// that is slow but alive - it takes something every now and then, each time well within
// patience of the last - must not be given up on because the first wait started long ago.
func TestEventQueueOfferPatienceRestartsWhenConsumerMakesProgress(t *testing.T) {
	q := newEventQueue()
	q.limit = 4 * eventBaseWeight
	for i := 0; i < 6; i++ { // two events over the limit
		q.push(term.KeyEvent{Rune: 'x'})
	}
	const patience = time.Second
	go func() {
		time.Sleep(700 * time.Millisecond)
		q.pop() // progress, but the queue is still at its limit
		q.pop()
		time.Sleep(700 * time.Millisecond) // 1.4s after the offer began, 0.7s after the last take
		q.pop()
	}()
	start := time.Now()
	if !q.offer(term.KeyEvent{Rune: 'y'}, nil, patience) {
		t.Fatalf("offer gave up after %v on a consumer that took an event less than %v earlier",
			time.Since(start).Round(time.Millisecond), patience)
	}

	// A consumer that really is stuck is still given up on, after patience.
	start = time.Now()
	for q.offer(term.KeyEvent{Rune: 'z'}, nil, 50*time.Millisecond) {
	}
	if waited := time.Since(start); waited < 50*time.Millisecond || waited > 5*time.Second {
		t.Fatalf("offer to a stuck consumer returned after %v", waited)
	}
}

func TestEventQueueOfferSemantics(t *testing.T) {
	q := newEventQueue()
	q.limit = 10 * eventBaseWeight
	stop := make(chan struct{})
	key := term.KeyEvent{Key: term.KeyRune, Rune: 'x'}
	for i := 0; i < 10; i++ {
		if !q.offer(key, stop, time.Second) {
			t.Fatalf("offer %d refused below the limit", i)
		}
	}
	// Full: a non-waiting offer is refused, pointer motion still folds into the last event.
	if q.offer(key, stop, 0) {
		t.Fatal("offer accepted above the limit without waiting")
	}
	q.push(term.MouseEvent{X: 1, Y: 1, Action: term.MouseMove})
	if !q.offer(term.MouseEvent{X: 2, Y: 1, Action: term.MouseMove}, stop, 0) {
		t.Fatal("a coalescing event must never be refused")
	}
	// A consumer that takes nothing for the whole patience: refused.
	start := time.Now()
	if q.offer(key, stop, 30*time.Millisecond) {
		t.Fatal("offer accepted although nothing was taken")
	}
	if time.Since(start) < 25*time.Millisecond {
		t.Fatal("offer gave up before its patience was over")
	}
	// A consumer that is slow but alive: the offer waits for it and succeeds.
	go func() {
		for i := 0; i < 4; i++ {
			time.Sleep(20 * time.Millisecond)
			q.pop()
		}
	}()
	if !q.offer(key, stop, 60*time.Millisecond) {
		t.Fatal("offer refused although the consumer kept taking events")
	}
	// Closing stop releases a waiting producer.
	go func() {
		time.Sleep(20 * time.Millisecond)
		close(stop)
	}()
	for q.offer(key, stop, time.Minute) {
	}
	// A paste weighs what it holds.
	q2 := newEventQueue()
	q2.limit = 1 << 10
	q2.push(term.PasteEvent{Text: strings.Repeat("p", 4<<10)})
	if q2.offer(key, make(chan struct{}), 0) {
		t.Fatal("a queued 4 KiB paste did not count against a 1 KiB limit")
	}
	if ev, ok := q2.pop(); !ok || len(ev.(term.PasteEvent).Text) != 4<<10 {
		t.Fatal("paste lost")
	}
	if !q2.offer(key, make(chan struct{}), 0) || q2.pending() != 1 {
		t.Fatal("queue not usable after it was emptied")
	}
}
