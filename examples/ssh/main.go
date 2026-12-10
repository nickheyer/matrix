// Command ssh serves a multi-user lobby over SSH: every connection gets its own Matrix session.
package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/nickheyer/matrix"
	matrixssh "github.com/nickheyer/matrix/ssh"
	"github.com/nickheyer/matrix/style"
	"golang.org/x/crypto/ssh"
)

const defaultAddr = "127.0.0.1:2222"

var logger = log.New(os.Stdout, "", log.Ltime)

func main() {
	addr := flag.String("addr", defaultAddr, "listen address")
	hostKey := flag.String("hostkey", "", "host key file, created if missing (default: new key every start)")
	auth := flag.String("auth", "none", "client auth: none, password, keys")
	password := flag.String("password", "matrix", "password for -auth password")
	keys := flag.String("keys", "", "authorized_keys file for -auth keys (default: ~/.ssh/*.pub)")
	flag.Parse()

	explicitAddr := false
	flag.Visit(func(f *flag.Flag) { explicitAddr = explicitAddr || f.Name == "addr" })

	if err := run(*addr, explicitAddr, *hostKey, *auth, *password, *keys); err != nil {
		fmt.Fprintln(os.Stderr, "ssh-demo:", err)
		os.Exit(1)
	}
}

func run(addr string, explicitAddr bool, hostKey, auth, password, keys string) error {
	h := newHub()
	cfg := matrixssh.Config{
		MaxSessions:    32,
		MaxConnections: 64,
		IdleTimeout:    30 * time.Minute,
		OnSessionStart: h.join,
		OnSessionEnd: func(s *matrixssh.Session, err error) {
			h.leave(s)
			msg := fmt.Sprintf("- %s left, %d online", s.User, len(h.snapshot().peers))
			switch {
			case errors.Is(err, context.Canceled):
				msg += " (closed by server)"
			case err != nil:
				msg += ": " + err.Error()
			}
			logger.Print(msg)
		},
	}
	keyInfo, err := setupHostKey(&cfg, hostKey)
	if err != nil {
		return err
	}
	authInfo, err := setupAuth(&cfg, auth, password, keys)
	if err != nil {
		return err
	}

	app := matrixssh.StaticHandler(func(c *matrix.Ctx) matrix.Node { return matrix.FC(lobby, h) })
	srv, err := matrixssh.NewServer(matrixssh.Chain(app, logSessions(h), pickTheme), cfg)
	if err != nil {
		return err
	}
	h.srv = srv

	ln, err := net.Listen("tcp", addr)
	if err != nil && !explicitAddr {
		// default port busy, take any
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		return err
	}
	printBanner(ln.Addr(), cfg, keyInfo, authInfo, hostKey == "")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()

	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	stop() // second ctrl+c kills

	n := srv.ActiveSessions()
	fmt.Printf("\nstopping, %d session(s) open (ctrl+c again to force)\n", n)
	if n > 0 {
		// let viewers read the notice
		h.announce("server is shutting down")
		time.Sleep(time.Second)
	}
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		return err
	}
	if err := <-served; !errors.Is(err, matrixssh.ErrServerClosed) {
		return err
	}
	fmt.Println("stopped")
	return nil
}

func setupHostKey(cfg *matrixssh.Config, path string) (string, error) {
	if path == "" {
		cfg.AutoGenerateHostKey = true
		return "ed25519, new every start", nil
	}
	signer, err := matrixssh.LoadOrGenerateHostKey(path)
	if err != nil {
		return "", err
	}
	cfg.HostKey = signer
	return path + "  " + ssh.FingerprintSHA256(signer.PublicKey()), nil
}

