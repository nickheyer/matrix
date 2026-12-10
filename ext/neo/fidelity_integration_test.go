package neo

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

// Tests for behaviour that spans the foundation, component and overlay slices.

func kittyCaps() term.Capabilities {
	return term.Capabilities{ColorProfile: style.ProfileTrueColor, SyncOutput: true, KittyGraphics: true, CellWidthPx: 8, CellHeightPx: 15}
}

// The reference skeleton pulses (3s cycle after a 1s delay). Button, Card and Pill skeletons
// follow it, in quantized steps that repeat exactly, and a non-skeleton surface never ticks.
func TestFidelitySkeletonSurfacesPulseOnReferenceCycle(t *testing.T) {
	h := newFidelityHarness(t, 60, 12, func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{Style: style.Style{Gap: 1}},
			Button(ButtonProps{Label: "Loading", Skeleton: true, TestID: "sk-btn"}),
			Pill(PillProps{Label: "Loading", Skeleton: true, TestID: "sk-pill"}),
			Card(CardProps{Skeleton: true, TestID: "sk-card"}, Text(TextProps{Content: "Loading"})),
		)
	})

	slab := func(id string) style.Color {
		n := h.FindByTestID(id)
		if n == nil || n.Rect.Empty() {
			t.Fatalf("missing %s", id)
		}
		return h.CellAt(n.Rect.X+n.Rect.W/2, n.Rect.Y+n.Rect.H/2).BG
	}

	ids := []string{"sk-btn", "sk-pill", "sk-card"}
	sample := func() map[string]style.Color {
		out := make(map[string]style.Color, len(ids))
		for _, id := range ids {
			out[id] = slab(id)
		}
		return out
	}
	expect := func(when string, got, want map[string]style.Color, same bool) {
		t.Helper()
		for _, id := range ids {
			if (got[id] == want[id]) != same {
				t.Fatalf("%s at %s: slab %v vs %v (want equal=%v)", id, when, got[id], want[id], same)
			}
		}
	}

	rest := sample()
	h.AdvanceClock(900 * time.Millisecond) // t=0.9s: still inside the 1s delay
	expect("0.9s (delay)", sample(), rest, true)
	h.AdvanceClock(1300 * time.Millisecond) // t=2.2s: 40% keyframe, the slab is faintest
	faint := sample()
	expect("2.2s (40% keyframe)", faint, rest, false)
	h.AdvanceClock(1500 * time.Millisecond) // t=3.7s: 90%, inside the hold segment
	expect("3.7s (hold)", sample(), rest, true)
	h.AdvanceClock(1500 * time.Millisecond) // t=5.2s: one full cycle after the first faint frame
	expect("5.2s (repeat)", sample(), faint, true)
}

func TestFidelityNonSkeletonSurfacesDoNotTick(t *testing.T) {
	mem := term.NewMemoryTerminal(60, 8)
	mem.SetCapabilities(kittyCaps())
	app := func(c *matrix.Ctx) matrix.Node {
		return ThemeProvider(ThemeProviderProps{InitialMode: ModeLight}, matrix.FC0(func(c *matrix.Ctx) matrix.Node {
			return matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1}},
				Button(ButtonProps{Label: "Plain"}),
				Pill(PillProps{Label: "Pill"}),
				Card(CardProps{}, Text(TextProps{Content: "Card"})),
			)
		}))
	}
	h, err := matrixtest.NewWithOptions(app, 60, 8, matrix.WithTerminal(mem))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.AdvanceClock(500 * time.Millisecond) // let mount settle
	mem.ResetOutput()
	h.AdvanceClock(10 * time.Second)
	if n := len(mem.Output()); n != 0 {
		t.Fatalf("idle non-skeleton surfaces wrote %d bytes over 10s; they must not animate", n)
	}
}

