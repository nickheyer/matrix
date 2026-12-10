package fiber

import (
	"testing"

	"github.com/nickheyer/matrix/internal/vdom"
)

// The dispatch-time no-op check evaluates the updater with the queue unlocked. An update that
// another dispatch slips in meanwhile changes what the updater would be applied to, so "it
// returned the committed state" no longer proves anything and the update must be queued.
func TestDispatchNoOpCheckIsRevalidatedAfterConcurrentDispatch(t *testing.T) {
	// What a second goroutine would do in the window the lock is released: dispatch 7.
	raced := false
	var got int
	var setRaw func(func(int) int)
	app2 := func(c *Ctx) vdom.Node {
		v, s := UseStateFunc(c, 5)
		got = v
		setRaw = s
		return nil
	}
	rec2 := NewReconciler(nil, nil)
	rec2.Render(FC0(app2))
	settle(t, rec2)
	setRaw(func(prev int) int {
		if !raced {
			raced = true
			setRaw(func(int) int { return 7 })
		}
		return 5 // identical to the committed state the eager check saw
	})
	settle(t, rec2)
	if got != 5 {
		t.Fatalf("an update dispatched after a concurrent one was dropped as a no-op: state=%d, want 5", got)
	}
}

// An updater evaluated for the no-op check is not evaluated a second time by the render that
// applies it, as long as it is applied to the very state it was evaluated against.
func TestEagerlyEvaluatedUpdateRunsOnce(t *testing.T) {
	rec := NewReconciler(nil, nil)
	var set func(func(int) int)
	var got int
	app := func(c *Ctx) vdom.Node {
		v, s := UseStateFunc(c, 0)
		got, set = v, s
		return nil
	}
	rec.Render(FC0(app))
	settle(t, rec)

	calls := 0
	set(func(n int) int { calls++; return n + 1 })
	settle(t, rec)
	if got != 1 || calls != 1 {
		t.Fatalf("state=%d after %d updater calls, want 1 after 1", got, calls)
	}

	// A second update queued behind the first is applied to a state it was not evaluated
	// against: it runs in the render, exactly once.
	calls = 0
	set(func(n int) int { calls++; return n + 10 })
	set(func(n int) int { calls++; return n * 2 })
	settle(t, rec)
	if got != 22 || calls != 2 {
		t.Fatalf("state=%d after %d updater calls, want 22 after 2", got, calls)
	}
}

func TestReducerRunsOncePerActionAndLatestReducerWins(t *testing.T) {
	rec := NewReconciler(nil, nil)
	calls := 0
	add := func(s, a int) int { calls++; return s + a }
	mul := func(s, a int) int { calls++; return s * a }
	var dispatch func(int)
	var setUseMul func(bool)
	var got int
	app := func(c *Ctx) vdom.Node {
		useMul, sm := UseState(c, false)
		setUseMul = sm
		red := add
		if useMul {
			red = mul
		}
		v, d := UseReducer(c, red, 3)
		got, dispatch = v, d
		return nil
	}
	rec.Render(FC0(app))
	settle(t, rec)

	dispatch(4)
	settle(t, rec)
	if got != 7 || calls != 1 {
		t.Fatalf("state=%d after %d reducer calls, want 7 after 1", got, calls)
	}

	// The reducer is swapped by the same render that applies the action: the action was
	// evaluated eagerly with the old reducer, but the latest one must produce the state.
	dispatch(2)
	setUseMul(true)
	settle(t, rec)
	if got != 14 {
		t.Fatalf("state=%d, want 14 (7*2 with the reducer of the latest render)", got)
	}
}
