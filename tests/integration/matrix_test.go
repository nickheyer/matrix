package matrix_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

// An application that has been re-rendered through any sequence of changes must be
// indistinguishable from one mounted from scratch with the final tree: same geometry, same
// screen, same terminal contents, and the same element under every click.
func TestRerenderedAppMatchesAFreshMountAfterRandomChanges(t *testing.T) {
	forEachSeed(t, 2400, func(t *seedTB, seed int64) {
		r := rand.New(rand.NewSource(seed))
		sc := newScene(r)
		app := sc.mount(t, sc.element)
		vt := utils.NewVT(sc.w, sc.h)
		for step := range 2 + r.Intn(10) {
			if step > 0 {
				for range 1 + r.Intn(2) {
					sc.edit()
				}
				if w, h, _ := app.h.Terminal().Size(); w != sc.w || h != sc.h {
					vt.Resize(sc.w, sc.h)
					app.h.Resize(sc.w, sc.h)
				}
				app.h.ReRender(sc.element(app))
			}
			vt.Feed(app.h.Terminal().TakeOutput())

			fresh := sc.mount(t, sc.element)
			if d := sc.difference(r, app, fresh, vt); d != "" {
				t.Fatalf("seed %d step %d: the re-rendered app differs from a fresh mount: %s\nre-rendered:\n%s", seed, step, d, app.h.PlainText())
			}
		}
	})
}

// A terminal shows images above every cell, so wherever an overlay window draws, an image
// beneath it has to be cut out or it would hide the window.
func TestOverlaysCutTheImageBeneathEveryCellTheyDraw(t *testing.T) {
	caps := ui.Capabilities{ColorProfile: ui.ProfileTrueColor, KittyGraphics: true, CellWidthPx: 2, CellHeightPx: 2}
	img := ui.NewPixelBuffer(8, 8)
	blank := utils.Render(t, nil, utils.WithSize(1, 1)).Screen().At(0, 0)
	forEachSeed(t, 1600, func(t *seedTB, seed int64) {
		sc := newScene(rand.New(rand.NewSource(seed)))
		if len(sc.portals) == 0 {
			return
		}
		// A translucent window or a shadow tints the image instead of covering it.
		for _, p := range sc.portals {
			sceneWalk(p.win, func(n *sceneNode) {
				if n.style.BG.IsSet() && !n.style.BG.IsOpaque() {
					n.style.BG = ui.RGB(n.style.BG.R, 9, 9)
				}
				n.style.Shadow = false
			})
		}
		picture := sc.newNode(sceneCanvas)
		picture.style = ui.Style{Position: ui.PositionAbsolute, Left: ui.Int(0), Top: ui.Int(0), Width: ui.Cells(sc.w), Height: ui.Cells(sc.h)}
		picture.draw = func(buf *ui.Buffer, rect ui.Rect) { buf.DrawImage(rect, img, ui.GraphicsKitty) }
		sc.attach(sc.root, picture, 0)

		app := sc.mount(t, sc.element, utils.WithCapabilities(caps))
		sim := utils.NewKittySim(utils.KittyDialectKitty)
		sim.CellWidthPx, sim.CellHeightPx = caps.CellWidthPx, caps.CellHeightPx
		sim.Consume(t, fmt.Sprintf("seed %d", seed), app.h.Terminal().TakeOutput())
		images := sim.Placements()

		windows := sc.mount(t, func(m *sceneMount) ui.Node { return ui.Fragment(sc.overlays(m)...) })
		for y := range sc.h {
			for x := range sc.w {
				c := windows.h.Screen().At(x, y)
				if c.Rune == blank.Rune && c.BG == blank.BG {
					continue
				}
				if slices.ContainsFunc(images, func(p utils.KittySimPlacement) bool { return p.Rect.Contains(x, y) }) {
					t.Fatalf("seed %d: an overlay draws %q on %v at (%d,%d) but the image beneath is not cut there\noverlays:\n%s",
						seed, utils.CellGlyph(c), c.BG, x, y, windows.h.PlainText())
				}
			}
		}
	})
}

func TestHarnessDeliversKeysClicksAndPastesToTheApp(t *testing.T) {
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		count, setCount := ui.UseState(c, 0)
		text, setText := ui.UseState(c, "")
		ui.UseFocus(c, ui.FocusOpts{ID: "main", AutoFocus: true})
		ui.UseKey(c, func(e *ui.KeyEvent) {
			switch {
			case e.Key == ui.KeyUp, e.Matches("ctrl+k"):
				setCount(count + 1)
			case e.Key == ui.KeyRune && e.Mod == ui.ModNone:
				setText(text + string(e.Rune))
			}
		})
		return ui.Col(ui.Props{ID: "main", Focusable: true, OnPaste: func(ev *ui.PasteEvent) { setText(text + "[" + ev.Text + "]") }},
			ui.Box(ui.Props{
				Style:   ui.Style{Width: ui.Cells(12), Height: ui.Cells(1)},
				OnClick: func(*ui.MouseEvent) { setCount(count + 10) },
			}, ui.Textf(ui.Style{}, "count=%d", count)),
			ui.Textf(ui.Style{}, "text=%s", text),
		)
	})
	h := utils.Render(t, app(), utils.WithSize(48, 6))
	h.ExpectText("count=0")

	h.Press("up")
	h.Press("ctrl+k")
	h.PressKey(ui.KeyUp)
	h.Click(2, 0)
	h.ExpectText("count=13")

	h.Click(2, 1)
	h.ExpectText("count=13")

	h.Type("hi")
	h.Paste("drop")
	h.ExpectText("text=hi[drop]")
}

