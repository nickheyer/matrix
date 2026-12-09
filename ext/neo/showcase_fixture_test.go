package neo_test

import (
	"fmt"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// showcaseRoot is the page the showcase tests drive: every kind of surface, the interactive
// components, a form, a stepper and the overlays on one screen, as the neo-demo application
// (cmd/neo-demo) lays them out. It is a fixture of its own - a demo carries no tests - and
// the wire budgets in showcase_kitty_budget_test.go were measured on this layout: change the
// two together.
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
