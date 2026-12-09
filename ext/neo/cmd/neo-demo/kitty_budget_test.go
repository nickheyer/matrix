package main

import (
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/fiber"
	"github.com/nickheyer/matrix/layout"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/testutil"
)

// kittyDemo drives the full neo-demo showcase on a simulated Kitty-graphics terminal and mirrors
// every emitted byte into both terminal models (real kitty and Konsole semantics).
type kittyDemo struct {
	t    *testing.T
	h    *testutil.Harness
	mem  *term.MemoryTerminal
	sims []*testutil.KittySim
	// frame is the engine's frame count at the last drain.
	frame uint64
}

type wireStats struct {
	bytes, uploads, puts, deletes int
}

func newKittyDemo(t *testing.T, w, h int) *kittyDemo {
	t.Helper()
	mem := term.NewMemoryTerminal(w, h)
	caps := mem.Capabilities()
	caps.KittyGraphics = true
	caps.CellWidthPx = 10
	caps.CellHeightPx = 20
	mem.SetCapabilities(caps)
	hs, err := testutil.NewWithOptions(appRoot, w, h, matrix.WithTerminal(mem))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hs.Close)
	return &kittyDemo{
		t:   t,
		h:   hs,
		mem: mem,
		sims: []*testutil.KittySim{
			testutil.NewKittySim(testutil.KittyDialectKitty),
			testutil.NewKittySim(testutil.KittyDialectKonsole),
		},
	}
}

// drain feeds everything written since the last drain into both terminal models, verifies they
// show exactly the placements the renderer painted, and returns the wire cost.
func (d *kittyDemo) drain(phase string) wireStats {
	d.t.Helper()
	out := d.mem.Output()
	frame := d.h.Engine().MetricsSnapshot().FrameCount
	if out == "" && frame == d.frame {
		// No frame was painted and nothing was written since the last drain: the screen and
		// both terminal models are exactly as that drain verified them.
		return wireStats{}
	}
	d.frame = frame
	d.mem.ResetOutput()
	for _, sim := range d.sims {
		sim.Consume(d.t, phase, out)
		if sim.Stats.DeleteAlls != 0 {
			d.t.Fatalf("[%s/%s] the stream wiped every placement: real terminals paint that as all surfaces flashing away", sim.Dialect, phase)
		}
		if rep := sim.TakeReplies(); rep != "" || sim.Stats.FailedPuts != 0 || sim.Stats.RejectedUploads != 0 {
			d.t.Fatalf("[%s/%s] the terminal rejected a graphics command: %q", sim.Dialect, phase, rep)
		}
		if err := sim.CheckPlacements(d.h.Engine().ScreenBuffer().Images); err != nil {
			d.t.Fatalf("[%s/%s] terminal placements diverged from the rendered frame: %v", sim.Dialect, phase, err)
		}
	}
	return wireStats{
		bytes:   len(out),
		uploads: strings.Count(out, "\x1b_Ga=t,"),
		puts:    strings.Count(out, "\x1b_Ga=p,"),
		deletes: strings.Count(out, "\x1b_Ga=d,"),
	}
}

// expect asserts a phase stayed within its wire budget.
func (d *kittyDemo) expect(phase string, st wireStats, maxBytes, maxUploads int) {
	d.t.Helper()
	d.t.Logf("%-22s bytes=%7d uploads=%3d puts=%3d deletes=%3d", phase, st.bytes, st.uploads, st.puts, st.deletes)
	if st.bytes > maxBytes {
		d.t.Errorf("%s wrote %d bytes, budget %d", phase, st.bytes, maxBytes)
	}
	if st.uploads > maxUploads {
		d.t.Errorf("%s uploaded %d images, budget %d", phase, st.uploads, maxUploads)
	}
}

// idle advances the clock at 60fps for dur and returns the accumulated wire cost.
func (d *kittyDemo) idle(phase string, dur time.Duration) wireStats {
	d.t.Helper()
	var total wireStats
	for elapsed := time.Duration(0); elapsed < dur; elapsed += 16 * time.Millisecond {
		d.h.AdvanceClock(16 * time.Millisecond)
		st := d.drain(phase)
		total.bytes += st.bytes
		total.uploads += st.uploads
		total.puts += st.puts
		total.deletes += st.deletes
	}
	return total
}

