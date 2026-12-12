package matrix

import (
	"fmt"
	"math/bits"
	"runtime/debug"
	"time"
	"unsafe"
)

func (r *reconciler) commitRoot(finishedWork *fiber, committedLanes laneMask) {
	r.committing = true
	defer func() { r.committing = false }()

	clear(r.pendingLayoutDestroys)
	r.pendingLayoutDestroys = r.pendingLayoutDestroys[:0]
	clear(r.pendingLayoutEffects)
	r.pendingLayoutEffects = r.pendingLayoutEffects[:0]

	for _, q := range r.passQueues {
		q.commitProcessed()
	}
	clear(r.passQueues)
	r.passQueues = r.passQueues[:0]
	for lanes := committedLanes; lanes != noLanes; {
		idx := bits.TrailingZeros32(uint32(lanes))
		lanes &^= 1 << idx
		r.laneCommitSeq[idx] = r.passStartSeq
	}

	r.insertionEffects = r.insertionEffects[:0]
	r.collectInsertionEffects(finishedWork)
	r.runEffects(r.insertionEffects)
	clear(r.insertionEffects)
	r.insertionEffects = r.insertionEffects[:0]

	r.hostSync = r.hostSync[:0]
	r.commitMutationEffects(finishedWork, false)
	for _, hp := range r.hostSync {
		r.syncHostChildren(hp)
	}
	clear(r.hostSync)
	r.hostSync = r.hostSync[:0]

	r.portalScratch = r.portalScratch[:0]
	collectPortals(finishedWork, &r.portalScratch)

	r.mu.Lock()
	r.commitSeq = r.renderSeq
	r.root.current = finishedWork
	r.root.host.setPortals(r.portalScratch)
	remaining := mergeLanes(finishedWork.Lanes, finishedWork.ChildLanes)
	for _, s := range r.pendingSchedules {
		remaining = mergeLanes(remaining, s.lane)
	}
	if len(r.pendingErrors) > 0 {
		remaining = mergeLanes(remaining, syncLane)
	}
	r.root.pendingLanes = remaining
	r.pendingMirror.Store(uint32(remaining))
	r.root.suspendedLanes &= remaining
	r.root.expiredLanes = removeLanes(r.root.expiredLanes, committedLanes) & remaining
	for i := 0; i < 32; i++ {
		if !includesSomeLane(remaining, laneMask(1<<i)) {
			r.root.expirationTimes[i] = time.Time{}
		}
	}
	r.mu.Unlock()
	clear(r.portalScratch)

	r.root.host.resetAfterCommit()

	for _, d := range r.pendingLayoutDestroys {
		r.callCleanup(d.owner, d.fn)
	}
	clear(r.pendingLayoutDestroys)
	r.pendingLayoutDestroys = r.pendingLayoutDestroys[:0]
	for _, f := range r.refAttach {
		r.attachRef(f)
	}
	clear(r.refAttach)
	r.refAttach = r.refAttach[:0]
	r.runEffects(r.pendingLayoutEffects)
	clear(r.pendingLayoutEffects)
	r.pendingLayoutEffects = r.pendingLayoutEffects[:0]
	for _, f := range r.profiled {
		r.reportProfile(f)
	}
	clear(r.profiled)
	r.profiled = r.profiled[:0]

	if len(r.stagedPassives) > 0 {
		r.mu.Lock()
		r.pendingPassiveEffects = append(r.pendingPassiveEffects, r.stagedPassives...)
		r.pendingPassiveMarks = append(r.pendingPassiveMarks, len(r.pendingPassiveEffects))
		r.mu.Unlock()
		clear(r.stagedPassives)
		r.stagedPassives = r.stagedPassives[:0]
	}
}

