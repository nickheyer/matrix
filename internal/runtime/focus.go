package runtime

import (
	"cmp"
	"math"
	"slices"
	"sync"

	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/term"
)

// FocusManager tracks active keyboard focus, Tab/Shift+Tab ordering, and modal focus traps.
type FocusManager struct {
	mu       sync.Mutex
	order    []string
	activeID string
	// unchecked is set when focus was given to an id nothing is registered under. That is
	// legitimate (a host node's FocusID, or an element that registers in the commit under way),
	// but it may also name something that is already gone; the engine checks after the commit.
	unchecked bool
	onChange  func()
	subs      []focusSub
	subSeq    uint64
}

type focusSub struct {
	id uint64
	fn func(activeID string)
}

// Subscribe registers fn to be called with the new active focus ID every time focus moves,
// and returns a function that removes the subscription.
func (fm *FocusManager) Subscribe(fn func(activeID string)) func() {
	if fn == nil {
		return func() {}
	}
	fm.mu.Lock()
	fm.subSeq++
	id := fm.subSeq
	fm.subs = append(fm.subs, focusSub{id: id, fn: fn})
	fm.mu.Unlock()
	return func() {
		fm.mu.Lock()
		defer fm.mu.Unlock()
		for i, s := range fm.subs {
			if s.id == id {
				fm.subs = append(fm.subs[:i], fm.subs[i+1:]...)
				return
			}
		}
	}
}

// notify reports a focus change to the subscribers and then to the onChange callback.
// Must be called without fm.mu held.
func (fm *FocusManager) notify() {
	fm.mu.Lock()
	active := fm.activeID
	var subs []focusSub
	if len(fm.subs) > 0 {
		subs = make([]focusSub, len(fm.subs))
		copy(subs, fm.subs)
	}
	cb := fm.onChange
	fm.mu.Unlock()
	for _, s := range subs {
		s.fn(active)
	}
	if cb != nil {
		cb()
	}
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
	fm.mu.Unlock()
	if changed {
		fm.notify()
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
			// idx is -1 when id was never registered (focus was handed to it with SetFocus,
			// or it is unregistered a second time after focus came back to it).
			nextIdx := idx
			if nextIdx < 0 || nextIdx >= len(fm.order) {
				nextIdx = 0
			}
			fm.activeID = fm.order[nextIdx]
		} else {
			fm.activeID = ""
		}
		changed = true
	}
	fm.mu.Unlock()
	if changed {
		fm.notify()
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
	fm.unchecked = id != "" && !slices.Contains(fm.order, id)
	fm.mu.Unlock()
	fm.notify()
}

// needsRepair reports whether focus was moved to an id that still has to be checked against
// the mounted tree (see repair).
func (fm *FocusManager) needsRepair() bool {
	fm.mu.Lock()
	defer fm.mu.Unlock()
	return fm.unchecked
}

// repair makes sure the active focus id names something that exists: a registered element or
// a mounted host node with that FocusID. Focus that was handed to an element which has since
// unmounted (an overlay giving focus back to a control that closed together with it) would
// otherwise stay on that id for good: nothing shows focus, and nothing that mounts later takes
// it, because focus is not empty. Such focus moves to the first focusable element instead
// (inside the topmost focus trap, if there is one).
//
// It must run on the render goroutine, after a commit: by then everything the commit mounted
// has registered.
func (fm *FocusManager) repair(root *layout.Node, portals []*layout.Node) {
	fm.mu.Lock()
	id := fm.activeID
	fm.unchecked = false
	exists := id == "" || slices.Contains(fm.order, id)
	fm.mu.Unlock()
	if exists || findFocusedNode(root, portals, id) != nil {
		return
	}
	candidates, trapped := collectFocusableIDs(root, portals)
	fm.mu.Lock()
	if fm.activeID != id {
		fm.mu.Unlock()
		return
	}
	switch {
	case len(candidates) > 0:
		fm.activeID = candidates[0]
	case trapped:
		// A focus trap with nothing to focus holds focus on nothing; it does not let it out.
		fm.activeID = ""
	case len(fm.order) > 0:
		fm.activeID = fm.order[0]
	default:
		fm.activeID = ""
	}
	fm.mu.Unlock()
	fm.notify()
}

