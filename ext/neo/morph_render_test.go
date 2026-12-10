package neo_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

func TestRenderModeCycleAndSelector(t *testing.T) {
	rm := neo.RenderAuto
	var order []string
	for range 3 {
		order = append(order, rm.String())
		rm = rm.Next()
	}
	if rm != neo.RenderAuto || strings.Join(order, ",") != "auto,pixels,text" {
		t.Fatalf("RenderMode.Next did not cycle cleanly through auto,pixels,text: got=%v end=%v", order, rm)
	}

	var changed neo.RenderMode
	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{
				InitialMode:        neo.ModeDark,
				InitialRenderMode:  neo.RenderAuto,
				OnRenderModeChange: func(m neo.RenderMode) { changed = m },
			},
			matrix.Col(
				matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.Pad(1)}},
				neo.ThemeSelectors(neo.ThemeSelectorsProps{
					ShowTransition: true,
					ShowRenderMode: true,
					TestID:         "sel",
				}),
				neo.Text(neo.TextProps{Content: "DarkReadable", TestID: "dark-txt"}),
				neo.Text(neo.TextProps{Content: "PrimaryTxt", Color: neo.ColorPrimary, Bold: true}),
				neo.Text(neo.TextProps{Content: "SecondaryTxt", Secondary: true, Dim: true}),
				neo.Text(neo.TextProps{Content: "HighlightTxt", Highlight: true}),
			),
		)
	}

	h, err := matrixtest.New(app, 80, 14)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// neo.Text in dark mode must resolve to a bright explicit FG (never dark default).
	tn := h.FindByTestID("dark-txt")
	if tn == nil {
		t.Fatal("missing dark-txt")
	}
	cell := h.CellAt(tn.Rect.X, tn.Rect.Y)
	if cell.FG.Kind != style.ColorRGB || cell.FG.Luminance() < 0.6 {
		t.Fatalf("expected high-contrast light FG on dark mode neo.Text, got %+v (lum %.3f)", cell.FG, cell.FG.Luminance())
	}

	if !h.ClickTestID("sel-render") {
		t.Fatal("missing sel-render button")
	}
	if changed != neo.RenderPixels || !h.Contains("pixels") {
		t.Fatalf("expected RenderPixels after first RenderModeSelector click, got %v:\n%s", changed, h.ScreenText())
	}
	if !h.ClickTestID("sel-render") {
		t.Fatal("missing sel-render button")
	}
	if changed != neo.RenderText || !h.Contains("text") {
		t.Fatalf("expected RenderText after second RenderModeSelector click, got %v:\n%s", changed, h.ScreenText())
	}
}

func TestPaintSurfacePixelStripsZeroTextOcclusion(t *testing.T) {
	pal := neo.DefaultLightPalette()
	rect := term.Rect{X: 2, Y: 2, W: 18, H: 8}
	// With Shadow: true, perimeter is 2 cells thick on each side -> content rect is inset by 2.
	contentRect := term.Rect{X: rect.X + 2, Y: rect.Y + 2, W: rect.W - 4, H: rect.H - 4}

	for _, tc := range []struct {
		name string
		rm   neo.RenderMode
		caps term.Capabilities
		want term.GraphicsMode
	}{
		{
			name: "kitty",
			rm:   neo.RenderPixels,
			caps: term.Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 10, CellHeightPx: 20},
			want: term.GraphicsKitty,
		},
		{
			name: "sixel",
			rm:   neo.RenderPixels,
			caps: term.Capabilities{ColorProfile: style.ProfileTrueColor, Sixel: true, CellWidthPx: 8, CellHeightPx: 18},
			want: term.GraphicsSixel,
		},
		{
			name: "auto_kitty",
			rm:   neo.RenderAuto,
			caps: term.Capabilities{ColorProfile: style.ProfileTrueColor, KittyGraphics: true, Sixel: true, CellWidthPx: 8, CellHeightPx: 16},
			want: term.GraphicsKitty,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf := term.NewBuffer(26, 14)
			buf.Caps = tc.caps
			buf.Clear(pal.BG.ToStyleColor())

			neo.PaintSurface(buf, rect, neo.SurfaceVisual{
				Elevation:  3,
				Shadow:     true,
				Convex:     true,
				RenderMode: tc.rm,
			}, pal, neo.SourceTopLeft)

			if len(buf.Images) != 4 {
				t.Fatalf("expected 4 perimeter strips (top/bottom/left/right), got %d", len(buf.Images))
			}
			for i, im := range buf.Images {
				if im.Protocol != tc.want {
					t.Fatalf("strip %d protocol = %v, want %v", i, im.Protocol, tc.want)
				}
				if !im.Rect.Intersect(contentRect).Empty() {
					t.Fatalf("strip %d rect %+v overlaps child content rect %+v", i, im.Rect, contentRect)
				}
			}

			// 1-row Pill surface must emit 2 semicircular pixel end-caps outside middle text.
			bufPill := term.NewBuffer(20, 4)
			bufPill.Caps = tc.caps
			bufPill.Clear(pal.BG.ToStyleColor())
			pillRect := term.Rect{X: 2, Y: 1, W: 10, H: 1}
			neo.PaintSurface(bufPill, pillRect, neo.SurfaceVisual{
				Elevation:  1,
				Rounded:    neo.RadiusPill,
				Filled:     true,
				Color:      neo.ColorPrimary,
				RenderMode: tc.rm,
			}, pal, neo.SourceTopLeft)
			if len(bufPill.Images) != 2 {
				t.Fatalf("expected 2 semicircular end-cap strips for 1-row pill, got %d", len(bufPill.Images))
			}
			pillInner := term.Rect{X: pillRect.X + 1, Y: pillRect.Y, W: pillRect.W - 2, H: 1}
			for _, im := range bufPill.Images {
				if !im.Rect.Intersect(pillInner).Empty() {
					t.Fatalf("pill cap %+v overlaps inner text %+v", im.Rect, pillInner)
				}
			}
		})
	}
}

