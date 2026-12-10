//go:build devtools

package matrix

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

	ifiber "github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// DevToolsHookSnapshot captures a read-only representation of a single Hook slot.
type DevToolsHookSnapshot struct {
	Index int
	Kind  string
	Value string
}

// DevToolsFiberNode is the JSON-serializable representation of a mounted Fiber node.
type DevToolsFiberNode struct {
	ID               uint64                 `json:"id"`
	Name             string                 `json:"name"`
	Key              string                 `json:"key,omitempty"`
	Hidden           bool                   `json:"hidden,omitempty"`
	Strict           bool                   `json:"strict,omitempty"`
	DevTools         bool                   `json:"devtools,omitempty"`
	HookCount        int                    `json:"hook_count"`
	Hooks            []DevToolsHookSnapshot `json:"hooks,omitempty"`
	RenderCount      uint64                 `json:"renders"`
	ActualDuration   int64                  `json:"actual_ns"`
	TreeBaseDuration int64                  `json:"tree_ns"`
	Rect             *term.Rect             `json:"rect,omitempty"`
	Children         []*DevToolsFiberNode   `json:"children,omitempty"`
}

// DevToolsSnapshot is the telemetry payload returned by the Unix-socket DevTools server.
type DevToolsSnapshot struct {
	Metrics       MetricsSnapshot    `json:"metrics"`
	Tree          *DevToolsFiberNode `json:"tree,omitempty"`
	PaintFlashing bool               `json:"paint_flashing"`
	WindowSize    term.Rect          `json:"window_size"`
}

type dtRPCRequest struct {
	Cmd     string     `json:"cmd"`
	Enabled bool       `json:"enabled,omitempty"`
	Rect    *term.Rect `json:"rect,omitempty"`
}

type dtRPCResponse struct {
	OK       bool              `json:"ok"`
	Error    string            `json:"error,omitempty"`
	Snapshot *DevToolsSnapshot `json:"snapshot,omitempty"`
}

// DevToolsServer exposes a live [*Engine] over a Unix domain socket so an
// external terminal can attach via `$MATRIX_DEVTOOLS_ATTACH` without covering
// any cell of the target application.
type DevToolsServer struct {
	eng      *Engine
	sockPath string
	sockInfo os.FileInfo
	ln       net.Listener
	closeCh  chan struct{}
	once     sync.Once
	wg       sync.WaitGroup
	mu       sync.Mutex
	conns    map[net.Conn]struct{}
	closed   bool
	limits   remoteLimits
}