func TestHarnessAdvanceRunsTimersOneDeadlineAtATime(t *testing.T) {
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		ticks, setTicks := ui.UseState(c, 0)
		ui.UseInterval(c, 100*time.Millisecond, func() { setTicks(ticks + 1) })
		return ui.Textf(ui.Style{}, "ticks=%d", ticks)
	})
	h := utils.Render(t, app())
	h.Advance(99 * time.Millisecond)
	h.ExpectText("ticks=0")
	h.Advance(time.Millisecond)
	h.ExpectText("ticks=1")
	// Each tick adds one to the count the render before it saw, so three ticks in one Advance
	// only count to four if a frame is rendered between them.
	h.Advance(350 * time.Millisecond)
	h.ExpectText("ticks=4")
	if got, want := h.Clock().Now(), utils.DefaultEpoch.Add(450*time.Millisecond); !got.Equal(want) {
		t.Fatalf("the clock is at %v, want %v", got, want)
	}
}

func TestHarnessResizeRerendersAtTheNewSize(t *testing.T) {
	app := ui.Component0(func(c *ui.Ctx) ui.Node {
		size := ui.UseWindowSize(c)
		return ui.Textf(ui.Style{}, "size=%dx%d", size.W, size.H)
	})
	h := utils.Render(t, app(), utils.WithSize(48, 6))
	h.ExpectText("size=48x6")
	h.Resize(60, 10)
	h.ExpectText("size=60x10")
	if screen := h.Screen(); screen.Width != 60 || screen.Height != 10 {
		t.Fatalf("the screen is %dx%d after the resize, want 60x10", screen.Width, screen.Height)
	}
}

func TestHarnessWaitForFlushesUntilAsyncWorkShowsUp(t *testing.T) {
	gate := make(chan struct{})
	res := ui.NewResource(context.Background(), func(context.Context) (string, error) {
		<-gate
		return "loaded", nil
	})
	badge := ui.Component0(func(c *ui.Ctx) ui.Node { return ui.Text(ui.Use(c, res)) })
	h := utils.Render(t, ui.Suspense(ui.Text("pending"), badge()))
	h.ExpectText("pending")
	close(gate)
	h.WaitFor(func() bool { return h.Contains("loaded") }, 5*time.Second)
	if h.Contains("pending") {
		t.Fatalf("the fallback is still on screen next to the content:\n%s", h.PlainText())
	}
}

func TestHarnessReportsAMissingTextToItsTB(t *testing.T) {
	rec := &recordingTB{}
	h := utils.Render(rec, ui.Text("hello"))
	h.ExpectText("hello")
	if rec.failure != "" {
		t.Fatalf("ExpectText of text on screen failed: %s", rec.failure)
	}
	h.ExpectText("goodbye")
	if !strings.Contains(rec.failure, "goodbye") || !strings.Contains(rec.failure, "hello") {
		t.Fatalf("ExpectText of missing text reported %q, want the missing text and the screen", rec.failure)
	}
	if len(rec.cleanups) != 1 {
		t.Fatalf("Render registered %d cleanups, want the one that unmounts the root", len(rec.cleanups))
	}
	rec.cleanups[0]()
}

func TestClockStartsAtItsEpochWithNothingScheduled(t *testing.T) {
	clk := utils.NewClock(time.Time{})
	if !clk.Now().Equal(utils.DefaultEpoch) {
		t.Fatalf("Now() = %v, want the default epoch %v", clk.Now(), utils.DefaultEpoch)
	}
	if next, ok := clk.NextDeadline(); ok || clk.PendingCount() != 0 {
		t.Fatalf("a new clock has %d timers pending, the next at %v", clk.PendingCount(), next)
	}
	start := time.Date(2030, 5, 6, 7, 8, 9, 0, time.UTC)
	if got := utils.NewClock(start).Now(); !got.Equal(start) {
		t.Fatalf("NewClock(%v).Now() = %v", start, got)
	}
}