// Cycle advances focus forward (delta=+1) or backward (delta=-1) in Tab order: elements with a
// positive FocusTabIndex first, in ascending order, then the rest in tree order; elements with
// a negative FocusTabIndex are skipped. The cycle stays inside the active FocusTrap (see
// focusScope) - if that trap holds nothing to focus, focus does not move at all.
func (fm *FocusManager) Cycle(root *layout.Node, portals []*layout.Node, delta int) {
	candidates, trapped := collectFocusableIDs(root, portals)
	fm.mu.Lock()
	if len(candidates) == 0 && !trapped {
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
	fm.mu.Unlock()
	if changed {
		fm.notify()
	}
}

// MoveSpatial moves keyboard focus geometrically in dir (Up, Down, Left, Right) using
// visible host node bounding Rects, staying inside the active FocusTrap (see focusScope).
// Returns true if focus moved to a different focusable node.
func (fm *FocusManager) MoveSpatial(root *layout.Node, portals []*layout.Node, dir fiber.FocusDirection) bool {
	nodes := collectFocusableNodes(root, portals)
	if len(nodes) == 0 {
		return false
	}

	activeID := fm.Active()
	var current *layout.Node
	for _, n := range nodes {
		if n.FocusID == activeID {
			current = n
			break
		}
	}
	if current == nil {
		// Nothing currently focused in the active scope: focus the first visible candidate.
		fm.SetFocus(nodes[0].FocusID)
		return nodes[0].FocusID != activeID
	}

	cur := current.Rect
	curCX := float64(cur.X) + float64(cur.W)/2.0
	curCY := float64(cur.Y) + float64(cur.H)/2.0

	var best *layout.Node
	bestScore := math.Inf(1)

	for _, cand := range nodes {
		if cand == current || cand.FocusID == current.FocusID {
			continue
		}
		score, ok := spatialScore(cur, curCX, curCY, cand.Rect, dir)
		if !ok {
			continue
		}
		if score < bestScore {
			bestScore = score
			best = cand
		}
	}
	if best == nil {
		return false
	}
	fm.SetFocus(best.FocusID)
	return true
}

// spatialScore scores candidate rect cand relative to cur along dir using W3C Spatial Navigation
// geometry: strict directional half-plane filtering, strong preference for cross-axis aligned
// corridors, and closest primary-axis edge distance.
func spatialScore(cur term.Rect, curCX, curCY float64, cand term.Rect, dir fiber.FocusDirection) (float64, bool) {
	candCX := float64(cand.X) + float64(cand.W)/2.0
	candCY := float64(cand.Y) + float64(cand.H)/2.0

	xOverlap := min(cur.X+cur.W, cand.X+cand.W) - max(cur.X, cand.X)
	yOverlap := min(cur.Y+cur.H, cand.Y+cand.H) - max(cur.Y, cand.Y)

	var primaryDist float64
	var edgeOrthoDist float64
	var centerOrtho float64

	switch dir {
	case fiber.FocusRight:
		if cand.X >= cur.X+cur.W {
			primaryDist = float64(cand.X - (cur.X + cur.W))
		} else if yOverlap > 0 && cand.X > cur.X && cand.X+cand.W > cur.X+cur.W {
			primaryDist = candCX - curCX
		} else {
			return 0, false
		}
		if yOverlap <= 0 {
			edgeOrthoDist = float64(-yOverlap)
		}
		centerOrtho = math.Abs(candCY - curCY)

	case fiber.FocusLeft:
		if cand.X+cand.W <= cur.X {
			primaryDist = float64(cur.X - (cand.X + cand.W))
		} else if yOverlap > 0 && cand.X < cur.X && cand.X+cand.W < cur.X+cur.W {
			primaryDist = curCX - candCX
		} else {
			return 0, false
		}
		if yOverlap <= 0 {
			edgeOrthoDist = float64(-yOverlap)
		}
		centerOrtho = math.Abs(candCY - curCY)

	case fiber.FocusDown:
		if cand.Y >= cur.Y+cur.H {
			primaryDist = float64(cand.Y - (cur.Y + cur.H))
		} else if xOverlap > 0 && cand.Y > cur.Y && cand.Y+cand.H > cur.Y+cur.H {
			primaryDist = candCY - curCY
		} else {
			return 0, false
		}
		if xOverlap <= 0 {
			edgeOrthoDist = float64(-xOverlap)
		}
		centerOrtho = math.Abs(candCX - curCX)

	case fiber.FocusUp:
		if cand.Y+cand.H <= cur.Y {
			primaryDist = float64(cur.Y - (cand.Y + cand.H))
		} else if xOverlap > 0 && cand.Y < cur.Y && cand.Y+cand.H < cur.Y+cur.H {
			primaryDist = curCY - candCY
		} else {
			return 0, false
		}
		if xOverlap <= 0 {
			edgeOrthoDist = float64(-xOverlap)
		}
		centerOrtho = math.Abs(candCX - curCX)

	default:
		return 0, false
	}

	if primaryDist < 0 {
		primaryDist = 0
	}
	return primaryDist + 4.0*edgeOrthoDist + 0.15*centerOrtho, true
}

func sortedPortals(portals []*layout.Node) []*layout.Node {
	if len(portals) <= 1 {
		return portals
	}
	ordered := make([]*layout.Node, len(portals))
	copy(ordered, portals)
	slices.SortStableFunc(ordered, func(a, b *layout.Node) int {
		az, bz := 0, 0
		if a != nil {
			az = a.Style.ZIndex
		}
		if b != nil {
			bz = b.Style.ZIndex
		}
		return cmp.Compare(az, bz)
	})
	return ordered
}

// focusScope returns the subtrees keyboard focus may move within, and whether a focus trap
// confines it to them.
//
// A trap is a Portal with PortalProps.FocusTrap or any host element with HostProps.FocusTrap.
// The active trap is the topmost one: portals are searched from the highest ZIndex down, then
// the main tree, and within one tree the last trap in tree order wins, a nested trap before
// the one around it. While a trap is active nothing outside it is a candidate - not even when
// the trap itself contains nothing focusable: a modal without controls still must not let Tab
// reach the page behind it.
func focusScope(root *layout.Node, portals []*layout.Node) (scope []*layout.Node, trapped bool) {
	ordered := sortedPortals(portals)
	for i := len(ordered) - 1; i >= 0; i-- {
		if trap := lastFocusTrap(ordered[i]); trap != nil {
			return []*layout.Node{trap}, true
		}
	}
	if trap := lastFocusTrap(root); trap != nil {
		return []*layout.Node{trap}, true
	}
	scope = make([]*layout.Node, 0, len(ordered)+1)
	scope = append(scope, root)
	scope = append(scope, ordered...)
	return scope, false
}

// unfocusedPasteTarget returns the element a paste is delivered to while nothing is focused
// (text pasted, or a file dropped, onto an application with no input focused): the first
// top-level element that handles paste - of the active focus trap when there is one, so a
// paste never lands on the page behind a modal, and of the tree otherwise. It is the body a
// page's paste goes to when no element has the focus.
func unfocusedPasteTarget(root *layout.Node, portals []*layout.Node) *layout.Node {
	scope, trapped := focusScope(root, portals)
	if !trapped {
		scope = scope[:1] // portals that do not trap (toasts, tooltips) are not the page
	}
	for _, n := range scope {
		if n == nil {
			continue
		}
		if n.Handlers.OnPaste != nil {
			return n
		}
		for _, ch := range n.Children {
			if ch != nil && ch.Handlers.OnPaste != nil {
				return ch
			}
		}
	}
	return nil
}

// lastFocusTrap returns the last FocusTrap node of the subtree in tree order, preferring a
// nested trap to the one that contains it.
func lastFocusTrap(n *layout.Node) *layout.Node {
	if n == nil {
		return nil
	}
	for i := len(n.Children) - 1; i >= 0; i-- {
		if trap := lastFocusTrap(n.Children[i]); trap != nil {
			return trap
		}
	}
	if n.FocusTrap {
		return n
	}
	return nil
}

// collectFocusableNodes returns the visible focusable nodes of the active focus scope in tree
// order (spatial navigation; FocusTabIndex only orders the Tab cycle).
func collectFocusableNodes(root *layout.Node, portals []*layout.Node) []*layout.Node {
	scope, _ := focusScope(root, portals)
	var out []*layout.Node
	for _, n := range scope {
		walkFocusableNodes(n, &out)
	}
	return out
}

func walkFocusableNodes(n *layout.Node, out *[]*layout.Node) {
	if n == nil {
		return
	}
	if n.Focusable && n.FocusID != "" && !n.Rect.Empty() && !n.ClipRect.Empty() {
		*out = append(*out, n)
	}
	for _, ch := range n.Children {
		walkFocusableNodes(ch, out)
	}
}

// collectFocusableIDs returns the focus IDs of the active focus scope in Tab order, and
// whether a focus trap confines focus to them.
func collectFocusableIDs(root *layout.Node, portals []*layout.Node) (ids []string, trapped bool) {
	scope, trapped := focusScope(root, portals)
	var stops []tabStop
	for _, n := range scope {
		walkTabStops(n, &stops)
	}
	if len(stops) == 0 {
		return nil, trapped
	}
	// Positive tab indexes come first, in ascending order; everything else keeps tree order.
	slices.SortStableFunc(stops, func(a, b tabStop) int {
		switch {
		case a.index > 0 && b.index > 0:
			return cmp.Compare(a.index, b.index)
		case a.index > 0:
			return -1
		case b.index > 0:
			return 1
		}
		return 0
	})
	ids = make([]string, len(stops))
	for i, st := range stops {
		ids[i] = st.id
	}
	return ids, trapped
}

type tabStop struct {
	id    string
	index int
}

// walkTabStops collects the elements Tab stops at: focusable, and not taken out of the Tab
// order by a negative FocusTabIndex (such an element still takes focus from a click, SetFocus
// or spatial navigation).
func walkTabStops(n *layout.Node, out *[]tabStop) {
	if n == nil {
		return
	}
	if n.Focusable && n.FocusID != "" && n.FocusTabIndex >= 0 {
		*out = append(*out, tabStop{id: n.FocusID, index: n.FocusTabIndex})
	}
	for _, ch := range n.Children {
		walkTabStops(ch, out)
	}
}

// findFocusedNode finds the mounted layout.Node matching activeID across portals and main tree.
func findFocusedNode(root *layout.Node, portals []*layout.Node, activeID string) *layout.Node {
	if activeID == "" {
		return nil
	}
	ordered := sortedPortals(portals)
	for i := len(ordered) - 1; i >= 0; i-- {
		if found := findNodeByFocusID(ordered[i], activeID); found != nil {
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
