package runtime

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/internal/vdom"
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

// An effect cleanup that runs because the application quits can still talk to the terminal (put
// the window title back, set the clipboard): by then the terminal's modes are restored, but the
// transport is not closed until the cleanups have had their turn.
func TestEffectCleanupReachesTheTerminalOnQuit(t *testing.T) {
	var at *testTerm
	type seen struct{ restored, closed bool }
	cleanup := make(chan seen, 1)
	mounted := make(chan struct{})
	var once sync.Once
	root := func(c *fiber.Ctx) vdom.Node {
		fiber.UseEffect(c, func() fiber.Cleanup {
			once.Do(func() { close(mounted) })
			return func() {
				_ = at.SetTitle("back to the shell")
				cleanup <- seen{restored: at.restored.Load(), closed: at.closed.Load()}
			}
		}, fiber.OnMount)
		return vdom.Text("app", vdom.HostProps{})
	}
	eng, term, done := startTestEngine(t, root, nil)
	at = term
	select {
	case <-mounted:
	case <-time.After(2 * time.Second):
		eng.Quit()
		t.Fatal("the effect never ran")
	}
	eng.Quit()
	if err := <-done; err != nil {
		t.Fatalf("Run returned %v", err)
	}
	select {
	case got := <-cleanup:
		if !got.restored || got.closed {
			t.Fatalf("the cleanup ran with the terminal restored=%v closed=%v, want restored and still open", got.restored, got.closed)
		}
	default:
		t.Fatal("the effect cleanup did not run before Run returned")
	}
	if got := at.Title(); got != "back to the shell" {
		t.Fatalf("the title set by the cleanup did not reach the terminal: %q", got)
	}
	if !at.closed.Load() {
		t.Fatal("the terminal was not closed after the cleanups")
	}
}

