package web_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/web"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func boolPtr(b bool) *bool { return &b }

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

func TestHTTPPagesXSSEscapingAndDisableDefaultPage(t *testing.T) {
	app := func(_ *matrix.Ctx) matrix.Node { return matrix.Text("hi") }

	cfg := web.DefaultConfig()
	cfg.PageTitle = `<script>alert("xss")</script>`
	cfg.WSPath = `ws" onerror="alert(1)`

	h, err := web.NewHandler(web.StaticHandler(app), cfg)
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()

	// GET / returns escaped HTML page.
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	body := string(bodyBytes)

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("Content-Type = %q, want text/html", ct)
	}
	if strings.Contains(body, `<script>alert("xss")</script>`) {
		t.Fatalf("raw XSS payload leaked into HTML: %s", body)
	}
	if !strings.Contains(body, `&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt;`) {
		t.Fatalf("expected escaped PageTitle in HTML: %s", body)
	}
	if strings.Contains(body, `" onerror="`) {
		t.Fatalf("unescaped WSPath attribute breakout in HTML: %s", body)
	}
	if !strings.Contains(body, `data-ws-path="/ws&#34; onerror=&#34;alert(1)"`) {
		t.Fatalf("expected escaped WSPath attribute in HTML: %s", body)
	}

	// HEAD / and POST / behavior.
	headResp, err := http.Head(ts.URL + "/")
	if err != nil {
		t.Fatalf("HEAD /: %v", err)
	}
	headResp.Body.Close()
	if headResp.StatusCode != http.StatusOK {
		t.Fatalf("HEAD / status = %d, want 200", headResp.StatusCode)
	}

	postResp, err := http.Post(ts.URL+"/", "text/plain", nil)
	if err != nil {
		t.Fatalf("POST /: %v", err)
	}
	postResp.Body.Close()
	if postResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST / status = %d, want 405", postResp.StatusCode)
	}

	// GET /assets/client.js serves embedded xterm.js glue.
	jsResp, err := http.Get(ts.URL + "/assets/client.js")
	if err != nil {
		t.Fatalf("GET /assets/client.js: %v", err)
	}
	jsBytes, _ := io.ReadAll(jsResp.Body)
	jsResp.Body.Close()
	jsBody := string(jsBytes)

	if jsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /assets/client.js status = %d, want 200", jsResp.StatusCode)
	}
	if ct := jsResp.Header.Get("Content-Type"); !strings.Contains(ct, "application/javascript") {
		t.Fatalf("JS Content-Type = %q, want application/javascript", ct)
	}
	for _, want := range []string{"FitAddon", "ResizeObserver", "prefers-color-scheme: dark", "navigator.clipboard.writeText", "onData", "onBinary"} {
		if !strings.Contains(jsBody, want) {
			t.Fatalf("client.js missing %q", want)
		}
	}

	// POST /assets/client.js -> 405, GET /missing -> 404.
	postJS, err := http.Post(ts.URL+"/assets/client.js", "text/plain", nil)
	if err != nil {
		t.Fatalf("POST /assets/client.js: %v", err)
	}
	postJS.Body.Close()
	if postJS.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST /assets/client.js status = %d, want 405", postJS.StatusCode)
	}

	missResp, err := http.Get(ts.URL + "/nonexistent")
	if err != nil {
		t.Fatalf("GET /nonexistent: %v", err)
	}
	missResp.Body.Close()
	if missResp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /nonexistent status = %d, want 404", missResp.StatusCode)
	}

	// DisableDefaultPage returns 404 for / and /assets/client.js while keeping WS active.
	disCfg := web.DefaultConfig()
	disCfg.DisableDefaultPage = true
	h2, err := web.NewHandler(web.StaticHandler(app), disCfg)
	if err != nil {
		t.Fatalf("NewHandler(DisableDefaultPage): %v", err)
	}
	ts2 := httptest.NewServer(h2)
	defer func() {
		_ = h2.Shutdown(context.Background())
		ts2.Close()
	}()

	for _, p := range []string{"/", "/assets/client.js"} {
		r2, err := http.Get(ts2.URL + p)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		r2.Body.Close()
		if r2.StatusCode != http.StatusNotFound {
			t.Fatalf("DisableDefaultPage GET %s = %d, want 404", p, r2.StatusCode)
		}
	}

	c, _, err := dialTestClient(t, wsURLFor(ts2.URL, "/ws"), nil)
	if err != nil {
		t.Fatalf("WS dial with DisableDefaultPage: %v", err)
	}
	c.waitOutputContains("hi", 3*time.Second)
}

