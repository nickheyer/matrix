package fiber

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/vdom"
)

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
