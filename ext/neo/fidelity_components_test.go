package neo

import (
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

// Fidelity tests for the component slice (buttons, cards, badge, pill, divider, tabs,
// collapse/accordion, stepper, provider) against the reference neo library.

func newFidelityHarness(t *testing.T, w, h int, body func(c *matrix.Ctx) matrix.Node) *matrixtest.Harness {
	t.Helper()
	app := func(c *matrix.Ctx) matrix.Node {
		return ThemeProvider(ThemeProviderProps{InitialMode: ModeLight}, matrix.FC0(body))
	}
	hn, err := matrixtest.New(app, w, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hn.Close)
	return hn
}

func TestFidelityWavePhaseFollowsReferenceTiming(t *testing.T) {
	if ph, run := wavePhase(500 * time.Millisecond); ph != 0 || !run {
		t.Fatalf("before the 1s delay the wave is off but pending, got %v %v", ph, run)
	}
	if ph, run := wavePhase(waveDelay); ph != 1.0/waveSteps || !run {
		t.Fatalf("wave starts at its first quantized step, got %v %v", ph, run)
	}
	half, _ := wavePhase(waveDelay + waveCycle/2)
	if half != 0.5+1.0/waveSteps {
		t.Fatalf("mid-cycle phase = %v", half)
	}
	again, _ := wavePhase(waveDelay + waveCycle + waveCycle/2)
	if again != half {
		t.Fatalf("phases must repeat exactly between cycles: %v vs %v", again, half)
	}
	if ph, run := wavePhase(waveDelay + waveCycles*waveCycle); ph != 0 || run {
		t.Fatalf("wave must settle after %d cycles, got %v %v", waveCycles, ph, run)
	}
}

func TestFidelityCoalesceButtonHasNoGlyphAndSettles(t *testing.T) {
	h := newFidelityHarness(t, 60, 6, func(c *matrix.Ctx) matrix.Node {
		return Button(ButtonProps{Label: "Coalesce", Coalesce: true, Color: ColorSuccess, TestID: "co"})
	})
	h.AdvanceClock(2 * time.Second)
	if strings.ContainsAny(h.ScreenText(), "◈◇◎◉") {
		t.Fatalf("coalesce must not inject a glyph:\n%s", h.ScreenText())
	}
	// Past the bounded run the button stops ticking; advancing far must stay cheap and stable.
	h.AdvanceClock(20 * time.Second)
	if !h.Contains("Coalesce") {
		t.Fatalf("label missing:\n%s", h.ScreenText())
	}
}

func TestFidelityButtonGroupCentresTextChildren(t *testing.T) {
	h := newFidelityHarness(t, 60, 6, func(c *matrix.Ctx) matrix.Node {
		return ButtonGroup(ButtonGroupProps{TestID: "grp"},
			Button(ButtonProps{Label: "One", Text: true}),
			CheckboxButton(CheckboxButtonProps{Label: "Box"}),
			CloseButton(CloseButtonProps{TestID: "x"}),
		)
	})
	grp := h.FindByTestID("grp")
	one := h.FindByText("One")
	box := h.FindByText("Box")
	if grp == nil || one == nil || box == nil {
		t.Fatalf("missing nodes:\n%s", h.ScreenText())
	}
	mid := grp.Rect.Y + grp.Rect.H/2
	if one.Rect.Y != mid || box.Rect.Y != mid {
		t.Fatalf("group children must sit on the middle row %d, got One=%d Box=%d", mid, one.Rect.Y, box.Rect.Y)
	}
}

func TestFidelityBorderlessButtonsKeepTheButtonBox(t *testing.T) {
	h := newFidelityHarness(t, 60, 6, func(c *matrix.Ctx) matrix.Node {
		return matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1}},
			Button(ButtonProps{Label: "Flat", Flat: true, TestID: "flat"}),
			Button(ButtonProps{Label: "Text", Text: true, TestID: "text"}),
		)
	})
	flat, text := h.FindByTestID("flat"), h.FindByTestID("text")
	if flat.Rect.H != 3 || text.Rect.H != 3 || flat.Rect.W != text.Rect.W {
		t.Fatalf("text button must share the flat button footprint: flat=%v text=%v", flat.Rect, text.Rect)
	}
	if h.FindByText("Flat").Rect.Y != h.FindByText("Text").Rect.Y {
		t.Fatal("labels of bordered and borderless buttons must share a baseline")
	}
}