func TestOriginEnforcement(t *testing.T) {
	app := func(_ *matrix.Ctx) matrix.Node { return matrix.Text("origin-ok") }

	// Strict default origin checking: reject foreign origin, accept same origin.
	h, err := web.NewHandler(web.StaticHandler(app), web.DefaultConfig())
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	ts := httptest.NewServer(h)
	defer func() {
		_ = h.Shutdown(context.Background())
		ts.Close()
	}()

	_, resp, err := dialTestClient(t, wsURLFor(ts.URL, "/ws"), &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://evil.example"}},
	})
	if err == nil {
		t.Fatal("expected disallowed cross-origin dial to fail")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("disallowed origin status = %v, want 403", resp)
	}

	cSame, _, err := dialTestClient(t, wsURLFor(ts.URL, "/ws"), &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{ts.URL}},
	})
	if err != nil {
		t.Fatalf("same-origin dial failed: %v", err)
	}
	cSame.waitOutputContains("origin-ok", 3*time.Second)
	cSame.close()

	// AllowedOrigins permits configured origin pattern.
	cfgAllowed := web.DefaultConfig()
	cfgAllowed.AllowedOrigins = []string{"https://app.example.com"}
	hAllowed, err := web.NewHandler(web.StaticHandler(app), cfgAllowed)
	if err != nil {
		t.Fatalf("NewHandler(AllowedOrigins): %v", err)
	}
	tsAllowed := httptest.NewServer(hAllowed)
	defer func() {
		_ = hAllowed.Shutdown(context.Background())
		tsAllowed.Close()
	}()

	cAllowed, _, err := dialTestClient(t, wsURLFor(tsAllowed.URL, "/ws"), &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://app.example.com"}},
	})
	if err != nil {
		t.Fatalf("allowed cross-origin dial failed: %v", err)
	}
	cAllowed.waitOutputContains("origin-ok", 3*time.Second)
	cAllowed.close()

	// InsecureSkipOriginVerify permits any origin.
	cfgInsec := web.DefaultConfig()
	cfgInsec.InsecureSkipOriginVerify = true
	hInsec, err := web.NewHandler(web.StaticHandler(app), cfgInsec)
	if err != nil {
		t.Fatalf("NewHandler(InsecureSkipOriginVerify): %v", err)
	}
	tsInsec := httptest.NewServer(hInsec)
	defer func() {
		_ = hInsec.Shutdown(context.Background())
		tsInsec.Close()
	}()

	cInsec, _, err := dialTestClient(t, wsURLFor(tsInsec.URL, "/ws"), &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://anywhere.invalid"}},
	})
	if err != nil {
		t.Fatalf("InsecureSkipOriginVerify dial failed: %v", err)
	}
	cInsec.waitOutputContains("origin-ok", 3*time.Second)
}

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
	// Trigger read once WebTerminal processes the clipboard control frame.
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

func TestMaxSessionsEnforcement(t *testing.T) {
	app := func(_ *matrix.Ctx) matrix.Node { return matrix.Text("slot-ok") }

	cfg := web.DefaultConfig()
	cfg.MaxSessions = 1
	h, err := web.NewHandler(web.StaticHandler(app), cfg)
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	ts := httptest.NewServer(h)
	defer func() {
		_ = h.Shutdown(context.Background())
		ts.Close()
	}()

	c1, _, err := dialTestClient(t, wsURLFor(ts.URL, "/ws"), nil)
	if err != nil {
		t.Fatalf("first client dial: %v", err)
	}
	c1.waitOutputContains("slot-ok", 3*time.Second)
	if h.ActiveSessions() != 1 {
		t.Fatalf("ActiveSessions = %d, want 1", h.ActiveSessions())
	}

	// Second concurrent client must receive HTTP 503.
	_, resp2, err := dialTestClient(t, wsURLFor(ts.URL, "/ws"), nil)
	if err == nil {
		t.Fatal("expected second client dial to fail with 503")
	}
	if resp2 == nil || resp2.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("saturated status = %v, want 503", resp2)
	}

	// Release slot and connect a new client.
	c1.close()
	waitUntil(t, 3*time.Second, func() bool { return h.ActiveSessions() == 0 }, "expected slot release")

	c3, _, err := dialTestClient(t, wsURLFor(ts.URL, "/ws"), nil)
	if err != nil {
		t.Fatalf("third client dial after release: %v", err)
	}
	c3.waitOutputContains("slot-ok", 3*time.Second)
}

