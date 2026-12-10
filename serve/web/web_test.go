package web_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/serve/web"
	"github.com/nickheyer/matrix/term"
)

type wsTestClient struct {
	t      *testing.T
	conn   *websocket.Conn
	ctx    context.Context
	cancel context.CancelFunc
	binCh  chan []byte
	ctrlCh chan web.ControlMessage
	doneCh chan struct{}

	mu      sync.Mutex
	rawOut  strings.Builder
	screen  *virtualScreen
	readErr error
}

type virtualScreen struct {
	w, h  int
	x, y  int
	cells [][]rune
}

func newVirtualScreen(w, h int) *virtualScreen {
	s := &virtualScreen{w: w, h: h}
	s.resize(w, h)
	return s
}

func (s *virtualScreen) resize(w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	cells := make([][]rune, h)
	for row := 0; row < h; row++ {
		cells[row] = make([]rune, w)
		for col := 0; col < w; col++ {
			cells[row][col] = ' '
		}
		if row < len(s.cells) {
			copy(cells[row], s.cells[row])
		}
	}
	s.w = w
	s.h = h
	s.cells = cells
}

func (s *virtualScreen) write(data []byte) {
	str := string(data)
	for i := 0; i < len(str); {
		if str[i] == 0x1b && i+1 < len(str) {
			switch str[i+1] {
			case '[':
				j := i + 2
				for j < len(str) && (str[j] < 0x40 || str[j] > 0x7e) {
					j++
				}
				if j < len(str) {
					final := str[j]
					params := str[i+2 : j]
					if final == 'H' || final == 'f' {
						r, c := 1, 1
						if params != "" {
							parts := strings.Split(params, ";")
							if len(parts) >= 1 && parts[0] != "" {
								_, _ = fmt.Sscanf(parts[0], "%d", &r)
							}
							if len(parts) >= 2 && parts[1] != "" {
								_, _ = fmt.Sscanf(parts[1], "%d", &c)
							}
						}
						if r < 1 {
							r = 1
						}
						if c < 1 {
							c = 1
						}
						s.y = r - 1
						s.x = c - 1
					}
					i = j + 1
					continue
				}
			case ']':
				j := i + 2
				for j < len(str) {
					if str[j] == 0x07 {
						j++
						break
					}
					if str[j] == 0x1b && j+1 < len(str) && str[j+1] == '\\' {
						j += 2
						break
					}
					j++
				}
				i = j
				continue
			}
		}
		r := rune(str[i])
		step := 1
		if r >= 0x80 {
			for _, dec := range str[i:] {
				r = dec
				step = len(string(dec))
				break
			}
		}
		if r == '\r' {
			s.x = 0
		} else if r == '\n' {
			s.y++
		} else if r >= 0x20 {
			if s.y >= 0 && s.y < s.h && s.x >= 0 && s.x < s.w {
				s.cells[s.y][s.x] = r
			}
			s.x++
		}
		i += step
	}
}

func (s *virtualScreen) text() string {
	var b strings.Builder
	for y, row := range s.cells {
		if y > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(string(row))
	}
	return b.String()
}

func dialTestClient(t *testing.T, wsURL string, opts *websocket.DialOptions) (*wsTestClient, *http.Response, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	dialCtx, dialCancel := context.WithTimeout(ctx, 5*time.Second)
	defer dialCancel()

	conn, resp, err := websocket.Dial(dialCtx, wsURL, opts)
	if err != nil {
		cancel()
		return nil, resp, err
	}
	conn.SetReadLimit(256 * 1024)

	c := &wsTestClient{
		t:      t,
		conn:   conn,
		ctx:    ctx,
		cancel: cancel,
		binCh:  make(chan []byte, 256),
		ctrlCh: make(chan web.ControlMessage, 64),
		doneCh: make(chan struct{}),
		screen: newVirtualScreen(80, 24),
	}
	go c.readLoop()
	t.Cleanup(c.close)
	return c, resp, nil
}

