package neo_test

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func TestInputPasswordPinAndForm(t *testing.T) {
	var submitted neo.FormSnapshot
	submittedCount := 0
	invalidCount := 0
	resetCount := 0
	var pinCompleted string

	app := func(c *matrix.Ctx) matrix.Node {
		name, setName := matrix.UseState(c, "")
		pass, setPass := matrix.UseState(c, "abc")
		pin, setPin := matrix.UseState(c, "")
		agreed, setAgreed := matrix.UseState(c, false)

		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.Form(
				neo.FormProps{
					Legend:    "User Profile",
					TestID:    "form",
					OnSubmit:  func(s neo.FormSnapshot) { submitted = s; submittedCount++ },
					OnInvalid: func(_ neo.FormSnapshot) { invalidCount++ },
					OnReset:   func() { resetCount++ },
				},
				neo.Input(neo.InputProps{
					Label:     "Username",
					Name:      "username",
					Value:     name,
					Prefix:    "@",
					Suffix:    ".dev",
					Clearable: true,
					Required:  true,
					FocusID:   "inp-user",
					AutoFocus: true,
					TestID:    "inp-user",
					OnChange:  setName,
					Validate: func(s string) string {
						if len(s) < 3 {
							return "Too short"
						}
						return ""
					},
				}),
				neo.PasswordInput(neo.PasswordInputProps{
					Label:    "Secret",
					Name:     "secret",
					Value:    pass,
					FocusID:  "inp-pass",
					TestID:   "inp-pass",
					OnChange: setPass,
				}),
				neo.PinInput(neo.PinInputProps{
					Label:      "OTP",
					Value:      pin,
					Count:      2,
					Groups:     2,
					FocusID:    "inp-pin",
					TestID:     "inp-pin",
					OnChange:   setPin,
					OnComplete: func(code string) { pinCompleted = code },
				}),
				neo.Checkbox(neo.CheckboxProps{
					Label:    "Accept",
					Name:     "accept",
					Checked:  agreed,
					FocusID:  "chk-agree",
					TestID:   "chk-agree",
					OnChange: setAgreed,
				}),
				matrix.FC0(func(c *matrix.Ctx) matrix.Node {
					f := neo.UseForm(c)
					return matrix.Row(
						matrix.HostProps{Style: style.Style{Gap: 1}},
						neo.Button(neo.ButtonProps{
							Label:   "Submit",
							Filled:  true,
							Color:   neo.ColorPrimary,
							TestID:  "btn-submit",
							OnClick: func() { f.Submit() },
						}),
						neo.Button(neo.ButtonProps{
							Label:   "Reset",
							Text:    true,
							TestID:  "btn-reset",
							OnClick: func() { f.Reset() },
						}),
					)
				}),
			),
		)
	}

	h, err := matrixtest.New(app, 70, 34)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Invalid submit initially (required username empty).
	h.ClickTestID("btn-submit")
	if invalidCount != 1 || !h.Contains("Required") {
		t.Fatalf("expected validation error on empty required input, invalidCount=%d:\n%s", invalidCount, h.ScreenText())
	}

	// Focus username input and type + edit keys (left, backspace, paste).
	h.ClickTestID("inp-user")
	h.Type("ada")
	h.Press(term.KeyLeft)
	h.Type("l")
	h.Press(term.KeyBackspace)
	h.Press(term.KeyEnd)
	h.Paste("01")
	if !h.Contains("ada01") {
		t.Fatalf("expected ada01 in username input:\n%s", h.ScreenText())
	}

	// Reveal password toggle.
	if !h.Contains("•••") {
		t.Fatalf("expected masked password initially:\n%s", h.ScreenText())
	}
	h.ClickTestID("inp-pass-reveal")
	if !h.Contains("abc") {
		t.Fatalf("expected revealed password abc:\n%s", h.ScreenText())
	}
	h.ClickTestID("inp-pass-reveal")

	// Focus PinInput and type 4 digits + backspace + retype.
	h.ClickTestID("inp-pin-cell-0")
	h.Type("1234")
	if pinCompleted != "1234" {
		t.Fatalf("expected PinInput OnComplete '1234', got %q", pinCompleted)
	}
	h.Press(term.KeyBackspace)
	h.Type("9")
	if pinCompleted != "1239" {
		t.Fatalf("expected PinInput updated '1239', got %q", pinCompleted)
	}

	// Toggle checkbox and submit valid form.
	h.ClickTestID("chk-agree")
	h.ClickTestID("btn-submit")
	if submittedCount != 1 || !submitted.Valid || submitted.Values["username"] != "ada01" {
		t.Fatalf("expected valid form submit, count=%d snap=%+v", submittedCount, submitted)
	}

	// Clear username via clear button (shown while the field is hovered), then Reset form.
	if in := h.FindByTestID("inp-user"); in != nil {
		h.Hover(in.Rect.X+2, in.Rect.Y+in.Rect.H/2)
	}
	h.ClickTestID("inp-user-clear")
	if h.Contains("ada01") {
		t.Fatalf("expected clear button to empty username:\n%s", h.ScreenText())
	}
	h.ClickTestID("btn-reset")
	if resetCount != 1 {
		t.Fatalf("expected resetCount=1, got %d", resetCount)
	}
}

