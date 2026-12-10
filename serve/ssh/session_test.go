package ssh_test

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	matrixssh "github.com/nickheyer/matrix/serve/ssh"
	"golang.org/x/crypto/ssh"
)

// crashOnX renders marker and panics while rendering once "x" has been typed; "q" quits.
func crashOnX(marker string) func(*matrix.Ctx) matrix.Node {
	return func(c *matrix.Ctx) matrix.Node {
		app := matrix.UseApp(c)
		crash, setCrash := matrix.UseState(c, false)
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			switch ev.Rune {
			case 'x':
				setCrash(true)
			case 'q':
				app.Quit()
			}
		})
		if crash {
			panic("session app gave up")
		}
		return matrix.Text(marker)
	}
}

// A session whose application panics is that session's failure, not the server's: it used to
// take the whole process down, every other user's session with it. The crashed session ends
// with exit status 1, OnSessionEnd is told why, and the server goes on serving - the sessions
// that are open and those that come after.
func TestSessionCrashEndsOnlyThatSession(t *testing.T) {
	ended := make(chan error, 4)
	handler := func(*matrixssh.Session) (func(*matrix.Ctx) matrix.Node, []matrix.Option) {
		return crashOnX("CRASH_APP"), []matrix.Option{matrix.WithoutProbe()}
	}
	srv, addr, _ := startTestServer(t, handler, matrixssh.Config{
		NoClientAuth: true,
		OnSessionEnd: func(_ *matrixssh.Session, err error) { ended <- err },
	})

	open := func(user string) (*ssh.Session, io.Writer, *syncBuffer) {
		t.Helper()
		client := dialSSH(t, addr, user)
		t.Cleanup(func() { _ = client.Close() })
		s, err := client.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		var out syncBuffer
		s.Stdout = &out
		in, _ := s.StdinPipe()
		_ = s.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{})
		if err := s.Shell(); err != nil {
			t.Fatal(err)
		}
		waitForOutputContains(t, &out, "CRASH_APP", 3*time.Second)
		return s, in, &out
	}

	bystander, bystanderIn, _ := open("bystander")
	crasher, crasherIn, crasherOut := open("crasher")

	_, _ = io.WriteString(crasherIn, "x")
	var exitErr *ssh.ExitError
	if err := crasher.Wait(); !errors.As(err, &exitErr) || exitErr.ExitStatus() != 1 {
		t.Fatalf("crashed session: Wait = %v, want exit status 1", err)
	}
	select {
	case err := <-ended:
		if err == nil || !strings.Contains(err.Error(), "session app gave up") {
			t.Fatalf("OnSessionEnd error = %v, want one naming the panic", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("OnSessionEnd was not called for the crashed session")
	}
	if strings.Contains(crasherOut.String(), "gave up") {
		t.Fatalf("the panic was shown to the client: %q", crasherOut.String())
	}

	// The session that was open still works, and so does one opened afterwards.
	_, _ = io.WriteString(bystanderIn, "q")
	if err := bystander.Wait(); err != nil {
		t.Fatalf("the other open session: Wait = %v", err)
	}
	later, laterIn, _ := open("later")
	_, _ = io.WriteString(laterIn, "q")
	if err := later.Wait(); err != nil {
		t.Fatalf("a session opened after the crash: Wait = %v", err)
	}
	waitForCondition(t, 3*time.Second, "ActiveSessions() == 0", func() bool { return srv.ActiveSessions() == 0 })
}
