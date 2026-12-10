package neo_test

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

func TestButtonsAndCardsAndBadges(t *testing.T) {
	clicked := 0
	toggled := false
	closedCard := false
	closedPill := false
	pillClicked := 0
	swChecked := false
	cbChecked := false
	radioPicked := false
	arrowHits := 0

	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			matrix.Col(
				matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.Pad(1)}},
				neo.ButtonGroup(
					neo.ButtonGroupProps{TestID: "btn-group"},
					neo.Button(neo.ButtonProps{
						Label:   "Primary",
						Filled:  true,
						Color:   neo.ColorPrimary,
						TestID:  "btn-primary",
						OnClick: func() { clicked++ },
					}),
					neo.Button(neo.ButtonProps{
						Label:     "Toggle",
						Toggle:    true,
						Flat:      true,
						TestID:    "btn-toggle",
						OnChecked: func(v bool) { toggled = v },
					}),
					neo.Button(neo.ButtonProps{
						Label:   "Loading",
						Loading: true,
						Text:    true,
						TestID:  "btn-load",
						OnClick: func() { clicked++ },
					}),
					neo.Button(neo.ButtonProps{
						Label:    "Raised",
						Raised:   true,
						Coalesce: true,
						Pulse:    true,
						Reverse:  true,
						TestID:   "btn-raised",
					}),
					neo.Button(neo.ButtonProps{
						Label:    "Skel",
						Skeleton: true,
						Disabled: true,
						TestID:   "btn-skel",
					}),
					neo.CloseButton(neo.CloseButtonProps{TestID: "btn-close", OnClick: func() { clicked++ }}),
					neo.ArrowButton(neo.ArrowButtonProps{Direction: neo.DirectionRight, Text: true, TestID: "btn-arrow-r", OnClick: func() { arrowHits++ }}),
					neo.ArrowButton(neo.ArrowButtonProps{Direction: neo.DirectionUp, Text: true, TestID: "btn-arrow-u", OnClick: func() { arrowHits++ }}),
					neo.ArrowButton(neo.ArrowButtonProps{Direction: neo.DirectionDown, Text: true, TestID: "btn-arrow-d", OnClick: func() { arrowHits++ }}),
					neo.SwitchButton(neo.SwitchButtonProps{Label: "SB", Checked: swChecked, TestID: "btn-sw", OnChange: func(v bool) { swChecked = v }}),
					neo.CheckboxButton(neo.CheckboxButtonProps{Label: "CB", Checked: cbChecked, TestID: "btn-cb", OnChange: func(v bool) { cbChecked = v }}),
					neo.RadioButton(neo.RadioButtonProps{Label: "RB", Checked: radioPicked, TestID: "btn-rb", OnSelect: func() { radioPicked = true }}),
				),
				neo.Card(
					neo.CardProps{
						Title:     "MorphonicCard",
						Segmented: true,
						Closable:  true,
						Hover:     -1,
						Shadow:    true,
						Tinted:    true,
						Color:     neo.ColorSecondary,
						TestID:    "card",
						Action:    neo.Button(neo.ButtonProps{Label: "Act", Text: true, TestID: "card-act"}),
						Footer:    matrix.Text("Footer"),
						OnClose:   func() { closedCard = true },
					},
					matrix.Text("CardBody"),
				),
				neo.Divider(neo.DividerProps{Label: "Section", TestID: "div"}),
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 2}},
					neo.Badge(neo.BadgeProps{Value: "9+", Placement: neo.BadgeTopRight, Color: neo.ColorError, TestID: "badge-tr"},
						neo.Pill(neo.PillProps{
							Label:    "Alerts",
							Closable: true,
							Color:    neo.ColorPrimary,
							TestID:   "pill",
							OnClick:  func() { pillClicked++ },
							OnClose:  func() { closedPill = true },
						}),
					),
					neo.Badge(neo.BadgeProps{Value: "1", Placement: neo.BadgeTopLeft}, matrix.Text("TL")),
					neo.Badge(neo.BadgeProps{Value: "2", Placement: neo.BadgeBottomRight}, matrix.Text("BR")),
					neo.Badge(neo.BadgeProps{Value: "3", Placement: neo.BadgeBottomLeft}, matrix.Text("BL")),
					neo.Badge(neo.BadgeProps{Value: "4", Placement: neo.BadgeTop}, matrix.Text("T")),
					neo.Badge(neo.BadgeProps{Value: "5", Placement: neo.BadgeBottom}, matrix.Text("B")),
					neo.Badge(neo.BadgeProps{Value: "6", Placement: neo.BadgeLeft}, matrix.Text("L")),
					neo.Badge(neo.BadgeProps{Value: "7", Placement: neo.BadgeRight}, matrix.Text("R")),
				),
			),
		)
	}

	h, err := matrixtest.New(app, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("Primary") || !h.Contains("MorphonicCard") || !h.Contains("CardBody") || !h.Contains("Footer") || !h.Contains("Section") {
		t.Fatalf("missing expected rendered content:\n%s", h.ScreenText())
	}

	// Hover + Click primary button.
	nPrim := h.FindByTestID("btn-primary")
	h.Hover(nPrim.Rect.X+1, nPrim.Rect.Y+1)
	h.ClickTestID("btn-primary")
	h.AdvanceClock(200 * time.Millisecond)
	if clicked != 1 {
		t.Fatalf("expected clicked=1, got %d", clicked)
	}

	// Loading button ignores clicks; spinner advances with clock.
	h.ClickTestID("btn-load")
	if clicked != 1 {
		t.Fatalf("loading button should ignore click, got clicked=%d", clicked)
	}
	h.AdvanceClock(240 * time.Millisecond)

	// Toggle button flips checked state.
	h.ClickTestID("btn-toggle")
	if !toggled {
		t.Fatal("expected toggle button checked=true")
	}
	h.ClickTestID("btn-toggle")
	if toggled {
		t.Fatal("expected toggle button checked=false")
	}

	// Keyboard Enter activates focused button.
	h.Press(term.KeyTab)
	h.Press(term.KeyEnter)

	// CloseButton, ArrowButton, SwitchButton, CheckboxButton, RadioButton.
	h.ClickTestID("btn-close")
	h.ClickTestID("btn-arrow-r")
	h.ClickTestID("btn-arrow-u")
	h.ClickTestID("btn-arrow-d")
	h.ClickTestID("btn-sw")
	h.ClickTestID("btn-cb")
	h.ClickTestID("btn-rb")
	if arrowHits != 3 || !swChecked || !cbChecked || !radioPicked {
		t.Fatalf("button helper clicks mismatch: arrow=%d sw=%v cb=%v rb=%v", arrowHits, swChecked, cbChecked, radioPicked)
	}

	// Card close + hover.
	cardNode := h.FindByTestID("card")
	h.Hover(cardNode.Rect.X+2, cardNode.Rect.Y+2)
	h.ClickTestID("card-close")
	if !closedCard {
		t.Fatal("expected card close callback")
	}

	// Pill click & close.
	h.ClickTestID("pill")
	h.ClickTestID("pill-close")
	if pillClicked != 1 || !closedPill {
		t.Fatalf("expected pill click=1 and close=true, got %d %v", pillClicked, closedPill)
	}
}

