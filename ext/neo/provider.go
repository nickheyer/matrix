package neo

import (
	"math"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// ThemeHandle exposes the live Neo theme state and mutators returned by [UseTheme].
type ThemeHandle struct {
	Mode            Mode
	Source          LightSource
	Transition      Transition
	RenderMode      RenderMode
	Palette         Palette
	ShadowIntensity float64

	SetMode         func(Mode)
	ToggleMode      func()
	SetSource       func(LightSource)
	CycleSource     func()
	SetTransition   func(Transition)
	SetRenderMode   func(RenderMode)
	CycleRenderMode func()
	SetBackground   func(*OKLCHColor)
	SetText         func(*OKLCHColor)
	ResetOverrides  func()
}

func defaultThemeHandle() ThemeHandle {
	pal := DefaultLightPalette()
	return ThemeHandle{
		Mode:            ModeLight,
		Source:          SourceTopLeft,
		Transition:      TransitionCircle,
		RenderMode:      RenderAuto,
		Palette:         pal,
		ShadowIntensity: DefaultShadowIntensity,
		SetMode:         func(Mode) {},
		ToggleMode:      func() {},
		SetSource:       func(LightSource) {},
		CycleSource:     func() {},
		SetTransition:   func(Transition) {},
		SetRenderMode:   func(RenderMode) {},
		CycleRenderMode: func() {},
		SetBackground:   func(*OKLCHColor) {},
		SetText:         func(*OKLCHColor) {},
		ResetOverrides:  func() {},
	}
}

// ThemeContext is the Matrix ContextKey carrying Neo's active [ThemeHandle].
var ThemeContext = matrix.NewContext("NeoTheme", defaultThemeHandle())

// NeoContext is an alias for [ThemeContext].
var NeoContext = ThemeContext

// ThemeProviderProps configures a [ThemeProvider] root or scoped theme island.
//
// SyncRuntimeTheme makes the palette (as [Palette.ToMatrixTheme]) the application's runtime
// theme and keeps it so while the palette changes. It may be switched on and off while the
// provider is mounted; switching it off leaves the runtime theme as it was last set.
type ThemeProviderProps struct {
	InitialMode        Mode
	Mode               *Mode
	InitialSource      LightSource
	Source             *LightSource
	InitialTransition  Transition
	Transition         *Transition
	InitialRenderMode  RenderMode
	RenderMode         *RenderMode
	ShadowIntensity    float64
	Background         *OKLCHColor
	Text               *OKLCHColor
	SyncRuntimeTheme   bool
	OnModeChange       func(Mode)
	OnSourceChange     func(LightSource)
	OnTransitionChange func(Transition)
	OnRenderModeChange func(RenderMode)
	Style              style.Style
	TestID             string
}

type themeProviderComponentProps struct {
	props    ThemeProviderProps
	children []matrix.Node
}

// ThemeProvider supplies Neo [ThemeContext] and bridges [Palette.ToMatrixTheme] into
// [matrix.ThemeContext] while establishing an explicit opaque canvas background so
// translucent alpha compositing (BlendOver) stays accurate in both light and dark modes.
func ThemeProvider(props ThemeProviderProps, children ...matrix.Node) matrix.Node {
	return matrix.FC(themeProviderComponent, themeProviderComponentProps{
		props:    props,
		children: children,
	})
}

func themeProviderComponent(c *matrix.Ctx, tp themeProviderComponentProps) matrix.Node {
	p := tp.props
	initTrans := p.InitialTransition
	if initTrans == 0 && p.Transition == nil {
		initTrans = TransitionCircle
	}

	modeState, setModeState := matrix.UseState(c, p.InitialMode)
	sourceState, setSourceState := matrix.UseState(c, p.InitialSource)
	transState, setTransState := matrix.UseState(c, initTrans)
	renderState, setRenderState := matrix.UseState(c, p.InitialRenderMode)
	// Background/text overrides picked at runtime belong to the mode they were picked in, like
	// the reference NeoThemePicker (one value per theme): a dark preset must not follow the user
	// into light mode, and comes back when they return.
	overrides, setOverrides := matrix.UseStateFunc(c, themeOverrides{})

	curMode := modeState
	if p.Mode != nil {
		curMode = *p.Mode
	}
	// live.mode is the mode the handle's mutators act on: SetMode followed by SetBackground in
	// one handler must store the override for the new mode, before the provider re-renders.
	live := matrix.UseRef(c, themeProviderLive{mode: curMode})
	live.Current.mode = curMode
	curSource := sourceState
	if p.Source != nil {
		curSource = *p.Source
	}
	curTrans := transState
	if p.Transition != nil {
		curTrans = *p.Transition
	}
	curRender := renderState
	if p.RenderMode != nil {
		curRender = *p.RenderMode
	}

	effBG := p.Background
	if o := overrides.bg[modeSlot(curMode)]; o != nil {
		effBG = o
	}
	effText := p.Text
	if o := overrides.text[modeSlot(curMode)]; o != nil {
		effText = o
	}

	intensity := p.ShadowIntensity
	if intensity <= 0 {
		intensity = DefaultShadowIntensity
	}

	// The palette is rebuilt only when something BuildPalette reads has changed.
	palIn := themePaletteInputs{mode: curMode, intensity: math.Float64bits(intensity), seeds: seedColorBits()}
	if effBG != nil {
		palIn.hasBG, palIn.bg = true, colorBits(*effBG)
	}
	if effText != nil {
		palIn.hasText, palIn.text = true, colorBits(*effText)
	}
	pal, _ := live.Current.palette.resolve(palIn, PaletteOptions{
		Mode:            curMode,
		Background:      effBG,
		Text:            effText,
		ShadowIntensity: intensity,
	})
	matTheme := pal.ToMatrixTheme()

	setMode := func(next Mode) {
		if p.Mode == nil {
			setModeState(next)
			live.Current.mode = next
		}
		if p.OnModeChange != nil {
			p.OnModeChange(next)
		}
	}
	toggleMode := func() {
		if live.Current.mode == ModeDark {
			setMode(ModeLight)
		} else {
			setMode(ModeDark)
		}
	}
	setSource := func(next LightSource) {
		if p.Source == nil {
			setSourceState(next)
		}
		if p.OnSourceChange != nil {
			p.OnSourceChange(next)
		}
	}
	cycleSource := func() {
		setSource(curSource.Next())
	}
	setTransition := func(next Transition) {
		if p.Transition == nil {
			setTransState(next)
		}
		if p.OnTransitionChange != nil {
			p.OnTransitionChange(next)
		}
	}
	setRenderMode := func(next RenderMode) {
		if p.RenderMode == nil {
			setRenderState(next)
		}
		if p.OnRenderModeChange != nil {
			p.OnRenderModeChange(next)
		}
	}
	cycleRenderMode := func() {
		setRenderMode(curRender.Next())
	}

	handle := ThemeHandle{
		Mode:            curMode,
		Source:          curSource,
		Transition:      curTrans,
		RenderMode:      curRender,
		Palette:         pal,
		ShadowIntensity: intensity,
		SetMode:         setMode,
		ToggleMode:      toggleMode,
		SetSource:       setSource,
		CycleSource:     cycleSource,
		SetTransition:   setTransition,
		SetRenderMode:   setRenderMode,
		CycleRenderMode: cycleRenderMode,
		SetBackground: func(col *OKLCHColor) {
			col, slot := cloneColor(col), modeSlot(live.Current.mode)
			setOverrides(func(o themeOverrides) themeOverrides {
				o.bg[slot] = col
				return o
			})
		},
		SetText: func(col *OKLCHColor) {
			col, slot := cloneColor(col), modeSlot(live.Current.mode)
			setOverrides(func(o themeOverrides) themeOverrides {
				o.text[slot] = col
				return o
			})
		},
		ResetOverrides: func() {
			slot := modeSlot(live.Current.mode)
			setOverrides(func(o themeOverrides) themeOverrides {
				o.bg[slot], o.text[slot] = nil, nil
				return o
			})
		},
	}

	// The hooks run on every render and SyncRuntimeTheme only decides what the effect does: the
	// prop may change while the provider is mounted. The effect runs when sync is switched on
	// and whenever the palette is rebuilt, so every palette change reaches the runtime.
	app := matrix.UseApp(c)
	syncTheme := p.SyncRuntimeTheme
	matrix.UseEffect(c, func() matrix.Cleanup {
		if syncTheme {
			app.SetTheme(matTheme)
		}
		return nil
	}, syncTheme, live.Current.palette.builds)

	rootStyle := p.Style
	if rootStyle.Width.IsAuto() {
		rootStyle.Width = style.Pct(100)
	}
	if rootStyle.Height.IsAuto() {
		rootStyle.Height = style.Pct(100)
	}
	rootStyle.BG = pal.BG.ToStyleColor()
	rootStyle.FG = pal.FG.ToStyleColor()

	// Matrix text does not inherit colours, so unstyled text would print in the terminal's
	// default foreground (unreadable on a light palette). Like the reference theme root
	// (`color: var(--neo-text-color)`), make the palette text colour the inherited default:
	// after the subtree paints, recolour glyphs still carrying the default foreground.
	fg := pal.FG.ToStyleColor()
	inheritFG := matrix.Canvas(
		func(buf *term.Buffer, rect term.Rect) {
			paintInheritedFG(buf, rect, fg)
		},
		matrix.HostProps{
			Style: style.Style{
				Position:      style.PositionAbsolute,
				Left:          style.IntPtr(0),
				Top:           style.IntPtr(0),
				Width:         style.Pct(100),
				Height:        style.Pct(100),
				ZIndex:        inheritFGZIndex,
				PointerEvents: style.PointerNone,
			},
		},
	)
	rootChildren := make([]matrix.Node, 0, len(tp.children)+1)
	rootChildren = append(rootChildren, tp.children...)
	rootChildren = append(rootChildren, inheritFG)

	rootBox := matrix.Box(
		matrix.HostProps{
			TestID: p.TestID,
			Style:  rootStyle,
		},
		rootChildren...,
	)

	return matrix.Provider(
		ThemeContext,
		handle,
		matrix.Provider(matrix.ThemeContext, matTheme, rootBox),
	)
}

// themeOverrides holds the runtime background/text overrides of each [Mode].
type themeOverrides struct {
	bg, text [2]*OKLCHColor
}

// themePaletteInputs is everything BuildPalette reads when a [ThemeProvider] builds its
// palette: the options (colors as IEEE bits, so that any change rebuilds, a signed zero
// included) and the package color variables the palette is derived from.
type themePaletteInputs struct {
	mode           Mode
	hasBG, hasText bool
	bg, text       [4]uint64
	intensity      uint64
	seeds          [17][4]uint64
}

// themePaletteMemo is a provider's palette with the inputs it was built from.
type themePaletteMemo struct {
	valid bool
	in    themePaletteInputs
	pal   Palette
	// builds counts the palettes built, a cheap stand-in for the palette as an effect dependency.
	builds uint64
}

func (m *themePaletteMemo) resolve(in themePaletteInputs, opts PaletteOptions) (pal Palette, rebuilt bool) {
	if !m.valid || m.in != in {
		m.in = in
		m.pal = BuildPalette(opts)
		m.valid = true
		m.builds++
		return m.pal, true
	}
	return m.pal, false
}

// themeProviderLive is what a [ThemeProvider] keeps across renders in one ref: the mode its
// handle's mutators act on, and the palette built for its current inputs.
type themeProviderLive struct {
	mode    Mode
	palette themePaletteMemo
}

func modeSlot(m Mode) int {
	if m == ModeDark {
		return 1
	}
	return 0
}

func cloneColor(col *OKLCHColor) *OKLCHColor {
	if col == nil {
		return nil
	}
	cp := *col
	return &cp
}

// inheritFGZIndex orders the provider's colour-inheritance pass after every sibling.
const inheritFGZIndex = 1 << 30

// paintInheritedFG gives glyphs painted with the terminal default foreground the palette
// text colour, emulating CSS colour inheritance from the theme root.
func paintInheritedFG(buf *term.Buffer, rect term.Rect, fg style.Color) {
	if buf == nil {
		return
	}
	area := rect.Intersect(buf.Clip())
	for y := area.Y; y < area.Y+area.H; y++ {
		row := y * buf.Width
		for x := area.X; x < area.X+area.W; x++ {
			cell := &buf.Cells[row+x]
			if cell.FG != style.Default || cell.Width == 0 {
				continue
			}
			if (cell.Rune == ' ' || cell.Rune == 0) && cell.Grapheme == "" && cell.Attrs == style.AttrNone {
				continue
			}
			cell.FG = fg
		}
	}
}

// UseTheme reads the nearest ancestor [ThemeProvider] handle (or the default light handle).
func UseTheme(c *matrix.Ctx) ThemeHandle {
	h := matrix.UseContext(c, ThemeContext)
	if h.Palette.ShadowIntensity <= 0 {
		return defaultThemeHandle()
	}
	return h
}

// ThemeSelectorProps configures a light/dark mode toggle button.
type ThemeSelectorProps struct {
	Label      string
	Elevation  int
	Flat       bool
	Text       bool
	Glass      bool
	Tinted     bool
	Rounded    Radius
	Borderless *bool
	FocusID    string
	TestID     string
	Style      style.Style
}

// ThemeSelector renders a toggle button switching between Neo Light and Dark modes.
func ThemeSelector(props ThemeSelectorProps) matrix.Node {
	return matrix.FC(themeSelectorComponent, props)
}

func themeSelectorComponent(c *matrix.Ctx, p ThemeSelectorProps) matrix.Node {
	th := UseTheme(c)
	dark := th.Mode == ModeDark
	icon := IconGlyph(IconSun)
	modeLabel := "Light"
	if dark {
		icon = IconGlyph(IconMoon)
		modeLabel = "Dark"
	}
	label := p.Label
	if label == "" {
		label = modeLabel
	}
	return Button(ButtonProps{
		Label:      label,
		Icon:       icon,
		Toggle:     true,
		Checked:    dark,
		Elevation:  p.Elevation,
		Flat:       p.Flat,
		Text:       p.Text,
		Glass:      p.Glass,
		Tinted:     p.Tinted,
		Rounded:    p.Rounded,
		Borderless: p.Borderless,
		FocusID:    p.FocusID,
		TestID:     p.TestID,
		Style:      p.Style,
		OnClick:    func() { th.ToggleMode() },
	})
}

// SourceSelectorProps configures a directional light-source cycler button.
type SourceSelectorProps struct {
	Label      string
	Elevation  int
	Flat       bool
	Text       bool
	Glass      bool
	Tinted     bool
	Rounded    Radius
	Borderless *bool
	FocusID    string
	TestID     string
	Style      style.Style
}

// SourceSelector renders a button that cycles the active [LightSource] clockwise
// across TopLeft, TopRight, BottomRight, and BottomLeft.
func SourceSelector(props SourceSelectorProps) matrix.Node {
	return matrix.FC(sourceSelectorComponent, props)
}

func sourceSelectorComponent(c *matrix.Ctx, p SourceSelectorProps) matrix.Node {
	th := UseTheme(c)
	label := p.Label
	if label == "" {
		label = th.Source.String()
	}
	return Button(ButtonProps{
		Label:      label,
		Icon:       SourceGlyph(th.Source),
		Elevation:  p.Elevation,
		Flat:       p.Flat,
		Text:       p.Text,
		Glass:      p.Glass,
		Tinted:     p.Tinted,
		Rounded:    p.Rounded,
		Borderless: p.Borderless,
		FocusID:    p.FocusID,
		TestID:     p.TestID,
		Style:      p.Style,
		OnClick:    func() { th.CycleSource() },
	})
}

// TransitionSelectorProps configures a transition-mode cycler button.
type TransitionSelectorProps struct {
	Label      string
	Elevation  int
	Flat       bool
	Text       bool
	Glass      bool
	Tinted     bool
	Rounded    Radius
	Borderless *bool
	FocusID    string
	TestID     string
	Style      style.Style
}

// TransitionSelector renders a button that cycles through Neo [Transition] presets.
func TransitionSelector(props TransitionSelectorProps) matrix.Node {
	return matrix.FC(transitionSelectorComponent, props)
}

func transitionSelectorComponent(c *matrix.Ctx, p TransitionSelectorProps) matrix.Node {
	th := UseTheme(c)
	label := p.Label
	if label == "" {
		label = th.Transition.String()
	}
	return Button(ButtonProps{
		Label:      label,
		Icon:       IconGlyph(IconWave),
		Elevation:  p.Elevation,
		Flat:       p.Flat,
		Text:       p.Text,
		Glass:      p.Glass,
		Tinted:     p.Tinted,
		Rounded:    p.Rounded,
		Borderless: p.Borderless,
		FocusID:    p.FocusID,
		TestID:     p.TestID,
		Style:      p.Style,
		OnClick:    func() { th.SetTransition(th.Transition.Next()) },
	})
}

// ThemePreset defines a selectable OKLCH background/text pair for [ThemePicker].
type ThemePreset struct {
	Name       string
	Background OKLCHColor
	Text       OKLCHColor
}

// DefaultLightPresets are curated OKLCH light theme presets for [ThemePicker].
var DefaultLightPresets = []ThemePreset{
	{Name: "Soft", Background: WhiteSoft, Text: GreyDark},
	{Name: "Warm", Background: OKLCH(0.94, 0.015, 75), Text: OKLCH(0.35, 0.02, 50)},
	{Name: "Cool", Background: OKLCH(0.93, 0.016, 240), Text: OKLCH(0.34, 0.03, 250)},
}

// DefaultDarkPresets are curated OKLCH dark theme presets for [ThemePicker].
var DefaultDarkPresets = []ThemePreset{
	{Name: "Grey", Background: Grey, Text: WhiteSoft},
	{Name: "Slate", Background: OKLCH(0.24, 0.025, 255), Text: OKLCH(0.92, 0.01, 255)},
	{Name: "Obsidian", Background: OKLCH(0.18, 0.012, 280), Text: OKLCH(0.90, 0.01, 280)},
}

// ThemePickerProps configures a live OKLCH background/text palette picker control.
type ThemePickerProps struct {
	Presets       []ThemePreset
	LabelReset    string
	Rounded       Radius
	Elevation     int
	TestID        string
	IncludeSource bool
}

// ThemePicker renders a morphonic preset bar allowing users to customize OKLCH
// surface background/text colors and reset back to the active mode defaults.
func ThemePicker(props ThemePickerProps) matrix.Node {
	return matrix.FC(themePickerComponent, props)
}

func themePickerComponent(c *matrix.Ctx, p ThemePickerProps) matrix.Node {
	th := UseTheme(c)
	presets := p.Presets
	if len(presets) == 0 {
		if th.Mode == ModeDark {
			presets = DefaultDarkPresets
		} else {
			presets = DefaultLightPresets
		}
	}
	resetLabel := p.LabelReset
	if resetLabel == "" {
		resetLabel = "Reset"
	}
	elev := p.Elevation
	if elev == 0 {
		elev = 2
	}

	items := make([]matrix.Node, 0, len(presets)+2)
	for _, pr := range presets {
		preset := pr
		active := th.Palette.BG == preset.Background
		btnProps := ButtonProps{
			Label:   preset.Name,
			Icon:    IconGlyph(IconPaint),
			Toggle:  true,
			Checked: active,
			Rounded: p.Rounded,
			Padding: style.PadXY(1, 0),
			TestID:  testIDWithSuffix(p.TestID, "preset-"+preset.Name),
			OnClick: func() {
				bg := preset.Background
				fg := preset.Text
				th.SetBackground(&bg)
				th.SetText(&fg)
			},
		}
		if active {
			// Active preset sits in a carved morphonic inset well (zero flat gray background!).
			btnProps.Elevation = -2
			btnProps.Height = style.Cells(3)
			btnProps.NoHover = true
		} else {
			btnProps.Text = true
			btnProps.Height = style.Cells(3)
		}
		items = append(items, Button(btnProps).(*matrix.Element).WithKey("preset-"+preset.Name))
	}
	items = append(items, Button(ButtonProps{
		Label:   resetLabel,
		Icon:    IconGlyph(IconRestore),
		Text:    true,
		Height:  style.Cells(3),
		Padding: style.PadXY(1, 0),
		Rounded: p.Rounded,
		TestID:  testIDWithSuffix(p.TestID, "reset"),
		OnClick: func() { th.ResetOverrides() },
	}).(*matrix.Element).WithKey("reset"))

	if p.IncludeSource {
		items = append(items, SourceSelector(SourceSelectorProps{
			Text:    true,
			Rounded: p.Rounded,
			TestID:  testIDWithSuffix(p.TestID, "source"),
		}))
	}

	return ButtonGroup(ButtonGroupProps{
		Elevation: elev,
		Rounded:   p.Rounded,
		Padding:   style.PadXY(1, 0),
		Gap:       1,
		TestID:    p.TestID,
	}, items...)
}

// RenderModeSelectorProps configures a morphonic render-backend cycler button.
type RenderModeSelectorProps struct {
	Label      string
	Elevation  int
	Flat       bool
	Text       bool
	Glass      bool
	Tinted     bool
	Rounded    Radius
	Borderless *bool
	FocusID    string
	TestID     string
	Style      style.Style
}

// RenderModeSelector renders a button cycling the active [RenderMode]
// (auto -> pixels -> text).
func RenderModeSelector(props RenderModeSelectorProps) matrix.Node {
	return matrix.FC(renderModeSelectorComponent, props)
}

func renderModeSelectorComponent(c *matrix.Ctx, p RenderModeSelectorProps) matrix.Node {
	th := UseTheme(c)
	label := p.Label
	if label == "" {
		label = th.RenderMode.String()
	}
	return Button(ButtonProps{
		Label:      label,
		Icon:       IconGlyph(IconCube),
		Elevation:  p.Elevation,
		Flat:       p.Flat,
		Text:       p.Text,
		Glass:      p.Glass,
		Tinted:     p.Tinted,
		Rounded:    p.Rounded,
		Borderless: p.Borderless,
		FocusID:    p.FocusID,
		TestID:     p.TestID,
		Style:      p.Style,
		OnClick:    func() { th.CycleRenderMode() },
	})
}

// ThemeSelectorsProps configures the combined [ThemeSelectors] bar.
type ThemeSelectorsProps struct {
	ShowTransition bool
	ShowRenderMode bool
	Rounded        Radius
	Elevation      int
	TestID         string
}

// ThemeSelectors renders [ThemeSelector], [SourceSelector], and optionally
// [TransitionSelector] and [RenderModeSelector] inside a single morphonic [ButtonGroup].
func ThemeSelectors(props ThemeSelectorsProps) matrix.Node {
	return matrix.FC(themeSelectorsComponent, props)
}

func themeSelectorsComponent(c *matrix.Ctx, p ThemeSelectorsProps) matrix.Node {
	// Reference NeoThemeSelectors: a raised (+2) button group.
	elev := p.Elevation
	if elev == 0 {
		elev = 2
	}
	centerStyle := style.Style{AlignSelf: style.AlignCenter, HasAlignSelf: true}
	items := []matrix.Node{
		ThemeSelector(ThemeSelectorProps{
			Text:    true,
			Rounded: p.Rounded,
			Style:   centerStyle,
			TestID:  testIDWithSuffix(p.TestID, "theme"),
		}),
		SourceSelector(SourceSelectorProps{
			Text:    true,
			Rounded: p.Rounded,
			Style:   centerStyle,
			TestID:  testIDWithSuffix(p.TestID, "source"),
		}),
	}
	if p.ShowTransition {
		items = append(items, TransitionSelector(TransitionSelectorProps{
			Text:    true,
			Rounded: p.Rounded,
			Style:   centerStyle,
			TestID:  testIDWithSuffix(p.TestID, "transition"),
		}))
	}
	if p.ShowRenderMode {
		items = append(items, RenderModeSelector(RenderModeSelectorProps{
			Text:    true,
			Rounded: p.Rounded,
			Style:   centerStyle,
			TestID:  testIDWithSuffix(p.TestID, "render"),
		}))
	}
	return ButtonGroup(ButtonGroupProps{
		Elevation: elev,
		Rounded:   p.Rounded,
		Padding:   style.PadXY(1, 0),
		Gap:       1,
		Style:     centerStyle,
		TestID:    p.TestID,
	}, items...)
}

func testIDWithSuffix(base, suffix string) string {
	if base == "" {
		return ""
	}
	return base + "-" + suffix
}
