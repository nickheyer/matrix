package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/graphics/kitty"
	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/internal/vdom"
	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// testTerm wraps a MemoryTerminal and records when it was restored / closed.
type testTerm struct {
	*term.MemoryTerminal
	restored atomic.Bool
	closed   atomic.Bool
}

func (a *testTerm) Restore() error {
	a.restored.Store(true)
	return a.MemoryTerminal.Restore()
}

func (a *testTerm) Close() error {
	a.closed.Store(true)
	return a.MemoryTerminal.Close()
}

func startTestEngine(t *testing.T, root func(c *fiber.Ctx) vdom.Node, mutate func(*Options)) (*Engine, *testTerm, chan error) {
	t.Helper()
	at := &testTerm{MemoryTerminal: term.NewMemoryTerminal(80, 24)}
	opts := DefaultOptions()
	opts.Terminal = at
	opts.Headless = false
	opts.DisableProbe = true
	opts.EnableDevTools = false
	if mutate != nil {
		mutate(&opts)
	}
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- eng.Run() }()
	return eng, at, done
}

func testWaitFor(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// A concurrent (time-sliced) render must keep working slice after slice while nothing more
// urgent is waiting. Doing one short slice per frame tick and sleeping until the next tick
// stretches a render that needs 60ms of CPU over many frames.
func TestConcurrentRenderDoesNotIdleBetweenSlices(t *testing.T) {
	const cells = 60
	const perCell = time.Millisecond

	var set func(int)
	committed := make(chan struct{})
	var once sync.Once

	slowCell := func(c *fiber.Ctx, v int) vdom.Node {
		if v > 0 {
			time.Sleep(perCell)
		}
		return vdom.Text(fmt.Sprintf("%d", v), vdom.HostProps{})
	}
	root := func(c *fiber.Ctx) vdom.Node {
		v, sv := fiber.UseState(c, 0)
		set = sv
		fiber.UseLayoutEffect(c, func() fiber.Cleanup {
			if v == 1 {
				once.Do(func() { close(committed) })
			}
			return nil
		}, v)
		kids := make([]vdom.Node, cells)
		for i := range kids {
			kids[i] = fiber.FC(slowCell, v)
		}
		return vdom.Box(vdom.HostProps{}, kids...)
	}

	// A slow frame rate makes the difference unmistakable: one 4ms slice per 50ms frame would
	// need 15+ frames (~750ms) for 60ms of rendering.
	eng, _, done := startTestEngine(t, root, func(o *Options) { o.TargetFPS = 20 })
	defer func() {
		eng.Quit()
		<-done
	}()
	testWaitFor(t, "initial frame", 2*time.Second, func() bool { return eng.MetricsSnapshot().FrameCount > 0 })

	start := time.Now()
	eng.reconciler.StartTransition(func() { set(1) })
	select {
	case <-committed:
	case <-time.After(5 * time.Second):
		t.Fatalf("transition never committed")
	}
	work := time.Duration(cells) * perCell
	if elapsed := time.Since(start); elapsed > 6*work {
		t.Fatalf("a transition needing ~%v of rendering took %v to commit: the loop idles between time slices", work, elapsed)
	}
}

// Quit must end Run promptly even when a background task ignores its cancelled context:
// a worker stuck in a blocking call cannot be allowed to hold the application hostage.
func TestQuitReturnsDespiteStuckWorker(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{})
	var once sync.Once

	root := func(c *fiber.Ctx) vdom.Node {
		st := fiber.UseAsync(c, func(ctx context.Context) (int, error) {
			once.Do(func() { close(started) })
			<-release // ignores ctx, like a blocking syscall or a library call without a context
			return 1, nil
		}, fiber.OnMount)
		return vdom.Text(fmt.Sprintf("loading=%v", st.Loading), vdom.HostProps{})
	}
	eng, at, done := startTestEngine(t, root, nil)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		eng.Quit()
		t.Fatalf("worker never started")
	}

	eng.Quit()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("Run did not return within 3s of Quit while a worker was stuck (terminal closed=%v restored=%v)", at.closed.Load(), at.restored.Load())
	}
	if !at.restored.Load() {
		t.Fatalf("terminal was not restored")
	}
}

// Double Ctrl+C is the emergency exit: it must give the terminal back even when the UI
// goroutine is stuck inside user code and can no longer shut down by itself.
func TestEmergencyExitRestoresTerminalWhenUIHangs(t *testing.T) {
	hang := make(chan struct{})
	defer close(hang)
	var once sync.Once
	hung := make(chan struct{})

	root := func(c *fiber.Ctx) vdom.Node {
		fiber.UseKey(c, func(ev *layout.SyntheticKeyEvent) {
			if ev.Rune == 'h' {
				once.Do(func() { close(hung) })
				<-hang // a handler that never returns
			}
		})
		return vdom.Text("app", vdom.HostProps{})
	}
	eng, at, _ := startTestEngine(t, root, nil)
	eng.emergencyGrace = 100 * time.Millisecond
	testWaitFor(t, "initial frame", 2*time.Second, func() bool { return eng.MetricsSnapshot().FrameCount > 0 })

	at.PushInput([]byte("h"))
	<-hung
	at.PushInput([]byte{0x03})
	time.Sleep(20 * time.Millisecond)
	at.PushInput([]byte{0x03})

	deadline := time.Now().Add(3 * time.Second)
	for !at.restored.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !at.restored.Load() {
		t.Fatalf("double Ctrl+C did not restore the terminal while the UI goroutine was hung")
	}
}

type rawFailTerm struct {
	*term.MemoryTerminal
	closed atomic.Int32
}

var errNoTTY = errors.New("not a tty")

func (r *rawFailTerm) EnterRaw() error { return errNoTTY }

func (r *rawFailTerm) Close() error {
	r.closed.Add(1)
	return r.MemoryTerminal.Close()
}

func closedWithin(ch <-chan struct{}, d time.Duration) bool {
	select {
	case <-ch:
		return true
	case <-time.After(d):
		return false
	}
}

// Run failing to put the terminal into raw mode is torn down the same way.
func TestRunEnterRawErrorTearsEngineDown(t *testing.T) {
	workerStopped := make(chan struct{})
	rt := &rawFailTerm{MemoryTerminal: term.NewMemoryTerminal(20, 4)}
	opts := DefaultOptions()
	opts.Terminal = rt
	opts.DisableProbe = true
	eng, err := NewEngine(func(c *fiber.Ctx) vdom.Node { return vdom.Text("x", vdom.HostProps{}) }, opts)
	if err != nil {
		t.Fatal(err)
	}
	eng.SpawnWorker(nil, func(ctx context.Context) { //nolint:staticcheck // intentionally verifies nil context fallback
		<-ctx.Done()
		close(workerStopped)
	})
	if err := eng.Run(); !errors.Is(err, errNoTTY) {
		t.Fatalf("Run returned %v, want the EnterRaw error", err)
	}
	if eng.baseCtx.Err() == nil {
		t.Fatalf("the engine's context is still live after Run failed")
	}
	if !closedWithin(workerStopped, 2*time.Second) {
		t.Fatalf("a background worker was left running after Run failed")
	}
	if rt.closed.Load() == 0 {
		t.Fatalf("the terminal was not closed after Run failed")
	}
	if !closedWithin(eng.runDone, time.Second) {
		t.Fatalf("runDone was not closed")
	}
}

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

