package matrix

import (
	"io"
	"slices"
	"time"
)

type mouseDispatchKind uint8

const (
	mouseClick mouseDispatchKind = iota
	mouseDown
	mouseUp
	mouseMove
	mouseWheel
)

func eventPath(target *HostNode) []*HostNode {
	var nodes []*HostNode
	for n := target; n != nil; n = n.parent {
		nodes = append(nodes, n)
	}
	for i, j := 0, len(nodes)-1; i < j; i, j = i+1, j-1 {
		nodes[i], nodes[j] = nodes[j], nodes[i]
	}
	return nodes
}

func walkEventPath(target *HostNode, visit func(n *HostNode, phase EventPhase, capture bool) (stopped bool)) {
	nodes := eventPath(target)
	for _, n := range nodes {
		phase := PhaseCapture
		if n == target {
			phase = PhaseTarget
		}
		if visit(n, phase, true) {
			return
		}
	}
	for i := len(nodes) - 1; i >= 0; i-- {
		n := nodes[i]
		phase := PhaseBubble
		if n == target {
			phase = PhaseTarget
		}
		if visit(n, phase, false) {
			return
		}
	}
}

func pickMouseHandler(h *eventHandlers, kind mouseDispatchKind, capture bool) func(*MouseEvent) {
	switch kind {
	case mouseClick:
		if capture {
			return h.OnClickCapture
		}
		return h.OnClick
	case mouseDown:
		if capture {
			return h.OnMouseDownCapture
		}
		return h.OnMouseDown
	case mouseUp:
		if capture {
			return h.OnMouseUpCapture
		}
		return h.OnMouseUp
	case mouseMove:
		if capture {
			return h.OnMouseMoveCapture
		}
		return h.OnMouseMove
	case mouseWheel:
		if capture {
			return h.OnWheelCapture
		}
		return h.OnWheel
	default:
		return nil
	}
}

func dispatchMouseEvent(target *HostNode, ev *MouseEvent, kind mouseDispatchKind) {
	if ev.TimeStamp.IsZero() {
		ev.TimeStamp = time.Now()
	}
	ev.Target = target
	walkEventPath(target, func(n *HostNode, phase EventPhase, capture bool) bool {
		ev.CurrentTarget = n
		ev.Phase = phase
		ev.LocalX = ev.X - n.contentRect.X
		ev.LocalY = ev.Y - n.contentRect.Y
		if fn := pickMouseHandler(&n.handlers, kind, capture); fn != nil {
			fn(ev)
		}
		return ev.stopped
	})
}

func dispatchKeyEvent(target *HostNode, ev *KeyEvent) {
	if ev.TimeStamp.IsZero() {
		ev.TimeStamp = time.Now()
	}
	ev.Target = target
	walkEventPath(target, func(n *HostNode, phase EventPhase, capture bool) bool {
		ev.CurrentTarget = n
		ev.Phase = phase
		var fn func(*KeyEvent)
		if ev.Release {
			if capture {
				fn = n.handlers.OnKeyUpCapture
			} else {
				fn = n.handlers.OnKeyUp
			}
		} else {
			if capture {
				fn = n.handlers.OnKeyDownCapture
			} else {
				fn = n.handlers.OnKeyDown
			}
		}
		if fn != nil {
			fn(ev)
		}
		return ev.stopped
	})
}

func dispatchPasteEvent(target *HostNode, ev *PasteEvent) {
	if ev.TimeStamp.IsZero() {
		ev.TimeStamp = time.Now()
	}
	ev.Target = target
	walkEventPath(target, func(n *HostNode, phase EventPhase, capture bool) bool {
		ev.CurrentTarget = n
		ev.Phase = phase
		fn := n.handlers.OnPaste
		if capture {
			fn = n.handlers.OnPasteCapture
		}
		if fn != nil {
			fn(ev)
		}
		return ev.stopped
	})
}

func dispatchFocusEvent(target, related *HostNode, blur bool) {
	ev := &FocusEvent{
		Target:        target,
		RelatedTarget: related,
		TimeStamp:     time.Now(),
	}
	walkEventPath(target, func(n *HostNode, phase EventPhase, capture bool) bool {
		ev.CurrentTarget = n
		ev.Phase = phase
		var fn func(*FocusEvent)
		if blur {
			if capture {
				fn = n.handlers.OnBlurCapture
			} else {
				fn = n.handlers.OnBlur
			}
		} else {
			if capture {
				fn = n.handlers.OnFocusCapture
			} else {
				fn = n.handlers.OnFocus
			}
		}
		if fn != nil {
			fn(ev)
		}
		return ev.stopped
	})
}

