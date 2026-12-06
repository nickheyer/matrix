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
	"github.com/nickheyer/matrix/vdom"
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

func TestKeyedReconciliationPreservesHookState(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var setOrder func([]string)
	incByKey := map[string]func(){}

	itemComp := func(c *Ctx, key string) vdom.Node {
		count, setCount := UseState(c, 0)
		incByKey[key] = func() { setCount(count + 1) }
		return vdom.Text(fmt.Sprintf("%s=%d", key, count), vdom.HostProps{})
	}

	app := func(c *Ctx) vdom.Node {
		order, setOrd := UseState(c, []string{"a", "b", "c"})
		setOrder = setOrd
		children := make([]vdom.Node, len(order))
		for i, k := range order {
			children[i] = FC(itemComp, k).WithKey(k)
		}
		return vdom.Box(vdom.HostProps{}, children...)
	}

	rec.Render(FC0(app))
	flushAll(rec)

	// Increment item "a" twice and "c" once.
	incByKey["a"]()
	flushAll(rec)
	incByKey["a"]()
	flushAll(rec)
	incByKey["c"]()
	flushAll(rec)

	// Reorder: ["c", "b", "a"] — state must travel with keys!
	setOrder([]string{"c", "b", "a"})
	flushAll(rec)

	box := rec.Root.Container.Children[0]
	got := []string{box.Children[0].Text, box.Children[1].Text, box.Children[2].Text}
	want := []string{"c=1", "b=0", "a=2"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("keyed reorder mismatch at %d: got %v, want %v", i, got, want)
		}
	}
}

func TestMemoBailoutSkipsUnchangedSubtree(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var childRenders atomic.Int32
	var setParentTick func(int)

	heavyChild := func(c *Ctx, label string) vdom.Node {
		childRenders.Add(1)
		return vdom.Text(label, vdom.HostProps{})
	}

	app := func(c *Ctx) vdom.Node {
		tick, setTick := UseState(c, 0)
		setParentTick = setTick
		return vdom.Box(
			vdom.HostProps{},
			vdom.Text(fmt.Sprintf("tick:%d", tick), vdom.HostProps{}),
			Memo(heavyChild, "static-prop", nil),
		)
	}

	rec.Render(FC0(app))
	flushAll(rec)
	if childRenders.Load() != 1 {
		t.Fatalf("expected 1 initial child render, got %d", childRenders.Load())
	}

	for i := 1; i <= 5; i++ {
		setParentTick(i)
		flushAll(rec)
	}
	if childRenders.Load() != 1 {
		t.Fatalf("expected Memo child to bail out (stay at 1 render), got %d", childRenders.Load())
	}
}

func TestEffectLifecycleAndCleanup(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var mounts, cleanups atomic.Int32
	var setShow func(bool)

	child := func(c *Ctx) vdom.Node {
		UseEffect(c, func() Cleanup {
			mounts.Add(1)
			return func() { cleanups.Add(1) }
		}, OnMount)
		return vdom.Text("alive", vdom.HostProps{})
	}

	app := func(c *Ctx) vdom.Node {
		show, setS := UseState(c, true)
		setShow = setS
		if !show {
			return vdom.Text("gone", vdom.HostProps{})
		}
		return FC0(child)
	}

	rec.Render(FC0(app))
	flushAll(rec)
	if mounts.Load() != 1 || cleanups.Load() != 0 {
		t.Fatalf("expected 1 mount / 0 cleanups, got %d / %d", mounts.Load(), cleanups.Load())
	}

	setShow(false)
	flushAll(rec)
	if cleanups.Load() != 1 {
		t.Fatalf("expected cleanup on unmount, got %d", cleanups.Load())
	}
}

func TestErrorBoundaryRecoversAndResets(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var setBoom func(bool)
	var resetBoundary func()

	bomb := func(c *Ctx, boom bool) vdom.Node {
		if boom {
			panic("kaboom in component")
		}
		return vdom.Text("safe", vdom.HostProps{})
	}

	app := func(c *Ctx) vdom.Node {
		b, setB := UseState(c, false)
		setBoom = setB
		return vdom.ErrorBoundary(
			vdom.ErrorBoundaryProps{
				Fallback: func(err error, _ string, reset func()) vdom.Node {
					resetBoundary = reset
					return vdom.Text("caught:"+err.Error(), vdom.HostProps{})
				},
			},
			FC(bomb, b),
		)
	}

	rec.Render(FC0(app))
	flushAll(rec)
	if rec.Root.Container.Children[0].Text != "safe" {
		t.Fatalf("expected safe, got %q", rec.Root.Container.Children[0].Text)
	}

	setBoom(true)
	flushAll(rec)
	if got := rec.Root.Container.Children[0].Text; got != "caught:kaboom in component" {
		t.Fatalf("expected error fallback, got %q", got)
	}

	setBoom(false)
	resetBoundary()
	flushAll(rec)
	if got := rec.Root.Container.Children[0].Text; got != "safe" {
		t.Fatalf("expected recovery back to safe, got %q", got)
	}
}

