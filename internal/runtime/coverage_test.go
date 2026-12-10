package runtime

import (
	"context"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/internal/vdom"
)

type stubAltTerm struct {
	*term.MemoryTerminal
	altSet atomic.Bool
	altVal atomic.Bool
}

func (s *stubAltTerm) SetAltScreen(enabled bool) {
	s.altSet.Store(true)
	s.altVal.Store(enabled)
}

type stubDevToolsServer struct {
	closed atomic.Bool
}

func (s *stubDevToolsServer) Close() error {
	s.closed.Store(true)
	return nil
}

type plainTerm struct {
	mu      sync.Mutex
	w, h    int
	title   string
	clip    string
	resizeC chan term.ResizeEvent
	closed  atomic.Bool
}

func newPlainTerm(w, h int) *plainTerm {
	return &plainTerm{w: w, h: h, resizeC: make(chan term.ResizeEvent, 4)}
}

func (p *plainTerm) EnterRaw() error                   { return nil }
func (p *plainTerm) Restore() error                    { return nil }
func (p *plainTerm) Size() (int, int, error)           { return p.w, p.h, nil }
func (p *plainTerm) Read(_ []byte) (int, error)        { return 0, io.EOF }
func (p *plainTerm) Write(b []byte) (int, error)       { return len(b), nil }
func (p *plainTerm) ResizeCh() <-chan term.ResizeEvent { return p.resizeC }
func (p *plainTerm) ColorProfile() style.ColorProfile  { return style.ProfileANSI256 }
func (p *plainTerm) SetTitle(title string) error {
	p.mu.Lock()
	p.title = title
	p.mu.Unlock()
	return nil
}
func (p *plainTerm) CopyClipboard(txt string) error {
	p.mu.Lock()
	p.clip = txt
	p.mu.Unlock()
	return nil
}
func (p *plainTerm) Close() error {
	p.closed.Store(true)
	return nil
}