// hitTest finds the topmost visible HostNode covering terminal coordinate (x, y), checking
// Portal overlays in descending ZIndex order before the main tree.
func hitTest(root *HostNode, portals []*HostNode, x, y int) *HostNode {
	if len(portals) > 0 {
		ordered := orderPortals(make([]*HostNode, 0, len(portals)), portals)
		for i := len(ordered) - 1; i >= 0; i-- {
			if hit := hitTestNode(ordered[i], x, y); hit != nil {
				return hit
			}
		}
	}
	return hitTestNode(root, x, y)
}

func hitTestNode(n *HostNode, x, y int) *HostNode {
	if n == nil {
		return nil
	}
	inSelf := n.clipRect.Contains(x, y)
	layered := n.style.Layer && (!n.style.BG.IsSet() || n.style.BG.IsOpaque())
	if !inSelf && (!n.childOverflow || layered) {
		return nil
	}

	if len(n.children) > 0 {
		children := n.children
		var backing [stackOrderInline]*HostNode
		if needsStackOrder(children) {
			children = stackOrdered(children, &backing)
		}
		for i := len(children) - 1; i >= 0; i-- {
			if hit := hitTestNode(children[i], x, y); hit != nil {
				return hit
			}
		}
	}

	if !inSelf || n.style.PointerEvents == PointerNone {
		return nil
	}
	return n
}

func (e *Root) handleEvent(ev inputEvent) {
	if ge, ok := ev.(kittyGraphicsEvent); ok && ge.ID > 0 && isKittyStoreImageID(uint32(ge.ID)) {
		e.queueGraphicsReply(ge)
		return
	}
	switch ev := ev.(type) {
	case ResizeEvent:
		e.clearOverflowTooltip()
		if ev.Width <= 0 || ev.Height <= 0 {
			return
		}
		e.mu.Lock()
		e.width = ev.Width
		e.height = ev.Height
		e.forceFull = true
		subs := make([]sizeSub, len(e.sizeSubs))
		copy(subs, e.sizeSubs)
		e.mu.Unlock()

		if e.opts.Inline {
			if ev.Resumed {
				e.renderer.resetInline()
			}
			e.renderer.resize(ev.Width, e.renderer.Back.Height)
		} else {
			e.renderer.resize(ev.Width, ev.Height)
		}
		if ev.Resumed {
			e.acknowledgeResume()
		}
		e.host.Root.markDirty()
		r := Rect{W: ev.Width, H: ev.Height}
		for _, s := range subs {
			s.fn(r)
		}
		e.scheduleRootRefresh()

	case KeyEvent:
		e.clearOverflowTooltip()
		ke := ev
		ke.stopped, ke.prevented = false, false
		focusedNode := findFocusedNode(e.host.Root, e.host.Portals, e.focus.Active())
		if ke.Release {
			dispatchKeyEvent(focusedNode, &ke)
			return
		}
		dispatchKeyEvent(focusedNode, &ke)

		e.mu.Lock()
		subs := slices.Clone(e.keySubs)
		e.mu.Unlock()
		for i := len(subs) - 1; i >= 0 && !ke.PropagationStopped(); i-- {
			subs[i].fn(&ke)
		}

		if ke.PropagationStopped() || ke.DefaultPrevented() {
			return
		}
		switch {
		case ke.Key == KeyTab:
			e.focus.Cycle(e.host.Root, e.host.Portals, +1)
		case ke.Key == KeyBackTab:
			e.focus.Cycle(e.host.Root, e.host.Portals, -1)
		case e.opts.SpatialNavigation && ke.Mod == ModAlt && ke.Key == KeyUp:
			e.MoveFocus(FocusUp)
		case e.opts.SpatialNavigation && ke.Mod == ModAlt && ke.Key == KeyDown:
			e.MoveFocus(FocusDown)
		case e.opts.SpatialNavigation && ke.Mod == ModAlt && ke.Key == KeyLeft:
			e.MoveFocus(FocusLeft)
		case e.opts.SpatialNavigation && ke.Mod == ModAlt && ke.Key == KeyRight:
			e.MoveFocus(FocusRight)
		case ke.Matches("ctrl+c"):
			e.quit()
		}

	case PasteEvent:
		pe := ev
		pe.stopped, pe.prevented = false, false
		activeID := e.focus.Active()
		focusedNode := findFocusedNode(e.host.Root, e.host.Portals, activeID)
		if focusedNode == nil {
			focusedNode = unfocusedPasteTarget(e.host.Root, e.host.Portals)
		}
		dispatchPasteEvent(focusedNode, &pe)

	case MouseEvent:
		hitTarget := hitTest(e.host.Root, e.host.Portals, ev.X, ev.Y)

		e.mu.Lock()
		captured := e.capturedNode
		e.mu.Unlock()
		if captured != nil && !isNodeMounted(e.host.Root, e.host.Portals, captured) {
			captured = nil
			e.mu.Lock()
			e.capturedNode = nil
			e.mu.Unlock()
		}
		if captured != nil {
			e.showMouseShape(captured)
		} else {
			e.moveHover(hitTarget, ev)
			e.showMouseShape(hitTarget)
		}

		target := hitTarget
		if captured != nil && (ev.Action == MouseDrag || ev.Action == MouseRelease) {
			target = captured
		}
		if target == nil {
			if ev.Action == MouseRelease {
				e.mu.Lock()
				e.capturedNode = nil
				e.mu.Unlock()
			}
			return
		}
		me := ev
		me.Target = target
		me.stopped, me.prevented = false, false

		switch ev.Action {
		case MousePress:
			e.clearOverflowTooltip()
			if ev.Button == MouseLeft {
				e.mu.Lock()
				e.capturedNode = target
				e.mu.Unlock()
			}
			for cur := target; cur != nil; cur = cur.parent {
				if cur.focusable && cur.focusID != "" {
					e.focus.SetFocus(cur.focusID)
					break
				}
			}
			dispatchMouseEvent(target, &me, mouseDown)
			if ev.Button == MouseLeft {
				clickEv := ev
				clickEv.Target = target
				clickEv.stopped, clickEv.prevented = false, false
				dispatchMouseEvent(target, &clickEv, mouseClick)
			}
		case MouseRelease:
			e.mu.Lock()
			e.capturedNode = nil
			e.mu.Unlock()
			dispatchMouseEvent(target, &me, mouseUp)
			if captured != nil {
				e.moveHover(hitTarget, ev)
				e.showMouseShape(hitTarget)
			}
		case MouseMove, MouseDrag:
			if ev.Action == MouseMove && captured == nil && !e.opts.DisableOverflowTooltips {
				e.updateOverflowHover(findTruncatedTextAt(hitTarget, ev.X, ev.Y))
			} else if ev.Action == MouseDrag {
				e.clearOverflowTooltip()
			}
			dispatchMouseEvent(target, &me, mouseMove)
		case MouseWheelUp, MouseWheelDown, MouseWheelLeft, MouseWheelRight:
			e.clearOverflowTooltip()
			dispatchMouseEvent(target, &me, mouseWheel)
		}

	case da1Event, decrpmEvent, kittyKeyboardEvent, kittyGraphicsEvent,
		xtVersionEvent, backgroundColorEvent, cellSizeEvent, colorSchemeEvent:
		if e.probeState == nil {
			e.probeState = newProbeState(e.Capabilities())
		}
		if consumed, _ := e.probeState.applyEvent(ev); consumed {
			e.applyProbedCapabilities(e.probeState.finalize(), true)
		}
	}
}