func TestFidelityButtonFilledSolidArrowAndClose(t *testing.T) {
	h := newFidelityHarness(t, 100, 6, func(c *matrix.Ctx) matrix.Node {
		return matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1}},
			Button(ButtonProps{Label: "Decoy"}), // takes the initial focus
			Button(ButtonProps{Label: "Filled", Filled: true, Color: ColorPrimary}),
			Button(ButtonProps{Label: "Solid", Solid: true, Color: ColorPrimary}),
			ArrowButton(ArrowButtonProps{Label: "Next", Direction: DirectionRight}),
			CloseButton(CloseButtonProps{TestID: "close"}),
		)
	})
	pal := DefaultLightPalette()
	filled := h.FindByText("Filled")
	if got := h.CellAt(filled.Rect.X, filled.Rect.Y).FG; got != pal.Primary.ToStyleColor() {
		t.Fatalf("Filled keeps the role-coloured label (reference opaque fill), got %+v", got)
	}
	solid := h.FindByText("Solid")
	if got := h.CellAt(solid.Rect.X, solid.Rect.Y).FG; got == pal.Primary.ToStyleColor() {
		t.Fatal("Solid must invert the label against its role-colour fill")
	}
	if !h.Contains("Next →") {
		t.Fatalf("right arrow follows its label:\n%s", h.ScreenText())
	}
	cl := h.FindByTestID("close")
	glyph := h.CellAt(cl.Rect.X+cl.Rect.W/2, cl.Rect.Y)
	if glyph.FG == pal.Error.ToStyleColor() {
		t.Fatal("close icon is text-coloured at rest, error-coloured only on hover")
	}
	h.Hover(cl.Rect.X+cl.Rect.W/2, cl.Rect.Y)
	if got := h.CellAt(cl.Rect.X+cl.Rect.W/2, cl.Rect.Y).FG; got == glyph.FG {
		t.Fatal("close icon must recolour on hover")
	}
}

func TestFidelityDisabledButtonIsFlatWithDisabledBorder(t *testing.T) {
	h := newFidelityHarness(t, 40, 5, func(c *matrix.Ctx) matrix.Node {
		return ThemeProvider(ThemeProviderProps{InitialMode: ModeLight, InitialRenderMode: RenderText},
			Button(ButtonProps{Label: "Off", Disabled: true, TestID: "off"}))
	})
	n := h.FindByTestID("off")
	pal := DefaultLightPalette()
	corner := h.CellAt(n.Rect.X, n.Rect.Y)
	if corner.Rune != '╭' || corner.FG != pal.BorderDisabled.BlendOver(pal.BG).ToStyleColor() {
		t.Fatalf("disabled button must draw the flat rim in the disabled border colour, got %q %+v", corner.Rune, corner.FG)
	}
}

func TestFidelityCardCloseConcealedUntilHoverAndOrder(t *testing.T) {
	closed := false
	h := newFidelityHarness(t, 60, 18, func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{},
			Button(ButtonProps{Label: "Decoy"}), // takes the initial focus
			Card(CardProps{
				Title: "T", Closable: true, TestID: "card", OnClose: func() { closed = true },
				Footer: matrix.Text("FOOTER"), Action: matrix.Text("ACTION"),
			}, matrix.Text("BODY")))
	})
	if strings.Contains(h.ScreenText(), IconGlyph(IconClose)) {
		t.Fatalf("card close must be invisible until the card is hovered:\n%s", h.ScreenText())
	}
	if f, a := h.FindByText("FOOTER"), h.FindByText("ACTION"); f == nil || a == nil || f.Rect.Y >= a.Rect.Y {
		t.Fatal("reference order is footer, then action")
	}
	card := h.FindByTestID("card")
	h.Hover(card.Rect.X+3, card.Rect.Y+2)
	if !strings.Contains(h.ScreenText(), IconGlyph(IconClose)) {
		t.Fatalf("hovering the card reveals its close button:\n%s", h.ScreenText())
	}
	h.ClickTestID("card-close")
	if !closed {
		t.Fatal("close must stay clickable")
	}
}

