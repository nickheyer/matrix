package neo_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func TestProgressLoadingMatrixSkeletonAndText(t *testing.T) {
	markClicked := -1
	var typedUpdates []string
	completed := false
	loopDone := false

	app := func(c *matrix.Ctx) matrix.Node {
		loading, setLoading := matrix.UseState(c, true)
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeDark},
			matrix.Col(
				matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.Pad(1)}},
				neo.ProgressBar(neo.ProgressBarProps{
					Value:       62.5,
					Buffer:      85,
					ShowPercent: true,
					Before:      matrix.Text("DL"),
					After:       matrix.Text("100MB"),
					Marks: []neo.ProgressMark{
						{Value: 0, Label: "Start"},
						{Value: 50, Label: "Half"},
						{Value: 100, Label: "Done"},
					},
					TestID:      "pbar",
					OnMarkClick: func(idx int, _ neo.ProgressMark) { markClicked = idx },
				}),
				neo.Progress(neo.ProgressProps{
					Indeterminate: true,
					Width:         style.Cells(20),
					TestID:        "pindet",
				}),
				neo.Progress(neo.ProgressProps{
					Value:     50,
					Direction: neo.ProgressTop,
					Status:    neo.ProgressSuccess,
					Width:     style.Cells(2),
					Height:    style.Cells(4),
					TestID:    "pvert",
				}),
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 2}},
					neo.LoadingMatrix(neo.LoadingMatrixProps{Label: "Syncing", TestID: "lmat"}),
					neo.Icon(neo.IconCube),
					neo.SkeletonContainer(
						neo.SkeletonContainerProps{Loading: &loading, Width: style.Cells(20), TestID: "skel-box"},
						matrix.Text("LoadedContent"),
					),
					neo.SkeletonText(
						neo.SkeletonTextProps{Loading: &loading, Title: true, Alt: true, Paragraphs: 1, Lines: 2, Width: 16},
						matrix.Text("RevealedText"),
					),
					neo.Button(neo.ButtonProps{
						Label:   "DoneLoad",
						Text:    true,
						TestID:  "toggle-load",
						OnClick: func() { setLoading(false) },
					}),
				),
				neo.Typewriter(neo.TypewriterProps{
					Lines:      []string{"Neo"},
					Mode:       neo.TypewriterWrite,
					Speed:      50 * time.Millisecond,
					TestID:     "tw-write",
					OnType:     func(_ int, s string) { typedUpdates = append(typedUpdates, s) },
					OnComplete: func() { completed = true },
				}),
				neo.Typewriter(neo.TypewriterProps{
					Lines:         []string{"Hi"},
					Mode:          neo.TypewriterLoop,
					Speed:         40 * time.Millisecond,
					DeleteSpeed:   40 * time.Millisecond,
					PauseDuration: 80 * time.Millisecond,
					Iterations:    1,
					TestID:        "tw-loop",
					OnComplete:    func() { loopDone = true },
				}),
				neo.Mark(neo.MarkProps{Text: "Morphonic OKLCH Shadows", Filter: "oklch", TestID: "mark"}),
				neo.Ellipsis(neo.EllipsisProps{Text: "One very long line that will truncate cleanly", MaxLines: 1, Width: style.Cells(18), TestID: "ell"}),
			),
		)
	}

	h, err := harness.New(app, 90, 26)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("62%") && !h.Contains("63%") {
		t.Fatalf("expected progress percent on screen:\n%s", h.ScreenText())
	}
	if !h.Contains("Morphonic") || !h.Contains("OKLCH") {
		t.Fatalf("expected Mark text:\n%s", h.ScreenText())
	}

	h.ClickTestID("pbar-mark-1")
	if markClicked != 1 {
		t.Fatalf("expected markClicked=1, got %d", markClicked)
	}

	// Capture LoadingMatrix snapshot before and after AdvanceClock to verify wave animation.
	lm := h.FindByTestID("lmat-grid")
	snap1 := fmt.Sprintf("%c%c%c", h.CellAt(lm.Rect.X, lm.Rect.Y).Rune, h.CellAt(lm.Rect.X+2, lm.Rect.Y).Rune, h.CellAt(lm.Rect.X+4, lm.Rect.Y).Rune)
	h.AdvanceClock(500 * time.Millisecond)
	snap2 := fmt.Sprintf("%c%c%c", h.CellAt(lm.Rect.X, lm.Rect.Y).Rune, h.CellAt(lm.Rect.X+2, lm.Rect.Y).Rune, h.CellAt(lm.Rect.X+4, lm.Rect.Y).Rune)
	if snap1 == snap2 {
		t.Fatalf("expected LoadingMatrix wave animation to change cells, stayed %q", snap1)
	}

	// Typewriter should have completed "Neo" cleanly on deterministic FakeClock!
	if !completed || len(typedUpdates) < 3 || typedUpdates[len(typedUpdates)-1] != "Neo" {
		t.Fatalf("expected typewriter completion, completed=%v updates=%v", completed, typedUpdates)
	}
	if !loopDone {
		t.Fatal("expected loop typewriter to finish 1 write+delete iteration")
	}
	if !strings.Contains(h.ScreenText(), "Neo") {
		t.Fatalf("expected typed text on screen:\n%s", h.ScreenText())
	}

	// Toggle loading off -> reveals skeleton children.
	h.ClickTestID("toggle-load")
	if !h.Contains("LoadedContent") || !h.Contains("RevealedText") {
		t.Fatalf("expected skeleton children after loading=false:\n%s", h.ScreenText())
	}
}

func TestMarkUTF8TypewriterPauseAndUncontrolledButtons(t *testing.T) {
	loopCompleted := false
	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			matrix.Col(
				matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.Pad(1)}},
				neo.Mark(neo.MarkProps{Text: "İhello Kelvin Café", Filter: "hello", TestID: "mark-tr"}),
				neo.Mark(neo.MarkProps{Text: "Kelvin scale", Filter: "k", TestID: "mark-kelvin"}),
				neo.Mark(neo.MarkProps{Text: "Café ☕", Filter: "CAFÉ", TestID: "mark-cafe"}),
				neo.Typewriter(neo.TypewriterProps{
					Lines:         []string{"AB"},
					Mode:          neo.TypewriterLoop,
					Speed:         100 * time.Millisecond,
					DeleteSpeed:   10 * time.Millisecond,
					PauseDuration: 300 * time.Millisecond,
					Iterations:    1,
					TestID:        "tw-pause",
					OnComplete:    func() { loopCompleted = true },
				}),
				neo.SwitchButton(neo.SwitchButtonProps{Label: "UnctrlSwitch", TestID: "unctrl-sw"}),
				neo.CheckboxButton(neo.CheckboxButtonProps{Label: "UnctrlCheck", TestID: "unctrl-cb"}),
			),
		)
	}

	h, err := harness.New(app, 80, 18)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Verify Mark UTF-8 preserves 'İ', 'K', 'é' without splitting multi-byte runes.
	screen := h.ScreenText()
	if !strings.Contains(screen, "İhello Kelvin Café") || !strings.Contains(screen, "Kelvin scale") || !strings.Contains(screen, "Café ☕") {
		t.Fatalf("Mark corrupted UTF-8 runes:\n%s", screen)
	}
	// Verify the Kelvin sign in mark-kelvin is emphasised the way the reference <mark> is:
	// bold highlighted text on the unchanged surface background (NeoMark draws no fill).
	mkNode := h.FindByTestID("mark-kelvin")
	if mkNode == nil {
		t.Fatal("missing mark-kelvin")
	}
	pal := neo.DefaultLightPalette()
	kelvinCell := h.CellAt(mkNode.Rect.X, mkNode.Rect.Y)
	if kelvinCell.Rune != 'K' || !kelvinCell.Attrs.Has(style.AttrBold) || kelvinCell.BG != pal.BG.ToStyleColor() {
		t.Fatalf("expected bold highlighted Kelvin-sign cell on the surface background, got rune=%q attrs=%v bg=%v", kelvinCell.Rune, kelvinCell.Attrs, kelvinCell.BG)
	}

	// TypewriterLoop pause must run at speed (100ms per tick -> 300ms pause, NOT 30*100ms=3000ms!).
	// Write "AB": 2 ticks * 100ms = 200ms. Pause enters on 3rd tick (300ms) with pauseTicks=3.
	h.AdvanceClock(400 * time.Millisecond)
	if loopCompleted {
		t.Fatal("TypewriterLoop completed too early during pause")
	}
	if !h.Contains("AB") {
		t.Fatalf("expected TypewriterLoop still paused displaying AB at 400ms:\n%s", h.ScreenText())
	}
	// After 3 pause ticks (total 600ms) + 2 delete ticks (20ms) + 1 final tick -> completed well under 800ms!
	h.AdvanceClock(400 * time.Millisecond)
	if !loopCompleted {
		t.Fatalf("expected TypewriterLoop to finish pause+delete within 800ms (would take >3200ms if using delSpeed)")
	}

	// Uncontrolled SwitchButton & CheckboxButton visual glyph updates immediately on click!
	if !h.Contains(neo.IconGlyph(neo.IconSwitchOff) + " UnctrlSwitch") {
		t.Fatalf("expected SwitchButton off glyph initially:\n%s", h.ScreenText())
	}
	h.ClickTestID("unctrl-sw")
	if !h.Contains(neo.IconGlyph(neo.IconSwitchOn) + " UnctrlSwitch") {
		t.Fatalf("expected uncontrolled SwitchButton glyph to toggle on:\n%s", h.ScreenText())
	}
	h.ClickTestID("unctrl-sw")
	if !h.Contains(neo.IconGlyph(neo.IconSwitchOff) + " UnctrlSwitch") {
		t.Fatalf("expected uncontrolled SwitchButton glyph to toggle back off:\n%s", h.ScreenText())
	}

	if !h.Contains("[" + neo.IconGlyph(neo.IconCheckboxEmpty) + "] UnctrlCheck") {
		t.Fatalf("expected CheckboxButton empty glyph initially:\n%s", h.ScreenText())
	}
	h.ClickTestID("unctrl-cb")
	if !h.Contains("[" + neo.IconGlyph(neo.IconCheckboxChecked) + "] UnctrlCheck") {
		t.Fatalf("expected uncontrolled CheckboxButton glyph to toggle checked:\n%s", h.ScreenText())
	}
}