func TestNumberStepSwitchRadioRangeAndSelect(t *testing.T) {
	stepVal := 5.0
	swVal := false
	radVal := "a"
	rangeVal := 20.0
	selVal := ""

	app := func(c *matrix.Ctx) matrix.Node {
		minV, maxV := 0.0, 10.0
		s, setS := matrix.UseState(c, stepVal)
		sw, setSw := matrix.UseState(c, swVal)
		rd, setRd := matrix.UseState(c, radVal)
		rg, setRg := matrix.UseState(c, rangeVal)
		sv, setSv := matrix.UseState(c, selVal)

		stepVal = s
		swVal = sw
		radVal = rd
		rangeVal = rg
		selVal = sv

		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeDark},
			matrix.Col(
				matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.Pad(1)}},
				neo.NumberStep(neo.NumberStepProps{
					Label:    "Count",
					Value:    s,
					Min:      &minV,
					Max:      &maxV,
					Step:     2,
					TestID:   "num",
					OnChange: setS,
				}),
				neo.Switch(neo.SwitchProps{
					Label:    "Power",
					Checked:  sw,
					Tinted:   true,
					TestID:   "sw",
					OnChange: setSw,
				}),
				neo.RadioGroup(neo.RadioGroupProps{
					Label:      "Mode",
					Horizontal: true,
					Value:      rd,
					TestID:     "rg",
					Options: []neo.RadioOption{
						{Value: "a", Label: "Alpha"},
						{Value: "b", Label: "Beta"},
						{Value: "c", Label: "Disabled", Disabled: true},
					},
					OnChange: setRd,
				}),
				neo.Range(neo.RangeProps{
					Label:    "Volume",
					Value:    rg,
					Min:      0,
					Max:      100,
					Step:     5,
					Ticks:    true,
					Width:    style.Cells(21),
					TestID:   "rng",
					OnChange: setRg,
				}),
				neo.Select(neo.SelectProps{
					Label:       "Theme",
					Value:       sv,
					Placeholder: "Pick...",
					Searchable:  true,
					Width:       style.Cells(24),
					TestID:      "sel",
					Options: []neo.SelectOption{
						{Value: "neo", Label: "Neo", Meta: "OKLCH"},
						{Value: "glass", Label: "Glass", Meta: "Frosted"},
					},
					OnChange: setSv,
				}),
			),
		)
	}

	h, err := matrixtest.New(app, 70, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// NumberStep plus & minus + keyboard.
	h.ClickTestID("num-plus")
	h.ClickTestID("num-plus")
	h.ClickTestID("num-plus") // clamped at 10
	if stepVal != 10 {
		t.Fatalf("expected NumberStep clamped at 10, got %v", stepVal)
	}
	h.ClickTestID("num-minus")
	if stepVal != 8 {
		t.Fatalf("expected NumberStep 8, got %v", stepVal)
	}
	h.Press(term.KeyDown)
	if stepVal != 6 {
		t.Fatalf("expected NumberStep 6 after KeyDown, got %v", stepVal)
	}

	// Switch toggle.
	h.ClickTestID("sw")
	if !swVal {
		t.Fatal("expected Switch checked=true")
	}

	// RadioGroup selection (valid vs disabled).
	h.ClickTestID("rg-b")
	if radVal != "b" {
		t.Fatalf("expected RadioGroup 'b', got %q", radVal)
	}
	h.ClickTestID("rg-c")
	if radVal != "b" {
		t.Fatalf("disabled radio option should not select, got %q", radVal)
	}

	// Range click, drag, and keyboard adjustment.
	rngNode := h.FindByTestID("rng")
	h.Click(rngNode.Rect.X+rngNode.Rect.W-1, rngNode.Rect.Y)
	if rangeVal != 100 {
		t.Fatalf("expected Range max 100 on right edge click, got %v", rangeVal)
	}
	h.Drag(rngNode.Rect.X+rngNode.Rect.W-1, rngNode.Rect.Y, rngNode.Rect.X, rngNode.Rect.Y)
	if rangeVal != 0 {
		t.Fatalf("expected Range 0 after drag to left edge, got %v", rangeVal)
	}
	h.Press(term.KeyRight)
	h.Press(term.KeyPageUp)
	if rangeVal != 55 {
		t.Fatalf("expected Range 55 after Right+PageUp, got %v", rangeVal)
	}

	// Select open, search, and pick option.
	h.ClickTestID("sel")
	if !h.Contains("Glass") || !h.Contains("Frosted") {
		t.Fatalf("expected Select dropdown menu items:\n%s", h.ScreenText())
	}
	h.Type("gla")
	h.Press(term.KeyEnter)
	if selVal != "glass" {
		t.Fatalf("expected Select value 'glass', got %q", selVal)
	}
}

