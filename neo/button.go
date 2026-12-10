package neo

import (
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// Direction specifies orientation for [ArrowButton] and directional indicators.
type Direction uint8

// Direction constants select the cardinal arrow orientation.
const (
	DirectionLeft Direction = iota
	DirectionRight
	DirectionUp
	DirectionDown
)

// ButtonProps configures an interactive morphonic [Button].
type ButtonProps struct {
	Label    string
	Icon     string
	Children matrix.Node

	// Preset shorthands matching Neo button styles.
	Text   bool // Flat borderless text button (elevation 0, hover -1, active -2, borderless)
	Flat   bool // Flat bordered button (elevation 0, hover -1, active -2)
	Raised bool // Borderless button that rises on hover (elevation 0, hover +1, active -1, pressed)

	// Elevation & visual modifiers.
	Elevation int
	Hover     int
	Active    int
	NoHover   bool
	Pressed   *bool
	Convex    bool
	Glass     bool
	// Filled gives the button an opaque page-background fill (the reference `filled`):
	// the label keeps its role colour. Use it on glass or tinted parents.
	Filled bool
	// Solid is a Go-only extension with no Neo counterpart: an inverted solid fill
	// (role colour background, contrasting label), as used by [Pill] Filled.
	Solid      bool
	Tinted     bool
	Borderless *bool
	Shadow     bool
	Rounded    Radius
	Color      ColorRole

	// Behavior & states.
	Toggle         bool
	Checked        bool
	DefaultChecked bool
	Loading        bool
	Disabled       bool
	ReadOnly       bool
	Skeleton       bool
	Reverse        bool
	Coalesce       bool
	Pulse          bool
	Propagate      bool

	// Layout & integration.
	Width     style.Dimension
	Height    style.Dimension
	Padding   style.Edges
	Style     style.Style
	FocusID   string
	AutoFocus bool
	TestID    string

	OnClick   func()
	OnChecked func(bool)

	// hoverColor recolours the label while hovered, focused, or pressed (CloseButton).
	hoverColor ColorRole
	// concealed hides the label (keeping its width) until hovered or focused (card close).
	concealed bool
	// dimmed draws the label at 50% until hovered or focused (notification close).
	dimmed bool
}

// Button renders an interactive morphonic button supporting raised, flat, text,
// toggle, loading, skeleton, coalesce/pulse, glass, filled, and tinted variants.
func Button(props ButtonProps) matrix.Node {
	return matrix.FC(buttonComponent, props)
}

// Reference wave timing (styles/mixin.scss pulse/coalesce): 1s delay, 6s per wave,
// a second wave 3s behind the first. Waves are time-bounded here (two cycles, re-armed
// by interaction) and quantized so identical frames repeat exactly.
const (
	waveDelay  = time.Second
	waveCycle  = 6 * time.Second
	waveCycles = 2
	waveSteps  = 48
	waveTick   = waveCycle / waveSteps
)

// wavePhase returns the quantized reference wave phase in (0,1] for elapsed time
// since the wave was armed, and whether the animation is still running.
func wavePhase(elapsed time.Duration) (float64, bool) {
	if elapsed < waveDelay {
		return 0, true
	}
	run := elapsed - waveDelay
	if run >= waveCycles*waveCycle {
		return 0, false
	}
	step := int(run/waveTick)%waveSteps + 1
	return float64(step) / waveSteps, true
}

func buttonClockNow(c *matrix.Ctx) (time.Time, bool) {
	if svc := c.Services(); svc != nil && svc.Clock() != nil {
		return svc.Clock().Now(), true
	}
	return time.Time{}, false
}

// buttonFrameBox reports whether a button of height h uses the 3-row framed box
// (as opposed to a compact 1- or 2-row inline button).
func buttonFrameBox(h style.Dimension) bool {
	if cells, ok := resolvedCells(h); ok {
		return cells >= 3
	}
	return true
}

// disabledBorderPalette returns pal with its border token swapped for the disabled
// border (reference --neo-border-color-disabled), so flat rims draw at disabled strength.
func disabledBorderPalette(pal *Palette) *Palette {
	cp := *pal
	if cp.BorderDisabled != (OKLCHColor{}) {
		cp.Border = cp.BorderDisabled
		cp.BorderHighlight = cp.BorderDisabled
	}
	return &cp
}

// activeTextColor mixes col toward white (light) or black (dark) by 10%, the reference
// --neo-text-color-active applied to a pressed button's label.
func activeTextColor(col OKLCHColor, pal *Palette) OKLCHColor {
	if pal.Mode == ModeDark {
		return MixSRGB(col, Black, 0.10)
	}
	return MixSRGB(col, White, 0.10)
}

func buttonComponent(c *matrix.Ctx, p ButtonProps) matrix.Node {
	th := UseTheme(c)
	skeletonPhase := useSkeletonPulse(c, p.Skeleton)
	pal := th.Palette
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID, AutoFocus: p.AutoFocus})
	hovered, setHovered := matrix.UseState(c, false)
	activeFlash, setActiveFlash := matrix.UseState(c, false)

	// Controlled + uncontrolled toggle synchronization.
	checkedState, setCheckedState := matrix.UseState(c, p.Checked || p.DefaultChecked)
	prevPropChecked := matrix.UseRef(c, p.Checked)
	if p.Checked != prevPropChecked.Current {
		prevPropChecked.Current = p.Checked
		checkedState = p.Checked
		setCheckedState(p.Checked)
	}
	curChecked := checkedState

	// Coalesce / pulse shadow waves (reference mixin.pulse / mixin.coalesce).
	waving := (p.Coalesce || p.Pulse) && !p.Disabled && !p.Skeleton
	waveStart := matrix.UseRef(c, time.Time{})
	now, hasClock := buttonClockNow(c)
	wave := 0.0
	waveRunning := false
	if waving && hasClock {
		if waveStart.Current.IsZero() {
			waveStart.Current = now
		}
		wave, waveRunning = wavePhase(now.Sub(waveStart.Current))
	}
	rearmWave := func() {
		if !waving || waveRunning || !hasClock {
			return
		}
		if t, ok := buttonClockNow(c); ok {
			waveStart.Current = t
		}
	}

	tick, setTick := matrix.UseState(c, 0)
	animInterval := time.Duration(0)
	if p.Loading && !p.Disabled {
		animInterval = 80 * time.Millisecond
	} else if waveRunning {
		animInterval = waveTick
	}
	matrix.UseInterval(c, animInterval, func() {
		setTick(tick + 1)
	})

	// Cleanup pending flash timer on unmount.
	flashStopRef := matrix.UseRef[matrix.Cleanup](c, nil)
	matrix.UseEffect(c, func() matrix.Cleanup {
		return func() {
			if flashStopRef.Current != nil {
				flashStopRef.Current()
				flashStopRef.Current = nil
			}
		}
	}, matrix.OnMount)

	// Resolve preset defaults matching NeoButton.svelte / neo-button.model.ts.
	baseElev := DefaultElevation
	hoverDelta := DefaultHoverElevation
	activeElev := DefaultActiveElevation
	borderless := false
	preset := true

	switch {
	case p.Text:
		// NeoTextButton = { ...NeoFlatButton, borderless: true }.
		baseElev = 0
		hoverDelta = -1
		activeElev = -2
		borderless = true
	case p.Flat:
		baseElev = 0
		hoverDelta = -1
		activeElev = -2
		borderless = false
	case p.Raised:
		baseElev = 0
		hoverDelta = 1
		activeElev = -1
		borderless = true
	default:
		preset = false
	}

	if p.Elevation != 0 {
		baseElev = p.Elevation
	} else if !preset && p.Pressed != nil && *p.Pressed {
		// getDefaultElevation(pressed): a pressed button without an elevation starts recessed.
		baseElev = DefaultPressedElevation
	}
	if p.Hover != 0 {
		hoverDelta = p.Hover
	}
	if p.NoHover {
		hoverDelta = 0
	}
	if p.Active != 0 {
		activeElev = p.Active
	}
	if p.Borderless != nil {
		borderless = *p.Borderless
	}

	isPressedState := activeFlash || (p.Toggle && curChecked)
	pressedFlag := false
	if p.Pressed != nil {
		pressedFlag = *p.Pressed && isPressedState
	} else if isPressedState {
		pressedFlag = (baseElev + hoverDelta) > 0
	}

	var palOverride *Palette
	if p.Disabled || p.Skeleton {
		hoverDelta = 0
		// A disabled toggle keeps showing its checked (pressed) state; clicks are ignored.
		isPressedState = p.Disabled && !p.Skeleton && p.Toggle && curChecked
		if !isPressedState {
			pressedFlag = false
		}
	}
	if p.Disabled && !p.Skeleton && !p.ReadOnly && !isPressedState {
		// Reference: disabled (not pressed / readonly) buttons drop to a flat box with
		// the disabled border colour.
		baseElev = 0
		activeElev = 0
		palOverride = disabledBorderPalette(&pal)
	}

	// Borderless only hides the 1px border in the reference; the button keeps its box.
	// Labelled borderless buttons therefore use the same 3-row frame as bordered ones;
	// icon-only borderless buttons stay compact (1 row) for inline use.
	hasContent := p.Label != "" || p.Children != nil
	hDim := p.Height
	if hDim.IsAuto() && borderless {
		if hasContent {
			hDim = style.Cells(3)
		} else {
			hDim = style.Cells(1)
		}
	}
	pad := p.Padding
	if pad == (style.Edges{}) {
		pad = style.PadXY(1, 0)
	}
	if borderless && buttonFrameBox(hDim) {
		// Keep the transparent frame column so a borderless button has the same footprint
		// (and label inset) as its bordered siblings.
		pad.Left++
		pad.Right++
	}

	trigger := func() {
		if p.Disabled || p.Loading || p.Skeleton {
			return
		}
		rearmWave()
		if p.ReadOnly {
			triggerFlash(c, flashStopRef, setActiveFlash)
			return
		}
		if p.Toggle {
			next := !curChecked
			setCheckedState(next)
			if p.OnChecked != nil {
				p.OnChecked(next)
			}
			if p.OnClick != nil {
				p.OnClick()
			}
			return
		}
		triggerFlash(c, flashStopRef, setActiveFlash)
		if p.OnClick != nil {
			p.OnClick()
		}
	}

	// Disabled and skeleton buttons are not focusable, so they never show focus styling.
	focused := focus.Focused && !p.Disabled && !p.Skeleton
	// Hover and keyboard focus share the hover elevation and hover text colour
	// (reference &:focus-visible, &:hover).
	lifted := (hovered || focused) && !p.Disabled && !p.Skeleton

	// Build content row.
	var parts []matrix.Node
	textVis := SurfaceVisual{
		Elevation:  ResolveElevation(baseElev, hoverDelta, activeElev, lifted, isPressedState),
		Pressed:    pressedFlag,
		Glass:      p.Glass,
		Filled:     p.Solid,
		Tinted:     p.Tinted,
		Color:      p.Color,
		Skeleton:   p.Skeleton,
		PulsePhase: skeletonPhase,
		Hovered:    lifted,
		Focused:    focused,
	}
	fgCol := SurfaceTextColor(textVis, pal)
	switch {
	case p.Disabled:
		fgCol = pal.FGDisabled.BlendOver(pal.BG).ToStyleColor()
	case p.Skeleton:
	case p.hoverColor != ColorDefault && isPressedState:
		fgCol = pal.RoleColor(p.hoverColor).ToStyleColor()
	case p.hoverColor != ColorDefault && lifted:
		fgCol = pal.RoleColor(p.hoverColor).WithAlpha(0.75).BlendOver(pal.BG).ToStyleColor()
	case isPressedState && !p.Solid:
		fgCol = activeTextColor(FromStyleColor(fgCol), &pal).ToStyleColor()
	case p.dimmed && !lifted:
		fgCol = FromStyleColor(fgCol).WithAlpha(0.5).BlendOver(pal.BG).ToStyleColor()
	}

	attrs := style.AttrNone
	if focused {
		// Terminal focus cue standing in for the reference focus outline.
		attrs |= style.AttrBold
	}
	if p.Disabled {
		attrs |= style.AttrDim
	}

	concealed := p.concealed && !hovered && !focused
	conceal := func(s string) string {
		if !concealed {
			return s
		}
		return spaces(term.StringWidth(s))
	}

	iconText := p.Icon
	if p.Loading {
		iconText = SpinnerGlyph(tick)
	}

	if iconText != "" {
		parts = append(parts, matrix.Text(conceal(iconText), style.Style{
			FG:       fgCol,
			Attrs:    attrs,
			TextWrap: style.WrapNone,
			NoShrink: true,
		}))
	}
	if p.Label != "" {
		parts = append(parts, matrix.Text(conceal(p.Label), style.Style{
			FG:       fgCol,
			Attrs:    attrs,
			TextWrap: style.WrapNone,
			NoShrink: true,
		}))
	}
	if p.Children != nil {
		parts = append(parts, p.Children)
	}
	if p.Reverse && len(parts) > 1 {
		for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
			parts[i], parts[j] = parts[j], parts[i]
		}
	}

	return Surface(
		SurfaceProps{
			Elevation:      baseElev,
			Hover:          hoverDelta,
			Active:         activeElev,
			Pressed:        pressedFlag,
			Convex:         p.Convex,
			Glass:          p.Glass,
			Filled:         p.Solid,
			Opaque:         p.Filled && !p.Solid, // reference NeoButton `filled`: opaque page-colour panel
			Tinted:         p.Tinted,
			Borderless:     borderless,
			Shadow:         p.Shadow,
			Rounded:        p.Rounded,
			Color:          p.Color,
			Skeleton:       p.Skeleton,
			PulsePhase:     skeletonPhase,
			Hovered:        lifted,
			Focused:        focused,
			IsActive:       isPressedState,
			Wave:           wave,
			WaveCoalesce:   p.Coalesce,
			Palette:        palOverride,
			Width:          p.Width,
			Height:         hDim,
			Padding:        pad,
			Gap:            1,
			FlexDirection:  style.Row,
			JustifyContent: style.JustifyCenter,
			AlignItems:     style.AlignCenter,
			AlignSelf:      alignSelfOr(p.Style, style.AlignStart),
			HasAlignSelf:   true,
			NoShrink:       true,
			Style:          p.Style,
			FocusID:        focus.ID,
			Focusable:      !p.Disabled && !p.Skeleton,
			TestID:         p.TestID,
			Handlers: matrix.EventHandlers{
				OnClick: func(ev *matrix.SyntheticMouseEvent) {
					if !p.Propagate {
						ev.StopPropagation()
					}
					trigger()
				},
				OnMouseEnter: func(_ *matrix.SyntheticMouseEvent) {
					if !p.Disabled {
						rearmWave()
						setHovered(true)
					}
				},
				OnMouseLeave: func(_ *matrix.SyntheticMouseEvent) {
					setHovered(false)
				},
				OnKeyDown: func(ev *matrix.SyntheticKeyEvent) {
					if ev.Key == term.KeyEnter || ev.Key == term.KeySpace {
						if !p.Propagate {
							ev.StopPropagation()
						}
						trigger()
					}
				},
			},
		},
		parts...,
	)
}

