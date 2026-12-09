package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Variant selects semantic visual styling for buttons, badges, and alerts.
type Variant uint8

// Variant constants select semantic visual emphasis for buttons and badges.
const (
	VariantDefault Variant = iota
	VariantPrimary
	VariantSecondary
	VariantGhost
	VariantSuccess
	VariantWarning
	VariantDanger
	VariantInfo
)

// ButtonProps configures an interactive Button widget.
type ButtonProps struct {
	Label    string
	Icon     string
	Variant  Variant
	Disabled bool
	FocusID  string
	TestID   string
	OnClick  func()
}

// Button renders a modern focusable/clickable button with hover and active states.
func Button(props ButtonProps) matrix.Node {
	return matrix.FC(buttonComponent, props)
}

func buttonComponent(c *matrix.Ctx, props ButtonProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: props.FocusID})
	hovered, setHovered := matrix.UseState(c, false)

	bg := th.SurfaceElevated
	fg := th.TextPrimary
	borderColor := th.Border

	switch props.Variant {
	case VariantPrimary:
		bg = th.Accent
		fg = th.TextInverse
		borderColor = th.Accent
		if hovered {
			bg = th.AccentHover
		}
	case VariantSecondary:
		bg = th.AccentSubtle
		fg = th.Accent
		borderColor = th.Accent
	case VariantGhost:
		bg = style.NoColor
		fg = th.TextSecondary
		borderColor = style.NoColor
		if hovered {
			bg = th.SurfaceHover
			fg = th.TextPrimary
		}
	case VariantSuccess:
		bg = th.SuccessSubtle
		fg = th.Success
		borderColor = th.Success
	case VariantWarning:
		bg = th.WarningSubtle
		fg = th.Warning
		borderColor = th.Warning
	case VariantDanger:
		bg = th.DangerSubtle
		fg = th.Danger
		borderColor = th.Danger
	default:
		if hovered {
			bg = th.SurfaceHover
		}
	}

	if focus.Focused {
		borderColor = th.BorderFocused
	}
	if props.Disabled {
		fg = th.TextMuted
		bg = th.Surface
		borderColor = th.BorderSubtle
	}

	label := props.Label
	if props.Icon != "" {
		label = props.Icon + " " + label
	}

	attrs := style.AttrBold
	if props.Disabled {
		attrs = style.AttrDim
	}

	trigger := func() {
		if !props.Disabled && props.OnClick != nil {
			props.OnClick()
		}
	}

	return matrix.Box(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: !props.Disabled,
			TestID:    props.TestID,
			Style: style.Style{
				BG:           bg,
				FG:           fg,
				Padding:      style.PadXY(2, 0),
				Height:       style.Cells(1),
				BorderColor:  borderColor,
				NoShrink:     true,
				AlignItems:   style.AlignCenter,
				AlignSelf:    style.AlignStart,
				HasAlignSelf: true,
				MouseShape:   buttonMouseShape(props.Disabled),
			},
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					trigger()
				},
				OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) { setHovered(true) },
				OnMouseLeave: func(_ *matrix.SyntheticMouseEvent) { setHovered(false) },
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					if ev.Key == term.KeyEnter || ev.Key == term.KeySpace {
						ev.StopPropagation()
						trigger()
					}
				},
			},
		},
		matrix.Text(label, style.Style{
			FG:       fg,
			Attrs:    attrs,
			TextWrap: style.WrapNone,
			NoShrink: true,
		}),
	)
}

// BadgeProps configures a compact semantic pill badge.
type BadgeProps struct {
	Label   string
	Variant Variant
}

// Badge renders a crisp semantic status pill.
func Badge(props BadgeProps) matrix.Node {
	return matrix.FC(badgeComponent, props)
}