func (e *Root) showMouseShape(n *HostNode) {
	shape := MouseShapeAuto
	for cur := n; cur != nil; cur = cur.parent {
		if cur.style.MouseShape != MouseShapeAuto {
			shape = cur.style.MouseShape
			break
		}
	}
	e.setMouseShape(shape)
}

func (e *Root) setMouseShape(shape MouseShape) {
	if shape == e.mouseShape {
		return
	}
	caps := e.Capabilities()
	if !caps.MouseShapes {
		return
	}
	e.mouseShape = shape
	e.termWriteMu.Lock()
	_, _ = io.WriteString(e.term, formatMouseShape(shape, caps.mouseShapeX11Names()))
	e.termWriteMu.Unlock()
}

func (e *Root) moveHover(next *HostNode, ev MouseEvent) {
	e.mu.Lock()
	prev := e.hoveredNode
	e.hoveredNode = next
	e.mu.Unlock()

	if prev != next {
		if prev != nil {
			root, portals := e.host.Root, e.host.Portals
			if !isNodeMounted(root, portals, prev) {
				prev = nil
				for _, anc := range e.hoverPath {
					if isNodeMounted(root, portals, anc) {
						prev = anc
						break
					}
				}
			}
		}
		if prev != next {
			e.dispatchHoverChange(prev, next, ev)
		}
	}
	clear(e.hoverPath)
	e.hoverPath = e.hoverPath[:0]
	for n := next; n != nil; n = n.parent {
		e.hoverPath = append(e.hoverPath, n)
	}
}

