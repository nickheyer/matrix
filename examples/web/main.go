// Command web serves a multi-user lobby to browsers over WebSocket and xterm.js.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/web"
)

const defaultAddr = "127.0.0.1:8080"

var logger = log.New(os.Stdout, "", log.Ltime)

func main() {
	addr := flag.String("addr", defaultAddr, "listen address, e.g. :8080 to serve your network")
	flag.Parse()

	explicitAddr := false
	flag.Visit(func(f *flag.Flag) { explicitAddr = explicitAddr || f.Name == "addr" })

	if err := run(*addr, explicitAddr); err != nil {
		fmt.Fprintln(os.Stderr, "web-demo:", err)
		os.Exit(1)
	}
}

func run(addr string, explicitAddr bool) error {
	h := newHub()
	cfg := web.DefaultConfig()
	cfg.PageTitle = "matrix-web demo"
	cfg.MaxSessions = 64
	cfg.OnSessionStart = func(s *web.Session) {
		name := h.join(s)
		logger.Printf("+ %s from %s, %d online", name, s.RemoteAddr, h.online())
	}
	cfg.OnSessionEnd = func(s *web.Session, err error) {
		name := h.leave(s)
		msg := fmt.Sprintf("- %s left, %d online", name, h.online())
		if err != nil && !errors.Is(err, context.Canceled) {
			msg += ": " + err.Error()
		}
		logger.Print(msg)
	}

	srv, err := web.NewServer(func(*web.Session) (func(*matrix.Ctx) matrix.Node, []matrix.Option) {
		root := func(*matrix.Ctx) matrix.Node { return matrix.FC(lobby, h) }
		return root, []matrix.Option{matrix.WithAutoTheme(&style.TokyoNight, &style.GitHubLight)}
	}, cfg)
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
	printBanner(ln.Addr())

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

	fmt.Printf("\nstopping, %d session(s) open (ctrl+c again to force)\n", srv.ActiveSessions())
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		return err
	}
	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	fmt.Println("stopped")
	return nil
}

func printBanner(addr net.Addr) {
	host, port, _ := net.SplitHostPort(addr.String())
	if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() || ip.IsLoopback() {
		host = "localhost"
	}
	base := "http://" + net.JoinHostPort(host, port) + "/"
	as := base + "?" + url.Values{"user": {"alice"}}.Encode()

	fmt.Printf("matrix-web demo on %s\n\n", addr)
	fmt.Printf("  open      %s\n", base)
	fmt.Printf("  as alice  %s\n\n", as)
	fmt.Printf("open it in two tabs, they see each other\n")
	fmt.Printf("ctrl+c stops the server\n\n")
}
