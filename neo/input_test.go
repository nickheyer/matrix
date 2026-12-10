package neo_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func TestCoverageInputEditingAndFormMethods(t *testing.T) {
	var formSnap neo.FormSnapshot
	var fieldCount int
	var unmounted bool

	app := func(c *matrix.Ctx) matrix.Node {
		showExtra, setShowExtra := matrix.UseState(c, true)
		val, setVal := matrix.UseState(c, "hello world")
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.Form(
				neo.FormProps{
					Legend: "EditForm",
					TestID: "eform",
				},
				neo.Input(neo.InputProps{
					Label:          "LeftLbl",
					LabelPlacement: neo.LabelLeft,
					Value:          val,
					Name:           "left",
					FocusID:        "inp-left",
					AutoFocus:      true,
					TestID:         "inp-left",
					OnChange:       setVal,
				}),
				neo.Input(neo.InputProps{
					Label:          "InsideLbl",
					LabelPlacement: neo.LabelInside,
					Name:           "inside",
					Validation:     neo.ValidationValid,
					Message:        "Looks good",
					TestID:         "inp-inside",
				}),
				neo.Input(neo.InputProps{
					Label:          "RightLbl",
					LabelPlacement: neo.LabelRight,
					Name:           "right",
					ReadOnly:       true,
					Validation:     neo.ValidationWarning,
					Message:        "Careful",
					Loading:        true,
					TestID:         "inp-right",
				}),
				func() matrix.Node {
					if !showExtra {
						unmounted = true
						return nil
					}
					return neo.Input(neo.InputProps{Name: "temp", Value: "tmp", TestID: "inp-temp"})
				}(),
				matrix.FC0(func(c *matrix.Ctx) matrix.Node {
					f := neo.UseForm(c)
					fieldCount = len(f.Fields())
					return matrix.Row(
						matrix.HostProps{Style: style.Style{Gap: 1}},
						neo.Button(neo.ButtonProps{
							Label:   "Capture",
							Text:    true,
							TestID:  "btn-cap",
							OnClick: func() { formSnap = f.Submit(); setShowExtra(false) },
						}),
					)
				}),
			),
		)
	}

	h, err := harness.New(app, 80, 26)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Exercise Input word jumps, home/end, ctrl+w, ctrl+z, delete.
	h.Press(term.KeyHome)
	h.SendKey(term.KeyEvent{Key: term.KeyRight, Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyLeft, Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'e', Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'w', Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'z', Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'a', Mod: term.ModCtrl})
	h.Press(term.KeyDelete)
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'u', Mod: term.ModCtrl})
	h.Press(term.KeyEnter)

	h.ClickTestID("btn-cap")
	if fieldCount < 3 || !formSnap.Valid || !unmounted {
		t.Fatalf("unexpected form methods check: fields=%d snap=%+v unmounted=%v", fieldCount, formSnap, unmounted)
	}
}

func TestInputKeyBurstWithoutFlush(t *testing.T) {
	for _, controlled := range []bool{true, false} {
		var last string
		app := func(c *matrix.Ctx) matrix.Node {
			val, setVal := matrix.UseState(c, "Grace")
			props := neo.InputProps{FocusID: "burst", AutoFocus: true, TestID: "burst"}
			if controlled {
				props.Value = val
				props.OnChange = func(s string) { last = s; setVal(s) }
			} else {
				props.DefaultValue = "Grace"
				props.OnChange = func(s string) { last = s }
			}
			return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight}, neo.Input(props))
		}
		h, err := harness.New(app, 60, 8)
		if err != nil {
			t.Fatal(err)
		}
		h.Flush()

		injectNoFlush(h, repeatKey(term.KeyBackspace, 5)...)
		if last != "" {
			t.Fatalf("controlled=%v: five rapid Backspaces left %q, want empty", controlled, last)
		}
		injectNoFlush(h, runeKeys("hello")...)
		if last != "hello" {
			t.Fatalf("controlled=%v: typed burst produced %q, want %q", controlled, last, "hello")
		}
		injectNoFlush(h, term.KeyEvent{Key: term.KeyLeft}, term.KeyEvent{Key: term.KeyLeft}, term.KeyEvent{Key: term.KeyRune, Rune: 'X'}, term.KeyEvent{Key: term.KeyRune, Rune: 'Y'})
		if last != "helXYlo" {
			t.Fatalf("controlled=%v: cursor moves in a burst produced %q, want %q", controlled, last, "helXYlo")
		}
		if !h.Contains("helXYlo") {
			t.Fatalf("controlled=%v: screen does not show the burst result:\n%s", controlled, h.ScreenText())
		}
		h.Close()
	}
}