func TestCoverageTabsLineTypewriterDeleteDrawersAndNotifications(t *testing.T) {
	delDone := false
	actionHit := false
	drawerPlace := neo.PlacementLeft

	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeDark},
			neo.NotificationProvider(
				neo.NotificationProviderProps{Placement: neo.PlacementBottomEnd},
				matrix.FC0(func(c *matrix.Ctx) matrix.Node {
					notifs := neo.UseNotifications(c)
					drwOpen, setDrwOpen := matrix.UseState(c, false)
					dlgOpen, setDlgOpen := matrix.UseState(c, false)
					selVal, setSelVal := matrix.UseState(c, "a")

					return matrix.Col(
						matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.Pad(1)}},
						neo.Tabs(neo.TabsProps{
							Line:    true,
							FocusID: "line-tabs",
							TestID:  "ltabs",
							Items: []neo.TabItem{
								{ID: "t1", Label: "One", Content: matrix.Text("LineOne")},
								{ID: "t2", Label: "Two", Content: matrix.Text("LineTwo")},
							},
						}),
						neo.Typewriter(neo.TypewriterProps{
							Lines:       []string{"ABC"},
							Mode:        neo.TypewriterDelete,
							Speed:       30 * time.Millisecond,
							DeleteSpeed: 30 * time.Millisecond,
							OnComplete:  func() { delDone = true },
						}),
						neo.Select(neo.SelectProps{
							Value:      selVal,
							Searchable: false,
							TestID:     "nsel",
							Options: []neo.SelectOption{
								{Value: "a", Label: "Alpha"},
								{Value: "b", Label: "Beta"},
							},
							OnChange: setSelVal,
						}),
						matrix.Row(
							matrix.HostProps{Style: style.Style{Gap: 1}},
							neo.Button(neo.ButtonProps{
								Label:  "EmitAll",
								Text:   true,
								TestID: "emit-all",
								OnClick: func() {
									notifs.Info("I", "InfoMsg")
									notifs.Warning("W", "WarnMsg")
									notifs.Error("E", "ErrMsg")
									notifs.Push(neo.NotificationItem{
										Title:       "Act",
										Content:     "WithAction",
										ActionLabel: "Run",
										OnAction:    func() { actionHit = true },
									})
								},
							}),
							neo.Button(neo.ButtonProps{
								Label:   "ClearAll",
								Text:    true,
								TestID:  "clear-all",
								OnClick: func() { notifs.Clear() },
							}),
							neo.Button(neo.ButtonProps{
								Label:   "Drw",
								Text:    true,
								TestID:  "open-drw",
								OnClick: func() { setDrwOpen(true) },
							}),
							neo.Button(neo.ButtonProps{
								Label:   "Dlg",
								Text:    true,
								TestID:  "open-dlg",
								OnClick: func() { setDlgOpen(true) },
							}),
						),
						neo.Drawer(neo.DrawerProps{
							Open:      drwOpen,
							Title:     "Drw",
							Placement: drawerPlace,
							TestID:    "drw",
							OnClose:   func() { setDrwOpen(false) },
						}, matrix.Text("DrwBody")),
						neo.Dialog(neo.DialogProps{
							Open:      dlgOpen,
							Title:     "TopDlg",
							Placement: neo.PlacementTopStart,
							TestID:    "topdlg",
							OnClose:   func() { setDlgOpen(false) },
						}, matrix.Text("DlgBody")),
					)
				}),
			),
		)
	}

	h, err := harness.New(app, 90, 42)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Tabs arrow navigation.
	h.ClickTestID("ltabs")
	h.Press(term.KeyRight)
	if !h.Contains("LineTwo") {
		t.Fatalf("expected LineTwo after KeyRight on line tabs:\n%s", h.ScreenText())
	}

	// Non-searchable Select keyboard Up/Down/Enter.
	h.ClickTestID("nsel")
	h.Press(term.KeyDown)
	h.Press(term.KeyEnter)
	if !h.Contains("Beta") {
		t.Fatalf("expected Beta selected on non-searchable Select:\n%s", h.ScreenText())
	}

	// TypewriterDelete completes after advancing clock.
	h.AdvanceClock(250 * time.Millisecond)
	if !delDone {
		t.Fatal("expected TypewriterDelete completion")
	}

	// Emit Info/Warning/Error/Action notifications, click action, clear.
	h.ClickTestID("emit-all")
	h.AdvanceClock(650 * time.Millisecond) // reference toast fly-in (600ms)
	if !h.Contains("WithAction") {
		t.Fatalf("expected WithAction toast:\n%s", h.ScreenText())
	}
	h.ClickText("Run")
	if !actionHit {
		t.Fatal("expected notification action click")
	}
	h.ClickTestID("clear-all")
	h.AdvanceClock(650 * time.Millisecond) // cleared toasts play the 600ms reference exit
	if h.Contains("WithAction") {
		t.Fatal("expected Clear() to remove all toasts")
	}

	// Drawer Left + backdrop click close.
	h.ClickTestID("open-drw")
	h.AdvanceClock(450 * time.Millisecond) // reference drawer slide-in (400ms)
	if !h.Contains("DrwBody") {
		t.Fatal("expected Drawer open")
	}
	h.Click(89, 41)                        // click backdrop outside drawer
	h.AdvanceClock(250 * time.Millisecond) // reference drawer slide-out (200ms)
	if h.Contains("DrwBody") {
		t.Fatal("expected backdrop click to close drawer")
	}

	// Dialog TopStart + backdrop click close.
	h.ClickTestID("open-dlg")
	if !h.Contains("DlgBody") {
		t.Fatal("expected Dialog open")
	}
	h.Click(89, 41)
	if h.Contains("DlgBody") {
		t.Fatal("expected backdrop click to close dialog")
	}
}

// injectNoFlush delivers events back to back without any intermediate render, the way a
// terminal read containing several keys (fast typing, key repeat, bursts) reaches the app.
func injectNoFlush(h *harness.Harness, evs ...term.Event) {
	for _, ev := range evs {
		h.Engine().InjectEvent(ev)
	}
	h.Flush()
}

func runeKeys(s string) []term.Event {
	out := make([]term.Event, 0, len(s))
	for _, r := range s {
		out = append(out, term.KeyEvent{Key: term.KeyRune, Rune: r})
	}
	return out
}

func repeatKey(k term.Key, n int) []term.Event {
	out := make([]term.Event, n)
	for i := range out {
		out[i] = term.KeyEvent{Key: k}
	}
	return out
}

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

	h, err := harness.New(app, 70, 34)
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

	h, err := harness.New(app, 70, 24)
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

		h, err := harness.New(app, 60, 20)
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

	h, err := harness.New(formApp, 70, 26)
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
	hi, err := harness.New(implicitApp, 40, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer hi.Close()
	hi.Type("bad")
	if hi.Contains("bad") {
		t.Fatalf("expected rejected edit to keep empty controlled Value='':\n%s", hi.ScreenText())
	}
}

