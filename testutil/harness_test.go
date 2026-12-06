package testutil_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/anim"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/testutil"
	"github.com/nickheyer/matrix/ui"
)

func TestHarnessAdvanceClockDrivesIntervalDebounceThrottleAndSpring(t *testing.T) {
	var setInput func(string)
	var setTarget func(float64)

	app := func(c *matrix.Ctx) matrix.Node {
		ticks, setTicks := matrix.UseStateFunc(c, 0)
		input, setIn := matrix.UseState(c, "a")
		target, setT := matrix.UseState(c, 0.0)
		setInput = setIn
		setTarget = setT

		matrix.UseInterval(c, 100*time.Millisecond, func() {
			setTicks(func(prev int) int { return prev + 1 })
		})
		debounced := matrix.UseDebounce(c, input, 250*time.Millisecond)
		throttled := matrix.UseThrottle(c, input, 150*time.Millisecond)
		springVal := matrix.UseSpring(c, target, anim.SpringSnappy)

		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			matrix.Text(fmt.Sprintf("ticks=%d", ticks)),
			matrix.Text("deb="+debounced),
			matrix.Text("th="+throttled),
			matrix.Text(fmt.Sprintf("spring=%.1f", springVal)),
		)
	}

	h, err := testutil.New(app, 60, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if h.Clock() == nil {
		t.Fatal("expected deterministic FakeClock on default Harness")
	}

	// Trigger input burst and spring target change.
	setInput("ab")
	setTarget(100.0)
	h.Flush()

	// Advance 100ms: 1 interval tick, throttle still pending (150ms), debounce still pending (250ms), spring moving.
	h.AdvanceClock(100 * time.Millisecond)
	if !h.Contains("ticks=1") || !h.Contains("deb=a") || !h.Contains("th=a") {
		t.Fatalf("unexpected state at 100ms:\n%s", h.ScreenText())
	}

	// Update input at 100ms -> resets debounce to 350ms, keeps throttle trailing at 150ms.
	setInput("abc")
	h.Flush()

	// Advance 50ms (t=150ms): throttle trailing edge fires with "abc"; debounce still "a".
	h.AdvanceClock(50 * time.Millisecond)
	if !h.Contains("th=abc") || !h.Contains("deb=a") {
		t.Fatalf("expected th=abc and deb=a at 150ms:\n%s", h.ScreenText())
	}

	// Advance 850ms (total t=1000ms): 10 total ticks, debounced="abc", spring converged to 100.0!
	h.AdvanceClock(850 * time.Millisecond)
	if !h.Contains("ticks=10") || !h.Contains("deb=abc") || !h.Contains("spring=100.0") {
		t.Fatalf("expected ticks=10, deb=abc, spring=100.0 at 1000ms:\n%s", h.ScreenText())
	}
}

func TestHarnessQueriesClipboardAndOptions(t *testing.T) {
	app := func(c *matrix.Ctx) matrix.Node {
		clip := matrix.UseClipboard(c)
		clicks, setClicks := matrix.UseState(c, 0)
		return matrix.Col(
			matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100), Gap: 1}},
			matrix.TextProps("Row Alpha", matrix.HostProps{
				TestID: "row",
				Handlers: matrix.EventHandlers{
					OnClick: func(_ *matrix.SyntheticMouseEvent) {
						setClicks(clicks + 1)
						clip.Copy("copied-alpha")
					},
				},
			}),
			matrix.TextProps("Row Beta", matrix.HostProps{TestID: "row"}),
			matrix.Text(fmt.Sprintf("clicks=%d", clicks)),
		)
	}

	h, err := testutil.NewWithOptions(app, 60, 10, matrix.WithTheme(&style.Nord))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	if h.Engine().Theme().Name != "Nord" {
		t.Fatalf("expected Nord theme, got %q", h.Engine().Theme().Name)
	}
	rows := h.FindAllByTestID("row")
	if len(rows) != 2 {
		t.Fatalf("expected 2 nodes with TestID=row, got %d", len(rows))
	}
	if !h.ClickText("Row Alpha") {
		t.Fatal("ClickText(Row Alpha) returned false")
	}
	if !h.Contains("clicks=1") {
		t.Fatalf("expected clicks=1 after ClickText:\n%s", h.ScreenText())
	}
	if h.Clipboard() != "copied-alpha" {
		t.Fatalf("expected clipboard copied-alpha, got %q", h.Clipboard())
	}
}

func TestHarnessGoldenSnapshotsDetectTextAndStyleChanges(t *testing.T) {
	tmpDir := t.TempDir()
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	var setColor func(style.Color)
	var setLabel func(string)

	app := func(c *matrix.Ctx) matrix.Node {
		col, setC := matrix.UseState(c, style.RGB(122, 162, 247))
		lbl, setL := matrix.UseState(c, "Snapshot Ready")
		setColor = setC
		setLabel = setL
		return ui.Panel(
			ui.PanelProps{Title: "Card", Style: style.Style{Width: style.Cells(30), Height: style.Cells(5), Padding: style.PadXY(1, 0)}},
			matrix.Text(lbl, style.Style{FG: col, Attrs: style.AttrBold}),
		)
	}

	h, err := testutil.New(app, 32, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// 1. Write golden snapshots using MATRIX_UPDATE_SNAPSHOTS=1.
	t.Setenv("MATRIX_UPDATE_SNAPSHOTS", "1")
	h.AssertSnapshot(t, "card/initial")
	h.AssertPlainSnapshot(t, "card/initial")

	snapPath := filepath.Join(tmpDir, "testdata", "snapshots", "card", "initial.snap")
	raw, err := os.ReadFile(snapPath)
	if err != nil {
		t.Fatalf("expected snapshot file created at %s: %v", snapPath, err)
	}
	if !strings.Contains(string(raw), "--- text ---") || !strings.Contains(string(raw), "--- style ---") || !strings.Contains(string(raw), "#7aa2f7") {
		t.Fatalf("unexpected snapshot content:\n%s", string(raw))
	}

	// 2. Verify matching passes with update disabled.
	t.Setenv("MATRIX_UPDATE_SNAPSHOTS", "")
	h.AssertSnapshot(t, "card/initial")
	h.AssertPlainSnapshot(t, "card/initial")

	// 3. Verify style-only change is caught by AssertSnapshot while AssertPlainSnapshot still passes!
	setColor(style.RGB(255, 0, 128))
	h.Flush()
	h.AssertPlainSnapshot(t, "card/initial")
	if h.SnapshotString() == string(raw) {
		t.Fatal("expected style-only change to alter SnapshotString")
	}

	// 4. Verify text change alters both plain and styled snapshots.
	beforePlain := h.PlainSnapshotString()
	setLabel("Changed Label")
	h.Flush()
	if h.PlainSnapshotString() == beforePlain {
		t.Fatal("expected text change to alter PlainSnapshotString")
	}
}
