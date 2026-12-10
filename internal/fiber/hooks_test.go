package fiber

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/anim"
	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/internal/vdom"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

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

type fullMockServices struct {
	*mockServices
	focusMu     sync.Mutex
	focusOrder  []string
	activeFocus string
	movedDirs   []FocusDirection
	keySubs     []struct {
		scope  string
		global bool
		fn     func(*layout.SyntheticKeyEvent)
	}
	animFns []func(time.Duration) bool
}

func newFullMockServices(clk Clock, w, h int) *fullMockServices {
	return &fullMockServices{
		mockServices: newMockServices(clk, w, h),
	}
}

func (f *fullMockServices) RegisterFocus(id string, autoFocus bool) (bool, func(), Cleanup) {
	f.focusMu.Lock()
	found := false
	for _, existing := range f.focusOrder {
		if existing == id {
			found = true
			break
		}
	}
	if !found {
		f.focusOrder = append(f.focusOrder, id)
	}
	if autoFocus && f.activeFocus == "" {
		f.activeFocus = id
	}
	focused := f.activeFocus == id
	f.focusMu.Unlock()

	return focused, func() { f.SetFocus(id) }, func() {
		f.focusMu.Lock()
		out := f.focusOrder[:0]
		for _, existing := range f.focusOrder {
			if existing != id {
				out = append(out, existing)
			}
		}
		f.focusOrder = out
		if f.activeFocus == id {
			f.activeFocus = ""
		}
		f.focusMu.Unlock()
	}
}

func (f *fullMockServices) ActiveFocusID() string {
	f.focusMu.Lock()
	defer f.focusMu.Unlock()
	return f.activeFocus
}

func (f *fullMockServices) SetFocus(id string) {
	f.focusMu.Lock()
	f.activeFocus = id
	f.focusMu.Unlock()
}

func (f *fullMockServices) MoveFocus(dir FocusDirection) bool {
	f.focusMu.Lock()
	f.movedDirs = append(f.movedDirs, dir)
	f.focusMu.Unlock()
	return true
}

func (f *fullMockServices) FocusOrder() []string {
	f.focusMu.Lock()
	defer f.focusMu.Unlock()
	cp := make([]string, len(f.focusOrder))
	copy(cp, f.focusOrder)
	return cp
}

func (f *fullMockServices) SubscribeKey(scopeID string, global bool, fn func(*layout.SyntheticKeyEvent)) Cleanup {
	f.focusMu.Lock()
	idx := len(f.keySubs)
	f.keySubs = append(f.keySubs, struct {
		scope  string
		global bool
		fn     func(*layout.SyntheticKeyEvent)
	}{scope: scopeID, global: global, fn: fn})
	f.focusMu.Unlock()
	return func() {
		f.focusMu.Lock()
		if idx < len(f.keySubs) {
			f.keySubs[idx].fn = nil
		}
		f.focusMu.Unlock()
	}
}

func (f *fullMockServices) emitKey(scopeID string, k term.KeyEvent) {
	f.focusMu.Lock()
	subs := append([]struct {
		scope  string
		global bool
		fn     func(*layout.SyntheticKeyEvent)
	}(nil), f.keySubs...)
	f.focusMu.Unlock()
	ev := &layout.SyntheticKeyEvent{KeyEvent: k}
	for _, s := range subs {
		if s.fn != nil && (s.global || s.scope == scopeID) {
			s.fn(ev)
		}
	}
}

func (f *fullMockServices) RegisterAnimation(fn func(time.Duration) bool) Cleanup {
	f.focusMu.Lock()
	f.animFns = append(f.animFns, fn)
	idx := len(f.animFns) - 1
	f.focusMu.Unlock()
	return func() {
		f.focusMu.Lock()
		if idx < len(f.animFns) {
			f.animFns[idx] = nil
		}
		f.focusMu.Unlock()
	}
}

func (f *fullMockServices) stepAnimations(dt time.Duration) {
	f.focusMu.Lock()
	fns := append([]func(time.Duration) bool(nil), f.animFns...)
	f.focusMu.Unlock()
	for i, fn := range fns {
		if fn != nil && !fn(dt) {
			f.focusMu.Lock()
			f.animFns[i] = nil
			f.focusMu.Unlock()
		}
	}
}

