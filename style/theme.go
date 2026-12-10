package style

import "strings"

// Variant selects unified semantic visual styling across widgets, badges, alerts, and surfaces.
type Variant uint8

// Variant constants select semantic visual emphasis.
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

// SurfaceKind selects the visual elevation style of a container surface.
type SurfaceKind uint8

// SurfaceKind constants select flat, raised, inset, pressed, convex, or glass surfaces.
const (
	SurfaceFlat SurfaceKind = iota
	SurfaceRaised
	SurfaceInset
	SurfacePressed
	SurfaceConvex
	SurfaceGlass
)

// SurfaceSpec describes semantic elevation and material options for pluggable surface renderers.
type SurfaceSpec struct {
	Kind      SurfaceKind
	Elevation int // -5..+5 relative depth
	Variant   Variant
	Glass     bool
	Pill      bool
}

// Theme defines a complete semantic design token system.
type Theme struct {
	Name         string
	IsDark       bool
	BorderPreset BorderKind

	// Surfaces (layered elevation hierarchy)
	Canvas          Color // Base terminal background
	Surface         Color // Standard card / panel surface
	SurfaceElevated Color // Raised surface (modals, headers, toolbars)
	SurfaceOverlay  Color // Floating overlays (palettes, popovers, tooltips)
	SurfaceHover    Color // Hover highlight
	SurfaceActive   Color // Active / pressed state

	// Borders
	Border        Color // Default hairline border
	BorderSubtle  Color // Low-contrast divider
	BorderFocused Color // Active focus ring / border

	// Typography
	TextPrimary   Color
	TextSecondary Color
	TextMuted     Color
	TextInverse   Color

	// Semantic Brand & Status
	Accent        Color
	AccentHover   Color
	AccentSubtle  Color
	Secondary     Color
	Success       Color
	SuccessSubtle Color
	Warning       Color
	WarningSubtle Color
	Danger        Color
	DangerSubtle  Color
	Info          Color
	InfoSubtle    Color

	// Selection & Effects
	SelectionBG   Color
	SelectionFG   Color
	Shadow        Color
	Backdrop      Color
	GradientStart Color
	GradientEnd   Color
}

// VariantColor returns the primary semantic foreground/accent color associated with v.
func (t *Theme) VariantColor(v Variant) Color {
	if t == nil {
		return NoColor
	}
	switch v {
	case VariantPrimary:
		return t.Accent
	case VariantSecondary:
		return t.Secondary
	case VariantSuccess:
		return t.Success
	case VariantWarning:
		return t.Warning
	case VariantDanger:
		return t.Danger
	case VariantInfo:
		return t.Info
	case VariantGhost:
		return t.TextSecondary
	default:
		return t.TextPrimary
	}
}

// TokyoNight is the default signature dark theme: crisp slate-navy surfaces with electric sapphire & violet accents.
var TokyoNight = Theme{
	Name:            "Tokyo Night",
	IsDark:          true,
	BorderPreset:    BorderRounded,
	Canvas:          Hex("#16161e"),
	Surface:         Hex("#1a1b26"),
	SurfaceElevated: Hex("#24283b"),
	SurfaceOverlay:  Hex("#1f2335"),
	SurfaceHover:    Hex("#292e42"),
	SurfaceActive:   Hex("#333a54"),
	Border:          Hex("#3b4261"),
	BorderSubtle:    Hex("#292e42"),
	BorderFocused:   Hex("#7aa2f7"),
	TextPrimary:     Hex("#c0caf5"),
	TextSecondary:   Hex("#a9b1d6"),
	TextMuted:       Hex("#565f89"),
	TextInverse:     Hex("#15161e"),
	Accent:          Hex("#7aa2f7"),
	AccentHover:     Hex("#89b4fa"),
	AccentSubtle:    Hex("#283457"),
	Secondary:       Hex("#bb9af7"),
	Success:         Hex("#9ece6a"),
	SuccessSubtle:   Hex("#24332a"),
	Warning:         Hex("#e0af68"),
	WarningSubtle:   Hex("#362f23"),
	Danger:          Hex("#f7768e"),
	DangerSubtle:    Hex("#3c222a"),
	Info:            Hex("#7dcfff"),
	InfoSubtle:      Hex("#203344"),
	SelectionBG:     Hex("#33467c"),
	SelectionFG:     Hex("#c0caf5"),
	Shadow:          RGBA(5, 6, 12, 160),
	Backdrop:        RGBA(10, 12, 20, 175),
	GradientStart:   Hex("#7aa2f7"),
	GradientEnd:     Hex("#bb9af7"),
}

