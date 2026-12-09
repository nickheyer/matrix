package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/nickheyer/matrix"
)

const (
	defaultWSPath       = "/ws"
	defaultPageTitle    = "Matrix"
	defaultAddr         = ":8080"
	defaultPingInterval = 30 * time.Second

	// shutdownForceGrace is how long Shutdown keeps waiting, once its deadline has passed and
	// every remaining session's connection has been dropped, for those sessions to clean up.
	shutdownForceGrace = time.Second
)

// httpIdleTimeout bounds how long [Server] keeps an idle keep-alive connection open waiting
// for its next request.
var httpIdleTimeout = 2 * time.Minute

// httpReadTimeout bounds how long [Server] spends reading one request, body included. It does
// not limit WebSocket sessions: net/http clears the deadline when a connection is hijacked.
var httpReadTimeout = 30 * time.Second

// HandlerFunc creates the root Matrix component and per-session runtime options for
// each incoming WebSocket [Session]. Returning a nil root component declines to launch
// a Matrix runtime and closes the session cleanly.
type HandlerFunc func(sess *Session) (root func(*matrix.Ctx) matrix.Node, opts []matrix.Option)

// StaticHandler wraps a static Matrix root component and optional runtime options
// into a [HandlerFunc] for [NewHandler] and [NewServer].
func StaticHandler(root func(*matrix.Ctx) matrix.Node, opts ...matrix.Option) HandlerFunc {
	cloned := append([]matrix.Option(nil), opts...)
	return func(_ *Session) (func(*matrix.Ctx) matrix.Node, []matrix.Option) {
		return root, cloned
	}
}

// Config configures the HTTP/WebSocket handler and server for matrix-web sessions.
type Config struct {
	// Addr is the TCP address bound by [Server.ListenAndServe] (defaults to ":8080").
	Addr string
	// WSPath is the HTTP path for WebSocket upgrades (defaults to "/ws").
	WSPath string
	// PageTitle sets the HTML <title> rendered in the default host page (defaults to "Matrix").
	PageTitle string
	// AllowedOrigins lists origin host or scheme://host patterns permitted for
	// cross-origin WebSocket upgrades (same-origin is always allowed).
	AllowedOrigins []string
	// InsecureSkipOriginVerify disables WebSocket origin checks when true.
	InsecureSkipOriginVerify bool
	// AllowedHosts lists the host names that a request's Host header may name, for the
	// page, its assets and the WebSocket upgrade alike; any other host gets 403 Forbidden.
	// Matching ignores the port, case and a trailing dot; an entry starting with "."
	// also admits every subdomain of that name, and "*" admits any host.
	// When empty, a request that arrived on a loopback address must name a loopback host
	// (localhost, *.localhost, 127.0.0.0/8 or [::1]), so a DNS-rebinding page cannot reach
	// a server bound to localhost; requests arriving on other addresses are not restricted.
	AllowedHosts []string
	// MaxSessions limits concurrent active WebSocket sessions (<= 0 means unlimited).
	// When saturated, new WebSocket upgrade requests fail with HTTP 503 Service Unavailable.
	MaxSessions int
	// PingInterval sets the RFC 6455 WebSocket ping interval (0 defaults to 30s;
	// negative disables periodic server pings).
	PingInterval time.Duration
	// WriteTimeout bounds individual WebSocket writes (defaults to 5s when <= 0).
	WriteTimeout time.Duration
	// DisableDefaultPage disables serving "/" and "/assets/client.js", returning 404 instead.
	DisableDefaultPage bool
	// DisableProbe skips active startup capability probing for instant initial paint.
	// Call [DefaultConfig] to start with DisableProbe enabled by default.
	DisableProbe bool
	// BaseOptions appends shared Matrix runtime options applied to every session
	// after multi-tenant defaults (WithoutDevTools() and an empty DevToolsSock).
	BaseOptions []matrix.Option
	// OnSessionStart is invoked synchronously before the Matrix runtime starts.
	OnSessionStart func(sess *Session)
	// OnSessionEnd is invoked after the Matrix runtime exits for a session, once the session's
	// connection has been closed and it no longer counts in [Handler.ActiveSessions]. err is
	// what the runtime returned, or describes the panic that crashed it (the browser is then
	// sent a non-zero exit code, and the panic continues to the HTTP server once
	// OnSessionEnd has returned).
	OnSessionEnd func(sess *Session, err error)
}