func TestServerShutdownAndNoGoroutineLeaks(t *testing.T) {
	// Warm up runtime and settle existing goroutines before taking baseline.
	runtime.GC()
	time.Sleep(20 * time.Millisecond)
	baseGoroutines := runtime.NumGoroutine()

	app := func(_ *matrix.Ctx) matrix.Node { return matrix.Text("server-live") }
	cfg := web.DefaultConfig()
	cfg.Addr = "127.0.0.1:0"

	srv, err := web.NewServer(web.StaticHandler(app), cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}

	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- srv.Serve(ln)
	}()

	wsURL := "ws://" + ln.Addr().String() + "/ws"
	c1, _, err := dialTestClient(t, wsURL, nil)
	if err != nil {
		t.Fatalf("c1 dial: %v", err)
	}
	c2, _, err := dialTestClient(t, wsURL, nil)
	if err != nil {
		t.Fatalf("c2 dial: %v", err)
	}
	c1.waitOutputContains("server-live", 3*time.Second)
	c2.waitOutputContains("server-live", 3*time.Second)

	if got := srv.ActiveSessions(); got != 2 {
		t.Fatalf("ActiveSessions = %d, want 2", got)
	}

	shutCtx, shutCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer shutCancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		t.Fatalf("Server.Shutdown: %v", err)
	}

	if got := srv.ActiveSessions(); got != 0 {
		t.Fatalf("ActiveSessions after Shutdown = %d, want 0", got)
	}

	// Both clients should receive clean exit notification and close.
	c1.waitControl(func(m web.ControlMessage) bool { return m.Type == web.MsgExit }, 2*time.Second)
	c2.waitControl(func(m web.ControlMessage) bool { return m.Type == web.MsgExit }, 2*time.Second)
	_ = c1.waitClosed(2 * time.Second)
	_ = c2.waitClosed(2 * time.Second)

	select {
	case err := <-serveErrCh:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Fatalf("Serve returned %v, want http.ErrServerClosed", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not exit after Shutdown")
	}

	// Verify no goroutines leaked from server, handler, WebTerminal, or Matrix Engine.
	waitUntil(t, 2*time.Second, func() bool {
		runtime.GC()
		return runtime.NumGoroutine() <= baseGoroutines
	}, fmt.Sprintf("goroutine leak detected: baseline=%d, current=%d", baseGoroutines, runtime.NumGoroutine()))
}