func (p *plainTerm) EnterRaw() error { return nil }

func (p *plainTerm) Restore() error { return nil }

func (p *plainTerm) Size() (int, int, error) { return p.w, p.h, nil }

func (p *plainTerm) Read(_ []byte) (int, error) { return 0, io.EOF }

func (p *plainTerm) Write(b []byte) (int, error) { return len(b), nil }

func (p *plainTerm) ResizeCh() <-chan term.ResizeEvent { return p.resizeC }

func (p *plainTerm) ColorProfile() style.ColorProfile { return style.ProfileANSI256 }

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
	go func() { done <- eng.RunContext(nil) }() //nolint:staticcheck // intentionally verifies nil context fallback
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
	eng.SpawnWorker(nil, func(_ context.Context) { //nolint:staticcheck // intentionally verifies nil context fallback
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

// An overlay that closes gives focus back to whatever had it before. When that control
// unmounts in the same commit, focus must not stay on its id for good.
func TestFocusHandedToAnUnmountedElementMovesOnAfterTheCommit(t *testing.T) {
	var setShow func(bool)
	control := func(c *fiber.Ctx, id string) vdom.Node {
		h := fiber.UseFocus(c, fiber.FocusOpts{ID: id})
		label := id
		if h.Focused {
			label = "[" + id + "]"
		}
		return vdom.Text(label, vdom.HostProps{FocusID: id, Focusable: true})
	}
	root := func(c *fiber.Ctx) vdom.Node {
		show, set := fiber.UseState(c, true)
		setShow = set
		children := []vdom.Node{fiber.FC(control, "keeps")}
		if show {
			children = append(children, fiber.FC(control, "closes"))
		}
		return vdom.Box(vdom.HostProps{}, children...)
	}
	opts := DefaultOptions()
	opts.Headless = true
	opts.EnableDevTools = false
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	eng.FlushSync()

	eng.SetFocus("closes")
	eng.FlushSync()
	if got := eng.ActiveFocusID(); got != "closes" {
		t.Fatalf("focus is on %q, want the control that is about to close", got)
	}
	// The control unmounts, and something hands focus back to it afterwards.
	setShow(false)
	eng.FlushSync()
	eng.SetFocus("closes")
	eng.FlushSync()
	if got := eng.ActiveFocusID(); got != "keeps" {
		t.Fatalf("focus is on %q after the control it was handed to unmounted, want the remaining control", got)
	}
}

// TargetFPS is a cap. State that changes faster than the frame rate - a 2ms timer here, a
// widget that reports back from its paint, two intervals in one application - is painted with
// the next frame tick, not the moment the previous frame's write returns: on a terminal that
// drains at once that was one frame per update, however many frames a second were asked for.
func TestStateUpdatesArePacedToTargetFPS(t *testing.T) {
	var set atomic.Pointer[func(func(int) int)]
	root := func(c *fiber.Ctx) vdom.Node {
		n, setN := fiber.UseStateFunc(c, 0)
		set.Store(&setN)
		return vdom.Text("n="+strconv.Itoa(n), vdom.HostProps{})
	}
	const fps = 20
	eng, _, done := startTestEngine(t, root, func(o *Options) { o.TargetFPS = fps })
	defer func() {
		eng.Quit()
		<-done
	}()
	testWaitFor(t, "initial frame", 2*time.Second, func() bool { return eng.MetricsSnapshot().FrameCount > 0 })

	const window = 600 * time.Millisecond
	before := eng.MetricsSnapshot().FrameCount
	start := time.Now()
	updates := 0
	for time.Since(start) < window {
		(*set.Load())(func(n int) int { return n + 1 })
		updates++
		time.Sleep(2 * time.Millisecond)
	}
	elapsed := time.Since(start)
	frames := int(eng.MetricsSnapshot().FrameCount - before)

	want := int(elapsed.Seconds()*fps) + 1
	if frames > want+want/2 {
		t.Fatalf("%d frames in %v at TargetFPS %d (%d updates): want about %d", frames, elapsed.Round(time.Millisecond), fps, updates, want)
	}
	if frames < want/2 {
		t.Fatalf("only %d frames in %v at TargetFPS %d: the updates were not painted", frames, elapsed.Round(time.Millisecond), fps)
	}
}

// earlyClock is a Clock (as WithClock accepts) whose timers fire a little before Now() says
// they are due - what a clock with a coarse or per-frame cached Now() looks like to its users.
type earlyClock struct {
	*fiber.FakeClock
	early time.Duration
}

func (c earlyClock) AfterFunc(d time.Duration, fn func()) fiber.Cleanup {
	return c.FakeClock.AfterFunc(max(0, d-c.early), fn)
}

// The debounce timer of a deferred graphics heal having fired means no timer is pending any
// more. If the heal still is not due when the frame it woke gets to it, another timer must be
// armed: otherwise the loss stays pending with nothing left to wake the loop for it.
func TestGraphicsHealRearmsWhenDebounceTimerFiredEarly(t *testing.T) {
	mem := term.NewMemoryTerminal(40, 12)
	caps := mem.Capabilities()
	caps.KittyGraphics = true
	caps.CellWidthPx = 8
	caps.CellHeightPx = 16
	mem.SetCapabilities(caps)
	fake := fiber.NewFakeClock(time.Time{})

	pb := graphics.NewPixelBuffer(48, 32)
	pb.Clear(style.RGB(40, 120, 220))
	root := func(c *fiber.Ctx) vdom.Node {
		return vdom.Canvas(func(buf *term.Buffer, rect term.Rect) {
			buf.DrawImageWithID(77, term.Rect{X: rect.X + 2, Y: rect.Y + 1, W: 6, H: 2}, pb, graphics.ModeAuto)
		}, vdom.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}})
	}
	opts := DefaultOptions()
	opts.Terminal = mem
	opts.Headless = true
	opts.Clock = earlyClock{FakeClock: fake, early: 20 * time.Millisecond}
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Quit()
	eng.FlushSync()

	currentID := func() int {
		m := kittyPutRE.FindAllStringSubmatch(mem.Output(), -1)
		id, _ := strconv.Atoi(m[len(m)-1][1])
		return id
	}
	uploads := func() int { return strings.Count(mem.Output(), "\x1b_Ga=t,") }
	lose := func() {
		eng.InjectEvent(term.KittyGraphicsEvent{ID: currentID(), Message: "ENOENT:No such image"})
		eng.FlushSync()
	}

	fake.Advance(10 * time.Second)
	lose() // healed at once
	if uploads() != 2 {
		t.Fatalf("first loss: uploads=%d, want 2", uploads())
	}
	fake.Advance(50 * time.Millisecond)
	lose() // inside the debounce window: deferred, timer armed
	if uploads() != 2 || fake.PendingCount() != 1 {
		t.Fatalf("deferred loss: uploads=%d timers=%d, want 2 and 1", uploads(), fake.PendingCount())
	}

	// The timer fires 20ms before the window closes; the frame it wakes cannot heal yet.
	fake.Advance(graphicsHealDebounce - 50*time.Millisecond - 20*time.Millisecond)
	if !eng.hasPendingActivity() {
		t.Fatalf("the fired debounce timer did not ask for a frame")
	}
	eng.FlushSync()
	if uploads() == 2 && fake.PendingCount() == 0 {
		t.Fatalf("the heal is still deferred but no timer is armed for it: nothing will ever wake the loop")
	}

	// Let the re-armed timer(s) run their course: the heal happens, exactly once.
	for i := 0; i < 10 && uploads() == 2; i++ {
		fake.Advance(5 * time.Millisecond)
		if eng.hasPendingActivity() {
			eng.FlushSync()
		}
	}
	if uploads() != 3 {
		t.Fatalf("deferred heal never ran: uploads=%d", uploads())
	}
	fake.Advance(2 * graphicsHealDebounce)
	eng.FlushSync()
	if uploads() != 3 || eng.hasPendingActivity() || fake.PendingCount() != 0 {
		t.Fatalf("heal did not settle: uploads=%d pending=%v timers=%d", uploads(), eng.hasPendingActivity(), fake.PendingCount())
	}
}

