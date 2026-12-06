package runtime

import (
	"slices"
	"sync"

	"github.com/nickheyer/matrix/layout"
)

// FocusManager tracks active keyboard focus, Tab/Shift+Tab ordering, and modal focus traps.
type FocusManager struct {
	mu       sync.Mutex
	order    []string
	activeID string
	onChange func()
}

// NewFocusManager creates a FocusManager invoking onChange whenever active focus shifts.
func NewFocusManager(onChange func()) *FocusManager {
	return &FocusManager{onChange: onChange}
}

// Register adds id to the focus ring if not present. Returns true if currently focused.
func (fm *FocusManager) Register(id string, autoFocus bool) bool {
	fm.mu.Lock()
	changed := false
	if !slices.Contains(fm.order, id) {
		fm.order = append(fm.order, id)
	}
	if fm.activeID == "" || autoFocus {
		if fm.activeID != id {
			fm.activeID = id
			changed = true
		}
	}
	focused := fm.activeID == id
	cb := fm.onChange
	fm.mu.Unlock()
	if changed && cb != nil {
		cb()
	}
	return focused
}

// Unregister removes id from the focus ring, advancing focus if it was active.
func (fm *FocusManager) Unregister(id string) {
	fm.mu.Lock()
	idx := slices.Index(fm.order, id)
	if idx >= 0 {
		fm.order = append(fm.order[:idx], fm.order[idx+1:]...)
	}
	changed := false
	if fm.activeID == id {
		if len(fm.order) > 0 {
			nextIdx := idx
			if nextIdx >= len(fm.order) {
				nextIdx = 0
			}
			fm.activeID = fm.order[nextIdx]
		} else {
			fm.activeID = ""
		}
		changed = true
	}
	cb := fm.onChange
	fm.mu.Unlock()
	if changed && cb != nil {
		cb()
	}
}

// Active returns the currently focused ID.
func (fm *FocusManager) Active() string {
	fm.mu.Lock()
	defer fm.mu.Unlock()
	return fm.activeID
}

// SetFocus moves keyboard focus to id immediately.
func (fm *FocusManager) SetFocus(id string) {
	fm.mu.Lock()
	if fm.activeID == id {
		fm.mu.Unlock()
		return
	}
	fm.activeID = id
	cb := fm.onChange
	fm.mu.Unlock()
	if cb != nil {
		cb()
	}
}

// Cycle advances focus forward (delta=+1) or backward (delta=-1), respecting active Portal FocusTraps.
func (fm *FocusManager) Cycle(root *layout.Node, portals []*layout.Node, delta int) {
	candidates := collectFocusableIDs(root, portals)
	fm.mu.Lock()
	if len(candidates) == 0 {
		candidates = fm.order
	}
	if len(candidates) == 0 {
		fm.mu.Unlock()
		return
	}
	curIdx := slices.Index(candidates, fm.activeID)
	nextIdx := 0
	if curIdx >= 0 {
		nextIdx = (curIdx + delta) % len(candidates)
		if nextIdx < 0 {
			nextIdx += len(candidates)
		}
	} else if delta < 0 {
		nextIdx = len(candidates) - 1
	}
	changed := fm.activeID != candidates[nextIdx]
	fm.activeID = candidates[nextIdx]
	cb := fm.onChange
	fm.mu.Unlock()
	if changed && cb != nil {
		cb()
	}
}

func collectFocusableIDs(root *layout.Node, portals []*layout.Node) []string {
	// If any portal has FocusTrap enabled, restrict Tab cycle strictly to the topmost trapped portal!
	for i := len(portals) - 1; i >= 0; i-- {
		if portals[i] != nil && portals[i].FocusTrap {
			var trapped []string
			walkFocusables(portals[i], &trapped)
			if len(trapped) > 0 {
				return trapped
			}
		}
	}
	var ids []string
	walkFocusables(root, &ids)
	for _, p := range portals {
		walkFocusables(p, &ids)
	}
	return ids
}

func walkFocusables(n *layout.Node, out *[]string) {
	if n == nil {
		return
	}
	if n.Focusable && n.FocusID != "" {
		*out = append(*out, n.FocusID)
	}
	for _, ch := range n.Children {
		walkFocusables(ch, out)
	}
}

// findFocusedNode finds the mounted layout.Node matching activeID across portals and main tree.
func findFocusedNode(root *layout.Node, portals []*layout.Node, activeID string) *layout.Node {
	if activeID == "" {
		return nil
	}
	for i := len(portals) - 1; i >= 0; i-- {
		if found := findNodeByFocusID(portals[i], activeID); found != nil {
			return found
		}
	}
	return findNodeByFocusID(root, activeID)
}

func findNodeByFocusID(n *layout.Node, id string) *layout.Node {
	if n == nil {
		return nil
	}
	if n.FocusID == id {
		return n
	}
	for _, ch := range n.Children {
		if found := findNodeByFocusID(ch, id); found != nil {
			return found
		}
	}
	return nil
}