// CatppuccinMocha offers warm pastel accents over velvety dark surfaces.
var CatppuccinMocha = Theme{
	Name:            "Catppuccin Mocha",
	IsDark:          true,
	BorderPreset:    BorderRounded,
	Canvas:          Hex("#11111b"),
	Surface:         Hex("#1e1e2e"),
	SurfaceElevated: Hex("#28283c"),
	SurfaceOverlay:  Hex("#242436"),
	SurfaceHover:    Hex("#313244"),
	SurfaceActive:   Hex("#45475a"),
	Border:          Hex("#45475a"),
	BorderSubtle:    Hex("#313244"),
	BorderFocused:   Hex("#cba6f7"),
	TextPrimary:     Hex("#cdd6f4"),
	TextSecondary:   Hex("#bac2de"),
	TextMuted:       Hex("#6c7086"),
	TextInverse:     Hex("#11111b"),
	Accent:          Hex("#cba6f7"),
	AccentHover:     Hex("#d9bcfb"),
	AccentSubtle:    Hex("#362b4d"),
	Secondary:       Hex("#89b4fa"),
	Success:         Hex("#a6e3a1"),
	SuccessSubtle:   Hex("#243929"),
	Warning:         Hex("#f9e2af"),
	WarningSubtle:   Hex("#3d3626"),
	Danger:          Hex("#f38ba8"),
	DangerSubtle:    Hex("#412430"),
	Info:            Hex("#89dceb"),
	InfoSubtle:      Hex("#223842"),
	SelectionBG:     Hex("#45475a"),
	SelectionFG:     Hex("#cdd6f4"),
	Shadow:          RGBA(8, 8, 14, 165),
	Backdrop:        RGBA(10, 10, 18, 180),
	GradientStart:   Hex("#cba6f7"),
	GradientEnd:     Hex("#f5c2e7"),
}

// RosePine features moody pine charcoal paired with soft gold, iris, and rose tones.
var RosePine = Theme{
	Name:            "Rose Pine",
	IsDark:          true,
	BorderPreset:    BorderRounded,
	Canvas:          Hex("#14121f"),
	Surface:         Hex("#191724"),
	SurfaceElevated: Hex("#26233a"),
	SurfaceOverlay:  Hex("#1f1d2e"),
	SurfaceHover:    Hex("#2a273f"),
	SurfaceActive:   Hex("#393552"),
	Border:          Hex("#403d52"),
	BorderSubtle:    Hex("#2a273f"),
	BorderFocused:   Hex("#c4a7e7"),
	TextPrimary:     Hex("#e0def4"),
	TextSecondary:   Hex("#908caa"),
	TextMuted:       Hex("#6e6a86"),
	TextInverse:     Hex("#191724"),
	Accent:          Hex("#ebbcba"),
	AccentHover:     Hex("#f2cdcd"),
	AccentSubtle:    Hex("#3f2e38"),
	Secondary:       Hex("#c4a7e7"),
	Success:         Hex("#9ccfd8"),
	SuccessSubtle:   Hex("#23373f"),
	Warning:         Hex("#f6c177"),
	WarningSubtle:   Hex("#3f3224"),
	Danger:          Hex("#eb6f92"),
	DangerSubtle:    Hex("#412232"),
	Info:            Hex("#31748f"),
	InfoSubtle:      Hex("#1d2f3a"),
	SelectionBG:     Hex("#403d52"),
	SelectionFG:     Hex("#e0def4"),
	Shadow:          RGBA(8, 6, 14, 170),
	Backdrop:        RGBA(12, 10, 20, 180),
	GradientStart:   Hex("#ebbcba"),
	GradientEnd:     Hex("#c4a7e7"),
}

// Nord delivers crisp arctic blue-gray surfaces with frost cyan accents.
var Nord = Theme{
	Name:            "Nord",
	IsDark:          true,
	BorderPreset:    BorderRounded,
	Canvas:          Hex("#242933"),
	Surface:         Hex("#2e3440"),
	SurfaceElevated: Hex("#3b4252"),
	SurfaceOverlay:  Hex("#333a47"),
	SurfaceHover:    Hex("#434c5e"),
	SurfaceActive:   Hex("#4c566a"),
	Border:          Hex("#4c566a"),
	BorderSubtle:    Hex("#3b4252"),
	BorderFocused:   Hex("#88c0d0"),
	TextPrimary:     Hex("#eceff4"),
	TextSecondary:   Hex("#d8dee9"),
	TextMuted:       Hex("#7b88a1"),
	TextInverse:     Hex("#2e3440"),
	Accent:          Hex("#88c0d0"),
	AccentHover:     Hex("#8fbcbb"),
	AccentSubtle:    Hex("#2e444f"),
	Secondary:       Hex("#81a1c1"),
	Success:         Hex("#a3be8c"),
	SuccessSubtle:   Hex("#314034"),
	Warning:         Hex("#ebcb8b"),
	WarningSubtle:   Hex("#443d31"),
	Danger:          Hex("#bf616a"),
	DangerSubtle:    Hex("#422c32"),
	Info:            Hex("#81a1c1"),
	InfoSubtle:      Hex("#2e3c4c"),
	SelectionBG:     Hex("#434c5e"),
	SelectionFG:     Hex("#eceff4"),
	Shadow:          RGBA(16, 20, 26, 165),
	Backdrop:        RGBA(20, 24, 32, 175),
	GradientStart:   Hex("#88c0d0"),
	GradientEnd:     Hex("#81a1c1"),
}

