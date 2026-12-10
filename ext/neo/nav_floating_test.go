package neo_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/ext/neo"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
)

func TestTabsCollapseAndStepper(t *testing.T) {
	closedTab := ""
	activeTab := "one"
	guardAllow := false
	cancelledStep := -1

	app := func(c *matrix.Ctx) matrix.Node {
		tab, setTab := matrix.UseState(c, activeTab)
		activeTab = tab
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			matrix.Col(
				matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.Pad(1), Width: style.Pct(100)}},
				neo.Tabs(neo.TabsProps{
					ActiveID: tab,
					Closable: true,
					TestID:   "tabs",
					OnChange: setTab,
					OnClose:  func(id string) { closedTab = id },
					Items: []neo.TabItem{
						{ID: "one", Label: "First", Badge: "1", Content: matrix.Text("PanelOne")},
						{ID: "two", Label: "Second", Content: matrix.Text("PanelTwo")},
						{ID: "dis", Label: "Disabled", Disabled: true},
					},
				}),
				neo.Accordion(neo.AccordionProps{
					OpenID:  "a1",
					Divider: true,
					TestID:  "acc",
					Items: []neo.AccordionItem{
						{ID: "a1", Label: "AccOne", Description: "Desc1", Content: matrix.Text("AccBody1")},
						{ID: "a2", Label: "AccTwo", Content: matrix.Text("AccBody2")},
					},
				}),
				neo.Stepper(neo.StepperProps{
					ShowCancel: true,
					TestID:     "stp",
					OnBeforeStep: func(cur, next int) bool {
						if cur == 0 && next == 1 && !guardAllow {
							return false
						}
						return true
					},
					OnCancel: func(a int) { cancelledStep = a },
					Steps: []neo.StepperStep{
						{Title: "S1", Description: "Intro", Render: func(_ neo.StepperContext) matrix.Node { return matrix.Text("Step1Body") }},
						{Title: "S2", Render: func(_ neo.StepperContext) matrix.Node { return matrix.Text("Step2Body") }},
						{Title: "S3", Render: func(_ neo.StepperContext) matrix.Node { return matrix.Text("Step3Body") }},
					},
				}),
			),
		)
	}

	h, err := matrixtest.New(app, 80, 44)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Tabs: click Second, close First, arrow navigation.
	if !h.Contains("PanelOne") {
		t.Fatalf("expected PanelOne initially:\n%s", h.ScreenText())
	}
	h.ClickTestID("tabs-tab-two")
	if activeTab != "two" || !h.Contains("PanelTwo") {
		t.Fatalf("expected PanelTwo after click:\n%s", h.ScreenText())
	}
	h.ClickTestID("tabs-close-one")
	if closedTab != "one" {
		t.Fatalf("expected closedTab='one', got %q", closedTab)
	}

	// Accordion: AccBody1 open initially; clicking AccTwo collapses AccOne and opens AccBody2.
	if !h.Contains("AccBody1") {
		t.Fatalf("expected AccBody1 open:\n%s", h.ScreenText())
	}
	h.ClickTestID("acc-a2-trigger")
	h.AdvanceClock(400 * time.Millisecond) // 300ms reference collapse transition
	if h.Contains("AccBody1") || !h.Contains("AccBody2") {
		t.Fatalf("accordion failed to switch open item:\n%s", h.ScreenText())
	}

	// Stepper: OnBeforeStep guard blocks Next when guardAllow=false.
	if !h.Contains("Step1Body") {
		t.Fatalf("expected Step1Body:\n%s", h.ScreenText())
	}
	h.ClickTestID("stp-next")
	if !h.Contains("Step1Body") {
		t.Fatal("OnBeforeStep should have blocked transition to step 2")
	}
	guardAllow = true
	h.ClickTestID("stp-next")
	if !h.Contains("Step2Body") {
		t.Fatalf("expected Step2Body after guard unlocked:\n%s", h.ScreenText())
	}
	h.ClickTestID("stp-prev")
	if !h.Contains("Step1Body") {
		t.Fatalf("expected Step1Body after Previous:\n%s", h.ScreenText())
	}
	h.ClickTestID("stp-progress-mark-2")
	if !h.Contains("Step3Body") {
		t.Fatalf("expected Step3Body after clicking progress mark 2:\n%s", h.ScreenText())
	}
	h.ClickTestID("stp-cancel")
	if cancelledStep != 2 {
		t.Fatalf("expected cancelledStep=2, got %d", cancelledStep)
	}
}