func collectText(s *fiber.FiberSnapshot, match func(*layout.Node) bool, out *[]*layout.Node) {
	if s == nil || s.Hidden {
		return
	}
	if s.Rect != nil && s.Rect.Kind == layout.KindText && match(s.Rect) {
		*out = append(*out, s.Rect)
	}
	for _, ch := range s.Children {
		collectText(ch, match, out)
	}
}

// clickRightmostText clicks the right-most text node containing substr (the header selectors sit
// at the right edge; the typewriter line that also spells "Light" sits at the left).
func (d *kittyDemo) clickRightmostText(substr string) {
	d.t.Helper()
	var nodes []*layout.Node
	collectText(d.h.Engine().FiberTreeSnapshot(), func(n *layout.Node) bool { return strings.Contains(n.Text, substr) }, &nodes)
	var best *layout.Node
	for _, n := range nodes {
		if !n.Rect.Empty() && (best == nil || n.Rect.X > best.Rect.X) {
			best = n
		}
	}
	if best == nil {
		d.t.Fatalf("no text node containing %q:\n%s", substr, d.h.ScreenText())
	}
	d.h.Click(best.Rect.X+best.Rect.W/2, best.Rect.Y+best.Rect.H/2)
}

func (d *kittyDemo) click(text string) {
	d.t.Helper()
	if !d.h.ClickText(text) {
		d.t.Fatalf("no text node %q:\n%s", text, d.h.ScreenText())
	}
}

// TestNeoDemoKittyWireBudgets is the regression guard for the Kitty rendering path of the whole
// showcase: every interaction must keep both terminal models consistent, must never pass through
// a state with missing surfaces, and must stay within a wire budget. Before the content-addressed
// image store these phases cost megabytes each (mount 5.1 MB, dialog open 3.0 MB, 185 KB/s idle).
func TestNeoDemoKittyWireBudgets(t *testing.T) {
	d := newKittyDemo(t, 160, 45)

	d.expect("mount", d.drain("mount"), 250_000, 110)

	// Let every animation run its course so each of its frames has been uploaded once: the
	// loading matrix loops every 1.2s, and the Coalesce button's shadow wave (the reference's
	// 1s delay + 6s cycle, 48 distinct phases) plays two cycles after mount and then stops.
	// From then on animation only re-places stored images.
	d.idle("warmup", 14*time.Second)
	d.expect("idle_1s", d.idle("idle", time.Second), 12_000, 0)

	// Hovering buttons re-renders hover states without any upload storm.
	for _, label := range []string{"Raised", "Glass", "Drawer"} {
		if n := d.h.FindByText(label); n != nil {
			d.h.Hover(n.Rect.X+n.Rect.W/2, n.Rect.Y)
		}
	}
	d.expect("hover_buttons", d.drain("hover"), 20_000, 12)

	d.click("Notify")
	d.expect("toast", d.drain("toast"), 40_000, 24)
	d.idle("toast_settle", time.Second)

	d.click("Dialog")
	d.expect("dialog_open", d.drain("dialog_open"), 300_000, 130)
	d.idle("dialog_warmup", 2*time.Second)
	d.expect("dialog_held_1s", d.idle("dialog_held", time.Second), 12_000, 0)
	d.h.Press(term.KeyEscape)
	d.expect("dialog_close", d.drain("dialog_close"), 60_000, 12)
	d.idle("toast_expire", 5*time.Second)

	// Second open/close: every tinted variant is still stored in the terminal, so the only
	// possible uploads are a handful of strips for a button focus/press state not seen before.
	d.click("Dialog")
	d.expect("dialog_reopen", d.drain("dialog_reopen"), 60_000, 12)
	d.h.Press(term.KeyEscape)
	d.expect("dialog_reclose", d.drain("dialog_reclose"), 60_000, 12)

	d.click("Drawer")
	d.expect("drawer_open", d.drain("drawer_open"), 120_000, 60)
	d.h.Press(term.KeyEscape)
	d.expect("drawer_close", d.drain("drawer_close"), 60_000, 20)

	d.click("Inputs & Form")
	d.expect("tab_inputs", d.drain("tab_inputs"), 90_000, 50)
	d.click("Ada Lovelace")
	d.drain("focus_input")
	d.h.Type("hello")
	d.expect("typing_5_chars", d.drain("typing"), 25_000, 12)
	d.click("Morphonic Relief")
	d.expect("switch_toggle", d.drain("switch"), 12_000, 6)

	d.click("Stepper & Collapse")
	d.expect("tab_stepper", d.drain("tab_stepper"), 60_000, 30)
	d.click("Surfaces & Badges")
	d.expect("tab_surfaces_again", d.drain("tab_surfaces"), 40_000, 4)

	// Theme toggle forces a full cell redraw (Engine.SetTheme): placements are re-put, and only
	// the genuinely new dark-palette pixels are uploaded. Toggling back re-uses stored pixels.
	d.clickRightmostText("Light")
	if !d.h.Contains("Dark") {
		t.Fatalf("expected Dark mode after toggling:\n%s", d.h.ScreenText())
	}
	d.expect("theme_dark", d.drain("theme_dark"), 400_000, 130)
	d.idle("dark_warmup", 2*time.Second)
	d.clickRightmostText("Dark")
	d.expect("theme_light_again", d.drain("theme_light"), 150_000, 4)

	for _, sim := range d.sims {
		// 31-bit image ids from a compact recycled pool: a whole session of interactions,
		// including every phase of every animation in light and dark, stays well inside the
		// store's image cap, which bounds terminals that never free image data (Konsole).
		if span := sim.Stats.MaxImageID - 0x4D580000; span > 2000 {
			t.Errorf("[%s] image ids grew to base+%d", sim.Dialect, span)
		}
		t.Logf("[%s] uploads=%d raw=%.1fMB wire=%.0fKB peakStored=%d images / %.1fMB peakPlacements=%d",
			sim.Dialect, sim.Stats.Uploads, float64(sim.Stats.UploadRawBytes)/(1<<20), float64(sim.Stats.UploadWireBytes)/1024,
			sim.Stats.PeakStoredImages, float64(sim.Stats.PeakStoredBytes)/(1<<20), sim.Stats.PeakPlacements)
	}
}

