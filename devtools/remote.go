package devtools

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/bridge"
	ifiber "github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// HookSnapshot captures a read-only representation of a single Hook slot for DevTools inspection.
type HookSnapshot struct {
	Index int
	Kind  string
	Value string
}

// RemoteFiberNode is the JSON-serializable representation of a mounted Fiber node.
type RemoteFiberNode struct {
	ID               uint64             `json:"id"`
	Name             string             `json:"name"`
	Key              string             `json:"key,omitempty"`
	Hidden           bool               `json:"hidden,omitempty"`
	Strict           bool               `json:"strict,omitempty"`
	DevTools         bool               `json:"devtools,omitempty"`
	HookCount        int                `json:"hook_count"`
	Hooks            []HookSnapshot     `json:"hooks,omitempty"`
	RenderCount      uint64             `json:"renders"`
	ActualDuration   int64              `json:"actual_ns"`
	TreeBaseDuration int64              `json:"tree_ns"`
	Rect             *term.Rect         `json:"rect,omitempty"`
	Children         []*RemoteFiberNode `json:"children,omitempty"`
}

// RemoteSnapshot is the telemetry payload returned by the Unix-socket DevTools server.
type RemoteSnapshot struct {
	Metrics       matrix.MetricsSnapshot `json:"metrics"`
	Tree          *RemoteFiberNode       `json:"tree,omitempty"`
	PaintFlashing bool                   `json:"paint_flashing"`
	WindowSize    term.Rect              `json:"window_size"`
}

type rpcRequest struct {
	Cmd     string     `json:"cmd"`
	Enabled bool       `json:"enabled,omitempty"`
	Rect    *term.Rect `json:"rect,omitempty"`
}

type rpcResponse struct {
	OK       bool            `json:"ok"`
	Error    string          `json:"error,omitempty"`
	Snapshot *RemoteSnapshot `json:"snapshot,omitempty"`
}

// RemoteServer exposes a live [matrix.Engine] over a Unix domain socket so an external terminal
// can attach with `matrix-devtools attach` without covering a single cell of the app.
type RemoteServer struct {
	eng      *matrix.Engine
	sockPath string
	sockInfo os.FileInfo // the socket file this server bound, to tell it from a successor's
	ln       net.Listener
	closeCh  chan struct{}
	once     sync.Once
	wg       sync.WaitGroup
	mu       sync.Mutex
	conns    map[net.Conn]struct{}
	closed   bool
	limits   remoteLimits // fixed once the server is made
}

// remoteLimits are the limits of a server. A DevTools socket has a handful of clients at most,
// each asking a few times a second; anything far from that is a client that went wrong, and
// must not be able to tie up the application it is attached to. A zero field is its default.
type remoteLimits struct {
	// maxConns is how many clients can be attached at once (default 16). Further ones are
	// told so and hung up on.
	maxConns int
	// idleTimeout is how long a connection may go without a complete request before the
	// server closes it (default 5 minutes; a client that was suspended or lost: without this,
	// such clients would hold on to the connection limit for good). A client finds out with
	// its next request and connects again.
	idleTimeout time.Duration
	// writeTimeout bounds the sending of one response (default 5 seconds). A client that asks
	// but does not read would otherwise block its handler as soon as the socket buffer is full.
	writeTimeout time.Duration
}

func (l remoteLimits) withDefaults() remoteLimits {
	if l.maxConns <= 0 {
		l.maxConns = 16
	}
	if l.idleTimeout <= 0 {
		l.idleTimeout = 5 * time.Minute
	}
	if l.writeTimeout <= 0 {
		l.writeTimeout = 5 * time.Second
	}
	return l
}

// ServeUnix starts a Unix-domain-socket DevTools Pro server attached to eng.
func ServeUnix(eng *matrix.Engine, sockPath string) (*RemoteServer, error) {
	return serveUnix(eng, sockPath, remoteLimits{})
}

func serveUnix(eng *matrix.Engine, sockPath string, limits remoteLimits) (*RemoteServer, error) {
	if eng == nil {
		return nil, errors.New("devtools: nil engine")
	}
	if sockPath == "" {
		return nil, errors.New("devtools: empty unix socket path")
	}
	ln, info, err := listenUnix(sockPath)
	if err != nil {
		return nil, err
	}
	eng.SetCommitProfiling(true)

	s := &RemoteServer{
		eng:      eng,
		sockPath: sockPath,
		sockInfo: info,
		limits:   limits.withDefaults(),
		ln:       ln,
		closeCh:  make(chan struct{}),
		conns:    make(map[net.Conn]struct{}),
	}
	s.wg.Add(1)
	go s.acceptLoop()
	return s, nil
}

