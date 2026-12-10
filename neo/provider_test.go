package neo_test

import (
	"fmt"
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/neo"
	"github.com/nickheyer/matrix/style"
)

func TestThemeProviderOpaqueLightAndControls(t *testing.T) {
	var seenMatDark bool
	var seenMode neo.Mode
	var seenSrc neo.LightSource
	var seenTrans neo.Transition

	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{
				InitialMode:        neo.ModeLight,
				InitialSource:      neo.SourceTopLeft,
				SyncRuntimeTheme:   true,
				TestID:             "provider-root",
				OnModeChange:       func(m neo.Mode) { seenMode = m },
				OnSourceChange:     func(s neo.LightSource) { seenSrc = s },
				OnTransitionChange: func(tr neo.Transition) { seenTrans = tr },
			},
			matrix.FC0(func(c *matrix.Ctx) matrix.Node {
				th := neo.UseTheme(c)
				mt := matrix.UseTheme(c)
				seenMatDark = mt.IsDark
				return matrix.Col(
					matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.Pad(1)}},
					matrix.Text(fmt.Sprintf("state:%s:%s:%s", th.Mode, th.Source, th.Transition)),
					neo.ThemeSelectors(neo.ThemeSelectorsProps{
						ShowTransition: true,
						TestID:         "sel",
					}),
					neo.ThemePicker(neo.ThemePickerProps{
						IncludeSource: true,
						TestID:        "picker",
					}),
					neo.Card(neo.CardProps{
						Title:  "GlassLight",
						Glass:  true,
						Width:  style.Cells(22),
						Height: style.Cells(5),
						TestID: "glass-card",
					}, matrix.Text("Inside")),
				)
			}),
		)
	}

	h, err := harness.New(app, 70, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Verify opaque light background at edge cell so BlendOver never blends over dark RGB!
	corner := h.CellAt(69, 19)
	if !corner.BG.IsOpaque() || corner.BG.Luminance() < 0.7 {
		t.Fatalf("expected bright opaque light-mode background on provider root, got %+v (lum %.3f)", corner.BG, corner.BG.Luminance())
	}
	if seenMatDark {
		t.Fatal("expected matrix.ThemeContext bridged to light mode")
	}
	if !h.Contains("state:light:top-left:neo-circle") {
		t.Fatalf("unexpected initial theme state:\n%s", h.ScreenText())
	}

	// Glass card in Light mode must stay light (never fall back to dark (18,20,28)).
	gc := h.FindByTestID("glass-card")
	if gc == nil {
		t.Fatal("missing glass-card")
	}
	glassInterior := h.CellAt(gc.Rect.X+3, gc.Rect.Y+2)
	if glassInterior.BG.Luminance() < 0.7 {
		t.Fatalf("glass surface in light mode blended over dark fallback: %+v (lum %.3f)", glassInterior.BG, glassInterior.BG.Luminance())
	}

	// Cycle light source via SourceSelector.
	if !h.ClickTestID("sel-source") {
		t.Fatal("missing sel-source")
	}
	if seenSrc != neo.SourceTopRight || !h.Contains("top-right") {
		t.Fatalf("expected SourceTopRight after click, got %v:\n%s", seenSrc, h.ScreenText())
	}

	// Cycle transition via TransitionSelector.
	if !h.ClickTestID("sel-transition") {
		t.Fatal("missing sel-transition")
	}
	if seenTrans != neo.TransitionNone {
		t.Fatalf("expected TransitionNone after wrap from Circle, got %v", seenTrans)
	}

	// Apply a custom preset via ThemePicker, then Reset.
	if !h.ClickTestID("picker-preset-Warm") {
		t.Fatal("missing picker-preset-Warm")
	}
	if !h.ClickTestID("picker-reset") {
		t.Fatal("missing picker-reset")
	}
	if !h.ClickTestID("picker-source") {
		t.Fatal("missing picker-source")
	}

	// Toggle Light -> Dark via ThemeSelector.
	if !h.ClickTestID("sel-theme") {
		t.Fatal("missing sel-theme")
	}
	if seenMode != neo.ModeDark || !seenMatDark || !h.Contains("state:dark:") {
		t.Fatalf("expected dark mode after ThemeSelector click, seenMode=%v matDark=%v\n%s", seenMode, seenMatDark, h.ScreenText())
	}
	darkCorner := h.CellAt(69, 19)
	if darkCorner.BG.Luminance() > 0.3 {
		t.Fatalf("expected dark opaque background after toggle, got lum %.3f", darkCorner.BG.Luminance())
	}
}

// Overrides are kept per mode, and the handle acts on the mode just set: switching to dark and
// picking a dark background in the same handler stores the background for dark mode.
func TestThemeHandleOverrideFollowsModeSetInSameHandler(t *testing.T) {
	var th neo.ThemeHandle
	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight}, matrix.FC0(func(c *matrix.Ctx) matrix.Node {
			th = neo.UseTheme(c)
			return matrix.Text("x")
		}))
	}
	h, err := harness.New(app, 20, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	slate := neo.DefaultDarkPresets[1].Background
	th.SetMode(neo.ModeDark)
	th.SetBackground(&slate)
	h.Flush()
	if th.Mode != neo.ModeDark || th.Palette.BG != slate {
		t.Fatalf("dark mode background = %v, want the preset %v", th.Palette.BG, slate)
	}
	th.ToggleMode()
	th.ToggleMode()
	h.Flush()
	if th.Mode != neo.ModeDark {
		t.Fatalf("two toggles in one handler must return to dark, got %v", th.Mode)
	}
	th.SetMode(neo.ModeLight)
	th.ResetOverrides()
	h.Flush()
	if want := neo.DefaultLightPalette().BG; th.Palette.BG != want {
		t.Fatalf("light mode background = %v, want the light default %v", th.Palette.BG, want)
	}
	th.SetMode(neo.ModeDark)
	h.Flush()
	if th.Palette.BG != slate {
		t.Fatalf("resetting light mode cleared the dark preset: %v", th.Palette.BG)
	}
}

// SyncRuntimeTheme can be switched on and off on a mounted ThemeProvider: the provider runs
// the same hooks either way, and switching it on pushes the palette to the runtime at once.
func TestThemeProviderSyncRuntimeThemeToggles(t *testing.T) {
	var setSync func(bool)
	var renderErr error
	h, err := harness.New(func(c *matrix.Ctx) matrix.Node {
		sync, set := matrix.UseState(c, false)
		setSync = set
		return matrix.ErrorBoundary(matrix.ErrorBoundaryProps{
			Fallback: func(err error, _ string, _ func()) matrix.Node {
				renderErr = err
				return matrix.Text("render failed")
			},
		}, neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeDark, SyncRuntimeTheme: sync},
			matrix.Text("body")))
	}, 30, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	before := h.Engine().Theme()
	if before != nil && before.Name == "Neo Dark" {
		t.Fatalf("test setup: the runtime theme is Neo Dark before any sync")
	}
	for i, on := range []bool{true, false, true} {
		setSync(on)
		h.Flush()
		if renderErr != nil {
			t.Fatalf("step %d (SyncRuntimeTheme=%v): %v", i, on, renderErr)
		}
		if !h.Contains("body") {
			t.Fatalf("step %d (SyncRuntimeTheme=%v): provider content missing:\n%s", i, on, h.ScreenText())
		}
		if on {
			if got := h.Engine().Theme(); got == nil || got.Name != "Neo Dark" {
				t.Fatalf("step %d: switching SyncRuntimeTheme on did not push the palette, runtime theme %v", i, got)
			}
		}
	}
}
