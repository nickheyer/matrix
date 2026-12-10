package ui_test

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

// The j, k and G shortcuts of a list or table are those keys on their own. With Ctrl, Alt or
// Super held they are other keys - Ctrl+K opens the command palette of the standard keymap -
// and are left for whoever binds them.
func TestVirtualListAndTableLeaveModifiedLetterKeysAlone(t *testing.T) {
	type widget struct {
		name string
		node func(selected int, onSelect func(int)) matrix.Node
	}
	widgets := []widget{
		{"VirtualList", func(selected int, onSelect func(int)) matrix.Node {
			return ui.VirtualList(ui.VirtualListProps{
				ItemCount: 50, Selected: selected, OnSelect: onSelect, AutoFocus: true,
				Style:     style.Style{Height: style.Cells(6)},
				RenderRow: func(i int, _ bool) matrix.Node { return matrix.Text(fmt.Sprintf("row-%02d", i)) },
			})
		}},
		{"VirtualTable", func(selected int, onSelect func(int)) matrix.Node {
			return ui.VirtualTable(ui.VirtualTableProps{
				Columns:  []ui.Column{{Key: "a", Title: "A", Width: style.Cells(12)}},
				RowCount: 50, Selected: selected, OnSelect: onSelect, AutoFocus: true,
				Style: style.Style{Width: style.Cells(30), Height: style.Cells(8)},
				CellValue: func(row int, _ string) (string, style.Color, style.TextAttr) {
					return fmt.Sprintf("cell-%02d", row), style.NoColor, 0
				},
			})
		}},
	}
	for _, w := range widgets {
		t.Run(w.name, func(t *testing.T) {
			selected := 10
			var passed []string // keys that reached a global subscriber
			h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
				sel, setSel := matrix.UseState(c, 10)
				selected = sel
				matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
					if ev.Key == term.KeyRune {
						passed = append(passed, fmt.Sprintf("%d+%c", ev.Mod, ev.Rune))
					}
				})
				return w.node(sel, setSel)
			}, 30, 10)
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()

			for _, mod := range []term.ModMask{term.ModCtrl, term.ModAlt, term.ModSuper, term.ModCtrl | term.ModShift} {
				for _, r := range []rune{'j', 'k', 'G'} {
					passed = passed[:0]
					h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: r, Mod: mod})
					if selected != 10 {
						t.Fatalf("mod %d + %c moved the selection to %d", mod, r, selected)
					}
					if len(passed) != 1 {
						t.Fatalf("mod %d + %c did not reach the application's key subscriber (seen: %v)", mod, r, passed)
					}
				}
			}

			// On their own they move the selection as before; G may arrive with Shift reported.
			h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'j'})
			if selected != 11 {
				t.Fatalf("j: selection %d, want 11", selected)
			}
			h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'k'})
			h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'k'})
			if selected != 9 {
				t.Fatalf("k k: selection %d, want 9", selected)
			}
			h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'G', Mod: term.ModShift})
			if selected != 49 {
				t.Fatalf("Shift+G: selection %d, want 49", selected)
			}
			h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'k'})
			h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'G'})
			if selected != 49 {
				t.Fatalf("G: selection %d, want 49", selected)
			}
		})
	}
}
