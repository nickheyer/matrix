package fiber

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/vdom"
)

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

// startTransition keeps its identity across renders (so it can be a dependency or a Memo prop)
// and is not allocated again by every render.
func TestUseTransitionStartIsStableAndFree(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var starts []func(func())
	var bump func(func(int) int)
	var n int
	app := func(c *Ctx) vdom.Node {
		v, b := UseStateFunc(c, 0)
		n, bump = v, b
		_, start := UseTransition(c)
		starts = append(starts, start)
		return nil
	}
	rec.Render(FC0(app))
	settle(t, rec)
	bump(func(n int) int { return n + 1 })
	settle(t, rec)
	if len(starts) < 2 {
		t.Fatalf("expected at least two renders, got %d", len(starts))
	}
	for i := 1; i < len(starts); i++ {
		if funcIdentity(starts[0]) != funcIdentity(starts[i]) {
			t.Fatalf("startTransition changed identity between render 0 and %d", i)
		}
	}
	starts[0](func() { bump(func(n int) int { return n + 100 }) })
	settle(t, rec)
	if n != 101 {
		t.Fatalf("transition through the memoized startTransition: state=%d, want 101", n)
	}

	baseline := allocsPerRerender(t, func(c *Ctx) vdom.Node {
		UseState(c, false)
		UseRef(c, (func(func()))(nil))
		return nil
	})
	got := allocsPerRerender(t, func(c *Ctx) vdom.Node {
		UseTransition(c)
		return nil
	})
	if got > baseline {
		t.Fatalf("UseTransition allocates %.0f per re-render, its state and ref only %.0f", got, baseline)
	}
}