type remoteLimits struct {
	maxConns     int
	idleTimeout  time.Duration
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

// ServeDevToolsUnix starts a Unix-domain-socket DevTools Pro server attached to eng.
func ServeDevToolsUnix(eng *Engine, sockPath string) (*DevToolsServer, error) {
	return serveDevToolsUnix(eng, sockPath, remoteLimits{})
}

func serveDevToolsUnix(eng *Engine, sockPath string, limits remoteLimits) (*DevToolsServer, error) {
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

	s := &DevToolsServer{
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

func listenUnix(sockPath string) (net.Listener, os.FileInfo, error) {
	switch fi, err := os.Lstat(sockPath); {
	case err == nil && fi.Mode()&fs.ModeSocket == 0:
		return nil, nil, fmt.Errorf("devtools: %q exists and is not a socket; refusing to replace it", sockPath)
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return nil, nil, fmt.Errorf("devtools: stat %q: %w", sockPath, err)
	}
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

func sunPathMax() int {
	switch goruntime.GOOS {
	case "linux", "android", "windows":
		return 107
	}
	return 103
}

func listenUnixPrivately(sockPath string) (net.Listener, error) {
	if goruntime.GOOS == "windows" {
		return nil, errors.New("devtools: not available on windows")
	}
	dir, err := os.MkdirTemp(filepath.Dir(sockPath), ".mdt-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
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

func (s *DevToolsServer) removeSocket() {
	if cur, err := os.Lstat(s.sockPath); err == nil && os.SameFile(cur, s.sockInfo) {
		_ = os.Remove(s.sockPath)
	}
}

// Addr returns the Unix socket path this server is listening on.
func (s *DevToolsServer) Addr() string {
	return s.sockPath
}

// Close shuts down the Unix socket listener, closes all active client connections,
// and removes the socket file (unless another server has taken the path over since).
func (s *DevToolsServer) Close() error {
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

func (s *DevToolsServer) acceptLoop() {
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
			_ = conn.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
			_ = json.NewEncoder(conn).Encode(dtRPCResponse{OK: false, Error: errTooManyConns})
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

const errTooManyConns = "devtools: too many connections"

func (s *DevToolsServer) handleConn(conn net.Conn) {
	limits := s.limits.withDefaults()
	in := &failNotingReader{r: conn}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(conn)
	respond := func(resp dtRPCResponse) bool {
		_ = conn.SetWriteDeadline(time.Now().Add(limits.writeTimeout))
		return enc.Encode(resp) == nil
	}
	for {
		_ = conn.SetReadDeadline(time.Now().Add(limits.idleTimeout))
		if !sc.Scan() {
			break
		}
		if in.err != nil && in.err != io.EOF {
			break
		}
		var req dtRPCRequest
		var resp dtRPCResponse
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			resp = dtRPCResponse{OK: false, Error: err.Error()}
		} else {
			switch req.Cmd {
			case "ping":
				resp = dtRPCResponse{OK: true}
			case "snapshot":
				resp = dtRPCResponse{OK: true, Snapshot: &DevToolsSnapshot{
					Metrics:       s.eng.MetricsSnapshot(),
					Tree:          remoteFiberFromSnapshot(s.treeSnapshot()),
					PaintFlashing: s.eng.PaintFlashing(),
					WindowSize:    s.eng.WindowSize(),
				}}
			case "set_paint_flashing":
				s.eng.SetPaintFlashing(req.Enabled)
				resp = dtRPCResponse{OK: true}
			case "set_highlight":
				s.eng.SetHighlightRect(req.Rect)
				resp = dtRPCResponse{OK: true}
			case "clear_highlight":
				s.eng.SetHighlightRect(nil)
				resp = dtRPCResponse{OK: true}
			default:
				resp = dtRPCResponse{OK: false, Error: "unknown cmd: " + req.Cmd}
			}
		}
		if !respond(resp) {
			return
		}
	}
	if err := sc.Err(); err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
		respond(dtRPCResponse{OK: false, Error: err.Error()})
	}
}

func (s *DevToolsServer) treeSnapshot() *ifiber.Snapshot {
	tree := s.eng.raw.FiberTreeSnapshot()
	for i := 0; tree == nil && i < 50; i++ {
		select {
		case <-s.closeCh:
			return nil
		case <-time.After(5 * time.Millisecond):
		}
		tree = s.eng.raw.FiberTreeSnapshot()
	}
	return tree
}

func remoteFiberFromSnapshot(s *ifiber.Snapshot) *DevToolsFiberNode {
	if s == nil {
		return nil
	}
	var rect *term.Rect
	if s.HasBounds {
		r := s.Bounds
		rect = &r
	}
	var hooks []DevToolsHookSnapshot
	if len(s.Hooks) > 0 {
		hooks = make([]DevToolsHookSnapshot, len(s.Hooks))
		for i, h := range s.Hooks {
			hooks[i] = DevToolsHookSnapshot{Index: h.Index, Kind: h.Kind, Value: h.Value}
		}
	}
	n := &DevToolsFiberNode{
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

func inspectFromRemote(r *DevToolsFiberNode) *inspectNode {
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

const remoteCallTimeout = 2 * time.Second

var errRemoteBroken = errors.New("devtools: remote connection is broken")

// DevToolsClient connects to a running Matrix app's DevTools Unix domain socket.
// It is safe for concurrent use.
type DevToolsClient struct {
	mu       sync.Mutex
	conn     net.Conn
	sc       *bufio.Scanner
	enc      *json.Encoder
	broken   atomic.Bool
	sockPath string
}

// ConnectDevToolsUnix dials a Matrix DevTools Unix domain socket at sockPath.
func ConnectDevToolsUnix(sockPath string) (*DevToolsClient, error) {
	conn, err := net.DialTimeout("unix", sockPath, 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("devtools: dial unix %q: %w", sockPath, err)
	}
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	return &DevToolsClient{
		conn:     conn,
		sc:       sc,
		enc:      json.NewEncoder(conn),
		sockPath: sockPath,
	}, nil
}

// Close closes the remote DevTools socket connection.
func (c *DevToolsClient) Close() error {
	c.broken.Store(true)
	return c.conn.Close()
}

func (c *DevToolsClient) call(req dtRPCRequest) (dtRPCResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.broken.Load() {
		return dtRPCResponse{}, errRemoteBroken
	}
	fail := func(err error) (dtRPCResponse, error) {
		c.broken.Store(true)
		_ = c.conn.Close()
		return dtRPCResponse{}, err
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
	var resp dtRPCResponse
	if err := json.Unmarshal(c.sc.Bytes(), &resp); err != nil {
		return fail(err)
	}
	if !resp.OK {
		return resp, errors.New(resp.Error)
	}
	return resp, nil
}

// Ping checks liveness of the remote DevTools server.
func (c *DevToolsClient) Ping() error {
	_, err := c.call(dtRPCRequest{Cmd: "ping"})
	return err
}

// Snapshot fetches the latest metrics, Fiber tree, Hook states, and Commit Flamegraph from the target app.
func (c *DevToolsClient) Snapshot() (*DevToolsSnapshot, error) {
	resp, err := c.call(dtRPCRequest{Cmd: "snapshot"})
	if err != nil {
		return nil, err
	}
	if resp.Snapshot == nil {
		return nil, errors.New("devtools: empty snapshot response")
	}
	return resp.Snapshot, nil
}

// SetPaintFlashing toggles Paint Flashing mode on the remote Matrix application.
func (c *DevToolsClient) SetPaintFlashing(enabled bool) error {
	_, err := c.call(dtRPCRequest{Cmd: "set_paint_flashing", Enabled: enabled})
	return err
}

// SetHighlightRect highlights (or clears when nil) a bounding box on the remote Matrix application.
func (c *DevToolsClient) SetHighlightRect(r *term.Rect) error {
	if r == nil {
		_, err := c.call(dtRPCRequest{Cmd: "clear_highlight"})
		return err
	}
	_, err := c.call(dtRPCRequest{Cmd: "set_highlight", Rect: r})
	return err
}

// DevToolsRemoteApp returns a full-screen Matrix root component that inspects a remote app
// via client, or automatically dials/reconnects to sockPath when client is nil.
func DevToolsRemoteApp(client *DevToolsClient, sockPath string) func(*Ctx) Node {
	return func(c *Ctx) Node {
		return FC(remoteDevToolsComponent, remoteAppProps{client: client, sockPath: sockPath})
	}
}

type remoteAppProps struct {
	client   *DevToolsClient
	sockPath string
}

type remoteSession struct {
	mu       sync.Mutex
	client   *DevToolsClient
	owns     bool
	sockPath string
	closed   bool
	hlSeq    atomic.Uint64
	polling  sync.Mutex
	dial     func(sockPath string) (*DevToolsClient, error)
}

func (s *remoteSession) get() (*DevToolsClient, error) {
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
		dial = ConnectDevToolsUnix
	}
	cl, err := dial(path)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.closed:
		_ = cl.Close()
		return nil, errRemoteBroken
	case s.client != nil:
		_ = cl.Close()
		return s.client, nil
	}
	s.client, s.owns = cl, true
	return cl, nil
}

func (s *remoteSession) drop(cl *DevToolsClient) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != cl {
		return
	}
	if s.owns {
		_ = cl.Close()
	}
	if s.sockPath == "" && cl.broken.Load() {
		s.sockPath = cl.sockPath
	}
	if s.sockPath != "" {
		s.client = nil
	}
}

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

func remoteDevToolsComponent(c *Ctx, p remoteAppProps) Node {
	th := UseTheme(c)
	app := UseApp(c)
	services := c.Services()
	sessRef := UseRef(c, (*remoteSession)(nil))
	if sessRef.Current == nil {
		sessRef.Current = &remoteSession{client: p.client, owns: p.client == nil, sockPath: p.sockPath}
	}
	sess := sessRef.Current
	snap, setSnap := UseState(c, (*DevToolsSnapshot)(nil))
	connErr, setConnErr := UseState(c, "waiting for app...")

	poll := func() {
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
	background := func(fn func()) {
		if services != nil {
			services.SpawnWorker(context.Background(), func(context.Context) { fn() })
		} else {
			go fn()
		}
	}

	UseEffect(c, func() Cleanup {
		sess.open()
		background(poll)
		return sess.close
	}, OnMount)

	UseInterval(c, 100*time.Millisecond, poll)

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

	return Col(
		HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), BG: th.Canvas}},
		Row(
			HostProps{Style: style.Style{Height: style.Cells(1), BG: th.SurfaceElevated, Padding: style.PadXY(1, 0), JustifyContent: style.JustifySpaceBetween, NoShrink: true}},
			Text(data.title, style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapTruncate}),
			Text(statusTxt, style.Style{FG: statusCol, Attrs: style.AttrBold, NoShrink: true}),
		),
		FC(devToolsBodyComponent, data),
	)
}

// RunDevToolsRemote launches the full-screen DevTools Pro TUI, waiting for and
// reconnecting to sockPath.
func RunDevToolsRemote(sockPath string) error {
	return RunDevToolsRemoteContext(context.Background(), sockPath)
}

// RunDevToolsRemoteContext launches the full-screen DevTools Pro TUI under ctx.
func RunDevToolsRemoteContext(ctx context.Context, sockPath string) error {
	if sockPath == "" {
		return errors.New("devtools: empty unix socket path")
	}
	return RunWithContext(
		ctx,
		DevToolsRemoteApp(nil, sockPath),
		WithTitle("Matrix DevTools Pro — "+sockPath),
		WithoutDevTools(),
	)
}