func badgeComponent(c *matrix.Ctx, p BadgeProps) matrix.Node {
	th := matrix.UseTheme(c)
	bg := th.SurfaceElevated
	fg := th.TextSecondary
	switch p.Variant {
	case VariantPrimary:
		bg, fg = th.AccentSubtle, th.Accent
	case VariantSuccess:
		bg, fg = th.SuccessSubtle, th.Success
	case VariantWarning:
		bg, fg = th.WarningSubtle, th.Warning
	case VariantDanger:
		bg, fg = th.DangerSubtle, th.Danger
	case VariantInfo:
		bg, fg = th.InfoSubtle, th.Info
	}
	return matrix.Box(
		matrix.HostProps{
			Style: style.Style{
				BG:           bg,
				Padding:      style.PadXY(1, 0),
				Height:       style.Cells(1),
				NoShrink:     true,
				AlignSelf:    style.AlignStart,
				HasAlignSelf: true,
			},
		},
		matrix.Text(p.Label, style.Style{FG: fg, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
	)
}

// buttonMouseShape is the pointer over a button: a hand, or "not allowed" while it is disabled.
func buttonMouseShape(disabled bool) style.MouseShape {
	if disabled {
		return style.MouseShapeNotAllowed
	}
	return style.MouseShapePointer
}

// CheckboxProps configures an interactive checkbox.
type CheckboxProps struct {
	Label    string
	Checked  bool
	OnChange func(bool)
	FocusID  string
	TestID   string
}

// Checkbox renders a focusable, clickable checkbox control whose hit target hugs the
// indicator and label (DOM inline-flex behavior rather than stretching across empty row space).
func Checkbox(props CheckboxProps) matrix.Node {
	return matrix.FC(checkboxComponent, props)
}

func checkboxComponent(c *matrix.Ctx, p CheckboxProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	toggle := func() {
		if p.OnChange != nil {
			p.OnChange(!p.Checked)
		}
	}
	boxText := "[ ]"
	boxFG := th.TextMuted
	boxBG := th.SurfaceElevated
	if p.Checked {
		boxText = "[✓]"
		boxFG = th.TextInverse
		boxBG = th.Accent
	}
	if focus.Focused && !p.Checked {
		boxFG = th.Accent
		boxBG = th.SurfaceHover
	}
	labelColor := th.TextPrimary
	if focus.Focused {
		labelColor = th.Accent
	}
	return matrix.Row(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: true,
			TestID:    p.TestID,
			Style: style.Style{
				Gap:          1,
				Height:       style.Cells(1),
				NoShrink:     true,
				AlignSelf:    style.AlignStart,
				HasAlignSelf: true,
				MouseShape:   style.MouseShapePointer,
			},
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
		matrix.Box(
			matrix.HostProps{Style: style.Style{BG: boxBG, Height: style.Cells(1), NoShrink: true}},
			matrix.Text(boxText, style.Style{FG: boxFG, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
		),
		matrix.Text(p.Label, style.Style{FG: labelColor, TextWrap: style.WrapNone, NoShrink: true}),
	)
}

// ToggleProps configures a modern pill switch.
type ToggleProps struct {
	Label    string
	Value    bool
	OnChange func(bool)
	FocusID  string
	TestID   string
}

// Toggle renders a modern switch control whose hit target hugs the pill and label.
func Toggle(props ToggleProps) matrix.Node {
	return matrix.FC(toggleComponent, props)
}

func toggleComponent(c *matrix.Ctx, p ToggleProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID})
	flip := func() {
		if p.OnChange != nil {
			p.OnChange(!p.Value)
		}
	}
	track := "○─"
	trackFG := th.TextMuted
	trackBG := th.SurfaceElevated
	if p.Value {
		track = "─●"
		trackFG = th.TextInverse
		trackBG = th.Accent
	}
	return matrix.Row(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: true,
			TestID:    p.TestID,
			Style: style.Style{
				Gap:          1,
				Height:       style.Cells(1),
				NoShrink:     true,
				AlignSelf:    style.AlignStart,
				HasAlignSelf: true,
				MouseShape:   style.MouseShapePointer,
			},
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					flip()
				},
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					if ev.Key == term.KeySpace || ev.Key == term.KeyEnter {
						ev.StopPropagation()
						flip()
					}
				},
			},
		},
		matrix.Box(
			matrix.HostProps{Style: style.Style{BG: trackBG, Padding: style.PadXY(1, 0), Height: style.Cells(1), NoShrink: true}},
			matrix.Text(track, style.Style{FG: trackFG, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
		),
		matrix.Text(p.Label, style.Style{FG: func() style.Color {
			if focus.Focused {
				return th.Accent
			}
			return th.TextPrimary
		}(), TextWrap: style.WrapNone, NoShrink: true}),
	)
}

// PanelProps configures an elevated, bordered surface panel.
type PanelProps struct {
	Title       string
	Subtitle    string
	Focused     bool
	Style       style.Style
	HeaderRight matrix.Node
}

type panelComponentProps struct {
	props    PanelProps
	children []matrix.Node
}