// Keys typed (or pasted without bracketed paste) faster than the UI consumes them must all be
// delivered, in order. Only pointer motion may be coalesced under pressure.
func TestInputBurstLosesNoKeys(t *testing.T) {
	const burst = 3000
	gate := make(chan struct{})
	var mu sync.Mutex
	var got []rune
	var first sync.Once
	blocked := make(chan struct{})

	root := func(c *fiber.Ctx) vdom.Node {
		fiber.UseKey(c, func(ev *layout.SyntheticKeyEvent) {
			first.Do(func() {
				close(blocked)
				<-gate // the UI is busy while the rest of the burst arrives
			})
			mu.Lock()
			got = append(got, ev.Rune)
			mu.Unlock()
		})
		return vdom.Text("typing", vdom.HostProps{})
	}
	eng, at, done := startTestEngine(t, root, nil)
	defer func() {
		eng.Quit()
		<-done
	}()
	testWaitFor(t, "initial frame", 2*time.Second, func() bool { return eng.MetricsSnapshot().FrameCount > 0 })

	want := make([]rune, 0, burst+1)
	want = append(want, 'x')
	at.PushInput([]byte("x"))
	<-blocked

	var sb strings.Builder
	for i := 0; i < burst; i++ {
		r := rune('a' + i%26)
		sb.WriteRune(r)
		want = append(want, r)
	}
	at.PushInput([]byte(sb.String()))
	// Give the reader goroutine time to parse the whole burst while the UI is still busy.
	time.Sleep(100 * time.Millisecond)
	close(gate)

	testWaitFor(t, "all keys", 3*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(got) >= len(want)
	})
	time.Sleep(20 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(got) != len(want) {
		t.Fatalf("delivered %d of %d keys", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("key %d out of order: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestInputBurstDropsKeysWhenUIBusy(t *testing.T) {
	// Same scenario, asserting directly on the count so the failure is easy to read.
	const burst = 3000
	gate := make(chan struct{})
	var count atomic.Int32
	var first sync.Once
	blocked := make(chan struct{})

	root := func(c *fiber.Ctx) vdom.Node {
		fiber.UseKey(c, func(ev *layout.SyntheticKeyEvent) {
			first.Do(func() {
				close(blocked)
				<-gate
			})
			count.Add(1)
		})
		return vdom.Text("typing", vdom.HostProps{})
	}
	eng, at, done := startTestEngine(t, root, nil)
	defer func() {
		eng.Quit()
		<-done
	}()
	testWaitFor(t, "initial frame", 2*time.Second, func() bool { return eng.MetricsSnapshot().FrameCount > 0 })

	at.PushInput([]byte("x"))
	<-blocked
	at.PushInput([]byte(strings.Repeat("k", burst)))
	time.Sleep(100 * time.Millisecond)
	close(gate)

	deadline := time.Now().Add(2 * time.Second)
	for count.Load() < burst+1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := count.Load(); got != burst+1 {
		t.Fatalf("%d of %d key presses reached the application; the rest were silently dropped", got, burst+1)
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

// Focus changes must reach a UseFocus component even below a Memo boundary, which the root
// refresh that follows a focus change cannot pass.
func TestFocusChangeReachesMemoizedComponents(t *testing.T) {
	mem := term.NewMemoryTerminal(40, 6)
	opts := DefaultOptions()
	opts.Terminal = mem
	opts.Headless = true
	opts.EnableDevTools = false

	field := func(c *fiber.Ctx, id string) vdom.Node {
		h := fiber.UseFocus(c, fiber.FocusOpts{ID: id})
		mark := " "
		if h.Focused {
			mark = "*"
		}
		return vdom.Text(mark+id, vdom.HostProps{FocusID: h.ID, Focusable: true})
	}
	root := func(c *fiber.Ctx) vdom.Node {
		return vdom.Box(vdom.HostProps{},
			fiber.Memo(field, "one", nil),
			fiber.Memo(field, "two", nil),
		)
	}
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatal(err)
	}
	eng.FlushSync()
	if s := eng.ScreenBuffer().PlainText(); !strings.Contains(s, "*one") || !strings.Contains(s, " two") {
		t.Fatalf("initial focus not shown:\n%s", s)
	}
	eng.InjectEvent(term.KeyEvent{Key: term.KeyTab})
	eng.FlushSync()
	if s := eng.ScreenBuffer().PlainText(); !strings.Contains(s, " one") || !strings.Contains(s, "*two") {
		t.Fatalf("Tab moved focus but the memoized fields still show the old focus:\n%s", s)
	}
}

// Each discrete input event must see the state left by the previous one. When two key presses
// arrive in the same read (fast typing, a paste without bracketed paste, key repeat during a
// slow frame), the second handler may not run with the closure - and the state - of the render
// from before the first.
func TestBatchedKeysEachSeeFreshState(t *testing.T) {
	var presses, rendered atomic.Int32
	root := func(c *fiber.Ctx) vdom.Node {
		count, setCount := fiber.UseState(c, 0)
		rendered.Store(int32(count))
		fiber.UseKey(c, func(ev *layout.SyntheticKeyEvent) {
			if ev.Rune == '+' {
				presses.Add(1)
				setCount(count + 1) // the everyday closure-over-state update
			}
		})
		return vdom.Text(fmt.Sprintf("count=%d", count), vdom.HostProps{})
	}
	eng, at, done := startTestEngine(t, root, nil)
	defer func() {
		eng.Quit()
		<-done
	}()
	testWaitFor(t, "initial frame", 2*time.Second, func() bool { return eng.MetricsSnapshot().FrameCount > 0 })

	at.PushInput([]byte("+++++")) // five presses in a single read
	testWaitFor(t, "all presses handled", 2*time.Second, func() bool { return presses.Load() == 5 })
	deadline := time.Now().Add(500 * time.Millisecond)
	for rendered.Load() != 5 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := rendered.Load(); got != 5 {
		t.Fatalf("5 key presses in one batch were handled with stale state: count ended at %d, want 5", got)
	}
}

// inlineScreen is a minimal model of a terminal's normal screen for the inline-mode test: text,
// CR/LF with scrolling, relative and absolute cursor movement and the erase functions.
type inlineScreen struct {
	w, h     int
	rows     [][]rune
	x, y     int
	usedHome bool
	usedAlt  bool
	mouseOn  bool
}

func newInlineScreen(w, h int) *inlineScreen {
	s := &inlineScreen{w: w, h: h}
	for i := 0; i < h; i++ {
		s.rows = append(s.rows, []rune(strings.Repeat(" ", w)))
	}
	return s
}

func (s *inlineScreen) lf() {
	if s.y < s.h-1 {
		s.y++
		return
	}
	copy(s.rows, s.rows[1:])
	s.rows[s.h-1] = []rune(strings.Repeat(" ", s.w))
}

func (s *inlineScreen) lines() []string {
	out := make([]string, 0, s.h)
	for _, r := range s.rows {
		out = append(out, strings.TrimRight(string(r), " "))
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

func (s *inlineScreen) write(p []byte) {
	for i := 0; i < len(p); {
		c := p[i]
		switch {
		case c == 0x1b && i+1 < len(p) && p[i+1] == '[':
			j := i + 2
			for j < len(p) && (p[j] < 0x40 || p[j] > 0x7e) {
				j++
			}
			if j >= len(p) {
				return
			}
			params := string(p[i+2 : j])
			n := 1
			if v, err := strconv.Atoi(strings.SplitN(params, ";", 2)[0]); err == nil {
				n = v
			}
			switch p[j] {
			case 'A':
				s.y = max(0, s.y-n)
			case 'B':
				s.y = min(s.h-1, s.y+n)
			case 'C':
				s.x = min(s.w-1, s.x+max(1, n))
			case 'G':
				s.x = min(s.w-1, max(0, n-1))
			case 'H', 'f':
				s.usedHome = true
				s.x, s.y = 0, 0
			case 'J':
				for x := s.x; x < s.w; x++ {
					s.rows[s.y][x] = ' '
				}
				for y := s.y + 1; y < s.h; y++ {
					s.rows[y] = []rune(strings.Repeat(" ", s.w))
				}
			case 'K':
				for x := 0; x < s.w; x++ {
					s.rows[s.y][x] = ' '
				}
			case 'h':
				if params == "?1049" {
					s.usedAlt = true
				}
				if strings.HasPrefix(params, "?100") && params != "?1004" {
					s.mouseOn = true
				}
			}
			i = j + 1
		case c == 0x1b && i+1 < len(p) && (p[i+1] == ']' || p[i+1] == 'P' || p[i+1] == '_'):
			j := i + 2
			for j < len(p) && p[j] != 0x07 && !(p[j] == 0x1b && j+1 < len(p) && p[j+1] == '\\') {
				j++
			}
			if j < len(p) && p[j] == 0x1b {
				j++
			}
			i = j + 1
		case c == 0x1b:
			i += 2
		case c == '\r':
			s.x = 0
			i++
		case c == '\n':
			s.lf()
			i++
		case c < 0x20:
			i++
		default:
			r, sz := utf8.DecodeRune(p[i:])
			if s.x < s.w {
				s.rows[s.y][s.x] = r
				s.x++
			}
			i += sz
		}
	}
}

// WithInlineMode renders the application as a block below what is already in the terminal -
// the prompt and earlier output stay where they are - and the block is only as tall as the
// content, not the whole screen.
func TestInlineModeRendersBelowExistingOutput(t *testing.T) {
	mem := term.NewMemoryTerminal(30, 10)
	opts := DefaultOptions()
	opts.Terminal = mem
	opts.Headless = true
	opts.Inline = true
	opts.EnableDevTools = false

	var setDone func(bool)
	root := func(c *fiber.Ctx) vdom.Node {
		done, sd := fiber.UseState(c, false)
		setDone = sd
		if done {
			return vdom.Box(vdom.HostProps{}, vdom.Text("installed 3 packages", vdom.HostProps{}))
		}
		return vdom.Box(vdom.HostProps{},
			vdom.Text("Installing...", vdom.HostProps{}),
			vdom.Text("[====      ] 40%", vdom.HostProps{}),
		)
	}
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatal(err)
	}

	screen := newInlineScreen(30, 10)
	screen.write([]byte("$ ls\r\nREADME.md  go.mod\r\n$ ./install\r\n"))
	flush := func() {
		eng.FlushSync()
		screen.write([]byte(mem.Output()))
		mem.ResetOutput()
	}

	flush()
	want := []string{"$ ls", "README.md  go.mod", "$ ./install", "Installing...", "[====      ] 40%"}
	if got := screen.lines(); !slices.Equal(got, want) {
		t.Fatalf("inline frame did not render below the existing output:\n got: %q\nwant: %q", got, want)
	}
	if screen.usedHome {
		t.Fatalf("inline mode addressed the screen absolutely (it does not own the screen)")
	}

	setDone(true)
	flush()
	want = []string{"$ ls", "README.md  go.mod", "$ ./install", "installed 3 packages"}
	if got := screen.lines(); !slices.Equal(got, want) {
		t.Fatalf("inline block did not shrink with its content:\n got: %q\nwant: %q", got, want)
	}
}