func (r *reconciler) commitMutationEffects(f *fiber, inHidden bool) {
	if f == nil {
		return
	}

	if f.Flags&flagChildDeletion != 0 {
		for _, del := range f.Deletions {
			r.collectSubtreeCleanups(del, true)
		}
		clear(f.Deletions)
		f.Deletions = f.Deletions[:0]
		r.markHostSync(f)
	}
	if f.Flags&flagPlacement != 0 {
		r.markHostSync(f.Return)
	}

	if f.Tag == tagOffscreen {
		if f.Flags&flagVisibility != 0 {
			r.markHostSync(f.Return)
		}
		if f.Hidden {
			if f.Flags&flagVisibility != 0 && !inHidden {
				r.collectSubtreeCleanups(f, false)
			}
			if f.SubtreeFlags&^flagStaticMask != flagNone {
				r.commitMutationEffectsChildren(f, true)
			}
			return
		}
		if f.Flags&flagVisibility != 0 && !inHidden {
			if f.SubtreeFlags&^flagStaticMask != flagNone {
				r.commitMutationEffectsChildren(f, false)
			}
			r.reappearSubtreeEffects(f)
			return
		}
	}

	if f.SubtreeFlags&^flagStaticMask != flagNone {
		r.commitMutationEffectsChildren(f, inHidden)
	}

	if f.Flags&flagRef != 0 && !inHidden {
		if node, ok := f.StateNode.(*HostNode); ok {
			r.detachRef(node)
		}
		r.refAttach = append(r.refAttach, f)
	}
	if f.Flags&flagProfile != 0 && !inHidden {
		r.profiled = append(r.profiled, f)
	}

	if f.Flags&(flagUpdate|flagCallbacks|flagRepaint) != 0 {
		r.commitHostUpdate(f, inHidden)
	}

	if len(f.effects) > 0 {
		if !inHidden {
			r.mu.Lock()
			for _, eff := range f.effects {
				if eff.state != nil {
					eff.state.mu.Lock()
					eff.state.cleaned = false
					eff.state.mu.Unlock()
				}
				eff.queuedPass = r.passSeq
				switch eff.kind {
				case effectInsertion:
				case effectLayout:
					r.pendingLayoutEffects = append(r.pendingLayoutEffects, eff)
				default:
					r.stagedPassives = append(r.stagedPassives, eff)
				}
			}
			r.mu.Unlock()
		}
		clear(f.effects)
		f.effects = f.effects[:0]
	}
}

func (r *reconciler) commitHostUpdate(f *fiber, inHidden bool) {
	node, ok := f.StateNode.(*HostNode)
	if !ok || node == nil {
		return
	}
	switch props := f.PendingProps.(type) {
	case PortalProps:
		if f.Flags&flagUpdate != 0 {
			r.root.host.updatePortal(node, props)
		}
	case Props:
		var prev *Props
		if f.Alternate != nil {
			prev, _ = hostPropsView(f.Alternate.MemoizedProps)
		}
		r.root.host.commitUpdate(node, prev, &props, f.Flags, !inHidden)
	}
}

func (r *reconciler) commitMutationEffectsChildren(f *fiber, inHidden bool) {
	for ch := f.Child; ch != nil; ch = ch.Sibling {
		r.commitMutationEffects(ch, inHidden)
	}
}

func (r *reconciler) reappearSubtreeEffects(f *fiber) {
	if f == nil {
		return
	}
	for ch := f.Child; ch != nil; ch = ch.Sibling {
		if ch.Tag == tagOffscreen && ch.Hidden {
			continue
		}
		r.reappearSubtreeEffects(ch)
	}
	for hk := f.memoizedState; hk != nil; hk = hk.next {
		eff, ok := hk.memoizedState.(*effect)
		if !ok || eff == nil || eff.create == nil || eff.state == nil || eff.kind == effectInsertion {
			continue
		}
		eff.state.mu.Lock()
		eff.state.cleaned = false
		active := eff.state.active
		eff.state.mu.Unlock()
		if active || eff.queuedPass == r.passSeq {
			continue
		}
		eff.queuedPass = r.passSeq
		r.mu.Lock()
		if eff.kind == effectLayout {
			r.pendingLayoutEffects = append(r.pendingLayoutEffects, eff)
		} else {
			r.stagedPassives = append(r.stagedPassives, eff)
		}
		r.mu.Unlock()
	}
}