func TestPaintSurfaceCurvedTextCornersAndCapsules(t *testing.T) {
	assertNoLegacySextants := func(t *testing.T, buf *term.Buffer, label string) {
		t.Helper()
		for y := 0; y < buf.Height; y++ {
			for x := 0; x < buf.Width; x++ {
				r := buf.At(x, y).Rune
				if r >= 0x1FB00 && r <= 0x1FBFF {
					t.Fatalf("%s: unexpected Legacy Computing glyph U+%05X at (%d,%d)", label, r, x, y)
				}
			}
		}
	}
	for _, pal := range []neo.Palette{neo.DefaultLightPalette(), neo.DefaultDarkPalette()} {
		for _, src := range []neo.LightSource{neo.SourceTopLeft, neo.SourceTopRight, neo.SourceBottomRight, neo.SourceBottomLeft} {
			// Multi-row elevated card must render curved Bezier corners ╭╮╰╯ aligned to
			// Kitty's measured body midlines (with 1-cell soft ambient halo when Shadow: true).
			buf := term.NewBuffer(26, 12)
			buf.Clear(pal.BG.ToStyleColor())
			rect := term.Rect{X: 2, Y: 1, W: 18, H: 8}
			neo.PaintSurface(buf, rect, neo.SurfaceVisual{
				Elevation:  4,
				Shadow:     true,
				RenderMode: neo.RenderText,
			}, pal, src)
			assertNoLegacySextants(t, buf, "elevated card")
			if buf.At(3, 2).Rune != '╭' || buf.At(18, 2).Rune != '╮' || buf.At(3, 7).Rune != '╰' || buf.At(18, 7).Rune != '╯' {
				t.Fatalf("mode %s src %s: expected curved Bezier corners ╭╮╰╯ on elevated card, got %q %q %q %q",
					pal.Mode, src, buf.At(3, 2).Rune, buf.At(18, 2).Rune, buf.At(3, 7).Rune, buf.At(18, 7).Rune)
			}

			// Flat card uses crisp curved Bezier corners ╭╮╰╯.
			bufFlat := term.NewBuffer(26, 12)
			bufFlat.Clear(pal.BG.ToStyleColor())
			neo.PaintSurface(bufFlat, rect, neo.SurfaceVisual{
				Elevation:  0,
				RenderMode: neo.RenderText,
			}, pal, src)
			if bufFlat.At(2, 1).Rune != '╭' || bufFlat.At(19, 1).Rune != '╮' || bufFlat.At(2, 8).Rune != '╰' || bufFlat.At(19, 8).Rune != '╯' {
				t.Fatalf("mode %s src %s: expected curved Bezier corners ╭╮╰╯ on flat card, got %q %q %q %q",
					pal.Mode, src, bufFlat.At(2, 1).Rune, bufFlat.At(19, 1).Rune, bufFlat.At(2, 8).Rune, bufFlat.At(19, 8).Rune)
			}

			// 3-row inset input renders curved Bezier corners ╭╮╰╯ with clear interior text row.
			bufInput := term.NewBuffer(20, 6)
			bufInput.Clear(pal.BG.ToStyleColor())
			btnRect := term.Rect{X: 2, Y: 1, W: 12, H: 3}
			neo.PaintSurface(bufInput, btnRect, neo.SurfaceVisual{
				Elevation:  -2,
				RenderMode: neo.RenderText,
			}, pal, src)
			assertNoLegacySextants(t, bufInput, "inset input")
			if bufInput.At(2, 1).Rune != '╭' || bufInput.At(13, 1).Rune != '╮' || bufInput.At(2, 3).Rune != '╰' || bufInput.At(13, 3).Rune != '╯' {
				t.Fatalf("mode %s src %s: expected curved Bezier capsule ╭╮╰╯ on inset input, got %q %q %q %q",
					pal.Mode, src, bufInput.At(2, 1).Rune, bufInput.At(13, 1).Rune, bufInput.At(2, 3).Rune, bufInput.At(13, 3).Rune)
			}
			if bufInput.At(5, 2).Rune != ' ' {
				t.Fatalf("mode %s src %s: expected clear interior text cell on 3-row input, got %q",
					pal.Mode, src, bufInput.At(5, 2).Rune)
			}

			// 3-row filled button renders solid 50%..50% block (▗▄▖ / ▐█▌ / ▝▀▘) with zero hollow moat.
			bufBtn := term.NewBuffer(20, 6)
			bufBtn.Clear(pal.BG.ToStyleColor())
			neo.PaintSurface(bufBtn, btnRect, neo.SurfaceVisual{
				Elevation:  3,
				Filled:     true,
				Color:      neo.ColorPrimary,
				RenderMode: neo.RenderText,
			}, pal, src)
			assertNoLegacySextants(t, bufBtn, "filled button")
			if bufBtn.At(2, 1).Rune != '▗' || bufBtn.At(13, 1).Rune != '▖' || bufBtn.At(2, 3).Rune != '▝' || bufBtn.At(13, 3).Rune != '▘' {
				t.Fatalf("mode %s src %s: expected 3-row solid 50%%..50%% corners ▗▖▝▘ on filled button, got %q %q %q %q",
					pal.Mode, src, bufBtn.At(2, 1).Rune, bufBtn.At(13, 1).Rune, bufBtn.At(2, 3).Rune, bufBtn.At(13, 3).Rune)
			}
			if bufBtn.At(5, 1).Rune != '▄' || bufBtn.At(5, 3).Rune != '▀' || bufBtn.At(2, 2).Rune != '▐' || bufBtn.At(13, 2).Rune != '▌' {
				t.Fatalf("mode %s src %s: expected half-block edges ▄▀▐▌ on filled button, got %q %q %q %q",
					pal.Mode, src, bufBtn.At(5, 1).Rune, bufBtn.At(5, 3).Rune, bufBtn.At(2, 2).Rune, bufBtn.At(13, 2).Rune)
			}

			// 3-row tinted/glass buttons render clean curved outlines ╭╮╰╯ on canvas BG with zero floating inner BG moat.
			for _, v := range []neo.SurfaceVisual{
				{Elevation: 2, Tinted: true, Color: neo.ColorSecondary, RenderMode: neo.RenderText},
				{Elevation: 2, Glass: true, RenderMode: neo.RenderText},
				{Elevation: 0, Color: neo.ColorPrimary, RenderMode: neo.RenderText},
			} {
				bufOut := term.NewBuffer(20, 6)
				bufOut.Clear(pal.BG.ToStyleColor())
				neo.PaintSurface(bufOut, btnRect, v, pal, src)
				assertNoLegacySextants(t, bufOut, "outlined button")
				if bufOut.At(2, 1).Rune != '╭' || bufOut.At(13, 1).Rune != '╮' || bufOut.At(2, 3).Rune != '╰' || bufOut.At(13, 3).Rune != '╯' {
					t.Fatalf("mode %s src %s: expected curved outline ╭╮╰╯, got %q %q %q %q",
						pal.Mode, src, bufOut.At(2, 1).Rune, bufOut.At(13, 1).Rune, bufOut.At(2, 3).Rune, bufOut.At(13, 3).Rune)
				}
				if bufOut.At(5, 2).BG != pal.BG.ToStyleColor() {
					t.Fatalf("mode %s src %s: expected zero floating inner BG moat on non-filled outline, got %+v",
						pal.Mode, src, bufOut.At(5, 2).BG)
				}
			}

			// 1-row inline pill must use semicircular caps /.
			bufPill := term.NewBuffer(20, 4)
			bufPill.Clear(pal.BG.ToStyleColor())
			neo.PaintSurface(bufPill, term.Rect{X: 2, Y: 1, W: 10, H: 1}, neo.SurfaceVisual{
				Elevation:  1,
				Filled:     true,
				Color:      neo.ColorPrimary,
				Rounded:    neo.RadiusPill,
				RenderMode: neo.RenderText,
			}, pal, src)
			if bufPill.At(2, 1).Rune != '' || bufPill.At(11, 1).Rune != '' {
				t.Fatalf("mode %s src %s: expected semicircular pill caps / on 1-row pill, got %q/%q",
					pal.Mode, src, bufPill.At(2, 1).Rune, bufPill.At(11, 1).Rune)
			}
		}
	}
}