func TestRenderModeCycleAndSelector(t *testing.T) {
	rm := neo.RenderAuto
	var order []string
	for range 3 {
		order = append(order, rm.String())
		rm = rm.Next()
	}
	if rm != neo.RenderAuto || strings.Join(order, ",") != "auto,pixels,text" {
		t.Fatalf("RenderMode.Next did not cycle cleanly through auto,pixels,text: got=%v end=%v", order, rm)
	}

	var changed neo.RenderMode
	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{
				InitialMode:        neo.ModeDark,
				InitialRenderMode:  neo.RenderAuto,
				OnRenderModeChange: func(m neo.RenderMode) { changed = m },
			},
			matrix.Col(
				matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.Pad(1)}},
				neo.ThemeSelectors(neo.ThemeSelectorsProps{
					ShowTransition: true,
					ShowRenderMode: true,
					TestID:         "sel",
				}),
				neo.Text(neo.TextProps{Content: "DarkReadable", TestID: "dark-txt"}),
				neo.Text(neo.TextProps{Content: "PrimaryTxt", Color: neo.ColorPrimary, Bold: true}),
				neo.Text(neo.TextProps{Content: "SecondaryTxt", Secondary: true, Dim: true}),
				neo.Text(neo.TextProps{Content: "HighlightTxt", Highlight: true}),
			),
		)
	}

	h, err := harness.New(app, 80, 14)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// neo.Text in dark mode must resolve to a bright explicit FG (never dark default).
	tn := h.FindByTestID("dark-txt")
	if tn == nil {
		t.Fatal("missing dark-txt")
	}
	cell := h.CellAt(tn.Rect.X, tn.Rect.Y)
	if cell.FG.Kind != style.ColorRGB || cell.FG.Luminance() < 0.6 {
		t.Fatalf("expected high-contrast light FG on dark mode neo.Text, got %+v (lum %.3f)", cell.FG, cell.FG.Luminance())
	}

	if !h.ClickTestID("sel-render") {
		t.Fatal("missing sel-render button")
	}
	if changed != neo.RenderPixels || !h.Contains("pixels") {
		t.Fatalf("expected RenderPixels after first RenderModeSelector click, got %v:\n%s", changed, h.ScreenText())
	}
	if !h.ClickTestID("sel-render") {
		t.Fatal("missing sel-render button")
	}
	if changed != neo.RenderText || !h.Contains("text") {
		t.Fatalf("expected RenderText after second RenderModeSelector click, got %v:\n%s", changed, h.ScreenText())
	}
}

func TestMorphonicMicroWidgetsPixelAndTextModes(t *testing.T) {
	for _, rm := range []neo.RenderMode{neo.RenderText, neo.RenderPixels} {
		for _, mode := range []neo.Mode{neo.ModeLight, neo.ModeDark} {
			m := mode
			rMode := rm
			app := func(c *matrix.Ctx) matrix.Node {
				return neo.ThemeProvider(
					neo.ThemeProviderProps{
						InitialMode:       m,
						InitialRenderMode: rMode,
					},
					matrix.Col(
						matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.Pad(1)}},
						neo.Divider(neo.DividerProps{Label: "Groove", Elevation: -2}),
						neo.ProgressBar(neo.ProgressBarProps{Value: 60, Buffer: 80, ShowPercent: true}),
						neo.LoadingMatrix(neo.LoadingMatrixProps{Label: "Wave"}),
						matrix.Row(
							matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter}},
							neo.Switch(neo.SwitchProps{Label: "Sw", Checked: true}),
							neo.Checkbox(neo.CheckboxProps{Label: "Cb", Checked: true}),
							neo.Checkbox(neo.CheckboxProps{Label: "Mix", Indeterminate: true}),
							neo.Checkbox(neo.CheckboxProps{Label: "Off", Checked: false}),
							neo.Radio(neo.RadioProps{Label: "Rad", Checked: true}),
							neo.Range(neo.RangeProps{Value: 40, Label: "Rng"}),
						),
					),
				)
			}

			mem := term.NewMemoryTerminal(90, 24)
			if rMode == neo.RenderPixels {
				caps := mem.Capabilities()
				caps.KittyGraphics = true
				caps.CellWidthPx = 10
				caps.CellHeightPx = 20
				mem.SetCapabilities(caps)
			}

			h, err := harness.NewWithOptions(app, 90, 24, matrix.WithTerminal(mem))
			if err != nil {
				t.Fatal(err)
			}
			if rMode == neo.RenderPixels && len(mem.Output()) == 0 {
				t.Fatalf("mode %s rm %s: expected Kitty graphics output", m, rMode)
			}
			if !h.Contains("Groove") || !h.Contains("Sw") || !h.Contains("Cb") || !h.Contains("Rad") {
				t.Fatalf("mode %s rm %s: missing micro-widget labels:\n%s", m, rMode, h.ScreenText())
			}
			h.Close()
		}
	}
}

func TestMorphonicPillAndCornerBadgePixelAndText(t *testing.T) {
	for _, rm := range []neo.RenderMode{neo.RenderText, neo.RenderPixels} {
		for _, mode := range []neo.Mode{neo.ModeLight, neo.ModeDark} {
			m := mode
			rMode := rm
			app := func(c *matrix.Ctx) matrix.Node {
				return neo.ThemeProvider(
					neo.ThemeProviderProps{InitialMode: m, InitialRenderMode: rMode},
					matrix.Row(
						matrix.HostProps{Style: style.Style{Padding: style.Pad(1), Gap: 2}},
						neo.Badge(neo.BadgeProps{Value: "3", Placement: neo.BadgeTopRight, Color: neo.ColorError, TestID: "b-tr"},
							neo.Pill(neo.PillProps{Label: "Inbox", Tinted: true, Color: neo.ColorPrimary, TestID: "inbox-pill"}),
						),
						neo.Badge(neo.BadgeProps{Value: "9+", Placement: neo.BadgeTopLeft, Color: neo.ColorSuccess},
							neo.Pill(neo.PillProps{Label: "Alerts"}),
						),
						neo.Badge(neo.BadgeProps{Value: "2", Placement: neo.BadgeBottomRight, Color: neo.ColorWarning},
							neo.Pill(neo.PillProps{Label: "Tasks"}),
						),
						neo.Badge(neo.BadgeProps{Value: "4", Placement: neo.BadgeBottomLeft, Color: neo.ColorPrimary},
							neo.Pill(neo.PillProps{Label: "Logs"}),
						),
					),
				)
			}

			mem := term.NewMemoryTerminal(80, 10)
			if rMode == neo.RenderPixels {
				caps := mem.Capabilities()
				caps.KittyGraphics = true
				caps.CellWidthPx = 10
				caps.CellHeightPx = 20
				mem.SetCapabilities(caps)
			}

			h, err := harness.NewWithOptions(app, 80, 10, matrix.WithTerminal(mem))
			if err != nil {
				t.Fatal(err)
			}
			pillNode := h.FindByTestID("inbox-pill")
			if pillNode == nil || pillNode.Rect.H != 3 {
				t.Fatalf("mode %s rm %s: expected 3-row morphonic Pill, got %+v", m, rMode, pillNode)
			}
			if !h.Contains("Inbox") || !h.Contains("3") || !h.Contains("9+") {
				t.Fatalf("mode %s rm %s: missing badge/pill labels:\n%s", m, rMode, h.ScreenText())
			}
			if rMode == neo.RenderText {
				// Top-right corner of Inbox pill must keep '╮' intact with '3' notched immediately left of it.
				topRightX := pillNode.Rect.X + pillNode.Rect.W - 1
				topY := pillNode.Rect.Y
				if h.CellAt(topRightX, topY).Rune != '╮' || h.CellAt(topRightX-1, topY).Rune != '3' {
					t.Fatalf("mode %s: expected border-notch '3╮' at (%d,%d), got %q%q",
						m, topRightX-1, topY, h.CellAt(topRightX-1, topY).Rune, h.CellAt(topRightX, topY).Rune)
				}
			}
			if rMode == neo.RenderPixels && len(mem.Output()) == 0 {
				t.Fatalf("mode %s: expected Kitty graphics output for morphonic Pill + Badge", m)
			}
			h.Close()
		}
	}
}