func TestRangeFocusInputUndoControlledFormRadioSelectClear(t *testing.T) {
	// 1. Focused Range thumb contrast (light & dark) + RadioGroup arrow keys + Select Clearable + focus restore.
	for _, mode := range []neo.Mode{neo.ModeLight, neo.ModeDark} {
		var radVal string
		var selVal string

		app := func(c *matrix.Ctx) matrix.Node {
			rv, setRV := matrix.UseState(c, 50.0)
			rd, setRD := matrix.UseState(c, "a")
			sv, setSV := matrix.UseState(c, "neo")
			radVal, selVal = rd, sv
			return neo.ThemeProvider(
				neo.ThemeProviderProps{InitialMode: mode},
				matrix.Col(
					matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.Pad(1)}},
					neo.Button(neo.ButtonProps{Label: "Anchor", FocusID: "anchor-btn", TestID: "anchor-btn"}),
					neo.Range(neo.RangeProps{
						Label:    "ContrastRange",
						Value:    rv,
						Min:      0,
						Max:      100,
						Step:     10,
						Color:    neo.ColorWarning,
						Width:    style.Cells(21),
						FocusID:  "rng-focus",
						TestID:   "rng-focus",
						OnChange: setRV,
					}),
					neo.RadioGroup(neo.RadioGroupProps{
						Label:  "VertRadio",
						Value:  rd,
						TestID: "vrg",
						Options: []neo.RadioOption{
							{Value: "a", Label: "OptA"},
							{Value: "b", Label: "OptB", Disabled: true},
							{Value: "c", Label: "OptC"},
						},
						OnChange: setRD,
					}),
					neo.Select(neo.SelectProps{
						Value:       sv,
						Placeholder: "Choose...",
						Clearable:   true,
						FocusID:     "sel-clr",
						TestID:      "sel-clr",
						Options: []neo.SelectOption{
							{Value: "neo", Label: "Neo"},
							{Value: "glass", Label: "Glass"},
						},
						OnChange: setSV,
					}),
				),
			)
		}

		h, err := matrixtest.New(app, 60, 20)
		if err != nil {
			t.Fatal(err)
		}

		// Focus Range and verify thumb '●' has distinct FG != BG.
		h.Engine().SetFocus("rng-focus")
		h.Flush()
		rngNode := h.FindByTestID("rng-focus")
		foundThumb := false
		for x := rngNode.Rect.X; x < rngNode.Rect.X+rngNode.Rect.W; x++ {
			cell := h.CellAt(x, rngNode.Rect.Y)
			if cell.Rune == '●' {
				foundThumb = true
				if cell.FG == cell.BG {
					t.Fatalf("mode %s: focused Range thumb FG == BG (%v)", mode, cell.FG)
				}
				lumDiff := cell.FG.Luminance() - cell.BG.Luminance()
				if lumDiff < 0 {
					lumDiff = -lumDiff
				}
				if lumDiff < 0.15 {
					t.Fatalf("mode %s: focused Range thumb contrast too low: fg=%.3f bg=%.3f",
						mode, cell.FG.Luminance(), cell.BG.Luminance())
				}
			}
		}
		if !foundThumb {
			t.Fatalf("mode %s: Range thumb rune not found", mode)
		}

		// RadioGroup Left/Up and Right/Down navigation (skips disabled OptB).
		h.ClickTestID("vrg-a")
		h.Press(term.KeyDown)
		if radVal != "c" {
			t.Fatalf("mode %s: expected KeyDown to skip disabled 'b' and select 'c', got %q", mode, radVal)
		}
		h.Press(term.KeyUp)
		if radVal != "a" {
			t.Fatalf("mode %s: expected KeyUp back to 'a', got %q", mode, radVal)
		}
		h.Press(term.KeyLeft)
		if radVal != "c" {
			t.Fatalf("mode %s: expected KeyLeft wrap to 'c', got %q", mode, radVal)
		}
		h.Press(term.KeyRight)
		if radVal != "a" {
			t.Fatalf("mode %s: expected KeyRight wrap back to 'a', got %q", mode, radVal)
		}

		// Select Clearable button clears to "" and shows placeholder; focus saves/restores on Esc.
		if !h.ClickTestID("sel-clr-clear") {
			t.Fatalf("mode %s: missing sel-clr-clear trigger", mode)
		}
		if selVal != "" || !h.Contains("Choose...") {
			t.Fatalf("mode %s: expected cleared Select value and placeholder, val=%q:\n%s", mode, selVal, h.ScreenText())
		}
		h.ClickTestID("sel-clr") // focuses trigger & opens
		if h.Engine().ActiveFocusID() == "sel-clr" {
			t.Fatalf("mode %s: expected Select overlay to capture focus on open", mode)
		}
		h.Press(term.KeyEscape)
		if got := h.Engine().ActiveFocusID(); got != "sel-clr" {
			t.Fatalf("mode %s: expected Select close to restore focus to 'sel-clr', got %q", mode, got)
		}
		// Pick an item, then clear via Backspace on trigger.
		h.Press(term.KeyEnter)
		h.Press(term.KeyDown)
		h.Press(term.KeyEnter)
		if selVal != "glass" {
			t.Fatalf("mode %s: expected glass selected, got %q", mode, selVal)
		}
		h.Press(term.KeyBackspace)
		if selVal != "" {
			t.Fatalf("mode %s: expected Backspace on Clearable Select to clear value, got %q", mode, selVal)
		}

		h.Close()
	}

	// 2. Controlled empty Input rejecting edits, Ctrl+Z dirty/validation update,
	//    Form valRef validation, initial reset, and Checkbox unmount unregister.
	var snap neo.FormSnapshot
	var formHandle *neo.FormHandle

	formApp := func(c *matrix.Ctx) matrix.Node {
		showChk, setShowChk := matrix.UseState(c, true)
		ctrlVal, setCtrlVal := matrix.UseState(c, "")
		chkVal, setChkVal := matrix.UseState(c, false)
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.Form(
				neo.FormProps{
					Legend:   "RegForm",
					OnSubmit: func(s neo.FormSnapshot) { snap = s },
				},
				neo.Input(neo.InputProps{
					Label:      "DigitsOnly",
					Name:       "digits",
					Value:      ctrlVal,
					Controlled: true,
					Required:   true,
					FocusID:    "inp-digits",
					TestID:     "inp-digits",
					OnChange: func(s string) {
						for _, r := range s {
							if r < '0' || r > '9' {
								return // reject non-digits
							}
						}
						setCtrlVal(s)
					},
				}),
				neo.Input(neo.InputProps{
					Label:        "UncontrolledMin3",
					Name:         "min3",
					DefaultValue: "",
					Required:     true,
					FocusID:      "inp-min3",
					TestID:       "inp-min3",
					Validate: func(s string) string {
						if len(s) < 3 {
							return "TooShortErr"
						}
						return ""
					},
				}),
				func() matrix.Node {
					if !showChk {
						return nil
					}
					return neo.Checkbox(neo.CheckboxProps{
						Label:    "OptChk",
						Name:     "opt",
						Checked:  chkVal,
						FocusID:  "chk-opt",
						TestID:   "chk-opt",
						OnChange: setChkVal,
					})
				}(),
				matrix.FC0(func(c *matrix.Ctx) matrix.Node {
					f := neo.UseForm(c)
					formHandle = f
					return matrix.Row(
						matrix.HostProps{Style: style.Style{Gap: 1}},
						neo.Button(neo.ButtonProps{Label: "ToggleChk", TestID: "toggle-chk", OnClick: func() { setShowChk(!showChk) }}),
						neo.Button(neo.ButtonProps{Label: "DoSubmit", TestID: "do-submit", OnClick: func() { f.Submit() }}),
						neo.Button(neo.ButtonProps{Label: "DoReset", TestID: "do-reset", OnClick: func() { f.Reset() }}),
					)
				}),
			),
		)
	}

	h, err := matrixtest.New(formApp, 70, 26)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Typing 'a' into empty controlled DigitsOnly input is rejected -> stays "" and clean!
	h.ClickTestID("inp-digits")
	h.Type("a")
	if got := formHandle.Snapshot().Values["digits"]; got != "" {
		t.Fatalf("expected rejected edit to keep controlled empty Value='', got %q", got)
	}
	if formHandle.Snapshot().Dirty {
		t.Fatal("rejected edit must not mark controlled empty input dirty")
	}

	// Typing '12' succeeds -> dirty=true, valid.
	h.Type("12")
	if got := formHandle.Snapshot().Values["digits"]; got != "12" {
		t.Fatalf("expected '12', got %q", got)
	}

	// Uncontrolled Min3: type "ab" -> "TooShortErr", type "c" -> clears, Ctrl+Z -> back to "ab" & "TooShortErr" returns!
	h.ClickTestID("inp-min3")
	h.Type("ab")
	if !h.Contains("TooShortErr") {
		t.Fatalf("expected TooShortErr validation error:\n%s", h.ScreenText())
	}
	h.Type("c")
	if h.Contains("TooShortErr") {
		t.Fatalf("expected TooShortErr cleared on 'abc':\n%s", h.ScreenText())
	}
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'z', Mod: term.ModCtrl})
	if !h.Contains("TooShortErr") {
		t.Fatalf("expected Ctrl+Z undo to re-run Validate and show TooShortErr:\n%s", h.ScreenText())
	}
	// Undo back to "" -> Required error appears and dirty resets to false!
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'z', Mod: term.ModCtrl})
	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'z', Mod: term.ModCtrl})
	if !h.Contains("Required") {
		t.Fatalf("expected Ctrl+Z to empty Required field to show Required:\n%s", h.ScreenText())
	}

	// Type valid "abcd" and submit -> valRef validates latest value "abcd" cleanly!
	h.Type("abcd")
	h.ClickTestID("do-submit")
	if !snap.Valid || snap.Values["min3"] != "abcd" || snap.Values["digits"] != "12" {
		t.Fatalf("expected valid Form submit with latest values, snap=%+v", snap)
	}

	// Unmount Checkbox -> must unregister from Form!
	if _, ok := formHandle.Snapshot().Values["opt"]; !ok {
		t.Fatal("expected opt checkbox registered before unmount")
	}
	h.ClickTestID("toggle-chk")
	if _, ok := formHandle.Snapshot().Values["opt"]; ok {
		t.Fatal("expected unmounted Checkbox unregistered from Form")
	}

	// Reset Form -> controlled digits ("12") and uncontrolled min3 ("abcd") MUST reset to true initial ""!
	h.ClickTestID("do-reset")
	afterReset := formHandle.Snapshot()
	if afterReset.Values["digits"] != "" || afterReset.Values["min3"] != "" {
		t.Fatalf("expected Reset to restore true initial empty values, got %+v", afterReset.Values)
	}

	// 3. Controlled Input without explicit Controlled: true (Value: "" + OnChange rejecting edit).
	implicitApp := func(c *matrix.Ctx) matrix.Node {
		val, setVal := matrix.UseState(c, "")
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.Input(neo.InputProps{
				Value:     val,
				Required:  true,
				AutoFocus: true,
				TestID:    "implicit-ctrl",
				OnChange: func(s string) {
					if s == "ok" {
						setVal(s)
					}
				},
			}),
		)
	}
	hi, err := matrixtest.New(implicitApp, 40, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer hi.Close()
	hi.Type("bad")
	if hi.Contains("bad") {
		t.Fatalf("expected rejected edit to keep empty controlled Value='':\n%s", hi.ScreenText())
	}
}

