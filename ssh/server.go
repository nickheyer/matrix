package ssh

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/nickheyer/matrix"
	"golang.org/x/crypto/ssh"
)

// DefaultProbeTimeout bounds active startup terminal capability probing over
// SSH connections where round-trip WAN latency may exceed local TTY defaults.
const DefaultProbeTimeout = 350 * time.Millisecond

// DefaultHandshakeTimeout bounds the SSH handshake, authentication included, when
// [Config.HandshakeTimeout] is zero. It matches OpenSSH's LoginGraceTime.
const DefaultHandshakeTimeout = 2 * time.Minute

const (
	// serverIdent is the identification string the server sends (RFC 4253 section 4.2), in a
	// handshake and when turning a connection away alike.
	serverIdent = "SSH-2.0-Go"

	// maxIdleTeardownGrace caps how long a session ended by IdleTimeout may take to wind
	// down (deliver its last output and have the client acknowledge the channel close) before
	// its connection is closed.
	maxIdleTeardownGrace = 10 * time.Second

	// shutdownForceGrace is how long Shutdown keeps waiting, once its deadline has passed and
	// every connection has been closed, for the sessions that this unblocked to clean up.
	shutdownForceGrace = time.Second

	// Backoff bounds for transient Accept errors such as running out of file descriptors.
	minAcceptBackoff = 5 * time.Millisecond
	maxAcceptBackoff = time.Second

	// A connection over MaxConnections is given rejectLinger to take its disconnect message and
	// hang up, and up to maxRejectDrain bytes of its input are read meanwhile. At most
	// maxRejecting connections are turned away like this concurrently; past that a connection
	// is closed outright, so a flood of connections cannot hold resources through rejections.
	rejectLinger   = 2 * time.Second
	maxRejectDrain = 16 << 10
	maxRejecting   = 64

	// SSH_DISCONNECT_TOO_MANY_CONNECTIONS (RFC 4253 section 11.1).
	disconnectTooManyConnections = 12
)

// tooManyConnectionsReply is what a connection over MaxConnections receives in place of a
// handshake: the server identification and an unencrypted SSH_MSG_DISCONNECT, which clients
// report to the user ("Received disconnect from ...: 12: too many connections").
var tooManyConnectionsReply = disconnectReply(disconnectTooManyConnections, "matrix-ssh: too many connections")

// ErrServerClosed is returned by [Server.Serve] and [Server.ListenAndServe]
// after [Server.Shutdown] has been called.
var ErrServerClosed = errors.New("matrix-ssh: server closed")

// Handler resolves the root Matrix component and per-session options for an
// incoming SSH session.
type Handler func(*Session) (root func(*matrix.Ctx) matrix.Node, opts []matrix.Option)

// StaticHandler returns a [Handler] that serves the same root component and
// options to every SSH session.
func StaticHandler(root func(*matrix.Ctx) matrix.Node, opts ...matrix.Option) Handler {
	clonedOpts := append([]matrix.Option(nil), opts...)
	return func(*Session) (func(*matrix.Ctx) matrix.Node, []matrix.Option) {
		return root, clonedOpts
	}
}

// Middleware wraps a [Handler] to add cross-cutting session behavior such as
// logging, authorization, or per-user option injection.
type Middleware func(Handler) Handler

// Chain wraps h with mw in outer-to-inner execution order so mw[0] executes
// first around subsequent middlewares and h.
func Chain(h Handler, mw ...Middleware) Handler {
	for i := len(mw) - 1; i >= 0; i-- {
		if mw[i] != nil {
			h = mw[i](h)
		}
	}
	return h
}