func TestFidelityCardDefaultsAndDivider(t *testing.T) {
	h := newFidelityHarness(t, 80, 20, func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{Style: style.Style{Gap: 1, Width: style.Pct(100)}},
			matrix.Row(matrix.HostProps{Style: style.Style{Gap: 1, Width: style.Pct(100)}},
				Card(CardProps{Title: "R", Elevation: 3, Shadow: true, FlexGrow: 1, TestID: "r"}, matrix.Text("x")),
				Card(CardProps{Title: "I", Elevation: -3, Shadow: true, FlexGrow: 1, TestID: "i"}, matrix.Text("y")),
				Card(CardProps{Title: "D", Disabled: true, Pressed: true, TestID: "d"}, matrix.Text("z")),
			),
			Card(CardProps{Title: "H", Horizontal: true, Segmented: true, Footer: matrix.Text("f"), TestID: "h"}, matrix.Text("a"), matrix.Text("b")),
			Divider(DividerProps{TestID: "div"}),
		)
	})
	r, i := h.FindByTestID("r"), h.FindByTestID("i")
	if r.Rect.Y != i.Rect.Y || r.Rect.H != i.Rect.H || h.FindByText("R").Rect.Y != h.FindByText("I").Rect.Y {
		t.Fatalf("cards sharing the shadow margin must align: %v vs %v", r.Rect, i.Rect)
	}
	hc := h.FindByTestID("h")
	if a, f := h.FindByText("a"), h.FindByText("f"); a.Rect.Y != f.Rect.Y || hc.Rect.H != 5 {
		t.Fatalf("horizontal card segments flow in one row: card=%v", hc.Rect)
	}
}

func TestFidelityTabsReferenceDefaults(t *testing.T) {
	h := newFidelityHarness(t, 80, 12, func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(matrix.HostProps{Style: style.Style{Gap: 1}},
			Tabs(TabsProps{TestID: "tabs", Items: []TabItem{{ID: "a", Label: "Alpha", Closable: true}, {ID: "b", Label: "Beta", Closable: true}}}),
			Tabs(TabsProps{TestID: "line", Line: true, Items: []TabItem{{ID: "a", Label: "LineA"}, {ID: "b", Label: "LineB"}}}),
		)
	})
	pal := DefaultLightPalette()
	alpha, beta := h.FindByText("Alpha"), h.FindByText("Beta")
	tabs := h.FindByTestID("tabs")
	if alpha.Rect.Y != tabs.Rect.Y+1 || beta.Rect.Y != alpha.Rect.Y {
		t.Fatalf("tab labels sit on the bar's middle row: bar=%v alpha=%v", tabs.Rect, alpha.Rect)
	}
	if got := h.CellAt(alpha.Rect.X, alpha.Rect.Y); got.FG != pal.FGHighlight.ToStyleColor() || got.Attrs.Has(style.AttrBold) {
		t.Fatalf("active label uses the highlight colour without bold, got %+v", got)
	}
	if got := h.CellAt(beta.Rect.X, beta.Rect.Y).FG; got != pal.FG.ToStyleColor() {
		t.Fatalf("inactive labels keep the text colour, got %+v", got)
	}
	if strings.Count(h.ScreenText(), IconGlyph(IconClose)) != 1 {
		t.Fatalf("close icons show on the active (or hovered) tab only:\n%s", h.ScreenText())
	}
	// Hovering the bar dims the inactive, un-hovered tab (reference `dim`).
	h.Hover(alpha.Rect.X, alpha.Rect.Y)
	if got := h.CellAt(beta.Rect.X, beta.Rect.Y).FG; got == pal.FG.ToStyleColor() {
		t.Fatal("inactive tab must dim while the bar is hovered")
	}
	lineA := h.FindByText("LineA")
	cell := h.CellAt(lineA.Rect.X, lineA.Rect.Y)
	if !cell.Attrs.Has(style.AttrUnderline) || cell.UnderlineColor != pal.Primary.ToStyleColor() {
		t.Fatalf("line tabs underline the active label in the primary colour, got %+v", cell)
	}
	h.Press(term.KeyTab)
}

func TestFidelityCollapseRevealAndAccordionPanel(t *testing.T) {
	h := newFidelityHarness(t, 60, 16, func(c *matrix.Ctx) matrix.Node {
		return Accordion(AccordionProps{TestID: "acc", Items: []AccordionItem{
			{ID: "a", Label: "First", Description: "Sub", Content: matrix.Text("BodyA")},
			{ID: "b", Label: "Second", Content: matrix.Text("BodyB")},
		}})
	})
	first, sub := h.FindByText("First"), h.FindByText("Sub")
	if first == nil || sub == nil || sub.Rect.Y != first.Rect.Y+1 || sub.Rect.X != first.Rect.X {
		t.Fatal("the description sits under the label")
	}
	if strings.ContainsAny(h.ScreenText(), "▸▾") {
		t.Fatal("the reference trigger has no chevron")
	}
	h.ClickTestID("acc-a-trigger")
	if h.Contains("BodyA") {
		t.Fatal("content is revealed over the 300ms transition, not instantly")
	}
	h.AdvanceClock(150 * time.Millisecond)
	h.AdvanceClock(250 * time.Millisecond)
	if !h.Contains("BodyA") {
		t.Fatalf("content must be fully revealed after the transition:\n%s", h.ScreenText())
	}
	h.ClickTestID("acc-b-trigger")
	h.AdvanceClock(400 * time.Millisecond)
	if h.Contains("BodyA") || !h.Contains("BodyB") {
		t.Fatalf("accordion keeps one item open:\n%s", h.ScreenText())
	}
}

