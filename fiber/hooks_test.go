package fiber

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/vdom"
)

// mockServices is a minimal RuntimeServices implementation for deterministic unit tests in package fiber.
type mockServices struct {
	mu       sync.Mutex
	clk      Clock
	size     term.Rect
	caps     term.Capabilities
	sizeSubs []func(term.Rect)
	clip     string
	hasClip  bool
	theme    *style.Theme
	title    string
	quit     atomic.Bool
	devTools atomic.Bool
}

func newMockServices(clk Clock, w, h int) *mockServices {
	return &mockServices{
		clk:   clk,
		size:  term.Rect{W: w, H: h},
		caps:  term.Capabilities{ColorProfile: style.ProfileTrueColor, SyncOutput: true, OSC52: true},
		theme: &style.TokyoNight,
	}
}

func (m *mockServices) setSize(w, h int) {
	m.mu.Lock()
	m.size = term.Rect{W: w, H: h}
	subs := append([]func(term.Rect){}, m.sizeSubs...)
	m.mu.Unlock()
	for _, fn := range subs {
		fn(term.Rect{W: w, H: h})
	}
}

func (m *mockServices) WindowSize() term.Rect {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.size
}

func (m *mockServices) SubscribeWindowSize(fn func(term.Rect)) Cleanup {
	m.mu.Lock()
	idx := len(m.sizeSubs)
	m.sizeSubs = append(m.sizeSubs, fn)
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		if idx < len(m.sizeSubs) {
			m.sizeSubs[idx] = func(term.Rect) {}
		}
		m.mu.Unlock()
	}
}

func (m *mockServices) RegisterFocus(string, bool) (bool, func(), Cleanup) {
	return false, func() {}, func() {}
}
func (m *mockServices) ActiveFocusID() string                                          { return "" }
func (m *mockServices) SetFocus(string)                                                {}
func (m *mockServices) MoveFocus(FocusDirection) bool                                  { return false }
func (m *mockServices) SubscribeKey(string, bool, func(*layout.SyntheticKeyEvent)) Cleanup { return func() {} }
func (m *mockServices) RegisterAnimation(func(time.Duration) bool) Cleanup             { return func() {} }
func (m *mockServices) SpawnWorker(ctx context.Context, fn func(context.Context))      { go fn(ctx) }
func (m *mockServices) Clock() Clock                                                   { return m.clk }
func (m *mockServices) Capabilities() term.Capabilities {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.caps
}
func (m *mockServices) CopyClipboard(text string) {
	m.mu.Lock()
	m.clip = text
	m.hasClip = true
	m.mu.Unlock()
}
func (m *mockServices) ReadClipboard() (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.clip, m.hasClip
}
func (m *mockServices) SetTheme(th *style.Theme) {
	m.mu.Lock()
	m.theme = th
	m.mu.Unlock()
}
func (m *mockServices) Theme() *style.Theme {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.theme
}
func (m *mockServices) SetTitle(title string) {
	m.mu.Lock()
	m.title = title
	m.mu.Unlock()
}
func (m *mockServices) ToggleDevTools() { m.devTools.Store(!m.devTools.Load()) }
func (m *mockServices) Quit()           { m.quit.Store(true) }

