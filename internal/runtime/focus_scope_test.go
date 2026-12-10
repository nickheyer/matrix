package runtime

import (
	"testing"

	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/term"
)

func focusNode(id string, tabIndex int, x, y int, children ...*layout.Node) *layout.Node {
	n := layout.NewNode(layout.KindBox, id)
	n.FocusID = id
	n.Focusable = id != ""
	n.FocusTabIndex = tabIndex
	n.Rect = term.Rect{X: x, Y: y, W: 4, H: 1}
	n.ClipRect = n.Rect
	for _, ch := range children {
		n.AppendChild(ch)
	}
	return n
}

func group(trap bool, children ...*layout.Node) *layout.Node {
	n := layout.NewNode(layout.KindBox, "group")
	n.FocusTrap = trap
	for _, ch := range children {
		n.AppendChild(ch)
	}
	return n
}

// Unregistering an id that holds focus without ever having been registered (focus was handed
// to it directly) must move focus on instead of indexing the ring at -1.
func TestUnregisterFocusedButUnregisteredID(t *testing.T) {
	fm := NewFocusManager(nil)
	fm.Register("a", false)
	fm.Register("b", false)
	fm.SetFocus("ghost")
	fm.Unregister("ghost")
	if got := fm.Active(); got != "a" {
		t.Fatalf("focus after unregistering an unregistered focused id: %q, want %q", got, "a")
	}

	// Unregistered twice, with focus handed back in between.
	fm.Unregister("b")
	fm.SetFocus("b")
	fm.Unregister("b")
	if got := fm.Active(); got != "a" {
		t.Fatalf("focus after second unregister: %q, want %q", got, "a")
	}

	fm.Unregister("a")
	fm.SetFocus("gone")
	fm.Unregister("gone")
	if got := fm.Active(); got != "" {
		t.Fatalf("focus with an empty ring: %q, want none", got)
	}
}

// The topmost focus trap holds even when it has nothing to focus: Tab neither falls through to
// a trap below it nor to the page.
func TestEmptyTopmostFocusTrapHoldsFocus(t *testing.T) {
	root := group(false, focusNode("page", 0, 0, 0))
	lower := group(true, focusNode("dialog", 0, 0, 2))
	lower.Style.ZIndex = 10
	upper := group(true) // e.g. a confirmation with no controls
	upper.Style.ZIndex = 20
	portals := []*layout.Node{upper, lower}

	fm := NewFocusManager(nil)
	fm.Register("page", false)
	fm.SetFocus("dialog")
	for _, delta := range []int{1, -1} {
		fm.Cycle(root, portals, delta)
		if got := fm.Active(); got != "dialog" {
			t.Fatalf("Tab (delta %d) under an empty topmost trap moved focus to %q", delta, got)
		}
	}
	if fm.MoveSpatial(root, portals, fiber.FocusUp) || fm.Active() != "dialog" {
		t.Fatalf("spatial navigation escaped the empty trap: focus on %q", fm.Active())
	}

	// Focus left on something that no longer exists is not repaired onto the page either.
	fm.SetFocus("closed-button")
	fm.repair(root, portals)
	if got := fm.Active(); got != "" {
		t.Fatalf("repair under an empty trap focused %q, want nothing", got)
	}

	// Without the empty trap the lower one is in charge again.
	fm.SetFocus("page")
	fm.Cycle(root, portals[1:], 1)
	if got := fm.Active(); got != "dialog" {
		t.Fatalf("Tab with the dialog trap on top: %q, want %q", got, "dialog")
	}
}

// HostProps.FocusTrap confines focus to a host element's subtree, a nested trap first.
func TestHostElementFocusTrap(t *testing.T) {
	inner := group(true, focusNode("i1", 0, 10, 4), focusNode("i2", 0, 10, 5))
	outer := group(true, focusNode("o1", 0, 10, 2), inner, focusNode("o2", 0, 10, 7))
	root := group(false, focusNode("before", 0, 0, 0), outer, focusNode("after", 0, 0, 9))

	fm := NewFocusManager(nil)
	fm.SetFocus("before")
	var seen []string
	for i := 0; i < 4; i++ {
		fm.Cycle(root, nil, 1)
		seen = append(seen, fm.Active())
	}
	if want := []string{"i1", "i2", "i1", "i2"}; !equalStrings(seen, want) {
		t.Fatalf("Tab inside nested host traps visited %v, want %v", seen, want)
	}
	if fm.MoveSpatial(root, nil, fiber.FocusDown) {
		t.Fatalf("spatial navigation left the inner trap for %q", fm.Active())
	}

	inner.FocusTrap = false
	fm.SetFocus("o1")
	seen = seen[:0]
	for i := 0; i < 5; i++ {
		fm.Cycle(root, nil, 1)
		seen = append(seen, fm.Active())
	}
	if want := []string{"i1", "i2", "o2", "o1", "i1"}; !equalStrings(seen, want) {
		t.Fatalf("Tab inside the outer host trap visited %v, want %v", seen, want)
	}

	// A trapping Portal above the page outranks a host trap in the page.
	portal := group(true, focusNode("p1", 0, 0, 0))
	fm.Cycle(root, []*layout.Node{portal}, 1)
	if got := fm.Active(); got != "p1" {
		t.Fatalf("Tab with a trapping portal above a host trap: %q, want %q", got, "p1")
	}
}

// FocusTabIndex orders the Tab cycle: positive indexes first (ascending, ties in tree order),
// then tree order; negative indexes are skipped by Tab but stay focusable otherwise.
func TestFocusTabIndexOrdersTabCycle(t *testing.T) {
	root := group(false,
		focusNode("a", 0, 0, 0),
		focusNode("skip", -1, 0, 1),
		focusNode("late", 5, 0, 2),
		focusNode("b", 0, 0, 3),
		focusNode("first", 1, 0, 4),
		focusNode("late2", 5, 0, 5),
	)
	fm := NewFocusManager(nil)
	var seen []string
	fm.SetFocus("skip") // not a tab stop: Tab starts the cycle from the top
	for i := 0; i < 6; i++ {
		fm.Cycle(root, nil, 1)
		seen = append(seen, fm.Active())
	}
	if want := []string{"first", "late", "late2", "a", "b", "first"}; !equalStrings(seen, want) {
		t.Fatalf("Tab order %v, want %v", seen, want)
	}
	seen = seen[:0]
	for i := 0; i < 5; i++ {
		fm.Cycle(root, nil, -1)
		seen = append(seen, fm.Active())
	}
	if want := []string{"b", "a", "late2", "late", "first"}; !equalStrings(seen, want) {
		t.Fatalf("Shift+Tab order %v, want %v", seen, want)
	}

	// Spatial navigation still reaches the element Tab skips.
	fm.SetFocus("a")
	if !fm.MoveSpatial(root, nil, fiber.FocusDown) || fm.Active() != "skip" {
		t.Fatalf("spatial navigation down from a: %q, want %q", fm.Active(), "skip")
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
