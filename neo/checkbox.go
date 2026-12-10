package neo

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// CheckboxProps configures a morphonic [Checkbox] supporting checked and indeterminate states.
type CheckboxProps struct {
	Checked       bool
	Indeterminate bool
	Label         string
	Disabled      bool
	ReadOnly      bool
	Color         ColorRole
	Error         string
	Message       string
	Name          string
	FocusID       string
	TestID        string
	OnChange      func(bool)
}

// Checkbox renders a focusable morphonic checkbox with indeterminate support and validation messages.
func Checkbox(props CheckboxProps) matrix.Node {
	return matrix.FC(checkboxComponent, props)
}

func checkboxComponent(c *matrix.Ctx, p CheckboxProps) matrix.Node {
	th := UseTheme(c)
	form := UseForm(c)
	autoID := matrix.UseId(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	checkedState, setCheckedState := matrix.UseState(c, p.Checked)
	initialCheckedRef := matrix.UseRef(c, p.Checked)
	prevProp := matrix.UseRef(c, p.Checked)
	if p.Checked != prevProp.Current {
		prevProp.Current = p.Checked
		checkedState = p.Checked
		setCheckedState(p.Checked)
	}
	checkedRef := matrix.UseRef(c, checkedState)
	checkedRef.Current = checkedState
	onChangeRef := matrix.UseRef(c, p.OnChange)
	onChangeRef.Current = p.OnChange

	fieldID := p.FocusID
	if fieldID == "" {
		fieldID = autoID
	}
	shouldRegister := form != nil && p.Name != ""
	matrix.UseEffect(c, func() matrix.Cleanup {
		if !shouldRegister {
			return nil
		}
		return func() {
			form.Unregister(fieldID)
		}
	}, form, shouldRegister, fieldID)

	if shouldRegister {
		form.Register(FieldState{
			ID:      fieldID,
			Name:    p.Name,
			Value:   checkedState,
			Initial: initialCheckedRef.Current,
			Dirty:   checkedState != initialCheckedRef.Current,
			Valid:   p.Error == "",
			Error:   p.Error,
			Message: p.Message,
			Reset: func() {
				initChecked := initialCheckedRef.Current
				checkedRef.Current = initChecked
				setCheckedState(initChecked)
				if onChangeRef.Current != nil {
					onChangeRef.Current(initChecked)
				}
			},
		})
	}

	toggle := func() {
		if p.Disabled || p.ReadOnly {
			return
		}
		next := !checkedRef.Current
		checkedRef.Current = next
		setCheckedState(next)
		if onChangeRef.Current != nil {
			onChangeRef.Current(next)
		}
	}

	// Reference NeoCheckboxButton draws the tick in currentcolor: the role colour when set,
	// otherwise the text colour.
	col := p.Color
	if p.Error != "" {
		col = ColorError
	}

	boxNode := matrix.Canvas(
		func(buf *term.Buffer, rect term.Rect) {
			paintMorphCheckbox(buf, rect, checkedState, p.Indeterminate, focus.Focused, p.Disabled, col, &th.Palette, th.Source, th.RenderMode)
		},
		matrix.HostProps{
			Style: style.Style{Width: style.Cells(3), Height: style.Cells(1), NoShrink: true},
		},
	)

	lfg := th.Palette.FG.ToStyleColor()
	if focus.Focused {
		lfg = th.Palette.Primary.ToStyleColor()
	}
	if p.Disabled {
		lfg = th.Palette.FGDisabled.BlendOver(th.Palette.BG).ToStyleColor()
	}

	row := matrix.Row(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: !p.Disabled,
			TestID:    p.TestID,
			Style:     style.Style{Gap: 1, Height: style.Cells(1), AlignItems: style.AlignCenter, NoShrink: true},
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					toggle()
				},
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					if ev.Key == term.KeySpace || ev.Key == term.KeyEnter {
						ev.StopPropagation()
						toggle()
					}
				},
			},
		},
		boxNode,
		matrix.Text(p.Label, style.Style{FG: lfg, TextWrap: style.WrapNone, NoShrink: true}),
	)

	if p.Error == "" && p.Message == "" {
		return row
	}
	var msgNode matrix.Node
	if p.Error != "" {
		msgNode = matrix.Text(p.Error, style.Style{FG: th.Palette.Error.ToStyleColor(), NoShrink: true})
	} else {
		msgNode = matrix.Text(p.Message, style.Style{FG: th.Palette.FG.ToStyleColor(), NoShrink: true})
	}
	return matrix.Col(matrix.HostProps{Style: style.Style{NoShrink: true}}, row, msgNode)
}
