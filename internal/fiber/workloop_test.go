package fiber

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/internal/vdom"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func TestHostPropsViewReadsThePropsAnInterfaceHolds(t *testing.T) {
	boxed := any(vdom.HostProps{Text: "label", TestID: "t", Style: style.Style{Gap: 3}})
	view, ok := hostPropsView(boxed)
	if !ok || view.Text != "label" || view.TestID != "t" || view.Style.Gap != 3 {
		t.Fatalf("view of boxed host props: ok=%v %+v", ok, view)
	}
	// The view is the boxed value itself, not a copy of it.
	if again, _ := hostPropsView(boxed); again != view {
		t.Fatal("two views of the same interface value point at different props")
	}
	held := vdom.HostProps{Text: "pointer"}
	for name, v := range map[string]any{
		"nil":          nil,
		"portal props": vdom.PortalProps{ZIndex: 2},
		"a pointer":    &held,
		"a string":     "text",
	} {
		view, ok := hostPropsView(v)
		if ok || view == nil || view.Text != "" || view.TestID != "" {
			t.Fatalf("%s: ok=%v view=%+v, want empty props and false", name, ok, view)
		}
	}
}

// The reset function an ErrorBoundary hands to its fallback is routinely called from outside
// the render goroutine: an automatic retry on a timer, a "retry when back online" effect
// (passive effects run on their own goroutine). Like a state setter it must only schedule;
// the Fiber tree is the render goroutine's. Run with -race.
func TestErrorBoundaryResetFromAnotherGoroutine(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	var resetFn atomic.Pointer[func()]
	var setTick func(func(int) int)

	child := func(c *Ctx) vdom.Node {
		if fail.Load() {
			panic(errors.New("boom"))
		}
		return vdom.Text("recovered", vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		tick, set := UseStateFunc(c, 0)
		setTick = set
		_ = tick
		return vdom.ErrorBoundary(vdom.ErrorBoundaryProps{
			Fallback: func(err error, stack string, reset func()) vdom.Node {
				resetFn.Store(&reset)
				return vdom.Text("failed", vdom.HostProps{})
			},
		}, FC0(child))
	}
	rec := NewReconciler(nil, nil)
	rec.Render(FC0(app))
	settle(t, rec)
	if got := hostTexts(rec.Container()); len(got) != 1 || got[0] != "failed" {
		t.Fatalf("expected the fallback, got %v", got)
	}

	// Another goroutine retries while the render goroutine keeps rendering the boundary.
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if fn := resetFn.Load(); fn != nil {
				(*fn)()
			}
			time.Sleep(50 * time.Microsecond)
		}
	}()
	for i := 0; i < 300; i++ {
		setTick(func(v int) int { return v + 1 })
		rec.PerformWork(0)
		rec.FlushPassiveEffects()
	}
	fail.Store(false)
	deadline := time.Now().Add(5 * time.Second)
	for {
		rec.PerformWork(0)
		rec.FlushPassiveEffects()
		if got := hostTexts(rec.Container()); len(got) == 1 && got[0] == "recovered" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("a reset from another goroutine never brought the content back: %v", hostTexts(rec.Container()))
		}
		time.Sleep(100 * time.Microsecond)
	}
	close(stop)
	wg.Wait()
}

type clockOnlyServices struct {
	clk Clock
}

func (s *clockOnlyServices) WindowSize() term.Rect { return term.Rect{W: 80, H: 24} }

func (s *clockOnlyServices) SubscribeWindowSize(func(term.Rect)) Cleanup { return func() {} }

func (s *clockOnlyServices) RegisterFocus(string, bool) (bool, func(), Cleanup) {
	return false, func() {}, func() {}
}

func (s *clockOnlyServices) ActiveFocusID() string { return "" }

func (s *clockOnlyServices) SetFocus(string) {}

func (s *clockOnlyServices) MoveFocus(FocusDirection) bool { return false }

func (s *clockOnlyServices) SubscribeKey(string, bool, func(*layout.SyntheticKeyEvent)) Cleanup {
	return func() {}
}

func (s *clockOnlyServices) RegisterAnimation(func(time.Duration) bool) Cleanup { return func() {} }

func (s *clockOnlyServices) SpawnWorker(context.Context, func(context.Context)) {}

func (s *clockOnlyServices) Clock() Clock { return s.clk }