var kittyPutRE = regexp.MustCompile(`\x1b_Ga=p,i=(\d+),`)

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// TestGraphicsErrorRepliesHealImageStoreAndNeverReachTheApp runs the real engine loop against a
// terminal that reports (through the real input path, split across reads) that it no longer
// stores an image the renderer relies on. The engine must re-upload, the application must never
// see a byte of the reply as key input, and the reply must not be mistaken for a failed
// capability probe.
func TestGraphicsErrorRepliesHealImageStoreAndNeverReachTheApp(t *testing.T) {
	mem := term.NewMemoryTerminal(40, 12)
	caps := mem.Capabilities()
	caps.KittyGraphics = true
	caps.CellWidthPx = 8
	caps.CellHeightPx = 16
	mem.SetCapabilities(caps)

	images := map[rune]*graphics.PixelBuffer{}
	for i, r := range []rune{'a', 'b'} {
		pb := graphics.NewPixelBuffer(48, 32)
		pb.Clear(style.RGB(uint8(60+i*120), 120, 220))
		images[r] = pb
	}

	var mu sync.Mutex
	var keys []rune
	root := func(c *fiber.Ctx) vdom.Node {
		which, setWhich := fiber.UseState(c, 'a')
		fiber.UseKey(c, func(ev *layout.SyntheticKeyEvent) {
			mu.Lock()
			keys = append(keys, ev.Rune)
			mu.Unlock()
			if ev.Key == term.KeyRune && (ev.Rune == 'a' || ev.Rune == 'b') {
				setWhich(ev.Rune)
			}
		})
		return vdom.Canvas(func(buf *term.Buffer, rect term.Rect) {
			buf.DrawImageWithID(77, term.Rect{X: rect.X + 2, Y: rect.Y + 1, W: 6, H: 2}, images[which], graphics.ModeAuto)
		}, vdom.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}})
	}

	opts := DefaultOptions()
	opts.Terminal = mem
	opts.Headless = false
	opts.DisableProbe = true
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- eng.Run() }()
	defer func() {
		eng.Quit()
		<-done
	}()

	uploads := func() int { return strings.Count(mem.Output(), "\x1b_Ga=t,") }
	lastPutID := func() uint32 {
		m := kittyPutRE.FindAllStringSubmatch(mem.Output(), -1)
		if len(m) == 0 {
			return 0
		}
		id, _ := strconv.ParseUint(m[len(m)-1][1], 10, 32)
		return uint32(id)
	}

	waitFor(t, "mount upload", func() bool { return uploads() == 1 })
	mem.PushInput([]byte("b"))
	waitFor(t, "image b upload", func() bool { return uploads() == 2 })
	mem.PushInput([]byte("a"))
	// Image a is still stored in the terminal: switching back only re-places it.
	waitFor(t, "image a re-placed", func() bool { return strings.Count(mem.Output(), "\x1b_Ga=p,") == 3 })
	if uploads() != 2 {
		t.Fatalf("switching back to a stored image must not upload, got %d uploads", uploads())
	}
	lost := lastPutID()
	if !kitty.IsStoreImageID(lost) {
		t.Fatalf("unexpected placed image id %d", lost)
	}

	// The terminal lost its store: it answers the put with ENOENT. kitty also names the
	// placement; replies arrive split across reads, with a duplicate and an unrelated OK.
	reply := "\x1b_Gi=" + strconv.FormatUint(uint64(lost), 10) + ",p=77;ENOENT:Put command refers to non-existent image\x1b\\"
	mem.PushInput([]byte(reply[:1]))
	mem.PushInput([]byte(reply[1:9]))
	mem.PushInput([]byte(reply[9 : len(reply)-1]))
	mem.PushInput([]byte(reply[len(reply)-1:] + reply + "\x1b_Gi=" + strconv.FormatUint(uint64(lost), 10) + ";OK\x1b\\"))

	waitFor(t, "heal re-upload", func() bool { return uploads() == 3 })
	out := mem.Output()
	healFrame := out[strings.LastIndex(out, "\x1b_Ga=t,"):]
	if !strings.Contains(healFrame, "\x1b_Ga=p,") || !strings.Contains(healFrame, "a=d,d=I,") {
		t.Fatalf("heal frame must re-put the slot and free the forgotten images: %q", healFrame)
	}
	if strings.Index(healFrame, "a=d,d=I,") < strings.Index(healFrame, "\x1b_Ga=p,") {
		t.Fatalf("heal frame freed the old image before the new placement was live: %q", healFrame)
	}

	// A real key typed right after the reply still arrives, and nothing else ever did.
	mem.PushInput([]byte("z"))
	waitFor(t, "key after replies", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(keys) == 3
	})
	mu.Lock()
	got := string(keys)
	mu.Unlock()
	if got != "baz" {
		t.Fatalf("application saw key input %q, want exactly %q (graphics replies must never surface as keys)", got, "baz")
	}
	if !eng.Capabilities().KittyGraphics {
		t.Fatalf("an error reply to a placement must not be mistaken for a failed capability probe")
	}

	// Stale replies naming the forgotten id change nothing.
	before := len(mem.Output())
	mem.PushInput([]byte(reply))
	mem.PushInput([]byte("q"))
	waitFor(t, "key after stale reply", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(keys) == 4
	})
	if tail := mem.Output()[before:]; strings.Contains(tail, "\x1b_G") {
		t.Fatalf("a stale reply for a forgotten image id caused graphics traffic: %q", tail)
	}
}

