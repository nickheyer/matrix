package matrix

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

func (e *Root) run() error {
	defer e.runDoneOnce.Do(func() { close(e.runDone) })
	select {
	case <-e.quitCh:
		e.mu.Lock()
		already := e.tornDown
		e.tornDown = true
		e.mu.Unlock()
		if !already {
			e.abortStart()
		} else {
			_ = e.term.Close()
		}
		return nil
	default:
	}
	e.loopActive.Store(true)
	defer e.loopActive.Store(false)
	if gate, ok := e.term.(OutputGate); ok {
		gate.GateOutputOnSuspend()
	}
	if err := e.term.EnterRaw(); err != nil {
		e.abortStart()
		return err
	}
	defer func() {
		_ = e.term.Restore()
	}()
	if e.opts.Title != "" {
		_ = e.term.SetTitle(e.opts.Title)
	}

	defer func() {
		e.mu.Lock()
		already := e.tornDown
		e.mu.Unlock()
		if !already {
			e.quit()
			e.teardown(true)
		}
	}()

	// 1. Dedicated non-blocking input reader goroutine.
	go e.inputLoop()

	// 2. Active DA1-fenced startup capability probing (preserves user input typed during probe).
	var earlyEvents []inputEvent
	if !e.opts.DisableProbe {
		earlyEvents = e.runActiveProbe()
	}

	// 3. Dedicated 1-slot pipelined terminal flusher for exact PTY backpressure.
	e.startFlusher()

	// 4. Off-UI passive effect runner goroutine (UseEffect never blocks paint).
	e.workerWG.Add(1)
	go func() {
		defer e.workerWG.Done()
		for {
			select {
			case <-e.quitCh:
				return
			case <-e.effectCh:
				e.reconciler.FlushPassiveEffects()
			}
		}
	}()

	// Initial synchronous paint so the screen appears immediately with probed capabilities/theme.
	e.step(0)

	if len(earlyEvents) > 0 {
		e.processEvents(earlyEvents)
		e.step(0)
	}

	frameInterval := time.Second / time.Duration(e.opts.TargetFPS)
	lastTick := time.Now()
	var ticker *time.Ticker
	var tickCh <-chan time.Time

	startTicker := func() {
		if ticker == nil {
			ticker = time.NewTicker(frameInterval)
			tickCh = ticker.C
			lastTick = time.Now()
		}
	}
	stopTicker := func() {
		if ticker != nil {
			ticker.Stop()
			ticker = nil
			tickCh = nil
		}
	}
	defer stopTicker()

	var lastFrameDone time.Time
	var lastFlushDur time.Duration

	var paceTimer *time.Timer
	var paceCh <-chan time.Time
	pace := func(wait time.Duration) {
		if paceCh != nil {
			return
		}
		if paceTimer == nil {
			paceTimer = time.NewTimer(wait)
		} else {
			paceTimer.Reset(wait)
		}
		paceCh = paceTimer.C
	}
	defer func() {
		if paceTimer != nil {
			paceTimer.Stop()
		}
	}()

	drainStaleTick := func() {
		if ticker != nil {
			ticker.Reset(frameInterval)
			select {
			case <-tickCh:
			default:
			}
		}
	}

	backgroundCommitted := false

	for {
		active := e.hasPendingActivity()
		switch {
		case paceCh != nil:
		case active:
			startTicker()
		default:
			stopTicker()
		}

		if e.canWorkAhead(backgroundCommitted) && len(tickCh) == 0 {
			select {
			case <-e.quitCh:
				e.shutdown()
				return nil
			default:
			}
			if flushed, flushDur := e.stepFrame(0); flushed {
				lastFrameDone = time.Now()
				lastFlushDur = flushDur
				backgroundCommitted = true
			}
			continue
		}

		select {
		case <-e.quitCh:
			e.shutdown()
			return nil

		case <-e.flushDoneCh:
			e.processQueuedEvents(frameInterval)
			if e.hasPendingActivity() {
				now := time.Now()
				if wait := frameInterval - now.Sub(lastTick); wait > 0 {
					if ticker == nil {
						pace(wait)
					}
					continue
				}
				if flushed, flushDur := e.stepFrame(now.Sub(lastTick)); flushed {
					lastFrameDone = time.Now()
					lastFlushDur = flushDur
					drainStaleTick()
				}
				lastTick = now
			}

		case <-e.events.ready:
			backgroundCommitted = false
			urgent := e.processQueuedEvents(frameInterval)
			now := time.Now()
			minPace := max(frameInterval, lastFlushDur)
			if e.flushInFlight.Load() == 0 && (urgent || lastFrameDone.IsZero() || now.Sub(lastFrameDone) >= minPace) {
				if flushed, flushDur := e.stepFrame(now.Sub(lastTick)); flushed {
					lastFrameDone = time.Now()
					lastFlushDur = flushDur
					drainStaleTick()
				}
				lastTick = now
			}

		case <-e.wakeCh:
			if !active && e.flushInFlight.Load() == 0 {
				now := time.Now()
				if wait := frameInterval - now.Sub(lastTick); wait > 0 && !lastFrameDone.IsZero() {
					pace(wait)
					continue
				}
				if flushed, flushDur := e.stepFrame(0); flushed {
					lastFrameDone = time.Now()
					lastFlushDur = flushDur
					drainStaleTick()
				}
				lastTick = now
			}

		case now := <-paceCh:
			paceCh = nil
			if e.flushInFlight.Load() > 0 {
				continue
			}
			e.processQueuedEvents(frameInterval)
			if flushed, flushDur := e.stepFrame(now.Sub(lastTick)); flushed {
				lastFrameDone = time.Now()
				lastFlushDur = flushDur
			}
			lastTick = now

		case now := <-tickCh:
			backgroundCommitted = false
			if e.flushInFlight.Load() > 0 {
				continue
			}
			dt := now.Sub(lastTick)
			lastTick = now
			e.processQueuedEvents(frameInterval)
			if flushed, flushDur := e.stepFrame(dt); flushed {
				lastFrameDone = time.Now()
				lastFlushDur = flushDur
				if flushDur >= frameInterval {
					drainStaleTick()
				}
			}
		}
	}
}