// listenUnix binds sockPath for a DevTools server and returns the listener together with the
// identity of the socket file it made.
//
// A socket left at the path by an earlier server is replaced - also that of a server still
// running: the application started last takes the path over (a launcher handing over to the
// demo it started), and an attached DevTools follows it. Anything else at the path is not
// ours to delete: a path that names a file or a directory is refused.
//
// The socket is only ever reachable with owner-only permissions (0600): what it serves is the
// application's component tree and hook state. So that there is no moment in which it is
// reachable with whatever the umask allows, it is bound inside a private directory, restricted
// there, and then moved into place - which also replaces an old socket atomically. Where that
// detour is not possible (Windows; a path so close to the sun_path limit that the temporary
// name does not fit) the socket is bound in place and restricted right after.
func listenUnix(sockPath string) (net.Listener, os.FileInfo, error) {
	switch fi, err := os.Lstat(sockPath); {
	case err == nil && fi.Mode()&fs.ModeSocket == 0:
		return nil, nil, fmt.Errorf("devtools: %q exists and is not a socket; refusing to replace it", sockPath)
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return nil, nil, fmt.Errorf("devtools: stat %q: %w", sockPath, err)
	}
	// A socket address holds a path of limited length. Checked here, because moving a socket
	// into place (below) would happily give it a name no client could then connect to.
	if limit := sunPathMax(); len(sockPath) > limit {
		return nil, nil, fmt.Errorf("devtools: listen unix %q: path length %d exceeds the OS sun_path limit of %d bytes; use a shorter path", sockPath, len(sockPath), limit)
	}

	ln, err := listenUnixPrivately(sockPath)
	if err != nil {
		ln, err = listenUnixInPlace(sockPath)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("devtools: listen unix %q: %w", sockPath, err)
	}
	// The path is removed by Close, and only while it still is this server's socket. (Left to
	// the listener it would be unlinked whatever it has become - by now maybe the socket of
	// the application that took the path over.)
	if ul, ok := ln.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false)
	}
	info, err := os.Lstat(sockPath)
	if err != nil {
		_ = ln.Close()
		return nil, nil, fmt.Errorf("devtools: stat %q: %w", sockPath, err)
	}
	return ln, info, nil
}

// sunPathMax is the longest socket path the OS takes: sun_path is 108 bytes on Linux and
// Windows and 104 on the BSDs and macOS, one of them for the terminating NUL.
func sunPathMax() int {
	switch goruntime.GOOS {
	case "linux", "android", "windows":
		return 107
	}
	return 103
}

// listenUnixPrivately binds a socket in a directory only the owner can enter, restricts it to
// the owner and moves it to sockPath.
func listenUnixPrivately(sockPath string) (net.Listener, error) {
	if goruntime.GOOS == "windows" {
		return nil, errors.New("devtools: not available on windows")
	}
	dir, err := os.MkdirTemp(filepath.Dir(sockPath), ".mdt-") // mode 0700
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", tmp)
	if err != nil {
		return nil, err
	}
	if ul, ok := ln.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false)
	}
	if err = os.Chmod(tmp, 0o600); err == nil {
		err = os.Rename(tmp, sockPath)
	}
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}