func TestClockAdvanceRunsTimersInDeadlineOrder(t *testing.T) {
	clk := utils.NewClock(time.Time{})
	var trace []string
	at := func() string { return clk.Now().Sub(utils.DefaultEpoch).String() }
	cancel := clk.AfterFunc(25*time.Millisecond, func() { trace = append(trace, "canceled") })
	clk.AfterFunc(50*time.Millisecond, func() {
		trace = append(trace, "first@"+at())
		clk.AfterFunc(10*time.Millisecond, func() { trace = append(trace, "nested@"+at()) })
	})
	clk.AfterFunc(50*time.Millisecond, func() { trace = append(trace, "second@"+at()) })
	stop := clk.Every(30*time.Millisecond, func() { trace = append(trace, "tick@"+at()) })
	cancel()

	if next, ok := clk.NextDeadline(); !ok || !next.Equal(utils.DefaultEpoch.Add(30*time.Millisecond)) {
		t.Fatalf("NextDeadline() = (%v, %v), want the first tick at +30ms", next, ok)
	}
	if n := clk.PendingCount(); n != 3 {
		t.Fatalf("PendingCount() = %d, want the two timers and the interval", n)
	}

	clk.Advance(100 * time.Millisecond)
	stop()
	clk.Advance(100 * time.Millisecond)

	want := []string{"tick@30ms", "first@50ms", "second@50ms", "tick@60ms", "nested@60ms", "tick@90ms"}
	if !slices.Equal(trace, want) {
		t.Fatalf("timers ran as %q, want %q", trace, want)
	}
	if n := clk.PendingCount(); n != 0 {
		t.Fatalf("%d timers are still pending after everything ran or was canceled", n)
	}
}

func TestTerminalTracksRawModeAndTheAlternateScreen(t *testing.T) {
	term := utils.NewTerminal(80, 24)
	if term.RawMode() || !term.AltScreen() {
		t.Fatalf("a new terminal: raw=%v alt screen=%v, want false true", term.RawMode(), term.AltScreen())
	}
	if err := term.EnterRaw(); err != nil || !term.RawMode() {
		t.Fatalf("after EnterRaw: error %v, raw=%v", err, term.RawMode())
	}
	if err := term.Restore(); err != nil || term.RawMode() {
		t.Fatalf("after Restore: error %v, raw=%v", err, term.RawMode())
	}
	term.SetAltScreen(false)
	if term.AltScreen() {
		t.Fatal("AltScreen() is still true after SetAltScreen(false)")
	}
}

func TestTerminalSetSizeReportsTheLatestSizeWithoutBlocking(t *testing.T) {
	term := utils.NewTerminal(80, 24)
	if w, h, err := term.Size(); w != 80 || h != 24 || err != nil {
		t.Fatalf("Size() = (%d, %d, %v), want (80, 24, nil)", w, h, err)
	}
	for i := range 40 {
		term.SetSize(100+i, 30)
	}
	if w, h, _ := term.Size(); w != 139 || h != 30 {
		t.Fatalf("Size() = %dx%d after the resizes, want 139x30", w, h)
	}
	var last ui.ResizeEvent
	for len(term.ResizeCh()) > 0 {
		last = <-term.ResizeCh()
	}
	if want := (ui.ResizeEvent{Width: 139, Height: 30}); last != want {
		t.Fatalf("the last queued resize is %+v, want %+v", last, want)
	}
}

func TestTerminalReadReturnsPushedInputThenEOFOnceClosed(t *testing.T) {
	term := utils.NewTerminal(10, 5)
	term.PushInput([]byte("abcd"))
	buf := make([]byte, 3)
	var got []string
	for range 2 {
		n, err := term.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, string(buf[:n]))
	}
	if !slices.Equal(got, []string{"abc", "d"}) {
		t.Fatalf("reads returned %q, want abc then d", got)
	}

	term.PushInput([]byte("ef"))
	if err := term.Close(); err != nil {
		t.Fatal(err)
	}
	term.PushInput([]byte("late"))
	if n, err := term.Read(buf); err != nil || string(buf[:n]) != "ef" {
		t.Fatalf("Read after Close = (%q, %v), want the input queued before it", buf[:n], err)
	}
	if _, err := term.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("Read of a drained, closed terminal = %v, want io.EOF", err)
	}
	if err := term.Close(); err != nil {
		t.Fatalf("a second Close = %v", err)
	}
}

func TestTerminalKeepsWhatTheApplicationWrote(t *testing.T) {
	term := utils.NewTerminal(80, 24)
	for _, chunk := range []string{"one ", "two"} {
		if n, err := term.Write([]byte(chunk)); n != len(chunk) || err != nil {
			t.Fatalf("Write(%q) = (%d, %v)", chunk, n, err)
		}
	}
	if got := term.Output(); got != "one two" {
		t.Fatalf("Output() = %q, want %q", got, "one two")
	}
	if got := term.TakeOutput(); got != "one two" {
		t.Fatalf("TakeOutput() = %q, want %q", got, "one two")
	}
	if got := term.Output(); got != "" {
		t.Fatalf("Output() = %q after TakeOutput, want it empty", got)
	}
	_, _ = term.Write([]byte("three"))
	term.ResetOutput()
	if got := term.Output(); got != "" {
		t.Fatalf("Output() = %q after ResetOutput, want it empty", got)
	}
}