func spaces(n int) string {
	if n <= 0 {
		return ""
	}
	b := make([]byte, n)
	for i := range b {
		b[i] = ' '
	}
	return string(b)
}

func alignSelfOr(st style.Style, fallback style.AlignItems) style.AlignItems {
	if st.HasAlignSelf {
		return st.AlignSelf
	}
	return fallback
}

func triggerFlash(c *matrix.Ctx, stopRef *matrix.Ref[matrix.Cleanup], setFlash func(bool)) {
	if stopRef.Current != nil {
		stopRef.Current()
		stopRef.Current = nil
	}
	setFlash(true)
	if svc := c.Services(); svc != nil && svc.Clock() != nil {
		stopRef.Current = svc.Clock().AfterFunc(150*time.Millisecond, func() {
			setFlash(false)
		})
	} else {
		setFlash(false)
	}
}

// ButtonGroupProps configures a morphonic container grouping related buttons.
type ButtonGroupProps struct {
	Elevation  int
	Flat       bool
	Vertical   bool
	Glass      bool
	Tinted     bool
	Borderless bool
	Rounded    Radius
	Color      ColorRole
	Skeleton   bool
	Gap        int
	Padding    style.Edges
	Width      style.Dimension
	Height     style.Dimension
	Style      style.Style
	TestID     string
}