// mountTestInput mounts a controlled, auto-focused Input inside a box width cells wide and
// returns the harness plus a pointer to the live value.
func mountTestInput(t *testing.T, initial string, width int, password bool) (*matrixtest.Harness, *string) {
	t.Helper()
	val := initial
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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
func inputCaret(t *testing.T, h *matrixtest.Harness) *matrixtest.Node {
	t.Helper()
	var find func(n *matrixtest.Node) *matrixtest.Node
	find = func(n *matrixtest.Node) *matrixtest.Node {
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

// Left / Right / Backspace / Delete step over whole grapheme clusters, so an edit never leaves
// half an emoji or a stray combining mark behind.
func TestInputEditsWholeGraphemeClusters(t *testing.T) {
	family, flag := "👨\u200d👩\u200d👧", "🇯🇵"
	h, val := mountTestInput(t, "a"+family+flag+"b", 40, false)
	defer h.Close()
	h.Press(term.KeyLeft)      // before b
	h.Press(term.KeyLeft)      // before the flag
	h.Press(term.KeyBackspace) // the whole family emoji
	if want := "a" + flag + "b"; *val != want {
		t.Fatalf("Left, Left, Backspace left %q, want %q", *val, want)
	}
	h.Press(term.KeyDelete) // the whole flag
	if *val != "ab" {
		t.Fatalf("Delete left %q, want %q", *val, "ab")
	}
	h.Close()

	// A combining mark typed after its base joins it: one Left steps over both.
	h, val = mountTestInput(t, "xe", 30, false)
	h.Type("\u0301")
	h.Press(term.KeyLeft)
	h.Type("y")
	if want := "xye\u0301"; *val != want {
		t.Fatalf("value %q, want %q", *val, want)
	}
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

// Decimal steps land on the decimal values the stepper shows, and reach Max exactly.
func TestNumberStepDecimalStepsLandOnDecimals(t *testing.T) {
	var got []float64
	limit := 1.0
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		v, setV := matrix.UseState(c, 0.0)
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.NumberStep(neo.NumberStepProps{Value: v, Step: 0.1, Max: &limit, Precision: 1, FocusID: "ns",
				OnChange: func(f float64) { got = append(got, f); setV(f) }}))
	}, 40, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Flush()
	h.Engine().SetFocus("ns")
	h.Flush()
	for range 10 {
		h.Press(term.KeyUp)
	}
	want := []float64{0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8, 0.9, 1}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("ten 0.1 steps produced %v, want %v", got, want)
	}
}

// An open Select longer than the window shows a slice of its options that follows the
// highlight, so the option Enter picks is the one on screen.
func TestSelectLongListScrollsToHighlight(t *testing.T) {
	var opts []neo.SelectOption
	for i := range 30 {
		opts = append(opts, neo.SelectOption{Value: fmt.Sprintf("v%02d", i), Label: fmt.Sprintf("Option %02d", i)})
	}
	var got string
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.Select(neo.SelectProps{Options: opts, FocusID: "sel", TestID: "sel", OnChange: func(s string) { got = s }}))
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Flush()
	h.Engine().SetFocus("sel")
	h.Flush()
	h.Press(term.KeyEnter)
	for range 25 {
		h.Press(term.KeyDown)
	}
	if !h.Contains("Option 25") || h.Contains("Option 00") {
		t.Fatalf("the list did not scroll to the highlighted option:\n%s", h.ScreenText())
	}
	menu := h.FindByTestID("sel-menu")
	if menu == nil || menu.Rect.Y+menu.Rect.H > 20 {
		t.Fatalf("the open list must fit the window, got %+v", menu)
	}
	h.Press(term.KeyEnter)
	if got != "v25" {
		t.Fatalf("Enter picked %q, want v25", got)
	}
}

// A pasted one-time code keeps only the characters that fill cells: the space or separator a
// code is usually displayed with does not take a cell and push the last digit out.
func TestPinInputPasteSkipsSpacesAndSeparators(t *testing.T) {
	for _, code := range []string{"123 456", "123-456", " 12 34 56\n"} {
		var completed string
		h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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