// DefaultConfig returns a production-ready [Config] with instant-paint defaults
// (WSPath "/ws", PageTitle "Matrix", DisableProbe true, 30s PingInterval, 5s WriteTimeout).
func DefaultConfig() Config {
	return Config{
		Addr:         defaultAddr,
		WSPath:       defaultWSPath,
		PageTitle:    defaultPageTitle,
		PingInterval: defaultPingInterval,
		WriteTimeout: defaultWriteTimeout,
		DisableProbe: true,
	}
}

type pageTemplateData struct {
	PageTitle string
	WSPath    string
}

// Handler serves the embedded xterm.js host page, client JavaScript bundle, and
// WebSocket upgrades bridging browser terminals to Matrix applications.
type Handler struct {
	fn       HandlerFunc
	cfg      Config
	wsPath   string
	pageHTML []byte // rendered once: it depends on nothing but the configuration
	clientJS []byte
	hosts    hostMatcher

	baseCtx    context.Context
	baseCancel context.CancelFunc

	mu          sync.Mutex
	closing     bool
	aborted     bool
	terminals   map[*WebTerminal]struct{}
	activeCount int
	active      atomic.Int64
	wg          sync.WaitGroup
}

// NewHandler constructs an [http.Handler] serving Matrix TUI sessions using fn and cfg.
func NewHandler(fn HandlerFunc, cfg Config) (*Handler, error) {
	if fn == nil {
		return nil, errors.New("web: handler func must not be nil")
	}

	wsPath := strings.TrimSpace(cfg.WSPath)
	if wsPath == "" {
		wsPath = defaultWSPath
	}
	if !strings.HasPrefix(wsPath, "/") {
		wsPath = "/" + wsPath
	}
	cfg.WSPath = wsPath

	if cfg.PageTitle == "" {
		cfg.PageTitle = defaultPageTitle
	}
	if cfg.PingInterval == 0 {
		cfg.PingInterval = defaultPingInterval
	}
	if cfg.WriteTimeout <= 0 {
		cfg.WriteTimeout = defaultWriteTimeout
	}
	if len(cfg.AllowedOrigins) > 0 {
		cp := make([]string, len(cfg.AllowedOrigins))
		copy(cp, cfg.AllowedOrigins)
		cfg.AllowedOrigins = cp
	}
	hosts, err := newHostMatcher(cfg.AllowedHosts)
	if err != nil {
		return nil, err
	}
	cfg.AllowedHosts = append([]string(nil), cfg.AllowedHosts...)
	if cfg.BaseOptions != nil {
		cp := make([]matrix.Option, len(cfg.BaseOptions))
		copy(cp, cfg.BaseOptions)
		cfg.BaseOptions = cp
	}

	tmplBytes, err := embeddedAssets.ReadFile("assets/index.html")
	if err != nil {
		return nil, err
	}
	pageTmpl, err := template.New("index.html").Parse(string(tmplBytes))
	if err != nil {
		return nil, err
	}
	var page bytes.Buffer
	if err := pageTmpl.Execute(&page, pageTemplateData{PageTitle: cfg.PageTitle, WSPath: wsPath}); err != nil {
		return nil, err
	}
	clientJS, err := embeddedAssets.ReadFile("assets/client.js")
	if err != nil {
		return nil, err
	}

	baseCtx, baseCancel := context.WithCancel(context.Background())
	return &Handler{
		fn:         fn,
		cfg:        cfg,
		wsPath:     wsPath,
		pageHTML:   page.Bytes(),
		clientJS:   clientJS,
		baseCtx:    baseCtx,
		baseCancel: baseCancel,
		terminals:  make(map[*WebTerminal]struct{}),
		hosts:      hosts,
	}, nil
}