func TestFloatingDialogDrawerNotificationsTooltipAndMenu(t *testing.T) {
	confirmed := false
	menuChoice := ""

	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.NotificationProvider(
				neo.NotificationProviderProps{
					Placement:   neo.PlacementTopEnd,
					DefaultDur:  1000 * time.Millisecond,
					StackTestID: "notif-stack",
				},
				matrix.FC0(func(c *matrix.Ctx) matrix.Node {
					notifs := neo.UseNotifications(c)
					dlgOpen, setDlgOpen := matrix.UseState(c, false)
					drwOpen, setDrwOpen := matrix.UseState(c, false)

					return matrix.Col(
						matrix.HostProps{Style: style.Style{Gap: 1, Padding: style.Pad(2)}},
						matrix.Row(
							matrix.HostProps{Style: style.Style{Gap: 1}},
							neo.Tooltip(
								neo.TooltipProps{
									Text:   "HelpfulTip",
									Delay:  100 * time.Millisecond,
									TestID: "tip",
								},
								neo.Button(neo.ButtonProps{
									Label:   "OpenDlg",
									Text:    true,
									TestID:  "open-dlg",
									OnClick: func() { setDlgOpen(true) },
								}),
							),
							neo.Button(neo.ButtonProps{
								Label:   "OpenDrw",
								Text:    true,
								TestID:  "open-drw",
								OnClick: func() { setDrwOpen(true) },
							}),
							neo.Button(neo.ButtonProps{
								Label:   "Toast",
								Text:    true,
								TestID:  "emit-toast",
								OnClick: func() { notifs.Success("Saved", "ToastBody") },
							}),
							neo.Menu(neo.MenuProps{
								TestID:  "menu",
								Trigger: neo.Button(neo.ButtonProps{Label: "Actions", Text: true}),
								Items: []neo.MenuItem{
									{ID: "edit", Label: "Edit", Shortcut: "E", OnSelect: func() { menuChoice = "edit" }},
									{Divider: true},
									{ID: "del", Label: "Delete", Color: neo.ColorError, OnSelect: func() { menuChoice = "del" }},
								},
							}),
						),
						neo.DialogConfirm(neo.DialogConfirmProps{
							Open:        dlgOpen,
							Title:       "ConfirmSave",
							Message:     "Proceed with changes?",
							Destructive: true,
							TestID:      "dlg",
							OnConfirm:   func() { confirmed = true; setDlgOpen(false) },
							OnCancel:    func() { setDlgOpen(false) },
						}),
						neo.Drawer(neo.DrawerProps{
							Open:      drwOpen,
							Title:     "SideDrawer",
							Placement: neo.PlacementRight,
							TestID:    "drw",
							OnClose:   func() { setDrwOpen(false) },
						}, matrix.Text("DrawerContent")),
					)
				}),
			),
		)
	}

	h, err := matrixtest.New(app, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Tooltip hover + AdvanceClock.
	openDlgNode := h.FindByTestID("open-dlg")
	h.Hover(openDlgNode.Rect.X+1, openDlgNode.Rect.Y)
	h.AdvanceClock(150 * time.Millisecond)
	if !h.Contains("HelpfulTip") {
		t.Fatalf("expected Tooltip after hover delay:\n%s", h.ScreenText())
	}
	h.Hover(0, 0)

	// DialogConfirm open & confirm.
	h.ClickTestID("open-dlg")
	if !h.Contains("ConfirmSave") || !h.Contains("Proceed with changes?") {
		t.Fatalf("expected DialogConfirm open:\n%s", h.ScreenText())
	}
	h.ClickTestID("dlg-confirm")
	if !confirmed || h.Contains("ConfirmSave") {
		t.Fatalf("expected DialogConfirm closed and confirmed=%v", confirmed)
	}

	// Drawer open & Escape close.
	h.ClickTestID("open-drw")
	h.AdvanceClock(450 * time.Millisecond) // reference drawer slide-in (400ms)
	if !h.Contains("SideDrawer") || !h.Contains("DrawerContent") {
		t.Fatalf("expected Drawer open:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEscape)
	h.AdvanceClock(250 * time.Millisecond) // reference drawer slide-out (200ms)
	if h.Contains("DrawerContent") {
		t.Fatalf("expected Escape to close Drawer:\n%s", h.ScreenText())
	}

	// Notification push & auto-expire via FakeClock.
	h.ClickTestID("emit-toast")
	h.AdvanceClock(650 * time.Millisecond) // reference toast fly-in (600ms)
	if !h.Contains("ToastBody") {
		t.Fatalf("expected ToastBody visible:\n%s", h.ScreenText())
	}
	h.AdvanceClock(1000 * time.Millisecond) // expires at 1000ms, then plays the 600ms reference exit
	if h.Contains("ToastBody") {
		t.Fatalf("expected toast to auto-expire after duration:\n%s", h.ScreenText())
	}

	// Menu open, Down/Enter selection.
	h.ClickTestID("menu-trigger")
	if !h.Contains("Delete") {
		t.Fatalf("expected Menu items:\n%s", h.ScreenText())
	}
	h.Press(term.KeyDown)
	h.Press(term.KeyEnter)
	if menuChoice != "del" {
		t.Fatalf("expected menuChoice='del', got %q", menuChoice)
	}
}

func TestNotificationsFocusAndDynamicTooltip(t *testing.T) {
	var dismissedIDs []string
	var stickyID string
	var negDurID string
	var autoID string

	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.NotificationProvider(
				neo.NotificationProviderProps{
					Placement:   neo.PlacementTopEnd,
					DefaultDur:  900 * time.Millisecond,
					StackTestID: "nstack",
				},
				matrix.FC0(func(c *matrix.Ctx) matrix.Node {
					notifs := neo.UseNotifications(c)
					dlgClosableOpen, setDlgClosableOpen := matrix.UseState(c, false)
					dlgNoCloseOpen, setDlgNoCloseOpen := matrix.UseState(c, false)
					drwOpen, setDrwOpen := matrix.UseState(c, false)
					menuOpen, setMenuOpen := matrix.UseState(c, false)

					return matrix.Col(
						matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), JustifyContent: style.JustifySpaceBetween, Padding: style.Pad(1)}},
						matrix.Row(
							matrix.HostProps{Style: style.Style{Gap: 1}},
							neo.Button(neo.ButtonProps{
								Label:   "FocusAnchor",
								FocusID: "focus-anchor",
								TestID:  "focus-anchor",
							}),
							neo.Button(neo.ButtonProps{
								Label:  "PushNotifs",
								TestID: "push-notifs",
								OnClick: func() {
									stickyID = notifs.Push(neo.NotificationItem{
										Title:     "StickyTitle",
										Subtitle:  "StickySub",
										Content:   "StickyBody",
										Sticky:    true,
										OnDismiss: func(id string) { dismissedIDs = append(dismissedIDs, id) },
									})
									negDurID = notifs.Push(neo.NotificationItem{
										Title:     "NegDurTitle",
										Content:   "NegDurBody",
										Duration:  -1,
										OnDismiss: func(id string) { dismissedIDs = append(dismissedIDs, id) },
									})
									autoID = notifs.Push(neo.NotificationItem{
										Title:     "AutoTitle",
										Subtitle:  "AutoSub",
										Content:   "AutoBody",
										OnDismiss: func(id string) { dismissedIDs = append(dismissedIDs, id) },
									})
								},
							}),
							neo.Button(neo.ButtonProps{
								Label:   "DlgClose",
								TestID:  "open-dlg-c",
								OnClick: func() { setDlgClosableOpen(true) },
							}),
							neo.Button(neo.ButtonProps{
								Label:   "DlgNoClose",
								TestID:  "open-dlg-nc",
								OnClick: func() { setDlgNoCloseOpen(true) },
							}),
							neo.Button(neo.ButtonProps{
								Label:   "DrwFocus",
								TestID:  "open-drw-f",
								OnClick: func() { setDrwOpen(true) },
							}),
							neo.Menu(neo.MenuProps{
								Open:         &menuOpen,
								OnOpenChange: setMenuOpen,
								TestID:       "fmenu",
								Trigger:      neo.Button(neo.ButtonProps{Label: "MenuBtn", TestID: "menu-btn"}),
								Items: []neo.MenuItem{
									{ID: "one", Label: "One"},
								},
							}),
							neo.Button(neo.ButtonProps{
								Label:   "OpenMenuProg",
								FocusID: "open-menu-prog",
								TestID:  "open-menu-prog",
								OnClick: func() { setMenuOpen(true) },
							}),
						),
						neo.Tooltip(
							neo.TooltipProps{
								Text:      "Line one\nLine two\nLine three\nLine four\nLine five",
								Delay:     -1,
								Placement: neo.PlacementBottomStart,
								TestID:    "tall-tip",
							},
							neo.Button(neo.ButtonProps{Label: "BottomAnchor", TestID: "bottom-anchor"}),
						),
						neo.Dialog(neo.DialogProps{
							Open:    dlgClosableOpen,
							Title:   "ClosableDlg",
							TestID:  "cdlg",
							OnClose: func() { setDlgClosableOpen(false) },
						}, matrix.Text("CDlgBody")),
						neo.Dialog(neo.DialogProps{
							Open:     dlgNoCloseOpen,
							Title:    "NoCloseDlg",
							Closable: func() *bool { b := false; return &b }(),
							TestID:   "ncdlg",
							OnClose:  func() { setDlgNoCloseOpen(false) },
						}, matrix.Text("NCDlgBody")),
						neo.Drawer(neo.DrawerProps{
							Open:    drwOpen,
							Title:   "FocusDrw",
							TestID:  "fdrw",
							OnClose: func() { setDrwOpen(false) },
						}, matrix.Text("FDrwBody")),
					)
				}),
			),
		)
	}

	h, err := matrixtest.New(app, 120, 26)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// 1. Notifications: Subtitle, Sticky, Duration < 0, DefaultDur expiration, and OnDismiss firing!
	h.ClickTestID("push-notifs")
	h.AdvanceClock(650 * time.Millisecond) // reference toast fly-in (600ms)
	if front := h.FindByText("AutoTitle"); front != nil {
		h.Hover(front.Rect.X+1, front.Rect.Y) // the collapsed pile expands on hover
	}
	if !h.Contains("StickySub") || !h.Contains("AutoSub") || !h.Contains("NegDurBody") {
		t.Fatalf("expected Subtitle and toast bodies:\n%s", h.ScreenText())
	}
	// Hovering paused the timers (reference pauseOnHover); leaving resumes them after the
	// reference 900ms, then AutoBody expires with its remaining 250ms and plays its 600ms exit.
	h.Hover(0, 0)
	h.AdvanceClock(1900 * time.Millisecond)
	if h.Contains("AutoBody") {
		t.Fatalf("expected Duration==0 toast to auto-expire using DefaultDur:\n%s", h.ScreenText())
	}
	if front := h.FindByText("NegDurTitle"); front != nil {
		h.Hover(front.Rect.X+1, front.Rect.Y) // expand the collapsed pile again
	}
	if !h.Contains("StickyBody") || !h.Contains("NegDurBody") {
		t.Fatalf("expected Sticky and Duration<0 toasts to remain open:\n%s", h.ScreenText())
	}
	if len(dismissedIDs) != 1 || dismissedIDs[0] != autoID {
		t.Fatalf("expected OnDismiss for autoID=%q, got %v", autoID, dismissedIDs)
	}
	// Click close on sticky toast -> fires OnDismiss synchronously! (The hovered pile is
	// expanded so the older card's close button is reachable; it is gone after its exit.)
	h.ClickTestID(stickyID + "-close")
	if len(dismissedIDs) != 2 || dismissedIDs[1] != stickyID {
		t.Fatalf("expected OnDismiss for stickyID=%q on close click, got %v", stickyID, dismissedIDs)
	}
	h.AdvanceClock(650 * time.Millisecond)
	if h.Contains("StickyBody") || len(dismissedIDs) != 2 || dismissedIDs[1] != stickyID {
		t.Fatalf("expected OnDismiss for stickyID=%q on close click, got %v", stickyID, dismissedIDs)
	}
	// Click close on negative-duration toast as well -> fires OnDismiss and clears TopEnd overlay.
	h.ClickTestID(negDurID + "-close")
	h.AdvanceClock(650 * time.Millisecond) // reference exit (600ms)
	if h.Contains("NegDurBody") || len(dismissedIDs) != 3 || dismissedIDs[2] != negDurID {
		t.Fatalf("expected OnDismiss for negDurID=%q on close click, got %v", negDurID, dismissedIDs)
	}

	// 2. Dialog & Drawer immediately trap focus inside Portal when opened!
	h.Engine().SetFocus("focus-anchor")
	h.Flush()
	h.ClickTestID("open-dlg-c")
	cdlgClose := h.FindByTestID("cdlg-close")
	if cdlgClose == nil || h.Engine().ActiveFocusID() != cdlgClose.FocusID {
		t.Fatalf("expected closable Dialog to auto-focus cdlg-close (%v) inside Portal, got %q", cdlgClose, h.Engine().ActiveFocusID())
	}
	h.Press(term.KeyEscape)

	h.Engine().SetFocus("focus-anchor")
	h.Flush()
	h.ClickTestID("open-dlg-nc")
	if got := h.Engine().ActiveFocusID(); got == "" || got == "focus-anchor" || got == "open-dlg-nc" {
		t.Fatalf("expected non-closable Dialog to move focus inside Portal, got %q", got)
	}
	h.Press(term.KeyEscape)

	h.Engine().SetFocus("focus-anchor")
	h.Flush()
	h.ClickTestID("open-drw-f")
	fdrwClose := h.FindByTestID("fdrw-close")
	if fdrwClose == nil || h.Engine().ActiveFocusID() != fdrwClose.FocusID {
		t.Fatalf("expected Drawer to auto-focus fdrw-close (%v) inside Portal, got %q", fdrwClose, h.Engine().ActiveFocusID())
	}
	h.Press(term.KeyEscape)

	// 3. Menu saves previous ActiveFocusID before opening and restores it on close!
	h.Engine().SetFocus("focus-anchor")
	h.Flush()
	h.ClickTestID("open-menu-prog")
	if got := h.Engine().ActiveFocusID(); got == "focus-anchor" || got == "open-menu-prog" {
		t.Fatalf("expected Menu overlay to acquire focus, got %q", got)
	}
	h.Press(term.KeyEscape)
	if got := h.Engine().ActiveFocusID(); got != "open-menu-prog" {
		t.Fatalf("expected Menu close to restore previous ActiveFocusID 'open-menu-prog', got %q", got)
	}

	// 4. Dynamic multi-line Tooltip height computes wrapped lines without clipping off bottom!
	anchor := h.FindByTestID("bottom-anchor")
	h.Hover(anchor.Rect.X+1, anchor.Rect.Y+1)
	tip := h.FindByTestID("tall-tip")
	if tip == nil {
		t.Fatalf("expected tall-tip rendered:\n%s", h.ScreenText())
	}
	if tip.Rect.H < 7 || tip.Rect.Y+tip.Rect.H > 26 {
		t.Fatalf("expected dynamic tall Tooltip height >= 7 inside viewport, rect=%+v", tip.Rect)
	}
	if !h.Contains("Line five") {
		t.Fatalf("expected all 5 wrapped lines visible in Tooltip:\n%s", h.ScreenText())
	}

	// 5. Concurrent push/dismiss/clear race test on NotificationProvider timersRef mutex.
	var notifHandle neo.NotificationHandle
	concApp := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.NotificationProvider(
				neo.NotificationProviderProps{DefaultDur: 50 * time.Millisecond},
				matrix.FC0(func(c *matrix.Ctx) matrix.Node {
					notifHandle = neo.UseNotifications(c)
					return matrix.Text("conc")
				}),
			),
		)
	}
	hc, err := matrixtest.New(concApp, 50, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer hc.Close()
	doneCh := make(chan struct{})
	for g := 0; g < 4; g++ {
		go func(worker int) {
			defer func() { doneCh <- struct{}{} }()
			for i := 0; i < 15; i++ {
				id := notifHandle.Push(neo.NotificationItem{
					Title:     "W",
					Content:   "C",
					Duration:  10 * time.Millisecond,
					OnDismiss: func(string) {},
				})
				if i%2 == 0 {
					notifHandle.Dismiss(id)
				}
			}
		}(g)
	}
	for i := 0; i < 4; i++ {
		<-doneCh
	}
	hc.AdvanceClock(50 * time.Millisecond)
	notifHandle.Clear()
}