func TestTerminalRespondQueuesItsAnswerAsInput(t *testing.T) {
	term := utils.NewTerminal(80, 24)
	term.Respond(func(written []byte) []byte {
		if string(written) == "ping" {
			return []byte("pong")
		}
		return nil
	})
	_, _ = term.Write([]byte("hello"))
	_, _ = term.Write([]byte("ping"))
	buf := make([]byte, 8)
	if n, err := term.Read(buf); err != nil || string(buf[:n]) != "pong" {
		t.Fatalf("Read = (%q, %v), want the answer to the write", buf[:n], err)
	}
}

func TestTerminalCapabilitiesTitleAndClipboard(t *testing.T) {
	term := utils.NewTerminal(80, 24)
	if caps := term.Capabilities(); !caps.SyncOutput || !caps.MouseSGR || term.ColorProfile() != ui.ProfileTrueColor {
		t.Fatalf("a new terminal has capabilities %+v, want a modern truecolor terminal", caps)
	}
	caps := ui.Capabilities{ColorProfile: ui.ProfileANSI256, KittyGraphics: true}
	term.ApplyCapabilities(caps)
	if term.Capabilities() != caps || term.ColorProfile() != ui.ProfileANSI256 {
		t.Fatalf("after ApplyCapabilities: %+v with color profile %d, want %+v", term.Capabilities(), term.ColorProfile(), caps)
	}

	if err := term.SetTitle("Matrix"); err != nil || term.Title() != "Matrix" {
		t.Fatalf("SetTitle: error %v, Title() = %q", err, term.Title())
	}
	if text, err := term.ReadClipboard(); err == nil {
		t.Fatalf("ReadClipboard of an empty clipboard = %q, want an error", text)
	}
	if err := term.CopyClipboard("copied"); err != nil || term.Clipboard() != "copied" {
		t.Fatalf("CopyClipboard: error %v, Clipboard() = %q", err, term.Clipboard())
	}
	if text, err := term.ReadClipboard(); err != nil || text != "copied" {
		t.Fatalf("ReadClipboard() = (%q, %v), want what was copied", text, err)
	}
}

// forEachSeed runs check for seeds 0..n-1 (a tenth of them in short mode), spread over parallel
// subtests.
func forEachSeed(t *testing.T, n int64, check func(t *seedTB, seed int64)) {
	if testing.Short() {
		n /= 10
	}
	const groups = 8
	for g := range int64(groups) {
		from, to := n*g/groups, n*(g+1)/groups
		t.Run(fmt.Sprintf("seeds %d-%d", from, to-1), func(t *testing.T) {
			t.Parallel()
			for seed := from; seed < to; seed++ {
				scope := &seedTB{T: t}
				check(scope, seed)
				for _, cleanup := range slices.Backward(scope.cleanups) {
					cleanup()
				}
			}
		})
	}
}

// seedTB is the testing.TB of one seed of a randomized test. What the seed mounts is unmounted,
// and its memory released, as soon as the seed is done instead of when the whole test is.
type seedTB struct {
	*testing.T
	cleanups []func()
}

func (s *seedTB) Cleanup(fn func()) { s.cleanups = append(s.cleanups, fn) }

// recordingTB is a utils.TB that records a failure instead of failing a test.
type recordingTB struct {
	failure  string
	cleanups []func()
}

func (r *recordingTB) Helper() {}

func (r *recordingTB) Fatalf(format string, args ...any) { r.failure = fmt.Sprintf(format, args...) }

func (r *recordingTB) Cleanup(fn func()) { r.cleanups = append(r.cleanups, fn) }

type sceneKind uint8

const (
	sceneBox sceneKind = iota
	sceneText
	sceneCanvas
)

// sceneNode is one element of a randomized application.
type sceneNode struct {
	id               int
	kind             sceneKind
	style            ui.Style
	text             string
	scrollX, scrollY int
	cursor           ui.CursorRequest
	draw             func(*ui.Buffer, ui.Rect)
	parent           *sceneNode
	children         []*sceneNode
}

// scenePortal is a floating window in its own overlay layer.
type scenePortal struct {
	id     int
	zIndex int
	win    *sceneNode
}

// scene is a randomized application: a root box, a few overlay windows, and the edits that can
// be made to them.
type scene struct {
	r       *rand.Rand
	w, h    int
	nextID  int
	tick    int
	root    *sceneNode
	portals []*scenePortal
	parked  []*sceneNode
}

var sceneTexts = []string{
	"hello", "world wide web", "a b c d e f g", "longwordwithoutspaces", "x", "line1\nline2", "",
	"世界你好", "ab世界cd", "👍 thumbs up", "ｱｲｳｴｵ", "éäo", "│─┼─│ box", "⣿⣾⣽ braille", "tab\there",
}

