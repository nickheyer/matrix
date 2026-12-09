package web_test

import (
	"bytes"
	"log"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickheyer/matrix/ext/web"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// A session whose application crashes - an uncaught error panics out of the runtime - is not
// reported as a clean end: the browser gets a non-zero exit code (and no internals in the
// reason), OnSessionEnd gets an error naming the panic, and the panic still reaches the HTTP
// server, which logs it as before.
func TestCrashedSessionExitsNonZero(t *testing.T) {
	endErr := make(chan error, 1)
	cfg := web.DefaultConfig()
	cfg.PingInterval = -1
	cfg.OnSessionEnd = func(_ *web.Session, err error) { endErr <- err }
	h, err := web.NewHandler(web.StaticHandler(crashOrQuitApp), cfg)
	if err != nil {
		t.Fatal(err)
	}
	var serverLog lockedBuffer
	ts := httptest.NewUnstartedServer(h)
	ts.Config.ErrorLog = log.New(&serverLog, "", 0)
	ts.Start()
	defer ts.Close()

	c, _, err := dialTestClient(t, wsURLFor(ts.URL, "/ws"), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.waitOutputContains("CRASH_OR_QUIT", 3*time.Second)
	c.sendBinary([]byte("p"))

	exit := c.waitControl(func(m web.ControlMessage) bool { return m.Type == web.MsgExit }, 5*time.Second)
	if exit.Code == 0 {
		t.Errorf("crashed session exited with %+v, want a non-zero code", exit)
	}
	if strings.Contains(exit.Reason, "gave up") {
		t.Errorf("exit reason %q shows the panic to the browser", exit.Reason)
	}
	select {
	case err := <-endErr:
		if err == nil || !strings.Contains(err.Error(), "crash-or-quit app gave up") {
			t.Errorf("OnSessionEnd error = %v, want one naming the panic", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnSessionEnd was not called")
	}
	waitUntil(t, 5*time.Second, func() bool {
		return strings.Contains(serverLog.String(), "crash-or-quit app gave up")
	}, "the panic did not reach the HTTP server's log")
	waitUntil(t, 3*time.Second, func() bool { return h.ActiveSessions() == 0 }, "session still active")
}