func (r *reconciler) collectSubtreeCleanups(f *fiber, unmount bool) {
	if f == nil {
		return
	}
	if unmount {
		f.unmounted = true
		if f.Alternate != nil {
			f.Alternate.unmounted = true
		}
		if node, ok := f.StateNode.(*HostNode); ok && f.Tag != tagPortal {
			r.detachRef(node)
		}
	}
	for ch := f.Child; ch != nil; ch = ch.Sibling {
		r.collectSubtreeCleanups(ch, unmount)
	}
	for hk := f.memoizedState; hk != nil; hk = hk.next {
		if unmount && hk.queue != nil {
			hk.queue.kill()
		}
		if eff, ok := hk.memoizedState.(*effect); ok && eff != nil && eff.state != nil {
			// Hiding an Activity suspends its layout and passive effects only: nothing brings
			// an insertion effect back when the Activity is shown again.
			if !unmount && eff.kind == effectInsertion {
				continue
			}
			eff.state.mu.Lock()
			eff.state.active = false
			eff.state.cleaned = true
			destroy := eff.state.destroy
			eff.state.destroy = nil
			eff.state.mu.Unlock()
			if destroy != nil {
				if eff.kind != effectPassive {
					r.pendingLayoutDestroys = append(r.pendingLayoutDestroys, ownedCleanup{fn: destroy, owner: f})
				} else {
					r.mu.Lock()
					r.pendingDestroyEffects = append(r.pendingDestroyEffects, ownedCleanup{fn: destroy, owner: f})
					r.mu.Unlock()
				}
			}
		}
	}
}

func (r *reconciler) markHostSync(f *fiber) {
	for cur := f; cur != nil; cur = cur.Return {
		switch cur.Tag {
		case tagHostComponent, tagPortal, tagHostRoot:
			if cur.hostSyncSeq != r.passSeq {
				cur.hostSyncSeq = r.passSeq
				r.hostSync = append(r.hostSync, cur)
			}
			return
		}
	}
}

func (r *reconciler) syncHostChildren(parent *fiber) {
	var node *HostNode
	if parent.Tag == tagHostRoot {
		node = r.root.host.Root
	} else {
		node, _ = parent.StateNode.(*HostNode)
	}
	if node == nil {
		return
	}
	r.hostScratch = r.hostScratch[:0]
	collectDirectHostChildren(parent, &r.hostScratch)
	r.root.host.syncChildren(node, r.hostScratch)
	clear(r.hostScratch)
}

func collectDirectHostChildren(f *fiber, out *[]*HostNode) {
	for ch := f.Child; ch != nil; ch = ch.Sibling {
		if ch.Tag == tagOffscreen && ch.Hidden {
			continue
		}
		switch ch.Tag {
		case tagHostComponent, tagHostText, tagHostCanvas:
			if hn, ok := ch.StateNode.(*HostNode); ok {
				*out = append(*out, hn)
			}
		case tagPortal:
			continue
		default:
			collectDirectHostChildren(ch, out)
		}
	}
}

func collectPortals(f *fiber, out *[]*HostNode) {
	if f == nil {
		return
	}
	if f.Tag == tagOffscreen && f.Hidden {
		return
	}
	if f.Tag == tagPortal {
		if pn, ok := f.StateNode.(*HostNode); ok {
			*out = append(*out, pn)
		}
	}
	if f.SubtreeFlags&flagPortalStatic == 0 {
		return
	}
	for ch := f.Child; ch != nil; ch = ch.Sibling {
		collectPortals(ch, out)
	}
}

func appendInitialHostChildren(parent *HostNode, f *fiber) {
	var children []*HostNode
	collectDirectHostChildren(f, &children)
	for _, ch := range children {
		parent.appendChild(ch)
	}
}

func (r *reconciler) FlushPassiveEffects() {
	r.mu.Lock()
	destroys := r.pendingDestroyEffects
	r.pendingDestroyEffects = nil
	passives := r.pendingPassiveEffects
	r.pendingPassiveEffects = nil
	marks := r.pendingPassiveMarks
	r.pendingPassiveMarks = nil
	r.mu.Unlock()

	for _, d := range destroys {
		r.callCleanup(d.owner, d.fn)
	}
	start := 0
	for _, end := range marks {
		r.runEffects(passives[start:end])
		start = end
	}
}

func (r *reconciler) runEffects(effs []*effect) {
	for _, eff := range effs {
		r.destroyEffect(eff)
	}
	for _, eff := range effs {
		r.createEffect(eff)
	}
}

func (r *reconciler) destroyEffect(eff *effect) {
	if eff == nil || eff.state == nil {
		return
	}
	eff.state.mu.Lock()
	prevDestroy := eff.state.destroy
	eff.state.destroy = nil
	eff.state.active = false
	eff.state.mu.Unlock()

	if prevDestroy != nil {
		r.callCleanup(eff.fiber, prevDestroy)
	}
}

