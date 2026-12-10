package runtime

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/internal/vdom"
)

// floodTerm is a terminal whose peer has an endless supply of input: every Read returns more of
// it at once. It counts what the engine actually took.
type floodTerm struct {
	*term.MemoryTerminal
	mu       sync.Mutex
	script   []byte // served first, once
	filler   byte   // then this byte, forever (0: nothing more, Read blocks until Close)
	read     atomic.Int64
	writes   atomic.Int64 // frames written to the terminal
	closed   atomic.Bool
	restored atomic.Bool
	stop     chan struct{}
	stopOnce sync.Once
}

func newFloodTerm(script string, filler byte) *floodTerm {
	return &floodTerm{MemoryTerminal: term.NewMemoryTerminal(80, 24), script: []byte(script), filler: filler, stop: make(chan struct{})}
}

func (f *floodTerm) Read(p []byte) (int, error) {
	select {
	case <-f.stop:
		return 0, fmt.Errorf("closed")
	default:
	}
	f.mu.Lock()
	if len(f.script) > 0 {
		n := copy(p, f.script)
		f.script = f.script[n:]
		f.mu.Unlock()
		f.read.Add(int64(n))
		return n, nil
	}
	filler := f.filler
	f.mu.Unlock()
	if filler == 0 {
		<-f.stop
		return 0, fmt.Errorf("closed")
	}
	for i := range p {
		p[i] = filler
	}
	f.read.Add(int64(len(p)))
	return len(p), nil
}

func (f *floodTerm) Write(p []byte) (int, error) {
	f.writes.Add(1)
	return f.MemoryTerminal.Write(p)
}

func (f *floodTerm) endFlood() {
	f.mu.Lock()
	f.filler = 0
	f.mu.Unlock()
}

func (f *floodTerm) Close() error {
	f.closed.Store(true)
	f.stopOnce.Do(func() { close(f.stop) })
	return f.MemoryTerminal.Close()
}

func (f *floodTerm) Restore() error {
	f.restored.Store(true)
	return f.MemoryTerminal.Restore()
}

func runFloodEngine(t *testing.T, ft *floodTerm, root func(c *fiber.Ctx) vdom.Node) (*Engine, chan error) {
	t.Helper()
	opts := DefaultOptions()
	opts.Terminal = ft
	opts.DisableProbe = true
	opts.EnableDevTools = false
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	eng.events.limit = 64 << 10 // keep the test small; the mechanism is the same
	done := make(chan error, 1)
	go func() { done <- eng.Run() }()
	return eng, done
}

// While one frame is slow, input keeps arriving - and whoever is at the other end of the
// terminal may send it much faster than a person types (a paste without bracketed paste, a file
// piped into stdin, a remote SSH or WebSocket peer). The engine must stop taking input once a
// bounded amount is queued, so that the sender is held back by the transport, and must deliver
// everything it did take, in order, when the frame is over.
func TestInputFloodIsHeldBackNotBufferedWithoutBound(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var handled atomic.Int64
	var order atomic.Bool // set when a key arrives out of order
	root := func(c *fiber.Ctx) vdom.Node {
		fiber.UseKey(c, func(ev *layout.SyntheticKeyEvent) {
			switch ev.Rune {
			case 'b':
				close(entered)
				<-release // one slow frame
			case 'a':
				handled.Add(1)
			default:
				order.Store(true)
			}
		})
		return vdom.Text("flood", vdom.HostProps{})
	}
	ft := newFloodTerm("b", 'a')
	eng, done := runFloodEngine(t, ft, root)
	defer func() {
		eng.Quit()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("engine did not shut down")
		}
	}()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the slow key handler never ran")
	}
	// The peer has unlimited input ready. Give the engine ample time to take all it wants.
	time.Sleep(300 * time.Millisecond)
	taken := ft.read.Load()
	time.Sleep(200 * time.Millisecond)
	if again := ft.read.Load(); again != taken {
		t.Fatalf("the engine is still reading input during a blocked frame (%d -> %d bytes): nothing holds the sender back", taken, again)
	}
	// Bounded: the queue limit (64 KiB of 48-byte events) plus what is in flight between the
	// reader and the queue - far below what an unbounded queue takes in half a second.
	if taken > 1<<20 {
		t.Fatalf("the engine took %d bytes of input during one blocked frame", taken)
	}

	ft.endFlood()
	close(release)
	testWaitFor(t, "all input that was taken to be delivered", 10*time.Second, func() bool {
		return handled.Load() == ft.read.Load()-1
	})
	if order.Load() {
		t.Fatal("unexpected key delivered")
	}
}

