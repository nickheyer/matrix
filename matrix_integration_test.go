package matrix_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/anim"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/testutil"
	"github.com/nickheyer/matrix/ui"
)

func TestEndToEndCounterTextInputAndDevTools(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		count, setCount := matrix.UseState(c, 0)
		name, setName := matrix.UseState(c, "")

		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Gap: 1, Padding: style.Pad(1)}},
			matrix.Text(fmt.Sprintf("Count=%d Name=%s", count, name)),
			ui.TextInput(ui.TextInputProps{
				Value:     name,
				FocusID:   "name-input",
				AutoFocus: true,
				TestID:    "name-input",
				OnChange:  setName,
			}),
			ui.Button(ui.ButtonProps{
				Label:   "Increment",
				TestID:  "inc-btn",
				Variant: ui.VariantPrimary,
				OnClick: func() { setCount(count + 1) },
			}),
		)
	}

	h, err := testutil.New(app, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Type directly into auto-focused TextInput
	h.Type("Matrix")
	if !h.Contains("Count=0 Name=Matrix") {
		t.Fatalf("expected typed text on screen, got:\n%s", h.ScreenText())
	}

	// Click button by TestID
	if !h.ClickTestID("inc-btn") {
		t.Fatal("inc-btn not found")
	}
	if !h.Contains("Count=1 Name=Matrix") {
		t.Fatalf("expected Count=1 after button click, got:\n%s", h.ScreenText())
	}

	// Toggle F12 DevTools live overlay and verify all perf metrics fit cleanly without clipping!
	h.Press(term.KeyF12)
	if !h.Engine().DevToolsOpen() || !h.Contains("Matrix DevTools") {
		t.Fatalf("expected F12 DevTools overlay to open, got:\n%s", h.ScreenText())
	}
	for _, want := range []string{"DRAW", "CACHE", "Cap ~", "Goroutines", "MB", "Bailed"} {
		if !h.Contains(want) {
			t.Fatalf("expected unclipped DevTools metric %q, got:\n%s", want, h.ScreenText())
		}
	}

	// Drag DevTools floating panel from bottom-right toward top-left!
	panelBefore := h.FindByTestID("devtools-panel")
	dragBar := h.FindByTestID("devtools-dragbar")
	if panelBefore == nil || dragBar == nil {
		t.Fatalf("expected devtools-panel and devtools-dragbar nodes")
	}
	origX, origY := panelBefore.Rect.X, panelBefore.Rect.Y
	barX, barY := dragBar.Rect.X+5, dragBar.Rect.Y
	h.Drag(barX, barY, barX-5, barY-8)

	panelAfter := h.FindByTestID("devtools-panel")
	if panelAfter.Rect.X >= origX && panelAfter.Rect.Y >= origY {
		t.Fatalf("expected DevTools panel to move when dragged: before=(%d,%d) after=(%d,%d)",
			origX, origY, panelAfter.Rect.X, panelAfter.Rect.Y)
	}

	// Clicking the × close button inside the draggable header must close DevTools!
	if !h.ClickTestID("devtools-close") {
		t.Fatal("devtools-close button not found")
	}
	if h.Engine().DevToolsOpen() {
		t.Fatal("expected clicking × button to close DevTools overlay")
	}
}

