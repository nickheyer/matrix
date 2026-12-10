package fiber

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/internal/vdom"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func flushAll(r *Reconciler) {
	for i := 0; i < 32; i++ {
		r.PerformWork(10 * time.Millisecond)
		r.FlushPassiveEffects()
		if !r.HasPendingWork() {
			break
		}
	}
}

func TestThreadSafeSetStateFromManyGoroutines(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var inc func(func(int) int)

	app := func(c *Ctx) vdom.Node {
		n, setN := UseStateFunc(c, 0)
		inc = setN
		return vdom.Text(fmt.Sprintf("%d", n), vdom.HostProps{})
	}

	rec.Render(FC0(app))
	flushAll(rec)

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				inc(func(prev int) int { return prev + 1 })
			}
		}()
	}
	wg.Wait()
	flushAll(rec)

	if got := rec.Container().Children[0].Text; got != "800" {
		t.Fatalf("expected 800 atomic increments across 16 goroutines, got %q", got)
	}
}

func TestCloneChildFibersPanicsOnAlreadyClonedChildren(t *testing.T) {
	curChild := newFiber(HostText, nil, "child")
	curParent := newFiber(HostComponent, nil, "parent")
	curParent.Child = curChild
	curChild.Return = curParent

	wipParent := createWorkInProgress(curParent, nil)
	// First clone transitions wipParent.Child from curChild to curChild.Alternate (valid).
	cloneChildFibers(curParent, wipParent)
	if wipParent.Child == curParent.Child {
		t.Fatalf("expected cloneChildFibers to clone wipParent.Child away from curParent.Child")
	}

	// Second clone with wipParent.Child != curParent.Child must panic instead of
	// calling createWorkInProgress on the WIP child and corrupting curChild in place.
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		cloneChildFibers(curParent, wipParent)
	}()
	if recovered == nil {
		t.Fatalf("expected cloneChildFibers to panic when wip.Child != current.Child")
	}
	if curChild.ClonedWithoutUpdate {
		t.Fatalf("expected committed curChild not to be mutated in place")
	}
}

func TestErrorBoundaryCatchesPanicFromBailedOutDescendantAndUnwindsContext(t *testing.T) {
	rec := NewReconciler(nil, nil)
	themeCtx := vdom.NewContext("theme", "default")

	var setCrash func(bool)
	var resetBoundary func()
	var childCleanups atomic.Int32
	var appRenders atomic.Int32

	fallbackView := func(c *Ctx, errMsg string) vdom.Node {
		theme := UseContext(c, themeCtx)
		return vdom.Text(fmt.Sprintf("caught:%s@%s", errMsg, theme), vdom.HostProps{})
	}

	child := func(c *Ctx) vdom.Node {
		crash, setC := UseState(c, false)
		setCrash = setC
		UseEffect(c, func() Cleanup {
			return func() { childCleanups.Add(1) }
		}, []any{})
		theme := UseContext(c, themeCtx)
		if crash {
			panic("descendant boom")
		}
		return vdom.Text("ok:"+theme, vdom.HostProps{})
	}

	sibling := func(c *Ctx) vdom.Node {
		theme := UseContext(c, themeCtx)
		return vdom.Text("sib:"+theme, vdom.HostProps{})
	}

	app := func(c *Ctx) vdom.Node {
		appRenders.Add(1)
		return vdom.Provider(themeCtx, "outer",
			vdom.Box(
				vdom.HostProps{},
				vdom.ErrorBoundary(
					vdom.ErrorBoundaryProps{
						Fallback: func(err error, _ string, reset func()) vdom.Node {
							resetBoundary = reset
							return FC(fallbackView, err.Error())
						},
					},
					vdom.Provider(themeCtx, "inner", FC0(child)),
				),
				FC0(sibling),
			),
		)
	}

	rec.Render(FC0(app))
	flushAll(rec)
	if got := rec.Container().Children[0].Children[0].Text; got != "ok:inner" {
		t.Fatalf("expected ok:inner, got %q", got)
	}
	if got := rec.Container().Children[0].Children[1].Text; got != "sib:outer" {
		t.Fatalf("expected sib:outer, got %q", got)
	}
	if len(rec.contextStack) != 0 {
		t.Fatalf("expected empty contextStack after mount, got %d", len(rec.contextStack))
	}

	// Trigger state update strictly BELOW ErrorBoundary so ErrorBoundary enters via bailout.
	setCrash(true)
	flushAll(rec)
	if appRenders.Load() != 1 {
		t.Fatalf("expected App to bail out (1 render), got %d", appRenders.Load())
	}
	if got := rec.Container().Children[0].Children[0].Text; got != "caught:descendant boom@outer" {
		t.Fatalf("expected fallback with outer context, got %q", got)
	}
	if got := rec.Container().Children[0].Children[1].Text; got != "sib:outer" {
		t.Fatalf("expected sibling with outer context, got %q", got)
	}
	if len(rec.contextStack) != 0 {
		t.Fatalf("expected empty contextStack after ErrorBoundary unwind, got %d", len(rec.contextStack))
	}
	if childCleanups.Load() != 1 {
		t.Fatalf("expected crashed child unmount cleanup to run once, got %d", childCleanups.Load())
	}

	// Resetting ErrorBoundary remounts the child cleanly (with fresh non-crashing state).
	resetBoundary()
	flushAll(rec)
	if got := rec.Container().Children[0].Children[0].Text; got != "ok:inner" {
		t.Fatalf("expected recovery to ok:inner, got %q", got)
	}
}