func (e *Root) canWorkAhead(backgroundCommitted bool) bool {
	if e.flushInFlight.Load() > 0 || e.events.pending() > 0 {
		return false
	}
	if e.reconciler.HasYieldedWork() {
		return true
	}
	return !backgroundCommitted && e.reconciler.HasOnlyBackgroundWork()
}

func (e *Root) startFlusher() {
	e.flushCh = make(chan []byte, 1)
	e.freeBufCh = make(chan []byte, 2)
	e.flushDoneCh = make(chan struct{}, 1)
	e.freeBufCh <- make([]byte, 0, 64*1024)
	e.freeBufCh <- make([]byte, 0, 64*1024)

	e.flushWG.Add(1)
	go func() {
		defer e.flushWG.Done()
		for b := range e.flushCh {
			if !e.abandoned.Load() {
				e.termWriteMu.Lock()
				_, _ = e.term.Write(b)
				e.termWriteMu.Unlock()
			}

			if cap(b) <= 2<<20 {
				select {
				case e.freeBufCh <- b[:0]:
				default:
				}
			}
			if e.flushInFlight.Add(-1) == 0 {
				select {
				case e.flushDoneCh <- struct{}{}:
				default:
				}
			}
		}
	}()
}

func (e *Root) abortStart() {
	e.mu.Lock()
	e.tornDown = true
	e.mu.Unlock()
	e.quit()
	e.cancel()
	e.workerMu.Lock()
	e.workersClosed = true
	e.workerMu.Unlock()
	waitBounded(e.workerGrace, e.workerWG.Wait)
	waitBounded(e.unmountGrace, e.reconciler.Unmount)
	_ = e.term.Close()
	e.runDoneOnce.Do(func() { close(e.runDone) })
}

func (e *Root) shutdown() { e.teardown(false) }

func (e *Root) teardown(afterPanic bool) {
	e.mu.Lock()
	e.tornDown = true
	e.mu.Unlock()
	e.clearOverflowTooltip()
	if e.flushCh != nil {
		close(e.flushCh)
		e.flushWG.Wait()
		e.flushCh = nil
	}
	if !e.abandoned.Load() {
		e.setMouseShape(MouseShapeAuto)
		e.termWriteMu.Lock()
		_ = e.renderer.clearGraphics(e.term)
		e.termWriteMu.Unlock()
	}
	e.cancel()
	if !e.abandoned.Load() {
		_ = e.term.Restore()
	}

	e.workerMu.Lock()
	e.workersClosed = true
	e.workerMu.Unlock()
	waitBounded(e.workerGrace, e.workerWG.Wait)
	unmount := e.reconciler.Unmount
	if afterPanic {
		unmount = func() {
			defer func() { _ = recover() }()
			e.reconciler.Unmount()
		}
	}
	waitBounded(e.unmountGrace, unmount)
	if afterPanic {
		return
	}
	_ = e.term.Close()
}