func (e *Root) dispatchHoverChange(prev, next *HostNode, ev MouseEvent) {
	common := commonAncestor(prev, next)
	for n := prev; n != nil && n != common; n = n.parent {
		if fn := n.handlers.OnMouseLeave; fn != nil {
			fn(hoverEvent(ev, n))
		}
	}
	e.hoverScratch = e.hoverScratch[:0]
	for n := next; n != nil && n != common; n = n.parent {
		e.hoverScratch = append(e.hoverScratch, n)
	}
	for i := len(e.hoverScratch) - 1; i >= 0; i-- {
		n := e.hoverScratch[i]
		if fn := n.handlers.OnMouseEnter; fn != nil {
			fn(hoverEvent(ev, n))
		}
	}
	clear(e.hoverScratch)
}

func hoverEvent(ev MouseEvent, n *HostNode) *MouseEvent {
	me := ev
	me.Target = n
	me.CurrentTarget = n
	me.Phase = PhaseTarget
	me.LocalX = ev.X - n.contentRect.X
	me.LocalY = ev.Y - n.contentRect.Y
	me.stopped, me.prevented = false, false
	if me.TimeStamp.IsZero() {
		me.TimeStamp = time.Now()
	}
	return &me
}

func commonAncestor(a, b *HostNode) *HostNode {
	if a == nil || b == nil {
		return nil
	}
	depth := func(n *HostNode) int {
		d := 0
		for ; n != nil; n = n.parent {
			d++
		}
		return d
	}
	da, db := depth(a), depth(b)
	for ; da > db; da-- {
		a = a.parent
	}
	for ; db > da; db-- {
		b = b.parent
	}
	for a != b {
		a, b = a.parent, b.parent
	}
	return a
}

const overflowTooltipDelay = 200 * time.Millisecond

func (e *Root) updateOverflowHover(trunc *HostNode) {
	if trunc == nil {
		e.clearOverflowTooltip()
		return
	}
	if trunc == e.overflowTarget {
		return
	}
	e.clearOverflowTooltip()
	e.overflowTarget = trunc
	id := trunc.id

	e.mu.Lock()
	e.overflowPendingID = id
	e.overflowReadyID = 0
	clk := e.clock
	e.overflowStop = clk.AfterFunc(overflowTooltipDelay, func() {
		e.mu.Lock()
		if e.overflowPendingID != id {
			e.mu.Unlock()
			return
		}
		e.overflowReadyID = id
		e.needFrame = true
		e.mu.Unlock()
		e.wake()
	})
	e.mu.Unlock()
}

func (e *Root) clearOverflowTooltip() {
	e.overflowTarget = nil
	e.mu.Lock()
	wasVisible := e.overflowReadyID != 0
	e.overflowPendingID = 0
	e.overflowReadyID = 0
	stop := e.overflowStop
	e.overflowStop = nil
	if wasVisible {
		e.needFrame = true
	}
	e.mu.Unlock()
	if stop != nil {
		stop()
	}
	if wasVisible {
		e.wake()
	}
}

func findTruncatedTextAt(n *HostNode, x, y int) *HostNode {
	if n == nil {
		return nil
	}
	if n.kind == kindText && n.truncated && n.clipRect.Contains(x, y) {
		return n
	}
	for i := len(n.children) - 1; i >= 0; i-- {
		if found := findTruncatedTextAt(n.children[i], x, y); found != nil {
			return found
		}
	}
	return nil
}

func isNodeMounted(root *HostNode, portals []*HostNode, target *HostNode) bool {
	if target == nil {
		return false
	}
	for cur := target; cur != nil; cur = cur.parent {
		if cur == root {
			return true
		}
		for _, p := range portals {
			if cur == p {
				return true
			}
		}
	}
	return false
}

func (e *Root) focusChanged(prev, next string) {
	if prev == next {
		return
	}
	e.mu.Lock()
	e.focusQ = append(e.focusQ, focusMove{prev, next})
	e.mu.Unlock()
	e.wake()
}

func (e *Root) drainFocus() bool {
	e.mu.Lock()
	q := e.focusQ
	e.focusQ = nil
	e.mu.Unlock()
	for _, m := range q {
		var from, to *HostNode
		if m.prev != "" {
			from = findFocusedNode(e.host.Root, e.host.Portals, m.prev)
		}
		if m.next != "" {
			to = findFocusedNode(e.host.Root, e.host.Portals, m.next)
		}
		if from != nil {
			dispatchFocusEvent(from, to, true)
		}
		if to != nil {
			dispatchFocusEvent(to, from, false)
		}
	}
	return len(q) > 0
}
