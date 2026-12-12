package matrix_test

import (
	"reflect"
	"slices"
	"testing"

	ui "github.com/nickheyer/matrix"
)

func TestAllThemesListsTheBuiltInThemesInCycleOrder(t *testing.T) {
	if got := ui.AllThemes(); !slices.Equal(got, themeCycle) {
		t.Fatalf("AllThemes() = %v, want %v", themeNames(got), themeNames(themeCycle))
	}
}

func TestAllThemesReturnsASliceTheCallerMayChange(t *testing.T) {
	all := ui.AllThemes()
	slices.Reverse(all)
	all[0] = nil
	if got := ui.AllThemes(); !slices.Equal(got, themeCycle) {
		t.Fatalf("after changing a returned slice AllThemes() = %v, want %v", themeNames(got), themeNames(themeCycle))
	}
}

func TestBuiltInThemesDefineEveryColor(t *testing.T) {
	for _, th := range themeCycle {
		v := reflect.ValueOf(*th)
		for i := range v.NumField() {
			c, isColor := v.Field(i).Interface().(ui.Color)
			if !isColor {
				continue
			}
			field := v.Type().Field(i).Name
			// Shadows and backdrops are laid over other content; every other color is a final one.
			overlay := field == "Shadow" || field == "Backdrop"
			switch {
			case !c.IsSet():
				t.Errorf("%s: %s is not set", th.Name, field)
			case overlay && c.IsOpaque():
				t.Errorf("%s: %s is opaque (%v), want a translucent overlay color", th.Name, field, c)
			case !overlay && !c.IsOpaque():
				t.Errorf("%s: %s is translucent (%v)", th.Name, field, c)
			}
		}
	}
}

func TestBuiltInThemesAreReadableAndLabelledDarkOrLight(t *testing.T) {
	names := map[string]bool{}
	for _, th := range themeCycle {
		if th.Name == "" || names[th.Name] {
			t.Errorf("theme name %q is empty or used twice", th.Name)
		}
		names[th.Name] = true
		if dark := th.Canvas.Luminance() < 0.5; th.IsDark != dark {
			t.Errorf("%s: IsDark=%v but its canvas %v has luminance %.2f", th.Name, th.IsDark, th.Canvas, th.Canvas.Luminance())
		}
		// 4.5:1 is the WCAG AA minimum for body text.
		if ratio := th.TextPrimary.ContrastRatio(th.Canvas); ratio < 4.5 {
			t.Errorf("%s: primary text on the canvas has contrast %.2f:1, want at least 4.5:1", th.Name, ratio)
		}
	}
}

func TestThemeByNameIgnoresCaseSpacesDashesAndUnderscores(t *testing.T) {
	cases := []struct {
		name string
		want *ui.Theme
	}{
		{"Tokyo Night", &ui.TokyoNight},
		{"TOKYO_NIGHT", &ui.TokyoNight},
		{"tokyonight", &ui.TokyoNight},
		{"catppuccin-mocha", &ui.CatppuccinMocha},
		{"  Rose   Pine  ", &ui.RosePine},
		{"n-o_r d", &ui.Nord},
		{"matrix_Neon", &ui.MatrixNeon},
		{"GitHub-Light", &ui.GitHubLight},
	}
	for _, tc := range cases {
		if got := ui.ThemeByName(tc.name); got != tc.want {
			t.Errorf("ThemeByName(%q) = %s, want %s", tc.name, got.Name, tc.want.Name)
		}
	}
}

func TestThemeByNameFallsBackToTokyoNight(t *testing.T) {
	for _, name := range []string{"", "   ", "nonexistent", "tokyo", "tokyo night 2", "tokyo.night"} {
		if got := ui.ThemeByName(name); got != &ui.TokyoNight {
			t.Errorf("ThemeByName(%q) = %s, want the Tokyo Night fallback", name, got.Name)
		}
	}
}

func TestNextThemeCyclesThroughEveryThemeAndWraps(t *testing.T) {
	cur := &ui.TokyoNight
	var visited []*ui.Theme
	for range len(themeCycle) + 1 {
		visited = append(visited, cur)
		cur = ui.NextTheme(cur)
	}
	if want := append(slices.Clone(themeCycle), &ui.TokyoNight); !slices.Equal(visited, want) {
		t.Fatalf("NextTheme visited %v, want %v", themeNames(visited), themeNames(want))
	}
}

func TestNextThemeOfAnUnknownThemeIsTheFirstTheme(t *testing.T) {
	for name, cur := range map[string]*ui.Theme{
		"nil":            nil,
		"a custom theme": {Name: "Solarized"},
		"an unnamed one": {},
	} {
		if got := ui.NextTheme(cur); got != &ui.TokyoNight {
			t.Errorf("NextTheme(%s) = %s, want Tokyo Night", name, got.Name)
		}
	}
}

func TestNextThemeContinuesFromAThemeWithABuiltInName(t *testing.T) {
	derived := ui.Nord
	derived.Accent = ui.RGB(255, 0, 255)
	if got := ui.NextTheme(&derived); got != &ui.MatrixNeon {
		t.Errorf("NextTheme(a modified copy of Nord) = %s, want Matrix Neon", got.Name)
	}
	if got := ui.NextTheme(&ui.Theme{Name: "github_LIGHT"}); got != &ui.TokyoNight {
		t.Errorf("NextTheme(a theme named github_LIGHT) = %s, want the wrap-around to Tokyo Night", got.Name)
	}
}

func TestThemeContextDefaultsToTokyoNight(t *testing.T) {
	if got := ui.ThemeContext.DefaultValue(); got != &ui.TokyoNight {
		t.Fatalf("ThemeContext's default is %s, want Tokyo Night", got.Name)
	}
}

func themeNames(themes []*ui.Theme) []string {
	names := make([]string, len(themes))
	for i, th := range themes {
		names[i] = "<nil>"
		if th != nil {
			names[i] = th.Name
		}
	}
	return names
}

var themeCycle = []*ui.Theme{&ui.TokyoNight, &ui.CatppuccinMocha, &ui.RosePine, &ui.Nord, &ui.MatrixNeon, &ui.GitHubLight}