func newScene(r *rand.Rand) *scene {
	sc := &scene{r: r, w: 10 + r.Intn(50), h: 5 + r.Intn(25)}
	sc.root = sc.newNode(sceneBox)
	sc.root.style = sc.layoutStyle()
	sc.root.style.Position = ui.PositionRelative
	sc.root.style.BG = ui.RGB(0, 0, 50)
	if r.Intn(2) == 0 {
		sc.root.style.Width, sc.root.style.Height = ui.Cells(sc.w), ui.Cells(sc.h)
	}
	for range 1 + r.Intn(4) {
		sc.attach(sc.root, sc.newTree(3), -1)
	}
	for range r.Intn(3) {
		sc.portals = append(sc.portals, sc.newPortal())
	}
	return sc
}

func (sc *scene) newNode(kind sceneKind) *sceneNode {
	sc.nextID++
	return &sceneNode{id: sc.nextID, kind: kind}
}

func (sc *scene) newTree(depth int) *sceneNode {
	r := sc.r
	var n *sceneNode
	switch {
	case depth == 0 || r.Intn(4) == 0:
		n = sc.newNode(sceneText)
		n.text = sceneTexts[r.Intn(len(sceneTexts))]
		n.style = sc.layoutStyle()
	case r.Intn(8) == 0:
		n = sc.newNode(sceneCanvas)
		n.style = sc.layoutStyle()
		n.style.Width, n.style.Height = ui.Cells(2+r.Intn(8)), ui.Cells(1+r.Intn(3))
		ink, first := ui.RGB(uint8(r.Intn(256)), 7, 7), r.Intn(26)
		// The canvas also draws a column to either side of its rectangle and a row below it.
		n.draw = func(buf *ui.Buffer, rect ui.Rect) {
			buf.FillRect(ui.Rect{X: rect.X - 1, Y: rect.Y, W: rect.W + 2, H: rect.H + 1}, ink, 'c')
			for y := range rect.H {
				for x := range rect.W {
					letter := rune('a' + (first+sc.tick+x+y)%26)
					buf.SetCell(rect.X+x, rect.Y+y, ui.Cell{Rune: letter, Width: 1, FG: ui.RGB(250, 250, 0)})
				}
			}
		}
	default:
		n = sc.newNode(sceneBox)
		n.style = sc.layoutStyle()
		if n.style.Overflow == ui.OverflowScroll {
			n.scrollY = r.Intn(4)
		}
		for range r.Intn(4) {
			sc.attach(n, sc.newTree(depth-1), -1)
		}
	}
	sc.paintStyle(&n.style)
	return n
}

func (sc *scene) newPortal() *scenePortal {
	win := sc.newNode(sceneBox)
	win.style = sc.layoutStyle()
	sc.paintStyle(&win.style)
	sc.floatWindow(win)
	for range sc.r.Intn(3) {
		sc.attach(win, sc.newTree(2), -1)
	}
	sc.nextID++
	return &scenePortal{id: sc.nextID, zIndex: sc.r.Intn(4), win: win}
}

func (sc *scene) floatWindow(win *sceneNode) {
	win.style.Position = ui.PositionAbsolute
	win.style.Left, win.style.Top = ui.Int(sc.r.Intn(sc.w)-2), ui.Int(sc.r.Intn(sc.h)-2)
	win.style.ZIndex = 0
}