// ServeHTTP dispatches HTTP requests for the WebSocket endpoint, embedded xterm.js
// host page ("/"), and embedded client script ("/assets/client.js").
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.hosts.allows(r) {
		http.Error(w, http.StatusText(http.StatusForbidden)+": host not allowed", http.StatusForbidden)
		return
	}
	if r.URL.Path == h.wsPath {
		if h.wsPath != "/" || h.cfg.DisableDefaultPage || isWebSocketUpgrade(r) {
			h.serveWS(w, r)
			return
		}
	}

	if h.cfg.DisableDefaultPage {
		http.NotFound(w, r)
		return
	}

	switch r.URL.Path {
	case "/", "":
		h.serveIndex(w, r)
	case "/assets/client.js":
		h.serveClientJS(w, r)
	default:
		http.NotFound(w, r)
	}
}

func isWebSocketUpgrade(r *http.Request) bool {
	for _, v := range r.Header.Values("Upgrade") {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), "websocket") {
				return true
			}
		}
	}
	return false
}

func (h *Handler) serveIndex(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(h.pageHTML)
	}
}

func (h *Handler) serveClientJS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(h.clientJS)
	}
}

func (h *Handler) tryAcquireSession() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		return false
	}
	if h.cfg.MaxSessions > 0 && h.activeCount >= h.cfg.MaxSessions {
		return false
	}
	h.activeCount++
	h.active.Add(1)
	h.wg.Add(1)
	return true
}

// endActive stops counting a session as active. Shutdown keeps waiting for it (h.wg) until
// its OnSessionEnd has returned.
func (h *Handler) endActive() {
	h.mu.Lock()
	h.activeCount--
	h.mu.Unlock()
	h.active.Add(-1)
}