func (r *reconciler) createEffect(eff *effect) {
	if eff == nil || eff.state == nil {
		return
	}
	eff.state.mu.Lock()
	wasCleaned := eff.state.cleaned
	eff.state.mu.Unlock()
	if wasCleaned || eff.create == nil {
		return
	}
	if eff.strictDoubleMount {
		if d1, ok := r.callCreate(eff); ok && d1 != nil {
			r.callCleanup(eff.fiber, d1)
		}
		eff.strictDoubleMount = false
	}
	newDestroy, ok := r.callCreate(eff)
	if !ok {
		return
	}
	eff.state.mu.Lock()
	if eff.state.cleaned {
		eff.state.mu.Unlock()
		if newDestroy != nil {
			r.callCleanup(eff.fiber, newDestroy)
		}
		return
	}
	eff.state.destroy = newDestroy
	eff.state.active = true
	eff.state.mu.Unlock()
}

func (r *reconciler) callCreate(eff *effect) (cl Cleanup, ok bool) {
	defer func() {
		if rec := recover(); rec != nil {
			cl, ok = nil, false
			r.captureEffectError(eff.fiber, rec)
		}
	}()
	return eff.create(), true
}

func (r *reconciler) callCleanup(owner *fiber, fn Cleanup) {
	defer func() {
		if rec := recover(); rec != nil {
			r.captureEffectError(owner, rec)
		}
	}()
	fn()
}

func (r *reconciler) captureEffectError(owner *fiber, rec any) {
	if r.unmounting.Load() {
		return
	}
	err, ok := rec.(error)
	if !ok {
		err = fmt.Errorf("%v", rec)
	}
	stack := string(debug.Stack())

	r.mu.Lock()
	r.pendingErrors = append(r.pendingErrors, effectError{owner: owner, err: err, stack: stack})
	r.markRootUpdated(syncLane)
	cb := r.onSchedule
	r.mu.Unlock()
	if cb != nil {
		cb(syncLane)
	}
}

func (r *reconciler) routeEffectError(e effectError) {
	for cur := e.owner; cur != nil; cur = cur.Return {
		if cur.Tag != tagErrorBoundary || cur.unmounted {
			continue
		}
		if cur.CapturedError != nil || (cur.Alternate != nil && cur.Alternate.CapturedError != nil) {
			if props, ok := cur.PendingProps.(ErrorBoundaryProps); ok && props.OnError != nil {
				props.OnError(e.err, e.stack)
			}
			return
		}
		cur.CapturedError = e.err
		cur.CapturedStack = e.stack
		if cur.Alternate != nil {
			cur.Alternate.CapturedError = e.err
			cur.Alternate.CapturedStack = e.stack
		}
		if props, ok := cur.PendingProps.(ErrorBoundaryProps); ok && props.OnError != nil {
			props.OnError(e.err, e.stack)
		}
		markUpdateLaneFromFiberToRoot(cur, syncLane)
		return
	}
	if r.fatal == nil {
		r.fatal = &e
	}
}

func (r *reconciler) Unmount() {
	r.unmounting.Store(true)
	r.mu.Lock()
	cur := r.root.current
	r.mu.Unlock()
	if cur != nil {
		r.collectSubtreeCleanups(cur, true)
	}
	// The walk above detached the refs of the committed tree in tree order; what is left
	// belongs to nodes that are not part of it.
	for node := range r.attachedRefs {
		r.detachRef(node)
	}
	for _, d := range r.pendingLayoutDestroys {
		safeCallCleanup(d.fn)
	}
	clear(r.pendingLayoutDestroys)
	r.pendingLayoutDestroys = r.pendingLayoutDestroys[:0]
	r.FlushPassiveEffects()
}

func safeCallCleanup(fn Cleanup) {
	defer func() {
		_ = recover()
	}()
	fn()
}

var (
	hostPropsSample any = Props{}
	hostPropsType       = (*[2]unsafe.Pointer)(unsafe.Pointer(&hostPropsSample))[0]
	noHostProps     Props
)

func hostPropsView(v any) (props *Props, ok bool) {
	words := (*[2]unsafe.Pointer)(unsafe.Pointer(&v))
	if words[0] != hostPropsType {
		return &noHostProps, false
	}
	return (*Props)(words[1]), true
}

