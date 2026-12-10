package ui

import (
	"fmt"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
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

// StepperContext exposes navigation state and helpers to [StepperStep.Render].
type StepperContext struct {
	Active  int
	Total   int
	Current *StepperStep
	GoTo    func(step int) bool
	GoNext  func() bool
	GoPrev  func() bool
	Cancel  func()
}

// StepperProps configures a multi-step [Stepper] wizard.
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
	Variant       Variant
	PreviousLabel string
	NextLabel     string
	CancelLabel   string
	Width         style.Dimension
	TestID        string
	Style         style.Style

	OnChange     func(previous, next int)
	OnBeforeStep func(current, next int) bool
	OnCancel     func(active int)
}

// Stepper renders a multi-step workflow wizard with progress indicator, clickable
// step tabs, active step content, navigation guards, and prev/next/cancel controls.
func Stepper(props StepperProps) matrix.Node {
	return matrix.FC(stepperComponent, props)
}

func stepperComponent(c *matrix.Ctx, p StepperProps) matrix.Node {
	th := matrix.UseTheme(c)
	focusBase := "stepper-" + matrix.UseID(c)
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

	nextTarget := func(dir int) int {
		if nSteps == 0 {
			return -1
		}
		for step := 1; step <= nSteps; step++ {
			cand := curIdx + dir*step
			if p.Loop {
				cand = ((cand % nSteps) + nSteps) % nSteps
			} else if cand < 0 || cand >= nSteps {
				return -1
			}
			if !p.Steps[cand].Disabled && cand != curIdx {
				return cand
			}
		}
		return -1
	}

	allowPrev := !p.Disabled && curStep != nil && (curStep.AllowPrev == nil || *curStep.AllowPrev) && nextTarget(-1) >= 0
	allowNext := !p.Disabled && curStep != nil && (curStep.AllowNext == nil || *curStep.AllowNext) && nextTarget(1) >= 0
	allowCancel := !p.Disabled && curStep != nil && (curStep.AllowCancel == nil || *curStep.AllowCancel)

	goNext := func() bool {
		if !allowNext {
			return false
		}
		return goTo(nextTarget(1))
	}
	goPrev := func() bool {
		if !allowPrev {
			return false
		}
		return goTo(nextTarget(-1))
	}
	cancel := func() {
		if !allowCancel {
			return
		}
		if p.Active == nil && initIdx != curIdx {
			setActiveState(initIdx)
		}
		if p.OnCancel != nil {
			p.OnCancel(curIdx)
		}
	}

	showProgress := p.ShowProgress == nil || *p.ShowProgress
	showMarks := p.ShowMarks == nil || *p.ShowMarks
	showControls := p.ShowControls == nil || *p.ShowControls

	var rows []matrix.Node
	if showMarks && nSteps > 0 {
		markNodes := make([]matrix.Node, 0, nSteps)
		for i, s := range p.Steps {
			idx := i
			st := s
			active := idx == curIdx
			done := idx < curIdx
			fg := th.TextMuted
			prefix := fmt.Sprintf("%d.", idx+1)
			if done {
				fg = th.Success
				prefix = "✓"
			}
			if active {
				fg = th.Accent
				if p.Variant != VariantDefault {
					fg = th.VariantColor(p.Variant)
				}
			}
			label := st.Title
			if label == "" {
				label = fmt.Sprintf("Step %d", idx+1)
			}
			markNodes = append(markNodes, matrix.Row(
				matrix.HostProps{
					FocusID:   fmt.Sprintf("%s-mark-%d", focusBase, idx),
					Focusable: !p.Disabled && !st.Disabled,
					TestID:    subTestID(p.TestID, fmt.Sprintf("mark-%d", idx)),
					Style: style.Style{
						Height:  style.Cells(1),
						Padding: style.PadXY(1, 0),
						BG: func() style.Color {
							if active {
								return th.SurfaceElevated
							}
							return style.NoColor
						}(),
						Gap:      1,
						NoShrink: true,
					},
					Handlers: matrix.EventHandlers{
						OnClick: func(ev *matrix.SyntheticMouseEvent) {
							ev.StopPropagation()
							goTo(idx)
						},
						OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
							if ev.Key == term.KeyEnter || ev.Key == term.KeySpace {
								ev.StopPropagation()
								goTo(idx)
							}
						},
					},
				},
				matrix.Text(prefix, style.Style{FG: fg, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
				matrix.Text(label, style.Style{FG: fg, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
			).WithKey(fmt.Sprintf("step-mark-%d", idx)))
		}
		rows = append(rows, matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}},
			markNodes...,
		))
	}

	if showProgress && nSteps > 0 {
		frac := float64(curIdx+1) / float64(nSteps)
		var barCol style.Color
		if p.Variant != VariantDefault {
			barCol = th.VariantColor(p.Variant)
		}
		rows = append(rows, ProgressBar(ProgressBarProps{
			Value: frac,
			Color: barCol,
		}))
	}

	if curStep != nil {
		if curStep.Description != "" {
			rows = append(rows, matrix.Text(curStep.Description, style.Style{FG: th.TextSecondary, NoShrink: true}))
		}
		if curStep.Render != nil {
			body := curStep.Render(StepperContext{
				Active:  curIdx,
				Total:   nSteps,
				Current: curStep,
				GoTo:    goTo,
				GoNext:  goNext,
				GoPrev:  goPrev,
				Cancel:  cancel,
			})
			if body != nil {
				rows = append(rows, matrix.Box(
					matrix.HostProps{
						TestID: subTestID(p.TestID, "body"),
						Style:  style.Style{FlexGrow: 1, NoShrink: false},
					},
					body,
				))
			}
		}
	}

	if showControls {
		prevLbl := p.PreviousLabel
		if prevLbl == "" {
			prevLbl = "Previous"
		}
		nextLbl := p.NextLabel
		if nextLbl == "" {
			nextLbl = "Next"
		}
		cancelLbl := p.CancelLabel
		if cancelLbl == "" {
			cancelLbl = "Cancel"
		}
		nextVariant := VariantPrimary
		if p.Variant != VariantDefault {
			nextVariant = p.Variant
		}

		var leftNode matrix.Node
		if p.ShowCancel {
			leftNode = Button(ButtonProps{
				Label:    cancelLbl,
				Variant:  VariantGhost,
				Disabled: !allowCancel,
				FocusID:  focusBase + "-cancel",
				TestID:   subTestID(p.TestID, "cancel"),
				OnClick:  cancel,
			})
		} else {
			leftNode = matrix.Spacer()
		}

		rightControls := []matrix.Node{
			Button(ButtonProps{
				Label:    prevLbl,
				Variant:  VariantSecondary,
				Disabled: !allowPrev,
				FocusID:  focusBase + "-prev",
				TestID:   subTestID(p.TestID, "prev"),
				OnClick:  func() { _ = goPrev() },
			}),
			Button(ButtonProps{
				Label:    nextLbl,
				Variant:  nextVariant,
				Disabled: !allowNext,
				FocusID:  focusBase + "-next",
				TestID:   subTestID(p.TestID, "next"),
				OnClick:  func() { _ = goNext() },
			}),
		}

		rows = append(rows, matrix.Row(
			matrix.HostProps{Style: style.Style{JustifyContent: style.JustifySpaceBetween, NoShrink: true}},
			leftNode,
			matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}}, rightControls...),
		))
	}

	w := p.Width
	if w.IsAuto() {
		w = style.Pct(100)
	}
	return matrix.Col(
		matrix.HostProps{
			TestID: p.TestID,
			Style: style.Style{
				Width:   w,
				BG:      th.Surface,
				Border:  th.BorderPreset,
				Padding: style.PadXY(1, 1),
				Gap:     1,
			}.Merge(p.Style),
		},
		rows...,
	)
}
