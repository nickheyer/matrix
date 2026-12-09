package neo

import (
	"fmt"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// StepperStep defines one step inside a [Stepper] multi-step workflow.
type StepperStep struct {
	ID           string
	Title        string
	Description  string
	Disabled     bool
	AllowPrev    *bool
	AllowNext    *bool
	AllowCancel  *bool
	OnBeforeStep func(current, next int) bool
	OnStep       func(previous, current int)
	Render       func(StepperContext) matrix.Node
}

// StepperContext exposes navigation state and methods to [StepperStep.Render].
type StepperContext struct {
	Active  int
	Total   int
	Current *StepperStep
	GoTo    func(step int) bool
	GoNext  func() bool
	GoPrev  func() bool
	Cancel  func()
}

// StepperProps configures a multi-step morphonic [Stepper] wizard.
type StepperProps struct {
	Steps         []StepperStep
	Active        *int
	DefaultActive int
	ShowProgress  *bool
	ShowMarks     *bool
	ShowControls  *bool
	ShowCancel    bool
	Loop          bool
	Disabled      bool

	// Elevation of the stepper controls (default +2, the reference shallow default);
	// their pressed elevation is -(Elevation-1). Flat gives flat controls.
	Elevation     int
	Flat          bool
	Glass         bool
	Color         ColorRole
	Rounded       Radius
	PreviousLabel string
	NextLabel     string
	CancelLabel   string
	Width         style.Dimension
	TestID        string

	OnChange     func(previous, next int)
	OnBeforeStep func(current, next int) bool
	OnCancel     func(active int)
}

// Stepper renders a multi-step wizard with a morphonic progress bar, clickable step
// marks, the active step's content, navigation guards (OnBeforeStep), and the reference
// control row: Cancel (returns to the first step) on the left, Previous / Next on the right.
func Stepper(props StepperProps) matrix.Node {
	return matrix.FC(stepperComponent, props)
}

func stepperComponent(c *matrix.Ctx, p StepperProps) matrix.Node {
	th := UseTheme(c)
	// Stable focus IDs: Previous is only mounted after the first step, so positional
	// auto IDs would hand Next's focus to Previous when it appears.
	focusBase := "neo-stepper-" + matrix.UseId(c)
	nSteps := len(p.Steps)
	initIdx := max(0, min(max(0, nSteps-1), p.DefaultActive))
	activeState, setActiveState := matrix.UseState(c, initIdx)
	curIdx := activeState
	if p.Active != nil {
		curIdx = *p.Active
	}
	if nSteps > 0 {
		curIdx = max(0, min(nSteps-1, curIdx))
	} else {
		curIdx = 0
	}

	var curStep *StepperStep
	if nSteps > 0 {
		curStep = &p.Steps[curIdx]
	}

	canGoTo := func(target int) bool {
		if p.Disabled || target < 0 || target >= nSteps || target == curIdx {
			return false
		}
		if p.Steps[target].Disabled {
			return false
		}
		if p.OnBeforeStep != nil && !p.OnBeforeStep(curIdx, target) {
			return false
		}
		if curStep != nil && curStep.OnBeforeStep != nil && !curStep.OnBeforeStep(curIdx, target) {
			return false
		}
		return true
	}

	goTo := func(target int) bool {
		if !canGoTo(target) {
			return false
		}
		prev := curIdx
		if p.Active == nil {
			setActiveState(target)
		}
		if p.Steps[target].OnStep != nil {
			p.Steps[target].OnStep(prev, target)
		}
		if p.OnChange != nil {
			p.OnChange(prev, target)
		}
		return true
	}

	canPrev := curIdx > 0 || (p.Loop && nSteps > 1)
	if curStep != nil && curStep.AllowPrev != nil {
		canPrev = *curStep.AllowPrev
	}
	canNext := curIdx < nSteps-1 || (p.Loop && nSteps > 1)
	if curStep != nil && curStep.AllowNext != nil {
		canNext = *curStep.AllowNext
	}
	canCancel := p.ShowCancel
	if curStep != nil && curStep.AllowCancel != nil {
		canCancel = *curStep.AllowCancel
	}

	goPrev := func() bool {
		if !canPrev || nSteps == 0 {
			return false
		}
		target := curIdx - 1
		if target < 0 {
			target = nSteps - 1
		}
		return goTo(target)
	}
	goNext := func() bool {
		if !canNext || nSteps == 0 {
			return false
		}
		target := curIdx + 1
		if target >= nSteps {
			target = 0
		}
		return goTo(target)
	}
	cancel := func() {
		if p.Disabled {
			return
		}
		cur := curIdx
		// Reference NeoStepper cancel: navigate back to the first step.
		if cur != 0 && nSteps > 0 && !p.Steps[0].Disabled {
			if p.Active == nil {
				setActiveState(0)
			}
			if p.Steps[0].OnStep != nil {
				p.Steps[0].OnStep(cur, 0)
			}
			if p.OnChange != nil {
				p.OnChange(cur, 0)
			}
		}
		if p.OnCancel != nil {
			p.OnCancel(cur)
		}
	}

	ctx := StepperContext{
		Active:  curIdx,
		Total:   nSteps,
		Current: curStep,
		GoTo:    goTo,
		GoNext:  goNext,
		GoPrev:  goPrev,
		Cancel:  cancel,
	}

	showProgress := p.ShowProgress == nil || *p.ShowProgress
	showMarks := p.ShowMarks == nil || *p.ShowMarks
	showControls := p.ShowControls == nil || *p.ShowControls

	var nodes []matrix.Node
	if showProgress && nSteps > 0 {
		pct := 0.0
		if nSteps > 1 {
			pct = float64(curIdx) / float64(nSteps-1) * 100.0
		} else {
			pct = 100.0
		}
		var marks []ProgressMark
		if showMarks {
			for i, s := range p.Steps {
				val := 0.0
				if nSteps > 1 {
					val = float64(i) / float64(nSteps-1) * 100.0
				}
				lbl := s.Title
				if lbl == "" {
					lbl = fmt.Sprintf("Step %d", i+1)
				}
				col := ColorDefault
				if i < curIdx {
					col = ColorSuccess
				} else if i == curIdx {
					col = ColorPrimary
				}
				marks = append(marks, ProgressMark{Value: val, Label: lbl, Color: col})
			}
		}
		nodes = append(nodes, ProgressBar(ProgressBarProps{
			Value:  pct,
			Min:    0,
			Max:    100,
			Color:  p.Color,
			Marks:  marks,
			TestID: testIDWithSuffix(p.TestID, "progress"),
			OnMarkClick: func(idx int, _ ProgressMark) {
				goTo(idx)
			},
		}))
	}

	if curStep != nil {
		var body []matrix.Node
		if curStep.Title != "" {
			var desc matrix.Node
			if curStep.Description != "" {
				desc = matrix.Text(curStep.Description, style.Style{FG: th.Palette.FGSecondary.ToStyleColor(), TextWrap: style.WrapWord})
			}
			body = append(body, matrix.Col(
				matrix.HostProps{Style: style.Style{NoShrink: true}},
				matrix.Text(fmt.Sprintf("%d/%d • %s", curIdx+1, nSteps, curStep.Title), style.Style{
					FG:       th.Palette.FGHighlight.ToStyleColor(),
					Attrs:    style.AttrBold,
					TextWrap: style.WrapTruncate,
				}),
				desc,
			))
		}
		if curStep.Render != nil {
			if n := curStep.Render(ctx); n != nil {
				body = append(body, n)
			}
		}
		// Reference .neo-stepper-content-step: unframed, padded by --neo-shadow-margin.
		nodes = append(nodes, matrix.Col(
			matrix.HostProps{
				TestID: testIDWithSuffix(p.TestID, "content"),
				Style:  style.Style{Padding: style.PadXY(1, 0), Gap: 1, Width: style.Pct(100), NoShrink: true},
			},
			body...,
		))
	}

	if showControls {
		prevLabel := p.PreviousLabel
		if prevLabel == "" {
			prevLabel = "Previous"
		}
		nextLabel := p.NextLabel
		if nextLabel == "" {
			nextLabel = "Next"
		}
		cancelLabel := p.CancelLabel
		if cancelLabel == "" {
			cancelLabel = "Cancel"
		}
		// Reference: controls use the stepper elevation (+2 default, flat when <= 0)
		// and press to -(elevation-1).
		ctrlElev := p.Elevation
		if ctrlElev == 0 && !p.Flat {
			ctrlElev = 2
		}
		ctrlElev = CoerceElevation(ctrlElev, MinShallowElevation, MaxShallowElevation)
		ctrlActive := -2
		if ctrlElev > 1 {
			ctrlActive = -(ctrlElev - 1)
		}
		if ctrlElev < 0 {
			ctrlElev = 0
		}
		var cancelBtn matrix.Node
		if canCancel {
			cancelBtn = Button(ButtonProps{
				Label:     cancelLabel,
				Icon:      IconGlyph(IconCancel),
				Elevation: ctrlElev,
				Flat:      ctrlElev == 0,
				Active:    ctrlActive,
				Glass:     p.Glass,
				Rounded:   p.Rounded,
				Disabled:  p.Disabled,
				FocusID:   focusBase + "-cancel",
				TestID:    testIDWithSuffix(p.TestID, "cancel"),
				OnClick:   cancel,
			})
		}
		var prevBtn matrix.Node
		if curIdx > 0 || (p.Loop && nSteps > 1) {
			prevBtn = ArrowButton(ArrowButtonProps{
				Direction: DirectionLeft,
				Label:     prevLabel,
				Elevation: ctrlElev,
				Flat:      ctrlElev == 0,
				Active:    ctrlActive,
				Glass:     p.Glass,
				Disabled:  p.Disabled || !canPrev,
				Rounded:   p.Rounded,
				FocusID:   focusBase + "-prev",
				TestID:    testIDWithSuffix(p.TestID, "prev"),
				OnClick:   func() { goPrev() },
			})
		}
		nodes = append(nodes, matrix.Row(
			matrix.HostProps{
				Style: style.Style{
					Width:          style.Pct(100),
					JustifyContent: style.JustifySpaceBetween,
					AlignItems:     style.AlignCenter,
					NoShrink:       true,
				},
			},
			cancelBtn,
			matrix.Spacer(),
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 1, AlignItems: style.AlignCenter, NoShrink: true}},
				prevBtn,
				ArrowButton(ArrowButtonProps{
					Direction: DirectionRight,
					Label:     nextLabel,
					Elevation: ctrlElev,
					Flat:      ctrlElev == 0,
					Active:    ctrlActive,
					Glass:     p.Glass,
					Color:     p.Color,
					Disabled:  p.Disabled || !canNext,
					Rounded:   p.Rounded,
					FocusID:   focusBase + "-next",
					TestID:    testIDWithSuffix(p.TestID, "next"),
					OnClick:   func() { goNext() },
				}),
			),
		))
	}

	wDim := p.Width
	if wDim.IsAuto() {
		wDim = style.Pct(100)
	}
	return matrix.Col(
		matrix.HostProps{
			TestID: p.TestID,
			Style:  style.Style{Gap: 1, Width: wDim, NoShrink: true},
		},
		nodes...,
	)
}
