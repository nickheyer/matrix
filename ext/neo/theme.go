package neo

import "github.com/nickheyer/matrix/style"

// PaletteOptions configures palette generation for [BuildPalette].
type PaletteOptions struct {
	Mode            Mode
	Background      *OKLCHColor
	Text            *OKLCHColor
	ShadowIntensity float64
}

// Palette holds the complete resolved Neo OKLCH semantic color system for a mode.
type Palette struct {
	Mode            Mode
	ShadowIntensity float64

	// Surfaces & Backgrounds
	BG               OKLCHColor
	BGHover          OKLCHColor
	BGTinted         OKLCHColor
	BGTintedHover    OKLCHColor
	BGSecondary      OKLCHColor
	BGSecondaryHover OKLCHColor
	BGInset          OKLCHColor
	Backdrop         OKLCHColor
	BackdropFilled   OKLCHColor

	// Morphonic Directional Lighting Shadows
	ShadowLight OKLCHColor
	ShadowDark  OKLCHColor

	// Typography
	FG            OKLCHColor
	FGInverse     OKLCHColor
	FGHighlight   OKLCHColor
	FGSecondary   OKLCHColor
	FGHover       OKLCHColor
	FGDisabled    OKLCHColor
	FGHighlightBG OKLCHColor
	// Remaining reference text tokens (styles/common/colors.scss), resolved against FG.
	FGHighlightStrong    OKLCHColor // --neo-text-color-highlight-strong
	FGActive             OKLCHColor // --neo-text-color-active
	FGHoverActive        OKLCHColor // --neo-text-color-hover-active
	FGSecondaryHover     OKLCHColor // --neo-text-color-secondary-hover
	FGSecondaryHighlight OKLCHColor // --neo-text-color-secondary-highlight

	// Borders
	Border          OKLCHColor
	BorderFocused   OKLCHColor
	BorderHighlight OKLCHColor
	BorderDisabled  OKLCHColor

	// Glass tokens
	GlassBG       OKLCHColor
	GlassBGHover  OKLCHColor
	GlassBGTinted OKLCHColor
	// GlassBGTintedHover is --neo-glass-background-color-tinted-hover (4% of the text color).
	GlassBGTintedHover OKLCHColor
	GlassShadowLight   OKLCHColor
	GlassShadowDark    OKLCHColor
	GlassBorder        OKLCHColor
	GlassBorderFlat    OKLCHColor
	// GlassBorderFlatHighlight is --neo-glass-border-color-flat-highlight (hovered flat glass).
	GlassBorderFlatHighlight OKLCHColor
	// FilledBorder is --neo-filled-border-color: the lit-edge hairline of opaque ("filled") panels.
	FilledBorder OKLCHColor

	// Semantic Brand & Status
	Primary          OKLCHColor
	Primary50        OKLCHColor
	Secondary        OKLCHColor
	Error            OKLCHColor
	Error50          OKLCHColor
	Warning          OKLCHColor
	Success          OKLCHColor
	Success50        OKLCHColor
	Default          OKLCHColor
	Error75          OKLCHColor // --neo-color-error-75
	ErrorHighlight   OKLCHColor // --neo-color-error-highlight (defined for the light theme only)
	SuccessHighlight OKLCHColor // --neo-color-success-highlight (defined for the light theme only)

	// Close affordance (--neo-close-*).
	Close          OKLCHColor
	CloseHover     OKLCHColor
	CloseFocused   OKLCHColor
	CloseBGHover   OKLCHColor
	CloseBGFocused OKLCHColor

	// Skeleton & Scrollbar
	Skeleton      OKLCHColor
	GlassSkeleton OKLCHColor
	Scrollbar     OKLCHColor
}

// Backdrop fog strength. The reference backdrop is the page color at 20% alpha plus
// backdrop-filter: blur(4px); a terminal cannot blur, so the fog alpha stands in for the
// contrast the blur removes. Measured on the reference renders at one-cell windows
// (24x10 CSS px), the blurred backdrop removes 70.0% (light) and 68.7% (dark) of the
// local contrast of the page behind it; a plain veil of alpha a removes exactly a.
const (
	backdropFogLight = 0.70
	backdropFogDark  = 0.69
)

// DefaultLightPalette returns the canonical Neo light palette seeded from [WhiteSoft] and [GreyDark].
func DefaultLightPalette() Palette {
	return BuildPalette(PaletteOptions{Mode: ModeLight})
}

// DefaultDarkPalette returns the canonical Neo dark palette seeded from [Grey] and [WhiteSoft].
func DefaultDarkPalette() Palette {
	return BuildPalette(PaletteOptions{Mode: ModeDark})
}