// Reference `filled` on NeoButton / NeoDialog is the opaque page-coloured panel, not the
// inverted NeoPill fill: the label keeps its role colour on the page background.
func TestFidelityFilledButtonAndDialogUseOpaquePanel(t *testing.T) {
	pal := DefaultLightPalette()
	label := func(h *matrixtest.Harness, text string) term.Cell {
		t.Helper()
		n := h.FindByText(text)
		if n == nil || n.Rect.Empty() {
			t.Fatalf("no label %q:\n%s", text, h.ScreenText())
		}
		return h.CellAt(n.Rect.X, n.Rect.Y)
	}

	h := newFidelityHarness(t, 70, 10, func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{},
			Button(ButtonProps{Label: "first"}), // takes the initial focus
			Button(ButtonProps{Label: "Notify", Filled: true, Color: ColorPrimary}),
			Button(ButtonProps{Label: "Solid", Solid: true, Color: ColorPrimary}),
		)
	})
	h.AdvanceClock(time.Second)
	primary := pal.RoleColor(ColorPrimary).ToStyleColor()
	if c := label(h, "Notify"); c.BG != pal.BG.ToStyleColor() || c.FG != primary {
		t.Fatalf("Filled button must be role-coloured text on the page colour, got fg=%v bg=%v", c.FG, c.BG)
	}
	if c := label(h, "Solid"); c.BG != primary {
		t.Fatalf("Solid button must keep the inverted role-colour fill, got bg=%v", c.BG)
	}

	d := newFidelityHarness(t, 70, 16, func(c *matrix.Ctx) matrix.Node {
		return Dialog(DialogProps{Open: true, Title: "Panel", Filled: true}, Text(TextProps{Content: "body"}))
	})
	d.AdvanceClock(time.Second)
	if c := label(d, "body"); c.BG != pal.BG.ToStyleColor() {
		t.Fatalf("a Filled dialog must be an opaque page-coloured panel, got bg=%v want %v", c.BG, pal.BG.ToStyleColor())
	}
}

// A floating surface only hides native images under its text interior in Kitty mode: its shadow
// halo and box edge are translucent pixels. In text and Sixel modes every cell replaces what was
// there, and a surface that paints nothing hides nothing.
func TestSurfaceOcclusionRectByRenderMode(t *testing.T) {
	rect := term.Rect{X: 4, Y: 2, W: 20, H: 7}
	raised := SurfaceVisual{Elevation: 3, Shadow: true, RenderMode: RenderAuto}

	kitty := term.NewBuffer(40, 12)
	kitty.Caps = kittyCaps()
	// Halo cell + frame cell on every side stay un-occluded.
	if got, want := SurfaceOcclusionRect(kitty, rect, raised), (term.Rect{X: 6, Y: 4, W: 16, H: 3}); got != want {
		t.Fatalf("Kitty raised card occlusion = %+v, want %+v", got, want)
	}
	noHalo := raised
	noHalo.Shadow = false
	if got, want := SurfaceOcclusionRect(kitty, rect, noHalo), (term.Rect{X: 5, Y: 3, W: 18, H: 5}); got != want {
		t.Fatalf("Kitty card without halo occlusion = %+v, want %+v", got, want)
	}
	// One-row chip: only the cells between its two caps.
	chip := SurfaceVisual{Elevation: -2, Borderless: true, RenderMode: RenderAuto}
	if got, want := SurfaceOcclusionRect(kitty, term.Rect{X: 3, Y: 1, W: 8, H: 1}, chip), (term.Rect{X: 4, Y: 1, W: 6, H: 1}); got != want {
		t.Fatalf("Kitty recessed chip occlusion = %+v, want %+v", got, want)
	}
	// Surfaces that paint no cells occlude nothing.
	for name, cfg := range map[string]SurfaceVisual{
		"flat borderless": {Borderless: true, RenderMode: RenderAuto},
		"raised 1-row":    {Elevation: 2, Borderless: true, RenderMode: RenderAuto},
	} {
		r := rect
		if name == "raised 1-row" {
			r = term.Rect{X: 3, Y: 1, W: 8, H: 1}
		}
		if got := SurfaceOcclusionRect(kitty, r, cfg); !got.Empty() {
			t.Fatalf("%s surface paints nothing and must occlude nothing, got %+v", name, got)
		}
	}
	if got := SurfaceOcclusionRect(kitty, term.Rect{X: 3, Y: 1, W: 8, H: 2}, SurfaceVisual{Elevation: -2, Borderless: true}); !got.Empty() {
		t.Fatalf("2-row borderless surface paints nothing, got %+v", got)
	}

	// Text fallback and Sixel replace every cell they touch.
	text := term.NewBuffer(40, 12)
	text.Caps = term.Capabilities{ColorProfile: style.ProfileTrueColor}
	if got := SurfaceOcclusionRect(text, rect, raised); got != rect {
		t.Fatalf("text-mode occlusion = %+v, want the whole rect", got)
	}
	sixel := term.NewBuffer(40, 12)
	sixel.Caps = term.Capabilities{ColorProfile: style.ProfileTrueColor, Sixel: true, CellWidthPx: 8, CellHeightPx: 18}
	if got := SurfaceOcclusionRect(sixel, rect, raised); got != rect {
		t.Fatalf("Sixel occlusion = %+v, want the whole rect", got)
	}
	forcedText := raised
	forcedText.RenderMode = RenderText
	if got := SurfaceOcclusionRect(kitty, rect, forcedText); got != rect {
		t.Fatalf("RenderText on a Kitty terminal must occlude the whole rect, got %+v", got)
	}

	if got := SurfaceOcclusionRect(nil, rect, raised); !got.Empty() {
		t.Fatalf("nil buffer must occlude nothing, got %+v", got)
	}
	if got := SurfaceOcclusionRect(kitty, term.Rect{}, raised); !got.Empty() {
		t.Fatalf("empty rect must occlude nothing, got %+v", got)
	}
}

