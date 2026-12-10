package ui_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/ui"
)

func TestAccordionSingleOpenAndToggle(t *testing.T) {
	var last string
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		return ui.Accordion(ui.AccordionProps{
			OpenID:  "one",
			Divider: true,
			TestID:  "acc",
			Items: []ui.AccordionItem{
				{ID: "one", Label: "First", Content: matrix.Text("Alpha body")},
				{ID: "two", Label: "Second", Content: matrix.Text("Beta body")},
				{ID: "three", Label: "Locked", Disabled: true, Content: matrix.Text("Hidden body")},
			},
			OnChange: func(id string) { last = id },
		})
	}, 60, 14)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("Alpha body") || h.Contains("Beta body") {
		t.Fatalf("unexpected initial accordion state:\n%s", h.ScreenText())
	}

	h.ClickTestID("acc-two")
	if last != "two" || h.Contains("Alpha body") || !h.Contains("Beta body") {
		t.Fatalf("expected second section open, last=%q:\n%s", last, h.ScreenText())
	}

	// Disabled section ignores clicks.
	h.ClickTestID("acc-three")
	if h.Contains("Hidden body") || last != "two" {
		t.Fatalf("disabled accordion item opened:\n%s", h.ScreenText())
	}

	// Clicking active section closes it.
	h.ClickTestID("acc-two")
	if last != "" || h.Contains("Beta body") {
		t.Fatalf("expected active accordion item to collapse, last=%q:\n%s", last, h.ScreenText())
	}
}

func TestDrawerOpensAndDismissesOnEscape(t *testing.T) {
	closed := false
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		open, setOpen := matrix.UseState(c, true)
		return matrix.Box(
			matrix.HostProps{},
			matrix.Text("Main screen"),
			ui.Drawer(ui.DrawerProps{
				Open:   open,
				Title:  "Inspector",
				Side:   ui.DrawerRight,
				TestID: "drawer",
				Footer: matrix.Text("Drawer footer"),
				OnClose: func() {
					closed = true
					setOpen(false)
				},
			}, matrix.Text("Drawer details")),
		)
	}, 80, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	txt := h.ScreenText()
	if !strings.Contains(txt, "Inspector") || !strings.Contains(txt, "Drawer details") || !strings.Contains(txt, "Drawer footer") {
		t.Fatalf("expected drawer contents rendered:\n%s", txt)
	}

	h.Press(term.KeyEscape)
	if !closed || h.Contains("Inspector") {
		t.Fatalf("expected Escape to dismiss drawer, closed=%v:\n%s", closed, h.ScreenText())
	}
}

func TestFieldLabelsAndValidation(t *testing.T) {
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Gap: 1}},
			ui.Field(ui.FieldProps{
				Label:    "Username",
				Required: true,
				Error:    "must not be empty",
			}, matrix.Text("input-box")),
			ui.Field(ui.FieldProps{
				Label:      "Region",
				Helper:     "auto-detected",
				Validation: ui.ValidationValid,
			}, matrix.Text("us-west")),
		)
	}, 50, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	txt := h.ScreenText()
	for _, want := range []string{"Username *", "must not be empty", "Region", "auto-detected"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("expected %q in rendered Field:\n%s", want, txt)
		}
	}
}

func TestRadioGroupSelectionAndKeyboard(t *testing.T) {
	chosen := ""
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		val, setVal := matrix.UseState(c, "a")
		return ui.RadioGroup(ui.RadioGroupProps{
			Label:  "Mode",
			Value:  val,
			TestID: "rg",
			Options: []ui.RadioOption{
				{Value: "a", Label: "Fast"},
				{Value: "b", Label: "Safe"},
				{Value: "c", Label: "Locked", Disabled: true},
			},
			OnChange: func(v string) {
				chosen = v
				setVal(v)
			},
		})
	}, 40, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	h.ClickTestID("rg-b")
	if chosen != "b" {
		t.Fatalf("expected click selection b, got %q", chosen)
	}
	h.Press(term.KeyDown)
	// Skips disabled "c" and wraps to "a".
	if chosen != "a" {
		t.Fatalf("expected Down arrow to skip disabled option and wrap to a, got %q", chosen)
	}
}

func TestNumberStepClickAndKeys(t *testing.T) {
	minVal, maxVal := 0.0, 2.0
	got := 1.0
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		return ui.NumberStep(ui.NumberStepProps{
			Label:     "Zoom",
			Value:     got,
			Min:       &minVal,
			Max:       &maxVal,
			Step:      0.5,
			Precision: 1,
			TestID:    "ns",
			FocusID:   "ns-focus",
			OnChange:  func(v float64) { got = v },
		})
	}, 40, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	h.ClickTestID("ns-inc")
	if got != 1.5 || !h.Contains("1.5") {
		t.Fatalf("expected 1.5 after increment, got %v:\n%s", got, h.ScreenText())
	}
	h.ClickTestID("ns-inc")
	h.ClickTestID("ns-inc")
	if got != 2.0 {
		t.Fatalf("expected clamp at max 2.0, got %v", got)
	}
	h.Engine().SetFocus("ns-focus")
	h.Flush()
	h.Press(term.KeyDown)
	if got != 1.5 {
		t.Fatalf("expected 1.5 on Down key, got %v", got)
	}
}

