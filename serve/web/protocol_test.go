package web_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/serve/web"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func boolPtr(b bool) *bool { return &b }

func sizeDisplayComponent(c *matrix.Ctx) matrix.Node {
	size := matrix.UseWindowSize(c)
	return matrix.Text(fmt.Sprintf("SIZE:%dx%d", size.W, size.H))
}

func mountSignalComponent(c *matrix.Ctx, ch chan struct{}) matrix.Node {
	signaled := matrix.UseRef(c, false)
	matrix.UseEffect(c, func() matrix.Cleanup {
		if !signaled.Current {
			signaled.Current = true
			close(ch)
		}
		return nil
	}, matrix.OnMount)
	return matrix.Fragment()
}

func TestKeystrokeResizeThemeClipboardTitlePingAndSession(t *testing.T) {
	darkTheme := &style.TokyoNight
	lightTheme := &style.GitHubLight

	var startCount, endCount atomic.Int32
	var gotSessRemote string
	var mu sync.Mutex
	effectsReady := make(chan struct{})

	app := func(c *matrix.Ctx) matrix.Node {
		sess := web.UseSession(c)
		th := matrix.UseTheme(c)
		clip := matrix.UseClipboard(c)
		appHandle := matrix.UseApp(c)

		status, setStatus := matrix.UseState(c, "READY")
		clipText, setClipText := matrix.UseState(c, "NONE")

		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyRune {
				switch ev.Rune {
				case 'k':
					setStatus("PRESSED_K")
				case 't':
					appHandle.SetTitle("Matrix Web Title")
				case 'c':
					clip.Copy("from-matrix")
				case 'r':
					if txt, ok := clip.Read(); ok {
						setClipText(txt)
					}
				}
			}
		})

		themeLabel := "DARK"
		if th == lightTheme {
			themeLabel = "LIGHT"
		}

		sessInfo := "no-session"
		if sess != nil {
			sessInfo = fmt.Sprintf("path=%s;room=%s;hdr=%s",
				sess.Path,
				sess.Query.Get("room"),
				sess.Header.Get("X-Test-Client"),
			)
		}

		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.Text("STATE:"+status),
			matrix.FC0(sizeDisplayComponent),
			matrix.Text("THEME:"+themeLabel),
			matrix.Text("CLIP:"+clipText),
			matrix.Text(sessInfo),
			matrix.Memo(mountSignalComponent, effectsReady, func(a, b chan struct{}) bool { return a == b }),
		)
	}

	cfg := web.DefaultConfig()
	cfg.PingInterval = 40 * time.Millisecond
	cfg.OnSessionStart = func(s *web.Session) {
		startCount.Add(1)
		mu.Lock()
		gotSessRemote = s.RemoteAddr
		mu.Unlock()
	}
	cfg.OnSessionEnd = func(_ *web.Session, _ error) {
		endCount.Add(1)
	}

	h, err := web.NewHandler(
		web.StaticHandler(app, matrix.WithAutoTheme(darkTheme, lightTheme)),
		cfg,
	)
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()

	c, _, err := dialTestClient(t, wsURLFor(ts.URL, "/ws?room=99"), &websocket.DialOptions{
		HTTPHeader: http.Header{"X-Test-Client": []string{"matrix-browser"}},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}

	// 1. Initial render + UseSession verification.
	c.waitOutputContains("STATE:READY", 3*time.Second)
	c.waitOutputContains("SIZE:80x24", 3*time.Second)
	c.waitOutputContains("THEME:DARK", 3*time.Second)
	c.waitOutputContains("path=/ws;room=99;hdr=matrix-browser", 3*time.Second)

	// Wait for mount passive effects (UseWindowSize subscription) before firing updates.
	select {
	case <-effectsReady:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for mount effects")
	}

	// 2. Binary keystroke round-trip.
	c.sendBinary([]byte("k"))
	c.waitOutputContains("STATE:PRESSED_K", 3*time.Second)

	// 3. Resize control frame -> UseWindowSize + CellWidthPx/CellHeightPx.
	c.sendControl(web.ControlMessage{
		Type:       web.MsgResize,
		Cols:       120,
		Rows:       40,
		CellWidth:  9,
		CellHeight: 18,
	})
	c.waitOutputContains("SIZE:120x40", 3*time.Second)

	// 4. Theme control frames -> WithAutoTheme light & dark switching.
	c.sendControl(web.ControlMessage{Type: web.MsgTheme, Dark: boolPtr(false)})
	c.waitOutputContains("THEME:LIGHT", 3*time.Second)

	c.sendControl(web.ControlMessage{Type: web.MsgTheme, Dark: boolPtr(true)})
	c.waitOutputContains("THEME:DARK", 3*time.Second)

	// 5. Title control frame via SetTitle.
	c.sendBinary([]byte("t"))
	titleMsg := c.waitControl(func(m web.ControlMessage) bool {
		return m.Type == web.MsgTitle
	}, 3*time.Second)
	if titleMsg.Title != "Matrix Web Title" {
		t.Fatalf("Title = %q, want %q", titleMsg.Title, "Matrix Web Title")
	}

	// 6. CopyClipboard (server -> client) and JSON clipboard (client -> server -> ReadClipboard).
	c.sendBinary([]byte("c"))
	clipMsg := c.waitControl(func(m web.ControlMessage) bool {
		return m.Type == web.MsgClipboard
	}, 3*time.Second)
	if clipMsg.Text != "from-matrix" {
		t.Fatalf("Clipboard = %q, want %q", clipMsg.Text, "from-matrix")
	}

	c.sendControl(web.ControlMessage{Type: web.MsgClipboard, Text: "browser-paste-text"})
	// Trigger read once Terminal processes the clipboard control frame.
	waitUntil(t, 2*time.Second, func() bool {
		c.sendBinary([]byte("r"))
		return strings.Contains(c.screenText(), "CLIP:browser-paste-text")
	}, "expected CLIP:browser-paste-text after clipboard control message")

	// 7. JSON ping -> JSON pong.
	c.sendControl(web.ControlMessage{Type: web.MsgPing})
	c.waitControl(func(m web.ControlMessage) bool {
		return m.Type == web.MsgPong
	}, 3*time.Second)

	// Disconnect client and verify clean teardown & callbacks.
	c.close()
	waitUntil(t, 3*time.Second, func() bool {
		return h.ActiveSessions() == 0 && endCount.Load() == 1
	}, "expected session cleanup after client disconnect")

	if startCount.Load() != 1 {
		t.Fatalf("OnSessionStart count = %d, want 1", startCount.Load())
	}
	mu.Lock()
	remote := gotSessRemote
	mu.Unlock()
	if remote == "" {
		t.Fatal("expected non-empty Session.RemoteAddr")
	}
}
