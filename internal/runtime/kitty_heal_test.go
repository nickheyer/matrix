package runtime

import (
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/internal/layout"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/internal/vdom"
)

var kittyPutRE = regexp.MustCompile(`\x1b_Ga=p,i=(\d+),`)

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// TestGraphicsErrorRepliesHealImageStoreAndNeverReachTheApp runs the real engine loop against a
// terminal that reports (through the real input path, split across reads) that it no longer
// stores an image the renderer relies on. The engine must re-upload, the application must never
// see a byte of the reply as key input, and the reply must not be mistaken for a failed
// capability probe.
func TestGraphicsErrorRepliesHealImageStoreAndNeverReachTheApp(t *testing.T) {
	mem := term.NewMemoryTerminal(40, 12)
	caps := mem.Capabilities()
	caps.KittyGraphics = true
	caps.CellWidthPx = 8
	caps.CellHeightPx = 16
	mem.SetCapabilities(caps)

	images := map[rune]*term.PixelBuffer{}
	for i, r := range []rune{'a', 'b'} {
		pb := term.NewPixelBuffer(48, 32)
		pb.Clear(style.RGB(uint8(60+i*120), 120, 220))
		images[r] = pb
	}

	var mu sync.Mutex
	var keys []rune
	root := func(c *fiber.Ctx) vdom.Node {
		which, setWhich := fiber.UseState(c, 'a')
		fiber.UseKey(c, func(ev *layout.SyntheticKeyEvent) {
			mu.Lock()
			keys = append(keys, ev.Rune)
			mu.Unlock()
			if ev.Key == term.KeyRune && (ev.Rune == 'a' || ev.Rune == 'b') {
				setWhich(ev.Rune)
			}
		})
		return vdom.Canvas(func(buf *term.Buffer, rect term.Rect) {
			buf.DrawImageWithID(77, term.Rect{X: rect.X + 2, Y: rect.Y + 1, W: 6, H: 2}, images[which], term.GraphicsAuto)
		}, vdom.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}})
	}

	opts := DefaultOptions()
	opts.Terminal = mem
	opts.Headless = false
	opts.DisableProbe = true
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- eng.Run() }()
	defer func() {
		eng.Quit()
		<-done
	}()

	uploads := func() int { return strings.Count(mem.Output(), "\x1b_Ga=t,") }
	lastPutID := func() uint32 {
		m := kittyPutRE.FindAllStringSubmatch(mem.Output(), -1)
		if len(m) == 0 {
			return 0
		}
		id, _ := strconv.ParseUint(m[len(m)-1][1], 10, 32)
		return uint32(id)
	}

	waitFor(t, "mount upload", func() bool { return uploads() == 1 })
	mem.PushInput([]byte("b"))
	waitFor(t, "image b upload", func() bool { return uploads() == 2 })
	mem.PushInput([]byte("a"))
	// Image a is still stored in the terminal: switching back only re-places it.
	waitFor(t, "image a re-placed", func() bool { return strings.Count(mem.Output(), "\x1b_Ga=p,") == 3 })
	if uploads() != 2 {
		t.Fatalf("switching back to a stored image must not upload, got %d uploads", uploads())
	}
	lost := lastPutID()
	if !term.IsKittyStoreImageID(lost) {
		t.Fatalf("unexpected placed image id %d", lost)
	}

	// The terminal lost its store: it answers the put with ENOENT. kitty also names the
	// placement; replies arrive split across reads, with a duplicate and an unrelated OK.
	reply := "\x1b_Gi=" + strconv.FormatUint(uint64(lost), 10) + ",p=77;ENOENT:Put command refers to non-existent image\x1b\\"
	mem.PushInput([]byte(reply[:1]))
	mem.PushInput([]byte(reply[1:9]))
	mem.PushInput([]byte(reply[9 : len(reply)-1]))
	mem.PushInput([]byte(reply[len(reply)-1:] + reply + "\x1b_Gi=" + strconv.FormatUint(uint64(lost), 10) + ";OK\x1b\\"))

	waitFor(t, "heal re-upload", func() bool { return uploads() == 3 })
	out := mem.Output()
	healFrame := out[strings.LastIndex(out, "\x1b_Ga=t,"):]
	if !strings.Contains(healFrame, "\x1b_Ga=p,") || !strings.Contains(healFrame, "a=d,d=I,") {
		t.Fatalf("heal frame must re-put the slot and free the forgotten images: %q", healFrame)
	}
	if strings.Index(healFrame, "a=d,d=I,") < strings.Index(healFrame, "\x1b_Ga=p,") {
		t.Fatalf("heal frame freed the old image before the new placement was live: %q", healFrame)
	}

	// A real key typed right after the reply still arrives, and nothing else ever did.
	mem.PushInput([]byte("z"))
	waitFor(t, "key after replies", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(keys) == 3
	})
	mu.Lock()
	got := string(keys)
	mu.Unlock()
	if got != "baz" {
		t.Fatalf("application saw key input %q, want exactly %q (graphics replies must never surface as keys)", got, "baz")
	}
	if !eng.Capabilities().KittyGraphics {
		t.Fatalf("an error reply to a placement must not be mistaken for a failed capability probe")
	}

	// Stale replies naming the forgotten id change nothing.
	before := len(mem.Output())
	mem.PushInput([]byte(reply))
	mem.PushInput([]byte("q"))
	waitFor(t, "key after stale reply", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(keys) == 4
	})
	if tail := mem.Output()[before:]; strings.Contains(tail, "\x1b_G") {
		t.Fatalf("a stale reply for a forgotten image id caused graphics traffic: %q", tail)
	}
}