// The mouse pointer takes the shape of what it is over: Style.MouseShape of the node under it
// or of the nearest ancestor that sets one, and the terminal's own pointer again elsewhere.
func TestMousePointerTakesTheShapeOfTheHoveredNode(t *testing.T) {
	root := func(c *fiber.Ctx) vdom.Node {
		return vdom.Box(vdom.HostProps{Style: style.Style{Width: style.Cells(40), Height: style.Cells(6)}},
			vdom.Box(vdom.HostProps{Style: style.Style{Height: style.Cells(1), MouseShape: style.MouseShapePointer}},
				vdom.Text("a button", vdom.HostProps{}), // inherits the hand from its parent
			),
			vdom.Text("an input", vdom.HostProps{Style: style.Style{Height: style.Cells(1), MouseShape: style.MouseShapeText}}),
			vdom.Text("plain text", vdom.HostProps{Style: style.Style{Height: style.Cells(1)}}),
		)
	}
	run := func(caps term.Capabilities) (*Engine, *term.MemoryTerminal) {
		mem := term.NewMemoryTerminal(40, 6)
		mem.SetCapabilities(caps)
		opts := DefaultOptions()
		opts.Terminal = mem
		opts.Headless = true
		opts.EnableDevTools = false
		eng, err := NewEngine(root, opts)
		if err != nil {
			t.Fatal(err)
		}
		eng.FlushSync()
		mem.ResetOutput()
		return eng, mem
	}
	move := func(eng *Engine, mem *term.MemoryTerminal, x, y int) string {
		mem.ResetOutput()
		eng.InjectEvent(term.MouseEvent{X: x, Y: y, Action: term.MouseMove})
		return mem.Output()
	}

	eng, mem := run(term.Capabilities{ColorProfile: style.ProfileTrueColor, MouseSGR: true, MouseShapes: true})
	if got := move(eng, mem, 3, 0); !strings.Contains(got, "\x1b]22;pointer\x1b\\") {
		t.Fatalf("over the button: %q, want the pointer shape", got)
	}
	if got := move(eng, mem, 5, 0); strings.Contains(got, "\x1b]22;") {
		t.Fatalf("moving within the button sent the shape again: %q", got)
	}
	if got := move(eng, mem, 3, 1); !strings.Contains(got, "\x1b]22;text\x1b\\") {
		t.Fatalf("over the input: %q, want the text shape", got)
	}
	if got := move(eng, mem, 3, 2); !strings.Contains(got, "\x1b]22;\x1b\\") {
		t.Fatalf("over plain text: %q, want the terminal's own pointer back", got)
	}

	// xterm names shapes after the X11 cursor font.
	eng, mem = run(term.Capabilities{ColorProfile: style.ProfileTrueColor, MouseSGR: true, MouseShapes: true, TerminalName: "XTerm(411)"})
	if got := move(eng, mem, 3, 0); !strings.Contains(got, "\x1b]22;hand2\x1b\\") {
		t.Fatalf("over the button in xterm: %q, want the X11 cursor name", got)
	}

	if got := move(eng, mem, 3, 2); !strings.Contains(got, "\x1b]22;xterm\x1b\\") {
		t.Fatalf("leaving the button in xterm: %q, want its stock pointer by name", got)
	}

	// A terminal without pointer shapes is sent nothing.
	eng, mem = run(term.Capabilities{ColorProfile: style.ProfileTrueColor, MouseSGR: true})
	if got := move(eng, mem, 3, 0); strings.Contains(got, "\x1b]22;") {
		t.Fatalf("a terminal without pointer shapes was sent %q", got)
	}
}

// floodTerm is a terminal whose peer has an endless supply of input: every Read returns more of
// it at once. It counts what the engine actually took.
type floodTerm struct {
	*term.MemoryTerminal
	mu       sync.Mutex
	script   []byte // served first, once
	filler   byte   // then this byte, forever (0: nothing more, Read blocks until Close)
	read     atomic.Int64
	writes   atomic.Int64 // frames written to the terminal
	closed   atomic.Bool
	restored atomic.Bool
	stop     chan struct{}
	stopOnce sync.Once
}

func newFloodTerm(script string, filler byte) *floodTerm {
	return &floodTerm{MemoryTerminal: term.NewMemoryTerminal(80, 24), script: []byte(script), filler: filler, stop: make(chan struct{})}
}

func (f *floodTerm) Read(p []byte) (int, error) {
	select {
	case <-f.stop:
		return 0, fmt.Errorf("closed")
	default:
	}
	f.mu.Lock()
	if len(f.script) > 0 {
		n := copy(p, f.script)
		f.script = f.script[n:]
		f.mu.Unlock()
		f.read.Add(int64(n))
		return n, nil
	}
	filler := f.filler
	f.mu.Unlock()
	if filler == 0 {
		<-f.stop
		return 0, fmt.Errorf("closed")
	}
	for i := range p {
		p[i] = filler
	}
	f.read.Add(int64(len(p)))
	return len(p), nil
}

func (f *floodTerm) Write(p []byte) (int, error) {
	f.writes.Add(1)
	return f.MemoryTerminal.Write(p)
}

func (f *floodTerm) endFlood() {
	f.mu.Lock()
	f.filler = 0
	f.mu.Unlock()
}

func (f *floodTerm) Close() error {
	f.closed.Store(true)
	f.stopOnce.Do(func() { close(f.stop) })
	return f.MemoryTerminal.Close()
}

func (f *floodTerm) Restore() error {
	f.restored.Store(true)
	return f.MemoryTerminal.Restore()
}

func runFloodEngine(t *testing.T, ft *floodTerm, root func(c *fiber.Ctx) vdom.Node) (*Engine, chan error) {
	t.Helper()
	opts := DefaultOptions()
	opts.Terminal = ft
	opts.DisableProbe = true
	opts.EnableDevTools = false
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	eng.events.limit = 64 << 10 // keep the test small; the mechanism is the same
	done := make(chan error, 1)
	go func() { done <- eng.Run() }()
	return eng, done
}

