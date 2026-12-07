package devtools

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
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
				Tree:          remoteFiberFromSnapshot(s.eng.FiberTreeSnapshot()),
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
}

func remoteFiberFromSnapshot(s *fiber.FiberSnapshot) *RemoteFiberNode {
	if s == nil {
		return nil
	}
	var rect *term.Rect
	if s.Rect != nil {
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

// RemoteClient connects to a running Matrix app's DevTools Unix domain socket.
type RemoteClient struct {
	mu   sync.Mutex
	conn net.Conn
	sc   *bufio.Scanner
	enc  *json.Encoder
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
		conn: conn,
		sc:   sc,
		enc:  json.NewEncoder(conn),
	}, nil
}

// Close closes the remote DevTools socket connection.
func (c *RemoteClient) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		return c.conn.Close()
	}
	return nil
}

func (c *RemoteClient) call(req rpcRequest) (rpcResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.enc.Encode(req); err != nil {
		return rpcResponse{}, err
	}
	if !c.sc.Scan() {
		if err := c.sc.Err(); err != nil {
			return rpcResponse{}, err
		}
		return rpcResponse{}, errors.New("devtools: remote closed connection")
	}
	var resp rpcResponse
	if err := json.Unmarshal(c.sc.Bytes(), &resp); err != nil {
		return rpcResponse{}, err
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

func remoteDevToolsComponent(c *matrix.Ctx, p remoteAppProps) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)
	clientRef := matrix.UseRef(c, p.client)
	ownsClientRef := matrix.UseRef(c, p.client == nil)
	snap, setSnap := matrix.UseState(c, (*RemoteSnapshot)(nil))
	connErr, setConnErr := matrix.UseState(c, "waiting for app...")

	getClient := func() (*RemoteClient, error) {
		if clientRef.Current != nil {
			return clientRef.Current, nil
		}
		if p.sockPath == "" {
			return nil, errors.New("no socket path")
		}
		cl, err := ConnectUnix(p.sockPath)
		if err != nil {
			return nil, err
		}
		clientRef.Current = cl
		ownsClientRef.Current = true
		return cl, nil
	}

	dropClient := func() {
		if clientRef.Current != nil && ownsClientRef.Current {
			_ = clientRef.Current.Close()
		}
		if p.sockPath != "" {
			clientRef.Current = nil
		}
	}

	poll := func() {
		cl, err := getClient()
		if err != nil {
			setConnErr("waiting for " + p.sockPath + "...")
			return
		}
		s, err := cl.Snapshot()
		if err != nil {
			dropClient()
			// Retry once immediately in case a new child demo just rebound the socket.
			if cl2, err2 := getClient(); err2 == nil {
				if s2, err3 := cl2.Snapshot(); err3 == nil {
					setConnErr("")
					setSnap(s2)
					return
				}
				dropClient()
			}
			setConnErr("reconnecting...")
			return
		}
		setConnErr("")
		setSnap(s)
	}

	matrix.UseEffect(c, func() matrix.Cleanup {
		poll()
		return func() {
			if clientRef.Current != nil && ownsClientRef.Current {
				_ = clientRef.Current.Close()
				clientRef.Current = nil
			}
		}
	}, matrix.OnMount)

	matrix.UseInterval(c, 100*time.Millisecond, poll)

	var data devToolsData
	data.title = "Matrix DevTools Pro (Remote: " + p.sockPath + ")"
	data.onClose = app.Quit
	data.setFlash = func(v bool) {
		if cl, err := getClient(); err == nil {
			if err := cl.SetPaintFlashing(v); err != nil {
				dropClient()
				return
			}
			poll()
		}
	}
	data.setHighlight = func(r *term.Rect) {
		if cl, err := getClient(); err == nil {
			if err := cl.SetHighlightRect(r); err != nil {
				dropClient()
			}
		}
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
