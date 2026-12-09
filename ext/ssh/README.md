# matrix-ssh

Serve [Matrix](../../README.md) terminal applications over SSH using `golang.org/x/crypto/ssh` (`github.com/nickheyer/matrix/ext/ssh`).

## Features

- **`SSHTerminal` backend:** Implements `term.Terminal`, `term.CapabilityProvider`, `term.CapabilityApplier`, `term.AltScreenController`, and `term.ClipboardReader` over an `ssh.Channel`.
- **PTY, env & resize translation:** Processes SSH `pty-req` (initial `TERM`, cell dimensions, and pixel cell metrics `CellWidthPx`/`CellHeightPx`), `env` updates, and non-blocking drop-oldest `window-change` resize events, seeding `term.DetectCapabilitiesFromEnv` with `InSSH: true`.
- **Session context & middleware:** Injects `SessionContext` (`UseSession(c)`) with authenticated `User`, `RemoteAddr`, `LocalAddr`, `PublicKey`, `Permissions`, `Env`, `Term`, `Command` (for `exec`), `Context`, and `Terminal`, plus `Handler`, `StaticHandler`, `Middleware`, and `Chain`.
- **Multi-tenant security defaults:** Disables DevTools and clears `MATRIX_DEVTOOLS_SOCK` per session unless explicitly opted in via `BaseOptions` or per-session options, enforces atomic `MaxSessions` limits, supports `IdleTimeout`, and defaults `ProbeTimeout` to `350ms` for SSH WAN latency.
- **Host key & auth helpers:** `GenerateEd25519Signer`, `LoadOrGenerateHostKey` (`0600` OpenSSH PEM persistence), and `AuthorizedKeysCallback`.
- **Clean lifecycle:** Restores terminal modes, emits `exit-status`, closes channels idempotently, cleans up on abrupt disconnects with zero goroutine leaks, and supports graceful `Shutdown(ctx)`.

## Quick Start

```go
package main

import (
	"context"
	"errors"
	"log"
	"os/signal"
	"syscall"
	"time"

	"github.com/nickheyer/matrix"
	matrixssh "github.com/nickheyer/matrix/ext/ssh"
)

func App(c *matrix.Ctx) matrix.Node {
	sess := matrixssh.UseSession(c)
	app := matrix.UseApp(c)

	matrix.UseKey(c, func(e *matrix.SyntheticKeyEvent) {
		if e.Matches("q") {
			app.Quit()
		}
	})

	user := "guest"
	if sess != nil {
		user = sess.User
	}
	return matrix.Text("Hello over SSH, " + user + " (press q to quit)")
}

func main() {
	srv, err := matrixssh.NewServer(
		matrixssh.StaticHandler(App),
		matrixssh.Config{
			Addr:         ":2222",
			HostKeyPath:  "ssh_host_ed25519_key",
			NoClientAuth: true,
			MaxSessions:  128,
		},
	)
	if err != nil {
		log.Fatal(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, matrixssh.ErrServerClosed) {
		log.Fatal(err)
	}
}
```

## Verification

```bash
cd ext/ssh
go vet ./...
go build ./...
go test -race -count=1 -cover ./...
```
