package devtools_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

func TestDevToolsProPaintFlashingTintsChangedCellsOnly(t *testing.T) {
	var setCount func(int)
	h, err := matrixtest.NewWithOptions(func(c *matrix.Ctx) matrix.Node {
		count, sc := matrix.UseState(c, 0)
		setCount = sc
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), BG: style.RGB(10, 10, 10)}},
			matrix.Text("STATIC-LINE", style.Style{FG: style.RGB(200, 200, 200)}),
			matrix.Text(fmt.Sprintf("COUNT=%d", count), style.Style{FG: style.RGB(200, 200, 200)}),
		)
	}, 40, 6, devtools.Option())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Enable Paint Flashing and settle baseline snapshot frame.
	h.Engine().SetPaintFlashing(true)
	h.Flush()

	staticBG := h.CellAt(0, 0).BG
	countBG := h.CellAt(6, 1).BG

	// Mutate ONLY count -> cell (6,1) ('0' -> '1') must receive the translucent rose paint-flash tint,
	// while untouched static cell (0,0) keeps its original background!
	setCount(1)
	h.Flush()

	if h.CellAt(0, 0).BG != staticBG {
		t.Fatalf("expected static cell (0,0) BG unchanged, got %+v vs %+v", h.CellAt(0, 0).BG, staticBG)
	}
	if h.CellAt(6, 1).BG == countBG {
		t.Fatalf("expected changed cell (6,1) BG tinted by paint flashing, still %+v", countBG)
	}
}

func TestDevToolsProLiveHookViewerAndCommitFlamegraph(t *testing.T) {
	var setLabel func(string)
	h, err := matrixtest.NewWithOptions(func(c *matrix.Ctx) matrix.Node {
		label, sl := matrix.UseState(c, "hello-hooks")
		setLabel = sl
		_ = matrix.UseRef(c, 123)
		return matrix.Box(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.Text(label),
		)
	}, 100, 24, devtools.Option())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Open DevTools with F12 and trigger a commit so Commit Flamegraph captures it.
	h.Press(term.KeyF12)
	setLabel("updated-hooks")
	h.Flush()

	if !h.Contains("Paint Flash") {
		t.Fatalf("expected Paint Flash toggle in DevTools Perf tab:\n%s", h.ScreenText())
	}

	// Switch to [2] Fiber Tree tab and walk down to our user component to see live Hook values!
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '2'})
	foundHooks := false
	for i := 0; i < 6; i++ {
		if h.Contains("updated-hooks") && h.Contains("State") && h.Contains("123") {
			foundHooks = true
			break
		}
		h.Press(term.KeyDown)
	}
	if !foundHooks {
		t.Fatalf("expected Live Hook State Viewer to display State 'updated-hooks' and Ref 123:\n%s", h.ScreenText())
	}

	// Switch to [3] Commit Flamegraph tab and verify commit bar & header render!
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '3'})
	txt := h.ScreenText()
	if !strings.Contains(txt, "Commit #") || !strings.Contains(txt, "HostRoot") {
		t.Fatalf("expected Commit Flamegraph header and HostRoot bar:\n%s", txt)
	}
	if strings.Contains(txt, " Box (") {
		t.Fatalf("expected raw Box layout wrappers collapsed in Flamegraph:\n%s", txt)
	}

	// DevTools' own 50ms polling interval must NOT pollute Commit Flamegraph history while app is idle!
	beforeCommits := len(h.Engine().MetricsSnapshot().Commits)
	h.AdvanceClock(500 * time.Millisecond)
	afterCommits := len(h.Engine().MetricsSnapshot().Commits)
	if afterCommits != beforeCommits {
		t.Fatalf("DevTools self-ticks should not record spurious app commits: before=%d after=%d", beforeCommits, afterCommits)
	}
}