func TestPinInputEntryPasteAndComplete(t *testing.T) {
	var cur, completed string
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		val, setVal := matrix.UseState(c, "")
		return ui.PinInput(ui.PinInputProps{
			Label:     "OTP",
			Value:     val,
			Count:     4,
			AutoFocus: true,
			TestID:    "pin",
			OnChange: func(v string) {
				cur = v
				setVal(v)
			},
			OnComplete: func(v string) { completed = v },
		})
	}, 50, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	h.Type("123")
	if cur != "123" || completed != "" {
		t.Fatalf("unexpected partial pin cur=%q completed=%q", cur, completed)
	}
	h.Press(term.KeyBackspace)
	if cur != "12" {
		t.Fatalf("expected backspace to produce 12, got %q", cur)
	}
	h.Paste("98")
	if completed != "1298" {
		t.Fatalf("expected completed pin 1298 after paste, got %q (cur=%q)", completed, cur)
	}
}

func TestSkeletonLoadingAndReveal(t *testing.T) {
	loading := true
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		isLoad, setLoad := matrix.UseState(c, loading)
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyEnter {
				setLoad(false)
			}
		})
		return ui.Skeleton(ui.SkeletonProps{
			Loading: &isLoad,
			Lines:   3,
			Title:   true,
			Width:   20,
			TestID:  "skel",
		}, matrix.Text("Loaded content"))
	}, 40, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	before := h.ScreenText()
	if strings.Contains(before, "Loaded content") || !strings.ContainsAny(before, "▒▓") {
		t.Fatalf("expected shimmer skeleton before load:\n%s", before)
	}
	h.AdvanceClock(200 * time.Millisecond)
	h.Press(term.KeyEnter)
	if !h.Contains("Loaded content") || strings.ContainsAny(h.ScreenText(), "▒▓") {
		t.Fatalf("expected children after Loading=false:\n%s", h.ScreenText())
	}
}

func TestStepperNavigationAndGuards(t *testing.T) {
	canceled := false
	lastChange := ""
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		blocked, setBlocked := matrix.UseState(c, false)
		return ui.Stepper(ui.StepperProps{
			ShowCancel: true,
			TestID:     "wiz",
			Steps: []ui.StepperStep{
				{
					ID:    "s1",
					Title: "Account",
					Render: func(sc ui.StepperContext) matrix.Node {
						return matrix.Text(fmt.Sprintf("Step %d of %d", sc.Active+1, sc.Total))
					},
				},
				{
					ID:    "s2",
					Title: "Confirm",
					AllowNext: func() *bool {
						v := !blocked
						_ = setBlocked
						return &v
					}(),
					Render: func(sc ui.StepperContext) matrix.Node {
						return matrix.Text("Ready to finish")
					},
				},
			},
			OnChange: func(prev, next int) {
				lastChange = fmt.Sprintf("%d->%d", prev, next)
			},
			OnCancel: func(active int) {
				canceled = true
			},
		})
	}, 70, 14)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("Step 1 of 2") {
		t.Fatalf("expected step 1 content:\n%s", h.ScreenText())
	}
	h.ClickTestID("wiz-next")
	if lastChange != "0->1" || !h.Contains("Ready to finish") {
		t.Fatalf("expected step 2 after Next click, lastChange=%q:\n%s", lastChange, h.ScreenText())
	}
	h.ClickTestID("wiz-cancel")
	if !canceled || !h.Contains("Step 1 of 2") {
		t.Fatalf("expected Cancel to return to step 1, canceled=%v:\n%s", canceled, h.ScreenText())
	}
}

func TestTypewriterDeterministicClock(t *testing.T) {
	completed := false
	var lastTyped string
	h, err := matrix.NewTestApp(func(c *matrix.Ctx) matrix.Node {
		return ui.Typewriter(ui.TypewriterProps{
			Lines:      []string{"Hi!"},
			Speed:      10 * time.Millisecond,
			OnType:     func(_ int, txt string) { lastTyped = txt },
			OnComplete: func() { completed = true },
		})
	}, 30, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	h.AdvanceClock(45 * time.Millisecond)
	if lastTyped != "Hi!" || !completed {
		t.Fatalf("expected typewriter completion after 45ms, lastTyped=%q completed=%v:\n%s", lastTyped, completed, h.ScreenText())
	}
}
