# matrix-web

Run any [Matrix](../../README.md) TUI application in a browser over WebSockets and xterm.js (`github.com/nickheyer/matrix/ext/web`).

## Features

- **Drop-in HTTP + WebSocket Host:** Embedded `html/template`-rendered xterm.js page (`/`) and client script (`/assets/client.js`) with `@xterm/xterm`, `@xterm/addon-fit`, `@xterm/addon-web-links`, and `@xterm/addon-unicode11`.
- **Zero-Friction Matrix Integration:** Implements `term.Terminal`, `term.CapabilityProvider`, `term.CapabilityApplier`, `term.AltScreenController`, and `term.ClipboardReader` via `WebTerminal`.
- **Live Browser Sync:**
  - `ResizeObserver` + `FitAddon` automatically sync viewport columns, rows, and CSS cell pixel geometry (`UseWindowSize`).
  - `matchMedia('(prefers-color-scheme: dark)')` injects DEC Mode 2031 sequences (`\x1b[?997;1n` / `\x1b[?997;2n`) so `matrix.WithAutoTheme(...)` switches light/dark themes dynamically.
  - `UseApp(c).SetTitle(...)` updates `document.title`; `UseClipboard(c).Copy(...)` syncs to `navigator.clipboard.writeText`; clean session exit UI with reconnect button.
- **Per-Session Request Context:** `web.UseSession(c)` exposes HTTP upgrade metadata (`Path`, `Query`, `Header`, `RemoteAddr`, `Context`, `Terminal`) to any component in the tree.
- **Production Controls:** Strict WebSocket origin validation (`AllowedOrigins` / `InsecureSkipOriginVerify`), `MaxSessions` HTTP 503 backpressure, `WriteTimeout`, `PingInterval`, `DisableDefaultPage`, `OnSessionStart` / `OnSessionEnd`, and graceful `Shutdown(ctx)`.
- **Host Validation (DNS rebinding):** With `AllowedHosts` set, every request (page, assets, WebSocket) must name one of those hosts in its `Host` header (port ignored; `.example.com` admits subdomains, `*` admits any) or gets 403. Without it, requests arriving on a loopback address must name `localhost`, `*.localhost`, `127.0.0.0/8` or `[::1]`, so a rebinding page cannot reach a server bound to localhost; set `AllowedHosts` when a reverse proxy on the same machine forwards other names.

## Wire Protocol

- **Binary WebSocket frames:**
  - Server -> Client: raw ANSI/UTF-8 terminal output bytes.
  - Client -> Server: raw terminal keystroke, mouse, paste, and escape input bytes.
- **Text WebSocket frames (JSON `ControlMessage`):**
  - `resize`: `{"type":"resize","cols":120,"rows":40,"cellWidth":9,"cellHeight":18}`
  - `theme`: `{"type":"theme","dark":true}`
  - `clipboard`: `{"type":"clipboard","text":"..."}`
  - `title`: `{"type":"title","title":"..."}`
  - `ping` / `pong`: `{"type":"ping"}` / `{"type":"pong"}`
  - `exit`: `{"type":"exit","code":0,"reason":"session closed"}`

## Quick Start

```go
package main

import (
	"fmt"
	"log"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/web"
)

func App(c *matrix.Ctx) matrix.Node {
	sess := web.UseSession(c)
	size := matrix.UseWindowSize(c)
	user := "guest"
	if sess != nil && sess.Query.Get("user") != "" {
		user = sess.Query.Get("user")
	}
	return matrix.Col(
		matrix.HostProps{},
		matrix.Text("Hello, "+user),
		matrix.Text(fmt.Sprintf("Viewport: %dx%d", size.W, size.H)),
	)
}

func main() {
	cfg := web.DefaultConfig()
	cfg.Addr = ":8080"
	cfg.PageTitle = "Matrix Web Demo"

	srv, err := web.NewServer(
		web.StaticHandler(App, matrix.WithAutoTheme(nil, nil)),
		cfg,
	)
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(srv.ListenAndServe())
}
```

## Demo

[`cmd/web-demo`](cmd/web-demo) is a small multi-user lobby: it greets `?user=`, shows the live window size, follows the browser's light/dark preference, sets the tab title, copies an invite link to the clipboard, and lists everyone online. Open it in two tabs.

```bash
cd ext/web
go run ./cmd/web-demo                # http://localhost:8080/?user=alice
go run ./cmd/web-demo -addr :8080    # serve your network
```

## Verification

```bash
cd ext/web
go vet ./...
go build ./...
go test -race -count=1 -cover ./...
```