func TestMorphonicMicroWidgetsPixelAndTextModes(t *testing.T) {
	for _, rm := range []neo.RenderMode{neo.RenderText, neo.RenderPixels} {
		for _, mode := range []neo.Mode{neo.ModeLight, neo.ModeDark} {
			m := mode
			rMode := rm
			app := func(c *matrix.Ctx) matrix.Node {
				return neo.ThemeProvider(
					neo.ThemeProviderProps{
						InitialMode:       m,
						InitialRenderMode: rMode,
					},
					matrix.Col(
						matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.Pad(1)}},
						neo.Divider(neo.DividerProps{Label: "Groove", Elevation: -2}),
						neo.ProgressBar(neo.ProgressBarProps{Value: 60, Buffer: 80, ShowPercent: true}),
						neo.LoadingMatrix(neo.LoadingMatrixProps{Label: "Wave"}),
						matrix.Row(
							matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter}},
							neo.Switch(neo.SwitchProps{Label: "Sw", Checked: true}),
							neo.Checkbox(neo.CheckboxProps{Label: "Cb", Checked: true}),
							neo.Checkbox(neo.CheckboxProps{Label: "Mix", Indeterminate: true}),
							neo.Checkbox(neo.CheckboxProps{Label: "Off", Checked: false}),
							neo.Radio(neo.RadioProps{Label: "Rad", Checked: true}),
							neo.Range(neo.RangeProps{Value: 40, Label: "Rng"}),
						),
					),
				)
			}

			mem := term.NewMemoryTerminal(90, 24)
			if rMode == neo.RenderPixels {
				caps := mem.Capabilities()
				caps.KittyGraphics = true
				caps.CellWidthPx = 10
				caps.CellHeightPx = 20
				mem.SetCapabilities(caps)
			}

			h, err := matrixtest.NewWithOptions(app, 90, 24, matrix.WithTerminal(mem))
			if err != nil {
				t.Fatal(err)
			}
			if rMode == neo.RenderPixels && len(mem.Output()) == 0 {
				t.Fatalf("mode %s rm %s: expected Kitty graphics output", m, rMode)
			}
			if !h.Contains("Groove") || !h.Contains("Sw") || !h.Contains("Cb") || !h.Contains("Rad") {
				t.Fatalf("mode %s rm %s: missing micro-widget labels:\n%s", m, rMode, h.ScreenText())
			}
			h.Close()
		}
	}
}