// listenUnixInPlace binds sockPath itself (removing the old socket the caller found there)
// and restricts the new one to the owner.
func listenUnixInPlace(sockPath string) (net.Listener, error) {
	if fi, err := os.Lstat(sockPath); err == nil && fi.Mode()&fs.ModeSocket != 0 {
		if err := os.Remove(sockPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(sockPath, 0o600); err != nil {
		if ul, ok := ln.(*net.UnixListener); ok {
			ul.SetUnlinkOnClose(false)
		}
		_ = ln.Close()
		_ = os.Remove(sockPath)
		return nil, err
	}
	return ln, nil
}

// removeSocket removes the server's socket file - if the path still is that file. An
// application that has since taken the path over keeps its socket.
func (s *RemoteServer) removeSocket() {
	if cur, err := os.Lstat(s.sockPath); err == nil && os.SameFile(cur, s.sockInfo) {
		_ = os.Remove(s.sockPath)
	}
}

// Addr returns the Unix socket path this server is listening on.
func (s *RemoteServer) Addr() string {
	return s.sockPath
}

// Close shuts down the Unix socket listener, closes all active client connections,
// and removes the socket file (unless another server has taken the path over since).
func (s *RemoteServer) Close() error {
	var err error
	s.once.Do(func() {
		close(s.closeCh)
		err = s.ln.Close()
		s.mu.Lock()
		s.closed = true
		for c := range s.conns {
			_ = c.Close()
		}
		s.mu.Unlock()
		s.wg.Wait()
		s.removeSocket()
	})
	return err
}

func (s *RemoteServer) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			select {
			case <-s.closeCh:
				return
			default:
				return
			}
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		if len(s.conns) >= s.limits.maxConns {
			s.mu.Unlock()
			// Told why, briefly, and hung up on - without a goroutine of its own, so that
			// connecting in a loop costs the application nothing that adds up.
			_ = conn.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
			_ = json.NewEncoder(conn).Encode(rpcResponse{OK: false, Error: errTooManyConns})
			_ = conn.Close()
			continue
		}
		s.conns[conn] = struct{}{}
		s.mu.Unlock()

		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			defer func() {
				s.mu.Lock()
				delete(s.conns, c)
				s.mu.Unlock()
				_ = c.Close()
			}()
			s.handleConn(c)
		}(conn)
	}
}

// failNotingReader notes the error a read failed with.
type failNotingReader struct {
	r   io.Reader
	err error
}

func (f *failNotingReader) Read(p []byte) (int, error) {
	n, err := f.r.Read(p)
	if err != nil {
		f.err = err
	}
	return n, err
}

// errTooManyConns is what a client beyond the connection limit is told.
const errTooManyConns = "devtools: too many connections"

func (s *RemoteServer) handleConn(conn net.Conn) {
	limits := s.limits.withDefaults()
	in := &failNotingReader{r: conn}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(conn)
	// respond sends one response within the write timeout. A response that could not be sent
	// whole leaves half of one in the stream: the connection is of no use after that.
	respond := func(resp rpcResponse) bool {
		_ = conn.SetWriteDeadline(time.Now().Add(limits.writeTimeout))
		return enc.Encode(resp) == nil
	}
	for {
		// The next request has to arrive, complete, within the idle timeout.
		_ = conn.SetReadDeadline(time.Now().Add(limits.idleTimeout))
		if !sc.Scan() {
			break
		}
		if in.err != nil && in.err != io.EOF {
			// What the scanner hands out after a failed read is the unfinished line it was
			// left with (the idle deadline passed in the middle of a request): not a request.
			break
		}
		var req rpcRequest
		var resp rpcResponse
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			resp = rpcResponse{OK: false, Error: err.Error()}
		} else {
			switch req.Cmd {
			case "ping":
				resp = rpcResponse{OK: true}
			case "snapshot":
				resp = rpcResponse{OK: true, Snapshot: &RemoteSnapshot{
					Metrics:       s.eng.MetricsSnapshot(),
					Tree:          remoteFiberFromSnapshot(s.treeSnapshot()),
					PaintFlashing: s.eng.PaintFlashing(),
					WindowSize:    s.eng.WindowSize(),
				}}
			case "set_paint_flashing":
				s.eng.SetPaintFlashing(req.Enabled)
				resp = rpcResponse{OK: true}
			case "set_highlight":
				s.eng.SetHighlightRect(req.Rect)
				resp = rpcResponse{OK: true}
			case "clear_highlight":
				s.eng.SetHighlightRect(nil)
				resp = rpcResponse{OK: true}
			default:
				resp = rpcResponse{OK: false, Error: "unknown cmd: " + req.Cmd}
			}
		}
		if !respond(resp) {
			return
		}
	}
	// A request the scanner gave up on (longer than its 4 MiB limit) ends the connection; the
	// client is told why instead of just being hung up on. (A connection that timed out idle
	// has nobody waiting for an answer.)
	if err := sc.Err(); err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
		respond(rpcResponse{OK: false, Error: err.Error()})
	}
}

// treeSnapshot returns the application's Fiber tree as its render goroutine last captured it.
// Right after attaching there may be no capture yet (the engine takes one with its next
// frame), so the first request waits a moment for it instead of answering without a tree.
func (s *RemoteServer) treeSnapshot() *ifiber.FiberSnapshot {
	tree := bridge.FiberTreeSnapshot(s.eng)
	for i := 0; tree == nil && i < 50; i++ {
		select {
		case <-s.closeCh:
			return nil
		case <-time.After(5 * time.Millisecond):
		}
		tree = bridge.FiberTreeSnapshot(s.eng)
	}
	return tree
}

