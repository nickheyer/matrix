package ui_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

// slowFS gates FileBrowser directory reads: a read of a held directory blocks until release.
// A read runs on a goroutine of its own, so it starts (and lands) some time after the render
// that asked for it: tests wait for those events instead of expecting them right after Flush.
type slowFS struct {
	mu      sync.Mutex
	held    map[string]chan struct{}
	started map[string]int
	landed  map[string]int
	begun   chan struct{} // signalled (non-blocking) whenever a read starts
	changed chan struct{} // signalled (non-blocking) whenever a read lands
}

func newSlowFS(t *testing.T) *slowFS {
	fs := &slowFS{held: map[string]chan struct{}{}, started: map[string]int{}, landed: map[string]int{},
		begun: make(chan struct{}, 1), changed: make(chan struct{}, 1)}
	restoreGate := ui.GateFileBrowserReadsForTest(func(dir string) {
		fs.mu.Lock()
		fs.started[dir]++
		ch := fs.held[dir]
		fs.mu.Unlock()
		select {
		case fs.begun <- struct{}{}:
		default:
		}
		if ch != nil {
			<-ch
		}
	})
	restoreObserver := ui.ObserveFileBrowserReadsForTest(func(dir string) {
		fs.mu.Lock()
		fs.landed[dir]++
		fs.mu.Unlock()
		select {
		case fs.changed <- struct{}{}:
		default:
		}
	})
	t.Cleanup(func() {
		fs.mu.Lock()
		for dir, ch := range fs.held {
			close(ch)
			delete(fs.held, dir)
		}
		fs.mu.Unlock()
		restoreGate()
		restoreObserver()
	})
	return fs
}

// waitLanded blocks until n reads of dir have stored their listing.
func (fs *slowFS) waitLanded(t *testing.T, dir string, n int) {
	t.Helper()
	fs.wait(t, fs.landed, fs.changed, "landed", dir, n)
}

// waitStarted blocks until n reads of dir have started.
func (fs *slowFS) waitStarted(t *testing.T, dir string, n int) {
	t.Helper()
	fs.wait(t, fs.started, fs.begun, "started", dir, n)
}

func (fs *slowFS) wait(t *testing.T, counts map[string]int, signal <-chan struct{}, what, dir string, n int) {
	t.Helper()
	timeout := time.After(10 * time.Second) // only reached when the read never gets there
	for {
		fs.mu.Lock()
		got := counts[dir]
		fs.mu.Unlock()
		if got >= n {
			return
		}
		select {
		case <-signal:
		case <-timeout:
			t.Fatalf("read %d of %s never %s (%d did)", n, dir, what, got)
		}
	}
}

func (fs *slowFS) hold(dir string) {
	fs.mu.Lock()
	fs.held[dir] = make(chan struct{})
	fs.mu.Unlock()
}

func (fs *slowFS) release(dir string) {
	fs.mu.Lock()
	if ch := fs.held[dir]; ch != nil {
		close(ch)
		delete(fs.held, dir)
	}
	fs.mu.Unlock()
}

func (fs *slowFS) reads(dir string) int {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return fs.started[dir]
}