func TestMorphonicPillAndCornerBadgePixelAndText(t *testing.T) {
	for _, rm := range []neo.RenderMode{neo.RenderText, neo.RenderPixels} {
		for _, mode := range []neo.Mode{neo.ModeLight, neo.ModeDark} {
			m := mode
			rMode := rm
			app := func(c *matrix.Ctx) matrix.Node {
				return neo.ThemeProvider(
					neo.ThemeProviderProps{InitialMode: m, InitialRenderMode: rMode},
					matrix.Row(
						matrix.HostProps{Style: style.Style{Padding: style.Pad(1), Gap: 2}},
						neo.Badge(neo.BadgeProps{Value: "3", Placement: neo.BadgeTopRight, Color: neo.ColorError, TestID: "b-tr"},
							neo.Pill(neo.PillProps{Label: "Inbox", Tinted: true, Color: neo.ColorPrimary, TestID: "inbox-pill"}),
						),
						neo.Badge(neo.BadgeProps{Value: "9+", Placement: neo.BadgeTopLeft, Color: neo.ColorSuccess},
							neo.Pill(neo.PillProps{Label: "Alerts"}),
						),
						neo.Badge(neo.BadgeProps{Value: "2", Placement: neo.BadgeBottomRight, Color: neo.ColorWarning},
							neo.Pill(neo.PillProps{Label: "Tasks"}),
						),
						neo.Badge(neo.BadgeProps{Value: "4", Placement: neo.BadgeBottomLeft, Color: neo.ColorPrimary},
							neo.Pill(neo.PillProps{Label: "Logs"}),
						),
					),
				)
			}

			mem := term.NewMemoryTerminal(80, 10)
			if rMode == neo.RenderPixels {
				caps := mem.Capabilities()
				caps.KittyGraphics = true
				caps.CellWidthPx = 10
				caps.CellHeightPx = 20
				mem.SetCapabilities(caps)
			}

			h, err := matrixtest.NewWithOptions(app, 80, 10, matrix.WithTerminal(mem))
			if err != nil {
				t.Fatal(err)
			}
			pillNode := h.FindByTestID("inbox-pill")
			if pillNode == nil || pillNode.Rect.H != 3 {
				t.Fatalf("mode %s rm %s: expected 3-row morphonic Pill, got %+v", m, rMode, pillNode)
			}
			if !h.Contains("Inbox") || !h.Contains("3") || !h.Contains("9+") {
				t.Fatalf("mode %s rm %s: missing badge/pill labels:\n%s", m, rMode, h.ScreenText())
			}
			if rMode == neo.RenderText {
				// Top-right corner of Inbox pill must keep '╮' intact with '3' notched immediately left of it.
				topRightX := pillNode.Rect.X + pillNode.Rect.W - 1
				topY := pillNode.Rect.Y
				if h.CellAt(topRightX, topY).Rune != '╮' || h.CellAt(topRightX-1, topY).Rune != '3' {
					t.Fatalf("mode %s: expected border-notch '3╮' at (%d,%d), got %q%q",
						m, topRightX-1, topY, h.CellAt(topRightX-1, topY).Rune, h.CellAt(topRightX, topY).Rune)
				}
			}
			if rMode == neo.RenderPixels && len(mem.Output()) == 0 {
				t.Fatalf("mode %s: expected Kitty graphics output for morphonic Pill + Badge", m)
			}
			h.Close()
		}
	}
}