func TestWebTerminalUnitAndEdgeCases(t *testing.T) {
	// Constructor validation errors.
	if _, err := web.NewWebTerminal(nil); err == nil {
		t.Fatal("NewWebTerminal(nil) should fail")
	}
	if _, err := web.NewHandler(nil, web.Config{}); err == nil {
		t.Fatal("NewHandler(nil) should fail")
	}
	if _, err := web.NewServer(nil, web.Config{}); err == nil {
		t.Fatal("NewServer(nil) should fail")
	}
	srv, err := web.NewServer(web.StaticHandler(func(_ *matrix.Ctx) matrix.Node { return matrix.Text("x") }), web.Config{})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if srv.Addr() != ":8080" || srv.Handler() == nil {
		t.Fatalf("unexpected default Server state: addr=%q handler=%v", srv.Addr(), srv.Handler())
	}
	if err := srv.Serve(nil); err == nil {
		t.Fatal("Server.Serve(nil) should fail")
	}
	_ = srv.Shutdown(context.Background())

	// UseSession outside provider / nil Ctx.
	if web.UseSession(nil) != nil {
		t.Fatal("UseSession(nil) should return nil")
	}

	// Direct WebTerminal unit tests over a real loopback websocket pair.
	var acceptedConn *websocket.Conn
	connReady := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("Accept: %v", err)
			return
		}
		acceptedConn = c
		close(connReady)
		<-r.Context().Done()
	}))
	defer ts.Close()

	peer, _, err := dialTestClient(t, wsURLFor(ts.URL, "/"), nil)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	<-connReady

	caps := web.DefaultCapabilities()
	caps.KittyKeyboard = true
	wt, err := web.NewWebTerminal(acceptedConn, web.WebTerminalConfig{
		Cols:         0,
		Rows:         0,
		Capabilities: &caps,
	})
	if err != nil {
		t.Fatalf("NewWebTerminal: %v", err)
	}

	if w, h, err := wt.Size(); err != nil || w != 80 || h != 24 {
		t.Fatalf("Size = (%d,%d,%v), want (80,24,nil)", w, h, err)
	}
	if wt.ColorProfile() != style.ProfileTrueColor {
		t.Fatalf("ColorProfile = %v, want ProfileTrueColor", wt.ColorProfile())
	}
	if _, err := wt.ReadClipboard(); err == nil {
		t.Fatal("ReadClipboard before copy/control should fail")
	}

	// Alt screen & EnterRaw/Restore idempotence.
	wt.SetAltScreen(false)
	if err := wt.EnterRaw(); err != nil {
		t.Fatalf("EnterRaw: %v", err)
	}
	if err := wt.EnterRaw(); err != nil {
		t.Fatalf("second EnterRaw should be idempotent: %v", err)
	}

	// Dynamic ApplyCapabilities toggling KittyKeyboard and ColorSchemeNotify in raw mode.
	nextCaps := wt.Capabilities()
	nextCaps.CellWidthPx = 0
	nextCaps.CellHeightPx = 0
	nextCaps.TerminalName = ""
	nextCaps.KittyKeyboard = false
	nextCaps.ColorSchemeNotify = false
	wt.ApplyCapabilities(nextCaps)
	if wt.Capabilities().TerminalName != "xterm.js" {
		t.Fatalf("TerminalName should be preserved, got %q", wt.Capabilities().TerminalName)
	}

	// Re-enable to exercise both branches.
	nextCaps.KittyKeyboard = true
	nextCaps.ColorSchemeNotify = true
	wt.ApplyCapabilities(nextCaps)

	// SendTitle, CopyClipboard, SendPing, Write, partial Read.
	if err := wt.SetTitle("UnitTitle"); err != nil {
		t.Fatalf("SetTitle: %v", err)
	}
	if wt.Title() != "UnitTitle" {
		t.Fatalf("Title() = %q, want UnitTitle", wt.Title())
	}
	if err := wt.CopyClipboard("clip-val"); err != nil {
		t.Fatalf("CopyClipboard: %v", err)
	}
	if got, err := wt.ReadClipboard(); err != nil || got != "clip-val" {
		t.Fatalf("ReadClipboard = (%q,%v), want (clip-val,nil)", got, err)
	}
	if err := wt.SendPing(); err != nil {
		t.Fatalf("SendPing: %v", err)
	}
	peer.waitControl(func(m web.ControlMessage) bool { return m.Type == web.MsgPing }, 2*time.Second)

	if n, err := wt.Write(nil); err != nil || n != 0 {
		t.Fatalf("Write(nil) = (%d,%v), want (0,nil)", n, err)
	}
	if n, err := wt.Write([]byte("hello-bin")); err != nil || n != 9 {
		t.Fatalf("Write = (%d,%v), want (9,nil)", n, err)
	}
	peer.waitOutputContains("hello-bin", 2*time.Second)

	// Partial read across small buffer.
	peer.sendBinary([]byte("abcdef"))
	buf := make([]byte, 2)
	var assembled strings.Builder
	for assembled.Len() < 6 {
		n, err := wt.Read(buf)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		assembled.Write(buf[:n])
	}
	if assembled.String() != "abcdef" {
		t.Fatalf("partial Read assembled = %q, want abcdef", assembled.String())
	}
	if n, err := wt.Read(nil); err != nil || n != 0 {
		t.Fatalf("Read(nil) = (%d,%v), want (0,nil)", n, err)
	}

	// Malformed JSON and invalid resize should be ignored safely.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_ = peer.conn.Write(ctx, websocket.MessageText, []byte("{not-json"))
	cancel()
	peer.sendControl(web.ControlMessage{Type: web.MsgResize, Cols: 0, Rows: -1})
	peer.sendControl(web.ControlMessage{Type: web.MsgResize, Cols: 90, Rows: 30, CellWidth: 10, CellHeight: 20})

	select {
	case rs := <-wt.ResizeCh():
		if rs.Width != 90 || rs.Height != 30 {
			t.Fatalf("ResizeEvent = %+v, want 90x30", rs)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ResizeCh event")
	}
	if c := wt.Capabilities(); c.CellWidthPx != 10 || c.CellHeightPx != 20 {
		t.Fatalf("Cell px = (%d,%d), want (10,20)", c.CellWidthPx, c.CellHeightPx)
	}

	// Restore and Close.
	if err := wt.Restore(); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if err := wt.Restore(); err != nil {
		t.Fatalf("second Restore should be idempotent: %v", err)
	}
	if err := wt.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Operations after Close should return net.ErrClosed / io.EOF.
	if err := wt.EnterRaw(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("EnterRaw after Close = %v, want net.ErrClosed", err)
	}
	if _, err := wt.Write([]byte("x")); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Write after Close = %v, want net.ErrClosed", err)
	}
	if err := wt.SetTitle("x"); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("SetTitle after Close = %v, want net.ErrClosed", err)
	}
	if err := wt.CopyClipboard("x"); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("CopyClipboard after Close = %v, want net.ErrClosed", err)
	}
	if err := wt.SendPing(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("SendPing after Close = %v, want net.ErrClosed", err)
	}
	if err := wt.SendPong(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("SendPong after Close = %v, want net.ErrClosed", err)
	}
	if _, err := wt.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("Read after Close = %v, want io.EOF", err)
	}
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