func (s *clockOnlyServices) Capabilities() term.Capabilities { return term.Capabilities{} }

func (s *clockOnlyServices) CopyClipboard(string) {}

func (s *clockOnlyServices) ReadClipboard() (string, bool) { return "", false }

func (s *clockOnlyServices) SetTheme(*style.Theme) {}

func (s *clockOnlyServices) Theme() *style.Theme { return &style.TokyoNight }

func (s *clockOnlyServices) SetTitle(string) {}

func (s *clockOnlyServices) ToggleDevTools() {}

func (s *clockOnlyServices) Quit() {}

func TestLaneStarvationExpirationPromotesTransitionUnderContinuousSyncInput(t *testing.T) {
	fc := NewFakeClock(time.Unix(1000, 0))
	r := NewReconciler(nil, &clockOnlyServices{clk: fc})

	var setUrgent func(int)
	var setHeavy func(int)

	app := func(c *Ctx) vdom.Node {
		u, su := UseState(c, 0)
		h, sh := UseState(c, 0)
		setUrgent = su
		setHeavy = sh
		return vdom.Text(fmt.Sprintf("u=%d h=%d", u, h), vdom.HostProps{})
	}

	r.Render(FC0(app))
	flushAll(r)

	// Schedule a low-priority transition update AND an urgent sync update at t=0.
	r.StartTransition(func() { setHeavy(1) })
	r.RunWithUrgentLane(func() { setUrgent(1) })

	// First PerformWork runs SyncLane (not expired yet); heavy stays 0!
	committed, more := r.PerformWork(10 * time.Millisecond)
	if !committed || !more {
		t.Fatalf("expected sync commit with remaining transition, got committed=%v more=%v", committed, more)
	}
	if got := r.Container().Children[0].Text; got != "u=1 h=0" {
		t.Fatalf("expected only urgent lane committed before expiration, got %q", got)
	}

	// Simulate continuous urgent input arriving while advancing clock past TransitionLane's 3s deadline.
	fc.Advance(3500 * time.Millisecond)
	r.RunWithUrgentLane(func() { setUrgent(2) })

	// Next PerformWork must promote the starved TransitionLane alongside SyncLane!
	committed, _ = r.PerformWork(10 * time.Millisecond)
	if !committed {
		t.Fatalf("expected promoted commit to succeed")
	}
	stats := r.LastStats()
	if stats.ExpiredLanes == NoLanes {
		t.Fatalf("expected ExpiredLanes to be non-zero after starvation timeout")
	}
	if r.StarvationPromotions() == 0 {
		t.Fatalf("expected StarvationPromotions > 0")
	}
	if got := r.Container().Children[0].Text; got != "u=2 h=1" {
		t.Fatalf("expected both urgent and starved transition committed together, got %q", got)
	}
}

// A state update made by StartTransition inside an event handler must not be rendered by the
// synchronous pass that handles the event.
func TestTransitionInsideUrgentScopeIsNotSync(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var set func(int)
	app := func(c *Ctx) vdom.Node {
		_, s := UseState(c, 0)
		set = s
		return nil
	}
	rec.Render(FC0(app))
	settle(t, rec)

	rec.RunWithUrgentLane(func() {
		rec.StartTransition(func() { set(1) })
	})
	if rec.HasPendingUrgentWork() {
		t.Fatalf("transition started in an urgent scope was scheduled on an urgent lane")
	}
	if !rec.HasOnlyBackgroundWork() {
		t.Fatalf("transition started in an urgent scope is not pending as background work")
	}
	settle(t, rec)
}

// Scopes opened from several goroutines close in arbitrary order; none may leave a lane behind.
func TestLaneScopesFromManyGoroutinesLeaveNothingBehind(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				if (g+i)%2 == 0 {
					rec.RunWithUrgentLane(func() { rec.StartTransition(func() { rec.RequestUpdateLane() }) })
				} else {
					rec.StartTransition(func() { rec.RunWithUrgentLane(func() { rec.RequestUpdateLane() }) })
				}
			}
		}(g)
	}
	wg.Wait()
	if got := rec.RequestUpdateLane(); got != DefaultLane {
		t.Fatalf("after all scopes closed: got lane %b, want DefaultLane", got)
	}
	if n := len(rec.scopes); n != 0 {
		t.Fatalf("%d lane scopes left open", n)
	}
}

