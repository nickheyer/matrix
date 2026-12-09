package web_test

import (
	"errors"
	"io"
	"log"
	"net"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/web"
	"github.com/nickheyer/matrix/term"
)

// crashOrQuitApp quits on "q" and panics while rendering after "p".
func crashOrQuitApp(c *matrix.Ctx) matrix.Node {
	app := matrix.UseApp(c)
	crashed, setCrashed := matrix.UseState(c, false)
	matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
		if ev.Key != term.KeyRune {
			return
		}
		switch ev.Rune {
		case 'q':
			app.Quit()
		case 'p':
			setCrashed(true)
		}
	})
	if crashed {
		panic("crash-or-quit app gave up")
	}
	return matrix.Text("CRASH_OR_QUIT")
}

// OnSessionEnd runs once the session is over: its connection has been closed (the browser has
// been told) and it no longer counts in ActiveSessions - whether the application quit or
// crashed. A hook that reports the new session count, or that takes its time, must not see
// or hold up a session that has ended.
func TestOnSessionEndRunsAfterTheSessionIsClosed(t *testing.T) {
	for _, tc := range []struct{ name, key string }{{"quit", "q"}, {"crash", "p"}} {
		t.Run(tc.name, func(t *testing.T) {
			type endState struct {
				active   int
				writeErr error
			}
			var h *web.Handler
			ended := make(chan endState, 1)
			cfg := web.DefaultConfig()
			cfg.PingInterval = -1
			cfg.OnSessionEnd = func(s *web.Session, _ error) {
				_, err := s.Terminal.Write([]byte("after the end"))
				ended <- endState{active: h.ActiveSessions(), writeErr: err}
			}
			var err error
			h, err = web.NewHandler(web.StaticHandler(crashOrQuitApp), cfg)
			if err != nil {
				t.Fatal(err)
			}
			ts := httptest.NewUnstartedServer(h)
			ts.Config.ErrorLog = log.New(io.Discard, "", 0) // the crash is logged by net/http
			ts.Start()
			defer ts.Close()

			c, _, err := dialTestClient(t, wsURLFor(ts.URL, "/ws"), nil)
			if err != nil {
				t.Fatal(err)
			}
			c.waitOutputContains("CRASH_OR_QUIT", 3*time.Second)
			c.sendBinary([]byte(tc.key))

			select {
			case st := <-ended:
				if !errors.Is(st.writeErr, net.ErrClosed) {
					t.Errorf("Write in OnSessionEnd = %v, want net.ErrClosed: the connection was still open", st.writeErr)
				}
				if st.active != 0 {
					t.Errorf("ActiveSessions in OnSessionEnd = %d, want 0", st.active)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("OnSessionEnd was not called")
			}
		})
	}
}