func TestKittyDialogToastAndThemePickerPreserveNativePixelsWithoutHalfBlockCollapse(t *testing.T) {
	dialogOpen := false
	var setDialog func(bool)
	var pushToast func()

	app := func(c *matrix.Ctx) matrix.Node {
		open, setOpen := matrix.UseState(c, dialogOpen)
		setDialog = setOpen
		return neo.ThemeProvider(
			neo.ThemeProviderProps{
				InitialMode:       neo.ModeLight,
				InitialRenderMode: neo.RenderPixels,
				SyncRuntimeTheme:  true,
			},
			neo.NotificationProvider(
				neo.NotificationProviderProps{Placement: neo.PlacementBottomEnd},
				matrix.FC0(func(c *matrix.Ctx) matrix.Node {
					notifs := neo.UseNotifications(c)
					pushToast = func() { notifs.Success("Morphonic", "Toast active") }
					return matrix.Col(
						matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.Pad(1), Gap: 1}},
						neo.ThemePicker(neo.ThemePickerProps{TestID: "picker"}),
						matrix.Row(
							matrix.HostProps{Style: style.Style{Gap: 1, Width: style.Pct(100)}},
							neo.Card(neo.CardProps{Title: "Raised +3", Elevation: 3, Shadow: true, FlexGrow: 1},
								neo.Text(neo.TextProps{Content: "Card body"})),
							neo.Card(neo.CardProps{Title: "Glass +2", Elevation: 2, Glass: true, Shadow: true, FlexGrow: 1},
								neo.Text(neo.TextProps{Content: "Specular"})),
						),
						matrix.Row(
							matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter}},
							neo.Button(neo.ButtonProps{Label: "Notify", Filled: true, Color: neo.ColorPrimary, TestID: "btn-notify"}),
							neo.Badge(neo.BadgeProps{Value: "3", Color: neo.ColorError},
								neo.Pill(neo.PillProps{Label: "Inbox", Tinted: true, Color: neo.ColorPrimary}),
							),
							neo.LoadingMatrix(neo.LoadingMatrixProps{Label: "Matrix", TestID: "loader"}),
							matrix.Box(matrix.HostProps{Style: style.Style{FlexGrow: 1}},
								neo.ProgressBar(neo.ProgressBarProps{Value: 58, Buffer: 78, ShowPercent: true}),
							),
						),
						neo.DialogConfirm(neo.DialogConfirmProps{
							Open:    open,
							Title:   "Confirm Morphonic Action",
							Message: "Apply the active OKLCH theme configuration?",
							TestID:  "dlg",
						}),
					)
				}),
			),
		)
	}

	mem := term.NewMemoryTerminal(140, 32)
	caps := mem.Capabilities()
	caps.KittyGraphics = true
	caps.CellWidthPx = 10
	caps.CellHeightPx = 20
	mem.SetCapabilities(caps)

	h, err := harness.NewWithOptions(app, 140, 32, matrix.WithTerminal(mem))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Select Warm preset (nested inset button overlapping raised ButtonGroup -> emits z=1).
	if !h.ClickTestID("picker-preset-Warm") {
		t.Fatal("missing Warm preset button")
	}
	if !strings.Contains(mem.Output(), ",z=1,") {
		t.Fatalf("expected nested inset preset & corner badge orb to emit z=1 stacking in Kitty output")
	}

	// Trigger Toast Portal + full-screen translucent backdrop DialogConfirm Portal simultaneously!
	mem.ResetOutput()
	pushToast()
	setDialog(true)
	h.Engine().FlushSync()

	dlgNode := h.FindByTestID("dlg")
	if dlgNode == nil {
		t.Fatal("expected DialogConfirm mounted")
	}

	// Outside the Dialog card & Toast card, ZERO cells may degrade into HalfBlock ('▀' or '▄')!
	loaderNode := h.FindByTestID("loader")
	notifyNode := h.FindByTestID("btn-notify")
	if loaderNode == nil || notifyNode == nil {
		t.Fatal("missing loader or notify button")
	}
	for _, r := range []term.Rect{loaderNode.Rect, notifyNode.Rect} {
		for y := r.Y; y < r.Y+r.H; y++ {
			for x := r.X; x < r.X+r.W; x++ {
				ch := h.CellAt(x, y).Rune
				if ch == '▀' || ch == '▄' {
					t.Fatalf("unexpected HalfBlock pixelation %q at (%d,%d) inside background widget %+v while Dialog open", ch, x, y, r)
				}
			}
		}
	}

	// Steady-state frame with no visual change must emit 0 bytes to Kitty!
	mem.ResetOutput()
	h.Engine().Step(0)
	if got := len(mem.Output()); got != 0 {
		t.Fatalf("expected 0 Kitty bytes on quiescent step, got %d", got)
	}
}

func BenchmarkNeoKittyFullScreenRender(b *testing.B) {
	var setTickFn func(int)
	app := func(c *matrix.Ctx) matrix.Node {
		tick, setTick := matrix.UseState(c, 0)
		setTickFn = setTick
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight, InitialRenderMode: neo.RenderPixels},
			matrix.Col(
				matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.Pad(1), Gap: 1}},
				neo.Card(neo.CardProps{Elevation: 3, Shadow: true, Horizontal: true},
					neo.Text(neo.TextProps{Content: "Header tick"}),
					neo.ThemeSelectors(neo.ThemeSelectorsProps{ShowRenderMode: true}),
				),
				neo.ThemePicker(neo.ThemePickerProps{}),
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 1, Width: style.Pct(100)}},
					neo.Card(neo.CardProps{Title: "Raised +3", Elevation: 3, Shadow: true, FlexGrow: 1}, neo.Text(neo.TextProps{Content: "A"})),
					neo.Card(neo.CardProps{Title: "Inset -3", Elevation: -3, FlexGrow: 1}, neo.Text(neo.TextProps{Content: "B"})),
					neo.Card(neo.CardProps{Title: "Convex +4", Elevation: 4, Convex: true, Shadow: true, FlexGrow: 1}, neo.Text(neo.TextProps{Content: "C"})),
					neo.Card(neo.CardProps{Title: "Glass +2", Elevation: 2, Glass: true, Shadow: true, FlexGrow: 1}, neo.Text(neo.TextProps{Content: "D"})),
				),
				neo.Divider(neo.DividerProps{Label: "Interactive Controls", Elevation: -2}),
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 1}},
					neo.Button(neo.ButtonProps{Label: "Notify", Filled: true, Color: neo.ColorPrimary}),
					neo.Button(neo.ButtonProps{Label: "Raised", Elevation: 3}),
					neo.Button(neo.ButtonProps{Label: "Dialog", Tinted: true, Color: neo.ColorSecondary}),
					neo.Button(neo.ButtonProps{Label: "Glass", Glass: true, Elevation: 2}),
					neo.Badge(neo.BadgeProps{Value: "3", Color: neo.ColorError},
						neo.Pill(neo.PillProps{Label: "Inbox", Tinted: true, Color: neo.ColorPrimary}),
					),
				),
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter}},
					neo.LoadingMatrix(neo.LoadingMatrixProps{Label: "Matrix"}),
					matrix.Box(matrix.HostProps{Style: style.Style{FlexGrow: 1}},
						neo.ProgressBar(neo.ProgressBarProps{Value: float64(50 + tick%2), Buffer: 80, ShowPercent: true}),
					),
				),
			),
		)
	}

	mem := term.NewMemoryTerminal(180, 44)
	caps := mem.Capabilities()
	caps.KittyGraphics = true
	caps.CellWidthPx = 12
	caps.CellHeightPx = 24
	mem.SetCapabilities(caps)

	h, err := harness.NewWithOptions(app, 180, 44, matrix.WithTerminal(mem))
	if err != nil {
		b.Fatal(err)
	}
	defer h.Close()

	// Warm up both alternating states once to measure steady-state 60fps interaction frame latency.
	setTickFn(1)
	h.Engine().FlushSync()
	setTickFn(0)
	h.Engine().FlushSync()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mem.ResetOutput()
		setTickFn(i)
		h.Engine().FlushSync()
	}
}

func TestTabsCollapseAndStepper(t *testing.T) {
	closedTab := ""
	activeTab := "one"
	guardAllow := false
	cancelledStep := -1

	app := func(c *matrix.Ctx) matrix.Node {
		tab, setTab := matrix.UseState(c, activeTab)
		activeTab = tab
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			matrix.Col(
				matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.Pad(1), Width: style.Pct(100)}},
				neo.Tabs(neo.TabsProps{
					ActiveID: tab,
					Closable: true,
					TestID:   "tabs",
					OnChange: setTab,
					OnClose:  func(id string) { closedTab = id },
					Items: []neo.TabItem{
						{ID: "one", Label: "First", Badge: "1", Content: matrix.Text("PanelOne")},
						{ID: "two", Label: "Second", Content: matrix.Text("PanelTwo")},
						{ID: "dis", Label: "Disabled", Disabled: true},
					},
				}),
				neo.Accordion(neo.AccordionProps{
					OpenID:  "a1",
					Divider: true,
					TestID:  "acc",
					Items: []neo.AccordionItem{
						{ID: "a1", Label: "AccOne", Description: "Desc1", Content: matrix.Text("AccBody1")},
						{ID: "a2", Label: "AccTwo", Content: matrix.Text("AccBody2")},
					},
				}),
				neo.Stepper(neo.StepperProps{
					ShowCancel: true,
					TestID:     "stp",
					OnBeforeStep: func(cur, next int) bool {
						if cur == 0 && next == 1 && !guardAllow {
							return false
						}
						return true
					},
					OnCancel: func(a int) { cancelledStep = a },
					Steps: []neo.StepperStep{
						{Title: "S1", Description: "Intro", Render: func(_ neo.StepperContext) matrix.Node { return matrix.Text("Step1Body") }},
						{Title: "S2", Render: func(_ neo.StepperContext) matrix.Node { return matrix.Text("Step2Body") }},
						{Title: "S3", Render: func(_ neo.StepperContext) matrix.Node { return matrix.Text("Step3Body") }},
					},
				}),
			),
		)
	}

	h, err := harness.New(app, 80, 44)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Tabs: click Second, close First, arrow navigation.
	if !h.Contains("PanelOne") {
		t.Fatalf("expected PanelOne initially:\n%s", h.ScreenText())
	}
	h.ClickTestID("tabs-tab-two")
	if activeTab != "two" || !h.Contains("PanelTwo") {
		t.Fatalf("expected PanelTwo after click:\n%s", h.ScreenText())
	}
	h.ClickTestID("tabs-close-one")
	if closedTab != "one" {
		t.Fatalf("expected closedTab='one', got %q", closedTab)
	}

	// Accordion: AccBody1 open initially; clicking AccTwo collapses AccOne and opens AccBody2.
	if !h.Contains("AccBody1") {
		t.Fatalf("expected AccBody1 open:\n%s", h.ScreenText())
	}
	h.ClickTestID("acc-a2-trigger")
	h.AdvanceClock(400 * time.Millisecond) // 300ms reference collapse transition
	if h.Contains("AccBody1") || !h.Contains("AccBody2") {
		t.Fatalf("accordion failed to switch open item:\n%s", h.ScreenText())
	}

	// Stepper: OnBeforeStep guard blocks Next when guardAllow=false.
	if !h.Contains("Step1Body") {
		t.Fatalf("expected Step1Body:\n%s", h.ScreenText())
	}
	h.ClickTestID("stp-next")
	if !h.Contains("Step1Body") {
		t.Fatal("OnBeforeStep should have blocked transition to step 2")
	}
	guardAllow = true
	h.ClickTestID("stp-next")
	if !h.Contains("Step2Body") {
		t.Fatalf("expected Step2Body after guard unlocked:\n%s", h.ScreenText())
	}
	h.ClickTestID("stp-prev")
	if !h.Contains("Step1Body") {
		t.Fatalf("expected Step1Body after Previous:\n%s", h.ScreenText())
	}
	h.ClickTestID("stp-progress-mark-2")
	if !h.Contains("Step3Body") {
		t.Fatalf("expected Step3Body after clicking progress mark 2:\n%s", h.ScreenText())
	}
	h.ClickTestID("stp-cancel")
	if cancelledStep != 2 {
		t.Fatalf("expected cancelledStep=2, got %d", cancelledStep)
	}
}

