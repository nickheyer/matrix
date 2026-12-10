package neo

import "math"

// Seed OKLCH color constants derived verbatim from Neo styles/common/colors.scss.
var (
	// White is pure white: oklch(100% 0 0deg).
	White = OKLCH(1.0, 0, 0)
	// WhiteSoft is the Neo light background surface: oklch(from white calc(l - 0.07) calc(c + 0.009) calc(h + 280)).
	WhiteSoft = OKLCH(0.93, 0.009, 280)
	// Black is pure black: oklch(0% 0 0deg).
	Black = OKLCH(0, 0, 0)
	// Transparent is fully transparent black: oklch(0 0 0 / 0).
	Transparent = OKLCHA(0, 0, 0, 0)
	// Grey is the Neo dark background surface: oklch(0.2768 0 0).
	Grey = OKLCH(0.2768, 0, 0)
	// GreyDark is the Neo light-mode primary text color: oklch(0.3768 0 0).
	GreyDark = OKLCH(0.3768, 0, 0)
	// GreyLight is the muted grey accent: oklch(0.4768 0 0).
	GreyLight = OKLCH(0.4768, 0, 0)

	// Blue is the light-mode primary semantic accent: oklch(50% 0.302 264.206deg).
	Blue = OKLCH(0.50, 0.302, 264.206)
	// BlueDark is the dark-mode primary semantic accent: Blue + 0.35 lightness.
	BlueDark = Blue.DeltaL(0.35)
	// Purple is the light-mode secondary semantic accent: oklch(50% 0.302 304.206deg).
	Purple = OKLCH(0.50, 0.302, 304.206)
	// PurpleLight is the dark-mode secondary semantic accent: Purple + 0.35 lightness.
	PurpleLight = Purple.DeltaL(0.35)
	// Red is the light-mode error semantic accent: oklch(50% 0.302 26.206deg).
	Red = OKLCH(0.50, 0.302, 26.206)
	// RedLight is the dark-mode error semantic accent: Red + 0.35 lightness.
	RedLight = Red.DeltaL(0.35)
	// Orange is the light-mode warning semantic accent: oklch(72% 0.177 65deg).
	Orange = OKLCH(0.72, 0.177, 65)
	// OrangeLight is the dark-mode warning semantic accent: Orange + 0.15 lightness.
	OrangeLight = Orange.DeltaL(0.15)
	// Green is the light-mode success semantic accent: oklch(52% 0.177 142.495deg).
	Green = OKLCH(0.52, 0.177, 142.495)
	// GreenLight is the dark-mode success semantic accent: Green + 0.25 lightness.
	GreenLight = Green.DeltaL(0.25)
)

// DefaultShadowIntensity is the canonical Neo morphonic shadow delta (0.06).
const DefaultShadowIntensity = 0.06

// OpacityDisabled is the reference --neo-opacity-disabled applied to disabled cards and pills.
const OpacityDisabled = 0.8

// colorBits is c as the IEEE bits of its components.
func colorBits(c OKLCHColor) [4]uint64 {
	return [4]uint64{math.Float64bits(c.L), math.Float64bits(c.C), math.Float64bits(c.H), math.Float64bits(c.A)}
}

// seedColorBits is the package color variables above as IEEE bits, so [ThemeProvider]
// detects any reassignment before reusing its memoized palette.
func seedColorBits() [17][4]uint64 {
	return [17][4]uint64{
		colorBits(White), colorBits(WhiteSoft), colorBits(Black), colorBits(Transparent),
		colorBits(Grey), colorBits(GreyDark), colorBits(GreyLight),
		colorBits(Blue), colorBits(BlueDark), colorBits(Purple), colorBits(PurpleLight),
		colorBits(Red), colorBits(RedLight), colorBits(Orange), colorBits(OrangeLight),
		colorBits(Green), colorBits(GreenLight),
	}
}