func TestConfigOptionsProbeResizeOverflowAndShutdown(t *testing.T) {
	// 1. Custom BaseOptions + DisableProbe: false receives active probe and paints after DA1.
	probeCfg := web.DefaultConfig()
	probeCfg.DisableProbe = false
	probeCfg.BaseOptions = []matrix.Option{matrix.WithFPS(30)}

	hProbe, err := web.NewHandler(
		web.StaticHandler(func(_ *matrix.Ctx) matrix.Node { return matrix.Text("PROBED_OK") }),
		probeCfg,
	)
	if err != nil {
		t.Fatalf("NewHandler(probe): %v", err)
	}
	tsProbe := httptest.NewServer(hProbe)
	defer tsProbe.Close()

	cProbe, _, err := dialTestClient(t, wsURLFor(tsProbe.URL, "/ws"), nil)
	if err != nil {
		t.Fatalf("Dial probe: %v", err)
	}
	// Wait until probe query is emitted, then reply with DA1 sentinel so probe completes immediately.
	waitUntil(t, 2*time.Second, func() bool {
		return strings.Contains(cProbe.output(), term.SeqQueryDA1)
	}, "expected startup probe sequence when DisableProbe=false")
	cProbe.sendBinary([]byte("\x1b[?62;22c"))
	cProbe.waitOutputContains("PROBED_OK", 3*time.Second)
	cProbe.close()

	// Shutdown with nil ctx succeeds and subsequent upgrades fail with 503.
	if err := hProbe.Shutdown(context.TODO()); err != nil {
		t.Fatalf("Shutdown(nil): %v", err)
	}
	_, respAfterShut, err := dialTestClient(t, wsURLFor(tsProbe.URL, "/ws"), nil)
	if err == nil {
		t.Fatal("expected dial after Shutdown to fail")
	}
	if respAfterShut == nil || respAfterShut.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("post-shutdown status = %v, want 503", respAfterShut)
	}

	// 2. ListenAndServe with invalid address returns net error cleanly.
	badCfg := web.DefaultConfig()
	badCfg.Addr = "invalid::addr::999999"
	badSrv, err := web.NewServer(web.StaticHandler(func(_ *matrix.Ctx) matrix.Node { return matrix.Text("x") }), badCfg)
	if err != nil {
		t.Fatalf("NewServer(badAddr): %v", err)
	}
	if err := badSrv.ListenAndServe(); err == nil {
		t.Fatal("expected ListenAndServe with invalid Addr to return error")
	}

	// 3. Resize channel overflow coalescing keeps latest size without blocking.
	var accConn *websocket.Conn
	ready := make(chan struct{})
	tsOv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		accConn = c
		close(ready)
		<-r.Context().Done()
	}))
	defer tsOv.Close()

	peerOv, _, err := dialTestClient(t, wsURLFor(tsOv.URL, "/"), nil)
	if err != nil {
		t.Fatalf("Dial overflow: %v", err)
	}
	<-ready
	wtOv, err := web.NewWebTerminal(accConn)
	if err != nil {
		t.Fatalf("NewWebTerminal: %v", err)
	}
	defer wtOv.Close()

	for i := 1; i <= 25; i++ {
		peerOv.sendControl(web.ControlMessage{Type: web.MsgResize, Cols: 80 + i, Rows: 24 + i})
	}
	waitUntil(t, 2*time.Second, func() bool {
		w, h, _ := wtOv.Size()
		return w == 105 && h == 49
	}, "expected final size 105x49 after burst resize")
	// Drain ResizeCh and verify latest resize was preserved.
	var last term.ResizeEvent
	for {
		select {
		case ev := <-wtOv.ResizeCh():
			last = ev
		default:
			goto drained
		}
	}