func remoteFiberFromSnapshot(s *ifiber.FiberSnapshot) *RemoteFiberNode {
	if s == nil {
		return nil
	}
	var rect *term.Rect
	if s.HasBounds {
		r := s.Bounds
		rect = &r
	}
	var hooks []HookSnapshot
	if len(s.Hooks) > 0 {
		hooks = make([]HookSnapshot, len(s.Hooks))
		for i, h := range s.Hooks {
			hooks[i] = HookSnapshot{Index: h.Index, Kind: h.Kind, Value: h.Value}
		}
	}
	n := &RemoteFiberNode{
		ID:               s.ID,
		Name:             s.Name,
		Key:              s.Key,
		Hidden:           s.Hidden,
		Strict:           s.Strict,
		DevTools:         s.DevTools,
		HookCount:        s.HookCount,
		Hooks:            hooks,
		RenderCount:      s.RenderCount,
		ActualDuration:   int64(s.ActualDuration),
		TreeBaseDuration: int64(s.TreeBaseDuration),
		Rect:             rect,
	}
	for _, ch := range s.Children {
		if cn := remoteFiberFromSnapshot(ch); cn != nil {
			n.Children = append(n.Children, cn)
		}
	}
	return n
}

func inspectFromRemote(r *RemoteFiberNode) *inspectNode {
	if r == nil {
		return nil
	}
	n := &inspectNode{
		ID:               r.ID,
		Name:             r.Name,
		Key:              r.Key,
		Hidden:           r.Hidden,
		Strict:           r.Strict,
		DevTools:         r.DevTools,
		HookCount:        r.HookCount,
		Hooks:            r.Hooks,
		RenderCount:      r.RenderCount,
		ActualDuration:   time.Duration(r.ActualDuration),
		TreeBaseDuration: time.Duration(r.TreeBaseDuration),
		Rect:             r.Rect,
	}
	for _, ch := range r.Children {
		if cn := inspectFromRemote(ch); cn != nil {
			n.Children = append(n.Children, cn)
		}
	}
	return n
}

// remoteCallTimeout bounds one request/response exchange with the target application.
const remoteCallTimeout = 2 * time.Second

var errRemoteBroken = errors.New("devtools: remote connection is broken")

// RemoteClient connects to a running Matrix app's DevTools Unix domain socket.
// It is safe for concurrent use.
type RemoteClient struct {
	mu       sync.Mutex // Serializes request/response exchanges
	conn     net.Conn
	sc       *bufio.Scanner
	enc      *json.Encoder
	broken   atomic.Bool
	sockPath string // Where the client was dialed, so a session can replace it once it is broken
}

// ConnectUnix dials a Matrix DevTools Unix domain socket at sockPath.
func ConnectUnix(sockPath string) (*RemoteClient, error) {
	conn, err := net.DialTimeout("unix", sockPath, 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("devtools: dial unix %q: %w", sockPath, err)
	}
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	return &RemoteClient{
		conn:     conn,
		sc:       sc,
		enc:      json.NewEncoder(conn),
		sockPath: sockPath,
	}, nil
}

// Close closes the remote DevTools socket connection. A call in progress on another goroutine
// is interrupted and returns an error.
func (c *RemoteClient) Close() error {
	c.broken.Store(true)
	return c.conn.Close()
}

// call performs one exchange. The target may stop answering at any time (paused in a debugger,
// deadlocked, suspended), so every exchange has a deadline; after a failed or timed-out
// exchange the stream may hold half a response, so the connection is closed and every later
// call fails at once - the caller reconnects.
func (c *RemoteClient) call(req rpcRequest) (rpcResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.broken.Load() {
		return rpcResponse{}, errRemoteBroken
	}
	fail := func(err error) (rpcResponse, error) {
		c.broken.Store(true)
		_ = c.conn.Close()
		return rpcResponse{}, err
	}
	_ = c.conn.SetDeadline(time.Now().Add(remoteCallTimeout))
	if err := c.enc.Encode(req); err != nil {
		return fail(err)
	}
	if !c.sc.Scan() {
		if err := c.sc.Err(); err != nil {
			return fail(err)
		}
		return fail(errors.New("devtools: remote closed connection"))
	}
	var resp rpcResponse
	if err := json.Unmarshal(c.sc.Bytes(), &resp); err != nil {
		return fail(err)
	}
	if !resp.OK {
		return resp, errors.New(resp.Error)
	}
	return resp, nil
}

