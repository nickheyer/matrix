package ui_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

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
		h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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