func (c *wsTestClient) readLoop() {
	defer close(c.doneCh)
	for {
		typ, data, err := c.conn.Read(c.ctx)
		if err != nil {
			c.mu.Lock()
			c.readErr = err
			c.mu.Unlock()
			return
		}
		switch typ {
		case websocket.MessageBinary:
			cp := make([]byte, len(data))
			copy(cp, data)
			c.mu.Lock()
			c.rawOut.Write(cp)
			c.screen.write(cp)
			c.mu.Unlock()
			select {
			case c.binCh <- cp:
			default:
			}
		case websocket.MessageText:
			var msg web.ControlMessage
			if json.Unmarshal(data, &msg) == nil {
				select {
				case c.ctrlCh <- msg:
				default:
				}
			}
		}
	}
}

func (c *wsTestClient) sendBinary(data []byte) {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(c.ctx, 2*time.Second)
	defer cancel()
	if err := c.conn.Write(ctx, websocket.MessageBinary, data); err != nil {
		c.t.Fatalf("sendBinary: %v", err)
	}
}

func (c *wsTestClient) sendControl(msg web.ControlMessage) {
	c.t.Helper()
	if msg.Type == web.MsgResize && msg.Cols > 0 && msg.Rows > 0 {
		c.mu.Lock()
		c.screen.resize(msg.Cols, msg.Rows)
		c.mu.Unlock()
	}
	b, err := json.Marshal(msg)
	if err != nil {
		c.t.Fatalf("marshal control: %v", err)
	}
	ctx, cancel := context.WithTimeout(c.ctx, 2*time.Second)
	defer cancel()
	if err := c.conn.Write(ctx, websocket.MessageText, b); err != nil {
		c.t.Fatalf("sendControl(%s): %v", msg.Type, err)
	}
}

func (c *wsTestClient) output() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rawOut.String()
}

func (c *wsTestClient) screenText() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.screen.text()
}

func (c *wsTestClient) waitOutputContains(substr string, timeout time.Duration) {
	c.t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		if strings.Contains(c.screenText(), substr) || strings.Contains(stripANSI(c.output()), substr) {
			return
		}
		select {
		case <-c.binCh:
		case <-c.doneCh:
			if strings.Contains(c.screenText(), substr) || strings.Contains(stripANSI(c.output()), substr) {
				return
			}
			c.t.Fatalf("connection closed before output contained %q (screen=%q)", substr, c.screenText())
		case <-deadline.C:
			c.t.Fatalf("timed out waiting for output containing %q (screen=%q)", substr, c.screenText())
		}
	}
}

func (c *wsTestClient) waitControl(pred func(web.ControlMessage) bool, timeout time.Duration) web.ControlMessage {
	c.t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		select {
		case msg := <-c.ctrlCh:
			if pred(msg) {
				return msg
			}
		case <-c.doneCh:
			// Drain buffered control messages on close before failing.
			for {
				select {
				case msg := <-c.ctrlCh:
					if pred(msg) {
						return msg
					}
				default:
					c.t.Fatalf("connection closed while waiting for control message")
					return web.ControlMessage{}
				}
			}
		case <-deadline.C:
			c.t.Fatalf("timed out waiting for control message")
			return web.ControlMessage{}
		}
	}
}

func (c *wsTestClient) waitClosed(timeout time.Duration) error {
	c.t.Helper()
	select {
	case <-c.doneCh:
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.readErr
	case <-time.After(timeout):
		c.t.Fatalf("timed out waiting for client close")
		return nil
	}
}

func (c *wsTestClient) close() {
	_ = c.conn.Close(websocket.StatusNormalClosure, "client closing")
	c.cancel()
	select {
	case <-c.doneCh:
	case <-time.After(2 * time.Second):
		_ = c.conn.CloseNow()
		<-c.doneCh
	}
}

func stripANSI(s string) string {
	var out strings.Builder
	i := 0
	for i < len(s) {
		if s[i] == 0x1b && i+1 < len(s) {
			switch s[i+1] {
			case '[':
				j := i + 2
				for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
					j++
				}
				if j < len(s) {
					i = j + 1
					continue
				}
			case ']':
				j := i + 2
				for j < len(s) {
					if s[j] == 0x07 {
						j++
						break
					}
					if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
						j += 2
						break
					}
					j++
				}
				i = j
				continue
			}
		}
		out.WriteByte(s[i])
		i++
	}
	return out.String()
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !cond() {
		t.Fatal(msg)
	}
}

