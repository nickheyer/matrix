package ui_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui"
)

// assertWheelBurstEquivalent mounts the same UI twice and checks that n wheel notches delivered
// in ONE input burst (several events handled before the next render, as the runtime does for a
// fast scroll / touchpad) leave the screen exactly as n separately rendered notches do.
func assertWheelBurstEquivalent(t *testing.T, w, hgt int, root func(c *matrix.Ctx) matrix.Node, prep func(h *matrixtest.Harness), x, y int, action term.MouseAction, n int) {
	t.Helper()
	mount := func() *matrixtest.Harness {
		h, err := matrixtest.New(root, w, hgt)
		if err != nil {
			t.Fatal(err)
		}
		if prep != nil {
			prep(h)
		}
		return h
	}
	sig := func(h *matrixtest.Harness) string { return screenSignature(h, w, hgt) }
	sep := mount()
	defer sep.Close()
	for i := 0; i < n; i++ {
		sep.Engine().InjectEvent(term.MouseEvent{X: x, Y: y, Action: action})
		sep.Flush()
	}
	burst := mount()
	defer burst.Close()
	initial := sig(burst)
	for i := 0; i < n; i++ {
		burst.Engine().InjectEvent(term.MouseEvent{X: x, Y: y, Action: action})
	}
	burst.Flush()
	if sig(sep) == initial {
		t.Fatalf("test setup: %d separate notches did not change the screen", n)
	}
	if sig(burst) != sig(sep) {
		t.Fatalf("%d wheel notches in one burst != %d separate notches\nburst:\n%s\nseparate:\n%s",
			n, n, burst.ScreenText(), sep.ScreenText())
	}
}

// screenSignature captures glyphs and background colours (highlight moves change only BG).
func screenSignature(h *matrixtest.Harness, w, hgt int) string {
	var sb strings.Builder
	for y := 0; y < hgt; y++ {
		for x := 0; x < w; x++ {
			c := h.CellAt(x, y)
			fmt.Fprintf(&sb, "%c%v|", c.Rune, c.BG)
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

func lines(n int, prefix string) []matrix.Node {
	out := make([]matrix.Node, n)
	for i := range out {
		out[i] = matrix.Text(fmt.Sprintf("%s-%02d", prefix, i)).WithKey(fmt.Sprint(i))
	}
	return out
}

func TestWheelBurstScrollView(t *testing.T) {
	assertWheelBurstEquivalent(t, 30, 10, func(c *matrix.Ctx) matrix.Node {
		return ui.ScrollView(ui.ScrollViewProps{Style: style.Style{Height: style.Cells(10), Width: style.Cells(30)}}, lines(60, "L")...)
	}, nil, 3, 3, term.MouseWheelDown, 2)
}

func TestWheelBurstFixedVirtualList(t *testing.T) {
	assertWheelBurstEquivalent(t, 30, 10, func(c *matrix.Ctx) matrix.Node {
		return ui.VirtualList(ui.VirtualListProps{
			ItemCount: 100,
			Style:     style.Style{Height: style.Cells(10)},
			RenderRow: func(i int, _ bool) matrix.Node { return matrix.Text(fmt.Sprintf("row %d", i)) },
		})
	}, nil, 3, 3, term.MouseWheelDown, 2)
}

func TestWheelBurstVirtualTable(t *testing.T) {
	root := func(c *matrix.Ctx) matrix.Node {
		return ui.VirtualTable(ui.VirtualTableProps{
			Columns:  []ui.Column{{Key: "a", Title: "A", Width: style.Cells(30)}, {Key: "b", Title: "B", Width: style.Cells(30)}},
			RowCount: 100,
			Style:    style.Style{Width: style.Cells(40), Height: style.Cells(12)},
			CellValue: func(r int, k string) (string, style.Color, style.TextAttr) {
				return fmt.Sprintf("%s%d", k, r), style.NoColor, 0
			},
		})
	}
	t.Run("vertical", func(t *testing.T) {
		assertWheelBurstEquivalent(t, 40, 12, root, nil, 5, 5, term.MouseWheelDown, 2)
	})
	t.Run("horizontal", func(t *testing.T) {
		assertWheelBurstEquivalent(t, 40, 12, root, nil, 5, 5, term.MouseWheelRight, 2)
	})
}

func TestWheelBurstModalBody(t *testing.T) {
	assertWheelBurstEquivalent(t, 60, 20, func(c *matrix.Ctx) matrix.Node {
		return ui.Modal(ui.ModalProps{Open: true, Title: "Long", Height: style.Cells(12)}, lines(40, "M")...)
	}, nil, 30, 10, term.MouseWheelDown, 2)
}

func TestWheelBurstCommandPalette(t *testing.T) {
	cmds := make([]ui.Command, 30)
	for i := range cmds {
		cmds[i] = ui.Command{ID: fmt.Sprint(i), Title: fmt.Sprintf("Command %02d", i)}
	}
	assertWheelBurstEquivalent(t, 80, 30, func(c *matrix.Ctx) matrix.Node {
		return ui.CommandPalette(ui.CommandPaletteProps{Open: true, Commands: cmds})
	}, nil, 40, 8, term.MouseWheelDown, 2) // the gap row above the list: no option is hovered
}

func TestWheelBurstSelectPopup(t *testing.T) {
	opts := make([]ui.SelectOption, 30)
	for i := range opts {
		opts[i] = ui.SelectOption{Value: fmt.Sprint(i), Label: fmt.Sprintf("Option %02d", i)}
	}
	assertWheelBurstEquivalent(t, 60, 24, func(c *matrix.Ctx) matrix.Node {
		return ui.Select(ui.SelectProps{Options: opts, Value: "0", TestID: "sel"})
	}, func(h *matrixtest.Harness) { h.ClickTestID("sel") }, 30, 12, term.MouseWheelDown, 2)
}

func TestWheelBurstComboboxDropdown(t *testing.T) {
	opts := make([]ui.ComboboxOption, 30)
	for i := range opts {
		opts[i] = ui.ComboboxOption{Value: fmt.Sprint(i), Label: fmt.Sprintf("Choice %02d", i)}
	}
	assertWheelBurstEquivalent(t, 60, 24, func(c *matrix.Ctx) matrix.Node {
		return ui.Combobox(ui.ComboboxProps{Options: opts, AutoFocus: true, Style: style.Style{Width: style.Cells(30)}})
	}, func(h *matrixtest.Harness) { h.Press(term.KeyDown) }, 5, 6, term.MouseWheelDown, 2)
}

func TestWheelBurstScrollbar(t *testing.T) {
	// Wheel over the scrollbar column of a VirtualList.
	assertWheelBurstEquivalent(t, 30, 10, func(c *matrix.Ctx) matrix.Node {
		return ui.VirtualList(ui.VirtualListProps{
			ItemCount:  100,
			ShowScroll: true,
			Style:      style.Style{Width: style.Cells(30), Height: style.Cells(10)},
			RenderRow:  func(i int, _ bool) matrix.Node { return matrix.Text(fmt.Sprintf("row %d", i)) },
		})
	}, nil, 29, 4, term.MouseWheelDown, 2)
}
