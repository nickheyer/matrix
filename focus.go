package matrix

import (
	"cmp"
	"math"
	"slices"
	"sync"
)

// FocusDirection specifies a geometric direction for spatial keyboard focus navigation.
type FocusDirection uint8

// FocusDirection constants specify geometric directions for [Root.MoveFocus] and [FocusHandle.Move].
const (
	FocusUp FocusDirection = iota
	FocusDown
	FocusLeft
	FocusRight
)

// focusManager tracks active keyboard focus, Tab/Shift+Tab ordering, and modal focus traps.
type focusManager struct {
	mu        sync.Mutex
	order     []string
	activeID  string
	unchecked bool
	onChange  func(prev, next string)
	notified  string
	subs      []focusSub
	subSeq    uint64
}

type focusSub struct {
	id uint64
	fn func(activeID string)
}

func newFocusManager(onChange func(prev, next string)) *focusManager {
	return &focusManager{onChange: onChange}
}

func (fm *focusManager) Subscribe(fn func(activeID string)) func() {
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

func (fm *focusManager) notify() {
	fm.mu.Lock()
	active := fm.activeID
	prev := fm.notified
	fm.notified = active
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
		cb(prev, active)
	}
}

func (fm *focusManager) Register(id string, autoFocus bool) bool {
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

func (fm *focusManager) Unregister(id string) {
	fm.mu.Lock()
	idx := slices.Index(fm.order, id)
	if idx >= 0 {
		fm.order = append(fm.order[:idx], fm.order[idx+1:]...)
	}
	changed := false
	if fm.activeID == id {
		if len(fm.order) > 0 {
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

func (fm *focusManager) Active() string {
	fm.mu.Lock()
	defer fm.mu.Unlock()
	return fm.activeID
}

func (fm *focusManager) SetFocus(id string) {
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

func (fm *focusManager) needsRepair() bool {
	fm.mu.Lock()
	defer fm.mu.Unlock()
	return fm.unchecked
}

func (fm *focusManager) repair(root *HostNode, portals []*HostNode) {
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
		fm.activeID = ""
	case len(fm.order) > 0:
		fm.activeID = fm.order[0]
	default:
		fm.activeID = ""
	}
	fm.mu.Unlock()
	fm.notify()
}

func (fm *focusManager) Cycle(root *HostNode, portals []*HostNode, delta int) {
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

func (fm *focusManager) MoveSpatial(root *HostNode, portals []*HostNode, dir FocusDirection) bool {
	nodes := collectFocusableNodes(root, portals)
	if len(nodes) == 0 {
		return false
	}

	activeID := fm.Active()
	var current *HostNode
	for _, n := range nodes {
		if n.focusID == activeID {
			current = n
			break
		}
	}
	if current == nil {
		fm.SetFocus(nodes[0].focusID)
		return nodes[0].focusID != activeID
	}

	cur := current.rect
	curCX := float64(cur.X) + float64(cur.W)/2.0
	curCY := float64(cur.Y) + float64(cur.H)/2.0

	var best *HostNode
	bestScore := math.Inf(1)

	for _, cand := range nodes {
		if cand == current || cand.focusID == current.focusID {
			continue
		}
		score, ok := spatialScore(cur, curCX, curCY, cand.rect, dir)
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
	fm.SetFocus(best.focusID)
	return true
}

func spatialScore(cur Rect, curCX, curCY float64, cand Rect, dir FocusDirection) (float64, bool) {
	candCX := float64(cand.X) + float64(cand.W)/2.0
	candCY := float64(cand.Y) + float64(cand.H)/2.0

	xOverlap := min(cur.X+cur.W, cand.X+cand.W) - max(cur.X, cand.X)
	yOverlap := min(cur.Y+cur.H, cand.Y+cand.H) - max(cur.Y, cand.Y)

	var primaryDist float64
	var edgeOrthoDist float64
	var centerOrtho float64

	switch dir {
	case FocusRight:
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

	case FocusLeft:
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

	case FocusDown:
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

	case FocusUp:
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

func sortedPortals(portals []*HostNode) []*HostNode {
	if len(portals) == 0 {
		return nil
	}
	return orderPortals(make([]*HostNode, 0, len(portals)), portals)
}

func focusScope(root *HostNode, portals []*HostNode) (scope []*HostNode, trapped bool) {
	ordered := sortedPortals(portals)
	for i := len(ordered) - 1; i >= 0; i-- {
		if trap := lastFocusTrap(ordered[i]); trap != nil {
			return []*HostNode{trap}, true
		}
	}
	if trap := lastFocusTrap(root); trap != nil {
		return []*HostNode{trap}, true
	}
	scope = make([]*HostNode, 0, len(ordered)+1)
	scope = append(scope, root)
	scope = append(scope, ordered...)
	return scope, false
}

func unfocusedPasteTarget(root *HostNode, portals []*HostNode) *HostNode {
	scope, trapped := focusScope(root, portals)
	if !trapped {
		scope = scope[:1]
	}
	for _, n := range scope {
		if n == nil {
			continue
		}
		if n.handlers.OnPaste != nil {
			return n
		}
		for _, ch := range n.children {
			if ch != nil && ch.handlers.OnPaste != nil {
				return ch
			}
		}
	}
	return nil
}

func lastFocusTrap(n *HostNode) *HostNode {
	if n == nil {
		return nil
	}
	for i := len(n.children) - 1; i >= 0; i-- {
		if trap := lastFocusTrap(n.children[i]); trap != nil {
			return trap
		}
	}
	if n.focusTrap {
		return n
	}
	return nil
}

func collectFocusableNodes(root *HostNode, portals []*HostNode) []*HostNode {
	scope, _ := focusScope(root, portals)
	var out []*HostNode
	for _, n := range scope {
		walkFocusableNodes(n, &out)
	}
	return out
}

func walkFocusableNodes(n *HostNode, out *[]*HostNode) {
	if n == nil {
		return
	}
	if n.focusable && n.focusID != "" && !n.rect.Empty() && !n.clipRect.Empty() {
		*out = append(*out, n)
	}
	for _, ch := range n.children {
		walkFocusableNodes(ch, out)
	}
}

func collectFocusableIDs(root *HostNode, portals []*HostNode) (ids []string, trapped bool) {
	scope, trapped := focusScope(root, portals)
	var stops []tabStop
	for _, n := range scope {
		walkTabStops(n, &stops)
	}
	if len(stops) == 0 {
		return nil, trapped
	}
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

func walkTabStops(n *HostNode, out *[]tabStop) {
	if n == nil {
		return
	}
	if n.focusable && n.focusID != "" && n.focusTabIndex >= 0 {
		*out = append(*out, tabStop{id: n.focusID, index: n.focusTabIndex})
	}
	for _, ch := range n.children {
		walkTabStops(ch, out)
	}
}

func findFocusedNode(root *HostNode, portals []*HostNode, activeID string) *HostNode {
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

func findNodeByFocusID(n *HostNode, id string) *HostNode {
	if n == nil {
		return nil
	}
	if n.focusID == id {
		return n
	}
	for _, ch := range n.children {
		if found := findNodeByFocusID(ch, id); found != nil {
			return found
		}
	}
	return nil
}
