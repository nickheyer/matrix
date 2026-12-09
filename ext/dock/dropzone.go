package dock

import (
	"sort"
	"sync"

	"github.com/nickheyer/matrix/term"
)

// DropPreview describes the candidate target group, drop zone, and highlight rectangle
// computed during a pointer-captured tab or window drag.
type DropPreview struct {
	TargetGroupID string
	Zone          DropZone
	Rect          term.Rect
}

// DropRegistry tracks the measured screen rectangles of all mounted tiled [KindTabs] groups
// and resolves pointer coordinates to [DropPreview] targets without relying on hit-test
// bubbling while Matrix pointer capture is active.
type DropRegistry struct {
	mu     sync.RWMutex
	groups map[string]term.Rect
}

// NewDropRegistry constructs an empty [DropRegistry].
func NewDropRegistry() *DropRegistry {
	return &DropRegistry{
		groups: make(map[string]term.Rect),
	}
}

// RegisterGroup records or updates the measured screen bounds of tab group groupID.
// Passing an empty groupID is ignored; an empty rect removes the group entry.
func (r *DropRegistry) RegisterGroup(groupID string, rect term.Rect) {
	if r == nil || groupID == "" {
		return
	}
	r.mu.Lock()
	if rect.Empty() {
		delete(r.groups, groupID)
	} else {
		r.groups[groupID] = rect
	}
	r.mu.Unlock()
}

// UnregisterGroup removes groupID from the registry.
func (r *DropRegistry) UnregisterGroup(groupID string) {
	if r == nil || groupID == "" {
		return
	}
	r.mu.Lock()
	delete(r.groups, groupID)
	r.mu.Unlock()
}

// RetainGroups removes any registered group IDs not present in activeGroupIDs.
func (r *DropRegistry) RetainGroups(activeGroupIDs map[string]bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	for id := range r.groups {
		if !activeGroupIDs[id] {
			delete(r.groups, id)
		}
	}
	r.mu.Unlock()
}

// GroupRect returns the last registered screen rectangle for groupID.
func (r *DropRegistry) GroupRect(groupID string) (term.Rect, bool) {
	if r == nil || groupID == "" {
		return term.Rect{}, false
	}
	r.mu.RLock()
	rect, ok := r.groups[groupID]
	r.mu.RUnlock()
	return rect, ok
}

// Groups returns a snapshot copy of all registered group rectangles.
func (r *DropRegistry) Groups() map[string]term.Rect {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	out := make(map[string]term.Rect, len(r.groups))
	for k, v := range r.groups {
		out[k] = v
	}
	r.mu.RUnlock()
	return out
}

// ComputeDropTarget maps screen coordinate (x, y) to a [DropPreview] against registered
// tab groups (excluding excludeGroupID when non-empty):
//   - Outer 25% of width/height -> ZoneLeft, ZoneRight, ZoneTop, or ZoneBottom with half-pane preview rect
//   - Inner 50% -> ZoneCenter with full-group preview rect
//   - Outside all groups -> ZoneNone
func (r *DropRegistry) ComputeDropTarget(x, y int, excludeGroupID string) DropPreview {
	if r == nil {
		return DropPreview{Zone: ZoneNone}
	}
	r.mu.RLock()
	ids := make([]string, 0, len(r.groups))
	for id := range r.groups {
		if id != excludeGroupID {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	var hitID string
	var hitRect term.Rect
	for _, id := range ids {
		rect := r.groups[id]
		if rect.Contains(x, y) {
			hitID = id
			hitRect = rect
			break
		}
	}
	r.mu.RUnlock()

	if hitID == "" {
		return DropPreview{Zone: ZoneNone}
	}

	zone := classifyDropZone(hitRect, x, y)
	return DropPreview{
		TargetGroupID: hitID,
		Zone:          zone,
		Rect:          zonePreviewRect(hitRect, zone),
	}
}

// ComputeSnapDropTarget checks whether screen coordinate (x, y) lies on the outer 1-cell
// perimeter edge of a registered group, returning an edge [DropPreview] for snap-to-edge
// floating window docking without interfering with interior window moves.
func (r *DropRegistry) ComputeSnapDropTarget(x, y int) DropPreview {
	if r == nil {
		return DropPreview{Zone: ZoneNone}
	}
	r.mu.RLock()
	ids := make([]string, 0, len(r.groups))
	for id := range r.groups {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var hitID string
	var hitRect term.Rect
	for _, id := range ids {
		rect := r.groups[id]
		if rect.Contains(x, y) {
			hitID = id
			hitRect = rect
			break
		}
	}
	r.mu.RUnlock()

	if hitID == "" || hitRect.W < 3 || hitRect.H < 3 {
		return DropPreview{Zone: ZoneNone}
	}

	var zone DropZone
	switch {
	case x == hitRect.X:
		zone = ZoneLeft
	case x == hitRect.X+hitRect.W-1:
		zone = ZoneRight
	case y == hitRect.Y:
		zone = ZoneTop
	case y == hitRect.Y+hitRect.H-1:
		zone = ZoneBottom
	default:
		return DropPreview{Zone: ZoneNone}
	}

	return DropPreview{
		TargetGroupID: hitID,
		Zone:          zone,
		Rect:          zonePreviewRect(hitRect, zone),
	}
}

func classifyDropZone(rect term.Rect, x, y int) DropZone {
	if rect.Empty() {
		return ZoneNone
	}
	rx := x - rect.X
	ry := y - rect.Y

	dLeft := (float64(rx) + 0.5) / float64(rect.W)
	dRight := (float64(rect.W-1-rx) + 0.5) / float64(rect.W)
	dTop := (float64(ry) + 0.5) / float64(rect.H)
	dBottom := (float64(rect.H-1-ry) + 0.5) / float64(rect.H)

	const edgeThreshold = 0.25
	bestZone := ZoneCenter
	bestDist := edgeThreshold

	candidates := []struct {
		zone DropZone
		dist float64
	}{
		{ZoneLeft, dLeft},
		{ZoneRight, dRight},
		{ZoneTop, dTop},
		{ZoneBottom, dBottom},
	}
	for _, c := range candidates {
		if c.dist < bestDist {
			bestDist = c.dist
			bestZone = c.zone
		}
	}
	return bestZone
}

func zonePreviewRect(rect term.Rect, zone DropZone) term.Rect {
	if rect.Empty() {
		return term.Rect{}
	}
	switch zone {
	case ZoneLeft:
		return term.Rect{X: rect.X, Y: rect.Y, W: max(1, rect.W/2), H: rect.H}
	case ZoneRight:
		half := max(1, rect.W/2)
		return term.Rect{X: rect.X + rect.W - half, Y: rect.Y, W: half, H: rect.H}
	case ZoneTop:
		return term.Rect{X: rect.X, Y: rect.Y, W: rect.W, H: max(1, rect.H/2)}
	case ZoneBottom:
		half := max(1, rect.H/2)
		return term.Rect{X: rect.X, Y: rect.Y + rect.H - half, W: rect.W, H: half}
	case ZoneCenter:
		return rect
	default:
		return term.Rect{}
	}
}