func TestFloatingDialogDrawerNotificationsTooltipAndMenu(t *testing.T) {
	confirmed := false
	menuChoice := ""

	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.NotificationProvider(
				neo.NotificationProviderProps{
					Placement:   neo.PlacementTopEnd,
					DefaultDur:  1000 * time.Millisecond,
					StackTestID: "notif-stack",
				},
				matrix.FC0(func(c *matrix.Ctx) matrix.Node {
					notifs := neo.UseNotifications(c)
					dlgOpen, setDlgOpen := matrix.UseState(c, false)
					drwOpen, setDrwOpen := matrix.UseState(c, false)

					return matrix.Col(
						matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.Pad(2)}},
						matrix.Row(
							matrix.HostProps{Style: style.Style{Gap: 1}},
							neo.Tooltip(
								neo.TooltipProps{
									Text:   "HelpfulTip",
									Delay:  100 * time.Millisecond,
									TestID: "tip",
								},
								neo.Button(neo.ButtonProps{
									Label:   "OpenDlg",
									Text:    true,
									TestID:  "open-dlg",
									OnClick: func() { setDlgOpen(true) },
								}),
							),
							neo.Button(neo.ButtonProps{
								Label:   "OpenDrw",
								Text:    true,
								TestID:  "open-drw",
								OnClick: func() { setDrwOpen(true) },
							}),
							neo.Button(neo.ButtonProps{
								Label:   "Toast",
								Text:    true,
								TestID:  "emit-toast",
								OnClick: func() { notifs.Success("Saved", "ToastBody") },
							}),
							neo.Menu(neo.MenuProps{
								TestID:  "menu",
								Trigger: neo.Button(neo.ButtonProps{Label: "Actions", Text: true}),
								Items: []neo.MenuItem{
									{ID: "edit", Label: "Edit", Shortcut: "E", OnSelect: func() { menuChoice = "edit" }},
									{Divider: true},
									{ID: "del", Label: "Delete", Color: neo.ColorError, OnSelect: func() { menuChoice = "del" }},
								},
							}),
						),
						neo.DialogConfirm(neo.DialogConfirmProps{
							Open:        dlgOpen,
							Title:       "ConfirmSave",
							Message:     "Proceed with changes?",
							Destructive: true,
							TestID:      "dlg",
							OnConfirm:   func() { confirmed = true; setDlgOpen(false) },
							OnCancel:    func() { setDlgOpen(false) },
						}),
						neo.Drawer(neo.DrawerProps{
							Open:      drwOpen,
							Title:     "SideDrawer",
							Placement: neo.PlacementRight,
							TestID:    "drw",
							OnClose:   func() { setDrwOpen(false) },
						}, matrix.Text("DrawerContent")),
					)
				}),
			),
		)
	}

	h, err := harness.New(app, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Tooltip hover + AdvanceClock.
	openDlgNode := h.FindByTestID("open-dlg")
	h.Hover(openDlgNode.Rect.X+1, openDlgNode.Rect.Y)
	h.AdvanceClock(150 * time.Millisecond)
	if !h.Contains("HelpfulTip") {
		t.Fatalf("expected Tooltip after hover delay:\n%s", h.ScreenText())
	}
	h.Hover(0, 0)

	// DialogConfirm open & confirm.
	h.ClickTestID("open-dlg")
	if !h.Contains("ConfirmSave") || !h.Contains("Proceed with changes?") {
		t.Fatalf("expected DialogConfirm open:\n%s", h.ScreenText())
	}
	h.ClickTestID("dlg-confirm")
	if !confirmed || h.Contains("ConfirmSave") {
		t.Fatalf("expected DialogConfirm closed and confirmed=%v", confirmed)
	}

	// Drawer open & Escape close.
	h.ClickTestID("open-drw")
	h.AdvanceClock(450 * time.Millisecond) // reference drawer slide-in (400ms)
	if !h.Contains("SideDrawer") || !h.Contains("DrawerContent") {
		t.Fatalf("expected Drawer open:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEscape)
	h.AdvanceClock(250 * time.Millisecond) // reference drawer slide-out (200ms)
	if h.Contains("DrawerContent") {
		t.Fatalf("expected Escape to close Drawer:\n%s", h.ScreenText())
	}

	// Notification push & auto-expire via FakeClock.
	h.ClickTestID("emit-toast")
	h.AdvanceClock(650 * time.Millisecond) // reference toast fly-in (600ms)
	if !h.Contains("ToastBody") {
		t.Fatalf("expected ToastBody visible:\n%s", h.ScreenText())
	}
	h.AdvanceClock(1000 * time.Millisecond) // expires at 1000ms, then plays the 600ms reference exit
	if h.Contains("ToastBody") {
		t.Fatalf("expected toast to auto-expire after duration:\n%s", h.ScreenText())
	}

	// Menu open, Down/Enter selection.
	h.ClickTestID("menu-trigger")
	if !h.Contains("Delete") {
		t.Fatalf("expected Menu items:\n%s", h.ScreenText())
	}
	h.Press(term.KeyDown)
	h.Press(term.KeyEnter)
	if menuChoice != "del" {
		t.Fatalf("expected menuChoice='del', got %q", menuChoice)
	}
}

func TestNotificationsFocusAndDynamicTooltip(t *testing.T) {
	var dismissedIDs []string
	var stickyID string
	var negDurID string
	var autoID string

	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.NotificationProvider(
				neo.NotificationProviderProps{
					Placement:   neo.PlacementTopEnd,
					DefaultDur:  900 * time.Millisecond,
					StackTestID: "nstack",
				},
				matrix.FC0(func(c *matrix.Ctx) matrix.Node {
					notifs := neo.UseNotifications(c)
					dlgClosableOpen, setDlgClosableOpen := matrix.UseState(c, false)
					dlgNoCloseOpen, setDlgNoCloseOpen := matrix.UseState(c, false)
					drwOpen, setDrwOpen := matrix.UseState(c, false)
					menuOpen, setMenuOpen := matrix.UseState(c, false)

					return matrix.Col(
						matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), JustifyContent: style.JustifySpaceBetween, Padding: style.Pad(1)}},
						matrix.Row(
							matrix.HostProps{Style: style.Style{Gap: 1}},
							neo.Button(neo.ButtonProps{
								Label:   "FocusAnchor",
								FocusID: "focus-anchor",
								TestID:  "focus-anchor",
							}),
							neo.Button(neo.ButtonProps{
								Label:  "PushNotifs",
								TestID: "push-notifs",
								OnClick: func() {
									stickyID = notifs.Push(neo.NotificationItem{
										Title:     "StickyTitle",
										Subtitle:  "StickySub",
										Content:   "StickyBody",
										Sticky:    true,
										OnDismiss: func(id string) { dismissedIDs = append(dismissedIDs, id) },
									})
									negDurID = notifs.Push(neo.NotificationItem{
										Title:     "NegDurTitle",
										Content:   "NegDurBody",
										Duration:  -1,
										OnDismiss: func(id string) { dismissedIDs = append(dismissedIDs, id) },
									})
									autoID = notifs.Push(neo.NotificationItem{
										Title:     "AutoTitle",
										Subtitle:  "AutoSub",
										Content:   "AutoBody",
										OnDismiss: func(id string) { dismissedIDs = append(dismissedIDs, id) },
									})
								},
							}),
							neo.Button(neo.ButtonProps{
								Label:   "DlgClose",
								TestID:  "open-dlg-c",
								OnClick: func() { setDlgClosableOpen(true) },
							}),
							neo.Button(neo.ButtonProps{
								Label:   "DlgNoClose",
								TestID:  "open-dlg-nc",
								OnClick: func() { setDlgNoCloseOpen(true) },
							}),
							neo.Button(neo.ButtonProps{
								Label:   "DrwFocus",
								TestID:  "open-drw-f",
								OnClick: func() { setDrwOpen(true) },
							}),
							neo.Menu(neo.MenuProps{
								Open:         &menuOpen,
								OnOpenChange: setMenuOpen,
								TestID:       "fmenu",
								Trigger:      neo.Button(neo.ButtonProps{Label: "MenuBtn", TestID: "menu-btn"}),
								Items: []neo.MenuItem{
									{ID: "one", Label: "One"},
								},
							}),
							neo.Button(neo.ButtonProps{
								Label:   "OpenMenuProg",
								FocusID: "open-menu-prog",
								TestID:  "open-menu-prog",
								OnClick: func() { setMenuOpen(true) },
							}),
						),
						neo.Tooltip(
							neo.TooltipProps{
								Text:      "Line one\nLine two\nLine three\nLine four\nLine five",
								Delay:     -1,
								Placement: neo.PlacementBottomStart,
								TestID:    "tall-tip",
							},
							neo.Button(neo.ButtonProps{Label: "BottomAnchor", TestID: "bottom-anchor"}),
						),
						neo.Dialog(neo.DialogProps{
							Open:    dlgClosableOpen,
							Title:   "ClosableDlg",
							TestID:  "cdlg",
							OnClose: func() { setDlgClosableOpen(false) },
						}, matrix.Text("CDlgBody")),
						neo.Dialog(neo.DialogProps{
							Open:     dlgNoCloseOpen,
							Title:    "NoCloseDlg",
							Closable: func() *bool { b := false; return &b }(),
							TestID:   "ncdlg",
							OnClose:  func() { setDlgNoCloseOpen(false) },
						}, matrix.Text("NCDlgBody")),
						neo.Drawer(neo.DrawerProps{
							Open:    drwOpen,
							Title:   "FocusDrw",
							TestID:  "fdrw",
							OnClose: func() { setDrwOpen(false) },
						}, matrix.Text("FDrwBody")),
					)
				}),
			),
		)
	}

	h, err := harness.New(app, 120, 26)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// 1. Notifications: Subtitle, Sticky, Duration < 0, DefaultDur expiration, and OnDismiss firing!
	h.ClickTestID("push-notifs")
	h.AdvanceClock(650 * time.Millisecond) // reference toast fly-in (600ms)
	if front := h.FindByText("AutoTitle"); front != nil {
		h.Hover(front.Rect.X+1, front.Rect.Y) // the collapsed pile expands on hover
	}
	if !h.Contains("StickySub") || !h.Contains("AutoSub") || !h.Contains("NegDurBody") {
		t.Fatalf("expected Subtitle and toast bodies:\n%s", h.ScreenText())
	}
	// Hovering paused the timers (reference pauseOnHover); leaving resumes them after the
	// reference 900ms, then AutoBody expires with its remaining 250ms and plays its 600ms exit.
	h.Hover(0, 0)
	h.AdvanceClock(1900 * time.Millisecond)
	if h.Contains("AutoBody") {
		t.Fatalf("expected Duration==0 toast to auto-expire using DefaultDur:\n%s", h.ScreenText())
	}
	if front := h.FindByText("NegDurTitle"); front != nil {
		h.Hover(front.Rect.X+1, front.Rect.Y) // expand the collapsed pile again
	}
	if !h.Contains("StickyBody") || !h.Contains("NegDurBody") {
		t.Fatalf("expected Sticky and Duration<0 toasts to remain open:\n%s", h.ScreenText())
	}
	if len(dismissedIDs) != 1 || dismissedIDs[0] != autoID {
		t.Fatalf("expected OnDismiss for autoID=%q, got %v", autoID, dismissedIDs)
	}
	// Click close on sticky toast -> fires OnDismiss synchronously! (The hovered pile is
	// expanded so the older card's close button is reachable; it is gone after its exit.)
	h.ClickTestID(stickyID + "-close")
	if len(dismissedIDs) != 2 || dismissedIDs[1] != stickyID {
		t.Fatalf("expected OnDismiss for stickyID=%q on close click, got %v", stickyID, dismissedIDs)
	}
	h.AdvanceClock(650 * time.Millisecond)
	if h.Contains("StickyBody") || len(dismissedIDs) != 2 || dismissedIDs[1] != stickyID {
		t.Fatalf("expected OnDismiss for stickyID=%q on close click, got %v", stickyID, dismissedIDs)
	}
	// Click close on negative-duration toast as well -> fires OnDismiss and clears TopEnd overlay.
	h.ClickTestID(negDurID + "-close")
	h.AdvanceClock(650 * time.Millisecond) // reference exit (600ms)
	if h.Contains("NegDurBody") || len(dismissedIDs) != 3 || dismissedIDs[2] != negDurID {
		t.Fatalf("expected OnDismiss for negDurID=%q on close click, got %v", negDurID, dismissedIDs)
	}

	// 2. Dialog & Drawer immediately trap focus inside Portal when opened!
	h.Engine().SetFocus("focus-anchor")
	h.Flush()
	h.ClickTestID("open-dlg-c")
	cdlgClose := h.FindByTestID("cdlg-close")
	if cdlgClose == nil || h.Engine().ActiveFocusID() != cdlgClose.FocusID {
		t.Fatalf("expected closable Dialog to auto-focus cdlg-close (%v) inside Portal, got %q", cdlgClose, h.Engine().ActiveFocusID())
	}
	h.Press(term.KeyEscape)

	h.Engine().SetFocus("focus-anchor")
	h.Flush()
	h.ClickTestID("open-dlg-nc")
	if got := h.Engine().ActiveFocusID(); got == "" || got == "focus-anchor" || got == "open-dlg-nc" {
		t.Fatalf("expected non-closable Dialog to move focus inside Portal, got %q", got)
	}
	h.Press(term.KeyEscape)

	h.Engine().SetFocus("focus-anchor")
	h.Flush()
	h.ClickTestID("open-drw-f")
	fdrwClose := h.FindByTestID("fdrw-close")
	if fdrwClose == nil || h.Engine().ActiveFocusID() != fdrwClose.FocusID {
		t.Fatalf("expected Drawer to auto-focus fdrw-close (%v) inside Portal, got %q", fdrwClose, h.Engine().ActiveFocusID())
	}
	h.Press(term.KeyEscape)

	// 3. Menu saves previous ActiveFocusID before opening and restores it on close!
	h.Engine().SetFocus("focus-anchor")
	h.Flush()
	h.ClickTestID("open-menu-prog")
	if got := h.Engine().ActiveFocusID(); got == "focus-anchor" || got == "open-menu-prog" {
		t.Fatalf("expected Menu overlay to acquire focus, got %q", got)
	}
	h.Press(term.KeyEscape)
	if got := h.Engine().ActiveFocusID(); got != "open-menu-prog" {
		t.Fatalf("expected Menu close to restore previous ActiveFocusID 'open-menu-prog', got %q", got)
	}

	// 4. Dynamic multi-line Tooltip height computes wrapped lines without clipping off bottom!
	anchor := h.FindByTestID("bottom-anchor")
	h.Hover(anchor.Rect.X+1, anchor.Rect.Y+1)
	tip := h.FindByTestID("tall-tip")
	if tip == nil {
		t.Fatalf("expected tall-tip rendered:\n%s", h.ScreenText())
	}
	if tip.Rect.H < 7 || tip.Rect.Y+tip.Rect.H > 26 {
		t.Fatalf("expected dynamic tall Tooltip height >= 7 inside viewport, rect=%+v", tip.Rect)
	}
	if !h.Contains("Line five") {
		t.Fatalf("expected all 5 wrapped lines visible in Tooltip:\n%s", h.ScreenText())
	}

	// 5. Concurrent push/dismiss/clear race test on NotificationProvider timersRef mutex.
	var notifHandle neo.NotificationHandle
	concApp := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.NotificationProvider(
				neo.NotificationProviderProps{DefaultDur: 50 * time.Millisecond},
				matrix.FC0(func(c *matrix.Ctx) matrix.Node {
					notifHandle = neo.UseNotifications(c)
					return matrix.Text("conc")
				}),
			),
		)
	}
	hc, err := harness.New(concApp, 50, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer hc.Close()
	doneCh := make(chan struct{})
	for g := 0; g < 4; g++ {
		go func(worker int) {
			defer func() { doneCh <- struct{}{} }()
			for i := 0; i < 15; i++ {
				id := notifHandle.Push(neo.NotificationItem{
					Title:     "W",
					Content:   "C",
					Duration:  10 * time.Millisecond,
					OnDismiss: func(string) {},
				})
				if i%2 == 0 {
					notifHandle.Dismiss(id)
				}
			}
		}(g)
	}
	for i := 0; i < 4; i++ {
		<-doneCh
	}
	hc.AdvanceClock(50 * time.Millisecond)
	notifHandle.Clear()
}