func BenchmarkReconcile1000Nodes(b *testing.B) {
	rec := NewReconciler(layout.NewNode(layout.KindBox, "root"), nil)
	var setTick func(int)
	app := func(c *Ctx) vdom.Node {
		tick, setT := UseState(c, 0)
		setTick = setT
		children := make([]vdom.Node, 1000)
		for i := 0; i < 1000; i++ {
			children[i] = vdom.Text(fmt.Sprintf("row-%d-%d", i, tick), vdom.HostProps{Style: style.Style{Height: style.Cells(1)}}).WithKey(fmt.Sprintf("r-%d", i))
		}
		return vdom.Box(vdom.HostProps{}, children...)
	}
	rec.Render(FC0(app))
	flushAll(rec)

	b.ReportAllocs()

	for i := 0; b.Loop(); i++ {
		setTick(i + 1)
		rec.PerformWork(100 * time.Millisecond)
	}
}

func BenchmarkMemoBailout1000(b *testing.B) {
	rec := NewReconciler(layout.NewNode(layout.KindBox, "root"), nil)
	var setTick func(int)
	staticRow := func(c *Ctx, id int) vdom.Node {
		return vdom.Text(fmt.Sprintf("static-%d", id), vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		tick, setT := UseState(c, 0)
		setTick = setT
		children := make([]vdom.Node, 1001)
		children[0] = vdom.Text(fmt.Sprintf("tick-%d", tick), vdom.HostProps{})
		for i := 0; i < 1000; i++ {
			children[i+1] = Memo(staticRow, i, nil).WithKey(fmt.Sprintf("m-%d", i))
		}
		return vdom.Box(vdom.HostProps{}, children...)
	}
	rec.Render(FC0(app))
	flushAll(rec)

	b.ReportAllocs()

	for i := 0; b.Loop(); i++ {
		setTick(i + 1)
		rec.PerformWork(100 * time.Millisecond)
	}
}

// Two old siblings that share a key cannot both be found again by key. The one the lookup map
// drops must still be unmounted: its effects are cleaned up and its state setters go inert.
func TestDuplicateKeyedSiblingIsUnmountedNotLeaked(t *testing.T) {
	cleanups := map[string]int{}
	mounts := 0
	item := func(c *Ctx, label string) vdom.Node {
		UseEffect(c, func() Cleanup {
			mounts++
			return func() { cleanups[label]++ }
		}, label)
		return vdom.Text(label, vdom.HostProps{})
	}
	mk := func(key, label string) vdom.Node {
		el := FC(item, label)
		el.Key = key
		return el
	}
	var setStep func(int)
	app := func(c *Ctx) vdom.Node {
		step, set := UseState(c, 0)
		setStep = set
		if step == 0 {
			return vdom.Box(vdom.HostProps{}, mk("a", "a"), mk("dup", "dup1"), mk("dup", "dup2"), mk("b", "b"))
		}
		return vdom.Box(vdom.HostProps{}, mk("b", "b"), mk("a", "a"))
	}
	rec := NewReconciler(nil, nil)
	rec.Render(FC0(app))
	settle(t, rec)
	if mounts != 4 {
		t.Fatalf("mounted %d items, want 4", mounts)
	}

	setStep(1)
	settle(t, rec)
	if cleanups["dup1"] != 1 || cleanups["dup2"] != 1 {
		t.Fatalf("duplicate-keyed siblings were not both unmounted: cleanups=%v", cleanups)
	}
	if cleanups["a"] != 0 || cleanups["b"] != 0 {
		t.Fatalf("kept siblings were cleaned up: %v", cleanups)
	}
	if got := strings.Join(hostTexts(rec.Container()), ""); got != "ba" {
		t.Fatalf("rendered %q, want %q", got, "ba")
	}
}

func TestRealClockFormattingLanesPositionChangedAndReconcilerEdges(t *testing.T) {
	// RealClock AfterFunc & Every
	rc := RealClock()
	if rc.Now().IsZero() {
		t.Fatal("RealClock.Now() should not be zero")
	}
	rc.AfterFunc(0, nil)()
	stopNeg := rc.AfterFunc(-time.Millisecond, func() {})
	stopNeg()
	fired := make(chan struct{}, 1)
	stopAfter := rc.AfterFunc(5*time.Millisecond, func() {
		select {
		case fired <- struct{}{}:
		default:
		}
	})
	<-fired
	stopAfter()

	rc.Every(0, nil)()
	var ticks atomic.Int32
	stopEvery := rc.Every(5*time.Millisecond, func() {
		ticks.Add(1)
	})
	deadline := time.Now().Add(500 * time.Millisecond)
	for ticks.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	stopEvery()
	if ticks.Load() < 2 {
		t.Fatalf("RealClock.Every expected >=2 ticks, got %d", ticks.Load())
	}

	// FakeClock NextDeadline & nil/negative edges
	fc := NewFakeClock(time.Time{})
	fc.Advance(-time.Second)
	fc.AfterFunc(-time.Millisecond, nil)()
	fc.Every(0, nil)()
	if _, ok := fc.NextDeadline(); ok {
		t.Fatal("empty FakeClock should have no NextDeadline")
	}
	fc.AfterFunc(10*time.Millisecond, func() {})
	if dl, ok := fc.NextDeadline(); !ok || dl.IsZero() {
		t.Fatal("expected valid NextDeadline")
	}

	// Lanes helpers
	if LaneIndex(NoLanes) != -1 || LaneIndex(TransitionLane1) != 3 {
		t.Fatalf("unexpected LaneIndex")
	}
	for _, l := range []Lanes{SyncLane, InputContinuousLane, DefaultLane, TransitionLane1, IdleLane, OffscreenLane, Lanes(1 << 20)} {
		_ = LaneExpirationTimeout(l)
	}

	// MediaQuery.Matches all branches
	rect := term.Rect{W: 100, H: 40}
	caps := term.Capabilities{ColorProfile: style.ProfileANSI256}
	if (MediaQuery{MinWidth: 120}).Matches(rect, caps) {
		t.Fatal("MinWidth should fail")
	}
	if (MediaQuery{MaxWidth: 80}).Matches(rect, caps) {
		t.Fatal("MaxWidth should fail")
	}
	if (MediaQuery{MinHeight: 50}).Matches(rect, caps) {
		t.Fatal("MinHeight should fail")
	}
	if (MediaQuery{MaxHeight: 20}).Matches(rect, caps) {
		t.Fatal("MaxHeight should fail")
	}
	if (MediaQuery{Orientation: OrientationPortrait}).Matches(rect, caps) {
		t.Fatal("OrientationPortrait should fail for 100x40")
	}
	if (MediaQuery{Orientation: OrientationLandscape}).Matches(term.Rect{W: 20, H: 40}, caps) {
		t.Fatal("OrientationLandscape should fail for 20x40")
	}
	if (MediaQuery{RequireColor: true}).Matches(rect, term.Capabilities{ColorProfile: style.ProfileNone}) {
		t.Fatal("RequireColor should fail for ProfileNone")
	}
	if (MediaQuery{RequireTrueColor: true}).Matches(rect, caps) {
		t.Fatal("RequireTrueColor should fail for ProfileANSI256")
	}

	// formatAnyShort, formatHookValue, valuesEqual
	if formatAnyShort(nil) != "<nil>" ||
		formatAnyShort("hi") != `"hi"` ||
		formatAnyShort(true) != "true" ||
		formatAnyShort(false) != "false" ||
		formatAnyShort(42) != "42" ||
		formatAnyShort(func() {}) != "func" ||
		!strings.Contains(formatAnyShort(make([]int, 10)), "len=10") ||
		!strings.Contains(formatAnyShort(map[int]int{1: 1, 2: 2, 3: 3, 4: 4, 5: 5, 6: 6, 7: 7}), "len=7") {
		t.Fatal("formatAnyShort failed expected representations")
	}
	if formatHookValue(nil) != "<nil>" || formatHookValue(&hook{kind: hookRef}) != "ref(<nil>)" {
		t.Fatal("formatHookValue nil edges failed")
	}
	if !valuesEqual(nil, nil) || valuesEqual(nil, 1) || valuesEqual(1, "1") || !valuesEqual([]int{1, 2}, []int{1, 2}) {
		t.Fatal("valuesEqual edge cases failed")
	}
	if SnapshotTree(nil) != nil {
		t.Fatal("SnapshotTree(nil) should be nil")
	}

	// hostPropsOnlyPositionChanged & Layer drag in Reconciler + Portals() + StrictMode + Memo compare + Keyed reordering
	p1 := vdom.HostProps{Style: style.Style{Layer: true, Position: style.PositionAbsolute, Top: style.IntPtr(1), Left: style.IntPtr(2), ZIndex: 5}}
	p2 := vdom.HostProps{Style: style.Style{Layer: true, Position: style.PositionAbsolute, Top: style.IntPtr(10), Left: style.IntPtr(20), ZIndex: 9}}
	p3 := vdom.HostProps{Text: "changed", Style: p2.Style}
	if !hostPropsOnlyPositionChanged(&p1, &p2) || hostPropsOnlyPositionChanged(&p1, &p3) {
		t.Fatal("hostPropsOnlyPositionChanged failed")
	}

	rec := NewReconciler(nil, nil)
	rec.SetStrictMode(true)
	var setPhase func(int)
	memoLeaf := func(c *Ctx, label string) vdom.Node {
		return vdom.Text(label, vdom.HostProps{})
	}
	reconcileApp := func(c *Ctx) vdom.Node {
		phase, sp := UseState(c, 0)
		setPhase = sp
		switch phase {
		case 0:
			return vdom.StrictMode(
				vdom.Box(vdom.HostProps{},
					vdom.Text("k1", vdom.HostProps{}).WithKey("k1"),
					vdom.Text("k2", vdom.HostProps{}).WithKey("k2"),
					vdom.Text("k3", vdom.HostProps{}).WithKey("k3"),
					Memo(memoLeaf, "m1", func(a, b string) bool { return a == b }),
					vdom.Portal(vdom.PortalProps{ZIndex: 200},
						vdom.Box(vdom.HostProps{Style: style.Style{Layer: true, Position: style.PositionAbsolute, Left: style.IntPtr(1), Top: style.IntPtr(1)}}, vdom.Text("win", vdom.HostProps{})),
					),
				),
			)
		case 1:
			// Reorder, replace type on same key k2 (Text -> Box), delete k1, insert k4, move Portal window only!
			return vdom.StrictMode(
				vdom.Box(vdom.HostProps{},
					vdom.Text("k3", vdom.HostProps{}).WithKey("k3"),
					vdom.Box(vdom.HostProps{}).WithKey("k2"),
					vdom.Text("k4", vdom.HostProps{}).WithKey("k4"),
					Memo(memoLeaf, "m1", func(a, b string) bool { return a == b }),
					vdom.Portal(vdom.PortalProps{ZIndex: 250},
						vdom.Box(vdom.HostProps{Style: style.Style{Layer: true, Position: style.PositionAbsolute, Left: style.IntPtr(8), Top: style.IntPtr(4), ZIndex: 2}}, vdom.Text("win", vdom.HostProps{})),
					),
				),
			)
		default:
			// Single element key match with changed type (Box -> Text)
			return vdom.Text("solo", vdom.HostProps{}).WithKey("solo")
		}
	}

	rec.Render(FC0(reconcileApp))
	flushAll(rec)
	if len(rec.Portals()) != 1 || rec.Portals()[0].Style.ZIndex != 200 {
		t.Fatalf("unexpected initial Portals: %+v", rec.Portals())
	}

	setPhase(1)
	flushAll(rec)
	if len(rec.Portals()) != 1 || rec.Portals()[0].Style.ZIndex != 250 {
		t.Fatalf("unexpected updated Portals: %+v", rec.Portals())
	}
	if rec.Snapshot() == nil {
		t.Fatal("Snapshot() returned nil")
	}

	setPhase(2)
	flushAll(rec)
	if len(rec.Portals()) != 0 {
		t.Fatalf("expected 0 Portals after phase 2, got %d", len(rec.Portals()))
	}
	rec.SetStrictMode(false)
	rec.Render(nil)
	flushAll(rec)
	rec.Unmount()
}

func TestConcurrentPassiveEffectFlushAndRerenderUnmountRaceFree(t *testing.T) {
	for iter := 0; iter < 15; iter++ {
		rec := NewReconciler(nil, nil)
		var setTick func(int)
		var mounts, cleanups atomic.Int32
		comp := func(c *Ctx) vdom.Node {
			tick, st := UseState(c, 0)
			setTick = st
			UseEffect(c, func() Cleanup {
				mounts.Add(1)
				return func() { cleanups.Add(1) }
			}, tick)
			return vdom.Text("t", vdom.HostProps{})
		}

		stopCh := make(chan struct{})
		doneFlush := make(chan struct{})
		go func() {
			defer close(doneFlush)
			for {
				select {
				case <-stopCh:
					rec.FlushPassiveEffects()
					return
				default:
					rec.FlushPassiveEffects()
					time.Sleep(100 * time.Microsecond)
				}
			}
		}()

		rec.Render(FC0(comp))
		rec.PerformWork(0)
		for i := 1; i <= 25; i++ {
			setTick(i)
			rec.PerformWork(0)
		}
		close(stopCh)
		<-doneFlush
		rec.Unmount()
		if mounts.Load() != cleanups.Load() {
			t.Fatalf("iter %d: passive effect leak mounts=%d cleanups=%d", iter, mounts.Load(), cleanups.Load())
		}
	}
}

func TestSnapshotTreeCapturesHookKindsAndValues(t *testing.T) {
	r := NewReconciler(nil, nil)

	comp := func(c *Ctx) vdom.Node {
		name, _ := UseState(c, "matrix")
		count, _ := UseReducer(c, func(s, a int) int { return s + a }, 7)
		ref := UseRef(c, 3.14)
		memo := UseMemo(c, func() string { return strings.ToUpper(name) }, name)
		id := UseId(c)
		UseEffect(c, func() Cleanup { return nil }, OnMount)
		return vdom.Text(fmt.Sprintf("%s-%d-%.2f-%s-%s", name, count, ref.Current, memo, id), vdom.HostProps{})
	}

	r.Render(FC0(comp))
	flushAll(r)

	snap := r.Snapshot()
	if snap == nil || len(snap.Children) != 1 {
		t.Fatalf("expected root snapshot with 1 child")
	}
	cs := snap.Children[0]
	if cs.HookCount != 6 || len(cs.Hooks) != 6 {
		t.Fatalf("expected 6 hooks captured, got count=%d len=%d", cs.HookCount, len(cs.Hooks))
	}
	wantKinds := []string{"State", "Reducer", "Ref", "Memo", "Id", "Effect"}
	for i, wk := range wantKinds {
		if cs.Hooks[i].Kind != wk {
			t.Fatalf("hook[%d] kind = %q, want %q", i, cs.Hooks[i].Kind, wk)
		}
	}
	if cs.Hooks[0].Value != `"matrix"` {
		t.Fatalf("hook[0] state value = %q, want %q", cs.Hooks[0].Value, `"matrix"`)
	}
	if cs.Hooks[1].Value != "7" {
		t.Fatalf("hook[1] reducer value = %q, want 7", cs.Hooks[1].Value)
	}
	if cs.Hooks[2].Value != "3.14" {
		t.Fatalf("hook[2] ref value = %q, want 3.14", cs.Hooks[2].Value)
	}
	if cs.Hooks[3].Value != `"MATRIX"` {
		t.Fatalf("hook[3] memo value = %q, want %q", cs.Hooks[3].Value, `"MATRIX"`)
	}
	if !strings.HasPrefix(cs.Hooks[5].Value, "active") {
		t.Fatalf("hook[5] effect value = %q, want active prefix", cs.Hooks[5].Value)
	}
}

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

func (m *mockServices) ActiveFocusID() string { return "" }

func (m *mockServices) SetFocus(string) {}

func (m *mockServices) MoveFocus(FocusDirection) bool { return false }

func (m *mockServices) SubscribeKey(string, bool, func(*layout.SyntheticKeyEvent)) Cleanup {
	return func() {}
}

func (m *mockServices) RegisterAnimation(func(time.Duration) bool) Cleanup { return func() {} }

func (m *mockServices) SpawnWorker(ctx context.Context, fn func(context.Context)) { go fn(ctx) }

func (m *mockServices) Clock() Clock { return m.clk }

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

func (m *mockServices) Quit() { m.quit.Store(true) }

// trackingServices counts the workers that are still running.
type trackingServices struct {
	*mockServices
	running atomic.Int32
}

func (s *trackingServices) SpawnWorker(ctx context.Context, fn func(context.Context)) {
	s.running.Add(1)
	go func() {
		defer s.running.Add(-1)
		fn(ctx)
	}()
}

// flood keeps ch saturated from several goroutines until stop is closed.
func flood(ch chan int, stop <-chan struct{}) *sync.WaitGroup {
	var wg sync.WaitGroup
	for p := 0; p < 16; p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 1; ; i++ {
				select {
				case ch <- i:
				case <-stop:
					return
				}
			}
		}()
	}
	return &wg
}

