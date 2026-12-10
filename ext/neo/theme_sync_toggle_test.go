package neo_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/matrixtest"
)

// SyncRuntimeTheme can be switched on and off on a mounted ThemeProvider: the provider runs
// the same hooks either way, and switching it on pushes the palette to the runtime at once.
func TestThemeProviderSyncRuntimeThemeToggles(t *testing.T) {
	var setSync func(bool)
	var renderErr error
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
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

// A synced provider pushes every palette change to the runtime, including one that comes
// from a changed seed color (the accent) while mode, background and text stay the same.
func TestThemeProviderSyncRuntimeThemeFollowsSeedColors(t *testing.T) {
	saved := neo.Blue
	t.Cleanup(func() { neo.Blue = saved })

	var bump func(func(int) int)
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		n, set := matrix.UseStateFunc(c, 0)
		bump = set
		_ = n
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight, SyncRuntimeTheme: true},
			matrix.Text("body"))
	}, 30, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	first := h.Engine().Theme()
	if first == nil || first.Name != "Neo Light" {
		t.Fatalf("test setup: runtime theme %v, want Neo Light", first)
	}
	neo.Blue = neo.OKLCH(0.6, 0.2, 30)
	want := neo.BuildPalette(neo.PaletteOptions{Mode: neo.ModeLight}).ToMatrixTheme().Accent
	if want == first.Accent {
		t.Fatalf("test setup: the new seed does not change the accent")
	}
	bump(func(v int) int { return v + 1 })
	h.Flush()
	if got := h.Engine().Theme().Accent; got != want {
		t.Fatalf("runtime accent after the seed changed = %v, want %v", got, want)
	}
}