// While one frame is slow, input keeps arriving - and whoever is at the other end of the
// terminal may send it much faster than a person types (a paste without bracketed paste, a file
// piped into stdin, a remote SSH or WebSocket peer). The engine must stop taking input once a
// bounded amount is queued, so that the sender is held back by the transport, and must deliver
// everything it did take, in order, when the frame is over.
func TestInputFloodIsHeldBackNotBufferedWithoutBound(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var handled atomic.Int64
	var order atomic.Bool // set when a key arrives out of order
	root := func(c *fiber.Ctx) vdom.Node {
		fiber.UseKey(c, func(ev *layout.SyntheticKeyEvent) {
			switch ev.Rune {
			case 'b':
				close(entered)
				<-release // one slow frame
			case 'a':
				handled.Add(1)
			default:
				order.Store(true)
			}
		})
		return vdom.Text("flood", vdom.HostProps{})
	}
	ft := newFloodTerm("b", 'a')
	eng, done := runFloodEngine(t, ft, root)
	defer func() {
		eng.Quit()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("engine did not shut down")
		}
	}()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the slow key handler never ran")
	}
	// The peer has unlimited input ready. Give the engine ample time to take all it wants.
	time.Sleep(300 * time.Millisecond)
	taken := ft.read.Load()
	time.Sleep(200 * time.Millisecond)
	if again := ft.read.Load(); again != taken {
		t.Fatalf("the engine is still reading input during a blocked frame (%d -> %d bytes): nothing holds the sender back", taken, again)
	}
	// Bounded: the queue limit (64 KiB of 48-byte events) plus what is in flight between the
	// reader and the queue - far below what an unbounded queue takes in half a second.
	if taken > 1<<20 {
		t.Fatalf("the engine took %d bytes of input during one blocked frame", taken)
	}

	ft.endFlood()
	close(release)
	testWaitFor(t, "all input that was taken to be delivered", 10*time.Second, func() bool {
		return handled.Load() == ft.read.Load()-1
	})
	if order.Load() {
		t.Fatal("unexpected key delivered")
	}
}

// A render loop that is stuck for good (user code that never returns) must not take the
// emergency exit away: once the queue has been full and untouched for the stall patience, the
// reader goes on reading - dropping what does not fit - so that a double Ctrl+C further down
// the stream is still seen and the terminal is given back.
func TestEmergencyExitWorksBehindAFloodedQueue(t *testing.T) {
	entered := make(chan struct{})
	never := make(chan struct{})
	defer close(never)
	root := func(c *fiber.Ctx) vdom.Node {
		fiber.UseKey(c, func(ev *layout.SyntheticKeyEvent) {
			if ev.Rune == 'b' {
				close(entered)
				<-never // the UI goroutine is gone for good
			}
		})
		return vdom.Text("stuck", vdom.HostProps{})
	}
	// Far more input than the queue takes, then the user's double Ctrl+C.
	script := "b" + strings.Repeat("a", 512<<10) + "\x03\x03"
	ft := newFloodTerm(script, 0)
	opts := DefaultOptions()
	opts.Terminal = ft
	opts.DisableProbe = true
	opts.EnableDevTools = false
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	eng.events.limit = 64 << 10
	eng.inputStallPatience = 100 * time.Millisecond
	eng.emergencyGrace = 100 * time.Millisecond
	go func() { _ = eng.Run() }()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the key handler never ran")
	}
	testWaitFor(t, "the terminal to be closed and restored by the emergency exit", 5*time.Second, func() bool {
		return ft.closed.Load() && ft.restored.Load()
	})
}

// A long burst of input is handled in slices of one frame: the screen keeps being painted
// while it is worked off instead of freezing until the last event has been handled.
func TestInputBurstIsPaintedInSlices(t *testing.T) {
	var handled atomic.Int64
	root := func(c *fiber.Ctx) vdom.Node {
		n, setN := fiber.UseStateFunc(c, 0)
		fiber.UseKey(c, func(ev *layout.SyntheticKeyEvent) {
			if ev.Rune == 'k' {
				time.Sleep(200 * time.Microsecond) // every key costs something
				handled.Add(1)
				setN(func(v int) int { return v + 1 })
			}
		})
		return vdom.Text(fmt.Sprintf("n=%d.", n), vdom.HostProps{})
	}
	const keys = 1500
	ft := newFloodTerm(strings.Repeat("k", keys), 0)
	opts := DefaultOptions()
	opts.Terminal = ft
	opts.DisableProbe = true
	opts.EnableDevTools = false
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- eng.Run() }()
	testWaitFor(t, "the first key to be handled", 10*time.Second, func() bool { return handled.Load() > 0 })
	before := ft.writes.Load()
	testWaitFor(t, "all keys to be handled", 20*time.Second, func() bool { return handled.Load() == keys })
	during := ft.writes.Load() - before
	eng.Quit()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("engine did not shut down")
	}
	if during < 5 {
		t.Fatalf("a burst that took about %dms to handle painted %d frames while it was worked off: the screen froze until it was over",
			keys*200/1000, during)
	}
}

// gateTerm records the engine's use of term.OutputGate.
type gateTerm struct {
	*term.MemoryTerminal
	gated   atomic.Int32
	resumed atomic.Int32
}

func (g *gateTerm) GateOutputOnSuspend() { g.gated.Add(1) }

func (g *gateTerm) ResumeOutput() { g.resumed.Add(1) }

// A terminal that holds output back across a suspend is told when the engine is ready for the
// screen again: after it has processed the resume, not before, and not for ordinary resizes.
func TestEngineAcknowledgesResumeToGatedTerminal(t *testing.T) {
	gt := &gateTerm{MemoryTerminal: term.NewMemoryTerminal(80, 24)}
	opts := DefaultOptions()
	opts.Terminal = gt
	opts.DisableProbe = true
	opts.EnableDevTools = false
	eng, err := NewEngine(func(c *fiber.Ctx) vdom.Node { return vdom.Text("gate", vdom.HostProps{}) }, opts)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- eng.Run() }()
	testWaitFor(t, "the engine to ask for the gate", 5*time.Second, func() bool { return gt.gated.Load() == 1 })

	eng.events.push(term.ResizeEvent{Width: 90, Height: 24})
	time.Sleep(50 * time.Millisecond)
	if gt.resumed.Load() != 0 {
		t.Fatal("an ordinary resize was acknowledged as a resume")
	}
	eng.events.push(term.ResizeEvent{Width: 90, Height: 24, Resumed: true})
	testWaitFor(t, "the resume to be acknowledged", 5*time.Second, func() bool { return gt.resumed.Load() == 1 })

	eng.Quit()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("engine did not shut down")
	}
}

