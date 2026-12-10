package fiber

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/internal/vdom"
)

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

// A state update that lands on a component inside a hidden Activity must be applied in the
// background and then leave the reconciler idle.
func TestHiddenActivityStateUpdateSettles(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var setN func(int)
	var setMode func(vdom.ActivityMode)

	child := func(c *Ctx) vdom.Node {
		n, set := UseState(c, 0)
		setN = set
		return vdom.Text(fmt.Sprintf("n=%d", n), vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		mode, sm := UseState(c, vdom.ActivityVisible)
		setMode = sm
		return vdom.Box(vdom.HostProps{}, vdom.Activity(mode, FC0(child)))
	}

	rec.Render(FC0(app))
	settle(t, rec)
	setMode(vdom.ActivityHidden)
	settle(t, rec)

	setN(5)
	settle(t, rec)

	setMode(vdom.ActivityVisible)
	settle(t, rec)
	if got := hostTexts(rec.Container()); len(got) != 1 || got[0] != "n=5" {
		t.Fatalf("hidden update lost on reveal: got %v, want [n=5]", got)
	}
}

// A context change that reaches a consumer inside a hidden Activity must likewise settle.
func TestHiddenActivityContextChangeSettles(t *testing.T) {
	rec := NewReconciler(nil, nil)
	key := vdom.NewContext("test-ctx", "a")
	var setVal func(string)
	var setMode func(vdom.ActivityMode)

	consumer := func(c *Ctx) vdom.Node {
		return vdom.Text("v="+UseContext(c, key), vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		v, sv := UseState(c, "a")
		setVal = sv
		mode, sm := UseState(c, vdom.ActivityHidden)
		setMode = sm
		return vdom.Provider(key, v, vdom.Activity(mode, Memo(func(c *Ctx, _ int) vdom.Node {
			return FC0(consumer)
		}, 0, nil)))
	}

	rec.Render(FC0(app))
	settle(t, rec)
	setVal("b")
	settle(t, rec)
	setMode(vdom.ActivityVisible)
	settle(t, rec)
	if got := hostTexts(rec.Container()); len(got) != 1 || got[0] != "v=b" {
		t.Fatalf("hidden context update lost on reveal: got %v, want [v=b]", got)
	}
}

// Every update made inside one StartTransition call must commit together: the screen may never
// show a state where only some of them have been applied.
func TestTransitionUpdatesCommitAtomically(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var setA, setB func(int)

	app := func(c *Ctx) vdom.Node {
		a, sa := UseState(c, 0)
		b, sb := UseState(c, 0)
		setA, setB = sa, sb
		return vdom.Text(fmt.Sprintf("a=%d b=%d", a, b), vdom.HostProps{})
	}
	rec.Render(FC0(app))
	settle(t, rec)

	rec.StartTransition(func() {
		setA(1)
		setB(1)
	})
	for i := 0; i < 32 && rec.HasPendingWork(); i++ {
		if committed, _ := rec.PerformWork(10 * time.Millisecond); committed {
			got := hostTexts(rec.Container())[0]
			if got != "a=0 b=0" && got != "a=1 b=1" {
				t.Fatalf("transition tore across commits: screen showed %q", got)
			}
		}
	}
	if got := hostTexts(rec.Container())[0]; got != "a=1 b=1" {
		t.Fatalf("transition did not finish: %q", got)
	}
}

// useTransition: isPending must drop back to false in the very commit that shows the new state.
func TestUseTransitionPendingFlipsWithResult(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var start func(func())
	var setV func(int)

	app := func(c *Ctx) vdom.Node {
		pending, st := UseTransition(c)
		v, sv := UseState(c, 0)
		start, setV = st, sv
		return vdom.Text(fmt.Sprintf("pending=%v v=%d", pending, v), vdom.HostProps{})
	}
	rec.Render(FC0(app))
	settle(t, rec)

	start(func() { setV(1) })
	seen := map[string]bool{}
	for i := 0; i < 32 && rec.HasPendingWork(); i++ {
		if committed, _ := rec.PerformWork(10 * time.Millisecond); committed {
			seen[hostTexts(rec.Container())[0]] = true
		}
	}
	for s := range seen {
		if s != "pending=true v=0" && s != "pending=false v=1" {
			t.Fatalf("useTransition tore: screen showed %q (all states seen: %v)", s, seen)
		}
	}
	if !seen["pending=false v=1"] {
		t.Fatalf("transition never finished: %v", seen)
	}
}

// Functional updates must be applied in the order they were dispatched even when they carry
// different priorities (React rebases skipped updates): "A" then "B" must end as "AB".
func TestMixedPriorityUpdatesKeepDispatchOrder(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var set func(func(string) string)

	app := func(c *Ctx) vdom.Node {
		s, st := UseStateFunc(c, "")
		set = st
		return vdom.Text("s="+s, vdom.HostProps{})
	}
	rec.Render(FC0(app))
	settle(t, rec)

	rec.StartTransition(func() {
		set(func(p string) string { return p + "A" })
	})
	rec.RunWithUrgentLane(func() {
		set(func(p string) string { return p + "B" })
	})

	// The urgent update commits first on its own...
	if committed, _ := rec.PerformWork(10 * time.Millisecond); !committed {
		t.Fatalf("urgent update did not commit")
	}
	if got := hostTexts(rec.Container())[0]; got != "s=B" {
		t.Fatalf("urgent commit: got %q, want s=B", got)
	}
	// ...and the transition is then rebased underneath it.
	settle(t, rec)
	if got := hostTexts(rec.Container())[0]; got != "s=AB" {
		t.Fatalf("final state: got %q, want s=AB (dispatch order)", got)
	}
}

// `cond ? <A/> : null` followed by a sibling: the sibling keeps its state when the conditional
// child appears and disappears, because a nil child still occupies its slot.
func TestConditionalNilChildKeepsSiblingState(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var setShow func(bool)
	var inc func()

	banner := func(c *Ctx) vdom.Node { return vdom.Text("banner", vdom.HostProps{}) }
	counter := func(c *Ctx) vdom.Node {
		n, set := UseState(c, 0)
		inc = func() { set(n + 1) }
		return vdom.Text(fmt.Sprintf("count=%d", n), vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		show, ss := UseState(c, false)
		setShow = ss
		var b vdom.Node
		if show {
			b = FC0(banner)
		}
		return vdom.Box(vdom.HostProps{}, b, FC0(counter))
	}
	rec.Render(FC0(app))
	settle(t, rec)
	inc()
	settle(t, rec)
	inc()
	settle(t, rec)

	setShow(true)
	settle(t, rec)
	if got := hostTexts(rec.Container()); len(got) != 2 || got[0] != "banner" || got[1] != "count=2" {
		t.Fatalf("after showing conditional sibling: got %v, want [banner count=2]", got)
	}
	setShow(false)
	settle(t, rec)
	if got := hostTexts(rec.Container()); len(got) != 1 || got[0] != "count=2" {
		t.Fatalf("after hiding conditional sibling: got %v, want [count=2]", got)
	}
}

// Same slot rule with two instances of one component type: state must not migrate from the
// second input to the conditionally rendered first one.
func TestConditionalNilChildDoesNotStealSiblingState(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var setShow func(bool)
	setters := map[string]func(string){}

	field := func(c *Ctx, name string) vdom.Node {
		v, set := UseState(c, "")
		setters[name] = set
		return vdom.Text(name+"="+v, vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		show, ss := UseState(c, false)
		setShow = ss
		var first vdom.Node
		if show {
			first = FC(field, "first")
		}
		return vdom.Box(vdom.HostProps{}, first, FC(field, "second"))
	}
	rec.Render(FC0(app))
	settle(t, rec)
	setters["second"]("typed")
	settle(t, rec)

	setShow(true)
	settle(t, rec)
	got := hostTexts(rec.Container())
	if len(got) != 2 || got[0] != "first=" || got[1] != "second=typed" {
		t.Fatalf("state migrated between siblings: got %v, want [first= second=typed]", got)
	}
}

type testPending[T any] struct {
	res     *Resource[T]
	release chan struct{}
}

func newTestPending[T any](v T) *testPending[T] {
	p := &testPending[T]{release: make(chan struct{})}
	p.res = NewResource(context.Background(), func(context.Context) (T, error) {
		<-p.release
		return v, nil
	})
	return p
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

// When already-visible content suspends again, React hides it and shows the fallback but keeps
// the state of everything inside the boundary. A stateful sibling must survive the round trip.
func TestSuspenseResuspendKeepsStateInsideBoundary(t *testing.T) {
	rec := NewReconciler(nil, nil)
	ready := NewResource(context.Background(), func(context.Context) (string, error) { return "one", nil })
	waitSettled(t, rec, func() bool { _, _, ok := ready.Read(); return ok })

	var setRes func(*Resource[string])
	var inc func()
	var mounts, unmounts atomic.Int32

	counter := func(c *Ctx) vdom.Node {
		n, set := UseState(c, 0)
		inc = func() { set(n + 1) }
		UseEffect(c, func() Cleanup {
			mounts.Add(1)
			return func() { unmounts.Add(1) }
		}, OnMount)
		return vdom.Text(fmt.Sprintf("count=%d", n), vdom.HostProps{})
	}
	reader := func(c *Ctx, res *Resource[string]) vdom.Node {
		v, _ := UseResource(c, res)
		return vdom.Text("data="+v, vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		res, sr := UseState(c, ready)
		setRes = sr
		return vdom.Suspense(vdom.Text("loading", vdom.HostProps{}), FC0(counter), FC(reader, res))
	}
	rec.Render(FC0(app))
	settle(t, rec)
	inc()
	settle(t, rec)
	inc()
	settle(t, rec)
	if got := hostTexts(rec.Container()); len(got) != 2 || got[0] != "count=2" || got[1] != "data=one" {
		t.Fatalf("setup: got %v", got)
	}

	next := newTestPending("two")
	setRes(next.res)
	settle(t, rec)
	if got := hostTexts(rec.Container()); len(got) != 1 || got[0] != "loading" {
		t.Fatalf("while suspended: got %v, want [loading]", got)
	}

	close(next.release)
	waitSettled(t, rec, func() bool {
		got := hostTexts(rec.Container())
		return len(got) == 2 && got[1] == "data=two"
	})
	if got := hostTexts(rec.Container()); got[0] != "count=2" {
		t.Fatalf("state inside the Suspense boundary was destroyed by re-suspending: got %v, want count=2", got)
	}
}

// A component that suspends with no Suspense boundary above it must still render once the
// resource resolves.
func TestUseResourceWithoutBoundaryWakesOnResolve(t *testing.T) {
	rec := NewReconciler(nil, nil)
	p := newTestPending("ready")
	reader := func(c *Ctx) vdom.Node {
		v, _ := UseResource(c, p.res)
		return vdom.Text("data="+v, vdom.HostProps{})
	}
	rec.Render(FC0(reader))
	settle(t, rec)
	close(p.release)
	waitSettled(t, rec, func() bool {
		got := hostTexts(rec.Container())
		return len(got) == 1 && got[0] == "data=ready"
	})
}

// Setting state to the value it already has must not re-render the component's children.
func TestSameValueSetStateBailsOut(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var set func(int)
	var parentRenders, childRenders atomic.Int32

	child := func(c *Ctx) vdom.Node {
		childRenders.Add(1)
		return vdom.Text("child", vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		parentRenders.Add(1)
		v, sv := UseState(c, 7)
		set = sv
		return vdom.Box(vdom.HostProps{}, vdom.Text(fmt.Sprint(v), vdom.HostProps{}), FC0(child))
	}
	rec.Render(FC0(app))
	settle(t, rec)
	p0, c0 := parentRenders.Load(), childRenders.Load()

	for i := 0; i < 5; i++ {
		set(7)
		settle(t, rec)
	}
	if got := childRenders.Load() - c0; got != 0 {
		t.Fatalf("child re-rendered %d times for 5 no-op setState calls (parent re-rendered %d times)", got, parentRenders.Load()-p0)
	}
	if got := parentRenders.Load() - p0; got != 0 {
		t.Fatalf("parent re-rendered %d times for 5 no-op setState calls on an idle queue", got)
	}

	// A real change still renders.
	set(8)
	settle(t, rec)
	if got := hostTexts(rec.Container())[0]; got != "8" {
		t.Fatalf("real update lost: %q", got)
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

// Host nodes that only carry event handlers must not be invalidated when their parent
// re-renders with identical visual props: closures are refreshed, layout stays cached.
func TestHandlerOnlyRerenderKeepsLayoutClean(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var bump func()
	var clicked atomic.Int32

	app := func(c *Ctx) vdom.Node {
		n, set := UseState(c, 0)
		bump = func() { set(n + 1) }
		gen := n
		return vdom.Box(vdom.HostProps{},
			vdom.Box(vdom.HostProps{
				TestID: "button",
				Handlers: layout.EventHandlers{OnClick: func(*layout.SyntheticMouseEvent) {
					clicked.Store(int32(gen))
				}},
			}, vdom.Text("press", vdom.HostProps{})),
		)
	}
	rec.Render(FC0(app))
	settle(t, rec)
	root := rec.Container()
	layout.ComputeLayout(root, 40, 10)
	button := root.Children[0].Children[0]
	if button.Dirty {
		t.Fatalf("setup: button still dirty after layout")
	}

	bump()
	settle(t, rec)
	if button.Dirty {
		t.Fatalf("re-render with identical visual props marked a handler-bearing node dirty (layout cache defeated)")
	}
	button.Handlers.OnClick(&layout.SyntheticMouseEvent{})
	if clicked.Load() != 1 {
		t.Fatalf("handler closure was not refreshed: saw generation %d, want 1", clicked.Load())
	}
}

// Once a host node has been updated, later commits that do not touch it must leave it alone.
func TestUnrelatedCommitDoesNotRedirtyOldUpdates(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var setLabel func(string)
	var setOther func(int)

	label := func(c *Ctx) vdom.Node {
		s, set := UseState(c, "a")
		setLabel = set
		return vdom.Box(vdom.HostProps{}, vdom.Text(s, vdom.HostProps{}))
	}
	other := func(c *Ctx) vdom.Node {
		n, set := UseState(c, 0)
		setOther = set
		return vdom.Text(fmt.Sprintf("other=%d", n), vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		return vdom.Box(vdom.HostProps{},
			vdom.Box(vdom.HostProps{}, vdom.Box(vdom.HostProps{}, FC0(label))),
			FC0(other),
		)
	}
	rec.Render(FC0(app))
	settle(t, rec)
	root := rec.Container()

	setLabel("b")
	settle(t, rec)
	layout.ComputeLayout(root, 40, 10)
	labelText := root.Children[0].Children[0].Children[0].Children[0].Children[0]
	if labelText.Text != "b" || labelText.Dirty {
		t.Fatalf("setup: text=%q dirty=%v", labelText.Text, labelText.Dirty)
	}

	for i := 1; i <= 3; i++ {
		setOther(i)
		settle(t, rec)
		if labelText.Dirty {
			t.Fatalf("commit %d for an unrelated component re-dirtied a node whose update was already committed", i)
		}
		layout.ComputeLayout(root, 40, 10)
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

// UseWindowSize must not miss a resize that lands between the render and the (post-paint)
// passive effect that subscribes to size changes.
func TestUseWindowSizeSeesResizeBeforeSubscribe(t *testing.T) {
	svc := newMockServices(NewFakeClock(time.Time{}), 80, 24)
	rec := NewReconciler(nil, svc)
	app := func(c *Ctx) vdom.Node {
		sz := UseWindowSize(c)
		return vdom.Text(fmt.Sprintf("%dx%d", sz.W, sz.H), vdom.HostProps{})
	}
	rec.Render(FC0(app))
	rec.PerformWork(10 * time.Millisecond) // rendered + committed at 80x24, passive effects not flushed yet
	svc.setSize(120, 40)                   // resize lands before the subscription exists
	settle(t, rec)
	if got := hostTexts(rec.Container())[0]; got != "120x40" {
		t.Fatalf("resize before subscription was missed: showing %q, want 120x40", got)
	}
}

// A burst of transitions is rendered as one batch against the latest state, not as one stale
// render pass per transition.
func TestBurstOfTransitionsRendersOnce(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var set func(int)
	var renders atomic.Int32
	app := func(c *Ctx) vdom.Node {
		v, sv := UseState(c, 0)
		set = sv
		renders.Add(1)
		return vdom.Text(fmt.Sprintf("v=%d", v), vdom.HostProps{})
	}
	rec.Render(FC0(app))
	settle(t, rec)
	before := renders.Load()

	for i := 1; i <= 3; i++ {
		v := i
		rec.StartTransition(func() { set(v) })
	}
	commits := 0
	for i := 0; i < 32 && rec.HasPendingWork(); i++ {
		if committed, _ := rec.PerformWork(10 * time.Millisecond); committed {
			commits++
		}
	}
	if got := hostTexts(rec.Container())[0]; got != "v=3" {
		t.Fatalf("final state %q, want v=3", got)
	}
	if got := renders.Load() - before; got != 1 || commits != 1 {
		t.Fatalf("3 queued transitions took %d renders and %d commits, want 1 and 1", got, commits)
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

// useReducer: dispatch is stable and always applies the reducer of the latest render.
func TestReducerDispatchStableAndUsesLatestReducer(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var dispatches []func(int)
	var setStep func(int)
	app := func(c *Ctx) vdom.Node {
		step, ss := UseState(c, 1)
		setStep = ss
		total, dispatch := UseReducer(c, func(s, a int) int { return s + a*step }, 0)
		dispatches = append(dispatches, dispatch)
		return vdom.Text(fmt.Sprintf("total=%d", total), vdom.HostProps{})
	}
	rec.Render(FC0(app))
	settle(t, rec)
	dispatches[0](1)
	settle(t, rec)
	setStep(10)
	settle(t, rec)
	dispatches[0](1) // the very first dispatch function, after the reducer changed
	settle(t, rec)
	if got := hostTexts(rec.Container())[0]; got != "total=11" {
		t.Fatalf("stale reducer applied: %q, want total=11", got)
	}
	for i := 1; i < len(dispatches); i++ {
		if !valuesEqual(dispatches[0], dispatches[i]) {
			t.Fatalf("dispatch identity changed on render %d", i)
		}
	}
}

// A transition that suspends must keep the content that is already on screen instead of
// replacing it with the fallback, and report isPending until the new content is ready.
func TestTransitionSuspendKeepsVisibleContent(t *testing.T) {
	rec := NewReconciler(nil, nil)
	ready := NewResource(context.Background(), func(context.Context) (string, error) { return "one", nil })
	waitSettled(t, rec, func() bool { _, _, ok := ready.Read(); return ok })

	var setRes func(*Resource[string])
	var start func(func())
	reader := func(c *Ctx, res *Resource[string]) vdom.Node {
		v, _ := UseResource(c, res)
		return vdom.Text("data="+v, vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		res, sr := UseState(c, ready)
		pending, st := UseTransition(c)
		setRes, start = sr, st
		return vdom.Box(vdom.HostProps{},
			vdom.Text(fmt.Sprintf("pending=%v", pending), vdom.HostProps{}),
			vdom.Suspense(vdom.Text("loading", vdom.HostProps{}), FC(reader, res)),
		)
	}
	rec.Render(FC0(app))
	settle(t, rec)

	next := newTestPending("two")
	start(func() { setRes(next.res) })
	settle(t, rec) // must go idle while the transition waits for data
	got := hostTexts(rec.Container())
	if len(got) != 2 || got[0] != "pending=true" || got[1] != "data=one" {
		t.Fatalf("transition replaced visible content while loading: %v, want [pending=true data=one]", got)
	}

	close(next.release)
	waitSettled(t, rec, func() bool {
		got := hostTexts(rec.Container())
		return len(got) == 2 && got[0] == "pending=false" && got[1] == "data=two"
	})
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

// A Portal's z-order and focus trap are applied when a render commits, not while it renders.
func TestPortalPropsAppliedAtCommitOnly(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var setZ func(int)
	app := func(c *Ctx) vdom.Node {
		z, sz := UseState(c, 10)
		setZ = sz
		return vdom.Box(vdom.HostProps{},
			vdom.Portal(vdom.PortalProps{ZIndex: z}, vdom.Text("overlay", vdom.HostProps{})),
			vdom.Text("rendered after the portal", vdom.HostProps{}),
		)
	}
	rec.Render(FC0(app))
	settle(t, rec)
	portal := rec.Portals()[0]
	if portal.Style.ZIndex != 10 {
		t.Fatalf("setup: z=%d", portal.Style.ZIndex)
	}

	rec.StartTransition(func() { setZ(50) })
	// Step through the transition render one unit of work at a time (a slice far shorter than
	// a unit still makes progress, one unit per call) and watch the live node until it commits.
	for i := 0; i < 64; i++ {
		if committed, _ := rec.PerformWork(time.Nanosecond); committed {
			break
		}
		if portal.Style.ZIndex != 10 {
			t.Fatalf("uncommitted render changed the live portal's z-index to %d", portal.Style.ZIndex)
		}
	}
	settle(t, rec)
	if portal.Style.ZIndex != 50 {
		t.Fatalf("committed z-index = %d, want 50", portal.Style.ZIndex)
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

// A time slice shorter than one unit of work must still move a concurrent render forward;
// otherwise a small slice (or a slow component) leaves the transition stuck until its lane
// expires.
func TestTinyTimeSliceStillMakesProgress(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var set func(int)
	app := func(c *Ctx) vdom.Node {
		v, sv := UseState(c, 0)
		set = sv
		return vdom.Box(vdom.HostProps{}, vdom.Text(fmt.Sprintf("v=%d", v), vdom.HostProps{}))
	}
	rec.Render(FC0(app))
	settle(t, rec)

	rec.StartTransition(func() { set(1) })
	for i := 0; i < 1000 && rec.HasPendingWork(); i++ {
		rec.PerformWork(time.Nanosecond)
	}
	if got := hostTexts(rec.Container())[0]; got != "v=1" {
		t.Fatalf("1000 short slices never finished a 4-fiber render: screen %q", got)
	}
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

// useSyncExternalStore: when the store changes while a time-sliced render is mounting several
// readers, the ones rendered before the change hold a stale snapshot. That mismatch has to be
// corrected urgently - before the commit is painted - or the screen shows two different
// versions of one store side by side.
func TestExternalStoreTearIsCorrectedBeforePaint(t *testing.T) {
	rec := NewReconciler(nil, nil)
	store := newExternalStore("v1")
	var setShow func(bool)
	var firstRendered atomic.Bool

	reader := func(c *Ctx, name string) vdom.Node {
		v := UseSyncExternalStore(c, store.Subscribe, store.Get)
		if name == "a" {
			firstRendered.Store(true)
		}
		return vdom.Text(name+"="+v, vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		show, ss := UseState(c, false)
		setShow = ss
		if !show {
			return vdom.Box(vdom.HostProps{})
		}
		return vdom.Box(vdom.HostProps{}, FC(reader, "a"), FC(reader, "b"))
	}
	rec.Render(FC0(app))
	settle(t, rec)

	rec.StartTransition(func() { setShow(true) })
	mutated := false
	for i := 0; i < 64; i++ {
		committed, _ := rec.PerformWork(time.Nanosecond) // one unit of work per call
		if firstRendered.Load() && !mutated {
			store.Set("v2") // lands after "a" rendered, before "b" does
			mutated = true
		}
		if committed {
			break
		}
	}
	if !mutated {
		t.Fatalf("setup: store was never mutated mid-render")
	}
	got := hostTexts(rec.Container())
	if len(got) != 2 {
		t.Fatalf("setup: readers not mounted: %v", got)
	}
	if got[0] != "a=v2" || got[1] != "b=v2" {
		// The commit is torn; the fix-up must already be scheduled as urgent work, which a
		// frame loop renders before it paints.
		if !rec.HasPendingUrgentWork() {
			t.Fatalf("torn commit %v would be painted: the correction is not scheduled urgently", got)
		}
		rec.PerformWork(10 * time.Millisecond)
		got = hostTexts(rec.Container())
	}
	if got[0] != "a=v2" || got[1] != "b=v2" {
		t.Fatalf("store readers disagree after the urgent pass: %v", got)
	}
}