// The Reconciler's callbacks and settings can be replaced while other goroutines schedule
// updates and the work loop runs. Run with -race.
func TestReconcilerSettersAreSafeWhileScheduling(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var set func(func(int) int)
	app := func(c *Ctx) vdom.Node {
		_, s := UseStateFunc(c, 0)
		set = s
		return nil
	}
	rec.Render(FC0(app))
	settle(t, rec)
	bump := set // the setter is stable; the variable is written by every render

	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(2)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				bump(func(n int) int { return n + 1 })
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			rec.SetOnSchedule(func(Lanes) {})
			rec.SetShouldYield(func() bool { return i%2 == 0 })
			rec.SetStrictMode(i%2 == 0)
			rec.SetSlowThreshold(time.Duration(i%3) * time.Millisecond)
		}
	}()
	for i := 0; i < 500; i++ {
		rec.PerformWork(time.Millisecond)
		rec.FlushPassiveEffects()
	}
	close(stop)
	wg.Wait()
	rec.SetShouldYield(nil)
	rec.SetStrictMode(false)
	settle(t, rec)
}

// Many goroutines dispatch updates (plain, urgent, transitions) while the reconciler goroutine
// renders and commits and another goroutine runs passive effects, which set state themselves,
// panic into an ErrorBoundary now and then, and are torn down by Activity toggles; finally
// Unmount races with a passive-effect flush. Run with -race. Every update must land, in
// dispatch order per goroutine, and no effect may stay mounted.
func TestConcurrentDispatchEffectsAndUnmount(t *testing.T) {
	const writers, perWriter = 4, 200
	rec := NewReconciler(nil, nil)
	var live atomic.Int32
	var setters [writers]atomic.Pointer[func(func([]int) []int)]
	var setHidden atomic.Pointer[func(bool)]
	var boom atomic.Bool

	cell := func(c *Ctx, i int) vdom.Node {
		v, set := UseStateFunc(c, []int(nil))
		setters[i].Store(&set)
		echo, setEcho := UseState(c, 0)
		UseEffect(c, func() Cleanup {
			if boom.CompareAndSwap(true, false) {
				panic(errors.New("effect boom"))
			}
			live.Add(1)
			setEcho(len(v)) // effects set state from the effect goroutine
			return func() { live.Add(-1) }
		}, len(v))
		return vdom.Text(fmt.Sprintf("%d:%d/%d", i, len(v), echo), vdom.HostProps{})
	}
	var resets atomic.Int32
	var reset atomic.Pointer[func()]
	app := func(c *Ctx) vdom.Node {
		hidden, sh := UseState(c, false)
		setHidden.Store(&sh)
		mode := vdom.ActivityVisible
		if hidden {
			mode = vdom.ActivityHidden
		}
		kids := make([]vdom.Node, writers)
		for i := range kids {
			kids[i] = FC(cell, i)
		}
		return vdom.ErrorBoundary(vdom.ErrorBoundaryProps{
			Fallback: func(_ error, _ string, r func()) vdom.Node {
				resets.Add(1)
				reset.Store(&r)
				return vdom.Text("recovering", vdom.HostProps{})
			},
		}, vdom.Activity(mode, kids...))
	}
	rec.Render(FC0(app))
	settle(t, rec)

	stop := make(chan struct{})
	var effWG sync.WaitGroup
	effWG.Add(1)
	go func() { // the passive-effect goroutine
		defer effWG.Done()
		for {
			select {
			case <-stop:
				return
			default:
				rec.FlushPassiveEffects()
				time.Sleep(50 * time.Microsecond)
			}
		}
	}()

	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for n := 0; n < perWriter; n++ {
				var set *func(func([]int) []int)
				for set = setters[w].Load(); set == nil; set = setters[w].Load() {
					time.Sleep(time.Microsecond)
				}
				add := func(p []int) []int { return append(append([]int(nil), p...), n) }
				switch n % 4 {
				case 0:
					(*set)(add)
				case 1:
					rec.RunWithUrgentLane(func() { (*set)(add) })
				default:
					rec.StartTransition(func() { (*set)(add) })
				}
				if n%50 == 25 {
					boom.Store(true)
				}
				if n%40 == 0 {
					if sh := setHidden.Load(); sh != nil {
						(*sh)(n%80 == 0)
					}
				}
			}
		}(w)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	for running := true; running; {
		select {
		case <-done:
			running = false
		default:
		}
		rec.PerformWork(time.Millisecond)
		if r := reset.Swap(nil); r != nil {
			(*r)()
		}
	}
	if sh := setHidden.Load(); sh != nil {
		(*sh)(false)
	}
	deadline := time.Now().Add(5 * time.Second)
	for (rec.HasPendingWork() || reset.Load() != nil) && time.Now().Before(deadline) {
		if r := reset.Swap(nil); r != nil {
			(*r)()
		}
		rec.PerformWork(10 * time.Millisecond)
		time.Sleep(100 * time.Microsecond)
	}
	if rec.HasPendingWork() {
		t.Fatalf("reconciler never went idle")
	}
	// Every cell shows all of its writer's updates (the boundary may have remounted cells,
	// which loses state: only check cells mounted since the last reset).
	for _, txt := range hostTexts(rec.Container()) {
		var i, n, echo int
		if _, err := fmt.Sscanf(txt, "%d:%d/%d", &i, &n, &echo); err != nil {
			continue
		}
		if resets.Load() == 0 && n != perWriter {
			t.Fatalf("cell %d applied %d of %d updates", i, n, perWriter)
		}
	}

	unmounted := make(chan struct{})
	go func() { rec.Unmount(); close(unmounted) }()
	<-unmounted
	close(stop)
	effWG.Wait()
	rec.FlushPassiveEffects()
	if l := live.Load(); l != 0 {
		t.Fatalf("%d effects still mounted after Unmount", l)
	}
}

