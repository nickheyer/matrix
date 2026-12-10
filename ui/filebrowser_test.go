package ui_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

func mountFileBrowser(t testing.TB, root string, opened *ui.FileEntry) *harness.Harness {
	t.Helper()
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		return ui.FileBrowser(ui.FileBrowserProps{
			RootDir:   root,
			AutoFocus: true,
			FocusID:   "fb",
			TestID:    "fb",
			Style:     style.Style{Width: style.Pct(100), Height: style.Pct(100)},
			OnOpen: func(e ui.FileEntry) {
				if opened != nil {
					*opened = e
				}
			},
		})
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// A symlink to a directory is a directory to the user (Bubbles filepicker resolves it): it must
// be listed with the directories, expand with Right, and be reported as IsDir.
func TestFileBrowserSymlinkedDirectoryIsADirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	tmp := t.TempDir()
	target := filepath.Join(tmp, "real")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "inner.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(tmp, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	var opened ui.FileEntry
	h := mountFileBrowser(t, root, &opened)
	defer h.Close()

	h.Press(term.KeyRight) // expand the (only) entry
	if !h.Contains("inner.txt") {
		t.Fatalf("symlinked directory did not expand:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEnter)
	if opened.Name != "linked" || !opened.IsDir {
		t.Fatalf("symlinked directory reported as %+v", opened)
	}
}

// Pressing '/' opens the live filter; the typed characters must go into the filter (not drive
// list navigation such as j/k/G), and Escape closes it and gives focus back to the list.
func TestFileBrowserFilterReceivesTypedText(t *testing.T) {
	tmp := t.TempDir()
	for _, n := range []string{"alpha.go", "beta.go", "gamma.md", "jkl.txt"} {
		if err := os.WriteFile(filepath.Join(tmp, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h := mountFileBrowser(t, tmp, nil)
	defer h.Close()

	h.Type("/")
	h.Type("jk")
	if h.Contains("alpha.go") || !h.Contains("jkl.txt") {
		t.Fatalf("typing after '/' did not filter the list:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEscape)
	if h.FindByTestID("fb-filter") != nil {
		t.Fatalf("Escape did not close the filter")
	}
	if got := h.Engine().ActiveFocusID(); got != "fb" {
		t.Fatalf("focus after closing filter = %q, want the list", got)
	}
	if !h.Contains("alpha.go") {
		t.Fatalf("closing the filter must clear it:\n%s", h.ScreenText())
	}
}

// BenchmarkFileBrowserFilterKeystroke measures one filter keystroke in a directory with
// many entries (filtering works on the cached listing: a keystroke does not touch the disk).
func BenchmarkFileBrowserFilterKeystroke(b *testing.B) {
	tmp := b.TempDir()
	for i := 0; i < 3000; i++ {
		if err := os.WriteFile(filepath.Join(tmp, fmt.Sprintf("file-%04d.txt", i)), nil, 0o644); err != nil {
			b.Fatal(err)
		}
	}
	h := mountFileBrowser(b, tmp, nil)
	defer h.Close()
	h.Type("/")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.Type("1")
		h.Press(term.KeyBackspace)
	}
}

// FocusID going from "" (auto) to an explicit ID must not change the component's hook order
// (UseId was only called when FocusID was empty).
func TestFileBrowserFocusIDChangeKeepsHookOrder(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "a.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var setID func(string)
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		id, sid := matrix.UseState(c, "")
		setID = sid
		return ui.FileBrowser(ui.FileBrowserProps{RootDir: tmp, FocusID: id})
	}, 60, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("changing FocusID panicked: %v", r)
			}
		}()
		setID("browser")
		h.Flush()
	}()
	if !h.Contains("a.txt") {
		t.Fatalf("file browser no longer renders after FocusID change:\n%s", h.ScreenText())
	}
}

// Left on an entry inside an expanded directory moves the selection to that directory - by
// telling the owner of the selection (OnSelect), so it also works when SelectedPath is
// controlled, where the browser's own idea of the selection counts for nothing.
func TestFileBrowserLeftSelectsParentDirectory(t *testing.T) {
	for _, controlled := range []bool{true, false} {
		tmp := t.TempDir()
		sub := filepath.Join(tmp, "sub")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, n := range []string{"inner-a.txt", "inner-b.txt"} {
			if err := os.WriteFile(filepath.Join(sub, n), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(tmp, "top.txt"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		root, _ := filepath.Abs(tmp)
		subPath := filepath.Join(root, "sub")

		var selected []ui.FileEntry
		var opened ui.FileEntry
		h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
			sel, setSel := matrix.UseState(c, "")
			p := ui.FileBrowserProps{
				RootDir:   root,
				AutoFocus: true,
				FocusID:   "fb",
				Style:     style.Style{Width: style.Pct(100), Height: style.Pct(100)},
				OnSelect: func(e ui.FileEntry) {
					selected = append(selected, e)
					setSel(e.Path)
				},
				OnOpen: func(e ui.FileEntry) { opened = e },
			}
			if controlled {
				p.SelectedPath = sel
			}
			return ui.FileBrowser(p)
		}, 60, 20)
		if err != nil {
			t.Fatal(err)
		}

		h.Press(term.KeyRight) // expand sub (the first row)
		if !h.Contains("inner-b.txt") {
			t.Fatalf("controlled=%v: sub did not expand:\n%s", controlled, h.ScreenText())
		}
		h.Press(term.KeyDown)
		h.Press(term.KeyDown) // inner-b.txt
		if n := len(selected); n == 0 || selected[n-1].Name != "inner-b.txt" {
			t.Fatalf("controlled=%v: test setup: selection is %+v", controlled, selected)
		}
		before := len(selected)

		h.Press(term.KeyLeft)
		if len(selected) != before+1 {
			t.Fatalf("controlled=%v: Left reported %d selections, want exactly one (the parent directory)", controlled, len(selected)-before)
		}
		got := selected[len(selected)-1]
		if got.Path != subPath || !got.IsDir || got.Name != "sub" || got.RelPath != "sub" {
			t.Fatalf("controlled=%v: Left selected %+v, want the directory entry of %s", controlled, got, subPath)
		}
		// The selection is really there: Enter opens (and collapses) the directory.
		h.Press(term.KeyEnter)
		if opened.Path != subPath {
			t.Fatalf("controlled=%v: after Left, Enter opened %+v, want %s", controlled, opened, subPath)
		}
		if h.Contains("inner-a.txt") {
			t.Fatalf("controlled=%v: Enter on the parent directory did not collapse it:\n%s", controlled, h.ScreenText())
		}

		// Left on a top-level entry has no parent row to go to: nothing is reported.
		h.Press(term.KeyDown) // top.txt
		before = len(selected)
		h.Press(term.KeyLeft)
		if len(selected) != before {
			t.Fatalf("controlled=%v: Left on a top-level entry reported %+v", controlled, selected[before:])
		}
		h.Close()
	}
}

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

	mounted := make(chan *harness.Harness, 1)
	go func() {
		h, err := harness.New(app, 60, 16)
		if err != nil {
			t.Error(err)
			mounted <- nil
			return
		}
		h.Flush()
		mounted <- h
	}()
	var h *harness.Harness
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
	h, err := harness.New(app, 60, 12)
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

func TestFileBrowserListsExpandsFiltersAndOpensFiles(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "alpha"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "alpha", "inside.go"), []byte("package alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "README.md"), []byte("# Hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".secret"), []byte("hidden"), 0o644); err != nil {
		t.Fatal(err)
	}

	var opened ui.FileEntry
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		return ui.FileBrowser(ui.FileBrowserProps{
			RootDir:   tmp,
			AutoFocus: true,
			FocusID:   "fb",
			TestID:    "fb",
			Style:     style.Style{Width: style.Pct(100), Height: style.Pct(100)},
			OnOpen: func(e ui.FileEntry) {
				opened = e
			},
		})
	}, 60, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	txt := h.ScreenText()
	if !strings.Contains(txt, "alpha") || !strings.Contains(txt, "README.md") {
		t.Fatalf("expected alpha dir and README.md:\n%s", txt)
	}
	if strings.Contains(txt, ".secret") {
		t.Fatalf("hidden file .secret should be excluded by default:\n%s", txt)
	}

	// Expand "alpha" with Right arrow -> reveals inside.go!
	h.SendKey(term.KeyEvent{Key: term.KeyRight})
	if !strings.Contains(h.ScreenText(), "inside.go") {
		t.Fatalf("expected inside.go after expanding alpha:\n%s", h.ScreenText())
	}

	// Move down to inside.go and press Enter to open.
	h.SendKey(term.KeyEvent{Key: term.KeyDown})
	h.SendKey(term.KeyEvent{Key: term.KeyEnter})
	if opened.Name != "inside.go" || opened.IsDir {
		t.Fatalf("expected opened inside.go, got %+v", opened)
	}

	// Press '.' to toggle hidden files -> .secret appears!
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: '.'})
	if !strings.Contains(h.ScreenText(), ".secret") {
		t.Fatalf("expected .secret visible after '.' toggle:\n%s", h.ScreenText())
	}
}