func (sc *scene) layoutStyle() ui.Style {
	r := sc.r
	var s ui.Style
	dim := func() ui.Dimension {
		switch r.Intn(4) {
		case 0:
			return ui.Cells(r.Intn(20))
		case 1:
			return ui.Pct(float64(r.Intn(101)))
		default:
			return ui.Auto()
		}
	}
	s.Width, s.Height = dim(), dim()
	if r.Intn(4) == 0 {
		s.MinWidth = r.Intn(6)
	}
	if r.Intn(4) == 0 {
		s.MaxWidth = r.Intn(30)
	}
	if r.Intn(4) == 0 {
		s.MinHeight = r.Intn(4)
	}
	if r.Intn(4) == 0 {
		s.MaxHeight = r.Intn(10)
	}
	s.FlexDirection = ui.FlexDirection(r.Intn(4))
	if r.Intn(3) == 0 {
		s.FlexWrap = ui.Wrap
	}
	s.JustifyContent = ui.JustifyContent(r.Intn(6))
	s.AlignItems = ui.AlignItems(r.Intn(5))
	if r.Intn(3) == 0 {
		s.AlignSelf = ui.AlignItems(r.Intn(5))
	}
	if r.Intn(2) == 0 {
		s.FlexGrow = float64(r.Intn(3))
	}
	if r.Intn(4) == 0 {
		s.NoShrink = true
	}
	if r.Intn(4) == 0 {
		s.FlexBasis = dim()
	}
	s.Gap = r.Intn(3)
	if r.Intn(4) == 0 {
		s.Padding = ui.Pad(r.Intn(2))
	}
	if r.Intn(4) == 0 {
		s.Margin = ui.Pad(r.Intn(2))
	}
	if r.Intn(4) == 0 {
		s.Border = ui.BorderSingle
		if r.Intn(2) == 0 {
			s.BorderTitle = "Title"
		}
	}
	switch r.Intn(8) {
	case 0, 1:
		s.Position = ui.PositionAbsolute
		if r.Intn(2) == 0 {
			s.Left = ui.Int(r.Intn(14) - 4)
		}
		if r.Intn(2) == 0 {
			s.Top = ui.Int(r.Intn(10) - 3)
		}
		if r.Intn(4) == 0 {
			s.Right = ui.Int(r.Intn(8) - 2)
		}
		if r.Intn(4) == 0 {
			s.Bottom = ui.Int(r.Intn(8) - 2)
		}
		if r.Intn(5) == 0 {
			s.Width, s.Height = ui.Cells(0), ui.Cells(0)
		}
	case 2:
		s.Position = ui.PositionSticky
		switch r.Intn(4) {
		case 0:
			s.Top = ui.Int(r.Intn(2))
		case 1:
			s.Bottom = ui.Int(0)
		case 2:
			s.Left = ui.Int(0)
		default:
			s.Top, s.Left = ui.Int(0), ui.Int(0)
		}
	}
	switch r.Intn(4) {
	case 0:
		s.Overflow = ui.OverflowHidden
	case 1:
		s.Overflow = ui.OverflowScroll
	}
	if r.Intn(5) == 0 {
		s.Display = ui.DisplayGrid
		for range r.Intn(4) {
			track := []ui.GridTrack{ui.Fr(1), ui.TrackCells(r.Intn(8)), ui.TrackPct(float64(r.Intn(60))), ui.TrackAuto()}[r.Intn(4)]
			s.GridTemplateColumns = append(s.GridTemplateColumns, track)
		}
		if r.Intn(2) == 0 {
			s.GridTemplateRows = ui.Tracks(ui.TrackPct(30), ui.Fr(1))
		}
	}
	if r.Intn(4) == 0 {
		s.ColSpan = r.Intn(3)
	}
	s.TextWrap = ui.TextWrap(r.Intn(4))
	return s
}

func (sc *scene) paintStyle(s *ui.Style) {
	r := sc.r
	s.BG = ui.NoColor
	switch r.Intn(4) {
	case 0, 1:
		s.BG = ui.RGB(uint8(r.Intn(256)), uint8(r.Intn(256)), uint8(r.Intn(256)))
	case 2:
		s.BG = ui.RGBA(uint8(r.Intn(256)), 0, 0, uint8(r.Intn(256)))
	}
	s.Shadow = r.Intn(5) == 0
	s.Layer = r.Intn(7) == 0
	s.FG = ui.RGB(uint8(r.Intn(256)), 1, 1)
	if r.Intn(6) == 0 {
		s.ZIndex = r.Intn(3) - 1
	}
	s.LinkURL = ""
	if r.Intn(8) == 0 {
		s.LinkURL = "https://example.com/" + string(rune('a'+r.Intn(3)))
	}
}

// attach makes n the child of parent at index at, or its last child when at is negative.
func (sc *scene) attach(parent, n *sceneNode, at int) {
	n.parent = parent
	if at < 0 {
		at = len(parent.children)
	}
	parent.children = slices.Insert(parent.children, at, n)
}

func (sc *scene) detach(n *sceneNode) {
	n.parent.children = slices.DeleteFunc(n.parent.children, func(c *sceneNode) bool { return c == n })
	n.parent = nil
}

// nodes returns every node on screen below the root and the overlay windows, windows included.
func (sc *scene) nodes() []*sceneNode {
	var all []*sceneNode
	collect := func(n *sceneNode) { all = append(all, n) }
	for _, c := range sc.root.children {
		sceneWalk(c, collect)
	}
	for _, p := range sc.portals {
		sceneWalk(p.win, collect)
	}
	return all
}

func sceneWalk(n *sceneNode, visit func(*sceneNode)) {
	visit(n)
	for _, c := range n.children {
		sceneWalk(c, visit)
	}
}

func (sc *scene) isWindow(n *sceneNode) bool {
	return slices.ContainsFunc(sc.portals, func(p *scenePortal) bool { return p.win == n })
}

func sceneContains(ancestor, n *sceneNode) bool {
	for ; n != nil; n = n.parent {
		if n == ancestor {
			return true
		}
	}
	return false
}