// Config configures an SSH [Server] hosting Matrix terminal applications.
type Config struct {
	// Addr specifies the TCP address for ListenAndServe (defaults to ":2222").
	Addr string

	// HostKey specifies the SSH host signer. If nil, HostKeyPath is loaded or
	// generated, or an ephemeral Ed25519 key is generated when AutoGenerateHostKey
	// is true.
	HostKey             ssh.Signer
	HostKeyPath         string
	AutoGenerateHostKey bool

	// Authentication callbacks and anonymous access toggle. At least one
	// authentication method or NoClientAuth must be configured.
	PublicKeyCallback           func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error)
	PasswordCallback            func(conn ssh.ConnMetadata, password []byte) (*ssh.Permissions, error)
	KeyboardInteractiveCallback func(conn ssh.ConnMetadata, client ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error)
	NoClientAuth                bool

	// MaxSessions bounds concurrent active SSH sessions across all connections.
	// Zero or negative means unlimited.
	MaxSessions int

	// MaxConnections bounds concurrent client connections, each counted from accept until it
	// closes, so connections still in the handshake and authenticated connections without a
	// session count as well. A connection over the limit is sent an SSH disconnect with
	// reason "too many connections", which clients show to the user, and closed.
	// Zero or negative means unlimited.
	MaxConnections int

	// HandshakeTimeout bounds how long a client may take to complete the SSH
	// handshake, authentication included. Zero means DefaultHandshakeTimeout;
	// negative disables the limit.
	HandshakeTimeout time.Duration

	// IdleTimeout cancels sessions after no client input or channel request
	// activity occurs for the configured duration, and closes connections that
	// have had no open session for that long. A client that does not take the
	// final output of a session ended this way, or never acknowledges its
	// channel close, has its connection closed after min(IdleTimeout, 10s).
	// Zero disables idle timeouts.
	IdleTimeout time.Duration

	// ProbeTimeout overrides the Matrix active capability probe timeout
	// (defaults to DefaultProbeTimeout, 350ms, for SSH WAN latency).
	ProbeTimeout time.Duration

	// BaseOptions appends shared Matrix runtime options to every session after
	// multi-tenant SSH defaults (WithoutDevTools and empty DevToolsSock).
	BaseOptions []matrix.Option

	// Optional lifecycle hooks. OnSessionStart is called when a client starts a shell or
	// command, before the Handler runs. OnSessionEnd is called exactly once for every session
	// OnSessionStart was called for, once that session has ended, with the error that ended
	// it: nil for a normal exit, why it could not run (the Handler returned a nil root, or
	// the Matrix engine could not be created), or the panic that crashed it. A session that
	// crashes ends with exit status 1 and leaves the server and its other sessions running;
	// without an OnSessionEnd hook the crash is written to the standard logger.
	OnSessionStart func(*Session)
	OnSessionEnd   func(*Session, error)
}

// Server accepts SSH connections, authenticates clients, and runs each SSH
// session inside an isolated Matrix runtime.
type Server struct {
	handler Handler
	cfg     Config
	hostKey ssh.Signer

	ctx    context.Context
	cancel context.CancelFunc

	mu           sync.Mutex
	shuttingDown bool
	listeners    map[net.Listener]struct{}
	rawConns     map[net.Conn]struct{}
	sshConns     map[*ssh.ServerConn]struct{}
	rejecting    int // connections being turned away over MaxConnections

	serveWG        sync.WaitGroup
	connWG         sync.WaitGroup
	sessionWG      sync.WaitGroup
	activeSessions atomic.Int64
	activeConns    atomic.Int64
}

// NewServer constructs a configured SSH [Server] ready to [Server.Serve] or
// [Server.ListenAndServe].
func NewServer(handler Handler, cfg Config) (*Server, error) {
	if handler == nil {
		return nil, errors.New("matrix-ssh: handler must not be nil")
	}

	hostKey, err := resolveHostKey(cfg)
	if err != nil {
		return nil, err
	}

	if !cfg.NoClientAuth &&
		cfg.PublicKeyCallback == nil &&
		cfg.PasswordCallback == nil &&
		cfg.KeyboardInteractiveCallback == nil {
		return nil, errors.New("matrix-ssh: authentication required (configure callback or set NoClientAuth)")
	}

	if cfg.ProbeTimeout <= 0 {
		cfg.ProbeTimeout = DefaultProbeTimeout
	}
	cfg.BaseOptions = append([]matrix.Option(nil), cfg.BaseOptions...)

	ctx, cancel := context.WithCancel(context.Background())
	return &Server{
		handler:   handler,
		cfg:       cfg,
		hostKey:   hostKey,
		ctx:       ctx,
		cancel:    cancel,
		listeners: make(map[net.Listener]struct{}),
		rawConns:  make(map[net.Conn]struct{}),
		sshConns:  make(map[*ssh.ServerConn]struct{}),
	}, nil
}