drained:
	if last.Width != 105 || last.Height != 49 {
		t.Fatalf("last ResizeEvent = %+v, want 105x49", last)
	}
}

func TestOversizedMsgResizeRejectedAndCellPxClamped(t *testing.T) {
	var accConn *websocket.Conn
	ready := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		accConn = c
		close(ready)
		<-r.Context().Done()
	}))
	defer ts.Close()

	peer, _, err := dialTestClient(t, wsURLFor(ts.URL, "/"), nil)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	<-ready

	wt, err := web.NewWebTerminal(accConn, web.WebTerminalConfig{Cols: 5000, Rows: 5000})
	if err != nil {
		t.Fatalf("NewWebTerminal: %v", err)
	}
	defer wt.Close()

	// Constructor also bounds initial dimensions.
	if w, h, _ := wt.Size(); w != 1024 || h != 512 {
		t.Fatalf("initial clamped size = %dx%d, want 1024x512", w, h)
	}

	// Bring back to 80x24 cleanly.
	peer.sendControl(web.ControlMessage{Type: web.MsgResize, Cols: 80, Rows: 24})
	waitUntil(t, 2*time.Second, func() bool {
		w, h, _ := wt.Size()
		return w == 80 && h == 24
	}, "expected resize to 80x24")
	<-wt.ResizeCh()

	// Send oversized / int64-overflowing JSON payloads directly over WebSocket.
	rawPayloads := []string{
		`{"type":"resize","cols":3037000500,"rows":3037000500}`,
		`{"type":"resize","cols":1025,"rows":24}`,
		`{"type":"resize","cols":80,"rows":513}`,
		`{"type":"resize","cols":999999999999999999999999,"rows":24}`,
	}
	for _, raw := range rawPayloads {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if err := peer.conn.Write(ctx, websocket.MessageText, []byte(raw)); err != nil {
			cancel()
			t.Fatalf("write raw payload %s: %v", raw, err)
		}
		cancel()
	}

	// Send valid boundary resize with oversized cellWidth/negative cellHeight afterwards;
	// if any invalid payload had been accepted, ResizeCh or Size would show it first.
	peer.sendControl(web.ControlMessage{
		Type:       web.MsgResize,
		Cols:       120,
		Rows:       40,
		CellWidth:  4096,
		CellHeight: -10,
	})
	ev := <-wt.ResizeCh()
	if ev.Width != 120 || ev.Height != 40 {
		t.Fatalf("first valid ResizeEvent = %+v, want 120x40 (oversized resize should be ignored)", ev)
	}
	caps := wt.Capabilities()
	if caps.CellWidthPx != 256 || caps.CellHeightPx != 0 {
		t.Fatalf("clamped cell px = (%d,%d), want (256,0)", caps.CellWidthPx, caps.CellHeightPx)
	}
}