// showcaseRoot is the page the showcase tests drive: every kind of surface, the interactive
// components, a form, a stepper and the overlays on one screen. It is a test fixture, not a
// demo (the module's demo, cmd/neodos, carries no tests), and the wire budgets in
// showcase_kitty_budget_test.go were measured on this layout: change the two together.
func showcaseRoot(c *matrix.Ctx) matrix.Node {
	return neo.ThemeProvider(
		neo.ThemeProviderProps{
			InitialMode:      neo.ModeLight,
			InitialSource:    neo.SourceTopLeft,
			SyncRuntimeTheme: true,
		},
		neo.NotificationProvider(
			neo.NotificationProviderProps{
				Placement:  neo.PlacementBottomEnd,
				DefaultDur: 4 * time.Second,
			},
			matrix.FC0(showcasePage),
		),
	)
}

func showcasePage(c *matrix.Ctx) matrix.Node {
	app := matrix.UseApp(c)
	th := neo.UseTheme(c)
	notifs := neo.UseNotifications(c)

	tab, setTab := matrix.UseState(c, "surfaces")
	name, setName := matrix.UseState(c, "")
	pass, setPass := matrix.UseState(c, "secret")
	pin, setPin := matrix.UseState(c, "42")
	stepVal, setStepVal := matrix.UseState(c, 3.0)
	sliderVal, setSliderVal := matrix.UseState(c, 58.0)
	toggleOn, setToggleOn := matrix.UseState(c, true)
	agree, setAgree := matrix.UseState(c, true)
	roleChoice, setRoleChoice := matrix.UseState(c, "morphonic")
	selectVal, setSelectVal := matrix.UseState(c, "neo")
	pressedDemo, setPressedDemo := matrix.UseState(c, true)
	dialogOpen, setDialogOpen := matrix.UseState(c, false)
	drawerOpen, setDrawerOpen := matrix.UseState(c, false)

	// short term: drop outer pad + gaps, shadows give the space
	win := matrix.UseWindowSize(c)
	compact := win.H > 0 && win.H < 40
	outerPad := style.Pad(1)
	outerGap := 1
	pickerGap := 1
	if compact {
		outerPad = style.PadXY(1, 0)
		outerGap = 0
		pickerGap = 0
	}

	matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
		if ev.Matches("ctrl+c") || ev.Key == term.KeyRune && ev.Rune == 'q' && ev.Mod.Has(term.ModCtrl) {
			app.Quit()
		}
	})

	header := neo.Card(
		neo.CardProps{
			Elevation:  3,
			Shadow:     true,
			Horizontal: true,
			Padding:    style.PadXY(1, 0),
		},
		matrix.Col(
			matrix.HostProps{Style: style.Style{FlexGrow: 1}},
			neo.Text(neo.TextProps{
				Content: "matrix-neo • Morphonic TUI",
				Color:   neo.ColorPrimary,
				Bold:    true,
			}),
			neo.Typewriter(neo.TypewriterProps{
				Lines: []string{
					fmt.Sprintf("OKLCH %s • Light: %s", th.Mode.String(), th.Source.String()),
					"Soft directional relief in your terminal",
				},
				Mode:     neo.TypewriterLoop,
				Speed:    65 * time.Millisecond,
				Infinite: true,
			}),
		),
		neo.ThemeSelectors(neo.ThemeSelectorsProps{ShowRenderMode: true}),
	)

	surfacesTab := matrix.Col(
		matrix.HostProps{Style: style.Style{Gap: 1, Width: style.Pct(100)}},
		matrix.Col(
			matrix.HostProps{Style: style.Style{Gap: pickerGap, Width: style.Pct(100)}},
			neo.ThemePicker(neo.ThemePickerProps{IncludeSource: false}),
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 1, Width: style.Pct(100)}},
				neo.Card(neo.CardProps{Title: "Raised +3", Elevation: 3, Shadow: true, Rounded: neo.RadiusNM, FlexGrow: 1},
					neo.Text(neo.TextProps{Content: "Lit: " + th.Source.String(), Secondary: true})),
				// same shadow margin, boxes line up
				neo.Card(neo.CardProps{Title: "Inset -3", Elevation: -3, Shadow: true, FlexGrow: 1},
					neo.Text(neo.TextProps{Content: "Carved OKLCH well", Secondary: true})),
				neo.Card(neo.CardProps{Title: "Convex +4", Elevation: 4, Convex: true, Shadow: true, FlexGrow: 1},
					neo.Text(neo.TextProps{Content: "Luminance dome", Secondary: true})),
				neo.Card(neo.CardProps{Title: "Glass +2", Elevation: 2, Glass: true, Shadow: true, FlexGrow: 1},
					neo.Text(neo.TextProps{Content: "Lit specular rim", Secondary: true})),
			),
		),
		neo.Divider(neo.DividerProps{Label: "Interactive Controls", Elevation: -2}),
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1, AlignItems: style.AlignCenter}},
			neo.Button(neo.ButtonProps{
				Label:   "Notify",
				Color:   neo.ColorPrimary,
				Filled:  true,
				OnClick: func() { notifs.Success("Morphonic", "OKLCH toast emitted!") },
			}),
			neo.Button(neo.ButtonProps{
				Label:     "Raised",
				Elevation: 3,
				OnClick:   func() { notifs.Info("Raised +3", "Floating dual-Gaussian relief.") },
			}),
			neo.Button(neo.ButtonProps{
				Label:     "Pressed",
				Elevation: -2,
				Pressed:   &pressedDemo,
				OnClick:   func() { setPressedDemo(!pressedDemo) },
			}),
			neo.Button(neo.ButtonProps{
				Label:   "Dialog",
				Tinted:  true,
				Color:   neo.ColorSecondary,
				OnClick: func() { setDialogOpen(true) },
			}),
			neo.Button(neo.ButtonProps{
				Label:   "Drawer",
				Flat:    true,
				OnClick: func() { setDrawerOpen(true) },
			}),
			neo.Button(neo.ButtonProps{
				Label:     "Glass",
				Glass:     true,
				Elevation: 2,
				OnClick:   func() { notifs.Info("Frosted Glass", "Translucent OKLCH specular rim.") },
			}),
			neo.Button(neo.ButtonProps{
				Label:    "Coalesce",
				Coalesce: true,
				Color:    neo.ColorSuccess,
			}),
			neo.Badge(neo.BadgeProps{Value: "3", Color: neo.ColorError},
				neo.Pill(neo.PillProps{Label: "Inbox", Tinted: true, Color: neo.ColorPrimary}),
			),
		),
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter}},
			neo.LoadingMatrix(neo.LoadingMatrixProps{Label: "Matrix"}),
			matrix.Box(
				matrix.HostProps{Style: style.Style{FlexGrow: 1}},
				neo.ProgressBar(neo.ProgressBarProps{
					Value:       sliderVal,
					Buffer:      min(100, sliderVal+20),
					ShowPercent: true,
				}),
			),
		),
	)

	formsTab := neo.Form(
		neo.FormProps{
			Legend: "Morphonic Controls",
			OnSubmit: func(snap neo.FormSnapshot) {
				notifs.Info("Form Valid", fmt.Sprintf("%d fields captured", len(snap.Values)))
			},
			OnInvalid: func(snap neo.FormSnapshot) {
				notifs.Warning("Form Invalid", fmt.Sprintf("%d fields need a look", len(snap.Errors)))
			},
			OnReset: func() { notifs.Info("Form Reset", "Fields back to start") },
		},
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1, Width: style.Pct(100)}},
			matrix.Box(matrix.HostProps{Style: style.Style{FlexGrow: 1}},
				neo.Input(neo.InputProps{
					Label:       "Display Name",
					Name:        "name",
					Value:       name,
					Placeholder: "Ada Lovelace",
					Clearable:   true,
					Required:    true,
					OnChange:    setName,
				}),
			),
			matrix.Box(matrix.HostProps{Style: style.Style{FlexGrow: 1}},
				neo.PasswordInput(neo.PasswordInputProps{
					Label:    "Passphrase",
					Name:     "pass",
					Value:    pass,
					OnChange: setPass,
				}),
			),
		),
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter}},
			neo.PinInput(neo.PinInputProps{Label: "PIN", Value: pin, Count: 4, OnChange: setPin}),
			neo.NumberStep(neo.NumberStepProps{Label: "Elevation", Value: stepVal, OnChange: setStepVal}),
			neo.Range(neo.RangeProps{Label: "Progress", Value: sliderVal, OnChange: setSliderVal}),
		),
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter}},
			neo.Switch(neo.SwitchProps{Label: "Morphonic Relief", Checked: toggleOn, OnChange: setToggleOn}),
			neo.Checkbox(neo.CheckboxProps{Label: "Accept Tokens", Checked: agree, OnChange: setAgree}),
			neo.RadioGroup(neo.RadioGroupProps{
				Horizontal: true,
				Value:      roleChoice,
				Options: []neo.RadioOption{
					{Value: "morphonic", Label: "Morphonic"},
					{Value: "glass", Label: "Glass"},
				},
				OnChange: setRoleChoice,
			}),
			neo.Select(neo.SelectProps{
				Value: selectVal,
				Options: []neo.SelectOption{
					{Value: "neo", Label: "Neo OKLCH"},
					{Value: "frost", Label: "Frosted Glass"},
				},
				OnChange: setSelectVal,
			}),
		),
		matrix.FC0(showcaseFormActions),
	)

	wizardTab := matrix.Col(
		matrix.HostProps{Style: style.Style{Gap: 1, Width: style.Pct(100)}},
		neo.Stepper(neo.StepperProps{
			ShowCancel: true,
			Steps: []neo.StepperStep{
				{Title: "Palette", Description: "Configure perceptual OKLCH tokens", Render: func(_ neo.StepperContext) matrix.Node {
					return neo.Mark(neo.MarkProps{Text: "Seeded from WhiteSoft (L=0.93) and Grey (L=0.2768)", Filter: "OKLCH"})
				}},
				{Title: "Lighting", Description: "Rotate four-corner light origin", Render: func(_ neo.StepperContext) matrix.Node {
					return neo.Accordion(neo.AccordionProps{
						Items: []neo.AccordionItem{
							{ID: "a", Label: "Directional Bevels", Content: neo.Text(neo.TextProps{Content: "Lit edges face source; shaded edges oppose.", Secondary: true})},
							{ID: "b", Label: "Adaptive Rendering", Content: neo.Text(neo.TextProps{Content: "Pixel graphics when supported, crisp curved text fallback otherwise.", Secondary: true})},
						},
					})
				}},
				{Title: "Deploy", Description: "Ready for terminal rendering", Render: func(_ neo.StepperContext) matrix.Node {
					return neo.Ellipsis(neo.EllipsisProps{Text: "All systems nominal in TrueColor terminal buffers.", MaxLines: 1})
				}},
			},
		}),
	)

	return matrix.Col(
		matrix.HostProps{
			Style: style.Style{
				Width:   style.Pct(100),
				Height:  style.Pct(100),
				Padding: outerPad,
				Gap:     outerGap,
			},
		},
		header,
		neo.Tabs(neo.TabsProps{
			ActiveID: tab,
			OnChange: setTab,
			Items: []neo.TabItem{
				{ID: "surfaces", Label: "Surfaces & Badges", Content: surfacesTab},
				{ID: "forms", Label: "Inputs & Form", Content: formsTab},
				{ID: "wizard", Label: "Stepper & Collapse", Content: wizardTab},
			},
		}),
		neo.DialogConfirm(neo.DialogConfirmProps{
			Open:      dialogOpen,
			Title:     "Confirm Morphonic Action",
			Message:   "Apply the active OKLCH theme configuration?",
			OnConfirm: func() { setDialogOpen(false); notifs.Info("Confirmed", "Settings saved.") },
			OnCancel:  func() { setDialogOpen(false) },
		}),
		neo.Drawer(neo.DrawerProps{
			Open:      drawerOpen,
			Title:     "Neo Inspector",
			Placement: neo.PlacementRight,
			OnClose:   func() { setDrawerOpen(false) },
		}, neo.Text(neo.TextProps{Content: fmt.Sprintf("Mode: %s\nSource: %s\nShadowIntensity: %.2f", th.Mode, th.Source, th.ShadowIntensity)})),
	)
}