func TestVirtualTableOneMillionRowsAt60FPS(t *testing.T) {
	const oneMillion = 1_000_000
	app := func(c *matrix.Ctx) matrix.Node {
		sel, setSel := matrix.UseState(c, 0)
		return ui.VirtualTable(ui.VirtualTableProps{
			RowCount:  oneMillion,
			Selected:  sel,
			AutoFocus: true,
			Style:     style.Style{Width: style.Pct(100), Height: style.Pct(100), Border: style.BorderRounded},
			Columns: []ui.Column{
				{Key: "id", Title: "ID", Width: style.Cells(10)},
				{Key: "name", Title: "NAME", FlexGrow: 1},
			},
			OnSelect: setSel,
			CellValue: func(row int, col string) (string, style.Color, style.TextAttr) {
				if col == "id" {
					return fmt.Sprintf("#%d", row), style.NoColor, style.AttrNone
				}
				return fmt.Sprintf("million-row-service-%d", row), style.NoColor, style.AttrNone
			},
		})
	}

	start := time.Now()
	h, err := testutil.New(app, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	mountDur := time.Since(start)

	if !h.Contains("million-row-service-0") {
		t.Fatalf("expected row 0 rendered, got:\n%s", h.ScreenText())
	}
	// Jump straight to row 999,999 with End key!
	h.Press(term.KeyEnd)
	if !h.Contains("million-row-service-999999") {
		t.Fatalf("expected row 999999 rendered after End key, got:\n%s", h.ScreenText())
	}
	if mountDur > 200*time.Millisecond {
		t.Fatalf("1,000,000-row table mount took unexpectedly long: %v", mountDur)
	}
}

func TestCommandPaletteFuzzyExecution(t *testing.T) {
	executed := false
	app := func(c *matrix.Ctx) matrix.Node {
		open, setOpen := matrix.UseState(c, false)
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Matches("ctrl+k") {
				ev.StopPropagation()
				setOpen(true)
			}
		})
		return matrix.Box(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.Text("Main App"),
			ui.CommandPalette(ui.CommandPaletteProps{
				Open:    open,
				OnClose: func() { setOpen(false) },
				Commands: []ui.Command{
					{ID: "noop", Category: "Other", Title: "Do Nothing", Run: func() {}},
					{ID: "deploy", Category: "Cluster", Title: "Deploy Canary Build", Run: func() { executed = true }},
				},
			}),
		)
	}

	h, err := testutil.New(app, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	h.SendKey(term.KeyEvent{Key: term.KeyRune, Rune: 'k', Mod: term.ModCtrl})
	if !h.Contains("Command Palette") {
		t.Fatalf("expected Command Palette open, screen:\n%s", h.ScreenText())
	}
	h.Type("dply") // fuzzy subsequence for "Deploy"!
	if !h.Contains("Deploy Canary Build") {
		t.Fatalf("expected fuzzy match for Deploy Canary Build, got:\n%s", h.ScreenText())
	}
	h.Press(term.KeyEnter)
	if !executed {
		t.Fatal("expected Enter to execute fuzzy-matched command")
	}
}

func TestUseSpringConvergesCleanly(t *testing.T) {
	var setTarget func(float64)
	app := func(c *matrix.Ctx) matrix.Node {
		target, setT := matrix.UseState(c, 0.0)
		setTarget = setT
		val := matrix.UseSpring(c, target, anim.SpringSnappy)
		return matrix.Text(fmt.Sprintf("spring=%.2f", val))
	}

	h, err := testutil.New(app, 40, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	setTarget(100.0)
	h.Flush()
	for i := 0; i < 60; i++ {
		h.Step(16 * time.Millisecond)
	}
	if !strings.Contains(h.ScreenText(), "spring=100.00") {
		t.Fatalf("expected spring to converge to 100.00, got: %q", strings.TrimSpace(h.ScreenText()))
	}
}

func TestToastDoesNotBlockUnderlyingClicksAndDismisses(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		clicks, setClicks := matrix.UseState(c, 0)
		toasts, setToasts := matrix.UseState(c, []ui.Toast{})

		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Gap: 1, Padding: style.Pad(1)}},
			matrix.Text(fmt.Sprintf("UnderlyingClicks=%d", clicks)),
			ui.Button(ui.ButtonProps{
				Label:   "Emit Toast",
				TestID:  "emit-toast",
				Variant: ui.VariantPrimary,
				OnClick: func() {
					setToasts([]ui.Toast{{
						ID:      "t1",
						Title:   "Live Notice",
						Message: "Click me to dismiss",
						Variant: ui.VariantInfo,
						OnDismiss: func() {
							setToasts(nil)
						},
					}})
				},
			}),
			ui.Button(ui.ButtonProps{
				Label:   "Click Me While Toast Visible",
				TestID:  "under-btn",
				Variant: ui.VariantSuccess,
				OnClick: func() { setClicks(clicks + 1) },
			}),
			ui.ToastStack(toasts),
		)
	}

	h, err := testutil.New(app, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Emit toast
	if !h.ClickTestID("emit-toast") {
		t.Fatal("emit-toast not found")
	}
	if !h.Contains("Live Notice") {
		t.Fatalf("expected toast visible, got:\n%s", h.ScreenText())
	}

	// Clicking an underlying button MUST still work while the toast Portal is mounted!
	if !h.ClickTestID("under-btn") {
		t.Fatal("under-btn not found")
	}
	if !h.Contains("UnderlyingClicks=1") {
		t.Fatalf("expected underlying button click to pass through toast Portal, got:\n%s", h.ScreenText())
	}

	// Clicking the toast card itself (top-right corner: right=2, width=38 -> x around 75, y=2) dismisses it!
	h.Click(75, 2)
	if h.Contains("Live Notice") {
		t.Fatalf("expected clicking toast card to dismiss it, got:\n%s", h.ScreenText())
	}
}