// Panel renders a crisp themed card/panel with optional title and right-aligned header slot.
func Panel(props PanelProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(panelComponent, panelComponentProps{props: props, children: children})
}

func panelComponent(c *matrix.Ctx, cp panelComponentProps) matrix.Node {
	p := cp.props
	th := matrix.UseTheme(c)
	st := p.Style
	if !st.BG.IsSet() {
		st.BG = th.Surface
	}
	if st.Border == style.BorderNone {
		st.Border = th.BorderPreset
	}
	if !st.BorderColor.IsSet() {
		if p.Focused {
			st.BorderColor = th.BorderFocused
		} else {
			st.BorderColor = th.Border
		}
	}
	if p.Title != "" && p.HeaderRight == nil && p.Subtitle == "" {
		st.BorderTitle = p.Title
		if p.Focused {
			st.FG = th.Accent
		} else {
			st.FG = th.TextPrimary
		}
	}

	var body []matrix.Node
	if p.Title != "" && (p.HeaderRight != nil || p.Subtitle != "") {
		body = append(body, matrix.Row(
			matrix.HostProps{
				Style: style.Style{
					Height:         style.Cells(1),
					Padding:        style.PadXY(1, 0),
					BG:             th.SurfaceElevated,
					JustifyContent: style.JustifySpaceBetween,
					NoShrink:       true,
				},
			},
			matrix.Row(
				matrix.HostProps{Style: style.Style{Gap: 1}},
				matrix.Text(p.Title, style.Style{FG: th.Accent, Attrs: style.AttrBold}),
				func() matrix.Node {
					if p.Subtitle == "" {
						return nil
					}
					return matrix.Text(p.Subtitle, style.Style{FG: th.TextMuted})
				}(),
			),
			p.HeaderRight,
		))
	}
	body = append(body, cp.children...)
	return matrix.Box(matrix.HostProps{Style: st}, body...)
}

// Divider renders a crisp subtle horizontal rule with optional centered label.
func Divider(label string) matrix.Node {
	return matrix.FC(dividerComponent, label)
}

func dividerComponent(c *matrix.Ctx, lbl string) matrix.Node {
	th := matrix.UseTheme(c)
	return matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		if r.Empty() {
			return
		}
		for x := r.X; x < r.X+r.W; x++ {
			buf.SetCell(x, r.Y, term.Cell{Rune: '─', Width: 1, FG: th.BorderSubtle})
		}
		if lbl != "" {
			txt := " " + lbl + " "
			tw := term.StringWidth(txt)
			if tw < r.W {
				sx := r.X + (r.W-tw)/2
				buf.DrawText(sx, r.Y, r.W, txt, th.TextMuted, style.NoColor, style.NoColor, style.AttrDim, "")
			}
		}
	}, matrix.HostProps{Style: style.Style{Height: style.Cells(1), NoShrink: true}})
}

// KeyHint describes a single shortcut entry for StatusBar / KeyHintsBar.
type KeyHint struct {
	Key   string
	Label string
}

// StatusBarProps configures a sleek application footer bar.
type StatusBarProps struct {
	Left  []matrix.Node
	Hints []KeyHint
	Right []matrix.Node
}

// StatusBar renders a modern IDE-style bottom status bar with keycap hints.
func StatusBar(props StatusBarProps) matrix.Node {
	return matrix.FC(statusBarComponent, props)
}

func statusBarComponent(c *matrix.Ctx, p StatusBarProps) matrix.Node {
	th := matrix.UseTheme(c)
	hintNodes := make([]matrix.Node, 0, len(p.Hints))
	for i, h := range p.Hints {
		hintNodes = append(hintNodes, matrix.Row(
			matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}},
			matrix.Box(
				matrix.HostProps{Style: style.Style{BG: th.SurfaceHover, Padding: style.PadXY(1, 0), Height: style.Cells(1), NoShrink: true}},
				matrix.Text(h.Key, style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone, NoShrink: true}),
			),
			matrix.Text(h.Label, style.Style{FG: th.TextSecondary, TextWrap: style.WrapNone, NoShrink: true}),
		).WithKey(fmt.Sprintf("hint-%d", i)))
	}
	return matrix.Row(
		matrix.HostProps{
			Style: style.Style{
				Height:         style.Cells(1),
				BG:             th.SurfaceElevated,
				Padding:        style.PadXY(1, 0),
				Gap:            2,
				JustifyContent: style.JustifySpaceBetween,
				Overflow:       style.OverflowHidden,
				NoShrink:       true,
			},
		},
		matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}}, p.Left...),
		matrix.Row(matrix.HostProps{Style: style.Style{Gap: 2, FlexGrow: 1, JustifyContent: style.JustifyCenter, Overflow: style.OverflowHidden}}, hintNodes...),
		matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1, NoShrink: true}}, p.Right...),
	)
}