func resolveHostKey(cfg Config) (ssh.Signer, error) {
	if cfg.HostKey != nil {
		return cfg.HostKey, nil
	}
	if cfg.HostKeyPath != "" {
		return LoadOrGenerateHostKey(cfg.HostKeyPath)
	}
	if cfg.AutoGenerateHostKey {
		return GenerateEd25519Signer()
	}
	return nil, errors.New("matrix-ssh: host key required (set HostKey, HostKeyPath, or AutoGenerateHostKey)")
}

// ListenAndServe listens on [Config.Addr] (defaulting to ":2222") and serves
// incoming SSH connections until [Server.Shutdown] or an unrecoverable error.
func (s *Server) ListenAndServe() error {
	addr := s.cfg.Addr
	if addr == "" {
		addr = ":2222"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return s.Serve(ln)
}

// Serve accepts incoming connections on ln and serves SSH sessions until
// [Server.Shutdown] is called or ln returns an error.
func (s *Server) Serve(ln net.Listener) error {
	if ln == nil {
		return errors.New("matrix-ssh: listener must not be nil")
	}

	s.mu.Lock()
	if s.shuttingDown {
		s.mu.Unlock()
		_ = ln.Close()
		return ErrServerClosed
	}
	s.listeners[ln] = struct{}{}
	s.serveWG.Add(1)
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.listeners, ln)
		s.mu.Unlock()
		_ = ln.Close()
		s.serveWG.Done()
	}()

	var backoff time.Duration
	for {
		conn, err := ln.Accept()
		if err != nil {
			if s.isShuttingDown() {
				return ErrServerClosed
			}
			// Running out of file descriptors (or buffers) is transient: a burst of clients,
			// or one client holding many connections, must not stop the server from
			// accepting for good. Back off and retry, as net/http does.
			if isTemporaryAcceptError(err) {
				backoff = min(max(2*backoff, minAcceptBackoff), maxAcceptBackoff)
				timer := time.NewTimer(backoff)
				select {
				case <-timer.C:
				case <-s.ctx.Done():
					timer.Stop()
					return ErrServerClosed
				}
				continue
			}
			return err
		}
		backoff = 0

		s.mu.Lock()
		if s.shuttingDown {
			s.mu.Unlock()
			_ = conn.Close()
			return ErrServerClosed
		}
		// The slot is taken here, before any goroutine exists for the connection, and given
		// back by handleConn as it returns, whichever way the connection ends.
		if !acquireSlot(&s.activeConns, s.cfg.MaxConnections) {
			if s.rejecting >= maxRejecting {
				s.mu.Unlock()
				_ = conn.Close()
				continue
			}
			s.rejecting++
			s.rawConns[conn] = struct{}{}
			s.connWG.Add(1)
			s.mu.Unlock()
			go s.rejectConn(conn)
			continue
		}
		s.rawConns[conn] = struct{}{}
		s.connWG.Add(1)
		s.mu.Unlock()

		go s.handleConn(conn)
	}
}