// MatrixNeon is the signature obsidian-and-emerald cyberpunk theme.
var MatrixNeon = Theme{
	Name:            "Matrix Neon",
	IsDark:          true,
	BorderPreset:    BorderRounded,
	Canvas:          Hex("#070b0a"),
	Surface:         Hex("#0c1311"),
	SurfaceElevated: Hex("#121e1b"),
	SurfaceOverlay:  Hex("#0f1917"),
	SurfaceHover:    Hex("#172823"),
	SurfaceActive:   Hex("#1e362f"),
	Border:          Hex("#1f4036"),
	BorderSubtle:    Hex("#142923"),
	BorderFocused:   Hex("#00f5a0"),
	TextPrimary:     Hex("#d9fff2"),
	TextSecondary:   Hex("#8ecbb8"),
	TextMuted:       Hex("#477366"),
	TextInverse:     Hex("#050a08"),
	Accent:          Hex("#00f5a0"),
	AccentHover:     Hex("#3bffb8"),
	AccentSubtle:    Hex("#0d3629"),
	Secondary:       Hex("#00d9f5"),
	Success:         Hex("#00f5a0"),
	SuccessSubtle:   Hex("#0c3326"),
	Warning:         Hex("#f5c400"),
	WarningSubtle:   Hex("#362e0c"),
	Danger:          Hex("#ff4d6d"),
	DangerSubtle:    Hex("#3d141d"),
	Info:            Hex("#00d9f5"),
	InfoSubtle:      Hex("#0b2f38"),
	SelectionBG:     Hex("#144536"),
	SelectionFG:     Hex("#d9fff2"),
	Shadow:          RGBA(0, 4, 3, 185),
	Backdrop:        RGBA(3, 8, 6, 190),
	GradientStart:   Hex("#00f5a0"),
	GradientEnd:     Hex("#00d9f5"),
}

// GitHubLight is a clean, high-contrast light theme for bright terminals.
var GitHubLight = Theme{
	Name:            "GitHub Light",
	IsDark:          false,
	BorderPreset:    BorderRounded,
	Canvas:          Hex("#f6f8fa"),
	Surface:         Hex("#ffffff"),
	SurfaceElevated: Hex("#f0f3f6"),
	SurfaceOverlay:  Hex("#ffffff"),
	SurfaceHover:    Hex("#eaeef2"),
	SurfaceActive:   Hex("#dce3ea"),
	Border:          Hex("#d0d7de"),
	BorderSubtle:    Hex("#e5e9ee"),
	BorderFocused:   Hex("#0969da"),
	TextPrimary:     Hex("#1f2328"),
	TextSecondary:   Hex("#424a53"),
	TextMuted:       Hex("#6e7781"),
	TextInverse:     Hex("#ffffff"),
	Accent:          Hex("#0969da"),
	AccentHover:     Hex("#0550ae"),
	AccentSubtle:    Hex("#ddf4ff"),
	Secondary:       Hex("#8250df"),
	Success:         Hex("#1a7f37"),
	SuccessSubtle:   Hex("#dafbe1"),
	Warning:         Hex("#9a6700"),
	WarningSubtle:   Hex("#fff8c5"),
	Danger:          Hex("#cf222e"),
	DangerSubtle:    Hex("#ffebe9"),
	Info:            Hex("#0969da"),
	InfoSubtle:      Hex("#ddf4ff"),
	SelectionBG:     Hex("#b6e3ff"),
	SelectionFG:     Hex("#1f2328"),
	Shadow:          RGBA(31, 35, 40, 60),
	Backdrop:        RGBA(31, 35, 40, 110),
	GradientStart:   Hex("#0969da"),
	GradientEnd:     Hex("#8250df"),
}

var builtinThemes = []*Theme{
	&TokyoNight,
	&CatppuccinMocha,
	&RosePine,
	&Nord,
	&MatrixNeon,
	&GitHubLight,
}

// AllThemes returns all curated built-in themes.
func AllThemes() []*Theme {
	out := make([]*Theme, len(builtinThemes))
	copy(out, builtinThemes)
	return out
}

func normalizeThemeName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if r == ' ' || r == '-' || r == '_' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ThemeByName finds a built-in theme ignoring case, spaces, dashes, and underscores,
// defaulting to [TokyoNight] if unmatched.
func ThemeByName(name string) *Theme {
	needle := normalizeThemeName(name)
	for _, t := range builtinThemes {
		if normalizeThemeName(t.Name) == needle {
			return t
		}
	}
	return &TokyoNight
}

// NextTheme returns the built-in theme following cur (wrapping around to [TokyoNight]).
func NextTheme(cur *Theme) *Theme {
	if len(builtinThemes) == 0 {
		return &TokyoNight
	}
	for i, t := range builtinThemes {
		if cur != nil && (t == cur || normalizeThemeName(t.Name) == normalizeThemeName(cur.Name)) {
			return builtinThemes[(i+1)%len(builtinThemes)]
		}
	}
	return builtinThemes[0]
}
