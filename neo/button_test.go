package neo_test

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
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

	h, err := harness.New(app, 100, 30)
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