// End to end: with a dialog open on a Kitty terminal, the page's strips stay live under the
// dialog's shadow ring (no half-block substitution there) and page text under the ring survives.
func TestKittyOverlayShadowKeepsPageContentBeneath(t *testing.T) {
	mem := term.NewMemoryTerminal(80, 24)
	mem.SetCapabilities(kittyCaps())
	app := func(c *matrix.Ctx) matrix.Node {
		return ThemeProvider(ThemeProviderProps{InitialMode: ModeLight}, matrix.FC0(func(c *matrix.Ctx) matrix.Node {
			rows := make([]matrix.Node, 0, 22)
			for range 22 {
				rows = append(rows, Text(TextProps{Content: "page text page text page text page text page text page text page text pa"}))
			}
			return matrix.Box(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
				matrix.Col(matrix.HostProps{}, rows...),
				Dialog(DialogProps{Open: true, Title: "Over", TestID: "dlg"}, Text(TextProps{Content: "dialog body"})),
			)
		}))
	}
	h, err := matrixtest.NewWithOptions(app, 80, 24, matrix.WithTerminal(mem))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.AdvanceClock(time.Second)

	dlg := h.FindByTestID("dlg")
	if dlg == nil || dlg.Rect.Empty() {
		t.Fatalf("dialog not mounted:\n%s", h.ScreenText())
	}
	// The outermost ring of the dialog rect is its shadow halo: page glyphs there must survive,
	// and nothing may have degraded into half-block cells.
	r := dlg.Rect
	glyphs := 0
	for x := r.X; x < r.X+r.W; x++ {
		for _, y := range []int{r.Y, r.Y + r.H - 1} {
			c := h.CellAt(x, y)
			if c.Rune == '▀' || c.Rune == '▄' {
				t.Fatalf("half-block substitution under the dialog halo at (%d,%d)", x, y)
			}
			if c.Rune != ' ' && c.Rune != 0 {
				glyphs++
			}
		}
	}
	if glyphs == 0 {
		t.Fatalf("page text under the dialog's shadow ring was blanked:\n%s", h.ScreenText())
	}
	if !h.Contains("dialog body") {
		t.Fatalf("dialog content missing:\n%s", h.ScreenText())
	}
}

// Reference NeoNotification keeps its close button visible at half strength (NeoCard hides its
// own until hover); both reach full strength in the close colour once hovered.
func TestFidelityToastCloseIsDimmedCardCloseIsConcealed(t *testing.T) {
	var push func()
	h := newFidelityHarness(t, 70, 20, func(c *matrix.Ctx) matrix.Node {
		return NotificationProvider(NotificationProviderProps{Placement: PlacementBottomEnd},
			matrix.FC0(func(c *matrix.Ctx) matrix.Node {
				n := UseNotifications(c)
				push = func() { n.Info("Heads up", "toast body") }
				return matrix.Col(matrix.HostProps{},
					Button(ButtonProps{Label: "anchor"}), // holds the initial focus
					Card(CardProps{Title: "Plain card", Closable: true, TestID: "card"}, Text(TextProps{Content: "card body"})),
				)
			}))
	})
	push()
	h.Flush()
	h.AdvanceClock(time.Second)
	if !h.Contains("toast body") {
		t.Fatalf("toast not shown:\n%s", h.ScreenText())
	}
	pal := DefaultLightPalette()
	closeGlyph := []rune(IconGlyph(IconClose))[0]
	var visible []term.Cell
	for y := 0; y < 20; y++ {
		for x := 0; x < 70; x++ {
			if c := h.CellAt(x, y); c.Rune == closeGlyph {
				visible = append(visible, c)
			}
		}
	}
	// Only the toast's close is drawn at rest; the card's is concealed until hover.
	if len(visible) != 1 {
		t.Fatalf("expected exactly one visible close glyph (the toast's), got %d:\n%s", len(visible), h.ScreenText())
	}
	full := pal.FG.ToStyleColor()
	if visible[0].FG == full {
		t.Fatalf("toast close must rest at half strength, got full text colour %v", full)
	}
	if card := h.FindByTestID("card"); card != nil {
		h.Hover(card.Rect.X+2, card.Rect.Y+1)
		h.AdvanceClock(400 * time.Millisecond)
	}
	count := 0
	for y := 0; y < 20; y++ {
		for x := 0; x < 70; x++ {
			if h.CellAt(x, y).Rune == closeGlyph {
				count++
			}
		}
	}
	if count != 2 {
		t.Fatalf("hovering the card must reveal its close button too, saw %d close glyphs:\n%s", count, h.ScreenText())
	}
}