// BuildPalette constructs a complete Neo [Palette] from opts, applying exact OKLCH
// relative transforms and sRGB color-mix ratios derived from styles/common/colors.scss.
func BuildPalette(opts PaletteOptions) Palette {
	intensity := opts.ShadowIntensity
	if intensity <= 0 {
		intensity = DefaultShadowIntensity
	}

	isDark := opts.Mode == ModeDark
	bg := WhiteSoft
	fg := GreyDark
	if isDark {
		bg = Grey
		fg = WhiteSoft
	}
	if opts.Background != nil {
		bg = opts.Background.WithAlpha(1.0)
	}
	if opts.Text != nil {
		fg = opts.Text.WithAlpha(1.0)
	}

	p := Palette{
		Mode:            opts.Mode,
		ShadowIntensity: intensity,
		BG:              bg,
		FG:              fg,
	}

	if !isDark {
		p.Primary = Blue
		p.Secondary = Purple
		p.Error = Red
		p.Warning = Orange
		p.Success = Green
		p.Default = GreyDark

		p.FGInverse = WhiteSoft
		p.FGHighlight = fg.DeltaL(-0.15)
		p.FGSecondary = MixSRGB(fg, White, 0.20)
		p.FGHover = fg.DeltaL(0.075)
		p.FGDisabled = fg.WithAlpha(0.60)
		p.FGHighlightBG = fg.DeltaL(0.30).WithAlpha(0.20)

		p.BGHover = bg.DeltaL(-0.01)
		p.BGTinted = MixSRGB(bg, fg, 0.02)
		p.BGTintedHover = MixSRGB(bg, fg, 0.03)
		p.BGSecondary = MixSRGB(bg, Black, 0.05)
		p.BGSecondaryHover = MixSRGB(bg, Black, 0.08)

		p.ShadowLight = bg.DeltaL(intensity)
		p.ShadowDark = bg.DeltaL(-intensity - 0.03)
		p.BGInset = MixSRGB(bg, p.ShadowDark, 0.28)
		p.Backdrop = bg.WithAlpha(backdropFogLight)
		p.BackdropFilled = MixSRGB(bg, fg, 0.01)

		p.Border = fg.WithAlpha(0.20)
		p.BorderFocused = MixSRGB(p.Border, p.Primary, 0.50)
		p.BorderHighlight = fg.WithAlpha(0.40)
		p.BorderDisabled = fg.WithAlpha(0.10)

		p.GlassShadowLight = p.ShadowLight.WithAlpha(0.60)
		p.GlassShadowDark = Black.WithAlpha(0.08)
		p.GlassBorder = MixSRGB(p.ShadowLight.WithAlpha(0.10), fg, 0.05)
		p.GlassBorderFlat = MixSRGB(p.GlassShadowDark, fg, 0.10)
		p.GlassBorderFlatHighlight = MixSRGB(p.GlassShadowDark, fg, 0.30)

		p.Skeleton = fg.WithAlpha(0.60)
		p.GlassSkeleton = fg.WithAlpha(0.40)
		p.Scrollbar = fg.WithAlpha(0.30)
	} else {
		p.Primary = BlueDark
		p.Secondary = PurpleLight
		p.Error = RedLight
		p.Warning = OrangeLight
		p.Success = GreenLight
		p.Default = WhiteSoft

		p.FGInverse = Grey
		p.FGHighlight = fg.DeltaL(0.15)
		p.FGSecondary = MixSRGB(fg, Black, 0.20)
		p.FGHover = fg.DeltaL(-0.075)
		p.FGDisabled = fg.WithAlpha(0.40)
		p.FGHighlightBG = fg.DeltaL(0.30).WithAlpha(0.20)

		p.BGHover = bg.DeltaL(-0.005)
		p.BGTinted = MixSRGB(bg, fg, 0.02)
		p.BGTintedHover = MixSRGB(bg, fg, 0.03)
		p.BGSecondary = MixSRGB(bg, White, 0.05)
		p.BGSecondaryHover = MixSRGB(bg, White, 0.08)

		p.ShadowLight = bg.DeltaL(intensity + 0.03)
		p.ShadowDark = bg.DeltaL(-intensity - 0.015)
		p.BGInset = MixSRGB(bg, p.ShadowDark, 0.42)
		p.Backdrop = bg.WithAlpha(backdropFogDark)
		p.BackdropFilled = MixSRGB(bg, fg, 0.01)

		p.Border = fg.WithAlpha(0.20)
		p.BorderFocused = MixSRGB(p.Border, p.Primary, 0.40)
		p.BorderHighlight = fg.WithAlpha(0.30)
		p.BorderDisabled = fg.WithAlpha(0.10)

		p.GlassShadowLight = p.ShadowLight.WithAlpha(0.60)
		p.GlassShadowDark = Black.WithAlpha(0.18)
		p.GlassBorder = MixSRGB(p.ShadowLight.WithAlpha(0.10), fg, 0.05)
		p.GlassBorderFlat = MixSRGB(p.GlassShadowLight, fg, 0.10)
		p.GlassBorderFlatHighlight = MixSRGB(p.GlassShadowLight, fg, 0.30)

		p.Skeleton = fg.WithAlpha(0.30)
		p.GlassSkeleton = fg.WithAlpha(0.20)
		p.Scrollbar = fg.WithAlpha(0.40)
	}

	// Glass veil: color-mix(in srgb, transparent, currentcolor N%) = the text color at N% alpha.
	p.GlassBG = fg.WithAlpha(0.01)
	p.GlassBGHover = fg.WithAlpha(0.02)
	p.GlassBGTinted = fg.WithAlpha(0.05)
	p.GlassBGTintedHover = fg.WithAlpha(0.04)
	p.FilledBorder = p.ShadowLight

	p.Primary50 = p.Primary.WithAlpha(0.50)
	p.Error50 = p.Error.WithAlpha(0.50)
	p.Error75 = p.Error.WithAlpha(0.75)
	p.Success50 = p.Success.WithAlpha(0.50)
	p.ErrorHighlight = p.Error.DeltaL(-0.15)
	p.SuccessHighlight = p.Success.DeltaL(-0.15)

	// Text tokens that mix toward white (light theme) or black (dark theme).
	toward, hl := White, 0.10
	if isDark {
		toward, hl = Black, 0.20
		p.FGHighlightStrong = fg.DeltaL(1)
	} else {
		p.FGHighlightStrong = fg.DeltaL(-1)
	}
	p.FGActive = MixSRGB(fg, toward, 0.10)
	p.FGHoverActive = MixSRGB(p.FGHover, toward, 0.10)
	p.FGSecondaryHover = MixSRGB(fg, toward, 0.10)
	p.FGSecondaryHighlight = MixSRGB(p.FGHighlight, toward, hl)

	p.Close = p.Error
	p.CloseHover = p.Error.WithAlpha(0.75)
	p.CloseFocused = p.Error.WithAlpha(0.50)
	p.CloseBGFocused = p.Error.WithAlpha(0.05)
	if isDark {
		p.CloseBGHover = p.Error.WithAlpha(0.10)
	} else {
		p.CloseBGHover = p.Error.WithAlpha(0.07)
	}

	return p
}