func TestProgressLoadingMatrixSkeletonAndText(t *testing.T) {
	markClicked := -1
	var typedUpdates []string
	completed := false
	loopDone := false

	app := func(c *matrix.Ctx) matrix.Node {
		loading, setLoading := matrix.UseState(c, true)
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeDark},
			matrix.Col(
				matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.Pad(1)}},
				neo.ProgressBar(neo.ProgressBarProps{
					Value:       62.5,
					Buffer:      85,
					ShowPercent: true,
					Before:      matrix.Text("DL"),
					After:       matrix.Text("100MB"),
					Marks: []neo.ProgressMark{
						{Value: 0, Label: "Start"},
						{Value: 50, Label: "Half"},
						{Value: 100, Label: "Done"},
					},
					TestID:      "pbar",
					OnMarkClick: func(idx int, _ neo.ProgressMark) { markClicked = idx },
				}),
				neo.Progress(neo.ProgressProps{
					Indeterminate: true,
					Width:         style.Cells(20),
					TestID:        "pindet",
				}),
				neo.Progress(neo.ProgressProps{
					Value:     50,
					Direction: neo.ProgressTop,
					Status:    neo.ProgressSuccess,
					Width:     style.Cells(2),
					Height:    style.Cells(4),
					TestID:    "pvert",
				}),
				matrix.Row(
					matrix.HostProps{Style: style.Style{Gap: 2}},
					neo.LoadingMatrix(neo.LoadingMatrixProps{Label: "Syncing", TestID: "lmat"}),
					neo.Icon(neo.IconCube),
					neo.SkeletonContainer(
						neo.SkeletonContainerProps{Loading: &loading, Width: style.Cells(20), TestID: "skel-box"},
						matrix.Text("LoadedContent"),
					),
					neo.SkeletonText(
						neo.SkeletonTextProps{Loading: &loading, Title: true, Alt: true, Paragraphs: 1, Lines: 2, Width: 16},
						matrix.Text("RevealedText"),
					),
					neo.Button(neo.ButtonProps{
						Label:   "DoneLoad",
						Text:    true,
						TestID:  "toggle-load",
						OnClick: func() { setLoading(false) },
					}),
				),
				neo.Typewriter(neo.TypewriterProps{
					Lines:      []string{"Neo"},
					Mode:       neo.TypewriterWrite,
					Speed:      50 * time.Millisecond,
					TestID:     "tw-write",
					OnType:     func(_ int, s string) { typedUpdates = append(typedUpdates, s) },
					OnComplete: func() { completed = true },
				}),
				neo.Typewriter(neo.TypewriterProps{
					Lines:         []string{"Hi"},
					Mode:          neo.TypewriterLoop,
					Speed:         40 * time.Millisecond,
					DeleteSpeed:   40 * time.Millisecond,
					PauseDuration: 80 * time.Millisecond,
					Iterations:    1,
					TestID:        "tw-loop",
					OnComplete:    func() { loopDone = true },
				}),
				neo.Mark(neo.MarkProps{Text: "Morphonic OKLCH Shadows", Filter: "oklch", TestID: "mark"}),
				neo.Ellipsis(neo.EllipsisProps{Text: "One very long line that will truncate cleanly", MaxLines: 1, Width: style.Cells(18), TestID: "ell"}),
			),
		)
	}

	h, err := matrixtest.New(app, 90, 26)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("62%") && !h.Contains("63%") {
		t.Fatalf("expected progress percent on screen:\n%s", h.ScreenText())
	}
	if !h.Contains("Morphonic") || !h.Contains("OKLCH") {
		t.Fatalf("expected Mark text:\n%s", h.ScreenText())
	}

	h.ClickTestID("pbar-mark-1")
	if markClicked != 1 {
		t.Fatalf("expected markClicked=1, got %d", markClicked)
	}

	// Capture LoadingMatrix snapshot before and after AdvanceClock to verify wave animation.
	lm := h.FindByTestID("lmat-grid")
	snap1 := fmt.Sprintf("%c%c%c", h.CellAt(lm.Rect.X, lm.Rect.Y).Rune, h.CellAt(lm.Rect.X+2, lm.Rect.Y).Rune, h.CellAt(lm.Rect.X+4, lm.Rect.Y).Rune)
	h.AdvanceClock(500 * time.Millisecond)
	snap2 := fmt.Sprintf("%c%c%c", h.CellAt(lm.Rect.X, lm.Rect.Y).Rune, h.CellAt(lm.Rect.X+2, lm.Rect.Y).Rune, h.CellAt(lm.Rect.X+4, lm.Rect.Y).Rune)
	if snap1 == snap2 {
		t.Fatalf("expected LoadingMatrix wave animation to change cells, stayed %q", snap1)
	}

	// Typewriter should have completed "Neo" cleanly on deterministic FakeClock!
	if !completed || len(typedUpdates) < 3 || typedUpdates[len(typedUpdates)-1] != "Neo" {
		t.Fatalf("expected typewriter completion, completed=%v updates=%v", completed, typedUpdates)
	}
	if !loopDone {
		t.Fatal("expected loop typewriter to finish 1 write+delete iteration")
	}
	if !strings.Contains(h.ScreenText(), "Neo") {
		t.Fatalf("expected typed text on screen:\n%s", h.ScreenText())
	}

	// Toggle loading off -> reveals skeleton children.
	h.ClickTestID("toggle-load")
	if !h.Contains("LoadedContent") || !h.Contains("RevealedText") {
		t.Fatalf("expected skeleton children after loading=false:\n%s", h.ScreenText())
	}
}