func waitCondition(t *testing.T, r *Reconciler, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		flushAll(r)
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func TestUseStreamAndUseAsyncLifecycle(t *testing.T) {
	clk := NewFakeClock(time.Time{})
	svc := newFullMockServices(clk, 80, 24)
	r := NewReconciler(nil, svc)

	ch1 := make(chan string, 16)
	ch2 := make(chan string, 16)
	var curStream string
	var curStreamOK bool
	var curAsync AsyncState[int]
	var setDep func(int)
	var setCh func(chan string)

	app := func(c *Ctx) vdom.Node {
		dep, sd := UseState(c, 1)
		ch, sc := UseState(c, ch1)
		setDep = sd
		setCh = sc

		val, ok := UseStream(c, ch, dep)
		curStream = val
		curStreamOK = ok

		curAsync = UseAsync(c, func(ctx context.Context) (int, error) {
			if dep == 2 {
				return 0, errors.New("async-fail")
			}
			return dep * 100, nil
		}, dep)
		return vdom.Text(fmt.Sprintf("%s:%d:%v", val, curAsync.Data, curAsync.Err), vdom.HostProps{})
	}

	r.Render(FC0(app))
	waitCondition(t, r, func() bool { return !curAsync.Loading && curAsync.Data == 100 })

	// Burst on ch1 coalesces to last item ("d")
	ch1 <- "a"
	ch1 <- "b"
	ch1 <- "c"
	ch1 <- "d"
	waitCondition(t, r, func() bool { return curStreamOK && curStream == "d" })

	// Close ch1 and swap to ch2 + change dep -> error path in UseAsync
	close(ch1)
	setCh(ch2)
	setDep(2)
	waitCondition(t, r, func() bool { return !curAsync.Loading && curAsync.Err != nil && curAsync.Err.Error() == "async-fail" })

	// Nil channel path + Reload
	setCh(nil)
	setDep(3)
	waitCondition(t, r, func() bool { return !curAsync.Loading && curAsync.Data == 300 })
	curAsync.Reload()
	waitCondition(t, r, func() bool { return !curAsync.Loading && curAsync.Data == 300 })

	// Also verify UseAsync/UseStream fallback when Services == nil
	rNoSvc := NewReconciler(nil, nil)
	chNoSvc := make(chan int, 4)
	var gotVal int
	var gotAsync AsyncState[string]
	noSvcApp := func(c *Ctx) vdom.Node {
		v, _ := UseStream(c, chNoSvc)
		gotVal = v
		gotAsync = UseAsync(c, func(context.Context) (string, error) { return "ok", nil })
		return vdom.Text("nosvc", vdom.HostProps{})
	}
	rNoSvc.Render(FC0(noSvcApp))
	chNoSvc <- 77
	chNoSvc <- 88
	close(chNoSvc)
	waitCondition(t, rNoSvc, func() bool { return gotVal == 88 && !gotAsync.Loading && gotAsync.Data == "ok" })
	rNoSvc.Unmount()
	r.Unmount()
}

func TestUseFocusActivityHiddenAndVisible(t *testing.T) {
	clk := NewFakeClock(time.Time{})
	svc := newFullMockServices(clk, 80, 24)
	r := NewReconciler(nil, svc)

	var hiddenHandle, visibleHandle FocusHandle
	focusChild := func(c *Ctx, id string) vdom.Node {
		h := UseFocus(c, FocusOpts{ID: id, AutoFocus: id == "vis-btn"})
		if id == "hid-btn" {
			hiddenHandle = h
		} else {
			visibleHandle = h
		}
		return vdom.Text(id, vdom.HostProps{FocusID: h.ID, Focusable: true})
	}

	var setShowHidden func(bool)
	app := func(c *Ctx) vdom.Node {
		showHidden, ss := UseState(c, false)
		setShowHidden = ss
		modeH := vdom.ActivityHidden
		if showHidden {
			modeH = vdom.ActivityVisible
		}
		return vdom.Box(vdom.HostProps{},
			vdom.Activity(vdom.ActivityVisible, FC(focusChild, "vis-btn")).WithKey("v"),
			vdom.Activity(modeH, FC(focusChild, "hid-btn")).WithKey("h"),
		)
	}

	r.Render(FC0(app))
	flushAll(r)
	// Also flush any pending OffscreenLane work for the initially-hidden Activity!
	for r.HasPendingWork() {
		flushAll(r)
	}

	order := svc.FocusOrder()
	if len(order) != 1 || order[0] != "vis-btn" {
		t.Fatalf("hidden Activity MUST NOT register in FocusManager.order; got order=%v", order)
	}
	if !visibleHandle.Focused {
		t.Fatal("expected vis-btn to be AutoFocused")
	}
	if hiddenHandle.ID != "hid-btn" || hiddenHandle.Focused {
		t.Fatalf("unexpected hidden FocusHandle: %+v", hiddenHandle)
	}

	// Programmatic Focus & Move from handles
	hiddenHandle.Focus()
	if svc.ActiveFocusID() != "hid-btn" {
		t.Fatalf("expected activeFocus=hid-btn, got %q", svc.ActiveFocusID())
	}
	if !visibleHandle.Move(FocusDown) {
		t.Fatal("expected MoveFocus to return true")
	}

	// Reveal hidden Activity -> hid-btn layout effect mounts & registers in FocusOrder!
	setShowHidden(true)
	flushAll(r)
	order2 := svc.FocusOrder()
	if len(order2) != 2 {
		t.Fatalf("expected both focusables registered when revealed, got %v", order2)
	}

	// Hide again -> hid-btn cleanup unregisters from FocusOrder!
	setShowHidden(false)
	flushAll(r)
	order3 := svc.FocusOrder()
	if len(order3) != 1 || order3[0] != "vis-btn" {
		t.Fatalf("expected hid-btn unregistered on Activity hide, got %v", order3)
	}

	// Auto-generated ID when FocusOpts.ID == "" and Services == nil fallback
	rNil := NewReconciler(nil, nil)
	var autoH FocusHandle
	nilComp := func(c *Ctx) vdom.Node {
		autoH = UseFocus(c, FocusOpts{})
		return vdom.Text("x", vdom.HostProps{})
	}
	rNil.Render(FC0(nilComp))
	flushAll(rNil)
	if autoH.ID == "" || autoH.Move(FocusUp) {
		t.Fatalf("unexpected UseFocus with nil services: %+v", autoH)
	}
	autoH.Focus()
	r.Unmount()
}

func TestHooksSpringWindowSizeScopedKeyTransitionDeferredMeasureThemeReducerCallback(t *testing.T) {
	clk := NewFakeClock(time.Time{})
	svc := newFullMockServices(clk, 100, 40)
	r := NewReconciler(nil, svc)

	type reducerAct int
	const (
		actInc reducerAct = iota + 1
	)
	reducer := func(s int, a reducerAct) int {
		if a == actInc {
			return s + 5
		}
		return s
	}

	var (
		gotSize     term.Rect
		gotSpring   float64
		setTarget   func(float64)
		gotPending  bool
		startTrans  func(func())
		setUrgent   func(string)
		gotDeferred string
		gotMeasured term.Rect
		onLayoutFn  func(term.Rect)
		gotTheme    *style.Theme
		gotCount    int
		dispatch    func(reducerAct)
		gotCB       func() int
		globalKeys  int
		scopedKeys  int
		gotApp      AppHandle
	)

	themeKey := ThemeContext
	_ = themeKey

	comp := func(c *Ctx) vdom.Node {
		gotSize = UseWindowSize(c)
		target, st := UseState(c, 0.0)
		setTarget = st
		gotSpring = UseSpring(c, target, anim.SpringSnappy)

		gotPending, startTrans = UseTransition(c)
		urg, su := UseState(c, "init")
		setUrgent = su
		gotDeferred = UseDeferredValue(c, urg)

		onLayoutFn, gotMeasured = UseMeasure(c)
		gotTheme = UseTheme(c)
		gotCount, dispatch = UseReducer(c, reducer, 10)
		gotCB = UseCallback(c, func() int { return gotCount * 2 }, gotCount)

		UseKey(c, func(ev *layout.SyntheticKeyEvent) {
			globalKeys++
		})
		UseScopedKey(c, "box-1", false, func(ev *layout.SyntheticKeyEvent) {
			scopedKeys++
		})
		gotApp = UseApp(c)
		return vdom.Box(vdom.HostProps{OnLayout: onLayoutFn}, vdom.Text(gotDeferred, vdom.HostProps{}))
	}

	r.Render(vdom.Provider(ThemeContext, (*style.Theme)(nil), FC0(comp)))
	flushAll(r)

	if gotSize != (term.Rect{W: 100, H: 40}) {
		t.Fatalf("initial UseWindowSize = %+v", gotSize)
	}
	if gotTheme != &style.TokyoNight {
		t.Fatalf("expected UseTheme nil fallback to TokyoNight, got %+v", gotTheme)
	}
	if gotCB() != 20 {
		t.Fatalf("UseCallback returned %d, want 20", gotCB())
	}

	// Window size subscription update
	svc.setSize(120, 50)
	flushAll(r)
	if gotSize != (term.Rect{W: 120, H: 50}) {
		t.Fatalf("updated UseWindowSize = %+v", gotSize)
	}

	// Spring animation
	setTarget(100.0)
	flushAll(r)
	for i := 0; i < 100; i++ {
		svc.stepAnimations(16 * time.Millisecond)
		flushAll(r)
	}
	if gotSpring < 99.0 {
		t.Fatalf("expected UseSpring to approach 100, got %f", gotSpring)
	}

	// Scoped + global keys
	svc.emitKey("box-1", term.KeyEvent{Key: term.KeyEnter})
	svc.emitKey("other", term.KeyEvent{Key: term.KeyEnter})
	if globalKeys != 2 || scopedKeys != 1 {
		t.Fatalf("expected globalKeys=2 scopedKeys=1, got %d, %d", globalKeys, scopedKeys)
	}

	// Reducer & UseTransition & UseDeferredValue
	dispatch(actInc)
	startTrans(func() {
		setUrgent("deferred-next")
	})
	_ = gotPending
	flushAll(r)
	if gotCount != 15 || gotDeferred != "deferred-next" {
		t.Fatalf("expected gotCount=15 gotDeferred=deferred-next, got %d %q", gotCount, gotDeferred)
	}

	// UseMeasure deduplication + update
	onLayoutFn(term.Rect{X: 1, Y: 2, W: 30, H: 10})
	onLayoutFn(term.Rect{X: 1, Y: 2, W: 30, H: 10})
	flushAll(r)
	if gotMeasured != (term.Rect{X: 1, Y: 2, W: 30, H: 10}) {
		t.Fatalf("UseMeasure = %+v", gotMeasured)
	}

	// UseApp handles (with services != nil)
	gotApp.SetTitle("T")
	gotApp.SetTheme(&style.Nord)
	if gotApp.Theme() != &style.Nord {
		t.Fatal("UseApp SetTheme/Theme failed")
	}
	gotApp.ToggleDevTools()
	_ = gotApp.Capabilities()
	if !gotApp.MoveFocus(FocusRight) {
		t.Fatal("UseApp MoveFocus failed")
	}
	gotApp.Quit()

	// UseThrottle with interval <= 0
	rZero := NewReconciler(nil, newFullMockServices(clk, 80, 24))
	var thVal string
	var setTh func(string)
	thComp := func(c *Ctx) vdom.Node {
		v, sv := UseState(c, "x")
		setTh = sv
		thVal = UseThrottle(c, v, 0)
		return vdom.Text(thVal, vdom.HostProps{})
	}
	rZero.Render(FC0(thComp))
	flushAll(rZero)
	setTh("y")
	flushAll(rZero)
	if thVal != "y" {
		t.Fatalf("UseThrottle(interval<=0) = %q, want 'y'", thVal)
	}

	// UseApp & UseWindowSize & UseScopedKey with nil services
	var nilCtx *Ctx
	if nilCtx.Services() != nil {
		t.Fatal("expected nil Ctx.Services() to be nil")
	}
	rNil := NewReconciler(nil, nil)
	var nilApp AppHandle
	var nilWS term.Rect
	rNil.Render(FC0(func(c *Ctx) vdom.Node {
		nilWS = UseWindowSize(c)
		UseScopedKey(c, "", true, nil)
		nilApp = UseApp(c)
		return vdom.Text("ok", vdom.HostProps{})
	}))
	flushAll(rNil)
	nilApp.Quit()
	nilApp.SetTheme(&style.Nord)
	_ = nilApp.Theme()
	nilApp.SetTitle("x")
	nilApp.ToggleDevTools()
	_ = nilApp.Capabilities()
	if nilApp.MoveFocus(FocusLeft) || nilWS != (term.Rect{W: 80, H: 24}) {
		t.Fatal("unexpected nil-services AppHandle/WindowSize behavior")
	}

	r.Unmount()
}

// Values made of floats are compared by their bits first and field by field only when those
// differ. Both ways have to agree: zero and negative zero are different values, a NaN is
// identical to any NaN, and everything else is identical exactly when its bits are.
func TestValuesEqualOnFloatCarryingValues(t *testing.T) {
	type swatch struct {
		Tag     uint8 // followed by padding
		L, C, H float64
		Stops   [3]float32
	}
	nan1 := math.NaN()
	nan2 := math.Float64frombits(math.Float64bits(nan1) ^ 1)
	negZero := math.Copysign(0, -1)
	base := swatch{Tag: 1, L: 0.5, C: 0.25, H: 120, Stops: [3]float32{0, 0.5, 1}}
	for name, tc := range map[string]struct {
		a, b any
		want bool
	}{
		"a copy":                        {base, base, true},
		"another field":                 {base, swatch{Tag: 1, L: 0.5, C: 0.25, H: 121, Stops: [3]float32{0, 0.5, 1}}, false},
		"another array element":         {base, swatch{Tag: 1, L: 0.5, C: 0.25, H: 120, Stops: [3]float32{0, 0.5, 0.9}}, false},
		"zero and negative zero":        {swatch{L: 0}, swatch{L: negZero}, false},
		"negative zero twice":           {swatch{L: negZero}, swatch{L: negZero}, true},
		"the same NaN":                  {swatch{C: nan1}, swatch{C: nan1}, true},
		"two different NaNs":            {swatch{C: nan1}, swatch{C: nan2}, true},
		"a NaN and a number":            {swatch{C: nan1}, swatch{C: 1}, false},
		"bare floats":                   {float32(1.5), float32(1.5), true},
		"bare floats, different NaNs":   {float32(math.NaN()), math.Float32frombits(math.Float32bits(float32(math.NaN())) ^ 1), true},
		"bare complex numbers":          {complex(1, 2), complex(1, 2), true},
		"bare complex numbers, differ":  {complex(1, 2), complex(1, 3), false},
		"arrays of floats":              {[2]float64{1, 2}, [2]float64{1, 2}, true},
		"arrays of floats, zero's sign": {[2]float64{1, 0}, [2]float64{1, negZero}, false},
		"different types":               {swatch{}, [2]float64{}, false},
	} {
		if got := valuesEqual(tc.a, tc.b); got != tc.want {
			t.Errorf("%s: valuesEqual = %v, want %v", name, got, tc.want)
		}
		if got := valuesEqual(tc.b, tc.a); got != tc.want {
			t.Errorf("%s (swapped): valuesEqual = %v, want %v", name, got, tc.want)
		}
	}
	// One value, boxed once, is equal to itself without looking at it.
	var boxed any = base
	if !valuesEqual(boxed, boxed) {
		t.Error("a value is not equal to itself")
	}
}

func TestValuesEqualAndIdenticalStateStringFloatAndZeroSize(t *testing.T) {
	type labeledFloat struct {
		Label string
		Val   float64
	}
	type zeroFloatWrap struct {
		Empty [0]float64
	}
	nan1 := math.NaN()
	nan2 := math.Float64frombits(math.Float64bits(nan1) ^ 1)
	negZero := math.Copysign(0, -1)

	s1 := "alpha-label"
	s2 := strings.Clone(s1) // distinct backing array, identical content

	cases := map[string]struct {
		a, b any
		want bool
	}{
		"string+float identical backing": {
			labeledFloat{Label: s1, Val: 1.5},
			labeledFloat{Label: s1, Val: 1.5},
			true,
		},
		"string+float distinct backing equal content": {
			labeledFloat{Label: s1, Val: 1.5},
			labeledFloat{Label: s2, Val: 1.5},
			true,
		},
		"string+float distinct backing different NaN": {
			labeledFloat{Label: s1, Val: nan1},
			labeledFloat{Label: s2, Val: nan2},
			true,
		},
		"string+float differing content": {
			labeledFloat{Label: s1, Val: 1.5},
			labeledFloat{Label: "beta-label", Val: 1.5},
			false,
		},
		"string+float zero vs neg zero": {
			labeledFloat{Label: s1, Val: 0},
			labeledFloat{Label: s1, Val: negZero},
			false,
		},
		"zero-length float array": {
			[0]float64{},
			[0]float64{},
			true,
		},
		"struct wrapping zero-length float array": {
			zeroFloatWrap{},
			zeroFloatWrap{},
			true,
		},
		"identicalState float struct equal": {
			struct {
				Tag uint8
				X   float64
			}{Tag: 2, X: 3.25},
			struct {
				Tag uint8
				X   float64
			}{Tag: 2, X: 3.25},
			true,
		},
		"identicalState float struct NaNs": {
			struct {
				Tag uint8
				X   float64
			}{Tag: 2, X: nan1},
			struct {
				Tag uint8
				X   float64
			}{Tag: 2, X: nan2},
			true,
		},
		"identicalState float struct zero vs neg zero": {
			struct {
				Tag uint8
				X   float64
			}{Tag: 2, X: 0},
			struct {
				Tag uint8
				X   float64
			}{Tag: 2, X: negZero},
			false,
		},
	}

	for name, tc := range cases {
		if got := valuesEqual(tc.a, tc.b); got != tc.want {
			t.Errorf("%s: valuesEqual = %v, want %v", name, got, tc.want)
		}
		if got := valuesEqual(tc.b, tc.a); got != tc.want {
			t.Errorf("%s (swapped): valuesEqual = %v, want %v", name, got, tc.want)
		}
		if got := identicalState(tc.a, tc.b); got != tc.want {
			t.Errorf("%s: identicalState = %v, want %v", name, got, tc.want)
		}
		if got := identicalState(tc.b, tc.a); got != tc.want {
			t.Errorf("%s (swapped): identicalState = %v, want %v", name, got, tc.want)
		}
	}
}

// allocsPerRerender measures the allocations of one forced re-render (and commit) of comp.
func allocsPerRerender(t *testing.T, comp func(c *Ctx) vdom.Node) float64 {
	t.Helper()
	rec := NewReconciler(nil, newMockServices(NewFakeClock(time.Time{}), 80, 24))
	var bump func(func(int) int)
	app := func(c *Ctx) vdom.Node {
		_, b := UseStateFunc(c, 0)
		bump = b
		return comp(c)
	}
	rec.Render(FC0(app))
	settle(t, rec)
	inc := func(n int) int { return n + 1 }
	return testing.AllocsPerRun(200, func() {
		bump(inc)
		rec.PerformWork(0)
		rec.FlushPassiveEffects()
	})
}

type fnHolder struct{ fn func() }

// refPlusEffect is the minimum UseInterval can be made of: a ref written in place and an
// effect keyed on the interval and the clock.
//
//go:noinline
func refPlusEffect(c *Ctx, d time.Duration, fn func()) {
	ref := UseRef(c, (*fnHolder)(nil))
	if ref.Current == nil {
		ref.Current = &fnHolder{}
	}
	ref.Current.fn = fn
	clk := c.clock()
	UseEffect(c, func() Cleanup { _, _, _ = ref, d, clk; return nil }, d, clk)
}

// UseInterval must cost a re-render nothing beyond the ref and the effect it is made of.
func TestUseIntervalAllocatesNothingExtraPerRender(t *testing.T) {
	tick := func() {}
	baseline := allocsPerRerender(t, func(c *Ctx) vdom.Node {
		refPlusEffect(c, time.Second, tick)
		return nil
	})
	got := allocsPerRerender(t, func(c *Ctx) vdom.Node {
		UseInterval(c, time.Second, tick)
		return nil
	})
	if got > baseline {
		t.Fatalf("UseInterval allocates %.0f per re-render, a ref plus an effect only %.0f", got, baseline)
	}
}

// focusMock is a focus manager whose change notifications can be withheld.
type focusMock struct {
	*mockServices
	mu     sync.Mutex
	active string
	subs   map[int]func(string)
	next   int
}

func (f *focusMock) ActiveFocusID() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active
}

