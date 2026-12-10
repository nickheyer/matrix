package neo

import (
	"fmt"
	"math"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
)

// paletteProbeProps feeds paletteProbe: the handle it saw and how often it rendered are
// written through the pointers.
type paletteProbeProps struct {
	tick    int
	th      *ThemeHandle
	renders *int
}

func paletteProbe(c *matrix.Ctx, p paletteProbeProps) matrix.Node {
	*p.th = UseTheme(c)
	*p.renders++
	return matrix.Text(fmt.Sprintf("tick %d", p.tick))
}

// TestThemeProviderFollowsInputChanges verifies end-to-end ThemeProvider updates across mode,
// overrides, controlled props, and package seed colors, and TestThemePaletteMemoRebuildsOnlyOnInputChange
// verifies that themePaletteMemo rebuilds only when something BuildPalette reads changes.
func TestThemeProviderFollowsInputChanges(t *testing.T) {
	var (
		th       ThemeHandle
		renders  int
		setTick  func(int)
		setProps func(ThemeProviderProps)
	)
	app := func(c *matrix.Ctx) matrix.Node {
		tick, st := matrix.UseState(c, 0)
		props, sp := matrix.UseState(c, ThemeProviderProps{InitialMode: ModeLight})
		setTick, setProps = st, sp
		return ThemeProvider(props, matrix.FC(paletteProbe, paletteProbeProps{tick: tick, th: &th, renders: &renders}))
	}
	h, err := harness.New(app, 30, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	ptr := func(c OKLCHColor) *OKLCHColor { return &c }
	slate, warm := DefaultDarkPresets[1].Background, DefaultLightPresets[1].Background
	ink, paper := OKLCH(0.85, 0.02, 120), OKLCH(0.3, 0.03, 40)
	grey := OKLCH(0.5, 0, 0)
	greyNeg := grey
	greyNeg.H = math.Copysign(0, -1)
	dark, light := ModeDark, ModeLight
	savedGrey := Grey
	defer func() { Grey = savedGrey }()
	tick := 0
	opts := PaletteOptions{Mode: ModeLight, ShadowIntensity: DefaultShadowIntensity}

	steps := []struct {
		name   string
		change func()
		opts   func()
	}{
		{"re-render", func() { tick++; setTick(tick) }, nil},
		{"second re-render", func() { tick++; setTick(tick) }, nil},
		{"mode set", func() { th.SetMode(ModeDark) }, func() { opts.Mode = ModeDark }},
		{"background override", func() { th.SetBackground(&slate) }, func() { opts.Background = ptr(slate) }},
		{"background override set again to an equal color", func() { th.SetBackground(ptr(slate)) }, nil},
		{"text override", func() { th.SetText(&ink) }, func() { opts.Text = ptr(ink) }},
		{"overrides reset", func() { th.ResetOverrides() }, func() { opts.Background, opts.Text = nil, nil }},
		{"intensity prop", func() { setProps(ThemeProviderProps{ShadowIntensity: 0.1}) }, func() { opts.ShadowIntensity = 0.1 }},
		{"background prop", func() { setProps(ThemeProviderProps{ShadowIntensity: 0.1, Background: ptr(warm)}) }, func() { opts.Background = ptr(warm) }},
		{"text prop", func() { setProps(ThemeProviderProps{ShadowIntensity: 0.1, Background: ptr(warm), Text: ptr(paper)}) }, func() { opts.Text = ptr(paper) }},
		{"controlled mode prop", func() {
			setProps(ThemeProviderProps{ShadowIntensity: 0.1, Background: ptr(warm), Text: ptr(paper), Mode: &light})
		}, func() { opts.Mode = ModeLight }},
		{"props rebuilt with equal values", func() {
			l := ModeLight
			setProps(ThemeProviderProps{ShadowIntensity: 0.1, Background: ptr(warm), Text: ptr(paper), Mode: &l})
		}, nil},
		{"background prop to a grey", func() { setProps(ThemeProviderProps{Background: ptr(grey), Mode: &dark}) }, func() {
			opts = PaletteOptions{Mode: ModeDark, Background: ptr(grey), ShadowIntensity: DefaultShadowIntensity}
		}},
		{"the grey's hue as -0", func() { setProps(ThemeProviderProps{Background: ptr(greyNeg), Mode: &dark}) }, func() { opts.Background = ptr(greyNeg) }},
		{"seed color reassigned", func() { Grey = OKLCH(0.25, 0.01, 250); tick++; setTick(tick) }, nil},
		{"seed color restored", func() { Grey = savedGrey; tick++; setTick(tick) }, nil},
	}
	for _, s := range steps {
		rendersBefore := renders
		s.change()
		h.Flush()
		if renders == rendersBefore {
			t.Fatalf("%s: the provider did not re-render", s.name)
		}
		if s.opts != nil {
			s.opts()
		}
		if want := BuildPalette(opts); th.Palette != want {
			t.Errorf("%s: the handle's palette is not the one its inputs build", s.name)
		}
	}
	if !h.Contains(fmt.Sprintf("tick %d", tick)) {
		t.Fatalf("the last re-render is not on screen:\n%s", h.ScreenText())
	}
}