// A directory that takes long to read (huge, on a network mount, on a disk that is spinning up)
// or never answers must not freeze the application: the browser renders at once with a
// placeholder, stays interactive, and shows the listing when the read has finished.
func TestFileBrowserSlowDirectoryDoesNotBlockTheUI(t *testing.T) {
	root := t.TempDir()
	root, _ = filepath.EvalSymlinks(root)
	for _, name := range []string{"alpha.txt", "beta.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "guide.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	fs := newSlowFS(t)
	fs.hold(root) // the first read of the root never returns until released

	var setLabel func(string)
	app := func(c *matrix.Ctx) matrix.Node {
		label, set := matrix.UseState(c, "idle")
		setLabel = set
		return matrix.Col(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.Text("status: "+label),
			ui.FileBrowser(ui.FileBrowserProps{RootDir: root, FocusID: "fb", AutoFocus: true, TestID: "fb",
				Style: style.Style{FlexGrow: 1}}),
		)
	}

	mounted := make(chan *matrixtest.Harness, 1)
	go func() {
		h, err := matrixtest.New(app, 60, 16)
		if err != nil {
			t.Error(err)
			mounted <- nil
			return
		}
		h.Flush()
		mounted <- h
	}()
	var h *matrixtest.Harness
	select {
	case h = <-mounted:
	case <-time.After(10 * time.Second): // only reached when the mount waits for the held read
		t.Fatalf("mounting a FileBrowser on a directory that does not answer blocked the UI goroutine")
	}
	if h == nil {
		t.FailNow()
	}
	defer h.Close()
	if !h.Contains("Loading") || h.Contains("alpha.txt") {
		t.Fatalf("expected a loading placeholder while the directory is being read:\n%s", h.ScreenText())
	}
	if !h.Contains("0 items") {
		t.Fatalf("the placeholder must not count as an item:\n%s", h.ScreenText())
	}

	// The application keeps running while the read is stuck.
	setLabel("busy elsewhere")
	h.Press(term.KeyDown)
	h.Press(term.KeyEnter)
	h.Flush()
	if !h.Contains("status: busy elsewhere") {
		t.Fatalf("the application did not keep rendering while a directory read was pending:\n%s", h.ScreenText())
	}

	fs.release(root)
	fs.waitLanded(t, root, 1)
	h.Flush()
	if !h.Contains("alpha.txt") || !h.Contains("docs") {
		t.Fatalf("the listing did not appear after the read finished:\n%s", h.ScreenText())
	}
	if h.Contains("Loading") || !h.Contains("3 items") {
		t.Fatalf("placeholder left behind or wrong item count:\n%s", h.ScreenText())
	}

	// Refreshing a directory that is slow again: expanding "docs" re-reads the visible tree. The
	// root's new read hangs, yet the action completes at once, showing the listing it already
	// has plus the (fast) sub-directory; what changed on disk shows up when the read lands.
	if err := os.WriteFile(filepath.Join(root, "created-later.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	fs.hold(root)
	before := fs.reads(root)
	acted := make(chan struct{})
	go func() {
		h.Press(term.KeyRight) // "docs" is the first row: expand it
		h.Flush()
		close(acted)
	}()
	select {
	case <-acted:
	case <-time.After(10 * time.Second): // only reached when the action waits for the held read
		t.Fatalf("expanding a folder blocked the UI goroutine on the re-read of a slow directory")
	}
	fs.waitLanded(t, filepath.Join(root, "docs"), 1)
	h.Flush()
	if !h.Contains("guide.md") {
		t.Fatalf("expanded folder not shown while the parent is being re-read:\n%s", h.ScreenText())
	}
	if !h.Contains("alpha.txt") || h.Contains("Loading") {
		t.Fatalf("the previous listing must stay on screen while it is refreshed:\n%s", h.ScreenText())
	}
	if h.Contains("created-later.txt") {
		t.Fatalf("test setup: the held read cannot have finished")
	}
	// The refresh started the re-read on its own goroutine; once it has started (and hangs), no
	// other read of root can start before it lands.
	fs.waitStarted(t, root, before+1)
	if fs.reads(root) != before+1 {
		t.Fatalf("root was read %d times for one refresh, want 1", fs.reads(root)-before)
	}
	// More actions while the read hangs must not pile up further reads of the same directory.
	h.Press(term.KeyDown)
	h.Press(term.KeyUp)
	h.Flush()
	if fs.reads(root) != before+1 {
		t.Fatalf("navigation started %d more reads of a directory that is already being read", fs.reads(root)-before-1)
	}
	fs.release(root)
	fs.waitLanded(t, root, 2)
	h.Flush()
	if !h.Contains("created-later.txt") {
		t.Fatalf("the refreshed listing never arrived:\n%s", h.ScreenText())
	}
	if n := strings.Count(h.ScreenText(), "alpha.txt"); n != 1 {
		t.Fatalf("alpha.txt shown %d times after refresh:\n%s", n, h.ScreenText())
	}
}

// A read that finishes while the browser is hidden (an inactive tab kept alive in an Activity)
// must be on screen when the browser is shown again.
func TestFileBrowserReadLandingWhileHiddenShowsOnReveal(t *testing.T) {
	root := t.TempDir()
	root, _ = filepath.EvalSymlinks(root)
	if err := os.WriteFile(filepath.Join(root, "report.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	fs := newSlowFS(t)
	fs.hold(root)

	var setVisible func(bool)
	app := func(c *matrix.Ctx) matrix.Node {
		visible, set := matrix.UseState(c, true)
		setVisible = set
		mode := matrix.ActivityVisible
		if !visible {
			mode = matrix.ActivityHidden
		}
		return matrix.Col(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.Activity(mode,
				ui.FileBrowser(ui.FileBrowserProps{RootDir: root, FocusID: "fb", Style: style.Style{FlexGrow: 1}}),
			),
		)
	}
	h, err := matrixtest.New(app, 60, 12)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Flush()
	if !h.Contains("Loading") {
		t.Fatalf("expected the placeholder first:\n%s", h.ScreenText())
	}
	setVisible(false)
	h.Flush()
	fs.release(root)
	fs.waitLanded(t, root, 1) // the read lands while the browser is hidden
	h.Flush()
	setVisible(true)
	h.Flush()
	if !h.Contains("report.txt") || h.Contains("Loading") {
		t.Fatalf("the listing read while hidden is not shown after reveal:\n%s", h.ScreenText())
	}
}