func TestFakeClockOrderingCancellationAndSelfCancel(t *testing.T) {
	fc := NewFakeClock(time.Time{})
	var log []string

	fc.AfterFunc(100*time.Millisecond, func() { log = append(log, "t100-first") })
	fc.AfterFunc(100*time.Millisecond, func() { log = append(log, "t100-second") })
	stopCanceled := fc.AfterFunc(50*time.Millisecond, func() { log = append(log, "should-not-run") })
	fc.AfterFunc(25*time.Millisecond, func() {
		log = append(log, "t25")
		// Schedule a chained timer from inside callback.
		fc.AfterFunc(25*time.Millisecond, func() { log = append(log, "t50-chained") })
	})
	stopCanceled()

	var stopEvery Cleanup
	ticks := 0
	stopEvery = fc.Every(40*time.Millisecond, func() {
		ticks++
		log = append(log, fmt.Sprintf("tick-%d", ticks))
		if ticks == 2 {
			stopEvery()
		}
	})

	fc.Advance(200 * time.Millisecond)

	want := []string{"t25", "tick-1", "t50-chained", "tick-2", "t100-first", "t100-second"}
	if len(log) != len(want) {
		t.Fatalf("unexpected firing log: got %v, want %v", log, want)
	}
	for i := range want {
		if log[i] != want[i] {
			t.Fatalf("order mismatch at %d: got %v, want %v", i, log, want)
		}
	}
	if fc.PendingCount() != 0 {
		t.Fatalf("expected 0 pending timers, got %d", fc.PendingCount())
	}
}

func TestUseIntervalDeterministicWithFakeClock(t *testing.T) {
	fc := NewFakeClock(time.Time{})
	rec := NewReconciler(nil, newMockServices(fc, 80, 24))

	var setShow func(bool)
	var setDur func(time.Duration)
	var ticks atomic.Int32

	tickerComp := func(c *Ctx, d time.Duration) vdom.Node {
		n, setN := UseStateFunc(c, 0)
		UseInterval(c, d, func() {
			ticks.Add(1)
			setN(func(prev int) int { return prev + 1 })
		})
		return vdom.Text(fmt.Sprintf("ticks=%d", n), vdom.HostProps{})
	}

	app := func(c *Ctx) vdom.Node {
		show, setS := UseState(c, true)
		dur, setD := UseState(c, 100*time.Millisecond)
		setShow = setS
		setDur = setD
		if !show {
			return vdom.Text("unmounted", vdom.HostProps{})
		}
		return FC(tickerComp, dur)
	}

	rec.Render(FC0(app))
	flushAll(rec)

	fc.Advance(350 * time.Millisecond)
	flushAll(rec)
	if ticks.Load() != 3 || rec.Container().Children[0].Text != "ticks=3" {
		t.Fatalf("expected 3 ticks after 350ms, got ticks=%d text=%q", ticks.Load(), rec.Container().Children[0].Text)
	}

	// Pause by setting duration <= 0.
	setDur(0)
	flushAll(rec)
	fc.Advance(500 * time.Millisecond)
	flushAll(rec)
	if ticks.Load() != 3 {
		t.Fatalf("expected paused interval (d=0) to stay at 3 ticks, got %d", ticks.Load())
	}

	// Resume at 50ms then unmount.
	setDur(50 * time.Millisecond)
	flushAll(rec)
	fc.Advance(100 * time.Millisecond)
	flushAll(rec)
	if ticks.Load() != 5 {
		t.Fatalf("expected 5 ticks after 100ms at 50ms interval, got %d", ticks.Load())
	}

	setShow(false)
	flushAll(rec)
	fc.Advance(500 * time.Millisecond)
	if ticks.Load() != 5 || fc.PendingCount() != 0 {
		t.Fatalf("expected unmount to stop interval cleanly: ticks=%d pending=%d", ticks.Load(), fc.PendingCount())
	}
}