func TestKittyDialogToastAndThemePickerPreserveNativePixelsWithoutHalfBlockCollapse(t *testing.T) {
	dialogOpen := false
	var setDialog func(bool)
	var pushToast func()

	app := func(c *matrix.Ctx) matrix.Node {
		open, setOpen := matrix.UseState(c, dialogOpen)
		setDialog = setOpen
		return neo.ThemeProvider(
			neo.ThemeProviderProps{
				InitialMode:       neo.ModeLight,
				InitialRenderMode: neo.RenderPixels,
				SyncRuntimeTheme:  true,
			},
			neo.NotificationProvider(
				neo.NotificationProviderProps{Placement: neo.PlacementBottomEnd},
				matrix.FC0(func(c *matrix.Ctx) matrix.Node {
					notifs := neo.UseNotifications(c)
					pushToast = func() { notifs.Success("Morphonic", "Toast active") }
					return matrix.Col(
						matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.Pad(1), Gap: 1}},
						neo.ThemePicker(neo.ThemePickerProps{TestID: "picker"}),
						matrix.Row(
							matrix.HostProps{Style: style.Style{Gap: 1, Width: style.Pct(100)}},
							neo.Card(neo.CardProps{Title: "Raised +3", Elevation: 3, Shadow: true, FlexGrow: 1},
								neo.Text(neo.TextProps{Content: "Card body"})),
							neo.Card(neo.CardProps{Title: "Glass +2", Elevation: 2, Glass: true, Shadow: true, FlexGrow: 1},
								neo.Text(neo.TextProps{Content: "Specular"})),
						),
						matrix.Row(
							matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter}},
							neo.Button(neo.ButtonProps{Label: "Notify", Filled: true, Color: neo.ColorPrimary, TestID: "btn-notify"}),
							neo.Badge(neo.BadgeProps{Value: "3", Color: neo.ColorError},
								neo.Pill(neo.PillProps{Label: "Inbox", Tinted: true, Color: neo.ColorPrimary}),
							),
							neo.LoadingMatrix(neo.LoadingMatrixProps{Label: "Matrix", TestID: "loader"}),
							matrix.Box(matrix.HostProps{Style: style.Style{FlexGrow: 1}},
								neo.ProgressBar(neo.ProgressBarProps{Value: 58, Buffer: 78, ShowPercent: true}),
							),
						),
						neo.DialogConfirm(neo.DialogConfirmProps{
							Open:    open,
							Title:   "Confirm Morphonic Action",
							Message: "Apply the active OKLCH theme configuration?",
							TestID:  "dlg",
						}),
					)
				}),
			),
		)
	}

	mem := term.NewMemoryTerminal(140, 32)
	caps := mem.Capabilities()
	caps.KittyGraphics = true
	caps.CellWidthPx = 10
	caps.CellHeightPx = 20
	mem.SetCapabilities(caps)

	h, err := matrixtest.NewWithOptions(app, 140, 32, matrix.WithTerminal(mem))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Select Warm preset (nested inset button overlapping raised ButtonGroup -> emits z=1).
	if !h.ClickTestID("picker-preset-Warm") {
		t.Fatal("missing Warm preset button")
	}
	if !strings.Contains(mem.Output(), ",z=1,") {
		t.Fatalf("expected nested inset preset & corner badge orb to emit z=1 stacking in Kitty output")
	}

	// Trigger Toast Portal + full-screen translucent backdrop DialogConfirm Portal simultaneously!
	mem.ResetOutput()
	pushToast()
	setDialog(true)
	h.Engine().FlushSync()

	dlgNode := h.FindByTestID("dlg")
	if dlgNode == nil {
		t.Fatal("expected DialogConfirm mounted")
	}

	// Outside the Dialog card & Toast card, ZERO cells may degrade into HalfBlock ('▀' or '▄')!
	loaderNode := h.FindByTestID("loader")
	notifyNode := h.FindByTestID("btn-notify")
	if loaderNode == nil || notifyNode == nil {
		t.Fatal("missing loader or notify button")
	}
	for _, r := range []term.Rect{loaderNode.Rect, notifyNode.Rect} {
		for y := r.Y; y < r.Y+r.H; y++ {
			for x := r.X; x < r.X+r.W; x++ {
				ch := h.CellAt(x, y).Rune
				if ch == '▀' || ch == '▄' {
					t.Fatalf("unexpected HalfBlock pixelation %q at (%d,%d) inside background widget %+v while Dialog open", ch, x, y, r)
				}
			}
		}
	}

	// Steady-state frame with no visual change must emit 0 bytes to Kitty!
	mem.ResetOutput()
	h.Engine().Step(0)
	if got := len(mem.Output()); got != 0 {
		t.Fatalf("expected 0 Kitty bytes on quiescent step, got %d", got)
	}
}

// assertButtonHas4Strips verifies a 3-row button capsule has all four perimeter strips live on
// the simulated terminal (top row, bottom row, left cell, right cell).
func assertButtonHas4Strips(t *testing.T, sim *matrixtest.KittySim, phase, btnID string, r term.Rect) {
	t.Helper()
	if r.H != 3 || r.W < 3 {
		t.Fatalf("[%s] button %s expected 3-row capsule, got rect=%+v", phase, btnID, r)
	}
	want := [4]term.Rect{
		{X: r.X, Y: r.Y, W: r.W, H: 1},             // topStrip
		{X: r.X, Y: r.Y + 2, W: r.W, H: 1},         // botStrip
		{X: r.X, Y: r.Y + 1, W: 1, H: 1},           // leftStrip
		{X: r.X + r.W - 1, Y: r.Y + 1, W: 1, H: 1}, // rightStrip
	}
	for si, wr := range want {
		if len(sim.PlacementsAt(wr)) == 0 {
			t.Fatalf("[%s/%s] button %s (rect=%+v) missing live strip %d (%+v); live count=%d",
				sim.Dialect, phase, btnID, r, si, wr, sim.PlacementCount())
		}
	}
}

