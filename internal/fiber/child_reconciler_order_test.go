package fiber

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/internal/vdom"
)

func keyedList(render func(c *Ctx, props string) vdom.Node, keys ...string) vdom.Node {
	kids := make([]vdom.Node, len(keys))
	for i, k := range keys {
		el := FC(render, k)
		el.Key = k
		kids[i] = el
	}
	return vdom.Box(vdom.HostProps{}, kids...)
}

// Old children that the keyed (map) pass does not match are deleted - and so cleaned up - in
// sibling order, the same on every run, not in Go's randomized map iteration order.
func TestUnmatchedChildrenAreDeletedInSiblingOrder(t *testing.T) {
	old := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"}
	for run := 0; run < 20; run++ {
		var log []string
		item := func(c *Ctx, key string) vdom.Node {
			UseLayoutEffect(c, func() Cleanup {
				return func() { log = append(log, key) }
			}, key)
			return vdom.Text(key, vdom.HostProps{})
		}
		var setKeys func([]string)
		app := func(c *Ctx) vdom.Node {
			keys, set := UseState(c, old)
			setKeys = set
			return keyedList(item, keys...)
		}
		rec := NewReconciler(nil, nil)
		rec.Render(FC0(app))
		settle(t, rec)

		// "l" first breaks the linear pass at once; everything but "l" and "a" is unmatched.
		setKeys([]string{"l", "a"})
		settle(t, rec)

		want := []string{"b", "c", "d", "e", "f", "g", "h", "i", "j", "k"}
		if !slices.Equal(log, want) {
			t.Fatalf("run %d: cleanup order %v, want sibling order %v", run, log, want)
		}
		if got := strings.Join(hostTexts(rec.Container()), ""); got != "la" {
			t.Fatalf("run %d: rendered %q, want %q", run, got, "la")
		}
	}
}

// Two old siblings that share a key cannot both be found again by key. The one the lookup map
// drops must still be unmounted: its effects are cleaned up and its state setters go inert.
func TestDuplicateKeyedSiblingIsUnmountedNotLeaked(t *testing.T) {
	cleanups := map[string]int{}
	mounts := 0
	item := func(c *Ctx, label string) vdom.Node {
		UseEffect(c, func() Cleanup {
			mounts++
			return func() { cleanups[label]++ }
		}, label)
		return vdom.Text(label, vdom.HostProps{})
	}
	mk := func(key, label string) vdom.Node {
		el := FC(item, label)
		el.Key = key
		return el
	}
	var setStep func(int)
	app := func(c *Ctx) vdom.Node {
		step, set := UseState(c, 0)
		setStep = set
		if step == 0 {
			return vdom.Box(vdom.HostProps{}, mk("a", "a"), mk("dup", "dup1"), mk("dup", "dup2"), mk("b", "b"))
		}
		return vdom.Box(vdom.HostProps{}, mk("b", "b"), mk("a", "a"))
	}
	rec := NewReconciler(nil, nil)
	rec.Render(FC0(app))
	settle(t, rec)
	if mounts != 4 {
		t.Fatalf("mounted %d items, want 4", mounts)
	}

	setStep(1)
	settle(t, rec)
	if cleanups["dup1"] != 1 || cleanups["dup2"] != 1 {
		t.Fatalf("duplicate-keyed siblings were not both unmounted: cleanups=%v", cleanups)
	}
	if cleanups["a"] != 0 || cleanups["b"] != 0 {
		t.Fatalf("kept siblings were cleaned up: %v", cleanups)
	}
	if got := strings.Join(hostTexts(rec.Container()), ""); got != "ba" {
		t.Fatalf("rendered %q, want %q", got, "ba")
	}
}

// Turning StrictMode on for a mounted tree reaches components below an only child and below
// fibers that bail out, not just children reconciled as part of a list.
func TestStrictModeToggleReachesOnlyChildren(t *testing.T) {
	renders := 0
	var setN func(int)
	leaf := func(c *Ctx) vdom.Node {
		n, set := UseState(c, 0)
		setN = set
		renders++
		return vdom.Text(fmt.Sprint(n), vdom.HostProps{})
	}
	app := func(c *Ctx) vdom.Node {
		return vdom.Box(vdom.HostProps{}, FC0(leaf))
	}
	rec := NewReconciler(nil, nil)
	rec.Render(FC0(app))
	settle(t, rec)

	renders = 0
	setN(1)
	settle(t, rec)
	if renders != 1 {
		t.Fatalf("non-strict update rendered %d times, want 1", renders)
	}

	rec.SetStrictMode(true)
	renders = 0
	setN(2) // reaches leaf through bailed-out ancestors
	settle(t, rec)
	if renders != 2 {
		t.Fatalf("strict update through bailed-out ancestors rendered %d times, want 2 (double invoke)", renders)
	}

	renders = 0
	rec.Render(FC0(app)) // reaches leaf through only-child reconciliation
	settle(t, rec)
	if renders != 2 {
		t.Fatalf("strict re-render through only children rendered %d times, want 2", renders)
	}

	rec.SetStrictMode(false)
	renders = 0
	setN(3)
	settle(t, rec)
	if renders != 1 {
		t.Fatalf("update after turning StrictMode off rendered %d times, want 1", renders)
	}
}
