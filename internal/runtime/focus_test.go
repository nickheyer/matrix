package runtime

import (
	"testing"

	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func TestFocusManagerUnregisterAndSortedPortals(t *testing.T) {
	changes := 0
	fm := NewFocusManager(func() { changes++ })
	fm.Register("a", true)
	fm.Register("b", false)
	fm.Register("c", false)

	fm.SetFocus("b")
	fm.Unregister("b") // middle active element -> advances to "c"
	if fm.Active() != "c" {
		t.Fatalf("expected focus to advance to 'c', got %q", fm.Active())
	}
	fm.Unregister("c") // last active element -> wraps to "a"
	if fm.Active() != "a" {
		t.Fatalf("expected focus to wrap to 'a', got %q", fm.Active())
	}
	fm.Unregister("a") // last remaining -> ""
	if fm.Active() != "" {
		t.Fatalf("expected empty active focus, got %q", fm.Active())
	}

	// Multiple portals with different ZIndex: highest ZIndex FocusTrap wins.
	pLow := layout.NewNode(layout.KindBox, "PortalLow")
	pLow.Style.ZIndex = 10
	pLow.FocusTrap = true
	pLowChild := layout.NewNode(layout.KindBox, "low")
	pLowChild.Focusable, pLowChild.FocusID = true, "low"
	pLowChild.Rect = term.Rect{X: 0, Y: 0, W: 5, H: 1}
	pLowChild.ClipRect = pLowChild.Rect
	pLow.AppendChild(pLowChild)

	pHigh := layout.NewNode(layout.KindBox, "PortalHigh")
	pHigh.Style.ZIndex = 50
	pHigh.FocusTrap = true
	pHighChild := layout.NewNode(layout.KindBox, "high")
	pHighChild.Focusable, pHighChild.FocusID = true, "high"
	pHighChild.Rect = term.Rect{X: 0, Y: 0, W: 5, H: 1}
	pHighChild.ClipRect = pHighChild.Rect
	pHigh.AppendChild(pHighChild)

	portals := []*layout.Node{pHigh, pLow}
	fm.Cycle(nil, portals, +1)
	if fm.Active() != "high" {
		t.Fatalf("expected highest ZIndex FocusTrap 'high', got %q", fm.Active())
	}
	if n := findFocusedNode(nil, portals, "low"); n != pLowChild {
		t.Fatal("expected findFocusedNode to locate 'low' in lower portal")
	}
	if n := findFocusedNode(nil, portals, ""); n != nil {
		t.Fatal("expected empty activeID to return nil")
	}
	_ = changes
}

func focusableNode(id string) *layout.Node {
	n := layout.NewNode(layout.KindBox, "focusable")
	n.FocusID, n.Focusable = id, true
	return n
}

func TestFocusManagerRepairMovesFocusOffAnElementThatIsGone(t *testing.T) {
	changes := 0
	fm := NewFocusManager(func() { changes++ })
	root := layout.NewNode(layout.KindBox, "root")
	root.AppendChild(focusableNode("first"))
	root.AppendChild(focusableNode("second"))
	fm.Register("first", false)
	fm.Register("second", false)

	// Focus on something registered needs no check.
	fm.SetFocus("second")
	if fm.needsRepair() {
		t.Fatal("focus on a registered element was flagged for a check")
	}

	// Focus handed back to a control that unmounted moves to the first focusable element.
	fm.SetFocus("closed-with-the-dialog")
	if !fm.needsRepair() {
		t.Fatal("focus on an unknown id was not flagged for a check")
	}
	before := changes
	fm.repair(root, nil)
	if got := fm.Active(); got != "first" {
		t.Fatalf("focus is on %q after the repair, want the first focusable element", got)
	}
	if changes == before || fm.needsRepair() {
		t.Fatalf("the repair did not report the focus change (changes %d -> %d) or left the check pending", before, changes)
	}

	// A host node's FocusID is a valid target although nothing registered it.
	root.AppendChild(focusableNode("host-only"))
	fm.SetFocus("host-only")
	fm.repair(root, nil)
	if got := fm.Active(); got != "host-only" {
		t.Fatalf("focus on a mounted host node was moved to %q", got)
	}

	// So is an id that registers in the commit under way: the check runs after it.
	fm.SetFocus("mounting")
	fm.Register("mounting", false)
	fm.repair(root, nil)
	if got := fm.Active(); got != "mounting" {
		t.Fatalf("focus requested for an element that then registered was moved to %q", got)
	}

	// Inside a focus trap the fallback stays inside the trap.
	portal := layout.NewNode(layout.KindBox, "portal")
	portal.FocusTrap = true
	portal.AppendChild(focusableNode("in-dialog"))
	fm.SetFocus("gone-again")
	fm.repair(root, []*layout.Node{portal})
	if got := fm.Active(); got != "in-dialog" {
		t.Fatalf("with a focus trap open the repair moved focus to %q, want the trapped element", got)
	}

	// With nothing focusable at all, focus is simply empty again.
	empty := NewFocusManager(nil)
	empty.SetFocus("nothing-there")
	empty.repair(layout.NewNode(layout.KindBox, "root"), nil)
	if got := empty.Active(); got != "" {
		t.Fatalf("focus is on %q although nothing is focusable", got)
	}
}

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

func TestSpatialFocusNavigationGridAsymmetricAndFocusTrap(t *testing.T) {
	// 1. 3x2 CSS Grid of focusable cells + wide spanning header.
	grid := layout.NewNode(layout.KindBox, "grid")
	grid.Style = style.Style{
		Display:             style.DisplayGrid,
		GridTemplateColumns: style.Repeat(3, style.TrackCells(10)),
		GridTemplateRows:    style.Tracks(style.TrackCells(2), style.TrackCells(4), style.TrackCells(4)),
		Gap:                 1,
	}
	makeFocusBox := func(id string, colSpan int) *layout.Node {
		n := layout.NewNode(layout.KindBox, id)
		n.Focusable = true
		n.FocusID = id
		n.Style.ColSpan = colSpan
		return n
	}

	hdr := makeFocusBox("hdr", 3)
	c00, c01, c02 := makeFocusBox("c00", 1), makeFocusBox("c01", 1), makeFocusBox("c02", 1)
	c10, c11, c12 := makeFocusBox("c10", 1), makeFocusBox("c11", 1), makeFocusBox("c12", 1)
	for _, n := range []*layout.Node{hdr, c00, c01, c02, c10, c11, c12} {
		grid.AppendChild(n)
	}
	layout.ComputeLayout(grid, 32, 12)

	fm := NewFocusManager(nil)
	fm.SetFocus("hdr")

	// Down from wide centered header lands on middle column c01!
	if !fm.MoveSpatial(grid, nil, fiber.FocusDown) || fm.Active() != "c01" {
		t.Fatalf("expected Down from header -> c01, got %q", fm.Active())
	}
	// Right -> c02, Right again at edge -> false (stays c02).
	if !fm.MoveSpatial(grid, nil, fiber.FocusRight) || fm.Active() != "c02" {
		t.Fatalf("expected Right -> c02, got %q", fm.Active())
	}
	if fm.MoveSpatial(grid, nil, fiber.FocusRight) || fm.Active() != "c02" {
		t.Fatalf("expected Right at right edge to return false and stay c02, got %q", fm.Active())
	}
	// Down -> c12, Left -> c11, Left -> c10, Up -> c00, Up -> hdr.
	steps := []struct {
		dir  fiber.FocusDirection
		want string
	}{
		{fiber.FocusDown, "c12"},
		{fiber.FocusLeft, "c11"},
		{fiber.FocusLeft, "c10"},
		{fiber.FocusUp, "c00"},
		{fiber.FocusUp, "hdr"},
	}
	for _, st := range steps {
		if !fm.MoveSpatial(grid, nil, st.dir) || fm.Active() != st.want {
			t.Fatalf("MoveSpatial(%v) -> %q, want %q", st.dir, fm.Active(), st.want)
		}
	}

	// 2. Asymmetric IDE layout: full-height left sidebar + top-right editor (no bottom-right pane).
	// Pressing Down from top-right editor must NOT falsely jump sideways to the full-height sidebar!
	ide := layout.NewNode(layout.KindBox, "ide")
	ide.Style = style.Style{
		Display:             style.DisplayGrid,
		GridTemplateColumns: style.Tracks(style.TrackCells(20), style.Fr(1)),
		GridTemplateRows:    style.Tracks(style.TrackCells(10), style.TrackCells(10)),
		Gap:                 1,
	}
	sidebar := makeFocusBox("sidebar", 1)
	sidebar.Style.RowSpan = 2
	editor := makeFocusBox("editor", 1)
	ide.AppendChild(sidebar)
	ide.AppendChild(editor)
	layout.ComputeLayout(ide, 80, 21)

	fm.SetFocus("editor")
	if fm.MoveSpatial(ide, nil, fiber.FocusDown) {
		t.Fatalf("Down from top-right editor should not jump sideways to full-height sidebar, got %q", fm.Active())
	}
	if !fm.MoveSpatial(ide, nil, fiber.FocusLeft) || fm.Active() != "sidebar" {
		t.Fatalf("Left from top-right editor should reach sidebar, got %q", fm.Active())
	}

	// 3. Portal FocusTrap restricts spatial navigation strictly to the modal!
	portal := layout.NewNode(layout.KindBox, "Portal")
	portal.FocusTrap = true
	portal.Style = style.Style{FlexDirection: style.Row, Gap: 2}
	mLeft := makeFocusBox("m-left", 1)
	mLeft.Style = style.Style{Width: style.Cells(10), Height: style.Cells(3)}
	mRight := makeFocusBox("m-right", 1)
	mRight.Style = style.Style{Width: style.Cells(10), Height: style.Cells(3)}
	portal.AppendChild(mLeft)
	portal.AppendChild(mRight)
	layout.ComputePortalLayout(portal, 80, 24)

	fm.SetFocus("m-left")
	if !fm.MoveSpatial(grid, []*layout.Node{portal}, fiber.FocusRight) || fm.Active() != "m-right" {
		t.Fatalf("expected trapped spatial Right -> m-right, got %q", fm.Active())
	}
	if fm.MoveSpatial(grid, []*layout.Node{portal}, fiber.FocusDown) || fm.Active() != "m-right" {
		t.Fatalf("trapped spatial Down must not escape modal into background grid, got %q", fm.Active())
	}
}