func (h *Handler) serveWS(w http.ResponseWriter, r *http.Request) {
	if !h.tryAcquireSession() {
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	defer h.wg.Done()
	counted := true
	endActive := func() {
		if counted {
			counted = false
			h.endActive()
		}
	}
	defer endActive()

	acceptOpts := &websocket.AcceptOptions{
		InsecureSkipVerify: h.cfg.InsecureSkipOriginVerify,
		OriginPatterns:     h.cfg.AllowedOrigins,
	}
	conn, err := websocket.Accept(w, r, acceptOpts)
	if err != nil {
		return
	}

	sessionCtx, sessionCancel := context.WithCancel(h.baseCtx)
	defer sessionCancel()

	wt, err := NewWebTerminal(conn, WebTerminalConfig{
		WriteTimeout: h.cfg.WriteTimeout,
	})
	if err != nil {
		_ = conn.CloseNow()
		return
	}
	h.trackTerminal(wt)
	// The session is over once its connection is closed: from then on it no longer counts as
	// active, and only then does OnSessionEnd run.
	endSession := func() {
		_ = wt.Close()
		h.untrackTerminal(wt)
		endActive()
	}
	defer endSession()

	sess := &Session{
		Request:    r,
		RemoteAddr: r.RemoteAddr,
		Path:       r.URL.Path,
		Query:      cloneQueryValues(r.URL.Query()),
		Header:     r.Header.Clone(),
		Context:    sessionCtx,
		Terminal:   wt,
	}

	root, sessionOpts := h.fn(sess)
	if root == nil {
		_ = wt.SendExit(0, "no root component")
		return
	}

	if h.cfg.OnSessionStart != nil {
		h.cfg.OnSessionStart(sess)
	}

	crash, runErr := h.runSession(sessionCtx, sess, wt, conn, root, sessionOpts)
	if crash != nil {
		_ = wt.SendExit(1, "session crashed")
	}
	endSession()
	if h.cfg.OnSessionEnd != nil {
		h.cfg.OnSessionEnd(sess, runErr)
	}
	if crash != nil {
		panic(crash) // on to net/http, which recovers and logs it
	}
}

// runSession runs the Matrix runtime of a session until it ends. A panic out of the runtime
// (an error the application does not catch) ends the session as well: it is returned as crash,
// together with an error describing it.
func (h *Handler) runSession(ctx context.Context, sess *Session, wt *WebTerminal, conn *websocket.Conn,
	root func(*matrix.Ctx) matrix.Node, sessionOpts []matrix.Option) (crash any, runErr error) {
	defer func() {
		if p := recover(); p != nil {
			crash = p
			if err, ok := p.(error); ok {
				runErr = fmt.Errorf("web: session crashed: %w", err)
			} else {
				runErr = fmt.Errorf("web: session crashed: %v", p)
			}
		}
	}()

	opts := h.buildEngineOptions(wt, sessionOpts)
	eng, err := matrix.NewEngine(wrapSessionRoot(sess, root), opts)
	if err != nil {
		_ = wt.SendExit(1, err.Error())
		return nil, err
	}

	if h.cfg.PingInterval > 0 {
		var pingWG sync.WaitGroup
		pingCtx, pingCancel := context.WithCancel(ctx)
		defer func() {
			pingCancel()
			pingWG.Wait()
		}()
		pingWG.Add(1)
		go func() {
			defer pingWG.Done()
			ticker := time.NewTicker(h.cfg.PingInterval)
			defer ticker.Stop()
			for {
				select {
				case <-pingCtx.Done():
					return
				case <-ticker.C:
					pCtx, pCancel := context.WithTimeout(pingCtx, h.cfg.WriteTimeout)
					err := conn.Ping(pCtx)
					pCancel()
					if err != nil {
						_ = wt.Close()
						return
					}
				}
			}
		}()
	}

	return nil, eng.RunContext(ctx)
}

func (h *Handler) buildEngineOptions(wt *WebTerminal, sessionOpts []matrix.Option) matrix.Options {
	o := matrix.DefaultOptions()
	for _, fn := range defaultBaseOptions() {
		fn(&o)
	}
	for _, fn := range h.cfg.BaseOptions {
		if fn != nil {
			fn(&o)
		}
	}
	if h.cfg.DisableProbe {
		o.DisableProbe = true
	}
	for _, fn := range sessionOpts {
		if fn != nil {
			fn(&o)
		}
	}
	o.Terminal = wt
	return o
}

func defaultBaseOptions() []matrix.Option {
	return []matrix.Option{
		matrix.WithoutDevTools(),
		func(o *matrix.Options) {
			o.DevToolsSock = ""
		},
	}
}

type sessionRootProps struct {
	sess *Session
	root func(*matrix.Ctx) matrix.Node
}

func sessionRootShell(_ *matrix.Ctx, p sessionRootProps) matrix.Node {
	if p.root == nil {
		return matrix.Provider(SessionContext, p.sess)
	}
	return matrix.Provider(SessionContext, p.sess, matrix.FC0(p.root))
}

func wrapSessionRoot(sess *Session, root func(*matrix.Ctx) matrix.Node) func(*matrix.Ctx) matrix.Node {
	return func(_ *matrix.Ctx) matrix.Node {
		return matrix.FC(sessionRootShell, sessionRootProps{
			sess: sess,
			root: root,
		})
	}
}

// trackTerminal registers a live session terminal so Shutdown can drop its connection once its
// deadline has passed. A terminal that arrives after that point is dropped right away.
func (h *Handler) trackTerminal(wt *WebTerminal) {
	h.mu.Lock()
	h.terminals[wt] = struct{}{}
	aborted := h.aborted
	h.mu.Unlock()
	if aborted {
		wt.abort()
	}
}

func (h *Handler) untrackTerminal(wt *WebTerminal) {
	h.mu.Lock()
	delete(h.terminals, wt)
	h.mu.Unlock()
}

// ActiveSessions returns the number of currently connected WebSocket sessions.
func (h *Handler) ActiveSessions() int {
	return int(h.active.Load())
}

// Shutdown rejects new WebSocket upgrades, cancels all active sessions, and waits
// until all sessions clean up or ctx expires. Once ctx expires the connection of
// every remaining session is dropped, and Shutdown returns ctx.Err() after giving
// those sessions at most one more second to clean up.
func (h *Handler) Shutdown(ctx context.Context) error {
	h.mu.Lock()
	h.closing = true
	h.mu.Unlock()

	h.baseCancel()

	done := make(chan struct{})
	go func() {
		h.wg.Wait()
		close(done)
	}()

	if ctx == nil {
		<-done
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
	}

	// A session that has not reacted to its cancelled context (application code that keeps
	// reading the terminal or blocks) would otherwise stay connected after Shutdown has
	// returned. Dropping the connection ends its input and fails its writes.
	h.mu.Lock()
	h.aborted = true
	terminals := make([]*WebTerminal, 0, len(h.terminals))
	for wt := range h.terminals {
		terminals = append(terminals, wt)
	}
	h.mu.Unlock()
	for _, wt := range terminals {
		wt.abort()
	}

	grace := time.NewTimer(shutdownForceGrace)
	defer grace.Stop()
	select {
	case <-done:
	case <-grace.C:
	}
	return ctx.Err()
}

// Server wraps an [http.Server] and [Handler] with lifecycle management for active
// Matrix WebSocket sessions.
type Server struct {
	cfg        Config
	handler    *Handler
	httpServer *http.Server
}

// NewServer constructs a [Server] backed by a [Handler] for fn and cfg.
func NewServer(fn HandlerFunc, cfg Config) (*Server, error) {
	handler, err := NewHandler(fn, cfg)
	if err != nil {
		return nil, err
	}
	addr := cfg.Addr
	if addr == "" {
		addr = defaultAddr
	}
	return &Server{
		cfg:     cfg,
		handler: handler,
		httpServer: &http.Server{
			Addr:              addr,
			Handler:           handler,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       httpReadTimeout,
			IdleTimeout:       httpIdleTimeout,
		},
	}, nil
}

// Handler returns the underlying HTTP/WebSocket [Handler].
func (s *Server) Handler() *Handler {
	return s.handler
}

// Addr returns the configured HTTP listen address.
func (s *Server) Addr() string {
	return s.httpServer.Addr
}

// ListenAndServe listens on [Server.Addr] and serves Matrix web sessions until
// [Server.Shutdown] is called or a fatal listener error occurs.
func (s *Server) ListenAndServe() error {
	return s.httpServer.ListenAndServe()
}

// Serve accepts incoming connections on ln and serves Matrix web sessions until
// [Server.Shutdown] is called or ln fails.
func (s *Server) Serve(ln net.Listener) error {
	if ln == nil {
		return errors.New("web: listener must not be nil")
	}
	return s.httpServer.Serve(ln)
}

// Shutdown gracefully stops the HTTP listener and terminates all active WebSocket
// sessions, waiting up to ctx's deadline for cleanup completion.
func (s *Server) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	// Sessions are told to stop right away: a slow HTTP request that keeps the HTTP side
	// draining must not hold up their graceful shutdown until the deadline has passed.
	wsErrCh := make(chan error, 1)
	go func() { wsErrCh <- s.handler.Shutdown(ctx) }()
	httpErr := s.httpServer.Shutdown(ctx)
	return errors.Join(httpErr, <-wsErrCh)
}

// ActiveSessions returns the number of currently active WebSocket sessions.
func (s *Server) ActiveSessions() int {
	return s.handler.ActiveSessions()
}
