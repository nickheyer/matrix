package fiber

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/vdom"
)

// The concurrent work loop samples the clock instead of reading it per fiber; a slice must
// still be given up promptly: right after a component render, and within one sampling stride
// of host-only work.
func TestTimeSliceStillYieldsWithSampledClock(t *testing.T) {
	leaf := func(c *Ctx) vdom.Node { return vdom.Text("x", vdom.HostProps{}) }

	cases := []struct {
		name     string
		tree     func(n int) vdom.Node
		maxUnits int
	}{
		{"components", func(n int) vdom.Node {
			kids := make([]vdom.Node, n)
			for i := range kids {
				kids[i] = FC0(leaf)
			}
			return vdom.Box(vdom.HostProps{}, kids...)
		}, sliceClockStride},
		{"host only", func(n int) vdom.Node {
			kids := make([]vdom.Node, n)
			for i := range kids {
				kids[i] = vdom.Text("x", vdom.HostProps{})
			}
			return vdom.Box(vdom.HostProps{}, kids...)
		}, sliceClockStride},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := NewReconciler(nil, nil)
			var set func(int)
			app := func(c *Ctx) vdom.Node {
				n, s := UseState(c, 0)
				set = s
				return tc.tree(n)
			}
			rec.Render(FC0(app))
			settle(t, rec)

			rec.StartTransition(func() { set(400) })
			committed, more := rec.PerformWork(time.Nanosecond)
			st := rec.LastStats()
			if committed || !more || !st.Interrupted {
				t.Fatalf("a 1ns slice over 400 fibers was not interrupted: committed=%v more=%v stats=%+v", committed, more, st)
			}
			if st.UnitsProcessed == 0 || st.UnitsProcessed > tc.maxUnits {
				t.Fatalf("slice processed %d units, want 1..%d", st.UnitsProcessed, tc.maxUnits)
			}
			settle(t, rec)
		})
	}
}

// An urgent update scheduled while a transition is rendering is noticed before the next unit.
func TestUrgentWorkPreemptsViaLockFreeMirror(t *testing.T) {
	rec := NewReconciler(nil, nil)
	if rec.HasPendingUrgentWork() {
		t.Fatalf("fresh reconciler reports urgent work")
	}
	var set func(int)
	app := func(c *Ctx) vdom.Node {
		_, s := UseState(c, 0)
		set = s
		return nil
	}
	rec.Render(FC0(app))
	if !rec.HasPendingUrgentWork() {
		t.Fatalf("root render did not register as urgent work")
	}
	settle(t, rec)
	if rec.HasPendingUrgentWork() {
		t.Fatalf("urgent work still reported after commit")
	}
	rec.StartTransition(func() { set(1) })
	if rec.HasPendingUrgentWork() {
		t.Fatalf("a transition registered as urgent work")
	}
	rec.RunWithUrgentLane(func() { set(2) })
	if !rec.HasPendingUrgentWork() {
		t.Fatalf("urgent update not visible through the lock-free mirror")
	}
	settle(t, rec)
}
