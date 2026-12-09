package ssh

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/nickheyer/matrix"
	"golang.org/x/crypto/ssh"
)

type stubConnMeta struct {
	user string
}

func (s stubConnMeta) User() string          { return s.user }
func (s stubConnMeta) SessionID() []byte     { return []byte("sess") }
func (s stubConnMeta) ClientVersion() []byte { return []byte("SSH-2.0-test") }
func (s stubConnMeta) ServerVersion() []byte { return []byte("SSH-2.0-matrix") }
func (s stubConnMeta) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1234}
}
func (s stubConnMeta) LocalAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 2222}
}

func TestHostKeyGenerationAndPersistence(t *testing.T) {
	if _, err := LoadOrGenerateHostKey(""); err == nil {
		t.Fatal("expected error for empty host key path")
	}

	dir := t.TempDir()
	keyPath := filepath.Join(dir, "nested", "ssh_host_ed25519_key")

	s1, err := LoadOrGenerateHostKey(keyPath)
	if err != nil {
		t.Fatalf("LoadOrGenerateHostKey initial: %v", err)
	}
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("Stat generated key: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected 0600 key permissions, got %#o", perm)
	}

	s2, err := LoadOrGenerateHostKey(keyPath)
	if err != nil {
		t.Fatalf("LoadOrGenerateHostKey reload: %v", err)
	}
	if !bytes.Equal(s1.PublicKey().Marshal(), s2.PublicKey().Marshal()) {
		t.Fatal("reloaded host key did not match initially generated key")
	}

	// Concurrent creation against a fresh path must yield consistent keys without errors.
	racePath := filepath.Join(dir, "race_key")
	var wg sync.WaitGroup
	signers := make([]ssh.Signer, 4)
	errs := make([]error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			signers[idx], errs[idx] = LoadOrGenerateHostKey(racePath)
		}(i)
	}
	wg.Wait()
	for i, e := range errs {
		if e != nil {
			t.Fatalf("concurrent LoadOrGenerateHostKey[%d]: %v", i, e)
		}
	}
	for i := 1; i < len(signers); i++ {
		if !bytes.Equal(signers[0].PublicKey().Marshal(), signers[i].PublicKey().Marshal()) {
			t.Fatalf("concurrent LoadOrGenerateHostKey produced mismatched signers")
		}
	}

	// Ensure atomic temp files were cleaned up cleanly.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".matrix-ssh-hostkey-") {
			t.Fatalf("leftover temporary host key file: %s", entry.Name())
		}
	}

	// Corrupt PEM returns error.
	badPath := filepath.Join(dir, "bad_key")
	if err := os.WriteFile(badPath, []byte("not a pem"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrGenerateHostKey(badPath); err == nil {
		t.Fatal("expected error for corrupt PEM host key")
	}

	// Non-regular file returns error.
	dirAsKey := filepath.Join(dir, "dir_as_key")
	if err := os.Mkdir(dirAsKey, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrGenerateHostKey(dirAsKey); err == nil {
		t.Fatal("expected error when host key path is a directory")
	}
}

func TestAuthorizedKeysCallback(t *testing.T) {
	k1, err := GenerateEd25519Signer()
	if err != nil {
		t.Fatal(err)
	}
	k2, err := GenerateEd25519Signer()
	if err != nil {
		t.Fatal(err)
	}
	kUnknown, err := GenerateEd25519Signer()
	if err != nil {
		t.Fatal(err)
	}

	k2Line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k2.PublicKey()))) + " alice@laptop\n"
	raw := append([]byte("# header comment\r\n\n"), ssh.MarshalAuthorizedKey(k1.PublicKey())...)
	raw = append(raw, []byte(k2Line)...)
	raw = append(raw, []byte("# trailing comment\n")...)

	cb, err := AuthorizedKeysCallback(raw)
	if err != nil {
		t.Fatalf("AuthorizedKeysCallback: %v", err)
	}

	meta := stubConnMeta{user: "alice"}
	perms, err := cb(meta, k1.PublicKey())
	if err != nil {
		t.Fatalf("expected k1 authorized, got %v", err)
	}
	if perms == nil || perms.Extensions["pubkey-fp"] != ssh.FingerprintSHA256(k1.PublicKey()) {
		t.Fatalf("unexpected permissions for k1: %#v", perms)
	}
	if _, err := cb(meta, k2.PublicKey()); err != nil {
		t.Fatalf("expected k2 authorized, got %v", err)
	}
	if _, err := cb(meta, kUnknown.PublicKey()); err == nil {
		t.Fatal("expected unknown key to be rejected")
	}
	if _, err := cb(meta, nil); err == nil {
		t.Fatal("expected nil key to be rejected")
	}

	pubLine := string(ssh.MarshalAuthorizedKey(k1.PublicKey()))
	for _, opt := range []string{
		"no-pty ",
		`command="/bin/false" `,
		"restrict ",
		`from="10.0.0.0/8" `,
		`environment="FOO=bar" `,
	} {
		if _, err := AuthorizedKeysCallback([]byte(opt + pubLine)); err == nil {
			t.Fatalf("expected error rejecting authorized_keys option %q", opt)
		}
	}

	for _, bad := range [][]byte{
		nil,
		[]byte("# only comment\n"),
		[]byte("ssh-ed25519 invalid-base64\n"),
		[]byte("garbage-single-token\n"),
	} {
		if _, err := AuthorizedKeysCallback(bad); err == nil {
			t.Fatalf("expected error for invalid authorized_keys %q", string(bad))
		}
	}
}