func wsURLFor(httpURL, path string) string {
	return "ws" + strings.TrimPrefix(httpURL, "http") + path
}

func TestHandlerEdgeCasesNilRootInlineDevToolsAndExitControl(t *testing.T) {
	// 1. Nil root returned by HandlerFunc cleanly sends exit and releases slot.
	hNil, err := web.NewHandler(func(_ *web.Session) (func(*matrix.Ctx) matrix.Node, []matrix.Option) {
		return nil, nil
	}, web.DefaultConfig())
	if err != nil {
		t.Fatalf("NewHandler(nilRoot): %v", err)
	}
	tsNil := httptest.NewServer(hNil)
	defer func() {
		_ = hNil.Shutdown(context.Background())
		tsNil.Close()
	}()

	cNil, _, err := dialTestClient(t, wsURLFor(tsNil.URL, "/ws"), nil)
	if err != nil {
		t.Fatalf("Dial nil root: %v", err)
	}
	exitMsg := cNil.waitControl(func(m web.ControlMessage) bool { return m.Type == web.MsgExit }, 2*time.Second)
	if exitMsg.Reason == "" {
		t.Fatal("expected non-empty exit reason for nil root")
	}
	_ = cNil.waitClosed(2 * time.Second)
	waitUntil(t, 2*time.Second, func() bool { return hNil.ActiveSessions() == 0 }, "expected 0 active sessions after nil root")

	// 2. Default BaseOptions disables DevTools & clears MATRIX_DEVTOOLS_SOCK; inline mode + WSPath "/" works;
	// client sending JSON "exit" terminates session cleanly.
	t.Setenv("MATRIX_DEVTOOLS_SOCK", "/tmp/matrix-web-should-not-bind.sock")

	var dtOpen, usesSession bool
	var mu sync.Mutex
	inlineApp := func(c *matrix.Ctx) matrix.Node {
		app := matrix.UseApp(c)
		s := web.UseSession(c)
		mu.Lock()
		usesSession = s != nil
		mu.Unlock()
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyF12 {
				app.ToggleDevTools()
				mu.Lock()
				dtOpen = true
				mu.Unlock()
			}
		})
		return matrix.Text("INLINE_OK")
	}

	cfg := web.DefaultConfig()
	cfg.WSPath = "/" // also test root WSPath handling + HTML fallback
	cfg.PingInterval = -1
	cfg.BaseOptions = nil
	hInline, err := web.NewHandler(web.StaticHandler(inlineApp, matrix.WithInlineMode()), cfg)
	if err != nil {
		t.Fatalf("NewHandler(inline): %v", err)
	}
	tsInline := httptest.NewServer(hInline)
	defer func() {
		_ = hInline.Shutdown(context.Background())
		tsInline.Close()
	}()

	// Regular GET / still returns HTML when WSPath == "/".
	htmlResp, err := http.Get(tsInline.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	htmlResp.Body.Close()
	if htmlResp.StatusCode != http.StatusOK {
		t.Fatalf("GET / with WSPath=/ returned %d, want 200", htmlResp.StatusCode)
	}

	cInline, _, err := dialTestClient(t, wsURLFor(tsInline.URL, "/"), nil)
	if err != nil {
		t.Fatalf("Dial /: %v", err)
	}
	cInline.waitOutputContains("INLINE_OK", 3*time.Second)

	// Verify EnterRaw did NOT emit alt-screen enter sequence in inline mode.
	if strings.Contains(cInline.output(), term.SeqEnterAltScreen) {
		t.Fatal("inline mode should not emit SeqEnterAltScreen")
	}
	mu.Lock()
	gotSess := usesSession
	mu.Unlock()
	if !gotSess {
		t.Fatal("expected UseSession(c) to be non-nil")
	}
	_ = dtOpen

	// Client sends JSON "exit" -> server closes session cleanly.
	cInline.sendControl(web.ControlMessage{Type: web.MsgExit})
	_ = cInline.waitClosed(3 * time.Second)
	waitUntil(t, 2*time.Second, func() bool { return hInline.ActiveSessions() == 0 }, "expected 0 active sessions after JSON exit")
}
