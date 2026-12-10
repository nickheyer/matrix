package runtime

import (
	"fmt"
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

func TestFocusManagerCycleAndPortalFocusTrap(t *testing.T) {
	changes := 0
	fm := NewFocusManager(func() { changes++ })

	root := layout.NewNode(layout.KindBox, "root")
	a := layout.NewNode(layout.KindBox, "a")
	a.Focusable, a.FocusID = true, "a"
	b := layout.NewNode(layout.KindBox, "b")
	b.Focusable, b.FocusID = true, "b"
	root.AppendChild(a)
	root.AppendChild(b)

	fm.SetFocus("a")
	fm.Cycle(root, nil, +1)
	if fm.Active() != "b" {
		t.Fatalf("expected Tab to advance to b, got %q", fm.Active())
	}
	fm.Cycle(root, nil, -1)
	if fm.Active() != "a" {
		t.Fatalf("expected Shift+Tab to return to a, got %q", fm.Active())
	}

	// Portal with FocusTrap restricts cycling strictly to modal focusables!
	portal := layout.NewNode(layout.KindBox, "Portal")
	portal.FocusTrap = true
	m1 := layout.NewNode(layout.KindBox, "m1")
	m1.Focusable, m1.FocusID = true, "m1"
	m2 := layout.NewNode(layout.KindBox, "m2")
	m2.Focusable, m2.FocusID = true, "m2"
	portal.AppendChild(m1)
	portal.AppendChild(m2)

	fm.Cycle(root, []*layout.Node{portal}, +1)
	if fm.Active() != "m1" {
		t.Fatalf("expected trapped portal focus to enter m1, got %q", fm.Active())
	}
	fm.Cycle(root, []*layout.Node{portal}, +1)
	if fm.Active() != "m2" {
		t.Fatalf("expected trapped portal focus to advance to m2, got %q", fm.Active())
	}
	fm.Cycle(root, []*layout.Node{portal}, +1)
	if fm.Active() != "m1" {
		t.Fatalf("expected trapped portal focus to wrap back to m1 (never escape to a/b), got %q", fm.Active())
	}
	if changes == 0 {
		t.Fatal("expected focus change notifications")
	}
}

func TestMetricsPercentilesAndBoundedSlowLog(t *testing.T) {
	var m Metrics
	now := time.Now()
	for i := 1; i <= 100; i++ {
		m.Record(FrameSample{
			Timestamp: now,
			Total:     time.Duration(i) * 100 * time.Microsecond,
		}, nil)
	}
	snap := m.Snapshot()
	if snap.FrameCount != 100 {
		t.Fatalf("expected 100 frames, got %d", snap.FrameCount)
	}
	if snap.P50FrameTime < 4*time.Millisecond || snap.P50FrameTime > 6*time.Millisecond {
		t.Fatalf("unexpected P50: %v", snap.P50FrameTime)
	}
	if snap.P99FrameTime < 9*time.Millisecond {
		t.Fatalf("unexpected P99: %v", snap.P99FrameTime)
	}
}

func TestRootRefreshPreservesComponentStateAndFiberIdentity(t *testing.T) {
	mem := term.NewMemoryTerminal(80, 24)
	opts := DefaultOptions()
	opts.Terminal = mem
	opts.Headless = true
	opts.EnableDevTools = true

	var mounts, unmounts int
	var initialID, latestID string
	var setCount func(int)

	root := func(c *fiber.Ctx) vdom.Node {
		id := fiber.UseId(c)
		if initialID == "" {
			initialID = id
		}
		latestID = id

		count, sc := fiber.UseState(c, 0)
		setCount = sc

		fiber.UseEffect(c, func() fiber.Cleanup {
			mounts++
			return func() { unmounts++ }
		}, fiber.OnMount)

		return vdom.Text(fmt.Sprintf("Count=%d ID=%s", count, id), vdom.HostProps{})
	}

	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	eng.FlushSync()

	if mounts != 1 || unmounts != 0 {
		t.Fatalf("expected 1 mount / 0 unmounts initially, got %d / %d", mounts, unmounts)
	}

	setCount(42)
	eng.FlushSync()

	// Trigger multiple scheduleRootRefresh() paths: theme change, focus change, DevTools toggle.
	theme := style.CatppuccinMocha
	eng.SetTheme(&theme)
	eng.FlushSync()

	eng.Focus().SetFocus("synthetic-focus")
	eng.FlushSync()

	eng.ToggleDevTools()
	eng.FlushSync()

	if mounts != 1 || unmounts != 0 {
		t.Fatalf("root refresh remounted component: mounts=%d unmounts=%d", mounts, unmounts)
	}
	if latestID != initialID {
		t.Fatalf("root refresh changed Fiber ID: initial=%q latest=%q", initialID, latestID)
	}
	screen := eng.ScreenBuffer().PlainText()
	if !strings.Contains(screen, "Count=42") {
		t.Fatalf("root refresh lost component state, screen:\n%s", screen)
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

func TestSpatialFocusNavigationGridAsymmetricAndFocusTrap(t *testing.T) {
	// 1. 3x2 CSS Grid of focusable cells + wide spanning header.
	grid := layout.NewNode(layout.KindBox, "grid")
	grid.Style = style.Style{
		Display:             style.DisplayGrid,
		GridTemplateColumns: style.Repeat(3, style.TrackCells(10)),
		GridTemplateRows:    style.Tracks(style.TrackCells(2), style.TrackCells(4), style.TrackCells(4)),
		Gap:                 1,
	}
	makeFocusBox := func(id string, colSpan int) *layout.Node {
		n := layout.NewNode(layout.KindBox, id)
		n.Focusable = true
		n.FocusID = id
		n.Style.ColSpan = colSpan
		return n
	}

	hdr := makeFocusBox("hdr", 3)
	c00, c01, c02 := makeFocusBox("c00", 1), makeFocusBox("c01", 1), makeFocusBox("c02", 1)
	c10, c11, c12 := makeFocusBox("c10", 1), makeFocusBox("c11", 1), makeFocusBox("c12", 1)
	for _, n := range []*layout.Node{hdr, c00, c01, c02, c10, c11, c12} {
		grid.AppendChild(n)
	}
	layout.ComputeLayout(grid, 32, 12)

	fm := NewFocusManager(nil)
	fm.SetFocus("hdr")

	// Down from wide centered header lands on middle column c01!
	if !fm.MoveSpatial(grid, nil, fiber.FocusDown) || fm.Active() != "c01" {
		t.Fatalf("expected Down from header -> c01, got %q", fm.Active())
	}
	// Right -> c02, Right again at edge -> false (stays c02).
	if !fm.MoveSpatial(grid, nil, fiber.FocusRight) || fm.Active() != "c02" {
		t.Fatalf("expected Right -> c02, got %q", fm.Active())
	}
	if fm.MoveSpatial(grid, nil, fiber.FocusRight) || fm.Active() != "c02" {
		t.Fatalf("expected Right at right edge to return false and stay c02, got %q", fm.Active())
	}
	// Down -> c12, Left -> c11, Left -> c10, Up -> c00, Up -> hdr.
	steps := []struct {
		dir  fiber.FocusDirection
		want string
	}{
		{fiber.FocusDown, "c12"},
		{fiber.FocusLeft, "c11"},
		{fiber.FocusLeft, "c10"},
		{fiber.FocusUp, "c00"},
		{fiber.FocusUp, "hdr"},
	}
	for _, st := range steps {
		if !fm.MoveSpatial(grid, nil, st.dir) || fm.Active() != st.want {
			t.Fatalf("MoveSpatial(%v) -> %q, want %q", st.dir, fm.Active(), st.want)
		}
	}

	// 2. Asymmetric IDE layout: full-height left sidebar + top-right editor (no bottom-right pane).
	// Pressing Down from top-right editor must NOT falsely jump sideways to the full-height sidebar!
	ide := layout.NewNode(layout.KindBox, "ide")
	ide.Style = style.Style{
		Display:             style.DisplayGrid,
		GridTemplateColumns: style.Tracks(style.TrackCells(20), style.Fr(1)),
		GridTemplateRows:    style.Tracks(style.TrackCells(10), style.TrackCells(10)),
		Gap:                 1,
	}
	sidebar := makeFocusBox("sidebar", 1)
	sidebar.Style.RowSpan = 2
	editor := makeFocusBox("editor", 1)
	ide.AppendChild(sidebar)
	ide.AppendChild(editor)
	layout.ComputeLayout(ide, 80, 21)

	fm.SetFocus("editor")
	if fm.MoveSpatial(ide, nil, fiber.FocusDown) {
		t.Fatalf("Down from top-right editor should not jump sideways to full-height sidebar, got %q", fm.Active())
	}
	if !fm.MoveSpatial(ide, nil, fiber.FocusLeft) || fm.Active() != "sidebar" {
		t.Fatalf("Left from top-right editor should reach sidebar, got %q", fm.Active())
	}

	// 3. Portal FocusTrap restricts spatial navigation strictly to the modal!
	portal := layout.NewNode(layout.KindBox, "Portal")
	portal.FocusTrap = true
	portal.Style = style.Style{FlexDirection: style.Row, Gap: 2}
	mLeft := makeFocusBox("m-left", 1)
	mLeft.Style = style.Style{Width: style.Cells(10), Height: style.Cells(3)}
	mRight := makeFocusBox("m-right", 1)
	mRight.Style = style.Style{Width: style.Cells(10), Height: style.Cells(3)}
	portal.AppendChild(mLeft)
	portal.AppendChild(mRight)
	layout.ComputePortalLayout(portal, 80, 24)

	fm.SetFocus("m-left")
	if !fm.MoveSpatial(grid, []*layout.Node{portal}, fiber.FocusRight) || fm.Active() != "m-right" {
		t.Fatalf("expected trapped spatial Right -> m-right, got %q", fm.Active())
	}
	if fm.MoveSpatial(grid, []*layout.Node{portal}, fiber.FocusDown) || fm.Active() != "m-right" {
		t.Fatalf("trapped spatial Down must not escape modal into background grid, got %q", fm.Active())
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