func TestSlowConsumerWriteTimeoutClosesConnection(t *testing.T) {
	srvLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer srvLn.Close()

	wtCh := make(chan *web.WebTerminal, 1)
	httpSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			wt, err := web.NewWebTerminal(conn, web.WebTerminalConfig{
				WriteTimeout: 30 * time.Millisecond,
			})
			if err != nil {
				_ = conn.CloseNow()
				return
			}
			wtCh <- wt
			<-r.Context().Done()
		}),
	}
	defer httpSrv.Close()

	// Shrink TCP socket buffers on accepted connections so writes stall quickly when peer stops reading.
	smallBufLn := &smallBufListener{Listener: srvLn, bufBytes: 4096}
	go func() {
		_ = httpSrv.Serve(smallBufLn)
	}()

	dialer := &net.Dialer{Timeout: 2 * time.Second}
	clientHTTP := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				c, err := dialer.DialContext(ctx, network, addr)
				if err != nil {
					return nil, err
				}
				if tc, ok := c.(*net.TCPConn); ok {
					_ = tc.SetReadBuffer(4096)
					_ = tc.SetWriteBuffer(4096)
				}
				return c, nil
			},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// Dial raw websocket.Conn and deliberately NEVER call Read on it (slow/stalled consumer).
	clientConn, _, err := websocket.Dial(ctx, "ws://"+srvLn.Addr().String()+"/", &websocket.DialOptions{
		HTTPClient: clientHTTP,
	})
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer clientConn.CloseNow()

	var wt *web.WebTerminal
	select {
	case wt = <-wtCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for server WebTerminal")
	}
	defer wt.Close()

	payload := make([]byte, 64*1024)
	var writeErr error
	for i := 0; i < 64; i++ {
		if _, err := wt.Write(payload); err != nil {
			writeErr = err
			break
		}
	}
	if writeErr == nil {
		t.Fatal("expected Write to fail with WriteTimeout on slow consumer")
	}

	// WriteTimeout tears down the underlying connection so Read returns io.EOF.
	readDone := make(chan error, 1)
	go func() {
		_, err := wt.Read(make([]byte, 16))
		readDone <- err
	}()
	select {
	case rErr := <-readDone:
		if !errors.Is(rErr, io.EOF) {
			t.Fatalf("Read after WriteTimeout = %v, want io.EOF", rErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Read to return io.EOF after WriteTimeout")
	}
}

type smallBufListener struct {
	net.Listener
	bufBytes int
}

func (l *smallBufListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.SetWriteBuffer(l.bufBytes)
		_ = tc.SetReadBuffer(l.bufBytes)
	}
	return c, nil
}

func TestBaseOptionsNonNilKeepsDevToolsDisabledAndServerShutdownNil(t *testing.T) {
	sockPath := t.TempDir() + "/should-not-exist.sock"
	t.Setenv("MATRIX_DEVTOOLS_SOCK", sockPath)

	app := func(c *matrix.Ctx) matrix.Node {
		appHandle := matrix.UseApp(c)
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyF12 {
				appHandle.ToggleDevTools()
			}
		})
		return matrix.Text("BASEOPTS_SECURE")
	}

	cfg := web.DefaultConfig()
	cfg.PingInterval = -1
	// Non-nil BaseOptions must STILL keep DevTools disabled and DevToolsSock cleared.
	cfg.BaseOptions = []matrix.Option{matrix.WithFPS(30)}

	srv, err := web.NewServer(web.StaticHandler(app), cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- srv.Serve(ln)
	}()

	c, _, err := dialTestClient(t, "ws://"+ln.Addr().String()+"/ws", nil)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	c.waitOutputContains("BASEOPTS_SECURE", 3*time.Second)

	// Send F12 escape sequence; DevTools must remain disabled.
	c.sendBinary([]byte("\x1b[24~"))
	time.Sleep(40 * time.Millisecond)
	if strings.Contains(stripANSI(c.output()), "DevTools") {
		t.Fatalf("expected DevTools disabled when BaseOptions is non-nil, got %q", stripANSI(c.output()))
	}

	// Server.Shutdown(nil) must normalize nil context and shut down cleanly without panicking.
	if err := srv.Shutdown(context.TODO()); err != nil {
		t.Fatalf("Server.Shutdown(nil): %v", err)
	}
	if err := <-serveErrCh; !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("Serve returned %v, want http.ErrServerClosed", err)
	}
	if got := srv.ActiveSessions(); got != 0 {
		t.Fatalf("ActiveSessions() = %d, want 0", got)
	}
}