func (f *focusMock) SubscribeFocus(fn func(string)) Cleanup {
	f.mu.Lock()
	id := f.next
	f.next++
	f.subs[id] = fn
	f.mu.Unlock()
	return func() {
		f.mu.Lock()
		delete(f.subs, id)
		f.mu.Unlock()
	}
}

func (f *focusMock) move(id string, notify bool) {
	f.mu.Lock()
	f.active = id
	var subs []func(string)
	for _, fn := range f.subs {
		subs = append(subs, fn)
	}
	f.mu.Unlock()
	if notify {
		for _, fn := range subs {
			fn(id)
		}
	}
}

// UseFocus hands out the live focused state too. Whatever the component last rendered, a
// notification that disagrees with it must re-render it - even when an earlier change reached
// the screen through an unrelated re-render rather than through a notification.
func TestUseFocusRerendersWhenRenderedValueDriftedFromNotifications(t *testing.T) {
	fm := &focusMock{mockServices: newMockServices(NewFakeClock(time.Time{}), 80, 24), subs: map[int]func(string){}}
	rec := NewReconciler(nil, fm)

	var setTick func(int)
	app := func(c *Ctx) vdom.Node {
		_, set := UseState(c, 0)
		setTick = set
		h := UseFocus(c, FocusOpts{ID: "field"})
		if h.Focused {
			return vdom.Text("focused", vdom.HostProps{})
		}
		return vdom.Text("blurred", vdom.HostProps{})
	}
	text := func() string { return rec.Container().Children[0].Text }

	rec.Render(FC0(app))
	flushAll(rec)
	if text() != "blurred" {
		t.Fatalf("mount: got %q", text())
	}

	fm.move("field", false) // focus arrives unannounced...
	setTick(1)              // ...and is picked up by an unrelated re-render
	flushAll(rec)
	if text() != "focused" {
		t.Fatalf("after re-render with focus: got %q", text())
	}

	fm.move("other", true) // announced blur: the notified value equals what was last notified
	flushAll(rec)
	if text() != "blurred" {
		t.Fatalf("after announced blur: got %q (the notification was dropped)", text())
	}
}

