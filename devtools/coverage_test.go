package devtools_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

func dtMemoLeaf(c *matrix.Ctx, n int) matrix.Node {
	return matrix.Text(fmt.Sprintf("memo-leaf=%d", n))
}

func TestDevToolsAllTabsInteractionsAndSlowRenders(t *testing.T) {
	var setBump func(int)

	app := func(c *matrix.Ctx) matrix.Node {
		bump, sb := matrix.UseState(c, 0)
		triggerSlow, ss := matrix.UseState(c, false)
		setBump = sb

		_ = matrix.UseRef(c, "ref-v")
		_ = matrix.UseMemo(c, func() int { return bump * 2 }, bump)
		matrix.UseEffect(c, func() matrix.Cleanup { return nil }, matrix.OnMount)
		matrix.UseLayoutEffect(c, func() matrix.Cleanup { return nil }, matrix.OnMount)

		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyRune && ev.Rune == 's' {
				ss(!triggerSlow)
			}
		})

		if triggerSlow {
			time.Sleep(10 * time.Millisecond)
		} else if bump == 1 {
			time.Sleep(2 * time.Millisecond)
		}

		return matrix.StrictMode(
			matrix.Col(
				matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
				matrix.Text(fmt.Sprintf("bump=%d", bump)),
				matrix.Memo(dtMemoLeaf, 1, func(a, b int) bool { return a == b }),
				matrix.Offscreen(matrix.ActivityHidden, matrix.Text("hidden-node")),
			),
		)
	}

	h, err := matrixtest.NewWithOptions(app, 100, 26, devtools.Option())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Open DevTools (before any post-mount commits).
	h.Press(term.KeyF12)
	if !h.Engine().DevToolsOpen() {
		t.Fatal("expected DevTools open")
	}

	// Tab [3] Flame when open (already captured mount commit).
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '3'})
	if !h.Contains("Commit #") {
		t.Fatalf("expected Flamegraph commit view, got:\n%s", h.ScreenText())
	}

	// Tab [4] Slow when zero slow renders recorded.
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '4'})
	if !h.Contains("Zero slow renders") {
		t.Fatalf("expected zero slow renders message, got:\n%s", h.ScreenText())
	}

	// Tab [1] Perf + Paint Flashing toggle via 'f' key and toggle widget click.
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '1'})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'f'})
	if !h.Engine().PaintFlashing() {
		t.Fatal("expected 'f' to enable PaintFlashing")
	}
	h.AdvanceClock(60 * time.Millisecond)
	if !h.ClickTestID("devtools-paint-flash") {
		t.Fatal("devtools-paint-flash not found")
	}
	if h.Engine().PaintFlashing() {
		t.Fatal("expected clicking Paint Flash toggle to disable PaintFlashing")
	}

	// Trigger multiple commits including a slow render (>8ms) on urgent SyncLane for Flamegraph & Slow tabs.
	setBump(1)
	h.Flush()
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 's'})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 's'})
	setBump(2)
	h.Flush()
	h.AdvanceClock(60 * time.Millisecond)

	// Tab [2] Tree: walk down nodes to exercise HIDDEN, STRICT, Ref, Memo, Effect, LayoutEffect badges/rows.
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '2'})
	sawStrict, sawHidden, sawHooks := false, false, false
	for i := 0; i < 14; i++ {
		txt := h.ScreenText()
		if strings.Contains(txt, "STRICT") {
			sawStrict = true
		}
		if strings.Contains(txt, "HIDDEN") {
			sawHidden = true
		}
		if strings.Contains(txt, "LayoutEffect") && strings.Contains(txt, "Effect") {
			sawHooks = true
		}
		h.Press(term.KeyDown)
	}
	if !sawStrict || !sawHidden || !sawHooks {
		t.Fatalf("expected Tree inspector to show strict=%v hidden=%v hooks=%v\n%s", sawStrict, sawHidden, sawHooks, h.ScreenText())
	}

	// Tab [3] Flame: navigate commits with '[' / ']' and buttons, scroll with Up/Down & wheel, click a flame bar.
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '3'})
	if !h.Contains("Commit #") {
		t.Fatalf("expected Flamegraph commit header:\n%s", h.ScreenText())
	}
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '['})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: ']'})
	h.ClickText("◀")
	h.ClickText("▶")
	h.Press(term.KeyDown)
	h.Press(term.KeyUp)

	if fg := h.FindByTestID("devtools-flamegraph"); fg != nil && !fg.Rect.Empty() {
		h.WheelDown(fg.Rect.X+1, fg.Rect.Y)
		h.WheelUp(fg.Rect.X+1, fg.Rect.Y)
		h.Click(fg.Rect.X+2, fg.Rect.Y)
		if !h.Contains("<HostRoot>") {
			t.Fatalf("expected clicking flame bar to show selection details:\n%s", h.ScreenText())
		}
	} else {
		t.Fatal("devtools-flamegraph not found")
	}

	// Tab [4] Slow: verify slow render was captured.
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '4'})
	if !h.Contains("▲") {
		t.Fatalf("expected slow render entry on Slow tab:\n%s", h.ScreenText())
	}

	// Drag panel by top border & resize viewport to test clamping, then close via Esc.
	if panel := h.FindByTestID("devtools-panel"); panel != nil {
		h.Drag(panel.Rect.X+2, panel.Rect.Y, panel.Rect.X-4, panel.Rect.Y-2)
	}
	h.Resize(50, 14)
	h.Press(term.KeyEscape)
	if h.Engine().DevToolsOpen() {
		t.Fatal("expected Esc to close DevTools")
	}
}