// own component: UseForm needs the form above it
func showcaseFormActions(c *matrix.Ctx) matrix.Node {
	form := neo.UseForm(c)
	return matrix.Row(
		matrix.HostProps{Style: style.Style{Gap: 1, AlignItems: style.AlignCenter}},
		neo.Button(neo.ButtonProps{Label: "Submit", Color: neo.ColorPrimary, Filled: true, OnClick: func() { form.Submit() }}),
		neo.Button(neo.ButtonProps{Label: "Reset", Flat: true, OnClick: form.Reset}),
	)
}

// The showcase page end to end: theme controls, notifications, dialog and drawer, the tabs,
// the form with its buttons, and the stepper.
func TestShowcaseWalkthrough(t *testing.T) {
	h, err := harness.New(showcaseRoot, 110, 42)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("matrix-neo") || !h.Contains("Raised +3") {
		t.Fatalf("expected the showcase on the initial screen:\n%s", h.ScreenText())
	}

	// Exercise theme toggle, source rotation, presets, notifications, dialogs, drawers, tabs, and forms.
	h.AdvanceClock(250 * time.Millisecond)
	h.ClickText("Light") // switches to Dark mode
	if !h.Contains("Dark") {
		t.Fatalf("expected Dark mode after toggling Light:\n%s", h.ScreenText())
	}
	h.ClickText("top-left") // cycles light source to top-right
	if !h.Contains("top-right") {
		t.Fatalf("expected top-right source after cycling:\n%s", h.ScreenText())
	}
	h.ClickText("Slate")
	h.ClickText("Notify")
	h.AdvanceClock(650 * time.Millisecond) // toasts fly in over the reference 600ms
	if !h.Contains("OKLCH toast emitted!") {
		t.Fatalf("expected notification toast:\n%s", h.ScreenText())
	}

	// Open DialogConfirm, Tab from Close -> Cancel -> Confirm and activate with Enter.
	h.ClickText("Dialog")
	if !h.Contains("Confirm Morphonic Action") {
		t.Fatalf("expected DialogConfirm open:\n%s", h.ScreenText())
	}
	h.Press(term.KeyTab)
	h.Press(term.KeyTab)
	h.Press(term.KeyEnter)
	h.AdvanceClock(650 * time.Millisecond)
	if !h.Contains("Settings saved.") {
		t.Fatalf("expected DialogConfirm confirmation toast:\n%s", h.ScreenText())
	}

	// Open DialogConfirm again and cancel via Escape.
	h.ClickText("Dialog")
	h.Press(term.KeyEscape)

	// Let notifications expire so TopEnd is clear, then open Drawer and inspect live theme text.
	h.AdvanceClock(5 * time.Second)
	h.ClickText("Drawer")
	h.AdvanceClock(450 * time.Millisecond) // the drawer slides in over the reference 400ms
	if !h.Contains("Neo Inspector") || !h.Contains("ShadowIntensity:") {
		t.Fatalf("expected Drawer open:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEscape)
	h.AdvanceClock(250 * time.Millisecond) // the drawer slides out over the reference 200ms
	if h.Contains("Neo Inspector") {
		t.Fatalf("expected Drawer gone after its exit:\n%s", h.ScreenText())
	}

	h.ClickText("Inputs & Form")
	if !h.Contains("Morphonic Controls") {
		t.Fatalf("expected Forms tab content:\n%s", h.ScreenText())
	}
	h.ClickText("Morphonic Relief")
	h.ClickText("Accept Tokens")
	h.ClickText("Glass")

	// The form's own buttons, which reach it through UseForm: a required field left empty is
	// reported to OnInvalid, the filled-in form goes to OnSubmit, and Reset puts every field
	// back where it started.
	h.ClickText("Submit")
	h.AdvanceClock(650 * time.Millisecond)
	if !h.Contains("Form Invalid") {
		t.Fatalf("expected Submit with an empty required field to report the form invalid:\n%s", h.ScreenText())
	}
	h.AdvanceClock(5 * time.Second) // let the toast expire
	h.ClickText("Ada Lovelace")
	h.Type("Ada")
	h.ClickText("Submit")
	h.AdvanceClock(650 * time.Millisecond)
	if !h.Contains("Form Valid") || h.Contains("Form Invalid") {
		t.Fatalf("expected Submit of the filled-in form to reach OnSubmit:\n%s", h.ScreenText())
	}
	h.ClickText("Reset")
	h.AdvanceClock(650 * time.Millisecond)
	if !h.Contains("Form Reset") || !h.Contains("Ada Lovelace") {
		t.Fatalf("expected Reset to notify and to empty the name field again (placeholder back):\n%s", h.ScreenText())
	}
	h.AdvanceClock(5 * time.Second)

	h.ClickText("Stepper & Collapse")
	if !h.Contains("Palette") {
		t.Fatalf("expected Stepper tab content:\n%s", h.ScreenText())
	}
	h.ClickText("Next")
	if !h.Contains("Directional Bevels") {
		t.Fatalf("expected Lighting step content:\n%s", h.ScreenText())
	}
	h.ClickText("Directional Bevels")
	h.ClickText("Next")
	if !h.Contains("All systems nominal") {
		t.Fatalf("expected Deploy step content:\n%s", h.ScreenText())
	}

	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'q', Mod: term.ModCtrl})
}

