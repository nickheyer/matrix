package devtools

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/fiber"
	"github.com/nickheyer/matrix/runtime"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// RemoteFiberNode is the JSON-serializable representation of a mounted Fiber node.
type RemoteFiberNode struct {
	ID               uint64               `json:"id"`
	Name             string               `json:"name"`
	Key              string               `json:"key,omitempty"`
	Hidden           bool                 `json:"hidden,omitempty"`
	Strict           bool                 `json:"strict,omitempty"`
	HookCount        int                  `json:"hook_count"`
	Hooks            []fiber.HookSnapshot `json:"hooks,omitempty"`
	RenderCount      uint64               `json:"renders"`
	ActualDuration   int64                `json:"actual_ns"`
	TreeBaseDuration int64                `json:"tree_ns"`
	Rect             *term.Rect           `json:"rect,omitempty"`
	Children         []*RemoteFiberNode   `json:"children,omitempty"`
}

// RemoteSnapshot is the telemetry payload returned by the Unix-socket DevTools server.
type RemoteSnapshot struct {
	Metrics       runtime.MetricsSnapshot `json:"metrics"`
	Tree          *RemoteFiberNode        `json:"tree,omitempty"`
	PaintFlashing bool                    `json:"paint_flashing"`
	WindowSize    term.Rect               `json:"window_size"`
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

// RemoteServer exposes a live runtime.Engine over a Unix domain socket so an external terminal
// can attach with `matrix-devtools attach` without covering a single cell of the app.
type RemoteServer struct {
	eng      *runtime.Engine
	sockPath string
	ln       net.Listener
	closeCh  chan struct{}
	once     sync.Once
	wg       sync.WaitGroup
	mu       sync.Mutex
	conns    map[net.Conn]struct{}
	closed   bool
}

// ServeUnix starts a Unix-domain-socket DevTools Pro server attached to eng.
func ServeUnix(eng *runtime.Engine, sockPath string) (*RemoteServer, error) {
	if eng == nil {
		return nil, errors.New("devtools: nil engine")
	}
	if sockPath == "" {
		return nil, errors.New("devtools: empty unix socket path")
	}
	_ = os.Remove(sockPath)
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		if len(sockPath) >= 104 {
			return nil, fmt.Errorf("devtools: listen unix %q (path length %d exceeds OS sun_path limit of 103 bytes; use a shorter path): %w", sockPath, len(sockPath), err)
		}
		return nil, fmt.Errorf("devtools: listen unix %q: %w", sockPath, err)
	}
	eng.SetCommitProfiling(true)

	s := &RemoteServer{
		eng:      eng,
		sockPath: sockPath,
		ln:       ln,
		closeCh:  make(chan struct{}),
		conns:    make(map[net.Conn]struct{}),
	}
	s.wg.Add(1)
	go s.acceptLoop()
	return s, nil
}

// Addr returns the Unix socket path this server is listening on.
func (s *RemoteServer) Addr() string {
	return s.sockPath
}

// Close shuts down the Unix socket listener, closes all active client connections,
// and removes the socket file.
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
		_ = os.Remove(s.sockPath)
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

func (s *RemoteServer) handleConn(conn net.Conn) {
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(conn)
	for sc.Scan() {
		var req rpcRequest
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			_ = enc.Encode(rpcResponse{OK: false, Error: err.Error()})
			continue
		}
		switch req.Cmd {
		case "ping":
			_ = enc.Encode(rpcResponse{OK: true})
		case "snapshot":
			snap := &RemoteSnapshot{
				Metrics:       s.eng.MetricsSnapshot(),
				Tree:          remoteFiberFromSnapshot(s.treeSnapshot()),
				PaintFlashing: s.eng.PaintFlashing(),
				WindowSize:    s.eng.WindowSize(),
			}
			_ = enc.Encode(rpcResponse{OK: true, Snapshot: snap})
		case "set_paint_flashing":
			s.eng.SetPaintFlashing(req.Enabled)
			_ = enc.Encode(rpcResponse{OK: true})
		case "set_highlight":
			s.eng.SetHighlightRect(req.Rect)
			_ = enc.Encode(rpcResponse{OK: true})
		case "clear_highlight":
			s.eng.SetHighlightRect(nil)
			_ = enc.Encode(rpcResponse{OK: true})
		default:
			_ = enc.Encode(rpcResponse{OK: false, Error: "unknown cmd: " + req.Cmd})
		}
	}
	// A request the scanner gave up on (longer than its 4 MiB limit) ends the connection; the
	// client is told why instead of just being hung up on.
	if err := sc.Err(); err != nil {
		_ = enc.Encode(rpcResponse{OK: false, Error: err.Error()})
	}
}

// treeSnapshot returns the application's Fiber tree as its render goroutine last captured it.
// Right after attaching there may be no capture yet (the engine takes one with its next
// frame), so the first request waits a moment for it instead of answering without a tree.
func (s *RemoteServer) treeSnapshot() *fiber.FiberSnapshot {
	tree := s.eng.FiberTreeSnapshot()
	for i := 0; tree == nil && i < 50; i++ {
		select {
		case <-s.closeCh:
			return nil
		case <-time.After(5 * time.Millisecond):
		}
		tree = s.eng.FiberTreeSnapshot()
	}
	return tree
}

func remoteFiberFromSnapshot(s *fiber.FiberSnapshot) *RemoteFiberNode {
	if s == nil {
		return nil
	}
	var rect *term.Rect
	if s.HasBounds {
		r := s.Bounds
		rect = &r
	} else if s.Rect != nil {
		r := s.Rect.Rect
		rect = &r
	}
	n := &RemoteFiberNode{
		ID:               s.ID,
		Name:             s.Name,
		Key:              s.Key,
		Hidden:           s.Hidden,
		Strict:           s.Strict,
		HookCount:        s.HookCount,
		Hooks:            s.Hooks,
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
	hlSeq    atomic.Uint64 // Latest highlight request; older ones still queued are skipped
}

// get returns the current client, dialing sockPath when there is none.
func (s *remoteSession) get() (*RemoteClient, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errRemoteBroken
	}
	if s.client != nil {
		return s.client, nil
	}
	if s.sockPath == "" {
		return nil, errors.New("no socket path")
	}
	cl, err := ConnectUnix(s.sockPath)
	if err != nil {
		return nil, err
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
		poll()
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