func TestFidelityStepperControls(t *testing.T) {
	cancelled := -1
	h := newFidelityHarness(t, 80, 16, func(c *matrix.Ctx) matrix.Node {
		return Stepper(StepperProps{ShowCancel: true, TestID: "s", OnCancel: func(i int) { cancelled = i }, Steps: []StepperStep{
			{Title: "One", Render: func(StepperContext) matrix.Node { return matrix.Text("B1") }},
			{Title: "Two", Render: func(StepperContext) matrix.Node { return matrix.Text("B2") }},
		}})
	})
	if h.FindByTestID("s-prev") != nil {
		t.Fatal("Previous is hidden on the first step")
	}
	if cn, nx := h.FindByTestID("s-cancel"), h.FindByTestID("s-next"); cn == nil || nx == nil || cn.Rect.X > nx.Rect.X {
		t.Fatal("Cancel sits left of Next")
	}
	h.ClickTestID("s-next")
	if !h.Contains("B2") || h.FindByTestID("s-prev") == nil {
		t.Fatalf("Previous appears after the first step:\n%s", h.ScreenText())
	}
	h.ClickTestID("s-cancel")
	if cancelled != 1 || !h.Contains("B1") {
		t.Fatalf("Cancel returns to the first step (cancelled=%d):\n%s", cancelled, h.ScreenText())
	}
}

func TestFidelityPillAndBadgeDefaults(t *testing.T) {
	h := newFidelityHarness(t, 60, 6, func(c *matrix.Ctx) matrix.Node {
		return matrix.Row(matrix.HostProps{Style: style.Style{Gap: 2}},
			Pill(PillProps{Label: "Pill", Loading: true}),
			Badge(BadgeProps{Value: "3", Color: ColorError}, Pill(PillProps{Label: "In"})),
		)
	})
	pal := DefaultLightPalette()
	p := h.FindByText("Pill")
	if h.CellAt(p.Rect.X, p.Rect.Y).Attrs.Has(style.AttrBold) {
		t.Fatal("pill labels are not bold")
	}
	before := h.ScreenText()
	h.AdvanceClock(200 * time.Millisecond)
	if h.ScreenText() == before {
		t.Fatal("the loading spinner must animate")
	}
	found := false
	for y := 0; y < 6 && !found; y++ {
		for x := 0; x < 60; x++ {
			if cell := h.CellAt(x, y); cell.Rune == '3' {
				found = true
				if cell.FG != pal.Error.ToStyleColor() {
					t.Fatalf("the default badge shows its value in the role colour, got %+v", cell.FG)
				}
				break
			}
		}
	}
	if !found {
		t.Fatalf("badge value missing:\n%s", h.ScreenText())
	}
}

func TestFidelityProviderInheritsTextColour(t *testing.T) {
	h := newFidelityHarness(t, 30, 3, func(c *matrix.Ctx) matrix.Node {
		return matrix.Text("plain")
	})
	n := h.FindByText("plain")
	if got := h.CellAt(n.Rect.X, n.Rect.Y).FG; got != DefaultLightPalette().FG.ToStyleColor() {
		t.Fatalf("unstyled text inside ThemeProvider must use the palette text colour, got %+v", got)
	}
	buf := term.NewBuffer(4, 1)
	buf.SetCell(0, 0, term.Cell{Rune: 'a', Width: 1, FG: style.Default})
	paintInheritedFG(buf, term.Rect{X: 0, Y: 0, W: 4, H: 1}, style.RGB(1, 2, 3))
	if buf.At(0, 0).FG != style.RGB(1, 2, 3) || buf.At(1, 0).FG == style.RGB(1, 2, 3) {
		t.Fatal("only default-coloured glyphs are recoloured")
	}
	paintInheritedFG(nil, term.Rect{}, style.Default)
}