func TestKittyShowcaseModalAndRenderModeLifecycleSimulator(t *testing.T) {
	for _, vp := range []struct {
		name string
		w, h int
	}{
		{name: "tall_non_overlapping", w: 160, h: 44},
		{name: "compact_overlapping_buttons", w: 140, h: 32},
	} {
		t.Run(vp.name, func(t *testing.T) {
			app := func(c *matrix.Ctx) matrix.Node {
				return neo.ThemeProvider(
					neo.ThemeProviderProps{
						InitialMode:      neo.ModeLight,
						InitialSource:    neo.SourceTopLeft,
						SyncRuntimeTheme: true,
					},
					neo.NotificationProvider(
						neo.NotificationProviderProps{Placement: neo.PlacementBottomEnd, DefaultDur: time.Second},
						matrix.FC0(func(c *matrix.Ctx) matrix.Node {
							th := neo.UseTheme(c)
							notifs := neo.UseNotifications(c)
							pressedDemo, setPressedDemo := matrix.UseState(c, true)
							dialogOpen, setDialogOpen := matrix.UseState(c, false)
							drawerOpen, setDrawerOpen := matrix.UseState(c, false)

							return matrix.Col(
								matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.Pad(1), Gap: 1}},
								neo.Card(
									neo.CardProps{Elevation: 3, Shadow: true, Horizontal: true, Padding: style.PadXY(1, 0)},
									matrix.Col(
										matrix.HostProps{Style: style.Style{FlexGrow: 1}},
										neo.Text(neo.TextProps{Content: "matrix-neo • Morphonic TUI", Color: neo.ColorPrimary, Bold: true}),
										neo.Typewriter(neo.TypewriterProps{
											Lines:    []string{"OKLCH light • top-left", "Soft directional relief"},
											Mode:     neo.TypewriterLoop,
											Speed:    65 * time.Millisecond,
											Infinite: true,
										}),
									),
									neo.ThemeSelectors(neo.ThemeSelectorsProps{ShowRenderMode: true, TestID: "hdr-sel"}),
								),
								neo.Tabs(neo.TabsProps{
									ActiveID: "surfaces",
									Items: []neo.TabItem{
										{
											ID:    "surfaces",
											Label: "Surfaces & Badges",
											Content: matrix.Col(
												matrix.HostProps{Style: style.Style{Gap: 1, Width: style.Pct(100)}},
												neo.ThemePicker(neo.ThemePickerProps{TestID: "tp"}),
												matrix.Row(
													matrix.HostProps{Style: style.Style{Gap: 1, Width: style.Pct(100)}},
													neo.Card(neo.CardProps{Title: "Raised +3", Elevation: 3, Shadow: true, FlexGrow: 1}, neo.Text(neo.TextProps{Content: "Lit"})),
													neo.Card(neo.CardProps{Title: "Inset -3", Elevation: -3, FlexGrow: 1}, neo.Text(neo.TextProps{Content: "Well"})),
													neo.Card(neo.CardProps{Title: "Convex +4", Elevation: 4, Convex: true, Shadow: true, FlexGrow: 1}, neo.Text(neo.TextProps{Content: "Dome"})),
													neo.Card(neo.CardProps{Title: "Glass +2", Elevation: 2, Glass: true, Shadow: true, FlexGrow: 1}, neo.Text(neo.TextProps{Content: "Rim"})),
												),
												neo.Divider(neo.DividerProps{Label: "Interactive Controls", Elevation: -2}),
												matrix.Row(
													matrix.HostProps{Style: style.Style{Gap: 1, AlignItems: style.AlignCenter}},
													neo.Button(neo.ButtonProps{TestID: "b-notify", Label: "Notify", Color: neo.ColorPrimary, Filled: true, OnClick: func() { notifs.Success("Morphonic", "Toast!") }}),
													neo.Button(neo.ButtonProps{TestID: "b-raised", Label: "Raised", Elevation: 3}),
													neo.Button(neo.ButtonProps{TestID: "b-pressed", Label: "Pressed", Elevation: -2, Pressed: &pressedDemo, OnClick: func() { setPressedDemo(!pressedDemo) }}),
													neo.Button(neo.ButtonProps{TestID: "b-dialog", Label: "Dialog", Tinted: true, Color: neo.ColorSecondary, OnClick: func() { setDialogOpen(true) }}),
													neo.Button(neo.ButtonProps{TestID: "b-drawer", Label: "Drawer", Flat: true, OnClick: func() { setDrawerOpen(true) }}),
													neo.Button(neo.ButtonProps{TestID: "b-glass", Label: "Glass", Glass: true, Elevation: 2}),
													neo.Button(neo.ButtonProps{TestID: "b-coalesce", Label: "Coalesce", Coalesce: true, Color: neo.ColorSuccess}),
													neo.Badge(neo.BadgeProps{Value: "3", Color: neo.ColorError},
														neo.Pill(neo.PillProps{TestID: "b-inbox", Label: "Inbox", Tinted: true, Color: neo.ColorPrimary}),
													),
												),
												matrix.Row(
													matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter}},
													neo.LoadingMatrix(neo.LoadingMatrixProps{Label: "Matrix"}),
													matrix.Box(matrix.HostProps{Style: style.Style{FlexGrow: 1}},
														neo.ProgressBar(neo.ProgressBarProps{Value: 58, Buffer: 78, ShowPercent: true}),
													),
												),
											),
										},
									},
								}),
								neo.DialogConfirm(neo.DialogConfirmProps{
									Open:      dialogOpen,
									Title:     "Confirm Morphonic Action",
									Message:   "Apply the active OKLCH theme configuration?",
									TestID:    "modal-dlg",
									OnConfirm: func() { setDialogOpen(false); notifs.Info("Confirmed", "Saved") },
									OnCancel:  func() { setDialogOpen(false) },
								}),
								neo.Drawer(neo.DrawerProps{
									Open:      drawerOpen,
									Title:     "Neo Inspector",
									Placement: neo.PlacementRight,
									TestID:    "side-drw",
									OnClose:   func() { setDrawerOpen(false) },
								}, neo.Text(neo.TextProps{Content: th.Mode.String()})),
							)
						}),
					),
				)
			}

			// Simulate a dual Kitty+Sixel terminal with non-multiple-of-6 cell height (8x15 px).
			mem := term.NewMemoryTerminal(vp.w, vp.h)
			caps := mem.Capabilities()
			caps.KittyGraphics = true
			caps.Sixel = true
			caps.CellWidthPx = 8
			caps.CellHeightPx = 15
			mem.SetCapabilities(caps)

			// Mirror every emitted byte into BOTH terminal models (real kitty and Konsole differ in
			// placement-id defaults, covered-placement removal, and image freeing).
			sims := []*matrixtest.KittySim{
				matrixtest.NewKittySim(matrixtest.KittyDialectKitty),
				matrixtest.NewKittySim(matrixtest.KittyDialectKonsole),
			}
			h, err := matrixtest.NewWithOptions(app, vp.w, vp.h, matrix.WithTerminal(mem))
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()

			stepSim := func(phase string) {
				t.Helper()
				out := mem.Output()
				mem.ResetOutput()
				for _, sim := range sims {
					sim.Consume(t, phase, out)
					if sim.Stats.SixelImages != 0 {
						t.Fatalf("[%s/%s] unexpected DEC Sixel DCS emitted on Kitty-capable terminal", sim.Dialect, phase)
					}
					if sim.Stats.DeleteAlls != 0 {
						t.Fatalf("[%s/%s] the stream wiped every placement (visible flash on real terminals)", sim.Dialect, phase)
					}
					if rep := sim.TakeReplies(); rep != "" || sim.Stats.FailedPuts != 0 || sim.Stats.RejectedUploads != 0 {
						t.Fatalf("[%s/%s] the terminal rejected a graphics command: %q", sim.Dialect, phase, rep)
					}
					// The terminal must show exactly the placements the renderer painted this frame.
					if err := sim.CheckPlacements(h.Engine().ScreenBuffer().Images); err != nil {
						t.Fatalf("[%s/%s] terminal placements diverged from the rendered frame: %v", sim.Dialect, phase, err)
					}
				}
			}

			btnIDs := []string{"b-notify", "b-raised", "b-pressed", "b-dialog", "b-drawer", "b-glass", "b-coalesce", "b-inbox"}
			checkButtons := func(phase string, exclude term.Rect) {
				t.Helper()
				for _, id := range btnIDs {
					n := h.FindByTestID(id)
					if n == nil {
						t.Fatalf("[%s] missing button %s", phase, id)
					}
					if !exclude.Empty() && !n.Rect.Intersect(exclude).Empty() {
						continue
					}
					for _, sim := range sims {
						assertButtonHas4Strips(t, sim, phase, id, n.Rect)
					}
				}
			}
			checkStrips := func(phase, id string, r term.Rect) {
				t.Helper()
				for _, sim := range sims {
					assertButtonHas4Strips(t, sim, phase, id, r)
				}
			}

			// 1. Initial mount: every 3-row button has all 4 live Kitty perimeter strips.
			stepSim("mount")
			checkButtons("mount", term.Rect{})

			// 2. Click [Dialog] button (mounts DialogConfirm Portal + starts 150ms activeFlash on [Dialog]).
			if !h.ClickTestID("b-dialog") {
				t.Fatal("failed clicking b-dialog")
			}
			stepSim("open_dialog")
			dlgNode := h.FindByTestID("modal-dlg")
			confirmNode := h.FindByTestID("modal-dlg-confirm")
			if dlgNode == nil || confirmNode == nil {
				t.Fatal("expected modal-dlg and modal-dlg-confirm mounted")
			}
			checkStrips("open_dialog", "modal-dlg-confirm", confirmNode.Rect)
			checkButtons("open_dialog", dlgNode.Rect)

			// 3. Advance clock through Typewriter (65ms), LoadingMatrix (100ms), activeFlash expiry (150ms), and Coalesce (180ms) while modal is open.
			for _, dt := range []time.Duration{70 * time.Millisecond, 40 * time.Millisecond, 60 * time.Millisecond, 50 * time.Millisecond} {
				h.AdvanceClock(dt)
				stepSim("modal_tick")
				dlgNode = h.FindByTestID("modal-dlg")
				confirmNode = h.FindByTestID("modal-dlg-confirm")
				checkStrips("modal_tick", "modal-dlg-confirm", confirmNode.Rect)
				checkButtons("modal_tick", dlgNode.Rect)
			}

			// 4. Confirm & close Dialog (also spawns bottom-right NotificationStack toast Portal!).
			if !h.ClickTestID("modal-dlg-confirm") {
				t.Fatal("failed clicking modal-dlg-confirm")
			}
			stepSim("close_dialog_with_toast")
			// Expire toast so all 8 buttons are uncovered.
			h.AdvanceClock(1100 * time.Millisecond)
			stepSim("toast_expired")
			checkButtons("after_dialog_closed", term.Rect{})

			// 5. Open & close Drawer.
			if !h.ClickTestID("b-drawer") {
				t.Fatal("failed clicking b-drawer")
			}
			stepSim("open_drawer")
			drwNode := h.FindByTestID("side-drw")
			if drwNode == nil {
				t.Fatal("expected side-drw mounted")
			}
			checkButtons("open_drawer", drwNode.Rect)
			h.Press(term.KeyEscape)
			stepSim("close_drawer")
			checkButtons("after_drawer_closed", term.Rect{})

			// 6. Click ThemePicker preset (triggers Engine.SetTheme -> forceFull redraw!).
			if !h.ClickTestID("tp-preset-Warm") {
				t.Fatal("failed clicking tp-preset-Warm")
			}
			stepSim("theme_picker_force_full")
			checkButtons("theme_picker_force_full", term.Rect{})

			// 7. Cycle RenderModeSelector: auto -> pixels -> text -> auto.
			if !h.ClickTestID("hdr-sel-render") {
				t.Fatal("failed clicking hdr-sel-render (auto -> pixels)")
			}
			stepSim("mode_pixels")
			if !h.Contains("pixels") {
				t.Fatalf("expected 'pixels' label after first click:\n%s", h.ScreenText())
			}
			checkButtons("mode_pixels", term.Rect{})

			if !h.ClickTestID("hdr-sel-render") {
				t.Fatal("failed clicking hdr-sel-render (pixels -> text)")
			}
			stepSim("mode_text")
			if !h.Contains("text") {
				t.Fatalf("expected 'text' label after second click:\n%s", h.ScreenText())
			}
			for _, sim := range sims {
				if sim.PlacementCount() != 0 {
					t.Fatalf("[%s] expected 0 live Kitty placements in RenderText mode, got %d", sim.Dialect, sim.PlacementCount())
				}
			}
			// Every cell on screen must carry an explicit RGB background (never SGR 49 terminal default).
			for y := 0; y < vp.h; y++ {
				for x := 0; x < vp.w; x++ {
					bg := h.CellAt(x, y).BG
					if bg.Kind != style.ColorRGB {
						t.Fatalf("cell (%d,%d) in RenderText has non-RGB BG %+v", x, y, bg)
					}
				}
			}

			if !h.ClickTestID("hdr-sel-render") {
				t.Fatal("failed clicking hdr-sel-render (text -> auto)")
			}
			stepSim("mode_auto_restored")
			if !h.Contains("auto") {
				t.Fatalf("expected 'auto' label after third click:\n%s", h.ScreenText())
			}
			checkButtons("mode_auto_restored", term.Rect{})
		})
	}
}

