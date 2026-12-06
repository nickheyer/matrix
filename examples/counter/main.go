package main

import (
	"fmt"
	"os"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/devtools"
	"github.com/nickheyer/matrix/keymap"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

func main() {
	if err := matrix.RunWith(App,
		matrix.WithTitle("Matrix Counter"),
		matrix.WithTheme(&style.TokyoNight),
		devtools.Option(),
	); err != nil {
		fmt.Fprintf(os.Stderr, "matrix error: %v\n", err)
		os.Exit(1)
	}
}

// App is the root component for the Counter example.
func App(c *matrix.Ctx) matrix.Node {
	th := matrix.UseTheme(c)
	app := matrix.UseApp(c)
	themes := style.AllThemes()

	count, setCount := matrix.UseStateFunc(c, 0)
	themeIdx, setThemeIdx := matrix.UseState(c, 0)

	inc := func() { setCount(func(n int) int { return n + 1 }) }
	dec := func() { setCount(func(n int) int { return n - 1 }) }
	reset := func() { setCount(func(int) int { return 0 }) }
	cycleTheme := func() {
		next := (themeIdx + 1) % len(themes)
		setThemeIdx(next)
		app.SetTheme(themes[next])
	}

	reg := keymap.MustNewStrict(
		keymap.Binding{
			ID:         "inc",
			Keys:       []string{"+", "k", "up"},
			Category:   "Counter",
			Title:      "Increment",
			ShortLabel: "Inc",
			Priority:   50,
			Run:        inc,
		},
		keymap.Binding{
			ID:         "dec",
			Keys:       []string{"-", "j", "down"},
			Category:   "Counter",
			Title:      "Decrement",
			ShortLabel: "Dec",
			Priority:   40,
			Run:        dec,
		},
		keymap.Binding{
			ID:         "reset",
			Keys:       []string{"r"},
			Category:   "Counter",
			Title:      "Reset to Zero",
			ShortLabel: "Reset",
			Priority:   30,
			Run:        reset,
		},
		keymap.Binding{
			ID:         "theme",
			Keys:       []string{"t"},
			Category:   "Appearance",
			Title:      "Cycle Theme",
			ShortLabel: "Theme",
			Priority:   20,
			Run:        cycleTheme,
		},
		keymap.Binding{
			ID:         "quit",
			Keys:       []string{"q", "ctrl+q"},
			Category:   "App",
			Title:      "Quit",
			ShortLabel: "Quit",
			Priority:   10,
			Run:        app.Quit,
		},
	)
	km := keymap.UseKeymap(c, reg)

	badgeVariant := ui.VariantInfo
	badgeLabel := "ZERO"
	if count > 0 {
		badgeVariant = ui.VariantSuccess
		badgeLabel = "POSITIVE"
	} else if count < 0 {
		badgeVariant = ui.VariantDanger
		badgeLabel = "NEGATIVE"
	}

	return matrix.Col(
		matrix.HostProps{
			Style: style.Style{
				Width:          style.Pct(100),
				Height:         style.Pct(100),
				BG:             th.Canvas,
				JustifyContent: style.JustifySpaceBetween,
			},
		},
		matrix.Box(
			matrix.HostProps{
				Style: style.Style{
					FlexGrow:       1,
					JustifyContent: style.JustifyCenter,
					AlignItems:     style.AlignCenter,
				},
			},
			ui.Panel(
				ui.PanelProps{
					Title:   "Matrix Counter",
					Focused: true,
					Style: style.Style{
						Width:      style.Cells(46),
						Padding:    style.PadXY(3, 1),
						Gap:        1,
						AlignItems: style.AlignCenter,
					},
				},
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter}},
					matrix.Text(fmt.Sprintf("Count: %d", count), style.Style{
						FG:    th.Accent,
						Attrs: style.AttrBold,
					}),
					ui.Badge(ui.BadgeProps{Label: badgeLabel, Variant: badgeVariant}),
				),
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 1}},
					ui.Button(ui.ButtonProps{Label: "-1", TestID: "dec-btn", Variant: ui.VariantSecondary, OnClick: dec}),
					ui.Button(ui.ButtonProps{Label: "Reset", TestID: "reset-btn", Variant: ui.VariantGhost, OnClick: reset}),
					ui.Button(ui.ButtonProps{Label: "+1", TestID: "inc-btn", Variant: ui.VariantPrimary, OnClick: inc}),
				),
			),
		),
		ui.StatusBar(ui.StatusBarProps{
			Left:  []matrix.Node{ui.Badge(ui.BadgeProps{Label: th.Name, Variant: ui.VariantPrimary})},
			Hints: km.Hints(5),
		}),
	)
}
