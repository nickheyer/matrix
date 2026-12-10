package neo_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/neo"
	"github.com/nickheyer/matrix/term"
)

func TestPinKeyBurstWithoutFlush(t *testing.T) {
	var last, completed string
	app := func(c *matrix.Ctx) matrix.Node {
		pin, setPin := matrix.UseState(c, "")
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.PinInput(neo.PinInputProps{
				Value: pin, Count: 4, FocusID: "pin", AutoFocus: true,
				OnChange:   func(s string) { last = s; setPin(s) },
				OnComplete: func(s string) { completed = s },
			}))
	}
	h, err := harness.New(app, 60, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Flush()

	injectNoFlush(h, runeKeys("1234")...)
	if last != "1234" || completed != "1234" {
		t.Fatalf("pin burst = %q (complete %q), want 1234", last, completed)
	}
	injectNoFlush(h, repeatKey(term.KeyBackspace, 4)...)
	if last != "" {
		t.Fatalf("pin backspace burst left %q, want empty", last)
	}
	// Reference NeoPin: ArrowUp/ArrowDown step the active digit.
	injectNoFlush(h, term.KeyEvent{Key: term.KeyUp}, term.KeyEvent{Key: term.KeyUp}, term.KeyEvent{Key: term.KeyDown})
	if last != "1" {
		t.Fatalf("pin arrow stepping = %q, want 1", last)
	}
}

// A pasted one-time code keeps only the characters that fill cells: the space or separator a
// code is usually displayed with does not take a cell and push the last digit out.
func TestPinInputPasteSkipsSpacesAndSeparators(t *testing.T) {
	for _, code := range []string{"123 456", "123-456", " 12 34 56\n"} {
		var completed string
		h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
			return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
				neo.PinInput(neo.PinInputProps{Count: 3, Groups: 2, FocusID: "pin", AutoFocus: true,
					OnComplete: func(s string) { completed = s }}))
		}, 60, 8)
		if err != nil {
			t.Fatal(err)
		}
		h.Flush()
		h.Paste(code)
		if completed != "123456" {
			t.Fatalf("pasting %q completed with %q, want 123456", code, completed)
		}
		h.Close()
	}
}

// A key event carrying a control character or white space fills no cell, as pasting one
// does not: such a character is invisible in the cell yet would complete the code.
func TestPinInputIgnoresControlAndSpaceRunes(t *testing.T) {
	var last string
	changes := 0
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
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