// A component that throws while rendering makes its ErrorBoundary show the fallback, which
// unmounts the content. An effect cleanup in that content that throws as well belongs to the
// same boundary, which is already showing its fallback: it must not take the application down.
func TestCleanupErrorInContentOfFailedBoundaryIsNotFatal(t *testing.T) {
	for _, kind := range []string{"layout", "passive"} {
		t.Run(kind, func(t *testing.T) {
			rec := NewReconciler(nil, nil)
			var explode func(bool)
			var reported atomic.Int32
			fragile := func(c *Ctx) vdom.Node {
				run := func() Cleanup { return func() { panic(errors.New("cleanup exploded")) } }
				if kind == "layout" {
					UseLayoutEffect(c, run, OnMount)
				} else {
					UseEffect(c, run, OnMount)
				}
				return vdom.Text("fragile", vdom.HostProps{})
			}
			bomb := func(c *Ctx) vdom.Node {
				boom, set := UseState(c, false)
				explode = set
				if boom {
					panic(errors.New("render exploded"))
				}
				return vdom.Text("bomb", vdom.HostProps{})
			}
			app := func(c *Ctx) vdom.Node {
				return vdom.ErrorBoundary(vdom.ErrorBoundaryProps{
					Fallback: func(err error, _ string, _ func()) vdom.Node {
						return vdom.Text("caught: "+err.Error(), vdom.HostProps{})
					},
					OnError: func(error, string) { reported.Add(1) },
				}, FC0(fragile), FC0(bomb))
			}
			rec.Render(FC0(app))
			settle(t, rec)
			explode(true)
			defer func() {
				if p := recover(); p != nil {
					t.Fatalf("a cleanup error from the content of a boundary that already caught an error crashed the app: %v", p)
				}
			}()
			settle(t, rec)
			if got := hostTexts(rec.Container()); len(got) != 1 || got[0] != "caught: render exploded" {
				t.Fatalf("screen %v", got)
			}
		})
	}
}