// A producer that never lets the channel run dry must not keep UseStream draining forever:
// values still have to reach the component, and unmounting still has to end the worker.
func TestUseStreamSurvivesProducerThatNeverPauses(t *testing.T) {
	svc := &trackingServices{mockServices: newMockServices(NewFakeClock(time.Time{}), 80, 24)}
	rec := NewReconciler(nil, svc)
	ch := make(chan int, 4096)
	stop := make(chan struct{})
	wg := flood(ch, stop)
	defer func() { close(stop); wg.Wait() }()

	var setShow func(bool)
	reader := func(c *Ctx) vdom.Node {
		v, ok := UseStream(c, ch)
		return vdom.Text(fmt.Sprintf("%d/%v", v, ok), vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		show, set := UseState(c, true)
		setShow = set
		if !show {
			return nil
		}
		return FC0(reader)
	}
	rec.Render(FC0(app))

	deadline := time.Now().Add(5 * time.Second)
	for {
		rec.PerformWork(0)
		rec.FlushPassiveEffects()
		if texts := hostTexts(rec.Container()); len(texts) == 1 && texts[0] != "0/false" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no value reached the component while the producer kept the channel full")
		}
		time.Sleep(time.Millisecond)
	}

	setShow(false)
	deadline = time.Now().Add(5 * time.Second)
	for svc.running.Load() != 0 {
		rec.PerformWork(0)
		rec.FlushPassiveEffects()
		if time.Now().After(deadline) {
			t.Fatalf("the stream worker is still running after unmount (%d workers)", svc.running.Load())
		}
		time.Sleep(time.Millisecond)
	}
}