// Ping checks liveness of the remote DevTools server.
func (c *RemoteClient) Ping() error {
	_, err := c.call(rpcRequest{Cmd: "ping"})
	return err
}

// Snapshot fetches the latest metrics, Fiber tree, Hook states, and Commit Flamegraph from the target app.
func (c *RemoteClient) Snapshot() (*RemoteSnapshot, error) {
	resp, err := c.call(rpcRequest{Cmd: "snapshot"})
	if err != nil {
		return nil, err
	}
	if resp.Snapshot == nil {
		return nil, errors.New("devtools: empty snapshot response")
	}
	return resp.Snapshot, nil
}

// SetPaintFlashing toggles Paint Flashing mode on the remote Matrix application.
func (c *RemoteClient) SetPaintFlashing(enabled bool) error {
	_, err := c.call(rpcRequest{Cmd: "set_paint_flashing", Enabled: enabled})
	return err
}

// SetHighlightRect highlights (or clears when nil) a bounding box on the remote Matrix application.
func (c *RemoteClient) SetHighlightRect(r *term.Rect) error {
	if r == nil {
		_, err := c.call(rpcRequest{Cmd: "clear_highlight"})
		return err
	}
	_, err := c.call(rpcRequest{Cmd: "set_highlight", Rect: r})
	return err
}

// RemoteApp returns a full-screen Matrix root component that inspects a remote app via client.
// If client is nil, RemoteApp automatically dials and reconnects to sockPath whenever a Matrix app
// binds the socket (e.g. seamlessly following `make dev` across gallery <-> launched demos!).
func RemoteApp(client *RemoteClient, sockPath string) func(*matrix.Ctx) matrix.Node {
	return func(c *matrix.Ctx) matrix.Node {
		return matrix.FC(remoteDevToolsComponent, remoteAppProps{client: client, sockPath: sockPath})
	}
}

type remoteAppProps struct {
	client   *RemoteClient
	sockPath string
}

// remoteSession owns the connection of a standalone DevTools app to its target. The app polls
// from a timer goroutine, issues commands in response to input, and is torn down from yet
// another goroutine, so which client is current is guarded by a mutex; the exchanges themselves
// run outside it, on the client.
type remoteSession struct {
	mu       sync.Mutex
	client   *RemoteClient
	owns     bool // The session dialed the client itself and closes it
	sockPath string
	closed   bool
	hlSeq    atomic.Uint64                                // Latest highlight request; older ones still queued are skipped
	polling  sync.Mutex                                   // Held by the poll in progress: polls run one after the other
	dial     func(sockPath string) (*RemoteClient, error) // ConnectUnix when nil (tests stand in for it)
}

// get returns the current client, dialing sockPath when there is none. The dial is made
// without holding the session's lock: it can take as long as the dial timeout, and closing the
// session (the UI goroutine, on unmount) or a command must not have to wait for it.
func (s *remoteSession) get() (*RemoteClient, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, errRemoteBroken
	}
	if s.client != nil {
		cl := s.client
		s.mu.Unlock()
		return cl, nil
	}
	path := s.sockPath
	s.mu.Unlock()
	if path == "" {
		return nil, errors.New("no socket path")
	}

	dial := s.dial
	if dial == nil {
		dial = ConnectUnix
	}
	cl, err := dial(path)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.closed:
		// Closed while the dial was under way: nobody is left to use or close the connection.
		_ = cl.Close()
		return nil, errRemoteBroken
	case s.client != nil:
		// Another goroutine connected in the meantime; one connection is enough.
		_ = cl.Close()
		return s.client, nil
	}
	s.client, s.owns = cl, true
	return cl, nil
}

// drop forgets cl after it failed, unless another goroutine already replaced it.
func (s *remoteSession) drop(cl *RemoteClient) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != cl {
		return
	}
	if s.owns {
		_ = cl.Close()
	}
	if s.sockPath == "" && cl.broken.Load() {
		// A client handed in without a socket path is as broken as any other after a failed or
		// timed-out exchange (it never answers again): replace it by dialing where it came from.
		s.sockPath = cl.sockPath
	}
	if s.sockPath != "" {
		s.client = nil
	}
}

// open makes the session usable (again). The effect that closes the session on unmount can run
// more than once for the same component (StrictMode, a hidden Activity shown again), and each
// run starts from an open session.
func (s *remoteSession) open() {
	s.mu.Lock()
	s.closed = false
	s.mu.Unlock()
}

func (s *remoteSession) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.client != nil && s.owns {
		_ = s.client.Close()
		s.client = nil
	}
}