func TestOverlayBorderBGAndDarkModeLegibility(t *testing.T) {
	// Verify Drawer & DialogConfirm borders use opaque pal.BG (no backdrop grey moat)
	// and DialogConfirm / NotificationStack body copy stays bright and readable in Dark mode.
	pal := neo.DefaultDarkPalette()
	app := func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(
			neo.ThemeProviderProps{InitialMode: neo.ModeDark, InitialRenderMode: neo.RenderText},
			neo.NotificationProvider(
				neo.NotificationProviderProps{Placement: neo.PlacementBottomEnd},
				matrix.FC0(func(c *matrix.Ctx) matrix.Node {
					notifs := neo.UseNotifications(c)
					sent := matrix.UseRef(c, false)
					if !sent.Current {
						sent.Current = true
						notifs.Info("ToastHead", "ToastBodyLine")
					}
					return matrix.Box(
						matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
						neo.DialogConfirm(neo.DialogConfirmProps{
							Open:    true,
							Title:   "DarkDlg",
							Message: "DarkDialogBody",
							TestID:  "dark-dlg",
						}),
						neo.Drawer(neo.DrawerProps{
							Open:      true,
							Title:     "DarkDrw",
							Placement: neo.PlacementRight,
							TestID:    "dark-drw",
						}, neo.Text(neo.TextProps{Content: "DrawerText"})),
					)
				}),
			),
		)
	}

	h, err := matrixtest.New(app, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// 1. Drawer top-left border corner must sit on pal.BG, never dimmed Backdrop.
	h.AdvanceClock(450 * time.Millisecond) // reference drawer slide-in (400ms)
	drw := h.FindByTestID("dark-drw")
	if drw == nil {
		t.Fatal("missing dark-drw")
	}
	tl := h.CellAt(drw.Rect.X, drw.Rect.Y)
	if tl.Rune != '╭' || tl.BG != pal.BG.ToStyleColor() {
		t.Fatalf("expected Drawer top-left border '╭' on pal.BG %+v, got rune=%q bg=%+v", pal.BG.ToStyleColor(), tl.Rune, tl.BG)
	}

	// 2. DialogConfirm & Toast body text in Dark mode must have high-contrast bright FG.
	for _, needle := range []string{"DarkDialogBody", "ToastBodyLine"} {
		found := false
		for y := 0; y < 30 && !found; y++ {
			row := ""
			for x := 0; x < 100; x++ {
				r := h.CellAt(x, y).Rune
				if r == 0 {
					r = ' '
				}
				row += string(r)
			}
			for x := 0; x+len(needle) <= len(row); x++ {
				if row[x:x+len(needle)] == needle {
					c := h.CellAt(x, y)
					if c.FG.Luminance() < 0.35 {
						t.Fatalf("dark mode %q rendered with unreadable dark FG %+v (lum %.3f)", needle, c.FG, c.FG.Luminance())
					}
					found = true
					break
				}
			}
		}
		if !found {
			t.Fatalf("missing %q in screen:\n%s", needle, h.ScreenText())
		}
	}
}

