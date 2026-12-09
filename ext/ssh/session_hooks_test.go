package ssh_test

import (
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	matrixssh "github.com/nickheyer/matrix/ext/ssh"
	"golang.org/x/crypto/ssh"
)

// OnSessionStart and OnSessionEnd come in pairs: OnSessionEnd is called exactly once for every
// session OnSessionStart was called for and never for another - also when the Handler returns
// no root component, which OnSessionEnd still reports as the session's error.
func TestSessionHooksArePaired(t *testing.T) {
	type counts struct {
		starts, ends int
		endErr       error
		unpaired     bool
	}
	var mu sync.Mutex
	seen := map[*matrixssh.Session]*counts{}
	ended := make(chan string, 4)

	handler := func(s *matrixssh.Session) (func(*matrix.Ctx) matrix.Node, []matrix.Option) {
		if s.User == "noroot" {
			return nil, nil
		}
		return quitOnQ("HOOKS_APP"), []matrix.Option{matrix.WithoutProbe()}
	}
	srv, addr, _ := startTestServer(t, handler, matrixssh.Config{
		NoClientAuth: true,
		OnSessionStart: func(s *matrixssh.Session) {
			mu.Lock()
			defer mu.Unlock()
			if seen[s] == nil {
				seen[s] = &counts{}
			}
			seen[s].starts++
		},
		OnSessionEnd: func(s *matrixssh.Session, err error) {
			mu.Lock()
			c := seen[s]
			if c == nil {
				c = &counts{unpaired: true}
				seen[s] = c
			}
			c.ends++
			c.endErr = err
			mu.Unlock()
			ended <- s.User
		},
	})

	// The Handler returns no root: the client gets exit status 1.
	noRoot := dialSSH(t, addr, "noroot")
	defer noRoot.Close()
	s1, err := noRoot.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := s1.Shell(); err != nil {
		t.Fatal(err)
	}
	var exitErr *ssh.ExitError
	if err := s1.Wait(); !errors.As(err, &exitErr) || exitErr.ExitStatus() != 1 {
		t.Fatalf("session without a root: Wait = %v, want exit status 1", err)
	}

	// A session that runs and quits.
	ok := dialSSH(t, addr, "ok")
	defer ok.Close()
	s2, err := ok.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	var out syncBuffer
	s2.Stdout = &out
	in, _ := s2.StdinPipe()
	_ = s2.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{})
	if err := s2.Shell(); err != nil {
		t.Fatal(err)
	}
	waitForOutputContains(t, &out, "HOOKS_APP", 3*time.Second)
	_, _ = io.WriteString(in, "q")
	if err := s2.Wait(); err != nil {
		t.Fatalf("session that quit: Wait = %v", err)
	}

	// A session channel that never starts a shell or command is no session: no hook runs.
	s3, err := ok.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	_ = s3.Close()

	for range 2 {
		select {
		case <-ended:
		case <-time.After(3 * time.Second):
			t.Fatal("OnSessionEnd was not called")
		}
	}
	waitForCondition(t, 3*time.Second, "ActiveSessions() == 0", func() bool { return srv.ActiveSessions() == 0 })

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 {
		t.Fatalf("hooks ran for %d sessions, want 2", len(seen))
	}
	for s, c := range seen {
		if c.unpaired || c.starts != 1 || c.ends != 1 {
			t.Errorf("session of %q: OnSessionStart called %d times, OnSessionEnd %d times (end before start: %v), want once each",
				s.User, c.starts, c.ends, c.unpaired)
		}
		switch s.User {
		case "noroot":
			if c.endErr == nil {
				t.Error("OnSessionEnd for the session without a root: err = nil, want the reason")
			}
		case "ok":
			if c.endErr != nil {
				t.Errorf("OnSessionEnd for the session that quit: err = %v, want nil", c.endErr)
			}
		}
	}
}