// shortTempSock returns a clean temporary Unix socket path well under the 104-byte macOS
// and 108-byte Linux/Windows sockaddr_un.sun_path limit (t.TempDir embeds the full test name,
// which exceeds 104 bytes on macOS /var/folders/... and Windows C:\Users\RUNNER~1\AppData\Local\Temp\...).
func shortTempSock(t *testing.T, name string) string {
	t.Helper()
	base := ""
	if runtime.GOOS != "windows" && len(os.TempDir()) > 64 {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, "mtx-*")
	if err != nil {
		t.Fatalf("MkdirTemp failed: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, name)
}

func TestDevToolsRemoteUnixSocketServerAndClientAttach(t *testing.T) {
	var setCount func(int)
	appH, err := matrixtest.NewWithOptions(func(c *matrix.Ctx) matrix.Node {
		count, sc := matrix.UseState(c, 7)
		setCount = sc
		return matrix.Box(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.Text(fmt.Sprintf("RemoteTarget=%d", count)),
		)
	}, 60, 14, devtools.Option())
	if err != nil {
		t.Fatal(err)
	}
	defer appH.Close()

	sockPath := shortTempSock(t, "a.sock")
	srv, err := devtools.ServeUnix(appH.Engine(), sockPath)
	if err != nil {
		t.Fatalf("ServeUnix failed: %v", err)
	}
	defer func() { _ = srv.Close() }()

	// Trigger a commit while remote server is active (commit profiling auto-enabled).
	setCount(88)
	appH.Flush()

	client, err := devtools.ConnectUnix(sockPath)
	if err != nil {
		t.Fatalf("ConnectUnix failed: %v", err)
	}
	defer func() { _ = client.Close() }()

	if err := client.Ping(); err != nil {
		t.Fatalf("Ping failed: %v", err)
	}

	snap, err := client.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snap.Tree == nil || len(snap.Metrics.Commits) == 0 {
		t.Fatalf("expected non-nil remote Fiber tree and >=1 CommitRecord, got tree=%v commits=%d", snap.Tree != nil, len(snap.Metrics.Commits))
	}

	// Toggle remote paint flashing and verify it reflects on target engine!
	if err := client.SetPaintFlashing(true); err != nil {
		t.Fatalf("SetPaintFlashing failed: %v", err)
	}
	if !appH.Engine().PaintFlashing() {
		t.Fatalf("expected target engine PaintFlashing=true after remote RPC")
	}

	// Verify RemoteApp TUI renders the remote metrics & tabs cleanly in a second terminal!
	remoteH, err := matrixtest.New(devtools.RemoteApp(client, sockPath), 100, 22)
	if err != nil {
		t.Fatal(err)
	}
	defer remoteH.Close()

	// The window is up before the target has answered (the first poll runs in the background).
	if !remoteH.Contains("Flamegraph") {
		t.Fatalf("expected RemoteApp TUI displaying DevTools Pro:\n%s", remoteH.ScreenText())
	}
	for deadline := time.Now().Add(5 * time.Second); !remoteH.Contains("CONNECTED"); remoteH.Flush() {
		if time.Now().After(deadline) {
			t.Fatalf("expected RemoteApp TUI connected:\n%s", remoteH.ScreenText())
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Verify auto-connect & auto-reconnect when RemoteApp starts with nil client (make dev flow).
	autoSock := shortTempSock(t, "b.sock")
	autoH, err := matrixtest.New(devtools.RemoteApp(nil, autoSock), 100, 22)
	if err != nil {
		t.Fatal(err)
	}
	defer autoH.Close()
	if !autoH.Contains("WAITING") {
		t.Fatalf("expected WAITING status before socket exists:\n%s", autoH.ScreenText())
	}
	srv2, err := devtools.ServeUnix(appH.Engine(), autoSock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv2.Close() }()
	autoH.AdvanceClock(150 * time.Millisecond)
	if !autoH.Contains("CONNECTED") {
		t.Fatalf("expected RemoteApp to auto-connect once socket appears:\n%s", autoH.ScreenText())
	}
}

// The effect that owns the remote session is re-run under StrictMode (mount, cleanup, mount):
// the session its cleanup closed must be usable again, or the app would wait forever.
func TestRemoteAppConnectsUnderStrictMode(t *testing.T) {
	appH, err := matrixtest.NewWithOptions(func(c *matrix.Ctx) matrix.Node {
		return matrix.Text("TARGET", style.Style{})
	}, 40, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer appH.Close()

	sockPath := shortTempSock(t, "s.sock")
	srv, err := devtools.ServeUnix(appH.Engine(), sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Close() }()

	remoteH, err := matrixtest.NewWithOptions(devtools.RemoteApp(nil, sockPath), 100, 22, matrix.WithStrictMode())
	if err != nil {
		t.Fatal(err)
	}
	defer remoteH.Close()
	remoteH.AdvanceClock(150 * time.Millisecond)
	if !remoteH.Contains("CONNECTED") {
		t.Fatalf("expected RemoteApp to connect under StrictMode:\n%s", remoteH.ScreenText())
	}
}