// Reference NeoFieldSet :hover: the legend takes the highlight text colour (and the outline the
// highlight border colour); leaving restores both.
func TestFidelityFieldSetHoverHighlightsLegend(t *testing.T) {
	pal := DefaultLightPalette()
	h := newFidelityHarness(t, 50, 8, func(c *matrix.Ctx) matrix.Node {
		return FieldSet(FieldSetProps{Legend: "Controls", TestID: "fs"}, Text(TextProps{Content: "field"}))
	})
	legend := func() term.Cell {
		n := h.FindByText("Controls")
		if n == nil || n.Rect.Empty() {
			t.Fatalf("legend not rendered:\n%s", h.ScreenText())
		}
		return h.CellAt(n.Rect.X, n.Rect.Y)
	}
	if fg := legend().FG; fg != pal.FG.ToStyleColor() {
		t.Fatalf("resting legend colour = %v, want the text colour %v", fg, pal.FG.ToStyleColor())
	}
	fs := h.FindByTestID("fs")
	if fs == nil {
		t.Fatal("fieldset not mounted")
	}
	h.Hover(fs.Rect.X+fs.Rect.W/2, fs.Rect.Y+fs.Rect.H/2)
	h.AdvanceClock(400 * time.Millisecond)
	if fg := legend().FG; fg != pal.FGHighlight.ToStyleColor() {
		t.Fatalf("hovered legend colour = %v, want the highlight colour %v", fg, pal.FGHighlight.ToStyleColor())
	}
	h.Hover(49, 7)
	h.AdvanceClock(400 * time.Millisecond)
	if fg := legend().FG; fg != pal.FG.ToStyleColor() {
		t.Fatalf("legend colour after leaving = %v, want %v", fg, pal.FG.ToStyleColor())
	}
}

// Reference NeoDrawer leaves the way it arrived: the panel slides back out to its edge while the
// backdrop fades, over quickDuration. While leaving it is inert to Escape and backdrop clicks,
// and once the exit has played nothing of it remains and no more frames are produced.
func TestFidelityDrawerSlidesOutAndIsInertWhileLeaving(t *testing.T) {
	closes := 0
	var setOpen func(bool)
	h := newFidelityHarness(t, 80, 20, func(c *matrix.Ctx) matrix.Node {
		open, set := matrix.UseState(c, false)
		setOpen = set
		return matrix.Box(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			Button(ButtonProps{Label: "page button"}),
			Drawer(DrawerProps{
				Open:      open,
				Title:     "Side",
				Placement: PlacementRight,
				Width:     style.Cells(30),
				TestID:    "drw",
				OnClose:   func() { closes++; set(false) },
			}, Text(TextProps{Content: "drawer body"})),
		)
	})
	panelX := func() (int, bool) {
		n := h.FindByTestID("drw")
		if n == nil || n.Rect.Empty() {
			return 0, false
		}
		return n.Rect.X, true
	}

	setOpen(true)
	h.Flush()
	h.AdvanceClock(450 * time.Millisecond)
	restX, ok := panelX()
	if !ok || restX != 80-30 || !h.Contains("drawer body") {
		t.Fatalf("drawer should rest against the right edge at x=50, got x=%d ok=%v:\n%s", restX, ok, h.ScreenText())
	}

	h.Press(term.KeyEscape)
	if closes != 1 {
		t.Fatalf("Escape should close the drawer once, got %d", closes)
	}
	// Mid-exit: still mounted, already pushed toward the edge.
	h.AdvanceClock(100 * time.Millisecond)
	midX, ok := panelX()
	if !ok {
		t.Fatalf("drawer vanished immediately instead of sliding out:\n%s", h.ScreenText())
	}
	if midX <= restX {
		t.Fatalf("drawer should be sliding toward the right edge mid-exit: x=%d, rest x=%d", midX, restX)
	}
	// Inert while leaving: neither Escape nor a backdrop click closes it a second time.
	h.Press(term.KeyEscape)
	h.Click(5, 10)
	if closes != 1 {
		t.Fatalf("a leaving drawer must ignore Escape and backdrop clicks, OnClose ran %d times", closes)
	}

	h.AdvanceClock(200 * time.Millisecond)
	if _, still := panelX(); still || h.Contains("drawer body") {
		t.Fatalf("drawer should be gone after its exit:\n%s", h.ScreenText())
	}
	// Settled: no further frames.
	before := h.ScreenText()
	h.AdvanceClock(3 * time.Second)
	if h.ScreenText() != before {
		t.Fatalf("screen kept changing after the drawer left")
	}
}