func BenchmarkNeoKittyFullScreenRender(b *testing.B) {
	var setTickFn func(int)
	app := func(c *matrix.Ctx) matrix.Node {
		tick, setTick := matrix.UseState(c, 0)
		setTickFn = setTick
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight, InitialRenderMode: neo.RenderPixels},
			matrix.Col(
				matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.Pad(1), Gap: 1}},
				neo.Card(neo.CardProps{Elevation: 3, Shadow: true, Horizontal: true},
					neo.Text(neo.TextProps{Content: "Header tick"}),
					neo.ThemeSelectors(neo.ThemeSelectorsProps{ShowRenderMode: true}),
				),
				neo.ThemePicker(neo.ThemePickerProps{}),
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 1, Width: style.Pct(100)}},
					neo.Card(neo.CardProps{Title: "Raised +3", Elevation: 3, Shadow: true, FlexGrow: 1}, neo.Text(neo.TextProps{Content: "A"})),
					neo.Card(neo.CardProps{Title: "Inset -3", Elevation: -3, FlexGrow: 1}, neo.Text(neo.TextProps{Content: "B"})),
					neo.Card(neo.CardProps{Title: "Convex +4", Elevation: 4, Convex: true, Shadow: true, FlexGrow: 1}, neo.Text(neo.TextProps{Content: "C"})),
					neo.Card(neo.CardProps{Title: "Glass +2", Elevation: 2, Glass: true, Shadow: true, FlexGrow: 1}, neo.Text(neo.TextProps{Content: "D"})),
				),
				neo.Divider(neo.DividerProps{Label: "Interactive Controls", Elevation: -2}),
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 1}},
					neo.Button(neo.ButtonProps{Label: "Notify", Filled: true, Color: neo.ColorPrimary}),
					neo.Button(neo.ButtonProps{Label: "Raised", Elevation: 3}),
					neo.Button(neo.ButtonProps{Label: "Dialog", Tinted: true, Color: neo.ColorSecondary}),
					neo.Button(neo.ButtonProps{Label: "Glass", Glass: true, Elevation: 2}),
					neo.Badge(neo.BadgeProps{Value: "3", Color: neo.ColorError},
						neo.Pill(neo.PillProps{Label: "Inbox", Tinted: true, Color: neo.ColorPrimary}),
					),
				),
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 2, AlignItems: style.AlignCenter}},
					neo.LoadingMatrix(neo.LoadingMatrixProps{Label: "Matrix"}),
					matrix.Box(matrix.HostProps{Style: style.Style{FlexGrow: 1}},
						neo.ProgressBar(neo.ProgressBarProps{Value: float64(50 + tick%2), Buffer: 80, ShowPercent: true}),
					),
				),
			),
		)
	}

	mem := term.NewMemoryTerminal(180, 44)
	caps := mem.Capabilities()
	caps.KittyGraphics = true
	caps.CellWidthPx = 12
	caps.CellHeightPx = 24
	mem.SetCapabilities(caps)

	h, err := matrixtest.NewWithOptions(app, 180, 44, matrix.WithTerminal(mem))
	if err != nil {
		b.Fatal(err)
	}
	defer h.Close()

	// Warm up both alternating states once to measure steady-state 60fps interaction frame latency.
	setTickFn(1)
	h.Engine().FlushSync()
	setTickFn(0)
	h.Engine().FlushSync()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mem.ResetOutput()
		setTickFn(i)
		h.Engine().FlushSync()
	}
}