func TestDevToolsWithUnixSocketRPCAndRemoteLifecycle(t *testing.T) {
	if _, err := devtools.ServeUnix(nil, "/tmp/x.sock"); err == nil {
		t.Fatal("expected ServeUnix(nil) error")
	}
	if err := devtools.RunRemoteTUI(""); err == nil {
		t.Fatal("expected RunRemoteTUI empty socket error")
	}

	sockPath := shortTempSock(t, "live.sock")
	mem := term.NewMemoryTerminal(80, 20)

	ready := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- matrix.RunWithContext(ctx, func(c *matrix.Ctx) matrix.Node {
			select {
			case ready <- struct{}{}:
			default:
			}
			return matrix.Text("sock-app")
		},
			matrix.WithTerminal(mem),
			matrix.WithoutProbe(),
			devtools.WithUnixSocket(sockPath),
		)
	}()

	<-ready
	// Wait briefly for ServeUnix socket to be listening.
	var cl *devtools.RemoteClient
	var dialErr error
	for i := 0; i < 50; i++ {
		cl, dialErr = devtools.ConnectUnix(sockPath)
		if dialErr == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if dialErr != nil {
		cancel()
		<-errCh
		t.Fatalf("ConnectUnix(%q) failed: %v", sockPath, dialErr)
	}

	if err := cl.SetHighlightRect(&term.Rect{X: 0, Y: 0, W: 5, H: 1}); err != nil {
		t.Fatalf("SetHighlightRect(&rect) failed: %v", err)
	}
	if err := cl.SetHighlightRect(nil); err != nil {
		t.Fatalf("SetHighlightRect(nil) failed: %v", err)
	}

	// Send invalid JSON and unknown RPC cmd to cover handleConn error branches.
	rawConn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = rawConn.Write([]byte("{bad-json\n{\"cmd\":\"no_such_cmd\"}\n"))
	sc := bufio.NewScanner(rawConn)
	for i := 0; i < 2; i++ {
		if !sc.Scan() {
			t.Fatal("expected error response from RPC server")
		}
		var resp map[string]any
		if err := json.Unmarshal(sc.Bytes(), &resp); err != nil || resp["ok"] != false {
			t.Fatalf("unexpected RPC error response: %s", sc.Text())
		}
	}
	_ = rawConn.Close()

	// Launch RemoteApp TUI connected to live socket, toggle flash ('f') and switch to Tree ('2') for remote highlight!
	remoteH, err := matrixtest.New(devtools.RemoteApp(cl, sockPath), 100, 22)
	if err != nil {
		t.Fatal(err)
	}
	remoteH.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'f'})
	remoteH.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '2'})
	remoteH.AdvanceClock(120 * time.Millisecond)

	// Shut down target engine -> RemoteApp reconnect path observes disconnection cleanly.
	cancel()
	if err := <-errCh; err != context.Canceled {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	remoteH.AdvanceClock(120 * time.Millisecond)
	if !remoteH.Contains("RECONNECTING") && !remoteH.Contains("WAITING") {
		t.Fatalf("expected RemoteApp reconnect status after server shutdown:\n%s", remoteH.ScreenText())
	}
	remoteH.Close()
	_ = cl.Close()

	// Also test unconnected RemoteApp showing empty Flamegraph message on tab '3'.
	unconnH, err := matrixtest.New(devtools.RemoteApp(nil, shortTempSock(t, "missing.sock")), 90, 20)
	if err != nil {
		t.Fatal(err)
	}
	unconnH.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '3'})
	if !unconnH.Contains("No app commits recorded yet") {
		t.Fatalf("expected empty Flamegraph message on unconnected RemoteApp:\n%s", unconnH.ScreenText())
	}
	unconnH.Close()

	// ServeUnix error paths: empty path & >104-byte path, plus Addr() check.
	eng, err := matrix.NewEngineWith(func(c *matrix.Ctx) matrix.Node { return matrix.Text("x") }, matrix.WithTerminal(term.NewMemoryTerminal(20, 5)))
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Quit()
	sAddr := shortTempSock(t, "addr.sock")
	srvAddr, err := devtools.ServeUnix(eng, sAddr)
	if err != nil {
		t.Fatal(err)
	}
	if srvAddr.Addr() != sAddr {
		t.Fatalf("ServeUnix.Addr() = %q, want %q", srvAddr.Addr(), sAddr)
	}
	_ = srvAddr.Close()
	if _, err := devtools.ServeUnix(eng, ""); err == nil {
		t.Fatal("expected ServeUnix empty path error")
	}
	longPath := "/tmp/" + strings.Repeat("a", 120) + ".sock"
	if _, err := devtools.ServeUnix(eng, longPath); err == nil {
		t.Fatal("expected ServeUnix sun_path length error")
	}
	if _, err := devtools.ConnectUnix(sockPath); err == nil {
		t.Fatal("expected ConnectUnix to closed socket to fail")
	}
}