// mountTestInput mounts a controlled, auto-focused Input inside a box width cells wide and
// returns the harness plus a pointer to the live value.
func mountTestInput(t *testing.T, initial string, width int, password bool) (*harness.Harness, *string) {
	t.Helper()
	val := initial
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		v, setV := matrix.UseState(c, initial)
		val = v
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			matrix.Box(matrix.HostProps{Style: style.Style{Width: style.Cells(width)}},
				neo.Input(neo.InputProps{Value: v, Controlled: true, AutoFocus: true, FocusID: "in", TestID: "in", Password: password, OnChange: setV})))
	}, 60, 8)
	if err != nil {
		t.Fatal(err)
	}
	h.Flush()
	return h, &val
}

// inputCaret returns the node carrying the Input's hardware cursor request.
func inputCaret(t *testing.T, h *harness.Harness) *harness.Node {
	t.Helper()
	var find func(n *harness.Node) *harness.Node
	find = func(n *harness.Node) *harness.Node {
		if n == nil || n.Cursor.Active {
			return n
		}
		for _, ch := range n.Children {
			if f := find(ch); f != nil {
				return f
			}
		}
		return nil
	}
	n := find(h.FindByTestID("in"))
	if n == nil {
		t.Fatalf("the focused Input requests no cursor:\n%s", h.ScreenText())
	}
	return n
}

// The caret and the scrolled window are measured in terminal columns: after wide characters the
// caret sits after the last glyph, a field narrower than eight cells keeps its caret inside, and
// a masked field shows one bullet per character.
func TestInputCaretFollowsDisplayColumns(t *testing.T) {
	h, _ := mountTestInput(t, "日本語", 30, false)
	if n := inputCaret(t, h); n.Cursor.X != 6 {
		t.Fatalf("caret after three wide glyphs at x=%d, want 6", n.Cursor.X)
	}
	h.Press(term.KeyLeft)
	if n := inputCaret(t, h); n.Cursor.X != 4 {
		t.Fatalf("caret one glyph back at x=%d, want 4", n.Cursor.X)
	}
	h.Close()

	h, _ = mountTestInput(t, "abcdefghijkl", 8, false)
	n := inputCaret(t, h)
	if n.Cursor.X >= n.ContentRect.W {
		t.Fatalf("caret x=%d outside the %d-wide text box\n%s", n.Cursor.X, n.ContentRect.W, h.ScreenText())
	}
	if got := h.CellAt(n.ContentRect.X+n.Cursor.X-1, n.ContentRect.Y).Rune; got != 'l' {
		t.Fatalf("glyph before the caret is %q, want 'l'\n%s", got, h.ScreenText())
	}
	h.Close()

	h, _ = mountTestInput(t, "é日👍🏽", 30, true)
	defer h.Close()
	if n := inputCaret(t, h); n.Cursor.X != 3 {
		t.Fatalf("masked caret at x=%d, want 3 (one bullet per character)", n.Cursor.X)
	}
	if !h.Contains("•••") || h.Contains("••••") {
		t.Fatalf("masked field must show exactly three bullets:\n%s", h.ScreenText())
	}
}

// Pasted line breaks and tabs become spaces and other control characters are dropped: they are
// invisible on screen and must not end up in the value.
func TestInputPasteDropsControlCharacters(t *testing.T) {
	h, val := mountTestInput(t, "", 30, false)
	defer h.Close()
	h.Paste("a\tb\x1b[31mc\x07\r\nd")
	if want := "a b[31mc d"; *val != want {
		t.Fatalf("pasted value %q, want %q", *val, want)
	}
}
