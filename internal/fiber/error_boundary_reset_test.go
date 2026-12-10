package fiber

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/vdom"
)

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