// rejectConn turns away a connection over MaxConnections. Closing a socket that has unread
// input resets it, and a client that sees the reset before it has read the disconnect reports
// only "connection reset", so the client is given rejectLinger to read the message and hang up
// while its input is read and dropped.
func (s *Server) rejectConn(conn net.Conn) {
	defer s.connWG.Done()
	defer func() {
		s.mu.Lock()
		delete(s.rawConns, conn)
		s.rejecting--
		s.mu.Unlock()
		_ = conn.Close()
	}()

	_ = conn.SetDeadline(time.Now().Add(rejectLinger))
	if _, err := conn.Write(tooManyConnectionsReply); err != nil {
		return
	}
	if cw, ok := conn.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(conn, maxRejectDrain))
}

// disconnectReply returns the server identification line followed by an unencrypted
// SSH_MSG_DISCONNECT packet (RFC 4253 sections 4.2, 6 and 11.1).
func disconnectReply(reason uint32, message string) []byte {
	payload := ssh.Marshal(&disconnectMsg{Reason: reason, Message: message})
	// packet_length, padding_length, payload and padding add up to a multiple of 8, with at
	// least 4 bytes of padding.
	padding := 8 - (5+len(payload))%8
	if padding < 4 {
		padding += 8
	}
	out := []byte(serverIdent + "\r\n")
	out = binary.BigEndian.AppendUint32(out, uint32(1+len(payload)+padding))
	out = append(out, byte(padding))
	out = append(out, payload...)
	return append(out, make([]byte, padding)...)
}

// isTemporaryAcceptError reports whether an Accept error is transient (EMFILE, ENFILE,
// ENOBUFS, ...) rather than a closed or broken listener.
func isTemporaryAcceptError(err error) bool {
	var te interface{ Temporary() bool }
	return errors.As(err, &te) && te.Temporary()
}

// Shutdown gracefully closes listeners, cancels active session contexts so
// applications restore terminal modes and emit exit statuses, and waits until all
// active sessions and connections finish or ctx expires. Once ctx expires every
// connection is closed, and Shutdown returns ctx.Err() after giving the sessions
// this unblocks at most one more second to clean up.
func (s *Server) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.Lock()
	s.shuttingDown = true
	s.cancel()
	listeners := make([]net.Listener, 0, len(s.listeners))
	for ln := range s.listeners {
		listeners = append(listeners, ln)
	}
	rawConns := make([]net.Conn, 0, len(s.rawConns))
	for c := range s.rawConns {
		rawConns = append(rawConns, c)
	}
	s.mu.Unlock()

	for _, ln := range listeners {
		_ = ln.Close()
	}
	for _, c := range rawConns {
		_ = c.Close()
	}

	// Wait for Serve loops to exit before waiting on sessionWG/connWG so no
	// concurrent WaitGroup.Add(1) can overlap with Wait().
	s.serveWG.Wait()

	sessionsDone := make(chan struct{})
	go func() {
		s.sessionWG.Wait()
		close(sessionsDone)
	}()

	var shutdownErr error
	select {
	case <-sessionsDone:
	case <-ctx.Done():
		shutdownErr = ctx.Err()
	}

	// Close remaining SSH connections so idle mux/discard goroutines terminate,
	// or force-unblock stuck sessions if ctx expired.
	s.closeAllSSHConns()

	connsDone := make(chan struct{})
	go func() {
		s.connWG.Wait()
		close(connsDone)
	}()

	if shutdownErr == nil {
		select {
		case <-connsDone:
			return nil
		case <-ctx.Done():
			shutdownErr = ctx.Err()
		}
	}

	// The deadline has passed and every connection is closed, which unblocks any session
	// that was waiting on its client. Give those a moment to run their cleanup, but never
	// wait on a session that is stuck in application code: the caller's deadline is over.
	grace := time.NewTimer(shutdownForceGrace)
	defer grace.Stop()
	for _, done := range []<-chan struct{}{sessionsDone, connsDone} {
		select {
		case <-done:
		case <-grace.C:
			return shutdownErr
		}
	}
	return shutdownErr
}

// ActiveSessions returns the current number of active SSH sessions.
func (s *Server) ActiveSessions() int {
	return int(s.activeSessions.Load())
}