// TestNeoDemoKittyOverflowTooltipKeepsImages covers the hover path: the overflow tooltip is
// drawn over the page's images when it appears and taken away again. Neither frame may send the
// images again or rewrite the screen.
func TestNeoDemoKittyOverflowTooltipKeepsImages(t *testing.T) {
	d := newKittyDemo(t, 72, 40)
	d.drain("mount")
	d.idle("warmup", 14*time.Second) // past the Coalesce button's two shadow-wave cycles

	var truncated []*layout.Node
	collectText(d.h.Engine().FiberTreeSnapshot(), func(n *layout.Node) bool { return n.Truncated && !n.Rect.Empty() }, &truncated)
	if len(truncated) == 0 {
		t.Fatalf("expected at least one truncated text node at 72 columns:\n%s", d.h.ScreenText())
	}
	target := truncated[0]
	d.h.Hover(target.Rect.X, target.Rect.Y)
	d.drain("hover")
	show := d.idle("tooltip_show", 400*time.Millisecond)
	if !d.h.Contains("Full Text") {
		t.Fatalf("expected the overflow tooltip to appear:\n%s", d.h.ScreenText())
	}
	d.expect("tooltip_show", show, 8_000, 4)

	d.h.Hover(0, 39)
	hide := d.drain("tooltip_hide")
	settle := d.idle("tooltip_hide", 300*time.Millisecond)
	hide.bytes += settle.bytes
	hide.uploads += settle.uploads
	if d.h.Contains("Full Text") {
		t.Fatalf("expected the overflow tooltip to disappear:\n%s", d.h.ScreenText())
	}
	d.expect("tooltip_hide", hide, 8_000, 4)
}