func TestSuspenseAndUseResource(t *testing.T) {
	rec := NewReconciler(nil, nil)
	gate := make(chan struct{})
	res := NewResource(context.Background(), func(_ context.Context) (string, error) {
		<-gate
		return "loaded-data", nil
	})

	reader := func(c *Ctx) vdom.Node {
		val, _ := UseResource(c, res)
		return vdom.Text(val, vdom.HostProps{})
	}

	app := func(c *Ctx) vdom.Node {
		return vdom.Suspense(
			vdom.Text("loading...", vdom.HostProps{}),
			FC0(reader),
		)
	}

	rec.Render(FC0(app))
	flushAll(rec)
	if got := rec.Root.Container.Children[0].Text; got != "loading..." {
		t.Fatalf("expected Suspense fallback, got %q", got)
	}

	// Resolve resource and wait for wake-up!
	close(gate)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if rec.HasPendingWork() {
			flushAll(rec)
			if rec.Root.Container.Children[0].Text == "loaded-data" {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("expected Suspense to resolve to loaded-data, got %q", rec.Root.Container.Children[0].Text)
}

func TestConcurrentTransitionYieldsToUrgentSyncLane(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var setUrgent func(string)
	var setHeavy func(int)

	heavyChild := func(c *Ctx, n int) vdom.Node {
		items := make([]vdom.Node, n)
		for i := 0; i < n; i++ {
			items[i] = vdom.Text(fmt.Sprintf("item-%d", i), vdom.HostProps{}).WithKey(fmt.Sprintf("k-%d", i))
		}
		return vdom.Box(vdom.HostProps{}, items...)
	}

	app := func(c *Ctx) vdom.Node {
		u, setU := UseState(c, "init")
		h, setH := UseState(c, 10)
		setUrgent = setU
		setHeavy = setH
		return vdom.Box(
			vdom.HostProps{},
			vdom.Text("urgent:"+u, vdom.HostProps{}),
			FC(heavyChild, h),
		)
	}

	rec.Render(FC0(app))
	flushAll(rec)

	// Schedule a large TransitionLane update and force yield mid-slice!
	rec.StartTransition(func() {
		setHeavy(500)
	})
	yieldedOnce := false
	rec.ShouldYield = func() bool {
		if !yieldedOnce {
			yieldedOnce = true
			// Simulate urgent SyncLane user keypress arriving mid-transition!
			rec.RunWithUrgentLane(func() {
				setUrgent("keypress!")
			})
			return true
		}
		return false
	}

	committed, more := rec.PerformWork(50 * time.Millisecond)
	if committed || !more {
		t.Fatalf("expected transition slice to yield cleanly (committed=%v, more=%v)", committed, more)
	}

	// Next PerformWork MUST immediately pick SyncLane and commit "urgent:keypress!" BEFORE finishing heavy 500!
	rec.ShouldYield = nil
	committed2, more2 := rec.PerformWork(50 * time.Millisecond)
	if !committed2 {
		t.Fatalf("expected SyncLane urgent update to commit immediately")
	}
	topText := rec.Root.Container.Children[0].Children[0].Text
	if topText != "urgent:keypress!" {
		t.Fatalf("expected urgent keypress committed immediately, got %q", topText)
	}
	if !more2 {
		t.Fatalf("expected transition lane to still be pending after urgent preemption")
	}

	// Now finish the deferred transition!
	flushAll(rec)
	listBox := rec.Root.Container.Children[0].Children[1]
	if len(listBox.Children) != 500 {
		t.Fatalf("expected 500 transition items after completion, got %d", len(listBox.Children))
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

	if got := rec.Root.Container.Children[0].Text; got != "800" {
		t.Fatalf("expected 800 atomic increments across 16 goroutines, got %q", got)
	}
}

func TestContextChangePiercesMemoBailout(t *testing.T) {
	rec := NewReconciler(nil, nil)
	ctxKey := vdom.NewContext[string]("Accent", "blue")
	var setAccent func(string)
	var siblingRenders atomic.Int32

	// Memoized consumer reads Context via UseContext — MUST update when Provider changes!
	consumer := func(c *Ctx, _ struct{}) vdom.Node {
		val := UseContext(c, ctxKey)
		return vdom.Text("accent:"+val, vdom.HostProps{})
	}
	// Memoized unrelated sibling does NOT read Context — MUST stay bailed out!
	unrelated := func(c *Ctx, label string) vdom.Node {
		siblingRenders.Add(1)
		return vdom.Text(label, vdom.HostProps{})
	}

	app := func(c *Ctx) vdom.Node {
		accent, setA := UseState(c, "blue")
		setAccent = setA
		return vdom.Provider(ctxKey, accent,
			vdom.Box(
				vdom.HostProps{},
				Memo(consumer, struct{}{}, nil),
				Memo(unrelated, "static", nil),
			),
		)
	}

	rec.Render(FC0(app))
	flushAll(rec)
	if got := rec.Root.Container.Children[0].Children[0].Text; got != "accent:blue" {
		t.Fatalf("expected accent:blue, got %q", got)
	}
	if siblingRenders.Load() != 1 {
		t.Fatalf("expected 1 initial sibling render, got %d", siblingRenders.Load())
	}

	// Update Provider value — consumer MUST pierce Memo, sibling MUST remain bailed out!
	setAccent("emerald")
	flushAll(rec)
	if got := rec.Root.Container.Children[0].Children[0].Text; got != "accent:emerald" {
		t.Fatalf("expected Context change to pierce Memo bailout to accent:emerald, got %q", got)
	}
	if siblingRenders.Load() != 1 {
		t.Fatalf("expected non-consuming Memo sibling to stay at 1 render, got %d", siblingRenders.Load())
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
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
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
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		setTick(i + 1)
		rec.PerformWork(100 * time.Millisecond)
	}
}