// ActiveConnections returns the current number of open client connections, the count that
// [Config.MaxConnections] bounds. Connections being turned away over the limit are not counted.
func (s *Server) ActiveConnections() int {
	return int(s.activeConns.Load())
}

func (s *Server) isShuttingDown() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shuttingDown
}

func (s *Server) closeAllSSHConns() {
	s.mu.Lock()
	conns := make([]*ssh.ServerConn, 0, len(s.sshConns))
	for c := range s.sshConns {
		conns = append(conns, c)
	}
	s.mu.Unlock()

	for _, c := range conns {
		_ = c.Close()
	}
}

func (s *Server) tryAcquireSession() bool {
	return acquireSlot(&s.activeSessions, s.cfg.MaxSessions)
}

// acquireSlot increments n unless that would take it past limit; a limit of zero or less means
// unlimited.
func acquireSlot(n *atomic.Int64, limit int) bool {
	if limit <= 0 {
		n.Add(1)
		return true
	}
	for {
		cur := n.Load()
		if cur >= int64(limit) {
			return false
		}
		if n.CompareAndSwap(cur, cur+1) {
			return true
		}
	}
}

func (s *Server) releaseSession() {
	s.activeSessions.Add(-1)
}

func (s *Server) newSSHServerConfig(verifiedKey *ssh.PublicKey) *ssh.ServerConfig {
	cfg := &ssh.ServerConfig{
		ServerVersion:               serverIdent,
		NoClientAuth:                s.cfg.NoClientAuth,
		PasswordCallback:            s.cfg.PasswordCallback,
		KeyboardInteractiveCallback: s.cfg.KeyboardInteractiveCallback,
		PublicKeyCallback:           s.cfg.PublicKeyCallback,
	}
	if s.cfg.PublicKeyCallback != nil {
		cfg.VerifiedPublicKeyCallback = func(_ ssh.ConnMetadata, key ssh.PublicKey, perms *ssh.Permissions, _ string) (*ssh.Permissions, error) {
			*verifiedKey = key
			return perms, nil
		}
	}
	cfg.AddHostKey(s.hostKey)
	return cfg
}

func (s *Server) handleConn(conn net.Conn) {
	defer s.connWG.Done()
	defer s.activeConns.Add(-1)

	var verifiedKey ssh.PublicKey
	sshCfg := s.newSSHServerConfig(&verifiedKey)

	// Without a deadline a client that connects and then sends nothing (or trickles bytes)
	// holds a goroutine and a file descriptor for as long as it likes, before it has even
	// authenticated.
	handshakeTimeout := s.cfg.HandshakeTimeout
	if handshakeTimeout == 0 {
		handshakeTimeout = DefaultHandshakeTimeout
	}
	if handshakeTimeout > 0 {
		_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))
	}

	sshConn, chans, reqs, err := ssh.NewServerConn(conn, sshCfg)
	if err == nil && handshakeTimeout > 0 {
		_ = conn.SetDeadline(time.Time{})
	}

	s.mu.Lock()
	delete(s.rawConns, conn)
	if err != nil {
		s.mu.Unlock()
		_ = conn.Close()
		return
	}
	if s.shuttingDown {
		s.mu.Unlock()
		_ = sshConn.Close()
		return
	}
	s.sshConns[sshConn] = struct{}{}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.sshConns, sshConn)
		s.mu.Unlock()
		_ = sshConn.Close()
	}()

	var globalReqWG sync.WaitGroup
	globalReqWG.Add(1)
	go func() {
		defer globalReqWG.Done()
		ssh.DiscardRequests(reqs)
	}()
	defer globalReqWG.Wait()

	// A connection with no session open is reaped after IdleTimeout like an idle session
	// would be; otherwise any client could pile up idle connections outside MaxSessions.
	var idle *connIdleTracker
	if s.cfg.IdleTimeout > 0 {
		idle = newConnIdleTracker(s.cfg.IdleTimeout, func() { _ = sshConn.Close() })
		defer idle.stop()
	}

	for newChan := range chans {
		if newChan.ChannelType() != "session" {
			_ = newChan.Reject(ssh.UnknownChannelType, fmt.Sprintf("unsupported channel type %q", newChan.ChannelType()))
			continue
		}

		s.mu.Lock()
		if s.shuttingDown {
			s.mu.Unlock()
			_ = newChan.Reject(ssh.Prohibited, "server shutting down")
			continue
		}
		if !s.tryAcquireSession() {
			s.mu.Unlock()
			_ = newChan.Reject(ssh.ResourceShortage, "maximum active sessions reached")
			continue
		}
		s.sessionWG.Add(1)
		s.mu.Unlock()

		idle.sessionStarted()
		ch, chReqs, acceptErr := newChan.Accept()
		if acceptErr != nil {
			idle.sessionEnded()
			s.releaseSession()
			s.sessionWG.Done()
			continue
		}

		go s.handleSession(sshConn, verifiedKey, ch, chReqs, idle)
	}
}