// RoleColor returns the semantic [OKLCHColor] corresponding to role.
func (p Palette) RoleColor(role ColorRole) OKLCHColor {
	switch role {
	case ColorPrimary:
		return p.Primary
	case ColorSecondary:
		return p.Secondary
	case ColorSuccess:
		return p.Success
	case ColorWarning:
		return p.Warning
	case ColorError:
		return p.Error
	default:
		return p.FG
	}
}

// ToMatrixTheme bridges this Neo [Palette] into a Matrix [*style.Theme] so standard
// Matrix widgets and portals render harmoniously inside [ThemeProvider].
func (p Palette) ToMatrixTheme() *style.Theme {
	name := "Neo Light"
	if p.Mode == ModeDark {
		name = "Neo Dark"
	}
	contrastText := func(bg OKLCHColor) style.Color {
		if bg.L < 0.62 {
			return WhiteSoft.ToStyleColor()
		}
		return Grey.ToStyleColor()
	}
	subtleMix := func(role OKLCHColor) style.Color {
		return MixSRGB(p.BG, role, 0.16).ToStyleColor()
	}

	return &style.Theme{
		Name:            name,
		IsDark:          p.Mode == ModeDark,
		BorderPreset:    style.BorderRounded,
		Canvas:          p.BG.ToStyleColor(),
		Surface:         p.BG.ToStyleColor(),
		SurfaceElevated: MixSRGB(p.BG, p.ShadowLight, 0.45).ToStyleColor(),
		SurfaceOverlay:  p.BGSecondary.ToStyleColor(),
		SurfaceHover:    p.BGHover.ToStyleColor(),
		SurfaceActive:   p.BGInset.ToStyleColor(),
		Border:          p.Border.BlendOver(p.BG).ToStyleColor(),
		BorderSubtle:    MixSRGB(p.BG, p.FG, 0.10).ToStyleColor(),
		BorderFocused:   p.Primary.ToStyleColor(),
		TextPrimary:     p.FG.ToStyleColor(),
		TextSecondary:   p.FGSecondary.ToStyleColor(),
		TextMuted:       MixSRGB(p.BG, p.FG, 0.48).ToStyleColor(),
		TextInverse:     contrastText(p.Primary),
		Accent:          p.Primary.ToStyleColor(),
		AccentHover:     p.Primary.DeltaL(0.06).ToStyleColor(),
		AccentSubtle:    subtleMix(p.Primary),
		Secondary:       p.Secondary.ToStyleColor(),
		Success:         p.Success.ToStyleColor(),
		SuccessSubtle:   subtleMix(p.Success),
		Warning:         p.Warning.ToStyleColor(),
		WarningSubtle:   subtleMix(p.Warning),
		Danger:          p.Error.ToStyleColor(),
		DangerSubtle:    subtleMix(p.Error),
		Info:            p.Primary.ToStyleColor(),
		InfoSubtle:      subtleMix(p.Primary),
		SelectionBG:     p.FGHighlightBG.BlendOver(p.BG).ToStyleColor(),
		SelectionFG:     p.FGHighlight.ToStyleColor(),
		Shadow:          p.ShadowDark.WithAlpha(0.75).ToStyleColor(),
		Backdrop:        p.Backdrop.ToStyleColor(),
		GradientStart:   p.Primary.ToStyleColor(),
		GradientEnd:     p.Secondary.ToStyleColor(),
	}
}