// edit makes one random change to the scene. Changes that do not apply to the node they picked
// are skipped.
func (sc *scene) edit() {
	r := sc.r
	all := sc.nodes()
	if len(all) == 0 {
		sc.attach(sc.root, sc.newTree(2), -1)
		return
	}
	n := all[r.Intn(len(all))]
	switch r.Intn(24) {
	case 0, 1:
		size := [2]ui.Dimension{n.style.Width, n.style.Height}
		n.style = sc.layoutStyle()
		sc.paintStyle(&n.style)
		if n.kind == sceneCanvas {
			n.style.Width, n.style.Height = size[0], size[1]
		}
		if sc.isWindow(n) {
			sc.floatWindow(n)
		}
	case 2:
		sc.paintStyle(&n.style)
		if sc.isWindow(n) {
			n.style.ZIndex = 0
		}
	case 3, 4:
		if n.kind == sceneText {
			n.text = sceneTexts[r.Intn(len(sceneTexts))]
		}
	case 5:
		if n.kind == sceneText {
			n.text += " more words appended"
		}
	case 6:
		n.scrollY, n.scrollX = r.Intn(8), r.Intn(3)
	case 7:
		for p := n; p != nil; p = p.parent {
			if p.style.Overflow == ui.OverflowScroll {
				p.scrollY, p.scrollX = r.Intn(10), r.Intn(3)
				break
			}
		}
	case 8:
		sc.root.scrollY = r.Intn(3)
	case 9:
		if sc.isWindow(n) {
			break
		}
		if n.style.Position == ui.PositionSticky {
			n.style.Position = ui.PositionRelative
		} else {
			n.style.Position = ui.PositionSticky
			n.style.Top = ui.Int(r.Intn(2))
			if r.Intn(2) == 0 {
				n.style.Bottom = ui.Int(0)
			}
		}
	case 10:
		n.style.Margin.Left = r.Intn(3)
	case 11:
		n.style.Overflow = ui.Overflow(r.Intn(3))
	case 12, 13:
		if n.kind == sceneBox {
			sc.attach(n, sc.newTree(2), r.Intn(len(n.children)+1))
		}
	case 14:
		if !sc.isWindow(n) {
			sc.detach(n)
		}
	case 15:
		dst := all[r.Intn(len(all))]
		if dst.kind == sceneBox && !sc.isWindow(n) && !sceneContains(n, dst) {
			sc.detach(n)
			sc.attach(dst, n, r.Intn(len(dst.children)+1))
		}
	case 16:
		r.Shuffle(len(n.children), func(i, j int) { n.children[i], n.children[j] = n.children[j], n.children[i] })
	case 17:
		if n.kind == sceneBox && !sc.isWindow(n) {
			for _, c := range slices.Clone(n.children) {
				if r.Intn(2) == 0 {
					sc.detach(c)
					sc.parked = append(sc.parked, c)
				}
			}
		}
	case 18:
		if len(sc.parked) > 0 && n.kind == sceneBox {
			i := r.Intn(len(sc.parked))
			sc.attach(n, sc.parked[i], -1)
			sc.parked = slices.Delete(sc.parked, i, i+1)
		}
	case 19:
		if len(sc.portals) < 3 && r.Intn(2) == 0 {
			sc.portals = append(sc.portals, sc.newPortal())
		} else if len(sc.portals) > 0 {
			i := r.Intn(len(sc.portals))
			sc.portals = slices.Delete(sc.portals, i, i+1)
		}
	case 20:
		if len(sc.portals) > 0 {
			sc.portals[r.Intn(len(sc.portals))].zIndex = r.Intn(4)
		}
	case 21:
		if len(sc.portals) > 0 {
			win := sc.portals[r.Intn(len(sc.portals))].win
			win.style.Left, win.style.Top = ui.Int(r.Intn(sc.w)-2), ui.Int(r.Intn(sc.h)-2)
		}
	case 22:
		n.cursor = ui.CursorRequest{Active: r.Intn(3) > 0, X: r.Intn(3)}
		sc.tick++
	case 23:
		if r.Intn(3) == 0 {
			sc.w, sc.h = 10+r.Intn(50), 5+r.Intn(25)
			if !sc.root.style.Width.IsAuto() {
				sc.root.style.Width, sc.root.style.Height = ui.Cells(sc.w), ui.Cells(sc.h)
			}
		}
	}
}

// sceneMount is one rendering of a scene. The refs and callbacks it hands to the scene's
// elements are created once per node, so re-rendering an unchanged node changes none of its
// props.
type sceneMount struct {
	h       *utils.Harness
	parts   map[int]*scenePart
	clicked *ui.HostNode
	onClick func(*ui.MouseEvent)
}

type scenePart struct {
	ref      ui.Ref[*ui.HostNode]
	laidOut  ui.Rect
	onLayout func(ui.Rect)
}

// mount renders what build makes of the scene on a terminal of the scene's size.
func (sc *scene) mount(t utils.TB, build func(*sceneMount) ui.Node, opts ...utils.Option) *sceneMount {
	m := &sceneMount{parts: map[int]*scenePart{}}
	m.onClick = func(ev *ui.MouseEvent) { m.clicked = ev.Target }
	m.h = utils.Render(t, build(m), append(opts, utils.WithSize(sc.w, sc.h))...)
	return m
}

func (m *sceneMount) part(id int) *scenePart {
	p := m.parts[id]
	if p == nil {
		p = &scenePart{}
		p.onLayout = func(rect ui.Rect) { p.laidOut = rect }
		m.parts[id] = p
	}
	return p
}