// A panic inside an effect must reach the nearest ErrorBoundary instead of vanishing.
func TestEffectPanicReachesErrorBoundary(t *testing.T) {
	for _, kind := range []string{"layout", "passive"} {
		t.Run(kind, func(t *testing.T) {
			rec := NewReconciler(nil, nil)
			var reported atomic.Int32
			bad := func(c *Ctx) vdom.Node {
				run := func() Cleanup { panic(errors.New("effect exploded")) }
				if kind == "layout" {
					UseLayoutEffect(c, run, OnMount)
				} else {
					UseEffect(c, run, OnMount)
				}
				return vdom.Text("content", vdom.HostProps{})
			}
			app := func(c *Ctx) vdom.Node {
				return vdom.ErrorBoundary(vdom.ErrorBoundaryProps{
					Fallback: func(err error, _ string, _ func()) vdom.Node {
						return vdom.Text("caught: "+err.Error(), vdom.HostProps{})
					},
					OnError: func(error, string) { reported.Add(1) },
				}, FC0(bad))
			}
			rec.Render(FC0(app))
			settle(t, rec)
			got := hostTexts(rec.Container())
			if len(got) != 1 || got[0] != "caught: effect exploded" {
				t.Fatalf("effect panic was swallowed: screen %v, OnError calls %d", got, reported.Load())
			}
			if reported.Load() == 0 {
				t.Fatalf("OnError was not called for an effect panic")
			}
		})
	}
}