// widgetRenderModes are the two ways a widget is drawn: text cells, and pixel strips on a
// Kitty terminal.
var widgetRenderModes = []neo.RenderMode{neo.RenderText, neo.RenderPixels}

// widgetLook renders node alone and returns everything it looks like: the screen's text and
// cell styles plus the layout and pixel hash of every image strip placed.
func widgetLook(t *testing.T, rm neo.RenderMode, mode neo.Mode, node matrix.Node) string {
	t.Helper()
	const w, h = 48, 10
	mem := term.NewMemoryTerminal(w, h)
	if rm == neo.RenderPixels {
		caps := mem.Capabilities()
		caps.KittyGraphics = true
		caps.CellWidthPx = 10
		caps.CellHeightPx = 20
		mem.SetCapabilities(caps)
	}
	hr, err := harness.NewWithOptions(func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: mode, InitialRenderMode: rm},
			matrix.Box(matrix.HostProps{Style: style.Style{Padding: style.Pad(1)}}, node))
	}, w, h, matrix.WithTerminal(mem))
	if err != nil {
		t.Fatal(err)
	}
	defer hr.Close()
	hr.Flush()
	var sb strings.Builder
	buf := hr.Engine().ScreenBuffer()
	sb.WriteString(buf.PlainText())
	sb.WriteByte('\n')
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fmt.Fprintf(&sb, "%+v\n", buf.At(x, y))
		}
	}
	for _, img := range buf.Images {
		fmt.Fprintf(&sb, "image %d at %+v pixels %x\n", img.ID, img.Rect, img.Hash)
	}
	return sb.String()
}