// TestGraphicsHealIsDebounced drives the heal path headlessly with a deterministic clock: a
// second loss reported right after a heal is deferred to the debounce deadline instead of
// re-uploading immediately, and replies from the capability probe keep their old meaning.
func TestGraphicsHealIsDebounced(t *testing.T) {
	mem := term.NewMemoryTerminal(40, 12)
	caps := mem.Capabilities()
	caps.KittyGraphics = true
	caps.CellWidthPx = 8
	caps.CellHeightPx = 16
	mem.SetCapabilities(caps)
	clock := fiber.NewFakeClock(time.Time{})

	pb := term.NewPixelBuffer(48, 32)
	pb.Clear(style.RGB(40, 120, 220))
	root := func(c *fiber.Ctx) vdom.Node {
		return vdom.Canvas(func(buf *term.Buffer, rect term.Rect) {
			buf.DrawImageWithID(77, term.Rect{X: rect.X + 2, Y: rect.Y + 1, W: 6, H: 2}, pb, term.GraphicsAuto)
		}, vdom.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}})
	}
	opts := DefaultOptions()
	opts.Terminal = mem
	opts.Headless = true
	opts.Clock = clock
	eng, err := NewEngine(root, opts)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Quit()
	eng.FlushSync()

	currentID := func() int {
		m := kittyPutRE.FindAllStringSubmatch(mem.Output(), -1)
		id, _ := strconv.Atoi(m[len(m)-1][1])
		return id
	}
	uploads := func() int { return strings.Count(mem.Output(), "\x1b_Ga=t,") }
	if uploads() != 1 {
		t.Fatalf("mount uploads=%d, want 1", uploads())
	}

	// An OK reply for one of the renderer's ids is ignored outright.
	eng.InjectEvent(term.KittyGraphicsEvent{ID: currentID(), OK: true, Message: "OK"})
	eng.FlushSync()
	if uploads() != 1 || eng.hasPendingActivity() {
		t.Fatalf("OK replies must be ignored (uploads=%d)", uploads())
	}

	// First loss, long after the upload (the terminal dropped a stored image): healed by the
	// very next frame.
	clock.Advance(10 * time.Second)
	eng.InjectEvent(term.KittyGraphicsEvent{ID: currentID(), Message: "ENOENT:No such image"})
	if !eng.hasPendingActivity() {
		t.Fatalf("a queued graphics error must count as pending work so the loop paints")
	}
	eng.FlushSync()
	if uploads() != 2 {
		t.Fatalf("first loss must heal immediately, uploads=%d", uploads())
	}

	// Second loss 50ms later: inside the debounce window, so nothing is re-uploaded yet...
	clock.Advance(50 * time.Millisecond)
	eng.InjectEvent(term.KittyGraphicsEvent{ID: currentID(), Message: "ENOENT:No such image"})
	eng.FlushSync()
	eng.FlushSync()
	if uploads() != 2 {
		t.Fatalf("a loss inside the debounce window must be deferred, uploads=%d", uploads())
	}
	// ...and exactly one heal happens once the window has passed.
	eng.AdvanceClock(graphicsHealDebounce)
	if uploads() != 3 {
		t.Fatalf("deferred heal must run at the debounce deadline, uploads=%d", uploads())
	}
	eng.AdvanceClock(2 * graphicsHealDebounce)
	if uploads() != 3 || eng.hasPendingActivity() {
		t.Fatalf("heal must settle: uploads=%d pending=%v", uploads(), eng.hasPendingActivity())
	}

	// An error reply for one of the renderer's ids never reaches the capability probe...
	if eng.probeState != nil || !eng.Capabilities().KittyGraphics {
		t.Fatalf("renderer replies must not be treated as capability probe answers")
	}
	// ...while a probe answer (id outside the renderer's range) keeps its meaning.
	eng.InjectEvent(term.KittyGraphicsEvent{ID: 31, Message: "ENOTSUPPORTED"})
	if eng.probeState == nil || eng.Capabilities().KittyGraphics {
		t.Fatalf("probe replies must still reach the probe state")
	}
}