// connIdleTracker closes a connection once it has had no open session for a full timeout.
type connIdleTracker struct {
	mu       sync.Mutex
	timeout  time.Duration
	onIdle   func()
	sessions int
	gen      uint64
	timer    *time.Timer
	stopped  bool
}

func newConnIdleTracker(timeout time.Duration, onIdle func()) *connIdleTracker {
	c := &connIdleTracker{timeout: timeout, onIdle: onIdle}
	c.mu.Lock()
	c.armLocked()
	c.mu.Unlock()
	return c
}

func (c *connIdleTracker) armLocked() {
	c.gen++
	gen := c.gen
	c.timer = time.AfterFunc(c.timeout, func() { c.fire(gen) })
}

func (c *connIdleTracker) disarmLocked() {
	c.gen++ // a callback that is already running sees a stale generation and does nothing
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
}

func (c *connIdleTracker) fire(gen uint64) {
	c.mu.Lock()
	idle := !c.stopped && c.sessions == 0 && c.gen == gen
	c.mu.Unlock()
	if idle {
		c.onIdle()
	}
}

func (c *connIdleTracker) sessionStarted() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.sessions++
	c.disarmLocked()
	c.mu.Unlock()
}

func (c *connIdleTracker) sessionEnded() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.sessions--
	if c.sessions == 0 && !c.stopped {
		c.armLocked()
	}
	c.mu.Unlock()
}

func (c *connIdleTracker) stop() {
	c.mu.Lock()
	c.stopped = true
	c.disarmLocked()
	c.mu.Unlock()
}