// hit clicks the cell at (x, y) and returns the id of the node the click landed on, 0 if none.
func (m *sceneMount) hit(x, y int) int {
	m.clicked = nil
	m.h.Click(x, y)
	if m.clicked == nil {
		return 0
	}
	for id, p := range m.parts {
		if p.ref.Current == m.clicked {
			return id
		}
	}
	return -1
}

// element is the whole scene: the root box and the overlay windows.
func (sc *scene) element(m *sceneMount) ui.Node {
	return ui.Fragment(append([]ui.Node{sc.nodeElement(m, sc.root)}, sc.overlays(m)...)...)
}

func (sc *scene) overlays(m *sceneMount) []ui.Node {
	portals := make([]ui.Node, len(sc.portals))
	for i, p := range sc.portals {
		portals[i] = ui.Keyed(strconv.Itoa(p.id), ui.Portal(ui.PortalProps{ZIndex: p.zIndex}, sc.nodeElement(m, p.win)))
	}
	return portals
}

func (sc *scene) nodeElement(m *sceneMount, n *sceneNode) ui.Node {
	part := m.part(n.id)
	props := ui.Props{
		Key:      strconv.Itoa(n.id),
		Style:    n.style,
		Ref:      &part.ref,
		OnLayout: part.onLayout,
		ScrollX:  n.scrollX,
		ScrollY:  n.scrollY,
		Cursor:   n.cursor,
	}
	if n.parent == nil {
		props.OnClick = m.onClick
	}
	switch n.kind {
	case sceneText:
		return ui.TextProps(n.text, props)
	case sceneCanvas:
		return ui.Canvas(n.draw, props)
	}
	children := make([]ui.Node, len(n.children))
	for i, c := range n.children {
		children[i] = sc.nodeElement(m, c)
	}
	return ui.Box(props, children...)
}

// difference describes the first way the re-rendered app differs from the fresh one, or from
// what its own terminal, emulated by vt, shows ("" if there is none).
func (sc *scene) difference(r *rand.Rand, app, fresh *sceneMount, vt *utils.VT) string {
	for _, n := range append(sc.nodes(), sc.root) {
		a, f := app.part(n.id), fresh.part(n.id)
		if a.ref.Current == nil || f.ref.Current == nil {
			return fmt.Sprintf("node %d is mounted=%v, fresh mounted=%v", n.id, a.ref.Current != nil, f.ref.Current != nil)
		}
		if got, want := sceneGeometry(a.ref.Current), sceneGeometry(f.ref.Current); got != want {
			return fmt.Sprintf("node %d (kind %d) geometry\n   %+v\nfresh %+v", n.id, n.kind, got, want)
		}
		if a.laidOut != a.ref.Current.Rect() {
			return fmt.Sprintf("node %d: OnLayout last reported %+v, the node is at %+v", n.id, a.laidOut, a.ref.Current.Rect())
		}
	}
	if d := utils.DiffBuffers(app.h.Screen(), fresh.h.Screen()); d != "" {
		return "screen: " + d
	}
	if d := vt.Diff(app.h.Screen(), 0); d != "" {
		return "terminal: " + d
	}
	freshVT := utils.NewVT(sc.w, sc.h)
	freshVT.Feed(fresh.h.Terminal().TakeOutput())
	if vt.CursorVisible != freshVT.CursorVisible || (vt.CursorVisible && (vt.X != freshVT.X || vt.Y != freshVT.Y)) {
		return fmt.Sprintf("terminal cursor visible=%v at (%d,%d), fresh visible=%v at (%d,%d)",
			vt.CursorVisible, vt.X, vt.Y, freshVT.CursorVisible, freshVT.X, freshVT.Y)
	}
	for y := range sc.h {
		for x := range sc.w {
			if got, want := vt.At(x, y).Link, freshVT.At(x, y).Link; got != want {
				return fmt.Sprintf("terminal cell (%d,%d) links to %q, fresh %q", x, y, got, want)
			}
		}
	}
	for range 24 {
		x, y := r.Intn(sc.w), r.Intn(sc.h)
		if got, want := app.hit(x, y), fresh.hit(x, y); got != want {
			return fmt.Sprintf("a click at (%d,%d) lands on node %d, fresh on node %d", x, y, got, want)
		}
	}
	return ""
}

// sceneGeom is everything a node reports about its place on screen.
type sceneGeom struct {
	Rect, Content, Clip    ui.Rect
	ContentW, ContentH     int
	ScrollX, ScrollY       int
	MaxScrollX, MaxScrollY int
}

func sceneGeometry(n *ui.HostNode) sceneGeom {
	return sceneGeom{
		Rect: n.Rect(), Content: n.ContentRect(), Clip: n.ClipRect(),
		ContentW: n.ContentWidth(), ContentH: n.ContentHeight(),
		ScrollX: n.ScrollX(), ScrollY: n.ScrollY(),
		MaxScrollX: n.MaxScrollX(), MaxScrollY: n.MaxScrollY(),
	}
}