// Closing a Dialog or Drawer hands focus back to the control that had it before the overlay
// opened (not to whichever control registered first), unless the closing action moved focus
// somewhere itself.
func TestDialogAndDrawerReturnFocusOnClose(t *testing.T) {
	for _, kind := range []string{"dialog", "drawer"} {
		var closeTo string // focus ID the OnClose handler moves focus to, if any
		var svc matrix.RuntimeServices
		h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
			open, setOpen := matrix.UseState(c, false)
			svc = c.Services()
			onClose := func() {
				setOpen(false)
				if closeTo != "" {
					svc.SetFocus(closeTo)
				}
			}
			overlay := neo.Dialog(neo.DialogProps{Open: open, Title: "T", OnClose: onClose}, matrix.Text("body"))
			if kind == "drawer" {
				overlay = neo.Drawer(neo.DrawerProps{Open: open, Title: "T", OnClose: onClose}, matrix.Text("body"))
			}
			return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
				matrix.Col(matrix.HostProps{},
					neo.Button(neo.ButtonProps{Label: "A", FocusID: "a"}),
					neo.Button(neo.ButtonProps{Label: "B", FocusID: "b", OnClick: func() { setOpen(true) }}),
					neo.Button(neo.ButtonProps{Label: "C", FocusID: "c"}),
					overlay,
				))
		}, 80, 24)
		if err != nil {
			t.Fatal(err)
		}
		for _, explicit := range []string{"", "c"} {
			closeTo = explicit
			h.Engine().SetFocus("b")
			h.Flush()
			h.Press(term.KeyEnter)
			h.AdvanceClock(time.Second)
			if got := h.Engine().ActiveFocusID(); got == "b" {
				t.Fatalf("%s: the open overlay must take focus", kind)
			}
			h.Press(term.KeyEscape)
			h.AdvanceClock(time.Second)
			want := "b"
			if explicit != "" {
				want = explicit
			}
			if got := h.Engine().ActiveFocusID(); got != want {
				t.Fatalf("%s (OnClose focusing %q): focus after close is %q, want %q", kind, explicit, got, want)
			}
		}
		h.Close()
	}
}