func (s *Server) handleSession(sshConn *ssh.ServerConn, pubKey ssh.PublicKey, ch ssh.Channel, reqs <-chan *ssh.Request, connIdle *connIdleTracker) {
	defer s.sessionWG.Done()
	defer s.releaseSession()
	defer connIdle.sessionEnded()

	sshTerm := NewSSHTerminal(ch)
	sessCtx, sessCancel := context.WithCancel(s.ctx)
	// finished is closed as handleSession returns, before idleWG is waited on.
	finished := make(chan struct{})

	var idleWG sync.WaitGroup
	touchActivity := func() {}
	if s.cfg.IdleTimeout > 0 {
		actCh := make(chan struct{}, 1)
		touchActivity = func() {
			select {
			case actCh <- struct{}{}:
			default:
			}
		}
		sshTerm.setOnActivity(touchActivity)
		idleWG.Add(1)
		go func() {
			defer idleWG.Done()
			timer := time.NewTimer(s.cfg.IdleTimeout)
			defer timer.Stop()
			for {
				select {
				case <-sessCtx.Done():
					return
				case <-actCh:
					if !timer.Stop() {
						select {
						case <-timer.C:
						default:
						}
					}
					timer.Reset(s.cfg.IdleTimeout)
				case <-timer.C:
					sessCancel()
					s.awaitIdleTeardown(sshConn, finished)
					return
				}
			}
		}()
	}

	defer idleWG.Wait()
	defer close(finished)
	defer sessCancel()

	command, started := awaitSessionStart(sessCtx, sshTerm, reqs, touchActivity)
	if !started {
		_ = sshTerm.Close()
		return
	}

	var reqWG sync.WaitGroup
	reqWG.Add(1)
	go func() {
		defer reqWG.Done()
		serviceActiveRequests(sshTerm, reqs, touchActivity)
	}()

	sess := &Session{
		User:        sshConn.User(),
		RemoteAddr:  sshConn.RemoteAddr(),
		LocalAddr:   sshConn.LocalAddr(),
		PublicKey:   pubKey,
		Permissions: clonePermissions(sshConn.Permissions),
		Env:         sshTerm.Env(),
		Term:        sshTerm.Term(),
		Command:     command,
		Context:     sessCtx,
		Terminal:    sshTerm,
	}

	var exitSent atomic.Bool
	var exitCode atomic.Uint32
	sshTerm.setBeforeClose(func() {
		if exitSent.CompareAndSwap(false, true) {
			_ = sendExitStatus(ch, exitCode.Load())
		}
	})

	// OnSessionStart runs before the Handler, so that OnSessionEnd - which reports why a session
	// could not run as well as how it ended - always follows a start, exactly once.
	if s.cfg.OnSessionStart != nil {
		s.cfg.OnSessionStart(sess)
	}
	var runErr error
	defer func() {
		_ = sshTerm.Restore()
		_ = sshTerm.Close()
		reqWG.Wait()
		if s.cfg.OnSessionEnd != nil {
			s.cfg.OnSessionEnd(sess, runErr)
		}
	}()

	runErr = s.runSession(sessCtx, sess, sshTerm)
	if runErr != nil && !errors.Is(runErr, context.Canceled) {
		exitCode.Store(1)
	}
}

// runSession runs the application of a session until it ends and returns the error that ended
// it. A panic out of the Handler or the Matrix runtime (an error the application does not
// catch) ends that session, not the server and everybody else's sessions with it: it comes
// back as an error. With no OnSessionEnd hook to hand it to, it is logged.
func (s *Server) runSession(ctx context.Context, sess *Session, sshTerm *SSHTerminal) (err error) {
	defer func() {
		p := recover()
		if p == nil {
			return
		}
		if perr, ok := p.(error); ok {
			err = fmt.Errorf("matrix-ssh: session crashed: %w", perr)
		} else {
			err = fmt.Errorf("matrix-ssh: session crashed: %v", p)
		}
		if s.cfg.OnSessionEnd == nil {
			log.Printf("matrix-ssh: session of %q from %v crashed: %v\n%s", sess.User, sess.RemoteAddr, p, debug.Stack())
		}
	}()

	root, sessOpts := s.handler(sess)
	if root == nil {
		return errors.New("matrix-ssh: handler returned nil root component")
	}
	opts := s.buildSessionOptions(sshTerm, sessOpts)
	wrappedRoot := func(_ *matrix.Ctx) matrix.Node {
		return matrix.Provider(SessionContext, sess, matrix.FC0(root))
	}
	eng, err := matrix.NewEngineWith(wrappedRoot, opts...)
	if err != nil {
		return err
	}
	return eng.RunContext(ctx)
}

// awaitIdleTeardown runs once IdleTimeout has cancelled a session. The session now writes its
// last output, its exit status and a channel close, and waits for the client to acknowledge
// the close. A client that has stopped reading (a suspended ssh process, a machine gone to
// sleep, or a client that never answers) keeps its TCP connection up but takes none of it, so
// every one of those steps can block for good - with the session's MaxSessions slot held. Such
// a client gets min(IdleTimeout, 10s) and then loses its connection, which unblocks them all.
func (s *Server) awaitIdleTeardown(sshConn *ssh.ServerConn, finished <-chan struct{}) {
	grace := time.NewTimer(min(s.cfg.IdleTimeout, maxIdleTeardownGrace))
	defer grace.Stop()
	select {
	case <-finished:
	case <-grace.C:
		_ = sshConn.Close()
	}
}

