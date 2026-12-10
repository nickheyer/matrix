package fiber

import "github.com/nickheyer/matrix/internal/vdom"

// reconcileChildFibers implements React's ReactChildFiber.js two-pass keyed reconciliation algorithm.
// It preserves component instances and Hook state when children are reordered, inserted, or removed.
func reconcileChildFibers(returnFiber, currentFirstChild *Fiber, newChildren []vdom.Node, lanes Lanes) *Fiber {
	if len(newChildren) == 0 {
		deleteRemainingChildren(returnFiber, currentFirstChild)
		return nil
	}

	if len(newChildren) == 1 {
		if el, ok := newChildren[0].(*vdom.Element); ok && el != nil {
			child := reconcileSingleElement(returnFiber, currentFirstChild, el, lanes)
			if child != nil {
				child.Return = returnFiber
				child.Index = 0
			}
			return child
		}
		deleteRemainingChildren(returnFiber, currentFirstChild)
		return nil
	}

	return reconcileChildrenArray(returnFiber, currentFirstChild, newChildren, lanes)
}

func reconcileSingleElement(returnFiber, currentFirstChild *Fiber, el *vdom.Element, lanes Lanes) *Fiber {
	key := el.Key
	child := currentFirstChild
	for child != nil {
		if child.Key == key {
			if sameElementType(child, el) {
				deleteRemainingChildren(returnFiber, child.Sibling)
				existing := useFiber(child, el)
				existing.Return = returnFiber
				inheritMode(existing, returnFiber)
				return existing
			}
			// Key matched but type changed — delete old and remaining siblings.
			deleteRemainingChildren(returnFiber, child)
			break
		} else {
			deleteChild(returnFiber, child)
		}
		child = child.Sibling
	}

	created := createFiberFromElement(el, lanes)
	created.Return = returnFiber
	inheritMode(created, returnFiber)
	created.Flags |= Placement
	return created
}

func reconcileChildrenArray(returnFiber, currentFirstChild *Fiber, newChildren []vdom.Node, lanes Lanes) *Fiber {
	var resultingFirstChild *Fiber
	var previousNewFiber *Fiber

	oldFiber := currentFirstChild
	lastPlacedIndex := 0
	newIdx := 0
	var nextOldFiber *Fiber

	// Pass 1: Fast linear scan while keys match.
	for ; oldFiber != nil && newIdx < len(newChildren); newIdx++ {
		if oldFiber.Index > newIdx {
			nextOldFiber = oldFiber
			oldFiber = nil
		} else {
			nextOldFiber = oldFiber.Sibling
		}

		el, _ := newChildren[newIdx].(*vdom.Element)
		newFiber := updateSlot(returnFiber, oldFiber, el, lanes)
		if newFiber == nil {
			// Key mismatch -> drop out of fast pass into Pass 2 map lookup.
			if oldFiber == nil {
				oldFiber = nextOldFiber
			}
			break
		}
		if oldFiber != nil && newFiber.Alternate == nil {
			// We matched key but replaced type; delete old fiber.
			deleteChild(returnFiber, oldFiber)
		}
		lastPlacedIndex = placeChild(newFiber, lastPlacedIndex, newIdx)
		if previousNewFiber == nil {
			resultingFirstChild = newFiber
		} else {
			previousNewFiber.Sibling = newFiber
		}
		previousNewFiber = newFiber
		oldFiber = nextOldFiber
	}

	// Fast exit 1: New children exhausted -> delete leftover old children.
	if newIdx == len(newChildren) {
		deleteRemainingChildren(returnFiber, oldFiber)
		return resultingFirstChild
	}

	// Fast exit 2: Old children exhausted -> mount remaining new children.
	if oldFiber == nil {
		for ; newIdx < len(newChildren); newIdx++ {
			el, _ := newChildren[newIdx].(*vdom.Element)
			if el == nil {
				continue
			}
			newFiber := createFiberFromElement(el, lanes)
			newFiber.Return = returnFiber
			inheritMode(newFiber, returnFiber)
			lastPlacedIndex = placeChild(newFiber, lastPlacedIndex, newIdx)
			if previousNewFiber == nil {
				resultingFirstChild = newFiber
			} else {
				previousNewFiber.Sibling = newFiber
			}
			previousNewFiber = newFiber
		}
		return resultingFirstChild
	}

	// Pass 2: Build O(1) lookup map of remaining old fibers keyed by Key (or Index if unkeyed).
	remainingOld := oldFiber
	existingChildren := mapRemainingChildren(returnFiber, remainingOld)
	for ; newIdx < len(newChildren); newIdx++ {
		el, _ := newChildren[newIdx].(*vdom.Element)
		if el == nil {
			continue
		}
		newFiber := updateFromMap(existingChildren, returnFiber, newIdx, el, lanes)
		if newFiber != nil {
			if newFiber.Alternate != nil {
				// Matched an existing fiber; remove from deletion map.
				if el.Key != "" {
					delete(existingChildren, el.Key)
				} else {
					delete(existingChildren, newIdx)
				}
			}
			lastPlacedIndex = placeChild(newFiber, lastPlacedIndex, newIdx)
			if previousNewFiber == nil {
				resultingFirstChild = newFiber
			} else {
				previousNewFiber.Sibling = newFiber
			}
			previousNewFiber = newFiber
		}
	}

	// Any old fibers still in the map were removed. They are deleted in sibling order, never in
	// map iteration order: the order of Deletions is the order their cleanups run in, and it
	// must be the same on every run.
	if len(existingChildren) > 0 {
		for ch := remainingOld; ch != nil; ch = ch.Sibling {
			if existingChildren[childMapKey(ch)] == ch {
				deleteChild(returnFiber, ch)
			}
		}
	}

	return resultingFirstChild
}