// ButtonGroup arranges buttons inside a shared morphonic surface container
// (reference NeoButtonGroup: raised +3 by default, 4px padding, 6px gap, radius
// --neo-border-radius + 0.25rem). Horizontal groups are a flush 3-row bar: 3-row
// child buttons fill it (so a pressed child renders its inset well inside the bar)
// and shorter children are centred on the middle row.
func ButtonGroup(props ButtonGroupProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(buttonGroupComponent, buttonGroupComponentProps{
		props:    props,
		children: children,
	})
}

type buttonGroupComponentProps struct {
	props    ButtonGroupProps
	children []matrix.Node
}

// groupRadius maps a group's radius preset: the reference group radius is
// calc(var(--neo-border-radius) + 0.25rem) = 12px, i.e. one step above the default.
func groupRadius(r Radius) Radius {
	if r == RadiusNM {
		return RadiusLG
	}
	return r
}

func buttonGroupComponent(c *matrix.Ctx, bp buttonGroupComponentProps) matrix.Node {
	th := UseTheme(c)
	props := bp.props
	elev := props.Elevation
	if elev == 0 && !props.Flat {
		elev = DefaultElevation
	}
	dir := style.Row
	if props.Vertical {
		dir = style.Column
	}
	pad := props.Padding
	if pad == (style.Edges{}) {
		if props.Vertical {
			pad = style.PadXY(1, 1)
		} else {
			// 4px reference padding: the first child starts 0.5 cell inside the bar's edge.
			pad = style.PadXY(1, 0)
		}
	}
	gap := props.Gap
	if gap == 0 {
		gap = 1
	}

	vis := SurfaceVisual{
		Elevation:  elev,
		Glass:      props.Glass,
		Tinted:     props.Tinted,
		Borderless: props.Borderless,
		Rounded:    groupRadius(props.Rounded),
		Color:      props.Color,
		Skeleton:   props.Skeleton,
		RenderMode: th.RenderMode,
	}

	st := props.Style
	if !props.Width.IsAuto() {
		st.Width = props.Width
	}
	if !props.Height.IsAuto() {
		st.Height = props.Height
	}
	st.Padding = pad
	st.Gap = gap
	st.FlexDirection = dir
	return groupBar(th, vis, st, matrix.HostProps{TestID: props.TestID}, props.Vertical, bp.children)
}