func TestMarkUTF8TypewriterPauseAndUncontrolledButtons(t *testing.T) {
	loopCompleted := false
	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			matrix.Col(
				matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.Pad(1)}},
				neo.Mark(neo.MarkProps{Text: "İhello Kelvin Café", Filter: "hello", TestID: "mark-tr"}),
				neo.Mark(neo.MarkProps{Text: "Kelvin scale", Filter: "k", TestID: "mark-kelvin"}),
				neo.Mark(neo.MarkProps{Text: "Café ☕", Filter: "CAFÉ", TestID: "mark-cafe"}),
				neo.Typewriter(neo.TypewriterProps{
					Lines:         []string{"AB"},
					Mode:          neo.TypewriterLoop,
					Speed:         100 * time.Millisecond,
					DeleteSpeed:   10 * time.Millisecond,
					PauseDuration: 300 * time.Millisecond,
					Iterations:    1,
					TestID:        "tw-pause",
					OnComplete:    func() { loopCompleted = true },
				}),
				neo.SwitchButton(neo.SwitchButtonProps{Label: "UnctrlSwitch", TestID: "unctrl-sw"}),
				neo.CheckboxButton(neo.CheckboxButtonProps{Label: "UnctrlCheck", TestID: "unctrl-cb"}),
			),
		)
	}

	h, err := matrixtest.New(app, 80, 18)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Verify Mark UTF-8 preserves 'İ', 'K', 'é' without splitting multi-byte runes.
	screen := h.ScreenText()
	if !strings.Contains(screen, "İhello Kelvin Café") || !strings.Contains(screen, "Kelvin scale") || !strings.Contains(screen, "Café ☕") {
		t.Fatalf("Mark corrupted UTF-8 runes:\n%s", screen)
	}
	// Verify the Kelvin sign in mark-kelvin is emphasised the way the reference <mark> is:
	// bold highlighted text on the unchanged surface background (NeoMark draws no fill).
	mkNode := h.FindByTestID("mark-kelvin")
	if mkNode == nil {
		t.Fatal("missing mark-kelvin")
	}
	pal := neo.DefaultLightPalette()
	kelvinCell := h.CellAt(mkNode.Rect.X, mkNode.Rect.Y)
	if kelvinCell.Rune != 'K' || !kelvinCell.Attrs.Has(style.AttrBold) || kelvinCell.BG != pal.BG.ToStyleColor() {
		t.Fatalf("expected bold highlighted Kelvin-sign cell on the surface background, got rune=%q attrs=%v bg=%v", kelvinCell.Rune, kelvinCell.Attrs, kelvinCell.BG)
	}

	// TypewriterLoop pause must run at speed (100ms per tick -> 300ms pause, NOT 30*100ms=3000ms!).
	// Write "AB": 2 ticks * 100ms = 200ms. Pause enters on 3rd tick (300ms) with pauseTicks=3.
	h.AdvanceClock(400 * time.Millisecond)
	if loopCompleted {
		t.Fatal("TypewriterLoop completed too early during pause")
	}
	if !h.Contains("AB") {
		t.Fatalf("expected TypewriterLoop still paused displaying AB at 400ms:\n%s", h.ScreenText())
	}
	// After 3 pause ticks (total 600ms) + 2 delete ticks (20ms) + 1 final tick -> completed well under 800ms!
	h.AdvanceClock(400 * time.Millisecond)
	if !loopCompleted {
		t.Fatalf("expected TypewriterLoop to finish pause+delete within 800ms (would take >3200ms if using delSpeed)")
	}

	// Uncontrolled SwitchButton & CheckboxButton visual glyph updates immediately on click!
	if !h.Contains(neo.IconGlyph(neo.IconSwitchOff) + " UnctrlSwitch") {
		t.Fatalf("expected SwitchButton off glyph initially:\n%s", h.ScreenText())
	}
	h.ClickTestID("unctrl-sw")
	if !h.Contains(neo.IconGlyph(neo.IconSwitchOn) + " UnctrlSwitch") {
		t.Fatalf("expected uncontrolled SwitchButton glyph to toggle on:\n%s", h.ScreenText())
	}
	h.ClickTestID("unctrl-sw")
	if !h.Contains(neo.IconGlyph(neo.IconSwitchOff) + " UnctrlSwitch") {
		t.Fatalf("expected uncontrolled SwitchButton glyph to toggle back off:\n%s", h.ScreenText())
	}

	if !h.Contains("[" + neo.IconGlyph(neo.IconCheckboxEmpty) + "] UnctrlCheck") {
		t.Fatalf("expected CheckboxButton empty glyph initially:\n%s", h.ScreenText())
	}
	h.ClickTestID("unctrl-cb")
	if !h.Contains("[" + neo.IconGlyph(neo.IconCheckboxChecked) + "] UnctrlCheck") {
		t.Fatalf("expected uncontrolled CheckboxButton glyph to toggle checked:\n%s", h.ScreenText())
	}
}