type testStore struct {
	mu   sync.Mutex
	val  int
	subs map[int]func()
	next int
}

func (s *testStore) get() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.val
}

func (s *testStore) setSilently(v int) {
	s.mu.Lock()
	s.val = v
	s.mu.Unlock()
}

func (s *testStore) notify() {
	s.mu.Lock()
	var subs []func()
	for _, fn := range s.subs {
		subs = append(subs, fn)
	}
	s.mu.Unlock()
	for _, fn := range subs {
		fn()
	}
}

func (s *testStore) subscribe(fn func()) Cleanup {
	s.mu.Lock()
	id := s.next
	s.next++
	s.subs[id] = fn
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.subs, id)
		s.mu.Unlock()
	}
}

// A store change is compared against the snapshot that is on screen. A render that read the
// new snapshot but was preempted before it could commit must not count as having shown it:
// the change notification that follows would be swallowed, and the screen would keep the old
// value for as long as the preempted (low priority) work takes to come back.
func TestSyncExternalStoreChangeSurvivesPreemptedRender(t *testing.T) {
	store := &testStore{subs: map[int]func(){}}
	rec := NewReconciler(nil, nil)

	reader := func(c *Ctx, _ int) vdom.Node {
		v := UseSyncExternalStore(c, store.subscribe, store.get)
		return vdom.Text(fmt.Sprintf("store=%d", v), vdom.HostProps{})
	}
	filler := func(c *Ctx, i int) vdom.Node {
		return vdom.Text(fmt.Sprintf("f%d", i), vdom.HostProps{})
	}
	var setGen func(int)
	app := func(c *Ctx) vdom.Node {
		gen, set := UseState(c, 0)
		setGen = set
		kids := []vdom.Node{FC(reader, gen)}
		for i := 0; i < 50; i++ {
			kids = append(kids, FC(filler, gen*1000+i))
		}
		return vdom.Box(vdom.HostProps{}, kids...)
	}
	storeText := func() string { return hostTexts(rec.Container())[0] }

	rec.Render(FC0(app))
	settle(t, rec)
	if storeText() != "store=0" {
		t.Fatalf("mount: %q", storeText())
	}

	// The store moves on; its notification is still on its way when a transition renders the
	// reader (which reads the new snapshot) and is then interrupted.
	store.setSilently(1)
	rec.StartTransition(func() { setGen(1) })
	units := 0
	rec.SetShouldYield(func() bool {
		units++
		return units > 6 // root, app, box, reader and its text have rendered; the fillers have not
	})
	if committed, _ := rec.PerformWork(time.Hour); committed {
		t.Fatalf("the transition was expected to be interrupted")
	}
	if storeText() != "store=0" {
		t.Fatalf("interrupted transition reached the screen: %q", storeText())
	}

	store.notify()
	if rec.HasOnlyBackgroundWork() {
		t.Fatalf("the store change scheduled nothing: the preempted render's snapshot was taken for the one on screen")
	}
	// Render what the notification scheduled, and only that (the transition stays parked).
	rec.PerformWork(0)
	if !rec.HasOnlyBackgroundWork() {
		t.Fatalf("expected the transition to still be pending")
	}
	if storeText() != "store=1" {
		t.Fatalf("store change lost behind a preempted render: screen shows %q", storeText())
	}
	rec.SetShouldYield(nil)
	settle(t, rec)
	if storeText() != "store=1" {
		t.Fatalf("after settling: %q", storeText())
	}
}