func diffHostProps(a, b *Props) fiberFlags {
	if a.Text != b.Text ||
		a.ScrollX != b.ScrollX ||
		a.ScrollY != b.ScrollY ||
		a.ID != b.ID ||
		a.Focusable != b.Focusable ||
		a.TabIndex != b.TabIndex ||
		a.FocusTrap != b.FocusTrap ||
		a.Cursor != b.Cursor ||
		!a.Style.Equal(b.Style) {
		return flagUpdate
	}
	if a.OnLayout == nil && b.OnLayout != nil {
		return flagUpdate
	}
	var flags fiberFlags
	if a.CanvasDraw != nil || b.CanvasDraw != nil {
		flags |= flagCallbacks
		if b.CanvasVersion == 0 || a.CanvasVersion != b.CanvasVersion || (a.CanvasDraw == nil) != (b.CanvasDraw == nil) {
			flags |= flagRepaint
		}
	}
	if a.hasHandlers() || b.hasHandlers() ||
		a.OnLayout != nil || b.OnLayout != nil ||
		a.CanvasOcclude != nil || b.CanvasOcclude != nil {
		flags |= flagCallbacks
	}
	return flags
}

func hostPropsOnlyPositionChanged(a, b *Props) bool {
	if a.Text != b.Text ||
		a.ScrollX != b.ScrollX ||
		a.ScrollY != b.ScrollY ||
		a.ID != b.ID ||
		a.Focusable != b.Focusable ||
		a.TabIndex != b.TabIndex ||
		a.FocusTrap != b.FocusTrap ||
		a.Cursor != b.Cursor ||
		a.CanvasDraw != nil || b.CanvasDraw != nil {
		return false
	}
	sa, sb := a.Style, b.Style
	sa.Top, sb.Top = OptInt{}, OptInt{}
	sa.Right, sb.Right = OptInt{}, OptInt{}
	sa.Bottom, sb.Bottom = OptInt{}, OptInt{}
	sa.Left, sb.Left = OptInt{}, OptInt{}
	sa.ZIndex, sb.ZIndex = 0, 0
	return sa.Equal(sb)
}

type attachedRef struct {
	ref     any
	cleanup Cleanup
	owner   *fiber
}

func refChanged(prev, next any) bool {
	return !valuesEqual(prev, next)
}

func (r *reconciler) attachRef(f *fiber) {
	node, ok := f.StateNode.(*HostNode)
	props, _ := hostPropsView(f.PendingProps)
	if !ok || node == nil || props.Ref == nil {
		return
	}
	at := attachedRef{ref: props.Ref, owner: f}
	switch ref := props.Ref.(type) {
	case *Ref[*HostNode]:
		ref.Current = node
	case func(*HostNode):
		r.callRef(f, func() { ref(node) })
	case func(*HostNode) Cleanup:
		r.callRef(f, func() { at.cleanup = ref(node) })
	default:
		return
	}
	if r.attachedRefs == nil {
		r.attachedRefs = make(map[*HostNode]attachedRef)
	}
	r.attachedRefs[node] = at
}

func (r *reconciler) detachRef(node *HostNode) {
	at, ok := r.attachedRefs[node]
	if !ok {
		return
	}
	delete(r.attachedRefs, node)
	if at.cleanup != nil {
		r.callCleanup(at.owner, at.cleanup)
		return
	}
	switch ref := at.ref.(type) {
	case *Ref[*HostNode]:
		ref.Current = nil
	case func(*HostNode):
		r.callRef(at.owner, func() { ref(nil) })
	case func(*HostNode) Cleanup:
		r.callRef(at.owner, func() { ref(nil) })
	}
}

func (r *reconciler) callRef(owner *fiber, fn func()) {
	defer func() {
		if rec := recover(); rec != nil {
			r.captureEffectError(owner, rec)
		}
	}()
	fn()
}

func (r *reconciler) collectInsertionEffects(f *fiber) {
	if f == nil {
		return
	}
	if f.SubtreeFlags&flagInsertion != 0 {
		for ch := f.Child; ch != nil; ch = ch.Sibling {
			r.collectInsertionEffects(ch)
		}
	}
	for _, eff := range f.effects {
		if eff.kind != effectInsertion {
			continue
		}
		if eff.state != nil {
			eff.state.mu.Lock()
			eff.state.cleaned = false
			eff.state.mu.Unlock()
		}
		r.insertionEffects = append(r.insertionEffects, eff)
	}
}

func (r *reconciler) reportProfile(f *fiber) {
	props, _ := f.PendingProps.(ProfilerProps)
	if props.OnRender == nil {
		return
	}
	phase := "update"
	if f.Flags&flagProfileMount != 0 {
		phase = "mount"
	}
	r.callRef(f, func() { props.OnRender(props.ID, phase, f.passDuration, f.TreeBaseDuration) })
}