// groupBar renders a morphonic group container (ButtonGroup, Tabs track): a box without
// frame padding whose background canvas paints the group's relief.
func groupBar(th ThemeHandle, vis SurfaceVisual, st style.Style, host matrix.HostProps, vertical bool, children []matrix.Node) matrix.Node {
	if !vertical && st.MinHeight < 3 {
		st.MinHeight = 3
	}
	st.AlignItems = style.AlignCenter
	if !st.HasAlignSelf {
		st.AlignSelf = style.AlignStart
		st.HasAlignSelf = true
	}
	st.NoShrink = true
	if !st.FG.IsSet() {
		st.FG = SurfaceTextColor(vis, th.Palette)
	}
	st.Border = style.BorderNone

	bgCanvas := matrix.Canvas(
		func(buf *term.Buffer, rect term.Rect) {
			PaintSurface(buf, rect, vis, th.Palette, th.Source)
		},
		matrix.HostProps{
			Style: style.Style{
				Position:      style.PositionAbsolute,
				Left:          style.IntPtr(0),
				Top:           style.IntPtr(0),
				Width:         style.Pct(100),
				Height:        style.Pct(100),
				PointerEvents: style.PointerNone,
			},
		},
	)

	allChildren := make([]matrix.Node, 0, len(children)+1)
	allChildren = append(allChildren, bgCanvas)
	for _, ch := range children {
		if ch == nil {
			continue
		}
		if !vertical {
			// Buttons align themselves to the start; centre every child on the bar's
			// middle row so 1-row children never sit under the top relief strip.
			wrap := matrix.Box(
				matrix.HostProps{Style: style.Style{AlignSelf: style.AlignCenter, HasAlignSelf: true, NoShrink: true}},
				ch,
			)
			if el, ok := ch.(*matrix.Element); ok && el != nil && el.Key != "" {
				wrap = wrap.WithKey(el.Key)
			}
			ch = wrap
		}
		allChildren = append(allChildren, ch)
	}

	host.Style = st
	return matrix.Box(host, allChildren...)
}

