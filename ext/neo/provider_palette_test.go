package neo

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"slices"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/matrixtest"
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
	h, err := matrixtest.New(app, 30, 3)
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

func TestThemePaletteMemoRebuildsOnlyOnInputChange(t *testing.T) {
	var memo themePaletteMemo
	slate := DefaultDarkPresets[1].Background
	warm := DefaultLightPresets[1].Background
	grey := OKLCH(0.5, 0, 0)
	greyNeg := grey
	greyNeg.H = math.Copysign(0, -1)
	savedGrey := Grey
	defer func() { Grey = savedGrey }()

	makeInput := func(opts PaletteOptions) themePaletteInputs {
		in := themePaletteInputs{mode: opts.Mode, intensity: math.Float64bits(opts.ShadowIntensity), seeds: seedColorBits()}
		if opts.Background != nil {
			in.hasBG, in.bg = true, colorBits(*opts.Background)
		}
		if opts.Text != nil {
			in.hasText, in.text = true, colorBits(*opts.Text)
		}
		return in
	}

	ptr := func(c OKLCHColor) *OKLCHColor { return &c }
	steps := []struct {
		name     string
		opts     PaletteOptions
		mutate   func()
		rebuilds bool
	}{
		{"initial mount", PaletteOptions{Mode: ModeLight, ShadowIntensity: DefaultShadowIntensity}, nil, true},
		{"identical inputs", PaletteOptions{Mode: ModeLight, ShadowIntensity: DefaultShadowIntensity}, nil, false},
		{"mode changed", PaletteOptions{Mode: ModeDark, ShadowIntensity: DefaultShadowIntensity}, nil, true},
		{"bg changed", PaletteOptions{Mode: ModeDark, Background: ptr(slate), ShadowIntensity: DefaultShadowIntensity}, nil, true},
		{"equal bg rebuilt", PaletteOptions{Mode: ModeDark, Background: ptr(slate), ShadowIntensity: DefaultShadowIntensity}, nil, false},
		{"text changed", PaletteOptions{Mode: ModeDark, Background: ptr(slate), Text: ptr(warm), ShadowIntensity: DefaultShadowIntensity}, nil, true},
		{"intensity changed", PaletteOptions{Mode: ModeDark, Background: ptr(slate), Text: ptr(warm), ShadowIntensity: 0.1}, nil, true},
		{"grey set", PaletteOptions{Mode: ModeDark, Background: ptr(grey), ShadowIntensity: DefaultShadowIntensity}, nil, true},
		{"grey hue as -0", PaletteOptions{Mode: ModeDark, Background: ptr(greyNeg), ShadowIntensity: DefaultShadowIntensity}, nil, true},
		{"seed color reassigned", PaletteOptions{Mode: ModeDark, Background: ptr(greyNeg), ShadowIntensity: DefaultShadowIntensity}, func() { Grey = OKLCH(0.25, 0.01, 250) }, true},
		{"same mutated seed", PaletteOptions{Mode: ModeDark, Background: ptr(greyNeg), ShadowIntensity: DefaultShadowIntensity}, nil, false},
		{"seed color restored", PaletteOptions{Mode: ModeDark, Background: ptr(greyNeg), ShadowIntensity: DefaultShadowIntensity}, func() { Grey = savedGrey }, true},
	}

	for _, s := range steps {
		if s.mutate != nil {
			s.mutate()
		}
		pal, rebuilt := memo.resolve(makeInput(s.opts), s.opts)
		if rebuilt != s.rebuilds {
			t.Errorf("%s: rebuilt=%v, want %v", s.name, rebuilt, s.rebuilds)
		}
		if want := BuildPalette(s.opts); pal != want {
			t.Errorf("%s: palette does not match BuildPalette(opts)", s.name)
		}
	}
}

// seedColors names every package color variable, which seedColorBits must cover.
func seedColors() map[string]*OKLCHColor {
	return map[string]*OKLCHColor{
		"White": &White, "WhiteSoft": &WhiteSoft, "Black": &Black, "Transparent": &Transparent,
		"Grey": &Grey, "GreyDark": &GreyDark, "GreyLight": &GreyLight,
		"Blue": &Blue, "BlueDark": &BlueDark, "Purple": &Purple, "PurpleLight": &PurpleLight,
		"Red": &Red, "RedLight": &RedLight, "Orange": &Orange, "OrangeLight": &OrangeLight,
		"Green": &Green, "GreenLight": &GreenLight,
	}
}

