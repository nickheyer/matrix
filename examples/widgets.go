package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

func widgetsView(c *matrix.Ctx, addToast func(string, string, ui.Variant)) matrix.Node {
	th := matrix.UseTheme(c)
	loading, setLoading := matrix.UseState(c, false)
	drawerOpen, setDrawerOpen := matrix.UseState(c, false)
	modalOpen, setModalOpen := matrix.UseState(c, false)
	radioVal, setRadioVal := matrix.UseState(c, "turbo")
	pinVal, setPinVal := matrix.UseState(c, "42")
	zoom, setZoom := matrix.UseState(c, 1.0)
	checked, setChecked := matrix.UseState(c, true)
	toggled, setToggled := matrix.UseState(c, true)
	slider, setSlider := matrix.UseState(c, 0.65)
	combo, setCombo := matrix.UseState(c, "tokyo-night")
	name, setName := matrix.UseState(c, "Matrix v1")

	minZoom, maxZoom := 0.5, 4.0

	leftCol := matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Gap: 1}},
		ui.Panel(
			ui.PanelProps{Title: "Controls & Forms", Style: style.Style{Gap: 1}},
			ui.Field(ui.FieldProps{
				Label:    "Workspace Name",
				Required: true,
				Helper:   "Live state synchronized across components",
			}, ui.TextInput(ui.TextInputProps{
				Value:    name,
				OnChange: setName,
				TestID:   "demo-name-input",
			})),
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter}},
				ui.Checkbox(ui.CheckboxProps{Label: "Concurrent", Checked: checked, OnChange: setChecked}),
				ui.Toggle(ui.ToggleProps{Label: "VSync", Value: toggled, OnChange: setToggled}),
				ui.Badge(ui.BadgeProps{Label: strings.ToUpper(radioVal), Variant: ui.VariantInfo}),
			),
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 2}},
				ui.RadioGroup(ui.RadioGroupProps{
					Label:      "Scheduler",
					Value:      radioVal,
					Horizontal: true,
					Options: []ui.RadioOption{
						{Value: "turbo", Label: "Turbo"},
						{Value: "balanced", Label: "Balanced"},
						{Value: "eco", Label: "Eco"},
					},
					OnChange: setRadioVal,
				}),
				ui.NumberStep(ui.NumberStepProps{
					Label:     "Scale",
					Value:     zoom,
					Min:       &minZoom,
					Max:       &maxZoom,
					Step:      0.5,
					Precision: 1,
					OnChange:  setZoom,
				}),
			),
			ui.Slider(ui.SliderProps{
				Label:    fmt.Sprintf("Render Budget (%.0f%%)", slider*100),
				Value:    slider,
				OnChange: setSlider,
			}),
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignEnd}},
				ui.PinInput(ui.PinInputProps{
					Label:      "Access PIN",
					Value:      pinVal,
					Count:      4,
					OnChange:   setPinVal,
					OnComplete: func(code string) { addToast("PIN Complete", "Entered code "+code, ui.VariantSuccess) },
				}),
				ui.Combobox(ui.ComboboxProps{
					Value: combo,
					Options: []ui.ComboboxOption{
						{Value: "tokyo-night", Label: "Tokyo Night"},
						{Value: "catppuccin", Label: "Catppuccin Mocha"},
						{Value: "rose-pine", Label: "Rose Pine"},
						{Value: "nord", Label: "Nord"},
						{Value: "matrix-neon", Label: "Matrix Neon"},
					},
					OnChange: setCombo,
				}),
			),
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 1}},
				ui.Button(ui.ButtonProps{
					Label:   "Open Drawer",
					Variant: ui.VariantPrimary,
					TestID:  "demo-open-drawer",
					OnClick: func() { setDrawerOpen(true) },
				}),
				ui.Button(ui.ButtonProps{
					Label:   "Open Modal",
					Variant: ui.VariantSecondary,
					TestID:  "demo-open-modal",
					OnClick: func() { setModalOpen(true) },
				}),
				ui.Button(ui.ButtonProps{
					Label:   "Toast!",
					Variant: ui.VariantSuccess,
					OnClick: func() { addToast("Action Dispatched", "Toast emitted from Showcase", ui.VariantInfo) },
				}),
				ui.Button(ui.ButtonProps{
					Label: func() string {
						if loading {
							return "Reveal"
						}
						return "Skeleton"
					}(),
					Variant: ui.VariantGhost,
					OnClick: func() { setLoading(!loading) },
				}),
			),
		),
	)

	rightCol := matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Gap: 1}},
		ui.Panel(
			ui.PanelProps{Title: "Workflow, Accordion & Effects", Style: style.Style{Gap: 1}},
			ui.Typewriter(ui.TypewriterProps{
				Lines: []string{
					"Zero-alloc ANSI cell diffing at 60 FPS.",
					"Unified Matrix v1 single Go module.",
					"Built-in DevTools via -tags devtools.",
				},
				Mode:          ui.TypewriterLoop,
				Speed:         45 * time.Millisecond,
				PauseDuration: 1200 * time.Millisecond,
				Infinite:      true,
				Variant:       ui.VariantPrimary,
			}),
			ui.Skeleton(ui.SkeletonProps{
				Loading: &loading,
				Title:   true,
				Lines:   2,
				Width:   40,
			}, matrix.Text("Sub-millisecond diff ready · Press t to cycle themes.", style.Style{FG: th.TextSecondary})),
			ui.Stepper(ui.StepperProps{
				ShowCancel: true,
				Steps: []ui.StepperStep{
					{ID: "init", Title: "Configure", Render: func(sc ui.StepperContext) matrix.Node {
						return matrix.Text(fmt.Sprintf("Step %d/%d — Name: %s (Zoom %.1fx)", sc.Active+1, sc.Total, name, zoom))
					}},
					{ID: "verify", Title: "Verify", Render: func(sc ui.StepperContext) matrix.Node {
						return matrix.Text("Race detector, vet, and golangci-lint green.")
					}},
					{ID: "deploy", Title: "Serve", Render: func(sc ui.StepperContext) matrix.Node {
						return matrix.Text("Run the exact same app over --ssh or --web.")
					}},
				},
			}),
			ui.Accordion(ui.AccordionProps{
				OpenID:  "arch",
				Divider: true,
				Items: []ui.AccordionItem{
					{
						ID:          "arch",
						Label:       "Architecture",
						Description: "1 module, 4 deps",
						Content:     matrix.Text("matrix -> style, term, layout, input, interact, graphics, editor, dock, router, serve, ui."),
					},
					{
						ID:          "devtools",
						Label:       "DevTools",
						Description: "-tags devtools",
						Content:     matrix.Text("Zero overhead in normal builds; press F12 or run make dev to inspect Fibers."),
					},
				},
			}),
		),
	)

	return matrix.Box(
		matrix.HostProps{Style: style.Style{FlexGrow: 1}},
		matrix.Row(matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 1, Padding: style.Pad(1)}}, leftCol, rightCol),
		ui.Drawer(ui.DrawerProps{
			Open:    drawerOpen,
			Title:   "Live Context Drawer",
			Side:    ui.DrawerRight,
			OnClose: func() { setDrawerOpen(false) },
			Footer: ui.Button(ui.ButtonProps{
				Label:   "Done",
				Variant: ui.VariantPrimary,
				OnClick: func() { setDrawerOpen(false) },
			}),
		}, matrix.Text(fmt.Sprintf("Theme: %s\nPIN: %s\nScheduler: %s", th.Name, pinVal, radioVal))),
		ui.Modal(ui.ModalProps{
			Open:    modalOpen,
			Title:   "Confirm Action",
			Width:   style.Cells(46),
			OnClose: func() { setModalOpen(false) },
		}, matrix.Col(
			matrix.HostProps{Style: style.Style{Gap: 1}},
			matrix.Text("Same component renders identically over TTY, SSH, and WebSocket."),
			matrix.Row(
				matrix.HostProps{Style: style.Style{JustifyContent: style.JustifyEnd, Gap: 1}},
				ui.Button(ui.ButtonProps{Label: "Close", Variant: ui.VariantGhost, OnClick: func() { setModalOpen(false) }}),
				ui.Button(ui.ButtonProps{Label: "Confirm", Variant: ui.VariantPrimary, OnClick: func() {
					setModalOpen(false)
					addToast("Confirmed", "Modal action completed", ui.VariantSuccess)
				}}),
			),
		)),
	)
}