// CloseButtonProps configures a compact Neo [CloseButton].
type CloseButtonProps struct {
	Label    string
	Disabled bool
	// Color is the resting icon colour (default: inherited text colour).
	Color ColorRole
	// HoverColor is the icon colour while hovered, focused, or pressed
	// (default: [ColorError], the reference --neo-close-color).
	HoverColor ColorRole
	Glass      bool
	Rounded    Radius
	FocusID    string
	AutoFocus  bool
	TestID     string
	Propagate  bool
	OnClick    func()

	// concealed keeps the button in place but invisible until hovered or focused.
	concealed bool
	// dimmed keeps the button visible at 50% until hovered or focused.
	dimmed bool
}

// CloseButton renders a compact close action button: text-coloured at rest and
// error-coloured while hovered, focused, or pressed (reference NeoCloseButton).
func CloseButton(props CloseButtonProps) matrix.Node {
	hoverCol := props.HoverColor
	if hoverCol == ColorDefault {
		hoverCol = ColorError
	}
	return Button(ButtonProps{
		Label:      props.Label,
		Icon:       IconGlyph(IconClose),
		Text:       true,
		Color:      props.Color,
		Disabled:   props.Disabled,
		Glass:      props.Glass,
		Rounded:    props.Rounded,
		FocusID:    props.FocusID,
		AutoFocus:  props.AutoFocus,
		TestID:     props.TestID,
		Propagate:  props.Propagate,
		OnClick:    props.OnClick,
		hoverColor: hoverCol,
		concealed:  props.concealed,
		dimmed:     props.dimmed,
	})
}