// An open Menu longer than the window shows a slice of its items that follows the highlight,
// so the item Enter picks is the one on screen.
func TestMenuLongListScrollsToHighlight(t *testing.T) {
	var items []neo.MenuItem
	for i := range 30 {
		items = append(items, neo.MenuItem{ID: fmt.Sprintf("i%02d", i), Label: fmt.Sprintf("Item %02d", i)})
	}
	var got string
	open := true
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
			neo.Menu(neo.MenuProps{Items: items, Open: &open, TestID: "m", Trigger: matrix.Text("Menu"),
				OnSelect: func(it neo.MenuItem) { got = it.ID }}))
	}, 60, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Flush()
	for range 25 {
		h.Press(term.KeyDown)
	}
	if !h.Contains("Item 25") || h.Contains("Item 00") {
		t.Fatalf("the menu did not scroll to the highlighted item:\n%s", h.ScreenText())
	}
	if list := h.FindByTestID("m-list"); list == nil || list.Rect.Y+list.Rect.H > 20 {
		t.Fatalf("the open menu must fit the window, got %+v", list)
	}
	h.Press(term.KeyEnter)
	if got != "i25" {
		t.Fatalf("Enter picked %q, want i25", got)
	}
}

// A Typewriter whose Lines are replaced by fewer or shorter lines keeps running instead of
// indexing past the new ones.
func TestTypewriterSurvivesShorterLines(t *testing.T) {
	for _, mode := range []neo.TypewriterMode{neo.TypewriterWrite, neo.TypewriterDelete} {
		var setLines func([]string)
		shrunk, typed := false, ""
		h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
			lines, sl := matrix.UseState(c, []string{"one", "two", "a longer third line"})
			setLines = sl
			return neo.ThemeProvider(neo.ThemeProviderProps{InitialMode: neo.ModeLight},
				neo.Typewriter(neo.TypewriterProps{Lines: lines, Mode: mode, Infinite: true,
					Speed: 10 * time.Millisecond, DeleteSpeed: 10 * time.Millisecond, TestID: "tw",
					OnType: func(_ int, s string) {
						if shrunk && !strings.HasPrefix("x", s) {
							typed = s
						}
					}}))
		}, 60, 6)
		if err != nil {
			t.Fatal(err)
		}
		h.Flush()
		// Into the third line: writing has typed a few of its characters, deleting has
		// removed only a few of them.
		h.AdvanceClock(115 * time.Millisecond)
		setLines([]string{"x"})
		shrunk = true
		h.Flush()
		h.AdvanceClock(100 * time.Millisecond)
		if typed != "" {
			t.Fatalf("mode %d: OnType reported %q, which is not part of the new line", mode, typed)
		}
		if !h.Contains("x") && mode == neo.TypewriterWrite {
			t.Fatalf("mode %d: the new line is not being typed:\n%s", mode, h.ScreenText())
		}
		h.Close()
	}
}
