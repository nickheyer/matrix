package neo_test

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

func TestCoverageIconsPressedSourcesAndDivider(t *testing.T) {
	names := []neo.IconName{
		neo.IconSun, neo.IconMoon, neo.IconTheme, neo.IconClose, neo.IconClear,
		neo.IconConfirm, neo.IconCancel, neo.IconAdd, neo.IconMinus, neo.IconArrowLeft,
		neo.IconArrowRight, neo.IconArrowUp, neo.IconArrowDown, neo.IconDoubleChevronLeft,
		neo.IconDoubleChevronRight, neo.IconChevronDown, neo.IconChevronRight,
		neo.IconSearch, neo.IconWatch, neo.IconWatchOff, neo.IconRefresh, neo.IconRestore,
		neo.IconCog, neo.IconPaint, neo.IconPencil, neo.IconInfo, neo.IconSuccess,
		neo.IconWarning, neo.IconError, neo.IconCheckboxChecked, neo.IconCheckboxEmpty,
		neo.IconCheckboxMixed, neo.IconRadioChecked, neo.IconRadioEmpty,
		neo.IconSwitchOn, neo.IconSwitchOff, neo.IconCube, neo.IconWave, "custom",
	}
	for _, n := range names {
		if neo.IconGlyph(n) == "" {
			t.Fatalf("empty IconGlyph for %q", n)
		}
	}
	if neo.SpinnerGlyph(-1) == "" || neo.SpinnerGlyph(100) == "" {
		t.Fatal("SpinnerGlyph failed on negative/large tick")
	}

	pal := neo.DefaultDarkPalette()
	buf := term.NewBuffer(30, 12)
	buf.Clear(pal.BG.ToStyleColor())
	for _, src := range []neo.LightSource{neo.SourceTopLeft, neo.SourceTopRight, neo.SourceBottomRight, neo.SourceBottomLeft} {
		neo.PaintSurface(buf, term.Rect{X: 1, Y: 1, W: 12, H: 5}, neo.SurfaceVisual{
			Elevation: -3,
			Pressed:   true,
			Shadow:    true,
			Color:     neo.ColorPrimary,
		}, pal, src)
		neo.PaintSurface(buf, term.Rect{X: 14, Y: 1, W: 12, H: 5}, neo.SurfaceVisual{
			Elevation: 5,
			Convex:    true,
			Shadow:    true,
			Rounded:   neo.RadiusNone,
		}, pal, src)
	}
	neo.PaintSurface(buf, term.Rect{X: 1, Y: 7, W: 12, H: 4}, neo.SurfaceVisual{
		Elevation:  2,
		Borderless: true,
		Tinted:     true,
		Glass:      true,
	}, pal, neo.SourceTopLeft)

	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			matrix.Row(
				matrix.HostProps{Style: style.Style{Height: style.Cells(4), Gap: 1, Padding: style.Pad(1)}},
				neo.Divider(neo.DividerProps{Vertical: true, Elevation: -4}),
				neo.Divider(neo.DividerProps{Vertical: true, Flat: true, Glass: true}),
				neo.Divider(neo.DividerProps{Vertical: true, Skeleton: true}),
				neo.Icon(neo.IconSuccess, neo.Green.ToStyleColor()),
				neo.CheckboxButton(neo.CheckboxButtonProps{Indeterminate: true, Label: "Mixed"}),
				neo.Checkbox(neo.CheckboxProps{Indeterminate: true, Error: "Err", Label: "Ind"}),
				neo.Checkbox(neo.CheckboxProps{Message: "Hint", Label: "Msg"}),
				neo.Ellipsis(neo.EllipsisProps{Text: "Line one\nLine two\nLine three", MaxLines: 2, Width: style.Cells(16)}),
			),
		)
	}
	h, err := matrixtest.New(app, 80, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if !h.Contains("Mixed") || !h.Contains("Err") || !h.Contains("Hint") {
		t.Fatalf("missing expected coverage view:\n%s", h.ScreenText())
	}
}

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

	h, err := matrixtest.New(app, 80, 26)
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

	h, err := matrixtest.New(app, 90, 42)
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