// ArrowButtonProps configures a directional [ArrowButton].
type ArrowButtonProps struct {
	Direction Direction
	Label     string
	Text      bool
	Flat      bool
	Elevation int
	// Active overrides the pressed elevation (0 keeps the button default).
	Active   int
	Disabled bool
	Glass    bool
	Color    ColorRole
	Rounded  Radius
	FocusID  string
	TestID   string
	OnClick  func()
}

// ArrowButton renders a directional arrow button used standalone or in steppers.
// A right-pointing arrow follows its label (reference NeoArrowButton reverse).
func ArrowButton(props ArrowButtonProps) matrix.Node {
	icon := IconGlyph(IconArrowLeft)
	switch props.Direction {
	case DirectionRight:
		icon = IconGlyph(IconArrowRight)
	case DirectionUp:
		icon = IconGlyph(IconArrowUp)
	case DirectionDown:
		icon = IconGlyph(IconArrowDown)
	}
	return Button(ButtonProps{
		Label:     props.Label,
		Icon:      icon,
		Text:      props.Text,
		Flat:      props.Flat,
		Elevation: props.Elevation,
		Active:    props.Active,
		Disabled:  props.Disabled,
		Glass:     props.Glass,
		Color:     props.Color,
		Rounded:   props.Rounded,
		Reverse:   props.Direction == DirectionRight,
		FocusID:   props.FocusID,
		TestID:    props.TestID,
		OnClick:   props.OnClick,
	})
}

// SwitchButtonProps configures a compact toggle switch button.
type SwitchButtonProps struct {
	Checked  bool
	Label    string
	Disabled bool
	Color    ColorRole
	Glass    bool
	Tinted   bool
	FocusID  string
	TestID   string
	OnChange func(bool)
}