// settle drives the reconciler until it reports no pending work, failing the test if it never
// goes idle (a reconciler that cannot go idle keeps the frame loop spinning forever).
func settle(t *testing.T, r *Reconciler) {
	t.Helper()
	for i := 0; i < 64; i++ {
		r.PerformWork(10 * time.Millisecond)
		r.FlushPassiveEffects()
		if !r.HasPendingWork() {
			return
		}
	}
	t.Fatalf("reconciler never went idle: work is still pending after 64 passes")
}

func hostTexts(n *layout.Node) []string {
	var out []string
	var walk func(*layout.Node)
	walk = func(n *layout.Node) {
		if n == nil {
			return
		}
		if n.Kind == layout.KindText {
			out = append(out, n.Text)
		}
		for _, ch := range n.Children {
			walk(ch)
		}
	}
	walk(n)
	return out
}

func waitSettled(t *testing.T, r *Reconciler, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		for i := 0; i < 8; i++ {
			r.PerformWork(10 * time.Millisecond)
			r.FlushPassiveEffects()
		}
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("condition not reached; host texts: %v", hostTexts(r.Container()))
		}
		time.Sleep(time.Millisecond)
	}
}

// Dependency and Memo prop comparison must never panic, whatever the values hold.
func TestDepsWithUncomparableDynamicValuesDoNotPanic(t *testing.T) {
	type holder struct{ V any }
	rec := NewReconciler(nil, nil)
	var bump func()
	var effects atomic.Int32

	memoChild := func(c *Ctx, p holder) vdom.Node { return vdom.Text("memo", vdom.HostProps{}) }
	app := func(c *Ctx) vdom.Node {
		n, set := UseState(c, 0)
		bump = func() { set(n + 1) }
		UseEffect(c, func() Cleanup { effects.Add(1); return nil }, holder{V: []int{1, 2}})
		return vdom.Box(vdom.HostProps{}, Memo(memoChild, holder{V: map[string]int{"a": 1}}, nil))
	}
	rec.Render(FC0(app))
	settle(t, rec)
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("comparison panicked: %v", r)
		}
	}()
	bump()
	settle(t, rec)
	if effects.Load() != 1 {
		t.Fatalf("effect with deep-equal deps re-ran: %d", effects.Load())
	}
}
