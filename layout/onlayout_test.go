package layout

import (
	"testing"

	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// An OnLayout callback that lays the same tree out again (re-entrant ComputeLayout, e.g. a
// measure callback that synchronously flushes the state it sets) must not corrupt the outer
// pass's queue of callbacks still to be delivered. The queue buffer is cached on the root and
// was handed to the inner pass while the outer pass was still iterating over it: the inner pass
// overwrote and then nil-ed the outer pass's pending entries, so the outer pass dereferenced a
// nil node (panic) or skipped/duplicated callbacks.
func TestOnLayoutReentrantComputeLayout(t *testing.T) {
	root := testBox(style.Style{Width: style.Cells(20), Height: style.Cells(10)})
	nodes := make([]*Node, 4)
	for i := range nodes {
		nodes[i] = testText("x", style.Style{})
		root.AppendChild(nodes[i])
	}
	calls := make([]int, len(nodes))
	reenter := false
	for i, n := range nodes {
		n.OnLayout = func(term.Rect) {
			calls[i]++
			if i == 0 && reenter {
				reenter = false
				for _, m := range nodes[1:] {
					m.MarkDirty()
				}
				ComputeLayout(root, 20, 10)
			}
		}
	}
	ComputeLayout(root, 20, 10) // first pass allocates and caches the queue buffer on root

	for _, n := range nodes {
		n.MarkDirty()
	}
	clear(calls)
	reenter = true
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("re-entrant ComputeLayout from OnLayout panicked: %v", r)
			}
		}()
		ComputeLayout(root, 20, 10)
	}()
	for i, c := range calls {
		if c == 0 {
			t.Fatalf("node %d: OnLayout never delivered (calls %v)", i, calls)
		}
	}
}
