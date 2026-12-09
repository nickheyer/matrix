package web

import (
	"context"
	"embed"
	"net/http"
	"net/url"

	"github.com/nickheyer/matrix"
)

//go:embed assets/*
var embeddedAssets embed.FS

// Session holds HTTP upgrade metadata and terminal handles for a connected web client.
type Session struct {
	// Request is the original HTTP upgrade request. Use Context rather than
	// Request.Context() for lifetime cancellation after the WebSocket upgrade.
	Request *http.Request
	// RemoteAddr is the network address of the connecting client.
	RemoteAddr string
	// Path is the URL path requested during the WebSocket handshake.
	Path string
	// Query contains parsed URL query parameters from the upgrade request.
	Query url.Values
	// Header contains a cloned copy of the HTTP upgrade request headers.
	Header http.Header
	// Context is canceled when the session ends or the server shuts down.
	Context context.Context
	// Terminal is the WebSocket-backed terminal backend for this session.
	Terminal *WebTerminal
}

// SessionContext provides the active [*Session] to Matrix components running inside
// a web session.
var SessionContext = matrix.NewContext[*Session]("matrix-web.Session", nil)

// UseSession returns the active [*Session] from [SessionContext], or nil when
// called outside a matrix-web session.
func UseSession(c *matrix.Ctx) *Session {
	if c == nil {
		return nil
	}
	return matrix.UseContext(c, SessionContext)
}

func cloneQueryValues(q url.Values) url.Values {
	if q == nil {
		return nil
	}
	out := make(url.Values, len(q))
	for k, vs := range q {
		cp := make([]string, len(vs))
		copy(cp, vs)
		out[k] = cp
	}
	return out
}
