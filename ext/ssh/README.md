# matrix-ssh

Serve [Matrix](../../README.md) terminal applications over SSH using `golang.org/x/crypto/ssh` (`github.com/nickheyer/matrix/ext/ssh`).

## Features

- **`SSHTerminal` backend:** Implements `term.Terminal`, `term.CapabilityProvider`, `term.CapabilityApplier`, `term.AltScreenController`, and `term.ClipboardReader` over an `ssh.Channel`.
- **PTY, env & resize translation:** Processes SSH `pty-req` (initial `TERM`, cell dimensions, and pixel cell metrics `CellWidthPx`/`CellHeightPx`), `env` updates, and non-blocking drop-oldest `window-change` resize events, seeding `term.DetectCapabilitiesFromEnv` with `InSSH: true`.
- **Session context & middleware:** Injects `SessionContext` (`UseSession(c)`) with authenticated `User`, `RemoteAddr`, `LocalAddr`, `PublicKey`, `Permissions`, `Env`, `Term`, `Command` (for `exec`), `Context`, and `Terminal`, plus `Handler`, `StaticHandler`, `Middleware`, and `Chain`.
- **Multi-tenant security defaults:** Disables DevTools and clears `MATRIX_DEVTOOLS_SOCK` per session unless explicitly opted in via `BaseOptions` or per-session options, enforces atomic `MaxSessions` and `MaxConnections` limits, bounds the handshake with `HandshakeTimeout` (default `2m`), supports `IdleTimeout`, and defaults `ProbeTimeout` to `350ms` for SSH WAN latency.
- **Connection limit:** `MaxConnections` counts every connection from accept until it closes, including connections still in the handshake and authenticated connections with no session open. A client over the limit gets an SSH disconnect (`Received disconnect from ...: 12: matrix-ssh: too many connections`) instead of a reset. `ActiveConnections()` reports the current count.
- **Host key & auth helpers:** `GenerateEd25519Signer`, `LoadOrGenerateHostKey` (`0600` OpenSSH PEM persistence), and `AuthorizedKeysCallback`.
- **Clean lifecycle:** Restores terminal modes, emits `exit-status`, closes channels idempotently, cleans up on abrupt disconnects with zero goroutine leaks, and supports graceful `Shutdown(ctx)`. `OnSessionStart` runs before the `Handler`, and `OnSessionEnd` runs exactly once for each started session, with the error that ended it (including a nil root returned by the `Handler`). A session whose application panics ends with exit status 1 and its panic is handed to `OnSessionEnd` (or logged); the server and every other session keep running.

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
			HostKeyPath:    "ssh_host_ed25519_key",
			NoClientAuth:   true,
			MaxSessions:    128,
			MaxConnections: 256,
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

## Demo

[`cmd/ssh-demo`](cmd/ssh-demo) is a multi-user server: each session shows its own metadata, everyone online, and a shared activity feed with chat. With no flags it listens on `127.0.0.1:2222` with a new host key and prints the `ssh` command to connect. Flags: `-addr`, `-hostkey FILE` (persisted host key), `-auth none|password|keys`, `-password`, `-keys FILE`.

```bash
cd ext/ssh
go run ./cmd/ssh-demo
```

## Verification

```bash
cd ext/ssh
go vet ./...
go build ./...
go test -race -count=1 -cover ./...
```