func TestUseDebounceResetRevertAndUnmount(t *testing.T) {
	fc := NewFakeClock(time.Time{})
	rec := NewReconciler(nil, newMockServices(fc, 80, 24))

	var setInput func(string)
	var setShow func(bool)

	debouncer := func(c *Ctx, input string) vdom.Node {
		deb := UseDebounce(c, input, 200*time.Millisecond)
		return vdom.Text("deb="+deb, vdom.HostProps{})
	}

	app := func(c *Ctx) vdom.Node {
		in, setIn := UseState(c, "init")
		show, setS := UseState(c, true)
		setInput = setIn
		setShow = setS
		if !show {
			return vdom.Text("gone", vdom.HostProps{})
		}
		return FC(debouncer, in)
	}

	rec.Render(FC0(app))
	flushAll(rec)
	if got := rec.Container().Children[0].Text; got != "deb=init" {
		t.Fatalf("expected deb=init, got %q", got)
	}
	if fc.PendingCount() != 0 {
		t.Fatalf("expected 0 timers on initial steady mount, got %d", fc.PendingCount())
	}

	// Burst edits separated by 100ms (<200ms) must reset the debounce deadline each time.
	setInput("a")
	flushAll(rec)
	fc.Advance(100 * time.Millisecond)
	flushAll(rec)
	if got := rec.Container().Children[0].Text; got != "deb=init" {
		t.Fatalf("expected still deb=init at 100ms, got %q", got)
	}

	setInput("ab")
	flushAll(rec)
	fc.Advance(150 * time.Millisecond)
	flushAll(rec)
	if got := rec.Container().Children[0].Text; got != "deb=init" {
		t.Fatalf("expected still deb=init at 150ms after reset, got %q", got)
	}

	// Finish the remaining 50ms -> emits "ab"!
	fc.Advance(50 * time.Millisecond)
	flushAll(rec)
	if got := rec.Container().Children[0].Text; got != "deb=ab" {
		t.Fatalf("expected deb=ab at 200ms after final change, got %q", got)
	}

	// Change then revert before delay -> should cancel cleanly with 0 timers left.
	setInput("abc")
	flushAll(rec)
	setInput("ab")
	flushAll(rec)
	fc.Advance(300 * time.Millisecond)
	flushAll(rec)
	if got := rec.Container().Children[0].Text; got != "deb=ab" {
		t.Fatalf("expected deb=ab after revert, got %q", got)
	}

	// Change then unmount before delay -> timer canceled cleanly.
	setInput("pending")
	flushAll(rec)
	setShow(false)
	flushAll(rec)
	fc.Advance(500 * time.Millisecond)
	if fc.PendingCount() != 0 {
		t.Fatalf("expected 0 pending timers after unmount, got %d", fc.PendingCount())
	}
}

func TestUseThrottleLeadingTrailingAndUnmount(t *testing.T) {
	fc := NewFakeClock(time.Time{})
	rec := NewReconciler(nil, newMockServices(fc, 80, 24))

	var setVal func(int)
	var setShow func(bool)
	var emitted []int

	throttler := func(c *Ctx, v int) vdom.Node {
		th := UseThrottle(c, v, 100*time.Millisecond)
		if len(emitted) == 0 || emitted[len(emitted)-1] != th {
			emitted = append(emitted, th)
		}
		return vdom.Text(fmt.Sprintf("th=%d", th), vdom.HostProps{})
	}

	app := func(c *Ctx) vdom.Node {
		v, setV := UseState(c, 0)
		show, setS := UseState(c, true)
		setVal = setV
		setShow = setS
		if !show {
			return vdom.Text("gone", vdom.HostProps{})
		}
		return FC(throttler, v)
	}

	rec.Render(FC0(app))
	flushAll(rec)

	// Within the initial 100ms window, rapid updates coalesce into a single trailing emission at t=100ms.
	fc.Advance(20 * time.Millisecond)
	setVal(1)
	flushAll(rec)
	fc.Advance(30 * time.Millisecond)
	setVal(2)
	flushAll(rec)
	fc.Advance(30 * time.Millisecond) // t=80ms: still 0
	setVal(3)
	flushAll(rec)
	if got := rec.Container().Children[0].Text; got != "th=0" {
		t.Fatalf("expected th=0 before window expires at 80ms, got %q", got)
	}

	// t=100ms: trailing edge fires with latest value 3!
	fc.Advance(20 * time.Millisecond)
	flushAll(rec)
	if got := rec.Container().Children[0].Text; got != "th=3" {
		t.Fatalf("expected trailing emit th=3 at 100ms, got %q", got)
	}

	// After a quiet gap (>=100ms), next update fires IMMEDIATELY (leading edge)!
	fc.Advance(150 * time.Millisecond)
	setVal(10)
	flushAll(rec)
	if got := rec.Container().Children[0].Text; got != "th=10" {
		t.Fatalf("expected immediate leading emit th=10 after quiet gap, got %q", got)
	}

	// Pending trailing update canceled cleanly on unmount.
	fc.Advance(10 * time.Millisecond)
	setVal(11)
	flushAll(rec)
	setShow(false)
	flushAll(rec)
	fc.Advance(200 * time.Millisecond)
	if fc.PendingCount() != 0 {
		t.Fatalf("expected 0 pending timers after unmount, got %d", fc.PendingCount())
	}
}