// Every package color variable is part of the inputs a provider's palette is rebuilt on: the
// variables declared in tokens.go are exactly the ones listed, and reassigning any one of
// them changes seedColorBits.
func TestThemePaletteInputsCoverEveryPackageColor(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "tokens.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var declared []string
	for _, d := range f.Decls {
		if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.VAR {
			for _, s := range g.Specs {
				for _, n := range s.(*ast.ValueSpec).Names {
					declared = append(declared, n.Name)
				}
			}
		}
	}
	seeds := seedColors()
	listed := make([]string, 0, len(seeds))
	for name := range seeds {
		listed = append(listed, name)
	}
	slices.Sort(declared)
	slices.Sort(listed)
	if !slices.Equal(declared, listed) {
		t.Fatalf("tokens.go declares %v, the palette inputs list %v", declared, listed)
	}
	base := seedColorBits()
	for name, v := range seeds {
		saved := *v
		*v = OKLCHA(0.123, 0.045, 67, 0.89)
		changed := seedColorBits() != base
		*v = saved
		if !changed {
			t.Errorf("reassigning %s does not change the palette inputs", name)
		}
	}
}

func editedThemeIsland(c *matrix.Ctx, edit func(*Palette)) matrix.Node {
	th := UseTheme(c)
	edit(&th.Palette)
	return matrix.Provider(ThemeContext, th, matrix.Col(matrix.HostProps{},
		Text(TextProps{Content: "edited"}),
		Surface(SurfaceProps{Elevation: 2, Width: style.Cells(8), Height: style.Cells(4), TestID: "edited-surface"}),
	))
}

// A component that edits the palette of the handle it reads and provides the edited handle
// to its subtree sees the edit take effect in that same render, on text and on surfaces,
// while the provider's own palette, used outside that subtree, stays as built.
func TestEditedThemeHandleTakesEffectInTheSameRender(t *testing.T) {
	fg, bg := OKLCH(0.55, 0.2, 30), OKLCH(0.8, 0.06, 200)
	var setTick func(int)
	app := func(c *matrix.Ctx) matrix.Node {
		tick, st := matrix.UseState(c, 0)
		setTick = st
		return ThemeProvider(ThemeProviderProps{InitialMode: ModeLight}, matrix.Col(matrix.HostProps{},
			matrix.FC(editedThemeIsland, func(p *Palette) { p.FG, p.BG = fg, bg }),
			Text(TextProps{Content: fmt.Sprintf("plain %d", tick)}),
		))
	}
	h, err := matrixtest.New(app, 30, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	base := DefaultLightPalette()
	for tick := range 3 {
		if tick > 0 {
			setTick(tick)
			h.Flush()
		}
		edited, plain := h.FindByText("edited"), h.FindByText(fmt.Sprintf("plain %d", tick))
		surf := h.FindByTestID("edited-surface")
		if edited == nil || plain == nil || surf == nil {
			t.Fatalf("render %d is missing a node:\n%s", tick, h.ScreenText())
		}
		if got := h.CellAt(edited.Rect.X, edited.Rect.Y).FG; got != fg.ToStyleColor() {
			t.Errorf("render %d: text under the edited handle has FG %v, want %v", tick, got, fg.ToStyleColor())
		}
		if got := h.CellAt(surf.Rect.X+surf.Rect.W/2, surf.Rect.Y+surf.Rect.H/2).BG; got != bg.ToStyleColor() {
			t.Errorf("render %d: surface under the edited handle has BG %v, want %v", tick, got, bg.ToStyleColor())
		}
		if got := h.CellAt(plain.Rect.X, plain.Rect.Y).FG; got != base.FG.ToStyleColor() {
			t.Errorf("render %d: text outside the edited subtree has FG %v, want the provider's %v", tick, got, base.FG.ToStyleColor())
		}
	}
}