func (s *Server) buildSessionOptions(sshTerm *SSHTerminal, sessOpts []matrix.Option) []matrix.Option {
	probeTimeout := s.cfg.ProbeTimeout
	opts := make([]matrix.Option, 0, 4+len(s.cfg.BaseOptions)+len(sessOpts))
	opts = append(opts,
		matrix.WithTerminal(sshTerm),
		matrix.WithoutDevTools(),
		func(o *matrix.Options) {
			o.DevToolsSock = ""
			o.ProbeTimeout = probeTimeout
		},
	)
	opts = append(opts, s.cfg.BaseOptions...)
	opts = append(opts, sessOpts...)
	return opts
}

type execRequestMsg struct {
	Command string
}

type exitStatusMsg struct {
	Status uint32
}

type disconnectMsg struct {
	Reason   uint32 `sshtype:"1"`
	Message  string
	Language string
}

func awaitSessionStart(ctx context.Context, sshTerm *SSHTerminal, reqs <-chan *ssh.Request, touchActivity func()) ([]string, bool) {
	for {
		select {
		case <-ctx.Done():
			return nil, false
		case req, ok := <-reqs:
			if !ok {
				return nil, false
			}
			touchActivity()
			switch req.Type {
			case "pty-req":
				ok := sshTerm.handlePTYReqPayload(req.Payload)
				_ = req.Reply(ok, nil)
			case "env":
				ok := sshTerm.handleEnvPayload(req.Payload)
				_ = req.Reply(ok, nil)
			case "window-change":
				ok := sshTerm.handleWindowChangePayload(req.Payload)
				_ = req.Reply(ok, nil)
			case "shell":
				_ = req.Reply(true, nil)
				return nil, true
			case "exec":
				var msg execRequestMsg
				if err := ssh.Unmarshal(req.Payload, &msg); err != nil {
					_ = req.Reply(false, nil)
					continue
				}
				_ = req.Reply(true, nil)
				return splitCommand(msg.Command), true
			default:
				_ = req.Reply(false, nil)
			}
		}
	}
}

func serviceActiveRequests(sshTerm *SSHTerminal, reqs <-chan *ssh.Request, touchActivity func()) {
	for req := range reqs {
		touchActivity()
		switch req.Type {
		case "window-change":
			ok := sshTerm.handleWindowChangePayload(req.Payload)
			_ = req.Reply(ok, nil)
		default:
			_ = req.Reply(false, nil)
		}
	}
}

func sendExitStatus(ch ssh.Channel, code uint32) error {
	_, err := ch.SendRequest("exit-status", false, ssh.Marshal(&exitStatusMsg{Status: code}))
	return err
}

func clonePermissions(p *ssh.Permissions) *ssh.Permissions {
	if p == nil {
		return nil
	}
	return &ssh.Permissions{
		CriticalOptions: maps.Clone(p.CriticalOptions),
		Extensions:      maps.Clone(p.Extensions),
	}
}

func splitCommand(cmd string) []string {
	var args []string
	var cur strings.Builder
	hasToken := false
	inSingle := false
	inDouble := false
	escaped := false

	for _, r := range cmd {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
			hasToken = true
		case r == '\\' && !inSingle:
			escaped = true
			hasToken = true
		case r == '\'' && !inDouble:
			inSingle = !inSingle
			hasToken = true
		case r == '"' && !inSingle:
			inDouble = !inDouble
			hasToken = true
		case unicode.IsSpace(r) && !inSingle && !inDouble:
			if hasToken {
				args = append(args, cur.String())
				cur.Reset()
				hasToken = false
			}
		default:
			cur.WriteRune(r)
			hasToken = true
		}
	}
	if escaped {
		cur.WriteByte('\\')
	}
	if hasToken {
		args = append(args, cur.String())
	}
	return args
}
