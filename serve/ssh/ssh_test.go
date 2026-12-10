package ssh_test

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	matrixssh "github.com/nickheyer/matrix/serve/ssh"
	"golang.org/x/crypto/ssh"
)

var ansiRegexp = regexp.MustCompile(`\x1b\[[0-9;?<>]*[a-zA-Z]|\x1b\][^\x07]*\x07|\x1b_[^\x1b]*\x1b\\|\x1bP[^\x1b]*\x1b\\`)

func stripANSI(s string) string {
	return ansiRegexp.ReplaceAllString(s, "")
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func waitForCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out after %v waiting for %s", timeout, desc)
}

func waitForOutputContains(t *testing.T, buf *syncBuffer, want string, timeout time.Duration) {
	t.Helper()
	waitForCondition(t, timeout, fmt.Sprintf("output containing %q", want), func() bool {
		raw := buf.String()
		return strings.Contains(raw, want) || strings.Contains(stripANSI(raw), want)
	})
}

func startTestServer(t *testing.T, handler matrixssh.Handler, cfg matrixssh.Config) (*matrixssh.Server, string, <-chan error) {
	t.Helper()
	if cfg.HostKey == nil && cfg.HostKeyPath == "" {
		cfg.AutoGenerateHostKey = true
	}
	if cfg.ProbeTimeout == 0 {
		cfg.ProbeTimeout = 20 * time.Millisecond
	}
	srv, err := matrixssh.NewServer(handler, cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	errCh := make(chan error, 1)
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		errCh <- srv.Serve(ln)
	}()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		<-doneCh
	})
	return srv, ln.Addr().String(), errCh
}

func dialSSH(t *testing.T, addr, user string, auth ...ssh.AuthMethod) *ssh.Client {
	t.Helper()
	client, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
		User:            user,
		Auth:            auth,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         3 * time.Second,
	})
	if err != nil {
		t.Fatalf("ssh.Dial(%s): %v", addr, err)
	}
	return client
}
