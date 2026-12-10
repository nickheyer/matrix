package runtime

import (
	"testing"

	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/internal/vdom"
)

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

// An overlay that closes gives focus back to whatever had it before. When that control
// unmounts in the same commit, focus must not stay on its id for good.
func TestFocusHandedToAnUnmountedElementMovesOnAfterTheCommit(t *testing.T) {
	var setShow func(bool)
	control := func(c *fiber.Ctx, id string) vdom.Node {
		h := fiber.UseFocus(c, fiber.FocusOpts{ID: id})
		label := id
		if h.Focused {
			label = "[" + id + "]"
		}
		return vdom.Text(label, vdom.HostProps{FocusID: id, Focusable: true})
	}
	root := func(c *fiber.Ctx) vdom.Node {
		show, set := fiber.UseState(c, true)
		setShow = set
		children := []vdom.Node{fiber.FC(control, "keeps")}
		if show {
			children = append(children, fiber.FC(control, "closes"))
		}
		return vdom.Box(vdom.HostProps{}, children...)
	}
	opts := DefaultOptions()
	opts.Headless = true
	opts.EnableDevTools = false
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	eng.FlushSync()

	eng.SetFocus("closes")
	eng.FlushSync()
	if got := eng.ActiveFocusID(); got != "closes" {
		t.Fatalf("focus is on %q, want the control that is about to close", got)
	}
	// The control unmounts, and something hands focus back to it afterwards.
	setShow(false)
	eng.FlushSync()
	eng.SetFocus("closes")
	eng.FlushSync()
	if got := eng.ActiveFocusID(); got != "keeps" {
		t.Fatalf("focus is on %q after the control it was handed to unmounted, want the remaining control", got)
	}
}