func waitBounded(grace time.Duration, fn func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

func (e *Root) armEmergencyExit() {
	e.emergencyOnce.Do(func() {
		go func() {
			timer := time.NewTimer(e.emergencyGrace)
			defer timer.Stop()
			select {
			case <-e.runDone:
				return
			case <-timer.C:
			}
			e.abandoned.Store(true)
			_ = e.term.Close()
			_ = e.term.Restore()
		}()
	})
}

func (e *Root) step(dt time.Duration) {
	_, _ = e.stepFrame(dt)
}

type frameWork struct {
	committed bool
	rec       renderStats
	layout    layoutStats
	layoutDur time.Duration
}

func (e *Root) reconcile() bool {
	if e.drainFocus() {
		e.work.committed = true
	}
	slice := e.opts.TimeSlice
	if e.flushing {
		slice = 0
	}
	committed, _ := e.reconciler.PerformWork(slice)
	st := e.reconciler.LastStats()
	w := &e.work
	if !w.committed {
		w.rec = st
	} else if committed {
		w.rec.RenderDuration += st.RenderDuration
		w.rec.CommitDuration += st.CommitDuration
		w.rec.UnitsProcessed += st.UnitsProcessed
		w.rec.FibersBailed += st.FibersBailed
		w.rec.Lanes |= st.Lanes
		w.rec.SlowComponents = append(w.rec.SlowComponents, st.SlowComponents...)
	}
	w.committed = w.committed || committed
	if committed && (e.host.takeFocusTargetsChanged() || e.focus.needsRepair()) {
		e.focus.repair(e.host.Root, e.host.Portals)
	}
	return committed
}

const maxLayoutPasses = 4

func (e *Root) layoutFrame() {
	layoutStart := time.Now()
	e.mu.Lock()
	w, h := e.width, e.height
	e.mu.Unlock()
	container := e.host.Root
	runLayout := func() {
		container.style.Width = Cells(w)
		container.style.Height = Cells(h)
		ls := computeLayout(container, w, h)
		e.work.layout.NodesVisited += ls.NodesVisited
		e.work.layout.NodesSkipped += ls.NodesSkipped
		overlayH := h
		if e.opts.Inline {
			overlayH = e.fitInlineBlock(container, h)
		}
		for _, p := range e.host.Portals {
			ps := computePortalLayout(p, w, overlayH)
			e.work.layout.NodesVisited += ps.NodesVisited
			e.work.layout.NodesSkipped += ps.NodesSkipped
		}
	}
	e.reconciler.RunWithUrgentLane(runLayout)
	for pass := 0; pass < maxLayoutPasses && e.reconciler.HasPendingUrgentWork(); pass++ {
		if !e.reconcile() {
			break
		}
		e.reconciler.RunWithUrgentLane(runLayout)
	}
	e.work.layoutDur += time.Since(layoutStart)
}

func (e *Root) fitInlineBlock(container *HostNode, maxRows int) int {
	rows := 0
	for _, ch := range container.children {
		if bottom := ch.rect.Y + ch.rect.H; bottom > rows {
			rows = bottom
		}
	}
	rows = max(1, min(rows, maxRows))
	e.renderer.setInlineHeight(rows)
	return rows
}

func (e *Root) flushDiscreteUpdates() {
	if !e.reconciler.HasPendingUrgentWork() {
		return
	}
	if e.reconcile() {
		e.layoutFrame()
		if !e.loopActive.Load() {
			e.reconciler.FlushPassiveEffects()
		}
	}
}

func (e *Root) stepFrame(_ time.Duration) (flushed bool, flushDur time.Duration) {
	e.healGraphics()
	e.reconcile()

	e.mu.Lock()
	forceFull := e.forceFull
	needFrame := e.needFrame
	e.forceFull, e.needFrame = false, false
	th := e.theme
	e.mu.Unlock()

	if !e.work.committed && !forceFull && !needFrame {
		return false, 0
	}

	e.layoutFrame()

	e.work = frameWork{}
	container := e.host.Root
	portals := e.host.Portals

	if forceFull {
		e.renderer.Back.externalDirty = true
	}
	e.renderer.Back.Caps = e.Capabilities()
	baseBG := DefaultColor
	if th != nil && th.Canvas.IsSet() && !e.opts.Inline {
		baseBG = th.Canvas
	}
	paintRes := paintTree(container, portals, e.renderer.Back, baseBG, nil)
	if !e.opts.DisableOverflowTooltips {
		e.mu.Lock()
		readyID := e.overflowReadyID
		e.mu.Unlock()
		if readyID != 0 && e.overflowTarget != nil && e.overflowTarget.id == readyID {
			if e.overflowTarget.truncated && e.overflowTarget.text != "" && !e.overflowTarget.rect.Empty() &&
				isNodeMounted(container, portals, e.overflowTarget) {
				paintOverflowTooltip(e.renderer.Back, e.overflowTarget.rect, e.overflowTarget.displayText(), th)
			} else {
				e.clearOverflowTooltip()
			}
		}
	}
	e.renderer.Cursor = paintRes.Cursor

	var dStats diffStats
	if e.flushCh != nil {
		var raw []byte
		raw, dStats = e.renderer.diffEncode(forceFull)
		if len(raw) > 0 {
			var outBuf []byte
			select {
			case outBuf = <-e.freeBufCh:
			default:
				outBuf = make([]byte, 0, max(64*1024, len(raw)))
			}
			outBuf = append(outBuf[:0], raw...)
			e.flushInFlight.Add(1)
			select {
			case e.flushCh <- outBuf:
			case <-e.quitCh:
				e.flushInFlight.Add(-1)
			}
		}
	} else {
		dStats, _ = e.renderer.diffAndFlush(e.term, forceFull)
	}

	if !e.loopActive.Load() {
		e.reconciler.FlushPassiveEffects()
	} else {
		select {
		case e.effectCh <- struct{}{}:
		default:
		}
	}
	return true, dStats.DiffDuration
}

const (
	graphicsHealDebounce    = 250 * time.Millisecond
	maxQueuedGraphicsErrors = 1024
)

func (e *Root) queueGraphicsReply(ev kittyGraphicsEvent) {
	if ev.OK || ev.ID <= 0 {
		return
	}
	e.mu.Lock()
	if len(e.gfxErrIDs) < maxQueuedGraphicsErrors {
		e.gfxErrIDs = append(e.gfxErrIDs, uint32(ev.ID))
	}
	e.mu.Unlock()
	e.wake()
}

func (e *Root) healGraphics() {
	e.mu.Lock()
	ids := e.gfxErrIDs
	e.gfxErrIDs = nil
	due := e.gfxHealDue
	e.gfxHealDue = false
	e.mu.Unlock()
	if due {
		e.gfxHealArmed = false
	}

	for _, id := range ids {
		e.renderer.reportGraphicsError(id)
	}
	if !e.renderer.graphicsLossPending() {
		return
	}

	now := e.clock.Now()
	if e.gfxHealed {
		if wait := graphicsHealDebounce - now.Sub(e.gfxHealAt); wait > 0 {
			if !e.gfxHealArmed {
				e.gfxHealArmed = true
				e.clock.AfterFunc(wait, func() {
					e.mu.Lock()
					e.gfxHealDue = true
					e.mu.Unlock()
					e.wake()
				})
			}
			return
		}
	}
	e.gfxHealed, e.gfxHealAt, e.gfxHealArmed = true, now, false
	e.renderer.invalidateGraphics()
	e.mu.Lock()
	e.forceFull = true
	e.mu.Unlock()
}

func (e *Root) injectEvent(ev inputEvent) {
	e.reconciler.RunWithUrgentLane(func() {
		e.flushDiscreteUpdates()
		e.handleEvent(ev)
	})
}

func (e *Root) flushSync() {
	if e.flushing {
		// An effect or a handler asked for a flush from inside one: the flush that is running
		// goes on until nothing is pending, which includes whatever was just scheduled.
		return
	}
	e.flushing = true
	defer func() { e.flushing = false }()
	for i := 0; i < 16; i++ {
		e.step(0)
		if !e.reconciler.HasPendingWork() {
			break
		}
	}
}

func (e *Root) inputLoop() {
	var parser inputParser
	readCh := make(chan []byte, 32)

	go func() {
		defer close(readCh)
		buf := make([]byte, 4096)
		for {
			select {
			case <-e.quitCh:
				return
			default:
			}
			n, err := e.term.Read(buf)
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				select {
				case readCh <- chunk:
				case <-e.quitCh:
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	var escTimer *time.Timer
	var escCh <-chan time.Time
	var lastCtrlC time.Time
	stalled := false

	push := func(ev inputEvent) {
		if ge, ok := ev.(kittyGraphicsEvent); ok && ge.ID > 0 && isKittyStoreImageID(uint32(ge.ID)) {
			e.queueGraphicsReply(ge)
			return
		}
		if ke, ok := ev.(KeyEvent); ok && !ke.Release && ke.Matches("ctrl+c") {
			now := time.Now()
			if now.Sub(lastCtrlC) < 400*time.Millisecond {
				e.quit()
				e.armEmergencyExit()
				return
			}
			lastCtrlC = now
		}
		if _, ok := ev.(ResizeEvent); ok {
			e.events.push(ev)
			return
		}
		patience := e.inputStallPatience
		if stalled {
			patience = 0
		}
		stalled = !e.events.offer(ev, e.quitCh, patience)
	}

	for {
		select {
		case <-e.quitCh:
			if escTimer != nil {
				escTimer.Stop()
			}
			return

		case rs := <-e.term.ResizeCh():
			push(rs)

		case chunk, ok := <-readCh:
			if escTimer != nil {
				escTimer.Stop()
				escCh = nil
			}
			if !ok {
				if parser.hasPendingEscape() {
					for _, ev := range parser.feed(nil, true) {
						push(ev)
					}
				}
				e.quit()
				return
			}
			events := parser.feed(chunk, false)
			for _, ev := range events {
				push(ev)
			}
			if parser.hasPendingEscape() {
				escTimer = time.NewTimer(25 * time.Millisecond)
				escCh = escTimer.C
			}

		case <-escCh:
			escCh = nil
			events := parser.feed(nil, true)
			for _, ev := range events {
				push(ev)
			}
		}
	}
}

func (e *Root) processQueuedEvents(budget time.Duration) (urgent bool) {
	if e.events.pending() == 0 {
		return false
	}
	var deadline time.Time
	if budget > 0 {
		deadline = time.Now().Add(budget)
	}
	e.reconciler.RunWithUrgentLane(func() {
		for {
			ev, ok := e.events.pop()
			if !ok {
				return
			}
			if !isMotion(ev) {
				urgent = true
			}
			e.flushDiscreteUpdates()
			e.handleEvent(ev)
			if budget > 0 && e.events.pending() > 0 && !time.Now().Before(deadline) {
				e.events.signal()
				return
			}
		}
	})
	return urgent
}

func (e *Root) processEvents(batch []inputEvent) bool {
	if len(batch) == 0 {
		return false
	}
	urgent := false
	for _, ev := range batch {
		if !isMotion(ev) {
			urgent = true
			break
		}
	}
	e.reconciler.RunWithUrgentLane(func() {
		for _, ev := range batch {
			e.flushDiscreteUpdates()
			e.handleEvent(ev)
		}
	})
	return urgent
}

func (e *Root) acknowledgeResume() {
	gate, ok := e.term.(OutputGate)
	if !ok {
		return
	}
	for deadline := time.Now().Add(100 * time.Millisecond); e.flushInFlight.Load() > 0 && time.Now().Before(deadline); {
		time.Sleep(100 * time.Microsecond)
	}
	gate.ResumeOutput()
}

func (e *Root) runActiveProbe() []inputEvent {
	base := e.Capabilities()
	seq := probeSequence(base)
	if seq == "" {
		return nil
	}
	e.probeState = newProbeState(base)
	if _, err := e.term.Write([]byte(seq)); err != nil {
		return nil
	}

	timeout := e.opts.ProbeTimeout
	if timeout <= 0 {
		timeout = defaultProbeTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	var deferred []inputEvent
	for {
		select {
		case <-e.quitCh:
			e.applyProbedCapabilities(e.probeState.finalize(), false)
			return deferred
		case <-timer.C:
			e.applyProbedCapabilities(e.probeState.finalize(), false)
			return deferred
		case <-e.events.ready:
			finished := false
			for _, ev := range e.events.drain() {
				if finished {
					deferred = append(deferred, ev)
					continue
				}
				consumed, done := e.probeState.applyEvent(ev)
				if !consumed {
					deferred = append(deferred, ev)
				}
				finished = done
			}
			if finished {
				e.applyProbedCapabilities(e.probeState.finalize(), false)
				return deferred
			}
		}
	}
}

func (e *Root) autoThemeFor(isDark bool) *Theme {
	if isDark {
		if e.opts.DarkTheme != nil {
			return e.opts.DarkTheme
		}
		return &TokyoNight
	}
	if e.opts.LightTheme != nil {
		return e.opts.LightTheme
	}
	return &GitHubLight
}

func (e *Root) applyProbedCapabilities(caps Capabilities, scheduleRefresh bool) {
	e.mu.Lock()
	prevCaps := e.caps
	e.caps = caps
	autoTheme := e.opts.AutoTheme && !e.manualTheme
	curTheme := e.theme
	e.mu.Unlock()

	if applier, ok := e.term.(CapabilityApplier); ok {
		e.termWriteMu.Lock()
		applier.ApplyCapabilities(caps)
		e.termWriteMu.Unlock()
	}

	e.renderer.SyncOutput = e.opts.SyncOutput && caps.SyncOutput
	e.renderer.SyncHold = caps.SyncHold
	profileChanged := e.renderer.Profile != caps.ColorProfile
	if profileChanged {
		e.renderer.Profile = caps.ColorProfile
	}

	themeChanged := false
	if autoTheme && caps.HasBackground {
		desired := e.autoThemeFor(caps.BackgroundIsDark)
		if desired != nil && desired != curTheme {
			e.mu.Lock()
			if !e.manualTheme {
				e.theme = desired
				e.forceFull = true
				themeChanged = true
			}
			e.mu.Unlock()
		}
	}

	if scheduleRefresh && (themeChanged || profileChanged || caps != prevCaps) {
		if profileChanged {
			e.mu.Lock()
			e.forceFull = true
			e.mu.Unlock()
		}
		e.scheduleRootRefresh()
	}
}

func (e *Root) hasPendingActivity() bool {
	if e.reconciler.HasPendingWork() || e.events.pending() > 0 || e.work.committed {
		return true
	}
	e.mu.Lock()
	force := e.forceFull || e.needFrame || len(e.gfxErrIDs) > 0 || e.gfxHealDue || len(e.focusQ) > 0
	e.mu.Unlock()
	return force
}

// engineRealClock supervises wall-clock timers and tickers under Root's worker group so
// shutdown never leaks goroutines and panicking callbacks do not crash the process.
type engineRealClock struct {
	engine *Root
}

func (c *engineRealClock) Now() time.Time { return time.Now() }

func (c *engineRealClock) AfterFunc(d time.Duration, fn func()) Cleanup {
	if fn == nil {
		return func() {}
	}
	if d < 0 {
		d = 0
	}
	var stopped atomic.Bool
	t := time.AfterFunc(d, func() {
		if stopped.Load() || c.engine.baseCtx.Err() != nil {
			return
		}
		defer func() { _ = recover() }()
		fn()
	})
	return func() {
		stopped.Store(true)
		t.Stop()
	}
}

func (c *engineRealClock) Every(d time.Duration, fn func()) Cleanup {
	if fn == nil || d <= 0 {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.engine.spawnWorker(ctx, func(runCtx context.Context) {
		ticker := time.NewTicker(d)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				fn()
			}
		}
	})
	return func() { cancel() }
}

// eventQueue carries input events from the reader goroutine to the render loop with motion/resize
// coalescing, bounded-memory backpressure, and automatic burst buffer compaction.
type eventQueue struct {
	mu     sync.Mutex
	items  []inputEvent
	head   int
	weight int
	limit  int
	taken  uint64
	count  atomic.Int32
	ready  chan struct{}
	space  chan struct{}
}

const (
	defaultEventQueueLimit = 4 << 20
	eventBaseWeight        = 48
	eventQueueCompactMin   = 1024
	eventQueueKeepCap      = 4096
)

func newEventQueue() *eventQueue {
	return &eventQueue{
		limit: defaultEventQueueLimit,
		ready: make(chan struct{}, 1),
		space: make(chan struct{}, 1),
	}
}

func eventWeight(ev inputEvent) int {
	if pe, ok := ev.(PasteEvent); ok {
		return eventBaseWeight + len(pe.Text)
	}
	return eventBaseWeight
}

func (q *eventQueue) push(ev inputEvent) {
	q.mu.Lock()
	q.appendLocked(ev)
	q.mu.Unlock()
	q.signal()
}

func (q *eventQueue) offer(ev inputEvent, stop <-chan struct{}, patience time.Duration) bool {
	q.mu.Lock()
	var timer *time.Timer
	for q.weight >= q.limit && q.head < len(q.items) && !q.coalescesLocked(ev) {
		if patience <= 0 {
			q.mu.Unlock()
			return false
		}
		taken := q.taken
		q.mu.Unlock()
		if timer == nil {
			timer = time.NewTimer(patience)
			defer timer.Stop()
		}
		select {
		case <-q.space:
			q.mu.Lock()
			if q.taken != taken {
				timer.Reset(patience)
			}
			continue
		case <-stop:
			return false
		case <-timer.C:
		}
		q.mu.Lock()
		if q.taken == taken {
			q.mu.Unlock()
			return false
		}
		timer.Reset(patience)
	}
	q.appendLocked(ev)
	q.mu.Unlock()
	q.signal()
	return true
}

func (q *eventQueue) coalescesLocked(ev inputEvent) bool {
	n := len(q.items)
	return n > q.head && coalesces(q.items[n-1], ev)
}

func (q *eventQueue) appendLocked(ev inputEvent) {
	if n := len(q.items); q.coalescesLocked(ev) {
		if rs, ok := ev.(ResizeEvent); ok {
			if prev, ok := q.items[n-1].(ResizeEvent); ok && prev.Resumed {
				rs.Resumed = true
				ev = rs
			}
		}
		q.weight += eventWeight(ev) - eventWeight(q.items[n-1])
		q.items[n-1] = ev
		return
	}
	q.items = append(q.items, ev)
	q.weight += eventWeight(ev)
	q.count.Add(1)
}

func (q *eventQueue) signal() {
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

func (q *eventQueue) pop() (inputEvent, bool) {
	q.mu.Lock()
	if q.head == len(q.items) {
		q.mu.Unlock()
		return nil, false
	}
	ev := q.items[q.head]
	q.items[q.head] = nil
	q.head++
	q.weight -= eventWeight(ev)
	q.count.Add(-1)
	if q.head == len(q.items) {
		q.items = q.items[:0]
		q.head = 0
		q.weight = 0
		if cap(q.items) > eventQueueKeepCap {
			q.items = nil
		}
	} else if q.head >= eventQueueCompactMin && q.head*2 >= len(q.items) {
		q.compactLocked()
	}
	q.taken++
	q.mu.Unlock()
	select {
	case q.space <- struct{}{}:
	default:
	}
	return ev, true
}

func (q *eventQueue) compactLocked() {
	live := len(q.items) - q.head
	if cap(q.items) > eventQueueKeepCap && live <= cap(q.items)/4 {
		fresh := make([]inputEvent, live, max(2*live, eventQueueCompactMin))
		copy(fresh, q.items[q.head:])
		q.items = fresh
	} else {
		copy(q.items, q.items[q.head:])
		clear(q.items[live:])
		q.items = q.items[:live]
	}
	q.head = 0
}

func (q *eventQueue) drain() []inputEvent {
	q.mu.Lock()
	var batch []inputEvent
	if q.head < len(q.items) {
		batch = append(batch, q.items[q.head:]...)
		clear(q.items)
		q.items = q.items[:0]
		q.head = 0
		q.weight = 0
		q.count.Store(0)
		q.taken++
	}
	q.mu.Unlock()
	if len(batch) > 0 {
		select {
		case q.space <- struct{}{}:
		default:
		}
	}
	return batch
}

func (q *eventQueue) pending() int {
	return int(q.count.Load())
}

func coalesces(prev, next inputEvent) bool {
	switch n := next.(type) {
	case MouseEvent:
		p, ok := prev.(MouseEvent)
		if !ok {
			return false
		}
		if n.Action == MouseMove && p.Action == MouseMove {
			return true
		}
		return n.Action == MouseDrag && p.Action == MouseDrag &&
			n.Button == p.Button && n.Mod == p.Mod
	case ResizeEvent:
		_, ok := prev.(ResizeEvent)
		return ok
	}
	return false
}

func isMotion(ev inputEvent) bool {
	mm, ok := ev.(MouseEvent)
	return ok && (mm.Action == MouseMove || mm.Action == MouseDrag)
}