// A setter kept alive after its component unmounted must be inert: no render pass, no commit.
func TestSetStateAfterUnmountIsInert(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var setShow func(bool)
	var leaked func(int)
	var scheduled atomic.Int32

	child := func(c *Ctx) vdom.Node {
		_, set := UseState(c, 0)
		leaked = set
		return vdom.Text("child", vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		show, ss := UseState(c, true)
		setShow = ss
		if !show {
			return vdom.Text("gone", vdom.HostProps{})
		}
		return FC0(child)
	}
	rec.Render(FC0(app))
	settle(t, rec)
	setShow(false)
	settle(t, rec)

	rec.SetOnSchedule(func(Lanes) { scheduled.Add(1) })
	leaked(42)
	if scheduled.Load() != 0 || rec.HasPendingWork() {
		t.Fatalf("setState on an unmounted component scheduled work (schedules=%d, pending=%v)", scheduled.Load(), rec.HasPendingWork())
	}
}

// An element that is re-rendered with an OnLayout callback has the new closure told the node's
// geometry, without the node's layout being invalidated for it.
func TestRerenderedOnLayoutClosureIsNotified(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var bump func()
	seen := map[int]term.Rect{}
	app := func(c *Ctx) vdom.Node {
		n, set := UseState(c, 0)
		bump = func() { set(n + 1) }
		gen := n
		return vdom.Box(vdom.HostProps{
			Style:    styleFixed(10, 2),
			OnLayout: func(r term.Rect) { seen[gen] = r },
		})
	}
	rec.Render(FC0(app))
	settle(t, rec)
	root := rec.Container()
	layout.ComputeLayout(root, 40, 10)
	box := root.Children[0]
	want := box.Rect
	if seen[0] != want || want.Empty() {
		t.Fatalf("setup: initial OnLayout saw %+v, node rect %+v", seen[0], want)
	}

	bump()
	settle(t, rec)
	if box.Dirty {
		t.Fatalf("re-render with an unchanged look invalidated the node")
	}
	if seen[1] != want {
		t.Fatalf("new OnLayout closure was not told the geometry: saw %+v, want %+v", seen[1], want)
	}
}

func styleFixed(w, h int) style.Style {
	return style.Style{Width: style.Cells(w), Height: style.Cells(h)}
}

func buildWideTree(n int, leaf vdom.Node) vdom.Node {
	rows := make([]vdom.Node, 0, n/10+1)
	for i := 0; i < n/10; i++ {
		cells := make([]vdom.Node, 10)
		for j := range cells {
			cells[j] = vdom.Text("cell", vdom.HostProps{})
		}
		rows = append(rows, vdom.Box(vdom.HostProps{}, cells...))
	}
	rows = append(rows, leaf)
	return vdom.Box(vdom.HostProps{}, rows...)
}

// BenchmarkLeafUpdateInLargeTree measures one state update on a single leaf component inside a
// tree of ~10,000 host nodes: render + commit must cost what the leaf costs, not what the tree
// weighs.
func BenchmarkLeafUpdateInLargeTree(b *testing.B) {
	rec := NewReconciler(nil, nil)
	var set func(func(int) int)
	leaf := func(c *Ctx) vdom.Node {
		v, sv := UseStateFunc(c, 0)
		set = sv
		return vdom.Text(fmt.Sprint(v), vdom.HostProps{})
	}
	static := func(c *Ctx) vdom.Node { return buildWideTree(10000, FC0(leaf)) }
	rec.Render(FC0(static))
	flushAll(rec)

	b.ReportAllocs()

	for b.Loop() {
		set(func(n int) int { return n + 1 })
		rec.PerformWork(0)
	}
}