// ProgressBarProps configures a high-precision sub-cell progress bar.
type ProgressBarProps struct {
	Value        float64 // 0.0 .. 1.0
	Label        string
	ShowPercent  bool
	Color        style.Color
	GradientFrom style.Color
	GradientTo   style.Color
	Width        style.Dimension
}

var subBlocks = []rune{' ', '▏', '▎', '▍', '▌', '▋', '▊', '▉', '█'}

// ProgressBar renders a smooth 1/8th-cell precision gradient progress bar.
func ProgressBar(props ProgressBarProps) matrix.Node {
	return matrix.FC(progressBarComponent, props)
}

func progressBarComponent(c *matrix.Ctx, p ProgressBarProps) matrix.Node {
	th := matrix.UseTheme(c)
	val := p.Value
	if val < 0 || math.IsNaN(val) {
		val = 0
	}
	if val > 1 {
		val = 1
	}
	from := p.GradientFrom
	to := p.GradientTo
	if !from.IsSet() {
		if p.Color.IsSet() {
			from = p.Color
			to = p.Color
		} else {
			from = th.GradientStart
			to = th.GradientEnd
		}
	}
	if !to.IsSet() {
		to = from
	}

	bar := matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		if r.Empty() {
			return
		}
		filledExact := val * float64(r.W)
		fullCells := int(filledExact)
		frac := int((filledExact - float64(fullCells)) * 8.0)

		for i := 0; i < r.W; i++ {
			t := 0.0
			if r.W > 1 {
				t = float64(i) / float64(r.W-1)
			}
			fg := from.Lerp(to, t)
			if i < fullCells {
				buf.SetCell(r.X+i, r.Y, term.Cell{Rune: '█', Width: 1, FG: fg, BG: th.SurfaceHover})
			} else if i == fullCells && frac > 0 {
				buf.SetCell(r.X+i, r.Y, term.Cell{Rune: subBlocks[frac], Width: 1, FG: fg, BG: th.SurfaceHover})
			} else {
				buf.SetCell(r.X+i, r.Y, term.Cell{Rune: '░', Width: 1, FG: th.BorderSubtle, BG: th.SurfaceHover})
			}
		}
	}, matrix.HostProps{Style: style.Style{FlexGrow: 1, Height: style.Cells(1)}})

	var pctNode matrix.Node
	if p.ShowPercent {
		pctNode = matrix.Text(fmt.Sprintf("%3.0f%%", val*100), style.Style{FG: th.TextSecondary, NoShrink: true})
	}
	var lblNode matrix.Node
	if p.Label != "" {
		lblNode = matrix.Text(p.Label, style.Style{FG: th.TextPrimary, NoShrink: true})
	}

	w := p.Width
	if w.IsAuto() {
		w = style.Pct(100)
	}
	return matrix.Row(
		matrix.HostProps{Style: style.Style{Width: w, Height: style.Cells(1), Gap: 1, NoShrink: true}},
		lblNode,
		bar,
		pctNode,
	)
}

var brailleSpinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// SpinnerProps configures an animated Braille spinner.
type SpinnerProps struct {
	Label string
	Color style.Color
}

// Spinner renders a smooth non-blocking Braille spinner powered by UseInterval.
func Spinner(props SpinnerProps) matrix.Node {
	return matrix.FC(spinnerComponent, props)
}

func spinnerComponent(c *matrix.Ctx, p SpinnerProps) matrix.Node {
	th := matrix.UseTheme(c)
	frame, setFrame := matrix.UseStateFunc(c, 0)
	matrix.UseInterval(c, 80*time.Millisecond, func() {
		setFrame(func(prev int) int { return (prev + 1) % len(brailleSpinnerFrames) })
	})
	fg := p.Color
	if !fg.IsSet() {
		fg = th.Accent
	}
	txt := brailleSpinnerFrames[frame]
	if p.Label != "" {
		txt += " " + p.Label
	}
	return matrix.Text(strings.TrimSpace(txt), style.Style{FG: fg, Attrs: style.AttrBold})
}