func setupAuth(cfg *matrixssh.Config, mode, password, keysPath string) (string, error) {
	switch mode {
	case "none":
		cfg.NoClientAuth = true
		return "none, any user name gets in", nil
	case "password":
		if password == "" {
			return "", errors.New("-password must not be empty")
		}
		want := []byte(password)
		cfg.PasswordCallback = func(_ ssh.ConnMetadata, got []byte) (*ssh.Permissions, error) {
			if subtle.ConstantTimeCompare(got, want) == 1 {
				return &ssh.Permissions{Extensions: map[string]string{"auth": "password"}}, nil
			}
			return nil, errors.New("wrong password")
		}
		return fmt.Sprintf("password %q, any user name", password), nil
	case "keys":
		data, from, err := loadKeys(keysPath)
		if err != nil {
			return "", err
		}
		cb, err := matrixssh.AuthorizedKeysCallback(data)
		if err != nil {
			return "", err
		}
		cfg.PublicKeyCallback = cb
		return "public keys from " + from, nil
	default:
		return "", fmt.Errorf("unknown -auth %q (want none, password or keys)", mode)
	}
}

func loadKeys(path string) ([]byte, string, error) {
	if path != "" {
		data, err := os.ReadFile(path)
		return data, path, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, "", err
	}
	files, _ := filepath.Glob(filepath.Join(home, ".ssh", "*.pub"))
	var data bytes.Buffer
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		data.Write(b)
		data.WriteByte('\n')
	}
	if data.Len() == 0 {
		return nil, "", errors.New("no ~/.ssh/*.pub keys found, pass -keys FILE")
	}
	return data.Bytes(), fmt.Sprintf("~/.ssh/*.pub (%d files)", len(files)), nil
}

// log who connects
func logSessions(h *hub) matrixssh.Middleware {
	return func(next matrixssh.Handler) matrixssh.Handler {
		return func(s *matrixssh.Session) (func(*matrix.Ctx) matrix.Node, []matrix.Option) {
			w, ht, _ := s.Terminal.Size()
			termName := s.Term
			if termName == "" {
				termName = "no pty"
			}
			logger.Printf("+ %s from %s, %s %dx%d, %d online", s.User, s.RemoteAddr, termName, w, ht, len(h.snapshot().peers))
			return next(s)
		}
	}
}

// ssh -o SetEnv=THEME=nord picks a theme
func pickTheme(next matrixssh.Handler) matrixssh.Handler {
	return func(s *matrixssh.Session) (func(*matrix.Ctx) matrix.Node, []matrix.Option) {
		root, opts := next(s)
		return root, append(opts,
			matrix.WithTheme(themeFor(s.Env["THEME"])),
			matrix.WithTitle("matrix-ssh · "+s.User),
		)
	}
}

// "rose-pine", "RosePine", "rose pine" all match
func themeFor(name string) *style.Theme {
	squash := strings.NewReplacer(" ", "", "-", "", "_", "")
	want := squash.Replace(strings.ToLower(name))
	for _, t := range style.AllThemes() {
		if squash.Replace(strings.ToLower(t.Name)) == want {
			return t
		}
	}
	return &style.TokyoNight
}

func printBanner(addr net.Addr, cfg matrixssh.Config, keyInfo, authInfo string, ephemeral bool) {
	host, port, _ := net.SplitHostPort(addr.String())
	if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
		host = "localhost"
	}
	cmd := "ssh -p " + port
	if ephemeral {
		cmd += " -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null"
	}
	cmd += " " + host

	var b strings.Builder
	fmt.Fprintf(&b, "matrix-ssh demo on %s\n\n", addr)
	fmt.Fprintf(&b, "  host key  %s\n", keyInfo)
	fmt.Fprintf(&b, "  auth      %s\n", authInfo)
	fmt.Fprintf(&b, "  limits    %d sessions, %d connections, %.0fm idle\n\n", cfg.MaxSessions, cfg.MaxConnections, cfg.IdleTimeout.Minutes())
	fmt.Fprintf(&b, "  connect   %s\n", cmd)
	fmt.Fprintf(&b, "  theme     add -o SetEnv=THEME=nord (rose-pine, matrix-neon, github-light, ...)\n\n")
	fmt.Fprintf(&b, "ctrl+c stops the server\n\n")
	fmt.Print(b.String())
}
