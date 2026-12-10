package devtools_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/term"
)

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
	remoteH, err := harness.New(devtools.RemoteApp(cl, sockPath), 100, 22)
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
	unconnH, err := harness.New(devtools.RemoteApp(nil, shortTempSock(t, "missing.sock")), 90, 20)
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