// A render loop that is stuck for good (user code that never returns) must not take the
// emergency exit away: once the queue has been full and untouched for the stall patience, the
// reader goes on reading - dropping what does not fit - so that a double Ctrl+C further down
// the stream is still seen and the terminal is given back.
func TestEmergencyExitWorksBehindAFloodedQueue(t *testing.T) {
	entered := make(chan struct{})
	never := make(chan struct{})
	defer close(never)
	root := func(c *fiber.Ctx) vdom.Node {
		fiber.UseKey(c, func(ev *layout.SyntheticKeyEvent) {
			if ev.Rune == 'b' {
				close(entered)
				<-never // the UI goroutine is gone for good
			}
		})
		return vdom.Text("stuck", vdom.HostProps{})
	}
	// Far more input than the queue takes, then the user's double Ctrl+C.
	script := "b" + strings.Repeat("a", 512<<10) + "\x03\x03"
	ft := newFloodTerm(script, 0)
	opts := DefaultOptions()
	opts.Terminal = ft
	opts.DisableProbe = true
	opts.EnableDevTools = false
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	eng.events.limit = 64 << 10
	eng.inputStallPatience = 100 * time.Millisecond
	eng.emergencyGrace = 100 * time.Millisecond
	go func() { _ = eng.Run() }()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the key handler never ran")
	}
	testWaitFor(t, "the terminal to be closed and restored by the emergency exit", 5*time.Second, func() bool {
		return ft.closed.Load() && ft.restored.Load()
	})
}

// A long burst of input is handled in slices of one frame: the screen keeps being painted
// while it is worked off instead of freezing until the last event has been handled.
func TestInputBurstIsPaintedInSlices(t *testing.T) {
	var handled atomic.Int64
	root := func(c *fiber.Ctx) vdom.Node {
		n, setN := fiber.UseStateFunc(c, 0)
		fiber.UseKey(c, func(ev *layout.SyntheticKeyEvent) {
			if ev.Rune == 'k' {
				time.Sleep(200 * time.Microsecond) // every key costs something
				handled.Add(1)
				setN(func(v int) int { return v + 1 })
			}
		})
		return vdom.Text(fmt.Sprintf("n=%d.", n), vdom.HostProps{})
	}
	const keys = 1500
	ft := newFloodTerm(strings.Repeat("k", keys), 0)
	opts := DefaultOptions()
	opts.Terminal = ft
	opts.DisableProbe = true
	opts.EnableDevTools = false
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- eng.Run() }()
	testWaitFor(t, "the first key to be handled", 10*time.Second, func() bool { return handled.Load() > 0 })
	before := ft.writes.Load()
	testWaitFor(t, "all keys to be handled", 20*time.Second, func() bool { return handled.Load() == keys })
	during := ft.writes.Load() - before
	eng.Quit()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("engine did not shut down")
	}
	if during < 5 {
		t.Fatalf("a burst that took about %dms to handle painted %d frames while it was worked off: the screen froze until it was over",
			keys*200/1000, during)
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

// gateTerm records the engine's use of term.OutputGate.
type gateTerm struct {
	*term.MemoryTerminal
	gated   atomic.Int32
	resumed atomic.Int32
}

func (g *gateTerm) GateOutputOnSuspend() { g.gated.Add(1) }
func (g *gateTerm) ResumeOutput()        { g.resumed.Add(1) }

// A terminal that holds output back across a suspend is told when the engine is ready for the
// screen again: after it has processed the resume, not before, and not for ordinary resizes.
func TestEngineAcknowledgesResumeToGatedTerminal(t *testing.T) {
	gt := &gateTerm{MemoryTerminal: term.NewMemoryTerminal(80, 24)}
	opts := DefaultOptions()
	opts.Terminal = gt
	opts.DisableProbe = true
	opts.EnableDevTools = false
	eng, err := NewEngine(func(c *fiber.Ctx) vdom.Node { return vdom.Text("gate", vdom.HostProps{}) }, opts)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- eng.Run() }()
	testWaitFor(t, "the engine to ask for the gate", 5*time.Second, func() bool { return gt.gated.Load() == 1 })

	eng.events.push(term.ResizeEvent{Width: 90, Height: 24})
	time.Sleep(50 * time.Millisecond)
	if gt.resumed.Load() != 0 {
		t.Fatal("an ordinary resize was acknowledged as a resume")
	}
	eng.events.push(term.ResizeEvent{Width: 90, Height: 24, Resumed: true})
	testWaitFor(t, "the resume to be acknowledged", 5*time.Second, func() bool { return gt.resumed.Load() == 1 })

	eng.Quit()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("engine did not shut down")
	}
}
