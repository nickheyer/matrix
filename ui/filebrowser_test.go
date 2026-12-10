package ui_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

func mountFileBrowser(t testing.TB, root string, opened *ui.FileEntry) *matrixtest.Harness {
	t.Helper()
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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