type closeCountingTerm struct {
	*term.MemoryTerminal
	restored, closed atomic.Int32
}

func (c *closeCountingTerm) Restore() error {
	c.restored.Add(1)
	return c.MemoryTerminal.Restore()
}

func (c *closeCountingTerm) Close() error {
	c.closed.Add(1)
	return c.MemoryTerminal.Close()
}

// A panic that leaves Run (a component outside any ErrorBoundary) is the caller's to recover:
// a server that runs one engine per session stays up when a session crashes. The engine the
// panic left behind must not stay half alive then - it used to keep its input reader, its
// flusher, its effect runner, its workers and its timers, with the effects of the tree still
// mounted, for every session that crashed.
func TestPanicOutOfRunTearsEngineDown(t *testing.T) {
	var cleaned atomic.Int32
	var setBoom atomic.Pointer[func(bool)]
	mounted := make(chan struct{})
	workerStopped := make(chan struct{})
	root := func(c *fiber.Ctx) vdom.Node {
		boom, set := fiber.UseState(c, false)
		setBoom.Store(&set)
		fiber.UseEffect(c, func() fiber.Cleanup {
			close(mounted)
			return func() { cleaned.Add(1) }
		}, fiber.OnMount)
		if boom {
			panic("component crashed")
		}
		return vdom.Text("x", vdom.HostProps{})
	}
	ct := &closeCountingTerm{MemoryTerminal: term.NewMemoryTerminal(20, 4)}
	opts := DefaultOptions()
	opts.Terminal = ct
	opts.DisableProbe = true
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	eng.SpawnWorker(nil, func(ctx context.Context) { //nolint:staticcheck // intentionally verifies nil context fallback
		<-ctx.Done()
		close(workerStopped)
	})

	panicked := make(chan any, 1)
	go func() {
		defer func() { panicked <- recover() }()
		_ = eng.Run()
	}()
	if !closedWithin(mounted, 2*time.Second) {
		t.Fatal("test setup: the tree never mounted")
	}
	(*setBoom.Load())(true)

	select {
	case v := <-panicked:
		if v == nil || !strings.Contains(fmt.Sprint(v), "component crashed") {
			t.Fatalf("Run ended with %v, want the component's panic", v)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the panic did not come out of Run")
	}

	if !closedWithin(eng.quitCh, time.Second) {
		t.Fatal("the engine was not told to quit: its input reader and effect runner keep running")
	}
	if eng.baseCtx.Err() == nil {
		t.Fatal("the engine's context is still live: workers and timers keep running")
	}
	if !closedWithin(workerStopped, 2*time.Second) {
		t.Fatal("a background worker was left running")
	}
	flusherDone := make(chan struct{})
	go func() {
		eng.flushWG.Wait()
		close(flusherDone)
	}()
	if !closedWithin(flusherDone, 2*time.Second) {
		t.Fatal("the terminal flusher was left running")
	}
	if cleaned.Load() != 1 {
		t.Fatalf("effect cleanups ran %d times, want 1", cleaned.Load())
	}
	// The terminal is given back - its modes restored - but left open: whoever recovers the
	// panic reports it to the other end (an exit status, an exit frame) and closes it.
	if ct.restored.Load() == 0 {
		t.Fatal("the terminal's modes were not restored")
	}
	if ct.closed.Load() != 0 {
		t.Fatal("the terminal was closed: the caller can no longer report the crash over it")
	}
	if !closedWithin(eng.runDone, time.Second) {
		t.Fatal("runDone was not closed")
	}
}

// A cleanup that panics over the tree the first panic left behind does not replace that panic
// with one no caller can recover.
func TestPanicOutOfRunSurvivesAPanickingCleanup(t *testing.T) {
	var setBoom atomic.Pointer[func(bool)]
	mounted := make(chan struct{})
	root := func(c *fiber.Ctx) vdom.Node {
		boom, set := fiber.UseState(c, false)
		setBoom.Store(&set)
		fiber.UseEffect(c, func() fiber.Cleanup {
			close(mounted)
			return func() { panic("cleanup crashed too") }
		}, fiber.OnMount)
		if boom {
			panic("component crashed")
		}
		return vdom.Text("x", vdom.HostProps{})
	}
	opts := DefaultOptions()
	opts.Terminal = term.NewMemoryTerminal(20, 4)
	opts.DisableProbe = true
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	panicked := make(chan any, 1)
	go func() {
		defer func() { panicked <- recover() }()
		_ = eng.Run()
	}()
	if !closedWithin(mounted, 2*time.Second) {
		t.Fatal("test setup: the tree never mounted")
	}
	(*setBoom.Load())(true)
	select {
	case v := <-panicked:
		if v == nil || !strings.Contains(fmt.Sprint(v), "component crashed") {
			t.Fatalf("Run ended with %v, want the component's panic", v)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the panic did not come out of Run")
	}
	if eng.baseCtx.Err() == nil {
		t.Fatal("the engine's context is still live")
	}
}

// probeResponderTerminal wraps MemoryTerminal and replies automatically when the startup
// DA1 probe sequence is written, simulating a live TTY inside Engine.Run().
type probeResponderTerminal struct {
	*term.MemoryTerminal
	onProbe func(m *term.MemoryTerminal)
	once    sync.Once
}

func (p *probeResponderTerminal) Write(b []byte) (int, error) {
	n, err := p.MemoryTerminal.Write(b)
	if p.onProbe != nil && strings.Contains(string(b), term.SeqQueryDA1) {
		p.once.Do(func() {
			p.onProbe(p.MemoryTerminal)
		})
	}
	return n, err
}

func TestActiveProbeEndToEndWithAutoThemeAndEarlyInput(t *testing.T) {
	mem := term.NewMemoryTerminal(80, 24)
	mem.SetCapabilities(term.Capabilities{
		ColorProfile: style.ProfileANSI256,
		MouseSGR:     true,
		OSC8:         true,
	})

	pt := &probeResponderTerminal{
		MemoryTerminal: mem,
		onProbe: func(m *term.MemoryTerminal) {
			// Interleave a real user keypress ('x') right before DA1 to ensure zero dropped input!
			m.PushInput([]byte(
				"\x1b[?2026;2$y" +
					"\x1b[?2031;2$y" +
					"\x1b]11;rgb:f6f6/f8f8/fafa\x1b\\" +
					"\x1b[?1u" +
					"\x1b[6;20;10t" +
					"\x1bP>|ghostty 1.1.0\x1b\\" +
					"\x1b_Gi=31;OK\x1b\\" +
					"x" +
					"\x1b[?62;1;2;4;22c",
			))
		},
	}

	var firstRenderTheme atomic.Value
	var sawEarlyX atomic.Bool
	var latestTheme atomic.Value
	readyCh := make(chan struct{}, 1)

	root := func(c *fiber.Ctx) vdom.Node {
		th := fiber.UseTheme(c)
		if firstRenderTheme.Load() == nil {
			firstRenderTheme.Store(th.Name)
		}
		latestTheme.Store(th.Name)

		fiber.UseKey(c, func(ev *layout.SyntheticKeyEvent) {
			if ev.Key == term.KeyRune && ev.Rune == 'x' {
				sawEarlyX.Store(true)
				select {
				case readyCh <- struct{}{}:
				default:
				}
			}
		})
		return vdom.Text("Theme="+th.Name, vdom.HostProps{})
	}

	opts := DefaultOptions()
	opts.Terminal = pt
	opts.AutoTheme = true
	opts.ProbeTimeout = 500 * time.Millisecond
	opts.Headless = false

	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}

	start := time.Now()
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- eng.Run()
	}()

	select {
	case <-readyCh:
	case <-time.After(time.Second):
		eng.Quit()
		t.Fatalf("timed out waiting for early keypress 'x' after active probe")
	}

	if elapsed := time.Since(start); elapsed >= 400*time.Millisecond {
		eng.Quit()
		t.Fatalf("expected DA1 fence to terminate probe well before 500ms timeout, took %v", elapsed)
	}
	if !sawEarlyX.Load() {
		eng.Quit()
		t.Fatalf("expected early keypress 'x' typed during probe window to be delivered")
	}
	if got := firstRenderTheme.Load(); got != style.GitHubLight.Name {
		eng.Quit()
		t.Fatalf("expected initial paint to use GitHub Light from OSC 11, got %v", got)
	}

	caps := eng.Capabilities()
	if !caps.Probed || caps.TerminalName != "ghostty 1.1.0" || !caps.KittyKeyboard || !caps.KittyGraphics || !caps.Sixel || !caps.ColorSchemeNotify {
		eng.Quit()
		t.Fatalf("unexpected probed capabilities: %+v", caps)
	}
	if caps.ColorProfile != style.ProfileTrueColor || caps.CellWidthPx != 10 || caps.CellHeightPx != 20 || caps.BackgroundIsDark {
		eng.Quit()
		t.Fatalf("unexpected probed profile/geometry/bg: %+v", caps)
	}

	// Send live Mode 2031 dark scheme notification -> AutoTheme switches to Tokyo Night!
	mem.PushInput([]byte("\x1b[?997;1n"))
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if latestTheme.Load() == style.TokyoNight.Name {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if latestTheme.Load() != style.TokyoNight.Name {
		eng.Quit()
		t.Fatalf("expected Mode 2031 dark notification to switch theme to Tokyo Night, got %v", latestTheme.Load())
	}

	// Manual SetTheme locks out subsequent automatic Mode 2031 overrides.
	eng.SetTheme(&style.Nord)
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if latestTheme.Load() == style.Nord.Name {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mem.PushInput([]byte("\x1b[?997;2n"))
	time.Sleep(30 * time.Millisecond)
	if latestTheme.Load() != style.Nord.Name {
		eng.Quit()
		t.Fatalf("expected manual SetTheme(Nord) to resist Mode 2031 override, got %v", latestTheme.Load())
	}

	eng.Quit()
	if err := <-doneCh; err != nil {
		t.Fatalf("Engine.Run returned error: %v", err)
	}
}

func TestActiveProbeTimeoutAndLateResponse(t *testing.T) {
	mem := term.NewMemoryTerminal(80, 24)
	mem.SetCapabilities(term.Capabilities{
		ColorProfile: style.ProfileTrueColor,
		SyncOutput:   true,
		MouseSGR:     true,
		OSC8:         true,
	})

	var keyCount atomic.Int32
	var latestTheme atomic.Value
	paintedCh := make(chan struct{}, 1)

	root := func(c *fiber.Ctx) vdom.Node {
		th := fiber.UseTheme(c)
		latestTheme.Store(th.Name)
		select {
		case paintedCh <- struct{}{}:
		default:
		}
		fiber.UseKey(c, func(_ *layout.SyntheticKeyEvent) {
			keyCount.Add(1)
		})
		return vdom.Text("Theme="+th.Name, vdom.HostProps{})
	}

	opts := DefaultOptions()
	opts.Terminal = mem
	opts.AutoTheme = true
	opts.ProbeTimeout = 25 * time.Millisecond
	opts.Headless = false

	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}

	doneCh := make(chan error, 1)
	go func() {
		doneCh <- eng.Run()
	}()

	select {
	case <-paintedCh:
	case <-time.After(time.Second):
		eng.Quit()
		t.Fatalf("engine hung instead of timing out silent probe")
	}

	// Simulate a late SSH OSC 11 light response + XTVERSION arriving after timeout:
	// must NOT leak Alt+]/Alt+P keystrokes and must still apply AutoTheme!
	mem.PushInput([]byte("\x1b]11;rgb:ffff/ffff/ffff\x07\x1bP>|wezterm 2024\x1b\\"))
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if latestTheme.Load() == style.GitHubLight.Name && eng.Capabilities().TerminalName == "wezterm 2024" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	if latestTheme.Load() != style.GitHubLight.Name {
		eng.Quit()
		t.Fatalf("expected late OSC 11 light response to switch theme to GitHub Light, got %v", latestTheme.Load())
	}
	if keyCount.Load() != 0 {
		eng.Quit()
		t.Fatalf("late OSC/DCS probe responses leaked %d keystroke(s) into app", keyCount.Load())
	}

	eng.Quit()
	if err := <-doneCh; err != nil {
		t.Fatalf("Engine.Run returned error: %v", err)
	}
}

func TestEngineSpatialNavigationAltArrows(t *testing.T) {
	mem := term.NewMemoryTerminal(60, 12)
	opts := DefaultOptions()
	opts.Terminal = mem
	opts.Headless = true
	opts.SpatialNavigation = true

	root := func(c *fiber.Ctx) vdom.Node {
		fA := fiber.UseFocus(c, fiber.FocusOpts{ID: "a", AutoFocus: true})
		fB := fiber.UseFocus(c, fiber.FocusOpts{ID: "b"})
		return vdom.Box(vdom.HostProps{
			Style: style.Style{
				Display:             style.DisplayGrid,
				GridTemplateColumns: style.Repeat(2, style.Fr(1)),
				GridTemplateRows:    style.Tracks(style.TrackCells(4)),
				Width:               style.Pct(100),
				Height:              style.Pct(100),
			},
		},
			vdom.Box(vdom.HostProps{Focusable: true, FocusID: fA.ID}),
			vdom.Box(vdom.HostProps{Focusable: true, FocusID: fB.ID}),
		)
	}

	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	eng.FlushSync()
	if eng.Focus().Active() != "a" {
		t.Fatalf("expected initial focus 'a', got %q", eng.Focus().Active())
	}

	eng.InjectEvent(term.KeyEvent{Key: term.KeyRight, Mod: term.ModAlt})
	eng.FlushSync()
	if eng.Focus().Active() != "b" {
		t.Fatalf("expected Alt+Right to move focus spatially to 'b', got %q", eng.Focus().Active())
	}

	eng.InjectEvent(term.KeyEvent{Key: term.KeyLeft, Mod: term.ModAlt})
	eng.FlushSync()
	if eng.Focus().Active() != "a" {
		t.Fatalf("expected Alt+Left to move focus spatially back to 'a', got %q", eng.Focus().Active())
	}
}

type slowWriteTerm struct {
	*term.MemoryTerminal
	delay  time.Duration
	writes atomic.Int32
}

func (s *slowWriteTerm) Write(p []byte) (int, error) {
	time.Sleep(s.delay)
	s.writes.Add(1)
	return s.MemoryTerminal.Write(p)
}

func TestEnginePipelinedAsyncFlusherNonBlockingAndDrainsCleanly(t *testing.T) {
	mem := term.NewMemoryTerminal(80, 24)
	slow := &slowWriteTerm{MemoryTerminal: mem, delay: 30 * time.Millisecond}

	opts := DefaultOptions()
	opts.Terminal = slow
	opts.Headless = false
	opts.DisableProbe = true
	opts.EnableDevTools = false

	paintedCh := make(chan struct{}, 1)
	root := func(c *fiber.Ctx) vdom.Node {
		select {
		case paintedCh <- struct{}{}:
		default:
		}
		return vdom.Text("pipelined-ok", vdom.HostProps{})
	}

	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- eng.Run()
	}()

	select {
	case <-paintedCh:
	case <-time.After(time.Second):
		eng.Quit()
		t.Fatalf("engine did not paint initial frame")
	}

	// Wait briefly for initial frame sample to record, then verify UI frame time did NOT block for 30ms Write!
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if eng.MetricsSnapshot().FrameCount > 0 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	snap := eng.MetricsSnapshot()
	if snap.FrameCount == 0 {
		eng.Quit()
		t.Fatalf("expected >=1 recorded frame")
	}
	if snap.LastFrame.Total >= 20*time.Millisecond {
		eng.Quit()
		t.Fatalf("expected pipelined async flusher to avoid blocking UI frame for 30ms Write, got %v", snap.LastFrame.Total)
	}

	// Shutdown MUST drain the in-flight write cleanly before returning!
	eng.Quit()
	if err := <-doneCh; err != nil {
		t.Fatalf("Engine.Run returned error: %v", err)
	}
	if slow.writes.Load() < 1 {
		t.Fatalf("expected pipelined flusher to drain at least 1 write before shutdown")
	}
}

