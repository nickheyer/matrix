package neo_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

// pinCells is what the PinInput cells pin-cell-0..n-1 show, one rune per cell ('_' for empty).
func pinCells(t *testing.T, h *matrixtest.Harness, n int) string {
	t.Helper()
	var sb strings.Builder
	for i := range n {
		node := h.FindByTestID(fmt.Sprintf("pin-cell-%d", i))
		if node == nil {
			t.Fatalf("pin-cell-%d missing:\n%s", i, h.ScreenText())
		}
		got := '_'
		for y := node.Rect.Y; y < node.Rect.Y+node.Rect.H; y++ {
			for x := node.Rect.X; x < node.Rect.X+node.Rect.W; x++ {
				if r := h.CellAt(x, y).Rune; r > ' ' && r < 0x2500 {
					got = r
				}
			}
		}
		sb.WriteRune(got)
	}
	return sb.String()
}

// A controlled PinInput shows its Value even when that is empty: a parent that rejects what
// was typed, or holds the code at "", gets empty cells - not the rejected characters.
func TestPinInputControlledEmptyValueIsShown(t *testing.T) {
	var reported []string
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		pin, setPin := matrix.UseState(c, "")
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.PinInput(neo.PinInputProps{
				Value: pin, Count: 4, FocusID: "pin", AutoFocus: true, TestID: "pin",
				OnChange: func(s string) {
					reported = append(reported, s)
					if strings.Trim(s, "0123456789") == "" {
						setPin(s) // digits only
					}
				},
			}))
	}, 60, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Flush()

	h.Type("a")
	if len(reported) != 1 || reported[0] != "a" {
		t.Fatalf("typing a reported %q, want [a]", reported)
	}
	if got := pinCells(t, h, 4); got != "____" {
		t.Fatalf("the parent kept the code empty, but the cells show %q", got)
	}
	h.Type("7")
	if got := pinCells(t, h, 4); !strings.HasPrefix(got, "7") || strings.Contains(got, "a") {
		t.Fatalf("after the accepted 7 the cells show %q", got)
	}

	// Controlled with no OnChange at all: the cells always show Value.
	h2, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.PinInput(neo.PinInputProps{Controlled: true, Count: 4, FocusID: "pin", AutoFocus: true, TestID: "pin"}))
	}, 60, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()
	h2.Flush()
	h2.Type("12")
	if got := pinCells(t, h2, 4); got != "____" {
		t.Fatalf("a Controlled PinInput with Value \"\" shows %q", got)
	}

	// Uncontrolled: DefaultValue seeds the code and typing edits it.
	var completed string
	h3, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.PinInput(neo.PinInputProps{DefaultValue: "12", Count: 4, FocusID: "pin", AutoFocus: true, TestID: "pin",
				OnChange: func(string) {}, OnComplete: func(s string) { completed = s }}))
	}, 60, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h3.Close()
	h3.Flush()
	if got := pinCells(t, h3, 4); got != "12__" {
		t.Fatalf("DefaultValue 12 shows %q", got)
	}
	h3.Type("34")
	if got := pinCells(t, h3, 4); got != "1234" || completed != "1234" {
		t.Fatalf("typing 34 after the default shows %q (completed %q)", got, completed)
	}
}

// A key event carrying a control character or white space fills no cell, as pasting one
// does not: such a character is invisible in the cell yet would complete the code.
func TestPinInputIgnoresControlAndSpaceRunes(t *testing.T) {
	var last string
	changes := 0
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		pin, setPin := matrix.UseState(c, "")
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.PinInput(neo.PinInputProps{
				Value: pin, Count: 4, FocusID: "pin", AutoFocus: true, TestID: "pin",
				OnChange: func(s string) { changes++; last = s; setPin(s) },
			}))
	}, 60, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Flush()
	for _, r := range []rune{'\x1b', '\x00', '\t', '\n', '\u0085', '\u007f', ' ', ' '} {
		h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: r})
	}
	if changes != 0 {
		t.Fatalf("control and space runes changed the code %d times, last to %q", changes, last)
	}
	h.Type("9")
	if last != "9" {
		t.Fatalf("typing 9 after the ignored runes reported %q, want 9", last)
	}
}
