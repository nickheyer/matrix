package runtime

import (
	"math"
	"slices"
	"sync"

	"github.com/nickheyer/matrix/fiber"
	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/term"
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

// MoveSpatial moves keyboard focus geometrically in dir (Up, Down, Left, Right) using
// visible host node bounding Rects, respecting active Portal FocusTraps.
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

func collectFocusableNodes(root *layout.Node, portals []*layout.Node) []*layout.Node {
	for i := len(portals) - 1; i >= 0; i-- {
		if portals[i] != nil && portals[i].FocusTrap {
			var trapped []*layout.Node
			walkFocusableNodes(portals[i], &trapped)
			if len(trapped) > 0 {
				return trapped
			}
		}
	}
	var out []*layout.Node
	walkFocusableNodes(root, &out)
	for _, p := range portals {
		walkFocusableNodes(p, &out)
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