func TestChainMiddlewareSplitCommandAndServerValidation(t *testing.T) {
	var order []string
	base := func(s *Session) (func(*matrix.Ctx) matrix.Node, []matrix.Option) {
		order = append(order, "handler")
		return func(*matrix.Ctx) matrix.Node { return matrix.Text("ok") }, nil
	}
	mw1 := func(next Handler) Handler {
		return func(s *Session) (func(*matrix.Ctx) matrix.Node, []matrix.Option) {
			order = append(order, "mw1-before")
			r, o := next(s)
			order = append(order, "mw1-after")
			return r, o
		}
	}
	mw2 := func(next Handler) Handler {
		return func(s *Session) (func(*matrix.Ctx) matrix.Node, []matrix.Option) {
			order = append(order, "mw2-before")
			r, o := next(s)
			order = append(order, "mw2-after")
			return r, o
		}
	}

	chained := Chain(base, mw1, nil, mw2)
	chained(&Session{})
	wantOrder := []string{"mw1-before", "mw2-before", "handler", "mw2-after", "mw1-after"}
	if !reflect.DeepEqual(order, wantOrder) {
		t.Fatalf("middleware order = %v, want %v", order, wantOrder)
	}

	if UseSession(nil) != nil {
		t.Fatal("expected UseSession(nil) == nil")
	}

	// splitCommand edge cases.
	cases := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"   \t  ", nil},
		{"status", []string{"status"}},
		{`deploy --env prod "my app" 'two words'`, []string{"deploy", "--env", "prod", "my app", "two words"}},
		{`echo hello\ world trail\`, []string{"echo", "hello world", `trail\`}},
	}
	for _, tc := range cases {
		got := splitCommand(tc.in)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("splitCommand(%q) = %#v, want %#v", tc.in, got, tc.want)
		}
	}

	// NewServer validation errors.
	app := StaticHandler(func(*matrix.Ctx) matrix.Node { return matrix.Text("hi") })
	if _, err := NewServer(nil, Config{AutoGenerateHostKey: true, NoClientAuth: true}); err == nil {
		t.Fatal("expected error for nil handler")
	}
	if _, err := NewServer(app, Config{NoClientAuth: true}); err == nil {
		t.Fatal("expected error for missing host key")
	}
	if _, err := NewServer(app, Config{AutoGenerateHostKey: true}); err == nil {
		t.Fatal("expected error for missing auth configuration")
	}

	hostKeyPath := filepath.Join(t.TempDir(), "host_key")
	srv, err := NewServer(app, Config{
		HostKeyPath:  hostKeyPath,
		NoClientAuth: true,
	})
	if err != nil {
		t.Fatalf("NewServer with HostKeyPath: %v", err)
	}
	if srv.cfg.ProbeTimeout != DefaultProbeTimeout {
		t.Fatalf("expected default ProbeTimeout %v, got %v", DefaultProbeTimeout, srv.cfg.ProbeTimeout)
	}
	if err := srv.Serve(nil); err == nil {
		t.Fatal("expected Serve(nil) error")
	}
	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown idle server: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Serve(ln); err != ErrServerClosed {
		t.Fatalf("Serve after Shutdown = %v, want ErrServerClosed", err)
	}
}
