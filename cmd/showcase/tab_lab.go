package main

import (
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui"
)

type fiberLabSpringProps struct {
	Target     float64
	SetTarget  func(float64)
	OpenModal  func()
	PushToast  func(string, string, ui.Variant)
	CycleTheme func()
}

func fiberLabSpringComponent(c *matrix.Ctx, p fiberLabSpringProps) matrix.Node {
	autoBounce, setAutoBounce := matrix.UseState(c, true)
	_, setPhase := matrix.UseStateFunc(c, 0)

	// Automatically bounce smoothly back and forth while Auto Bounce is enabled.
	matrix.UseInterval(c, 1400*time.Millisecond, func() {
		if !autoBounce {
			return
		}
		setPhase(func(prev int) int {
			next := prev + 1
			if next%2 == 1 {
				p.SetTarget(0.92)
			} else {
				p.SetTarget(0.18)
			}
			return next
		})
	})

	return ui.Panel(
		ui.PanelProps{Title: "Interactive Controls & Physics Spring", Style: style.Style{Padding: style.PadXY(1, 1), Gap: 1, NoShrink: true}},
		matrix.FC(springGaugeComponent, springGaugeProps{Label: "UseSpring", Target: p.Target}),
		matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1}},
			ui.Toggle(ui.ToggleProps{Label: "Auto Bounce", Value: autoBounce, OnChange: setAutoBounce}),
			ui.Button(ui.ButtonProps{Label: "Spring → 15%", Variant: ui.VariantSecondary, OnClick: func() {
				setAutoBounce(false)
				p.SetTarget(0.15)
			}}),
			ui.Button(ui.ButtonProps{Label: "Spring → 95%", Variant: ui.VariantPrimary, OnClick: func() {
				setAutoBounce(false)
				p.SetTarget(0.95)
			}}),
			ui.Button(ui.ButtonProps{Label: "Open Portal Modal", Variant: ui.VariantInfo, OnClick: p.OpenModal}),
			ui.Button(ui.ButtonProps{Label: "Switch Theme", Variant: ui.VariantSuccess, OnClick: p.CycleTheme}),
			ui.Button(ui.ButtonProps{Label: "Emit Toast", Variant: ui.VariantWarning, OnClick: func() {
				p.PushToast("Matrix Toast", "Rendered in a z=900 Portal with drop shadow!", ui.VariantInfo)
			}}),
		),
	)
}

type panicDemoProps struct {
	boom          bool
	setTriggerBug func(bool)
}

func panicDemoComponent(c *matrix.Ctx, p panicDemoProps) matrix.Node {
	th := matrix.UseTheme(c)
	if p.boom {
		panic("simulated nil-pointer failure inside child component — terminal stays 100% intact!")
	}
	return matrix.Col(
		matrix.HostProps{Style: style.Style{Gap: 1}},
		matrix.Text("This subtree is guarded by an ErrorBoundary. Panics here will NOT crash or corrupt your terminal.", style.Style{
			FG:       th.TextSecondary,
			TextWrap: style.WrapWord,
		}),
		ui.Button(ui.ButtonProps{Label: "Trigger Component Panic", Variant: ui.VariantDanger, OnClick: func() { p.setTriggerBug(true) }}),
	)
}

func suspenseDemoComponent(c *matrix.Ctx, res *matrix.Resource[string]) matrix.Node {
	th := matrix.UseTheme(c)
	msg, err := matrix.UseResource(c, res)
	if err != nil {
		return matrix.Text("Error: "+err.Error(), style.Style{FG: th.Danger})
	}
	return matrix.Col(
		matrix.HostProps{Style: style.Style{Gap: 1}},
		ui.Badge(ui.BadgeProps{Label: "RESOLVED", Variant: ui.VariantSuccess}),
		matrix.Text(msg, style.Style{FG: th.TextPrimary, TextWrap: style.WrapWord}),
	)
}

func renderFiberLabTab(
	th *style.Theme,
	targetVal float64,
	setTarget func(float64),
	triggerBug bool,
	setTriggerBug func(bool),
	suspenseRes *matrix.Resource[string],
	openModal func(),
	pushToast func(string, string, ui.Variant),
	cycleTheme func(),
) matrix.Node {
	return matrix.Col(
		matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 1}},
		matrix.FC(fiberLabSpringComponent, fiberLabSpringProps{
			Target:     targetVal,
			SetTarget:  setTarget,
			OpenModal:  openModal,
			PushToast:  pushToast,
			CycleTheme: cycleTheme,
		}),
		matrix.Row(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Gap: 1}},
			ui.Panel(
				ui.PanelProps{Title: "React ErrorBoundary (Live Panic Recovery)", Style: style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Padding: style.PadXY(1, 1), Gap: 1}},
				matrix.ErrorBoundary(
					matrix.ErrorBoundaryProps{
						Fallback: func(err error, _ string, reset func()) matrix.Node {
							return matrix.Col(
								matrix.HostProps{Style: style.Style{Gap: 1, BG: th.DangerSubtle, Padding: style.PadXY(1, 1)}},
								matrix.Text("✕ Caught Component Panic Safely!", style.Style{FG: th.Danger, Attrs: style.AttrBold}),
								matrix.Text(err.Error(), style.Style{FG: th.TextPrimary, TextWrap: style.WrapWord}),
								ui.Button(ui.ButtonProps{Label: "Recover Subtree", Variant: ui.VariantSuccess, OnClick: func() {
									setTriggerBug(false)
									reset()
								}}),
							)
						},
					},
					matrix.FC(panicDemoComponent, panicDemoProps{boom: triggerBug, setTriggerBug: setTriggerBug}),
				),
			),
			ui.Panel(
				ui.PanelProps{Title: "React Suspense + UseResource", Style: style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Padding: style.PadXY(1, 1), Gap: 1}},
				matrix.Suspense(
					ui.Spinner(ui.SpinnerProps{Label: "Loading cluster consensus via Suspense..."}),
					matrix.FC(suspenseDemoComponent, suspenseRes),
				),
			),
		),
	)
}