func updateSlot(returnFiber, oldFiber *Fiber, el *vdom.Element, lanes Lanes) *Fiber {
	if el == nil {
		return nil
	}
	var key string
	if oldFiber != nil {
		key = oldFiber.Key
	}
	if el.Key != key {
		return nil
	}
	return updateElement(returnFiber, oldFiber, el, lanes)
}

func updateFromMap(existing map[any]*Fiber, returnFiber *Fiber, newIdx int, el *vdom.Element, lanes Lanes) *Fiber {
	var matched *Fiber
	if el.Key != "" {
		matched = existing[el.Key]
	} else {
		matched = existing[newIdx]
	}
	return updateElement(returnFiber, matched, el, lanes)
}

func updateElement(returnFiber, current *Fiber, el *vdom.Element, lanes Lanes) *Fiber {
	if current != nil && sameElementType(current, el) {
		existing := useFiber(current, el)
		existing.Return = returnFiber
		inheritMode(existing, returnFiber)
		return existing
	}
	created := createFiberFromElement(el, lanes)
	created.Return = returnFiber
	inheritMode(created, returnFiber)
	return created
}

func useFiber(current *Fiber, el *vdom.Element) *Fiber {
	clone := createWorkInProgress(current, el.Props)
	clone.Index = 0
	clone.Sibling = nil
	clone.RenderFn = el.Render
	clone.CompareFn = el.Compare
	clone.PendingChild = el.Children
	clone.Name = el.Name
	return clone
}

func placeChild(newFiber *Fiber, lastPlacedIndex, newIndex int) int {
	newFiber.Index = newIndex
	current := newFiber.Alternate
	if current != nil {
		oldIndex := current.Index
		if oldIndex < lastPlacedIndex {
			// Fiber moved right relative to previous matched sibling.
			newFiber.Flags |= Placement
			return lastPlacedIndex
		}
		return oldIndex
	}
	// Newly mounted fiber.
	newFiber.Flags |= Placement
	return lastPlacedIndex
}

func deleteChild(returnFiber, childToDelete *Fiber) {
	returnFiber.Deletions = append(returnFiber.Deletions, childToDelete)
	returnFiber.Flags |= ChildDeletion
}

func deleteRemainingChildren(returnFiber, currentFirstChild *Fiber) {
	for ch := currentFirstChild; ch != nil; ch = ch.Sibling {
		deleteChild(returnFiber, ch)
	}
}

// mapRemainingChildren indexes the old fibers that the linear pass did not consume by key (or
// by index when unkeyed). Of two old siblings sharing a key only the later one can be found
// again; the earlier one is deleted here and now, or it would be neither matched nor deleted
// and its effects and state would leak.
func mapRemainingChildren(returnFiber, currentFirstChild *Fiber) map[any]*Fiber {
	m := make(map[any]*Fiber)
	for ch := currentFirstChild; ch != nil; ch = ch.Sibling {
		k := childMapKey(ch)
		if prev, dup := m[k]; dup {
			deleteChild(returnFiber, prev)
		}
		m[k] = ch
	}
	return m
}

func childMapKey(f *Fiber) any {
	if f.Key != "" {
		return f.Key
	}
	return f.Index
}

// inheritMode gives child the mode of the parent it is being rendered under. Every path that
// hands a fiber to the work loop goes through here, so a mode change at the root (StrictMode
// toggled on a mounted tree) reaches whatever renders next.
func inheritMode(child, parent *Fiber) {
	child.Mode = parent.Mode
	if child.Tag == StrictMode {
		child.Mode |= ModeStrict
	}
}

func sameElementType(f *Fiber, el *vdom.Element) bool {
	if f == nil || el == nil {
		return false
	}
	return f.TypeID == el.TypeID && tagMatchesKind(f.Tag, el.Kind)
}

func tagMatchesKind(tag WorkTag, kind vdom.ElementKind) bool {
	switch kind {
	case vdom.KindHostBox:
		return tag == HostComponent
	case vdom.KindHostText:
		return tag == HostText
	case vdom.KindHostCanvas:
		return tag == HostCanvas
	case vdom.KindFunction:
		return tag == FunctionComponent
	case vdom.KindMemo:
		return tag == MemoComponent
	case vdom.KindFragment:
		return tag == Fragment
	case vdom.KindContextProvider:
		return tag == ContextProvider
	case vdom.KindPortal:
		return tag == Portal
	case vdom.KindErrorBoundary:
		return tag == ErrorBoundary
	case vdom.KindSuspense:
		return tag == Suspense
	case vdom.KindOffscreen:
		return tag == OffscreenComponent
	case vdom.KindStrictMode:
		return tag == StrictMode
	default:
		return false
	}
}
