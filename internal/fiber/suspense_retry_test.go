package fiber

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/vdom"
)

// A transition that suspended on visible content is parked until its data arrives. An urgent
// update that removes the content it was waiting for must let the transition render: nothing
// suspends any more, and the resource it waited on may never resolve.
func TestSuspendedTransitionRetriedAfterUrgentUpdate(t *testing.T) {
	rec := NewReconciler(nil, nil)
	ready := NewResource(context.Background(), func(context.Context) (string, error) { return "one", nil })
	waitSettled(t, rec, func() bool { _, _, ok := ready.Read(); return ok })

	never := newTestPending("never") // never released
	defer close(never.release)

	var setRes func(*Resource[string])
	var setShow func(bool)
	var start func(func())
	reader := func(c *Ctx, res *Resource[string]) vdom.Node {
		v, _ := UseResource(c, res)
		return vdom.Text("data="+v, vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		res, sr := UseState(c, ready)
		show, ss := UseState(c, true)
		pending, st := UseTransition(c)
		setRes, setShow, start = sr, ss, st
		var body vdom.Node = vdom.Text("no reader", vdom.HostProps{})
		if show {
			body = vdom.Suspense(vdom.Text("loading", vdom.HostProps{}), FC(reader, res))
		}
		return vdom.Box(vdom.HostProps{},
			vdom.Text(fmt.Sprintf("pending=%v", pending), vdom.HostProps{}),
			body,
		)
	}
	rec.Render(FC0(app))
	settle(t, rec)

	start(func() { setRes(never.res) })
	settle(t, rec)
	if got := hostTexts(rec.Container()); len(got) != 2 || got[0] != "pending=true" || got[1] != "data=one" {
		t.Fatalf("setup: %v", got)
	}

	// Urgent update: the reader goes away. The parked transition no longer suspends.
	rec.RunWithUrgentLane(func() { setShow(false) })
	settle(t, rec)
	got := hostTexts(rec.Container())
	if len(got) != 2 || got[0] != "pending=false" || got[1] != "no reader" {
		t.Fatalf("transition stayed parked after the content it waited for was removed: %v, want [pending=false no reader]", got)
	}
}

// An update inside a Suspense boundary that is showing its fallback must retry the content
// (React's attemptEarlyBailoutIfNoUpdate): here a context change that reaches the suspended
// consumer through a Memo boundary switches it to data that is already available.
func TestUpdateInsideSuspendedBoundaryRetriesContent(t *testing.T) {
	rec := NewReconciler(nil, nil)
	key := vdom.NewContext("query", "a")
	readyA := NewResource(context.Background(), func(context.Context) (string, error) { return "A", nil })
	readyC := NewResource(context.Background(), func(context.Context) (string, error) { return "C", nil })
	waitSettled(t, rec, func() bool {
		_, _, a := readyA.Read()
		_, _, c := readyC.Read()
		return a && c
	})
	never := newTestPending("B")
	defer close(never.release)
	resources := map[string]*Resource[string]{"a": readyA, "b": never.res, "c": readyC}

	var setQ func(string)
	results := func(c *Ctx) vdom.Node {
		q := UseContext(c, key)
		v, _ := UseResource(c, resources[q])
		return vdom.Text("data="+v, vdom.HostProps{})
	}
	panel := func(c *Ctx, _ int) vdom.Node {
		return vdom.Suspense(vdom.Text("loading", vdom.HostProps{}), FC0(results))
	}
	app := func(c *Ctx) vdom.Node {
		q, sq := UseState(c, "a")
		setQ = sq
		return vdom.Provider(key, q, Memo(panel, 0, nil))
	}
	rec.Render(FC0(app))
	settle(t, rec)
	if got := hostTexts(rec.Container()); len(got) != 1 || got[0] != "data=A" {
		t.Fatalf("setup: %v", got)
	}
	setQ("b")
	settle(t, rec)
	if got := hostTexts(rec.Container()); len(got) != 1 || got[0] != "loading" {
		t.Fatalf("while suspended: %v", got)
	}
	setQ("c")
	settle(t, rec)
	if got := hostTexts(rec.Container()); len(got) != 1 || got[0] != "data=C" {
		t.Fatalf("update inside the suspended boundary was not rendered: %v, want [data=C]", got)
	}
}

// Same, with a state update made inside the suspended content.
func TestStateUpdateInsideSuspendedBoundaryRetriesContent(t *testing.T) {
	rec := NewReconciler(nil, nil)
	readyA := NewResource(context.Background(), func(context.Context) (string, error) { return "A", nil })
	waitSettled(t, rec, func() bool { _, _, ok := readyA.Read(); return ok })
	never := newTestPending("B")
	defer close(never.release)

	var setRes func(*Resource[string])
	reader := func(c *Ctx, res *Resource[string]) vdom.Node {
		v, _ := UseResource(c, res)
		return vdom.Text("data="+v, vdom.HostProps{})
	}
	holder := func(c *Ctx) vdom.Node {
		res, sr := UseState(c, readyA)
		setRes = sr
		return FC(reader, res)
	}
	app := func(c *Ctx) vdom.Node {
		return vdom.Suspense(vdom.Text("loading", vdom.HostProps{}), FC0(holder))
	}
	rec.Render(FC0(app))
	settle(t, rec)
	setRes(never.res)
	settle(t, rec)
	if got := hostTexts(rec.Container()); len(got) != 1 || got[0] != "loading" {
		t.Fatalf("while suspended: %v", got)
	}
	setRes(readyA)
	settle(t, rec)
	if got := hostTexts(rec.Container()); len(got) != 1 || got[0] != "data=A" {
		t.Fatalf("state update inside the suspended boundary was not rendered: %v, want [data=A]", got)
	}
}

// useReducer applies queued actions with the reducer of the render that processes them, so an
// action dispatched together with the state change its reducer closes over sees that change.
func TestReducerUsesReducerOfProcessingRender(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var setStep func(int)
	var dispatch func(int)
	app := func(c *Ctx) vdom.Node {
		step, ss := UseState(c, 1)
		total, d := UseReducer(c, func(s, a int) int { return s + a*step }, 0)
		setStep, dispatch = ss, d
		return vdom.Text(fmt.Sprintf("total=%d", total), vdom.HostProps{})
	}
	rec.Render(FC0(app))
	settle(t, rec)
	setStep(10)
	dispatch(1)
	settle(t, rec)
	if got := hostTexts(rec.Container())[0]; got != "total=10" {
		t.Fatalf("action applied with the previous render's reducer: %q, want total=10", got)
	}
}

// Setting a float state to negative zero is a change that shows on screen.
func TestNegativeZeroStateUpdateNotDropped(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var set func(float64)
	type pt struct{ X float64 }
	var setP func(pt)
	app := func(c *Ctx) vdom.Node {
		v, sv := UseState(c, 0.0)
		p, sp := UseState(c, pt{})
		set, setP = sv, sp
		return vdom.Text(fmt.Sprint(v, p.X), vdom.HostProps{})
	}
	rec.Render(FC0(app))
	settle(t, rec)
	negZero := math.Copysign(0, -1)
	set(negZero)
	setP(pt{X: negZero})
	settle(t, rec)
	if got, want := hostTexts(rec.Container())[0], fmt.Sprint(negZero, negZero); got != want {
		t.Fatalf("setState(-0) was dropped as a no-op: screen %q, want %q", got, want)
	}
}

// A StartTransition that is parked because it suspended on visible content must stay entirely
// off screen. Revealing hidden content (here: a Suspense boundary whose data arrived) must not
// commit the part of the transition that happens to live inside that content.
func TestRevealDoesNotCommitHalfOfParkedTransition(t *testing.T) {
	rec := NewReconciler(nil, nil)
	ready := &Resource[string]{}
	resolveNow(ready)
	outerWait := &Resource[string]{}
	innerWait := &Resource[string]{}

	var setOuter, setInner func(*Resource[string])
	var bump func()
	reader := func(c *Ctx, res *Resource[string]) vdom.Node {
		v, _ := UseResource(c, res)
		return vdom.Text("data="+v, vdom.HostProps{})
	}
	counter := func(c *Ctx) vdom.Node {
		n, set := UseStateFunc(c, 0)
		bump = func() { set(func(p int) int { return p + 1 }) }
		return vdom.Text(fmt.Sprintf("count=%d", n), vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		outer, so := UseState(c, ready)
		inner, si := UseState(c, ready)
		setOuter, setInner = so, si
		return vdom.Suspense(vdom.Text("L1", vdom.HostProps{}),
			vdom.Suspense(vdom.Text("L2", vdom.HostProps{}), FC(reader, inner)),
			FC0(counter),
			FC(reader, outer),
		)
	}
	rec.Render(FC0(app))
	settle(t, rec)

	setOuter(outerWait) // urgent: the outer boundary shows its fallback
	settle(t, rec)
	if got := hostTexts(rec.Container()); len(got) != 1 || got[0] != "L1" {
		t.Fatalf("setup: %v", got)
	}
	// One transition: bump the counter inside the outer content, and switch the inner reader to
	// data that is not there yet. The inner boundary is showing content, so the transition is
	// parked as a whole.
	rec.StartTransition(func() {
		bump()
		setInner(innerWait)
	})
	settle(t, rec)

	resolveNow(outerWait) // the outer content is revealed again
	settle(t, rec)
	got := hostTexts(rec.Container())
	if len(got) != 3 || got[0] != "data=ok" && got[0] != "data=" || got[1] != "count=0" {
		t.Fatalf("revealing the outer content committed half of a parked transition: %v, want [data=<inner> count=0 data=ok]", got)
	}
}

// One StartTransition updates a component inside a Suspense boundary that shows its fallback
// and a component outside it. An unrelated update re-renders the boundary (it suspends again)
// before the transition renders. The transition must still be applied as a whole: when the
// boundary's data arrives, the content it reveals already carries its part of the transition,
// in the same commit as everything else on screen that the transition changed.
func TestTransitionInsideSuspendedBoundaryNotTornByReveal(t *testing.T) {
	rec := NewReconciler(nil, nil)
	ready := &Resource[string]{}
	resolveNow(ready)
	wait := &Resource[string]{}

	var setRes func(*Resource[string])
	var setTick func(func(int) int)
	var bumpIn, bumpOut func()
	counter := func(c *Ctx, name string) vdom.Node {
		n, set := UseStateFunc(c, 0)
		inc := func() { set(func(p int) int { return p + 1 }) }
		if name == "in" {
			bumpIn = inc
		} else {
			bumpOut = inc
		}
		return vdom.Text(fmt.Sprintf("%s=%d", name, n), vdom.HostProps{})
	}
	reader := func(c *Ctx, res *Resource[string]) vdom.Node {
		v, _ := UseResource(c, res)
		return vdom.Text("data="+v, vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		res, sr := UseState(c, ready)
		tick, st := UseStateFunc(c, 0)
		setRes, setTick = sr, st
		return vdom.Box(vdom.HostProps{},
			FC(counter, "out"),
			vdom.Suspense(vdom.Text("loading", vdom.HostProps{}),
				FC(counter, "in"),
				FC(reader, res),
				vdom.Text(fmt.Sprintf("tick=%d", tick), vdom.HostProps{}),
			),
		)
	}
	rec.Render(FC0(app))
	settle(t, rec)
	setRes(wait)
	settle(t, rec)

	rec.StartTransition(func() {
		bumpIn()
		bumpOut()
	})
	setTick(func(p int) int { return p + 1 }) // re-renders the boundary, which suspends again
	settle(t, rec)
	if got := hostTexts(rec.Container()); len(got) != 2 || got[0] != "out=1" || got[1] != "loading" {
		t.Fatalf("setup: %v", got)
	}

	resolveNow(wait)
	for i := 0; i < 16 && rec.HasPendingWork(); i++ {
		if committed, _ := rec.PerformWork(10 * time.Millisecond); committed {
			got := hostTexts(rec.Container())
			if len(got) == 4 && got[1] != "in=1" {
				t.Fatalf("revealed content is missing its part of a committed transition: %v (out=1 is already on screen)", got)
			}
		}
	}
	if got := hostTexts(rec.Container()); len(got) != 4 || got[1] != "in=1" {
		t.Fatalf("final: %v", got)
	}
}

// Transition lanes are recycled. A boundary that stayed suspended through several committed
// transitions remembers their lanes; a later, still parked transition that reuses one of those
// lanes must not be committed in part when the boundary is revealed.
func TestRevealIgnoresRecycledLaneOfParkedTransition(t *testing.T) {
	rec := NewReconciler(nil, nil)
	ready := &Resource[string]{}
	resolveNow(ready)
	outerWait := &Resource[string]{}
	innerWait := &Resource[string]{}

	var setOuter, setInner func(*Resource[string])
	var bump func()
	reader := func(c *Ctx, res *Resource[string]) vdom.Node {
		v, _ := UseResource(c, res)
		return vdom.Text("data="+v, vdom.HostProps{})
	}
	counter := func(c *Ctx) vdom.Node {
		n, set := UseStateFunc(c, 0)
		bump = func() { set(func(p int) int { return p + 1 }) }
		return vdom.Text(fmt.Sprintf("count=%d", n), vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		outer, so := UseState(c, ready)
		inner, si := UseState(c, ready)
		setOuter, setInner = so, si
		return vdom.Suspense(vdom.Text("L1", vdom.HostProps{}),
			FC0(counter),
			vdom.Suspense(vdom.Text("L2", vdom.HostProps{}), FC(reader, inner)),
			FC(reader, outer),
		)
	}
	rec.Render(FC0(app))
	settle(t, rec)
	setOuter(outerWait)
	settle(t, rec)
	for i := 0; i < 4; i++ { // four committed transitions, one per transition lane
		rec.StartTransition(bump)
		settle(t, rec)
	}
	// The fifth transition reuses the first lane. Its inner reader suspends under a boundary
	// that is showing content, so the transition is parked as a whole.
	rec.StartTransition(func() {
		bump()
		setInner(innerWait)
	})
	settle(t, rec)

	resolveNow(outerWait)
	settle(t, rec)
	got := hostTexts(rec.Container())
	if len(got) != 3 || got[0] != "count=4" {
		t.Fatalf("reveal committed part of a parked transition through a recycled lane: %v, want [count=4 data=ok data=ok]", got)
	}
}

// A time-sliced render that suspends unwinds to the Suspense boundary and may yield before the
// boundary re-renders with its fallback. Data arriving in that window wakes the boundary; the
// wake must not be swallowed by the fallback render, or the boundary shows its fallback forever.
func TestWakeDuringYieldedUnwindIsNotLost(t *testing.T) {
	rec := NewReconciler(nil, nil)
	ready := &Resource[string]{}
	resolveNow(ready)
	wait := &Resource[string]{}
	var setRes func(*Resource[string])
	reader := func(c *Ctx, res *Resource[string]) vdom.Node {
		v, _ := UseResource(c, res)
		return vdom.Text("data="+v, vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		res, sr := UseState(c, ready)
		setRes = sr
		return vdom.Suspense(vdom.Text("loading", vdom.HostProps{}), FC(reader, res))
	}
	rec.Render(FC0(app))
	settle(t, rec)

	setRes(wait) // DefaultLane: rendered in time slices
	resolved := false
	for i := 0; i < 64 && !resolved; i++ {
		rec.PerformWork(time.Nanosecond) // one unit of work per call
		wait.mu.Lock()
		subscribed := len(wait.listeners) > 0
		wait.mu.Unlock()
		if subscribed {
			resolveNow(wait) // the data arrives while the pass is paused after unwinding
			resolved = true
		}
	}
	if !resolved {
		t.Fatalf("setup: the reader never suspended")
	}
	settle(t, rec)
	if got := hostTexts(rec.Container()); len(got) != 1 || got[0] != "data=ok" {
		t.Fatalf("wake was lost: boundary still shows %v, want [data=ok]", got)
	}
}

// A transition update inside a nested Suspense boundary that suspends again while its parent
// boundary is being revealed must still be rendered by its own transition pass (a retry), not be
// dropped until something else re-renders the boundary.
func TestTransitionInsideNestedSuspendedBoundaryIsRetried(t *testing.T) {
	rec := NewReconciler(nil, nil)
	ready := &Resource[string]{}
	resolveNow(ready)
	outerWait, innerWait := &Resource[string]{}, &Resource[string]{}

	var setOuter, setInner func(*Resource[string])
	var bump func()
	reader := func(c *Ctx, res *Resource[string]) vdom.Node {
		v, _ := UseResource(c, res)
		return vdom.Text("data="+v, vdom.HostProps{})
	}
	counter := func(c *Ctx) vdom.Node {
		n, set := UseStateFunc(c, 0)
		bump = func() { set(func(p int) int { return p + 1 }) }
		return vdom.Text(fmt.Sprintf("count=%d", n), vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		outer, so := UseState(c, ready)
		inner, si := UseState(c, ready)
		setOuter, setInner = so, si
		return vdom.Suspense(vdom.Text("L1", vdom.HostProps{}),
			vdom.Suspense(vdom.Text("L2", vdom.HostProps{}), FC0(counter), FC(reader, inner)),
			FC(reader, outer),
		)
	}
	rec.Render(FC0(app))
	settle(t, rec)

	setOuter(outerWait)
	setInner(innerWait)
	settle(t, rec) // the outer boundary falls back
	setOuter(ready)
	rec.StartTransition(bump)
	settle(t, rec) // the outer content is revealed; the inner boundary falls back
	if got := hostTexts(rec.Container()); len(got) != 2 || got[0] != "L2" {
		t.Fatalf("setup: %v", got)
	}
	rec.mu.Lock()
	pending := rec.root.pendingLanes
	rec.mu.Unlock()
	if pending != NoLanes {
		t.Fatalf("setup: reconciler not idle (%b)", pending)
	}

	setInner(ready) // the inner content is revealed
	for i := 0; i < 16 && rec.HasPendingWork(); i++ {
		if committed, _ := rec.PerformWork(10 * time.Millisecond); committed {
			if got := hostTexts(rec.Container()); len(got) == 3 && got[0] != "count=1" {
				t.Fatalf("the transition inside the inner boundary was never rendered on its own: revealed %v", got)
			}
		}
	}
	if got := hostTexts(rec.Container()); len(got) != 3 || got[0] != "count=1" {
		t.Fatalf("final: %v", got)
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
