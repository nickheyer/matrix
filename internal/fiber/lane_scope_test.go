package fiber

import (
	"sync"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/vdom"
)

// A transition started inside an urgent scope (every UI event handler runs in one) must be a
// transition, and an urgent scope inside a transition must be urgent: the innermost scope wins.
func TestLaneScopeInnermostWins(t *testing.T) {
	rec := NewReconciler(nil, nil)
	if got := rec.RequestUpdateLane(); got != DefaultLane {
		t.Fatalf("outside any scope: got lane %b, want DefaultLane", got)
	}
	rec.RunWithUrgentLane(func() {
		if got := rec.RequestUpdateLane(); got != SyncLane {
			t.Fatalf("urgent scope: got lane %b, want SyncLane", got)
		}
		var outer Lanes
		rec.StartTransition(func() {
			outer = rec.RequestUpdateLane()
			if !IncludesSomeLane(outer, AllTransitionLanes) {
				t.Fatalf("transition inside urgent scope: got lane %b, want a transition lane", outer)
			}
			rec.RunWithUrgentLane(func() {
				if got := rec.RequestUpdateLane(); got != SyncLane {
					t.Fatalf("urgent inside transition: got lane %b, want SyncLane", got)
				}
				rec.StartTransition(func() {
					if got := rec.RequestUpdateLane(); got != outer {
						t.Fatalf("nested transition: got lane %b, want the enclosing transition's %b", got, outer)
					}
				})
			})
			if got := rec.RequestUpdateLane(); got != outer {
				t.Fatalf("back in transition: got lane %b, want %b", got, outer)
			}
		})
		if got := rec.RequestUpdateLane(); got != SyncLane {
			t.Fatalf("back in urgent scope: got lane %b, want SyncLane", got)
		}
	})
	if got := rec.RequestUpdateLane(); got != DefaultLane {
		t.Fatalf("after all scopes: got lane %b, want DefaultLane", got)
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