func TestCommandPaletteScrollingAndHover(t *testing.T) {
	cmds := make([]ui.Command, 15)
	for i := range cmds {
		idx := i
		cmds[i] = ui.Command{
			ID:       fmt.Sprintf("cmd-%d", idx),
			Category: "Cat",
			Title:    fmt.Sprintf("Action Number %02d", idx),
		}
	}

	app := func(c *matrix.Ctx) matrix.Node {
		return ui.CommandPalette(ui.CommandPaletteProps{
			Open:     true,
			Commands: cmds,
		})
	}

	h, err := testutil.New(app, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Initially shows items 00..09, NOT 14.
	if !h.Contains("Action Number 00") || h.Contains("Action Number 14") {
		t.Fatalf("expected initial viewport 00..09, got:\n%s", h.ScreenText())
	}

	// Arrow down 12 times -> must scroll viewport so Action Number 12 is visible and highlighted!
	for i := 0; i < 12; i++ {
		h.Press(term.KeyDown)
	}
	if !h.Contains("Action Number 12") || !h.Contains("(13/15)") {
		t.Fatalf("expected scrolled viewport showing Action Number 12 (13/15), got:\n%s", h.ScreenText())
	}

	// Wheel up scrolls back up and keeps selection bounded in visible window.
	h.WheelUp(50, 12)
	h.WheelUp(50, 12)
	h.WheelUp(50, 12)
	if !h.Contains("(10/15)") && !h.Contains("(11/15)") && !h.Contains("(12/15)") {
		t.Fatalf("expected wheel scroll to keep selection bounded in window, got:\n%s", h.ScreenText())
	}

	// PageUp jumps back to the top (1/15), then hovering row index 2 (y=11) highlights 3/15.
	h.Press(term.KeyPageUp)
	if !h.Contains("(1/15)") {
		t.Fatalf("expected PageUp to jump to 1/15, got:\n%s", h.ScreenText())
	}
	h.Hover(50, 11) // 3rd visible row (y=9 is row 0, y=10 is row 1, y=11 is row 2 -> 3/15)
	if !h.Contains("(3/15)") {
		t.Fatalf("expected mouse hover at y=11 to highlight row 3/15, got:\n%s", h.ScreenText())
	}
}

func TestInteractiveScrollbarArrowsTrackClickAndOffAxisDrag(t *testing.T) {
	const totalRows = 100_000
	app := func(c *matrix.Ctx) matrix.Node {
		sel, setSel := matrix.UseState(c, 0)
		return ui.VirtualTable(ui.VirtualTableProps{
			RowCount:  totalRows,
			Selected:  sel,
			AutoFocus: true,
			Style:     style.Style{Width: style.Pct(100), Height: style.Pct(100)},
			Columns: []ui.Column{
				{Key: "id", Title: "ID", Width: style.Cells(10)},
				{Key: "name", Title: "NAME", FlexGrow: 1},
			},
			OnSelect: setSel,
			CellValue: func(row int, col string) (string, style.Color, style.TextAttr) {
				if col == "id" {
					return fmt.Sprintf("#%d", row), style.NoColor, style.AttrNone
				}
				return fmt.Sprintf("scroll-row-%06d", row), style.NoColor, style.AttrNone
			},
		})
	}

	h, err := testutil.New(app, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	sb := h.FindByTestID("table-scrollbar")
	if sb == nil || sb.Rect.Empty() {
		t.Fatalf("expected table-scrollbar node mounted with non-empty Rect")
	}
	sx := sb.Rect.X
	topArrowY := sb.Rect.Y
	botArrowY := sb.Rect.Y + sb.Rect.H - 1

	// 1. Click ▼ arrow -> scrolls down by 1 (scroll-row-000000 leaves top, scroll-row-000001 becomes first row).
	h.Click(sx, botArrowY)
	if h.Contains("scroll-row-000000") || !h.Contains("scroll-row-000001") {
		t.Fatalf("expected ▼ arrow click to advance scroll by 1, got:\n%s", h.ScreenText())
	}

	// 2. Click ▲ arrow -> scrolls back up to scroll-row-000000!
	h.Click(sx, topArrowY)
	if !h.Contains("scroll-row-000000") {
		t.Fatalf("expected ▲ arrow click to scroll back to row 0, got:\n%s", h.ScreenText())
	}

	// 3. Click mid-track -> jumps right to ~50% (~row 50,000)!
	midY := sb.Rect.Y + sb.Rect.H/2
	h.Click(sx, midY)
	if h.Contains("scroll-row-000000") || h.Contains("scroll-row-099999") {
		t.Fatalf("expected mid-track click to jump near middle of 100k dataset, got:\n%s", h.ScreenText())
	}

	// 4. Drag thumb to bottom of track while cursor drifts 25 cells LEFT off the scrollbar (tests Pointer Capture!).
	h.Drag(sx, midY, sx-25, botArrowY-1)
	if !h.Contains("scroll-row-099999") {
		t.Fatalf("expected off-axis pointer-captured thumb drag to reach bottom row 099999, got:\n%s", h.ScreenText())
	}
}

func TestTextAreaMouseWheelScrollsFreely(t *testing.T) {
	var sb strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&sb, "editor-line-%02d\n", i)
	}
	code := sb.String()

	app := func(c *matrix.Ctx) matrix.Node {
		val, setVal := matrix.UseState(c, code)
		return ui.TextArea(ui.TextAreaProps{
			Value:       val,
			LineNumbers: true,
			Style:       style.Style{Width: style.Pct(100), Height: style.Pct(100), Border: style.BorderNone},
			OnChange:    setVal,
		})
	}

	h, err := testutil.New(app, 60, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if !h.Contains("editor-line-01") || h.Contains("editor-line-20") {
		t.Fatalf("expected lines 01..10 visible initially, got:\n%s", h.ScreenText())
	}

	// Scroll down via mouse wheel while cursor stays on line 0 — must NOT snap back to line 01!
	for i := 0; i < 4; i++ {
		h.WheelDown(20, 5)
	}
	if h.Contains("editor-line-01") || !h.Contains("editor-line-15") {
		t.Fatalf("expected mouse wheel scroll to advance TextArea viewport past line 01, got:\n%s", h.ScreenText())
	}
}

func TestDefaultTextWrapsInModalAndOverflowTooltipRevealsTruncatedText(t *testing.T) {
	fullLog := "upstream connection pool exhausted on cluster-us-west-2b after 3 retries"
	app := func(c *matrix.Ctx) matrix.Node {
		showModal, setShowModal := matrix.UseState(c, false)
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Padding: style.Pad(1), Gap: 1}},
			matrix.Box(
				matrix.HostProps{Style: style.Style{Width: style.Cells(30), Height: style.Cells(1)}},
				matrix.TextProps(fullLog, matrix.HostProps{
					TestID: "truncated-line",
					Style:  style.Style{TextWrap: style.WrapTruncate},
				}),
			),
			ui.Button(ui.ButtonProps{
				Label:   "Open Summary",
				TestID:  "open-modal",
				OnClick: func() { setShowModal(true) },
			}),
			ui.Modal(
				ui.ModalProps{
					Open:    showModal,
					Title:   "Confirmation",
					Width:   style.Cells(42),
					OnClose: func() { setShowModal(false) },
				},
				// Default TextWrap (WrapWord) must wrap cleanly inside narrow modal with ZERO lost chars!
				matrix.Text("Role: Site Reliability Engineer • Telemetry: true • Alerts: true"),
			),
		)
	}

	h, err := testutil.New(app, 80, 22)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// 1. Truncated single-line text shows "…" initially and omits the tail.
	if h.Contains("after 3 retries") || !h.Contains("…") {
		t.Fatalf("expected truncated line with ellipsis initially:\n%s", h.ScreenText())
	}

	// 2. Hovering the truncated text and waiting 250ms reveals the automatic core Full Text tooltip!
	tn := h.FindByTestID("truncated-line")
	if tn == nil || !tn.Truncated {
		t.Fatalf("expected truncated-line node with Truncated=true, got %+v", tn)
	}
	h.Hover(tn.Rect.X+2, tn.Rect.Y)
	h.AdvanceClock(250 * time.Millisecond)
	if !h.Contains("Full Text") || !h.Contains("cluster-us-west-2b") || !h.Contains("retries") {
		t.Fatalf("expected hover overflow tooltip to reveal full untruncated text:\n%s", h.ScreenText())
	}

	// 3. Moving mouse away dismisses the tooltip immediately.
	h.Hover(70, 18)
	if h.Contains("Full Text") {
		t.Fatalf("expected moving mouse away to dismiss overflow tooltip:\n%s", h.ScreenText())
	}

	// 4. Opening narrow modal wraps prose by default — "Alerts: true" is completely intact!
	if !h.ClickTestID("open-modal") {
		t.Fatal("open-modal not found")
	}
	if !h.Contains("Alerts: true") {
		t.Fatalf("expected default WrapWord inside narrow Modal to preserve full 'Alerts: true':\n%s", h.ScreenText())
	}
}

func BenchmarkVirtualTable1MillionRowsScroll(b *testing.B) {
	app := func(c *matrix.Ctx) matrix.Node {
		sel, setSel := matrix.UseState(c, 0)
		return ui.VirtualTable(ui.VirtualTableProps{
			RowCount:  1_000_000,
			Selected:  sel,
			AutoFocus: true,
			Style:     style.Style{Width: style.Pct(100), Height: style.Pct(100)},
			Columns: []ui.Column{
				{Key: "id", Title: "ID", Width: style.Cells(10)},
				{Key: "name", Title: "NAME", FlexGrow: 1},
			},
			OnSelect: setSel,
			CellValue: func(row int, col string) (string, style.Color, style.TextAttr) {
				if col == "id" {
					return fmt.Sprintf("#%d", row), style.NoColor, style.AttrNone
				}
				return fmt.Sprintf("svc-%d", row), style.NoColor, style.AttrNone
			},
		})
	}
	h, err := testutil.New(app, 120, 40)
	if err != nil {
		b.Fatal(err)
	}
	defer h.Close()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.Press(term.KeyDown)
	}
}
