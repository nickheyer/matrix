package neo_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func TestCoverageIconsPressedSourcesAndDivider(t *testing.T) {
	names := []neo.IconName{
		neo.IconSun, neo.IconMoon, neo.IconTheme, neo.IconClose, neo.IconClear,
		neo.IconConfirm, neo.IconCancel, neo.IconAdd, neo.IconMinus, neo.IconArrowLeft,
		neo.IconArrowRight, neo.IconArrowUp, neo.IconArrowDown, neo.IconDoubleChevronLeft,
		neo.IconDoubleChevronRight, neo.IconChevronDown, neo.IconChevronRight,
		neo.IconSearch, neo.IconWatch, neo.IconWatchOff, neo.IconRefresh, neo.IconRestore,
		neo.IconCog, neo.IconPaint, neo.IconPencil, neo.IconInfo, neo.IconSuccess,
		neo.IconWarning, neo.IconError, neo.IconCheckboxChecked, neo.IconCheckboxEmpty,
		neo.IconCheckboxMixed, neo.IconRadioChecked, neo.IconRadioEmpty,
		neo.IconSwitchOn, neo.IconSwitchOff, neo.IconCube, neo.IconWave, "custom",
	}
	for _, n := range names {
		if neo.IconGlyph(n) == "" {
			t.Fatalf("empty IconGlyph for %q", n)
		}
	}
	if neo.SpinnerGlyph(-1) == "" || neo.SpinnerGlyph(100) == "" {
		t.Fatal("SpinnerGlyph failed on negative/large tick")
	}

	pal := neo.DefaultDarkPalette()
	buf := term.NewBuffer(30, 12)
	buf.Clear(pal.BG.ToStyleColor())
	for _, src := range []neo.LightSource{neo.SourceTopLeft, neo.SourceTopRight, neo.SourceBottomRight, neo.SourceBottomLeft} {
		neo.PaintSurface(buf, term.Rect{X: 1, Y: 1, W: 12, H: 5}, neo.SurfaceVisual{
			Elevation: -3,
			Pressed:   true,
			Shadow:    true,
			Color:     neo.ColorPrimary,
		}, pal, src)
		neo.PaintSurface(buf, term.Rect{X: 14, Y: 1, W: 12, H: 5}, neo.SurfaceVisual{
			Elevation: 5,
			Convex:    true,
			Shadow:    true,
			Rounded:   neo.RadiusNone,
		}, pal, src)
	}
	neo.PaintSurface(buf, term.Rect{X: 1, Y: 7, W: 12, H: 4}, neo.SurfaceVisual{
		Elevation:  2,
		Borderless: true,
		Tinted:     true,
		Glass:      true,
	}, pal, neo.SourceTopLeft)

	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			matrix.Row(
				matrix.HostProps{Style: style.Style{Height: style.Cells(4), Gap: 1, Padding: style.Pad(1)}},
				neo.Divider(neo.DividerProps{Vertical: true, Elevation: -4}),
				neo.Divider(neo.DividerProps{Vertical: true, Flat: true, Glass: true}),
				neo.Divider(neo.DividerProps{Vertical: true, Skeleton: true}),
				neo.Icon(neo.IconSuccess, neo.Green.ToStyleColor()),
				neo.CheckboxButton(neo.CheckboxButtonProps{Indeterminate: true, Label: "Mixed"}),
				neo.Checkbox(neo.CheckboxProps{Indeterminate: true, Error: "Err", Label: "Ind"}),
				neo.Checkbox(neo.CheckboxProps{Message: "Hint", Label: "Msg"}),
				neo.Ellipsis(neo.EllipsisProps{Text: "Line one\nLine two\nLine three", MaxLines: 2, Width: style.Cells(16)}),
			),
		)
	}
	h, err := harness.New(app, 80, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if !h.Contains("Mixed") || !h.Contains("Err") || !h.Contains("Hint") {
		t.Fatalf("missing expected coverage view:\n%s", h.ScreenText())
	}
}