func TestEngineUrgentClicksNeverBlockOnSlowTerminalWrite(t *testing.T) {
	mem := term.NewMemoryTerminal(80, 24)
	slow := &slowWriteTerm{MemoryTerminal: mem, delay: 40 * time.Millisecond}

	opts := DefaultOptions()
	opts.Terminal = slow
	opts.Headless = false
	opts.DisableProbe = true
	opts.EnableDevTools = false

	var clicks atomic.Int32
	paintedCh := make(chan struct{}, 1)
	root := func(c *fiber.Ctx) vdom.Node {
		count, setCount := fiber.UseStateFunc(c, 0)
		select {
		case paintedCh <- struct{}{}:
		default:
		}
		return vdom.Box(
			vdom.HostProps{
				Style: style.Style{Width: style.Cells(80), Height: style.Cells(24)},
				Handlers: layout.EventHandlers{
					OnMouseDown: func(_ *layout.SyntheticMouseEvent) {
						clicks.Add(1)
						setCount(func(n int) int { return n + 1 })
					},
				},
			},
			vdom.Text(fmt.Sprintf("clicks=%d", count), vdom.HostProps{}),
		)
	}

	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- eng.Run()
	}()

	select {
	case <-paintedCh:
	case <-time.After(time.Second):
		eng.Quit()
		t.Fatalf("engine did not paint initial frame")
	}

	// Send a rapid burst of 6 SGR mouse press + release clicks while 40ms writes are in flight.
	for i := 0; i < 6; i++ {
		slow.PushInput([]byte("\x1b[<0;10;5M\x1b[<0;10;5m"))
		time.Sleep(5 * time.Millisecond)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if clicks.Load() == 6 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := clicks.Load(); got != 6 {
		eng.Quit()
		t.Fatalf("expected all 6 rapid clicks processed under slow write, got %d", got)
	}

	// Verify Quit() returns promptly (must not deadlock on flushCh) and UI frames stayed < 20ms.
	quitStart := time.Now()
	eng.Quit()
	select {
	case err := <-doneCh:
		if err != nil {
			t.Fatalf("Engine.Run returned error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatalf("Engine.Run hung on Quit after rapid clicks during slow PTY writes")
	}
	if time.Since(quitStart) > time.Second {
		t.Fatalf("Quit took too long: %v", time.Since(quitStart))
	}

	snap := eng.MetricsSnapshot()
	if snap.LastFrame.Total >= 20*time.Millisecond {
		t.Fatalf("expected UI frame duration < 20ms despite 40ms PTY writes, got %v", snap.LastFrame.Total)
	}
}

// Workers are started from anywhere at any time (UseAsync from an effect, user code from a
// timer), including the very moment the engine shuts down and waits for the workers it has.
// Starting one then must be safe. Run with -race.
func TestSpawnWorkerDuringShutdownIsSafe(t *testing.T) {
	root := func(c *fiber.Ctx) vdom.Node { return vdom.Text("w", vdom.HostProps{}) }
	rounds := 1500
	if testing.Short() {
		rounds = 100
	}
	for round := 0; round < rounds; round++ {
		eng, _, done := startTestEngine(t, root, nil)
		stop := make(chan struct{})
		panicked := make(chan any, 1)
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					panicked <- r
				}
			}()
			for {
				select {
				case <-stop:
					return
				default:
				}
				eng.SpawnWorker(context.Background(), func(ctx context.Context) {})
			}
		}()
		eng.Quit()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("engine did not shut down")
		}
		close(stop)
		wg.Wait()
		select {
		case r := <-panicked:
			t.Fatalf("round %d: starting a worker while the engine shut down panicked: %v", round, r)
		default:
		}
	}
}