func TestEngineOptionsInlineDevToolsServerAndPlainBackend(t *testing.T) {
	alt := &stubAltTerm{MemoryTerminal: term.NewMemoryTerminal(80, 24)}
	srv := &stubDevToolsServer{}

	opts := DefaultOptions()
	opts.Terminal = alt
	opts.Inline = true
	opts.DisableProbe = true
	opts.EnableDevTools = true
	opts.DevToolsSock = "/tmp/fake-devtools.sock"
	opts.DevToolsServerFactory = func(_ *Engine, addr string) (io.Closer, error) {
		if addr != "/tmp/fake-devtools.sock" {
			t.Fatalf("unexpected socket addr: %q", addr)
		}
		return srv, nil
	}
	opts.Headless = false

	ready := make(chan struct{}, 1)
	eng, err := NewEngine(func(c *fiber.Ctx) vdom.Node {
		select {
		case ready <- struct{}{}:
		default:
		}
		return vdom.Text("inline", vdom.HostProps{})
	}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !alt.altSet.Load() || alt.altVal.Load() {
		t.Fatal("expected Inline=true to invoke SetAltScreen(false)")
	}

	done := make(chan error, 1)
	go func() { done <- eng.RunContext(nil) }()
	<-ready
	eng.Quit()
	if err := <-done; err != nil {
		t.Fatalf("RunContext(nil) error: %v", err)
	}
	if !srv.closed.Load() {
		t.Fatal("expected remoteDevTools server to be closed on shutdown")
	}

	// Plain non-CapabilityProvider / non-ClipboardReader terminal backend.
	pt := newPlainTerm(0, 0) // also tests w<=0, h<=0 fallback to 80x24
	opts2 := DefaultOptions()
	opts2.Terminal = pt
	opts2.Headless = true
	eng2, err := NewEngine(func(c *fiber.Ctx) vdom.Node { return vdom.Text("plain", vdom.HostProps{}) }, opts2)
	if err != nil {
		t.Fatal(err)
	}
	if ws := eng2.WindowSize(); ws.W != 80 || ws.H != 24 {
		t.Fatalf("expected 80x24 fallback, got %+v", ws)
	}
	if eng2.Capabilities().ColorProfile != style.ProfileANSI256 {
		t.Fatalf("expected ANSI256 caps from plainTerm, got %+v", eng2.Capabilities())
	}
	eng2.SetTitle("PlainTitle")
	eng2.CopyClipboard("cached-clip")
	if got, ok := eng2.ReadClipboard(); !ok || got != "cached-clip" {
		t.Fatalf("expected fallback clipboard 'cached-clip', got (%q, %v)", got, ok)
	}
	if eng2.Theme() == nil || eng2.DevToolsOpen() || eng2.PaintFlashing() || eng2.ActiveFocusID() != "" {
		t.Fatal("unexpected initial Engine getters state")
	}
	eng2.SetCommitProfiling(true)
	eng2.SetFocus("f1")
	if eng2.ActiveFocusID() != "f1" {
		t.Fatalf("expected ActiveFocusID 'f1', got %q", eng2.ActiveFocusID())
	}
	if eng2.FiberTreeSnapshot() == nil {
		t.Fatal("expected non-nil FiberTreeSnapshot")
	}
	eng2.Quit()
}

func TestEngineRunContextCancelAndEOFAndDoubleCtrlC(t *testing.T) {
	// 1. Pre-canceled RunContext.
	mem1 := term.NewMemoryTerminal(40, 10)
	opts1 := DefaultOptions()
	opts1.Terminal = mem1
	opts1.DisableProbe = true
	eng1, err := NewEngine(func(c *fiber.Ctx) vdom.Node { return vdom.Text("x", vdom.HostProps{}) }, opts1)
	if err != nil {
		t.Fatal(err)
	}
	ctx1, cancel1 := context.WithCancel(context.Background())
	cancel1()
	if err := eng1.RunContext(ctx1); err != context.Canceled {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	// 2. Dynamic cancel on running engine.
	mem2 := term.NewMemoryTerminal(40, 10)
	opts2 := DefaultOptions()
	opts2.Terminal = mem2
	opts2.DisableProbe = true
	ready2 := make(chan struct{}, 1)
	eng2, err := NewEngine(func(c *fiber.Ctx) vdom.Node {
		select {
		case ready2 <- struct{}{}:
		default:
		}
		return vdom.Text("y", vdom.HostProps{})
	}, opts2)
	if err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan error, 1)
	go func() { done2 <- eng2.RunContext(ctx2) }()
	<-ready2
	cancel2()
	if err := <-done2; err != context.Canceled {
		t.Fatalf("expected dynamic RunContext error context.Canceled, got %v", err)
	}

	// 3. EOF auto-quit when terminal closes.
	mem3 := term.NewMemoryTerminal(40, 10)
	opts3 := DefaultOptions()
	opts3.Terminal = mem3
	opts3.DisableProbe = true
	ready3 := make(chan struct{}, 1)
	eng3, err := NewEngine(func(c *fiber.Ctx) vdom.Node {
		select {
		case ready3 <- struct{}{}:
		default:
		}
		return vdom.Text("eof", vdom.HostProps{})
	}, opts3)
	if err != nil {
		t.Fatal(err)
	}
	done3 := make(chan error, 1)
	go func() { done3 <- eng3.Run() }()
	<-ready3
	_ = mem3.Close()
	select {
	case err := <-done3:
		if err != nil {
			t.Fatalf("expected clean EOF exit, got %v", err)
		}
	case <-time.After(time.Second):
		eng3.Quit()
		t.Fatal("timed out waiting for EOF auto-quit")
	}

	// 4. Double Ctrl+C emergency quit at inputLoop boundary (even if app intercepts Ctrl+C).
	mem4 := term.NewMemoryTerminal(40, 10)
	opts4 := DefaultOptions()
	opts4.Terminal = mem4
	opts4.DisableProbe = true
	ready4 := make(chan struct{}, 1)
	eng4, err := NewEngine(func(c *fiber.Ctx) vdom.Node {
		fiber.UseKey(c, func(ev *layout.SyntheticKeyEvent) {
			if ev.Matches("ctrl+c") {
				ev.StopPropagation() // swallow single Ctrl+C!
			}
		})
		select {
		case ready4 <- struct{}{}:
		default:
		}
		return vdom.Text("trap", vdom.HostProps{})
	}, opts4)
	if err != nil {
		t.Fatal(err)
	}
	done4 := make(chan error, 1)
	go func() { done4 <- eng4.Run() }()
	<-ready4
	// Send bare ESC first (to test escTimer flush) then two Ctrl+C bytes within 400ms.
	mem4.PushInput([]byte{0x1b})
	time.Sleep(40 * time.Millisecond)
	mem4.PushInput([]byte{0x03, 0x03})
	select {
	case err := <-done4:
		if err != nil {
			t.Fatalf("expected double Ctrl+C clean exit, got %v", err)
		}
	case <-time.After(time.Second):
		eng4.Quit()
		t.Fatal("timed out waiting for double Ctrl+C emergency quit")
	}
}

func TestEngineEventsBurstMidDragUnmountOverflowTooltipAndPaintFlashing(t *testing.T) {
	mem := term.NewMemoryTerminal(30, 10)
	fc := fiber.NewFakeClock(time.Time{})

	opts := DefaultOptions()
	opts.Terminal = mem
	opts.Clock = fc
	opts.Headless = true
	opts.SpatialNavigation = true
	opts.EnableDevTools = true
	opts.DevToolsFactory = func(e *Engine) vdom.Node { return vdom.Text("dt", vdom.HostProps{}) }

	var pasteText string
	var enterCount, leaveCount, wheelCount, dragCount, upCount int
	var showDraggable atomic.Bool
	showDraggable.Store(true)
	var bumpRender func()

	root := func(c *fiber.Ctx) vdom.Node {
		tick, setTick := fiber.UseStateFunc(c, 0)
		bumpRender = func() { setTick(func(n int) int { return n + 1 }) }

		f1 := fiber.UseFocus(c, fiber.FocusOpts{ID: "f1", AutoFocus: true})
		f2 := fiber.UseFocus(c, fiber.FocusOpts{ID: "f2"})

		var dragNode vdom.Node
		if showDraggable.Load() {
			dragNode = vdom.Box(vdom.HostProps{
				TestID: "drag-box",
				Style:  style.Style{Width: style.Cells(10), Height: style.Cells(2)},
				Handlers: layout.EventHandlers{
					OnMouseEnter: func(_ *layout.SyntheticMouseEvent) { enterCount++ },
					OnMouseLeave: func(_ *layout.SyntheticMouseEvent) { leaveCount++ },
					OnMouseMove: func(ev *layout.SyntheticMouseEvent) {
						if ev.Action == term.MouseDrag {
							dragCount++
						}
					},
					OnMouseUp: func(_ *layout.SyntheticMouseEvent) { upCount++ },
					OnWheel:   func(_ *layout.SyntheticMouseEvent) { wheelCount++ },
				},
			}, vdom.Text("DragMe", vdom.HostProps{}))
		}

		return vdom.Box(vdom.HostProps{
			Style: style.Style{FlexDirection: style.Column, Width: style.Pct(100), Height: style.Pct(100)},
		},
			vdom.Box(vdom.HostProps{
				FocusID:   f1.ID,
				Focusable: true,
				Style:     style.Style{Width: style.Cells(10), Height: style.Cells(1)},
				Handlers: layout.EventHandlers{
					OnPaste: func(ev term.PasteEvent) { pasteText = ev.Text },
				},
			}, vdom.Text("This text is definitely way too long to fit in 10 cols", vdom.HostProps{
				Style: style.Style{Width: style.Cells(10), TextWrap: style.WrapTruncate},
			})),
			vdom.Box(vdom.HostProps{
				FocusID:   f2.ID,
				Focusable: true,
				Style:     style.Style{Width: style.Cells(10), Height: style.Cells(1)},
			}, vdom.Text("Second", vdom.HostProps{})),
			dragNode,
			vdom.Text("tick="+string(rune('0'+tick%10)), vdom.HostProps{}),
		)
	}

	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	eng.FlushSync()

	// SubscribeWindowSize & resize (including invalid 0x0 ignored).
	var gotSize term.Rect
	unsubSize := eng.SubscribeWindowSize(func(r term.Rect) { gotSize = r })
	eng.InjectEvent(term.ResizeEvent{Width: 0, Height: 10})
	eng.InjectEvent(term.ResizeEvent{Width: 32, Height: 12})
	eng.FlushSync()
	if gotSize.W != 32 || gotSize.H != 12 {
		t.Fatalf("expected SubscribeWindowSize 32x12, got %+v", gotSize)
	}
	unsubSize()

	// PasteEvent on focused node.
	eng.InjectEvent(term.PasteEvent{Text: "pasted-ok"})
	if pasteText != "pasted-ok" {
		t.Fatalf("expected pasteText 'pasted-ok', got %q", pasteText)
	}

	// Tab, BackTab, Alt+Down, Alt+Up, and F12 DevTools toggle.
	eng.InjectEvent(term.KeyEvent{Key: term.KeyTab})
	if eng.ActiveFocusID() != "f2" {
		t.Fatalf("expected Tab -> f2, got %q", eng.ActiveFocusID())
	}
	eng.InjectEvent(term.KeyEvent{Key: term.KeyBackTab})
	if eng.ActiveFocusID() != "f1" {
		t.Fatalf("expected BackTab -> f1, got %q", eng.ActiveFocusID())
	}
	eng.InjectEvent(term.KeyEvent{Key: term.KeyDown, Mod: term.ModAlt})
	if eng.ActiveFocusID() != "f2" {
		t.Fatalf("expected Alt+Down -> f2, got %q", eng.ActiveFocusID())
	}
	eng.InjectEvent(term.KeyEvent{Key: term.KeyUp, Mod: term.ModAlt})
	if eng.ActiveFocusID() != "f1" {
		t.Fatalf("expected Alt+Up -> f1, got %q", eng.ActiveFocusID())
	}

	eng.InjectEvent(term.KeyEvent{Key: term.KeyF12})
	eng.FlushSync()
	if !eng.DevToolsOpen() {
		t.Fatal("expected F12 to open DevTools")
	}
	eng.SetHighlightRect(&term.Rect{X: 0, Y: 0, W: 10, H: 2})
	eng.FlushSync()
	eng.SetHighlightRect(nil)
	eng.InjectEvent(term.KeyEvent{Key: term.KeyF12})
	eng.FlushSync()

	// Overflow hover tooltip lifecycle: hover truncated text at (1, 0) -> AdvanceClock(250ms) -> paints tooltip -> move off clears.
	eng.InjectEvent(term.MouseEvent{X: 1, Y: 0, Action: term.MouseMove})
	eng.InjectEvent(term.MouseEvent{X: 2, Y: 0, Action: term.MouseMove}) // same node guard
	eng.AdvanceClock(250 * time.Millisecond)
	screen := eng.ScreenBuffer().PlainText()
	if !strings.Contains(screen, "way too long") {
		t.Fatalf("expected overflow tooltip painted after 250ms hover, got:\n%s", screen)
	}
	// Move off to drag-box at (2, 2) -> clears tooltip, triggers MouseLeave/MouseEnter, Wheel.
	eng.InjectEvent(term.MouseEvent{X: 2, Y: 2, Action: term.MouseMove})
	eng.FlushSync()
	eng.InjectEvent(term.MouseEvent{X: 2, Y: 2, Action: term.MouseWheelDown})
	if enterCount == 0 || wheelCount != 1 {
		t.Fatalf("expected enter/wheel events, enter=%d wheel=%d", enterCount, wheelCount)
	}

	// Drag capture + normal drag/release, then mid-drag unmount!
	eng.InjectEvent(term.MouseEvent{X: 2, Y: 2, Button: term.MouseLeft, Action: term.MousePress})
	eng.InjectEvent(term.MouseEvent{X: 25, Y: 8, Button: term.MouseLeft, Action: term.MouseDrag})
	eng.InjectEvent(term.MouseEvent{X: 25, Y: 8, Button: term.MouseLeft, Action: term.MouseRelease})
	if dragCount != 1 || upCount != 1 {
		t.Fatalf("expected captured drag & release, drag=%d up=%d", dragCount, upCount)
	}

	// Start another drag, unmount drag-box mid-drag, then send MouseDrag & MouseRelease!
	eng.InjectEvent(term.MouseEvent{X: 2, Y: 2, Button: term.MouseLeft, Action: term.MousePress})
	showDraggable.Store(false)
	bumpRender()
	eng.FlushSync()
	eng.InjectEvent(term.MouseEvent{X: 28, Y: 9, Button: term.MouseLeft, Action: term.MouseDrag})
	eng.InjectEvent(term.MouseEvent{X: 28, Y: 9, Button: term.MouseLeft, Action: term.MouseRelease})
	if dragCount != 1 {
		t.Fatalf("expected unmounted captured node not to receive drag, dragCount=%d", dragCount)
	}

	// Paint flashing across 2 frames + resize + disable.
	eng.SetPaintFlashing(true)
	if !eng.PaintFlashing() {
		t.Fatal("expected PaintFlashing true")
	}
	eng.Step(0) // frame 1 initializes flashPrevCells
	bumpRender()
	eng.FlushSync() // frame 2 tints changed cell
	eng.InjectEvent(term.ResizeEvent{Width: 34, Height: 12})
	eng.FlushSync()
	eng.SetPaintFlashing(false)

	// Motion and resize floods coalesce to their latest value as they are queued.
	eng.events.push(term.MouseEvent{X: 1, Y: 1, Action: term.MouseMove})
	eng.events.push(term.MouseEvent{X: 2, Y: 1, Action: term.MouseMove})
	eng.events.push(term.MouseEvent{X: 3, Y: 2, Button: term.MouseLeft, Action: term.MouseDrag})
	eng.events.push(term.MouseEvent{X: 4, Y: 2, Button: term.MouseLeft, Action: term.MouseDrag})
	eng.events.push(term.ResizeEvent{Width: 35, Height: 12})
	eng.events.push(term.ResizeEvent{Width: 36, Height: 12})
	if n := eng.events.pending(); n != 3 {
		t.Fatalf("expected 6 flood events to coalesce into 3, got %d", n)
	}
	eng.processQueuedEvents(0)
	if ws := eng.WindowSize(); ws.W != 36 {
		t.Fatalf("expected coalesced resize width 36, got %d", ws.W)
	}

	// Late probe event through handleEvent.
	eng.InjectEvent(term.BackgroundColorEvent{Color: style.RGB(0, 0, 0)})

	// Test Ctrl+C default quit when unhandled.
	eng.InjectEvent(term.KeyEvent{Key: term.KeyRune, Rune: 'c', Mod: term.ModCtrl})
	select {
	case <-eng.quitCh:
	default:
		t.Fatal("expected unhandled Ctrl+C to call Quit()")
	}
	_ = leaveCount
}

func TestEngineAnimationsWorkersRealClockAndAdvanceClockFallback(t *testing.T) {
	mem := term.NewMemoryTerminal(40, 10)
	opts := DefaultOptions()
	opts.Terminal = mem
	opts.Headless = true
	// Use default real clock here to cover engineRealClock and non-FakeClock AdvanceClock fallback!
	eng, err := NewEngine(func(c *fiber.Ctx) vdom.Node { return vdom.Text("clk", vdom.HostProps{}) }, opts)
	if err != nil {
		t.Fatal(err)
	}

	var animSteps int
	stopAnim := eng.RegisterAnimation(func(dt time.Duration) bool {
		animSteps++
		return animSteps < 2 // expires on 2nd step
	})
	if !eng.hasActiveAnimations() {
		t.Fatal("expected active animation")
	}
	eng.AdvanceClock(-time.Millisecond) // negative no-op
	eng.AdvanceClock(16 * time.Millisecond)
	eng.AdvanceClock(16 * time.Millisecond)
	if eng.hasActiveAnimations() {
		t.Fatal("expected animation to expire after 2 steps")
	}
	stopAnim() // idempotent cleanup

	// Also test FakeClock AdvanceClock stepping active animation.
	fc := fiber.NewFakeClock(time.Time{})
	optsFC := DefaultOptions()
	optsFC.Terminal = term.NewMemoryTerminal(40, 10)
	optsFC.Clock = fc
	optsFC.Headless = true
	engFC, err := NewEngine(func(c *fiber.Ctx) vdom.Node { return vdom.Text("fc", vdom.HostProps{}) }, optsFC)
	if err != nil {
		t.Fatal(err)
	}
	fcSteps := 0
	engFC.RegisterAnimation(func(_ time.Duration) bool {
		fcSteps++
		return fcSteps < 3
	})
	engFC.AdvanceClock(50 * time.Millisecond)
	if fcSteps < 3 {
		t.Fatalf("expected FakeClock AdvanceClock to drive animation to completion, got %d", fcSteps)
	}
	engFC.Quit()

	// engineRealClock AfterFunc & Every.
	clk := eng.Clock()
	if clk.Now().IsZero() {
		t.Fatal("expected non-zero real clock time")
	}
	stopNil := clk.AfterFunc(-time.Millisecond, nil)
	stopNil()
	fired := make(chan struct{})
	clk.AfterFunc(-time.Millisecond, func() { close(fired) })
	select {
	case <-fired:
	case <-time.After(time.Second):
		t.Fatal("realClock AfterFunc did not fire")
	}

	var everyCount atomic.Int32
	stopEvery := clk.Every(2*time.Millisecond, func() {
		everyCount.Add(1)
	})
	deadline := time.Now().Add(time.Second)
	for everyCount.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	stopEvery()
	if everyCount.Load() == 0 {
		t.Fatal("realClock Every did not tick")
	}

	// SpawnWorker: normal, panic recovery, and context cancellation.
	workerDone := make(chan struct{})
	eng.SpawnWorker(context.Background(), func(_ context.Context) {
		close(workerDone)
	})
	<-workerDone

	panicDone := make(chan struct{})
	eng.SpawnWorker(nil, func(_ context.Context) {
		defer close(panicDone)
		panic("worker panic")
	})
	<-panicDone

	wCtx, wCancel := context.WithCancel(context.Background())
	canceledCh := make(chan struct{})
	eng.SpawnWorker(wCtx, func(ctx context.Context) {
		<-ctx.Done()
		close(canceledCh)
	})
	wCancel()
	<-canceledCh

	eng.shutdown()
}

func TestFocusManagerUnregisterAndSortedPortals(t *testing.T) {
	changes := 0
	fm := NewFocusManager(func() { changes++ })
	fm.Register("a", true)
	fm.Register("b", false)
	fm.Register("c", false)

	fm.SetFocus("b")
	fm.Unregister("b") // middle active element -> advances to "c"
	if fm.Active() != "c" {
		t.Fatalf("expected focus to advance to 'c', got %q", fm.Active())
	}
	fm.Unregister("c") // last active element -> wraps to "a"
	if fm.Active() != "a" {
		t.Fatalf("expected focus to wrap to 'a', got %q", fm.Active())
	}
	fm.Unregister("a") // last remaining -> ""
	if fm.Active() != "" {
		t.Fatalf("expected empty active focus, got %q", fm.Active())
	}

	// Multiple portals with different ZIndex: highest ZIndex FocusTrap wins.
	pLow := layout.NewNode(layout.KindBox, "PortalLow")
	pLow.Style.ZIndex = 10
	pLow.FocusTrap = true
	pLowChild := layout.NewNode(layout.KindBox, "low")
	pLowChild.Focusable, pLowChild.FocusID = true, "low"
	pLowChild.Rect = term.Rect{X: 0, Y: 0, W: 5, H: 1}
	pLowChild.ClipRect = pLowChild.Rect
	pLow.AppendChild(pLowChild)

	pHigh := layout.NewNode(layout.KindBox, "PortalHigh")
	pHigh.Style.ZIndex = 50
	pHigh.FocusTrap = true
	pHighChild := layout.NewNode(layout.KindBox, "high")
	pHighChild.Focusable, pHighChild.FocusID = true, "high"
	pHighChild.Rect = term.Rect{X: 0, Y: 0, W: 5, H: 1}
	pHighChild.ClipRect = pHighChild.Rect
	pHigh.AppendChild(pHighChild)

	portals := []*layout.Node{pHigh, pLow}
	fm.Cycle(nil, portals, +1)
	if fm.Active() != "high" {
		t.Fatalf("expected highest ZIndex FocusTrap 'high', got %q", fm.Active())
	}
	if n := findFocusedNode(nil, portals, "low"); n != pLowChild {
		t.Fatal("expected findFocusedNode to locate 'low' in lower portal")
	}
	if n := findFocusedNode(nil, portals, ""); n != nil {
		t.Fatal("expected empty activeID to return nil")
	}
	_ = changes
}

func TestMetricsCommitsFlameTreeAndBounds(t *testing.T) {
	var m Metrics
	emptySnap := m.Snapshot()
	if emptySnap.FrameCount != 0 {
		t.Fatalf("expected 0 FrameCount initially, got %d", emptySnap.FrameCount)
	}
	if percentile(nil, 0.5) != 0 {
		t.Fatal("expected percentile(nil) = 0")
	}

	// Record > 24 slow renders and > 32 commits to verify bounded ring buffers.
	slowBatch := make([]fiber.SlowRenderRecord, 30)
	for i := range slowBatch {
		slowBatch[i] = fiber.SlowRenderRecord{Name: "SlowComp", Duration: time.Millisecond}
	}
	m.Record(FrameSample{Total: time.Millisecond, Interrupted: true}, slowBatch)
	for i := 0; i < 35; i++ {
		m.RecordCommit(CommitRecord{Total: int64(i)})
	}
	snap := m.Snapshot()
	if len(snap.SlowRenders) != 24 || len(snap.Commits) != 32 || snap.InterruptCount != 1 {
		t.Fatalf("unexpected bounded metrics: slow=%d commits=%d interrupts=%d",
			len(snap.SlowRenders), len(snap.Commits), snap.InterruptCount)
	}

	// BuildFlameTree covering nil, DevTools portal skip, Offscreen hidden skip, and component roll-up.
	if root, ok := BuildFlameTree(nil); root != nil || ok {
		t.Fatal("BuildFlameTree(nil) should return nil, false")
	}
	tree := &fiber.FiberSnapshot{
		ID:        1,
		Tag:       fiber.HostRoot,
		Name:      "HostRoot",
		DidRender: true,
		Children: []*fiber.FiberSnapshot{
			{
				ID:       2,
				Tag:      fiber.Portal,
				DevTools: true,
				Children: []*fiber.FiberSnapshot{
					{ID: 3, Tag: fiber.FunctionComponent, Name: "devtools.devToolsComponent"},
				},
			},
			{
				ID:        4,
				Tag:       fiber.OffscreenComponent,
				Name:      "Activity",
				Hidden:    true,
				DidRender: true,
			},
			{
				ID:   5,
				Tag:  fiber.HostComponent,
				Name: "Box",
				Children: []*fiber.FiberSnapshot{
					{ID: 6, Tag: fiber.FunctionComponent, Name: "App", DidRender: true, ActualDuration: 5000},
				},
			},
		},
	}
	flame, appRendered := BuildFlameTree(tree)
	if flame == nil || !appRendered || len(flame.Children) != 2 {
		t.Fatalf("unexpected BuildFlameTree result: flame=%+v appRendered=%v", flame, appRendered)
	}
}

func TestEngineShutdownPassiveEffectQuitRaceFree(t *testing.T) {
	for i := 0; i < 5; i++ {
		mem := term.NewMemoryTerminal(40, 10)
		opts := DefaultOptions()
		opts.Terminal = mem
		opts.DisableProbe = true

		cleaned := atomic.Bool{}
		eng, err := NewEngine(func(c *fiber.Ctx) vdom.Node {
			app := fiber.UseApp(c)
			fiber.UseEffect(c, func() fiber.Cleanup {
				app.Quit()
				return func() { cleaned.Store(true) }
			}, fiber.OnMount)
			return vdom.Text("effect-quit", vdom.HostProps{})
		}, opts)
		if err != nil {
			t.Fatal(err)
		}
		if err := eng.Run(); err != nil {
			t.Fatalf("Run error: %v", err)
		}
		if !cleaned.Load() {
			t.Fatal("expected passive effect cleanup to run on shutdown")
		}
	}
}