type externalStore[T any] struct {
	mu        sync.Mutex
	val       T
	listeners map[int]func()
	nextID    int
}

func newExternalStore[T any](initial T) *externalStore[T] {
	return &externalStore[T]{val: initial, listeners: map[int]func(){}}
}

func (s *externalStore[T]) Get() T {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.val
}

func (s *externalStore[T]) Set(next T) {
	s.mu.Lock()
	s.val = next
	ls := make([]func(), 0, len(s.listeners))
	for _, fn := range s.listeners {
		ls = append(ls, fn)
	}
	s.mu.Unlock()
	for _, fn := range ls {
		fn()
	}
}

func (s *externalStore[T]) Subscribe(fn func()) Cleanup {
	s.mu.Lock()
	s.nextID++
	id := s.nextID
	s.listeners[id] = fn
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.listeners, id)
		s.mu.Unlock()
	}
}

func (s *externalStore[T]) ListenerCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.listeners)
}

func TestUseSyncExternalStoreConcurrentAndNoWastedRenders(t *testing.T) {
	storeA := newExternalStore(1)
	storeB := newExternalStore(100)
	rec := NewReconciler(nil, nil)

	var renders atomic.Int32
	var setUseB func(bool)
	var setShow func(bool)

	viewer := func(c *Ctx, s *externalStore[int]) vdom.Node {
		renders.Add(1)
		v := UseSyncExternalStore(c, s.Subscribe, s.Get, s)
		return vdom.Text(fmt.Sprintf("store=%d", v), vdom.HostProps{})
	}

	app := func(c *Ctx) vdom.Node {
		useB, setB := UseState(c, false)
		show, setS := UseState(c, true)
		setUseB = setB
		setShow = setS
		if !show {
			return vdom.Text("unmounted", vdom.HostProps{})
		}
		target := storeA
		if useB {
			target = storeB
		}
		return FC(viewer, target)
	}

	rec.Render(FC0(app))
	flushAll(rec)
	if got := rec.Container().Children[0].Text; got != "store=1" {
		t.Fatalf("expected store=1, got %q", got)
	}
	if storeA.ListenerCount() != 1 {
		t.Fatalf("expected 1 listener on storeA, got %d", storeA.ListenerCount())
	}

	// Setting identical value must NOT trigger a re-render.
	beforeRenders := renders.Load()
	storeA.Set(1)
	flushAll(rec)
	if renders.Load() != beforeRenders {
		t.Fatalf("expected unchanged snapshot to skip re-render, renders %d -> %d", beforeRenders, renders.Load())
	}

	// Concurrent updates from multiple goroutines must be 100% race-free and converge to latest value.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(base int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				storeA.Set(base*100 + i)
			}
		}(g)
	}
	wg.Wait()
	storeA.Set(999)
	flushAll(rec)
	if got := rec.Container().Children[0].Text; got != "store=999" {
		t.Fatalf("expected store=999 after concurrent updates, got %q", got)
	}

	// Swap store via deps -> unsubscribes from storeA and subscribes to storeB!
	setUseB(true)
	flushAll(rec)
	if storeA.ListenerCount() != 0 || storeB.ListenerCount() != 1 {
		t.Fatalf("expected store swap listener counts (0, 1), got (%d, %d)", storeA.ListenerCount(), storeB.ListenerCount())
	}
	if got := rec.Container().Children[0].Text; got != "store=100" {
		t.Fatalf("expected store=100 after swap, got %q", got)
	}

	storeB.Set(250)
	flushAll(rec)
	if got := rec.Container().Children[0].Text; got != "store=250" {
		t.Fatalf("expected store=250, got %q", got)
	}

	// Unmount cleans up subscription cleanly.
	setShow(false)
	flushAll(rec)
	if storeB.ListenerCount() != 0 {
		t.Fatalf("expected 0 listeners after unmount, got %d", storeB.ListenerCount())
	}
}