// SwitchButton renders a tactile toggle button showing on/off indicator glyphs.
func SwitchButton(props SwitchButtonProps) matrix.Node {
	return matrix.FC(switchButtonComponent, props)
}

func switchButtonComponent(c *matrix.Ctx, props SwitchButtonProps) matrix.Node {
	checkedState, setCheckedState := matrix.UseState(c, props.Checked)
	prevProp := matrix.UseRef(c, props.Checked)
	if props.Checked != prevProp.Current {
		prevProp.Current = props.Checked
		checkedState = props.Checked
		setCheckedState(props.Checked)
	}

	icon := IconGlyph(IconSwitchOff)
	elev := 0
	if checkedState {
		icon = IconGlyph(IconSwitchOn)
		elev = -2
	}
	return Button(ButtonProps{
		Label:     props.Label,
		Icon:      icon,
		Toggle:    true,
		Checked:   checkedState,
		Flat:      !checkedState,
		Elevation: elev,
		Color:     props.Color,
		Disabled:  props.Disabled,
		Glass:     props.Glass,
		Tinted:    props.Tinted,
		Rounded:   RadiusPill,
		FocusID:   props.FocusID,
		TestID:    props.TestID,
		OnChecked: func(next bool) {
			setCheckedState(next)
			if props.OnChange != nil {
				props.OnChange(next)
			}
		},
	})
}

// CheckboxButtonProps configures a standalone morphonic checkbox indicator button.
type CheckboxButtonProps struct {
	Checked       bool
	Indeterminate bool
	Label         string
	Disabled      bool
	Color         ColorRole
	FocusID       string
	TestID        string
	OnChange      func(bool)
}

// CheckboxButton renders an interactive checkbox indicator button.
func CheckboxButton(props CheckboxButtonProps) matrix.Node {
	return matrix.FC(checkboxButtonComponent, props)
}

func checkboxButtonComponent(c *matrix.Ctx, props CheckboxButtonProps) matrix.Node {
	checkedState, setCheckedState := matrix.UseState(c, props.Checked)
	prevProp := matrix.UseRef(c, props.Checked)
	if props.Checked != prevProp.Current {
		prevProp.Current = props.Checked
		checkedState = props.Checked
		setCheckedState(props.Checked)
	}

	icon := "[" + IconGlyph(IconCheckboxEmpty) + "]"
	col := props.Color
	if props.Indeterminate {
		icon = "[" + IconGlyph(IconCheckboxMixed) + "]"
		if col == ColorDefault {
			col = ColorPrimary
		}
	} else if checkedState {
		icon = "[" + IconGlyph(IconCheckboxChecked) + "]"
		if col == ColorDefault {
			col = ColorPrimary
		}
	}
	return Button(ButtonProps{
		Label:    props.Label,
		Icon:     icon,
		Text:     true,
		Height:   style.Cells(1),
		Toggle:   true,
		Checked:  checkedState,
		Color:    col,
		Disabled: props.Disabled,
		FocusID:  props.FocusID,
		TestID:   props.TestID,
		OnChecked: func(next bool) {
			setCheckedState(next)
			if props.OnChange != nil {
				props.OnChange(next)
			}
		},
	})
}

// RadioButtonProps configures a standalone morphonic radio indicator button.
type RadioButtonProps struct {
	Checked  bool
	Label    string
	Disabled bool
	Color    ColorRole
	FocusID  string
	TestID   string
	OnSelect func()
}

// RadioButton renders an interactive radio button indicator.
func RadioButton(props RadioButtonProps) matrix.Node {
	icon := "(" + IconGlyph(IconRadioEmpty) + ")"
	col := props.Color
	if props.Checked {
		icon = "(" + IconGlyph(IconRadioChecked) + ")"
		if col == ColorDefault {
			col = ColorPrimary
		}
	}
	return Button(ButtonProps{
		Label:    props.Label,
		Icon:     icon,
		Text:     true,
		Height:   style.Cells(1),
		Color:    col,
		Disabled: props.Disabled,
		FocusID:  props.FocusID,
		TestID:   props.TestID,
		OnClick:  props.OnSelect,
	})
}