// A NaN value (an unknown total, 0/0) shows an empty bar that settles like any other: it must
// not re-render every frame or keep its tween timer running.
func TestProgressNaNValueSettles(t *testing.T) {
	renders := 0
	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialRenderMode: neo.RenderText},
			matrix.Col(
				matrix.HostProps{},
				matrix.FC0(func(c *matrix.Ctx) matrix.Node {
					renders++
					return neo.Progress(neo.ProgressProps{Value: math.NaN(), Buffer: math.NaN(), ShowPercent: true, Width: style.Cells(20)})
				}),
			),
		)
	}
	h, err := matrixtest.New(app, 30, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.AdvanceClock(2 * time.Second)
	if n := h.Clock().PendingCount(); n != 0 {
		t.Fatalf("a NaN progress bar keeps %d timers armed after settling", n)
	}
	m0 := h.Engine().MetricsSnapshot().FrameCount
	h.Flush()
	h.AdvanceClock(time.Second)
	if m1 := h.Engine().MetricsSnapshot().FrameCount; m1 != m0 {
		t.Fatalf("an idle NaN progress bar rendered %d more frames", m1-m0)
	}
	if !h.Contains("0%") || renders != 1 {
		t.Fatalf("expected an empty bar reading 0%% (parent renders %d):\n%s", renders, h.ScreenText())
	}
}