// Calling fewer hooks than the previous render is a rules-of-hooks violation that React
// reports; silently accepting it drops the tail hooks, so their effect cleanups never run.
func TestFewerHooksIsReported(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var setShort func(bool)
	var cleanups atomic.Int32
	var caught atomic.Value

	comp := func(c *Ctx) vdom.Node {
		short, ss := UseState(c, false)
		setShort = ss
		if !short {
			UseEffect(c, func() Cleanup { return func() { cleanups.Add(1) } }, OnMount)
		}
		return vdom.Text("ok", vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		return vdom.ErrorBoundary(vdom.ErrorBoundaryProps{
			Fallback: func(err error, _ string, _ func()) vdom.Node {
				caught.Store(err.Error())
				return vdom.Text("error", vdom.HostProps{})
			},
		}, FC0(comp))
	}
	rec.Render(FC0(app))
	settle(t, rec)
	setShort(true)
	settle(t, rec)

	if caught.Load() == nil {
		t.Fatalf("rendering fewer hooks than the previous render was silently accepted (effect cleanups run: %d)", cleanups.Load())
	}
	if cleanups.Load() != 1 {
		t.Fatalf("dropped effect never cleaned up: %d cleanups", cleanups.Load())
	}
}

// UseCallback results and state setters are stable values: they compare equal across renders
// in effect dependencies and in Memo props, which is the whole point of memoizing a callback.
func TestStableCallbacksWorkInDepsAndMemoProps(t *testing.T) {
	type rowProps struct {
		label   string
		onPress func()
		setV    func(int)
	}
	rec := NewReconciler(nil, nil)
	var bump func()
	var rowRenders, effectRuns atomic.Int32

	row := func(c *Ctx, p rowProps) vdom.Node {
		rowRenders.Add(1)
		return vdom.Text(p.label, vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		n, setN := UseState(c, 0)
		_, setV := UseState(c, 0)
		bump = func() { setN(n + 1) }
		onPress := UseCallback(c, func() {}, OnMount)
		UseEffect(c, func() Cleanup { effectRuns.Add(1); return nil }, onPress, setV)
		return vdom.Box(vdom.HostProps{},
			vdom.Text(fmt.Sprint(n), vdom.HostProps{}),
			Memo(row, rowProps{label: "row", onPress: onPress, setV: setV}, nil),
		)
	}
	rec.Render(FC0(app))
	settle(t, rec)
	for i := 0; i < 3; i++ {
		bump()
		settle(t, rec)
	}
	if got := rowRenders.Load(); got != 1 {
		t.Fatalf("Memo child with stable callback props rendered %d times, want 1", got)
	}
	if got := effectRuns.Load(); got != 1 {
		t.Fatalf("effect depending on stable callbacks ran %d times, want 1", got)
	}

	// Different closures must still compare as different.
	mk := func(i int) func() int { return func() int { return i } }
	if valuesEqual(mk(1), mk(2)) {
		t.Fatalf("distinct closures compared equal")
	}
	f := mk(3)
	if !valuesEqual(f, f) {
		t.Fatalf("a closure did not compare equal to itself")
	}
}

// An effect panic with no ErrorBoundary above it is as fatal as a render panic: it surfaces on
// the reconciler goroutine instead of disappearing.
func TestUncaughtEffectPanicSurfaces(t *testing.T) {
	rec := NewReconciler(nil, nil)
	app := func(c *Ctx) vdom.Node {
		UseEffect(c, func() Cleanup { panic("boom in effect") }, OnMount)
		return vdom.Text("x", vdom.HostProps{})
	}
	rec.Render(FC0(app))
	rec.PerformWork(10 * time.Millisecond)
	rec.FlushPassiveEffects()
	defer func() {
		if r := recover(); r == nil {
			t.Fatalf("uncaught effect panic was swallowed")
		}
	}()
	rec.PerformWork(10 * time.Millisecond)
}

// A UseAsync task that panics must surface as the task's error, not leave the component
// reporting Loading forever (or take the process down).
func TestUseAsyncTaskPanicBecomesError(t *testing.T) {
	svc := newMockServices(NewFakeClock(time.Time{}), 80, 24)
	rec := NewReconciler(nil, &recoveringServices{mockServices: svc})
	app := func(c *Ctx) vdom.Node {
		st := UseAsync(c, func(context.Context) (int, error) {
			panic("task exploded")
		}, OnMount)
		if st.Err != nil {
			return vdom.Text("error: "+st.Err.Error(), vdom.HostProps{})
		}
		return vdom.Text(fmt.Sprintf("loading=%v", st.Loading), vdom.HostProps{})
	}
	rec.Render(FC0(app))
	waitSettled(t, rec, func() bool {
		got := hostTexts(rec.Container())
		return len(got) == 1 && got[0] == "error: matrix: UseAsync task panicked: task exploded"
	})
}

// recoveringServices spawns workers the way the runtime does: a worker panic is contained.
type recoveringServices struct{ *mockServices }

func (s *recoveringServices) SpawnWorker(ctx context.Context, fn func(context.Context)) {
	go func() {
		defer func() { _ = recover() }()
		fn(ctx)
	}()
}