func remoteDevToolsComponent(c *matrix.Ctx, p remoteAppProps) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)
	services := c.Services()
	sessRef := matrix.UseRef(c, (*remoteSession)(nil))
	if sessRef.Current == nil {
		sessRef.Current = &remoteSession{client: p.client, owns: p.client == nil, sockPath: p.sockPath}
	}
	sess := sessRef.Current
	snap, setSnap := matrix.UseState(c, (*RemoteSnapshot)(nil))
	connErr, setConnErr := matrix.UseState(c, "waiting for app...")

	poll := func() {
		// One poll at a time: the timer, the first poll after mounting and the one after a
		// command can coincide, and a snapshot fetched earlier must not land after a later one.
		// (They wait for each other rather than skip: whoever polls has, when it returns,
		// published a snapshot at least as new as its call.)
		sess.polling.Lock()
		defer sess.polling.Unlock()
		cl, err := sess.get()
		if err != nil {
			setConnErr("waiting for " + p.sockPath + "...")
			return
		}
		s, err := cl.Snapshot()
		if err != nil {
			sess.drop(cl)
			// Retry once immediately in case a new child demo just rebound the socket.
			if cl2, err2 := sess.get(); err2 == nil {
				if s2, err3 := cl2.Snapshot(); err3 == nil {
					setConnErr("")
					setSnap(s2)
					return
				}
				sess.drop(cl2)
			}
			setConnErr("reconnecting...")
			return
		}
		setConnErr("")
		setSnap(s)
	}
	// Commands answer input, and the target may take a while (or forever) to answer: they run
	// off the UI goroutine so the DevTools window itself always stays responsive.
	background := func(fn func()) {
		if services != nil {
			services.SpawnWorker(context.Background(), func(context.Context) { fn() })
		} else {
			go fn()
		}
	}

	matrix.UseEffect(c, func() matrix.Cleanup {
		sess.open()
		// The first poll, like every other exchange with the target, runs off the UI
		// goroutine: dialing and waiting for the first snapshot can each take seconds (a target
		// stopped in a debugger accepts and never answers), and the window must come up and
		// take input meanwhile.
		background(poll)
		return sess.close
	}, matrix.OnMount)

	matrix.UseInterval(c, 100*time.Millisecond, poll)

	var data devToolsData
	data.title = "Matrix DevTools Pro (Remote: " + p.sockPath + ")"
	data.onClose = app.Quit
	data.setFlash = func(v bool) {
		background(func() {
			cl, err := sess.get()
			if err != nil {
				return
			}
			if err := cl.SetPaintFlashing(v); err != nil {
				sess.drop(cl)
				return
			}
			poll()
		})
	}
	data.setHighlight = func(r *term.Rect) {
		var rect *term.Rect
		if r != nil {
			cp := *r
			rect = &cp
		}
		seq := sess.hlSeq.Add(1)
		background(func() {
			cl, err := sess.get()
			if err != nil || sess.hlSeq.Load() != seq {
				return
			}
			if err := cl.SetHighlightRect(rect); err != nil {
				sess.drop(cl)
			}
		})
	}
	if snap != nil {
		data.metrics = snap.Metrics
		data.tree = inspectFromRemote(snap.Tree)
		data.paintFlashing = snap.PaintFlashing
	}

	statusCol := th.Success
	statusTxt := "CONNECTED"
	if connErr != "" {
		statusCol = th.Warning
		statusTxt = strings.ToUpper(connErr)
	}

	return matrix.Col(
		matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), BG: th.Canvas}},
		matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), BG: th.SurfaceElevated, Padding: style.PadXY(1, 0), JustifyContent: style.JustifySpaceBetween, NoShrink: true}},
			matrix.Text(data.title, style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapTruncate}),
			matrix.Text(statusTxt, style.Style{FG: statusCol, Attrs: style.AttrBold, NoShrink: true}),
		),
		matrix.FC(devToolsBodyComponent, data),
	)
}

// RunRemoteTUI launches the standalone full-screen DevTools Pro TUI, waiting for and
// automatically reconnecting to sockPath whenever a Matrix app starts or switches demos.
func RunRemoteTUI(sockPath string) error {
	if sockPath == "" {
		return errors.New("devtools: empty unix socket path")
	}
	return matrix.RunWith(
		RemoteApp(nil, sockPath),
		matrix.WithTitle("Matrix DevTools Pro — "+sockPath),
		matrix.WithoutDevTools(),
	)
}