func TestUseMediaQueryOnlyRerendersOnBreakpointFlip(t *testing.T) {
	ms := newMockServices(NewFakeClock(time.Time{}), 120, 40)
	rec := NewReconciler(nil, ms)
	var renders atomic.Int32

	responsive := func(c *Ctx, _ struct{}) vdom.Node {
		renders.Add(1)
		compact := UseMediaQuery(c, MediaQuery{MaxWidth: 100})
		if compact {
			return vdom.Text("mode=compact", vdom.HostProps{})
		}
		return vdom.Text("mode=wide", vdom.HostProps{})
	}

	app := func(c *Ctx) vdom.Node {
		return Memo(responsive, struct{}{}, nil)
	}

	rec.Render(FC0(app))
	flushAll(rec)
	if got := rec.Container().Children[0].Text; got != "mode=wide" {
		t.Fatalf("expected mode=wide at 120 cols, got %q", got)
	}
	if renders.Load() != 1 {
		t.Fatalf("expected 1 initial render, got %d", renders.Load())
	}

	// Resizing within the same breakpoint (>100) must cause ZERO re-renders!
	ms.setSize(115, 40)
	ms.setSize(108, 35)
	ms.setSize(101, 30)
	flushAll(rec)
	if renders.Load() != 1 {
		t.Fatalf("expected 0 extra renders while staying above breakpoint, got %d", renders.Load())
	}

	// Crossing into <=100 flips match -> exactly 1 re-render!
	ms.setSize(100, 30)
	flushAll(rec)
	if got := rec.Container().Children[0].Text; got != "mode=compact" {
		t.Fatalf("expected mode=compact at 100 cols, got %q", got)
	}
	if renders.Load() != 2 {
		t.Fatalf("expected exactly 2 total renders after crossing breakpoint, got %d", renders.Load())
	}

	// Further resizing inside compact range (<=100) causes ZERO extra renders!
	ms.setSize(90, 24)
	ms.setSize(80, 24)
	flushAll(rec)
	if renders.Load() != 2 {
		t.Fatalf("expected 0 extra renders inside compact range, got %d", renders.Load())
	}
}

func TestUseClipboardAndUseApp(t *testing.T) {
	ms := newMockServices(NewFakeClock(time.Time{}), 100, 30)
	rec := NewReconciler(nil, ms)

	var clipHandle ClipboardHandle
	var appHandle AppHandle

	app := func(c *Ctx) vdom.Node {
		clipHandle = UseClipboard(c)
		appHandle = UseApp(c)
		return vdom.Text("clip="+clipHandle.Text, vdom.HostProps{})
	}

	rec.Render(FC0(app))
	flushAll(rec)

	clipHandle.Copy("hello-matrix")
	flushAll(rec)
	if got := rec.Container().Children[0].Text; got != "clip=hello-matrix" {
		t.Fatalf("expected clip=hello-matrix, got %q", got)
	}
	if got, ok := clipHandle.Read(); !ok || got != "hello-matrix" {
		t.Fatalf("expected Read() = (hello-matrix, true), got (%q, %v)", got, ok)
	}

	appHandle.SetTitle("Custom Title")
	appHandle.SetTheme(&style.Nord)
	appHandle.ToggleDevTools()
	appHandle.Quit()

	if ms.title != "Custom Title" || appHandle.Theme().Name != "Nord" || !ms.devTools.Load() || !ms.quit.Load() {
		t.Fatalf("UseApp actions did not propagate to RuntimeServices")
	}
}
