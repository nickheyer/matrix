package ui

import (
	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
)

// ValidationState communicates input validation feedback.
type ValidationState uint8

// ValidationState constants identify neutral, valid, invalid, and warning input states.
const (
	ValidationNone ValidationState = iota
	ValidationValid
	ValidationInvalid
	ValidationWarning
)

// FieldProps configures a labeled form [Field] wrapper with validation state
// and helper or error message text.
type FieldProps struct {
	Label      string
	Required   bool
	Helper     string
	Error      string
	Validation ValidationState
	Disabled   bool
	TestID     string
	Style      style.Style
}

type fieldComponentProps struct {
	props    FieldProps
	children []matrix.Node
}

// Field wraps one or more form controls with a consistent label, optional required
// marker, and validation helper/error caption.
func Field(props FieldProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(fieldComponent, fieldComponentProps{props: props, children: children})
}

func fieldComponent(c *matrix.Ctx, fp fieldComponentProps) matrix.Node {
	th := matrix.UseTheme(c)
	p := fp.props

	val := p.Validation
	if p.Error != "" {
		val = ValidationInvalid
	}

	var rows []matrix.Node
	if p.Label != "" {
		rows = append(rows, renderFieldLabel(th, p.Label, p.Required, p.Disabled, val))
	}
	rows = append(rows, fp.children...)

	msg := p.Error
	msgColor := th.Danger
	if msg == "" && p.Helper != "" {
		msg = p.Helper
		msgColor = th.TextMuted
		switch val {
		case ValidationValid:
			msgColor = th.Success
		case ValidationWarning:
			msgColor = th.Warning
		case ValidationInvalid:
			msgColor = th.Danger
		}
	}
	if msg != "" {
		rows = append(rows, matrix.Text(msg, style.Style{
			FG:       msgColor,
			TextWrap: style.WrapWord,
			NoShrink: true,
		}))
	}

	return matrix.Col(
		matrix.HostProps{
			TestID: p.TestID,
			Style:  style.Style{Gap: 0, NoShrink: true}.Merge(p.Style),
		},
		rows...,
	)
}

func renderFieldLabel(th *style.Theme, label string, required, disabled bool, val ValidationState) matrix.Node {
	fg := th.TextPrimary
	switch val {
	case ValidationInvalid:
		fg = th.Danger
	case ValidationValid:
		fg = th.Success
	case ValidationWarning:
		fg = th.Warning
	}
	if disabled {
		fg = th.TextMuted
	}
	lblNode := matrix.Text(label, style.Style{FG: fg, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true})
	if !required {
		return lblNode
	}
	return matrix.Row(
		matrix.HostProps{Style: style.Style{Gap: 0, NoShrink: true}},
		lblNode,
		matrix.Text(" *", style.Style{FG: th.Danger, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
	)
}