func TestFileBrowserDecorateRevealRefreshAndContextMenu(t *testing.T) {
	tmp := t.TempDir()
	sub := filepath.Join(tmp, "pkg", "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(sub, "item.go")
	if err := os.WriteFile(target, []byte("package sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var menuEntry ui.FileEntry
	var menuX, menuY int
	var setRefresh func(int)

	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		refresh, setR := matrix.UseState(c, 0)
		setRefresh = setR
		return ui.FileBrowser(ui.FileBrowserProps{
			RootDir:    tmp,
			RevealPath: filepath.Join("pkg", "sub", "item.go"),
			RefreshKey: refresh,
			HideUp:     true,
			HideSize:   true,
			AutoFocus:  true,
			FocusID:    "fb",
			TestID:     "fb",
			Style:      style.Style{Width: style.Pct(100), Height: style.Pct(100)},
			DecorateRow: func(e ui.FileEntry) ui.FileRowDecoration {
				if e.Name == "item.go" {
					return ui.FileRowDecoration{Icon: "◆", Badge: "●"}
				}
				return ui.FileRowDecoration{}
			},
			OnContextMenu: func(e ui.FileEntry, x, y int) {
				menuEntry, menuX, menuY = e, x, y
			},
		})
	}, 60, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// RevealPath expanded ancestors so item.go and its custom decoration are visible.
	if !h.Contains("item.go") || !h.Contains("◆") || !h.Contains("●") {
		t.Fatalf("expected RevealPath & DecorateRow output:\n%s", h.ScreenText())
	}
	if h.FindByTestID("fb-up") != nil {
		t.Fatalf("expected HideUp to omit parent button")
	}

	// Right-click on the item.go row triggers OnContextMenu.
	row := h.FindByTestID("fb-row-pkg/sub/item.go")
	if row == nil {
		t.Fatalf("missing row testID fb-row-pkg/sub/item.go")
	}
	r := row.Rect
	h.Engine().InjectEvent(term.MouseEvent{X: r.X + 1, Y: r.Y, Button: term.MouseRight, Action: term.MousePress})
	h.Flush()
	if menuEntry.Name != "item.go" || menuX != r.X+1 || menuY != r.Y {
		t.Fatalf("OnContextMenu got (%+v, %d, %d), want item.go at (%d, %d)", menuEntry, menuX, menuY, r.X+1, r.Y)
	}

	// Write a new file and bump RefreshKey -> appears after re-render.
	if err := os.WriteFile(filepath.Join(tmp, "fresh.go"), []byte("package tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	setRefresh(1)
	if !h.WaitFor(time.Second, func() bool { return h.Contains("fresh.go") }) {
		t.Fatalf("expected RefreshKey to reload directory:\n%s", h.ScreenText())
	}
}
