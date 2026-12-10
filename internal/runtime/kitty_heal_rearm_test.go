package runtime

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/internal/vdom"
)

// earlyClock is a Clock (as WithClock accepts) whose timers fire a little before Now() says
// they are due - what a clock with a coarse or per-frame cached Now() looks like to its users.
type earlyClock struct {
	*fiber.FakeClock
	early time.Duration
}

func (c earlyClock) AfterFunc(d time.Duration, fn func()) fiber.Cleanup {
	return c.FakeClock.AfterFunc(max(0, d-c.early), fn)
}

// The debounce timer of a deferred graphics heal having fired means no timer is pending any
// more. If the heal still is not due when the frame it woke gets to it, another timer must be
// armed: otherwise the loss stays pending with nothing left to wake the loop for it.
func TestGraphicsHealRearmsWhenDebounceTimerFiredEarly(t *testing.T) {
	mem := term.NewMemoryTerminal(40, 12)
	caps := mem.Capabilities()
	caps.KittyGraphics = true
	caps.CellWidthPx = 8
	caps.CellHeightPx = 16
	mem.SetCapabilities(caps)
	fake := fiber.NewFakeClock(time.Time{})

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
	opts.Clock = earlyClock{FakeClock: fake, early: 20 * time.Millisecond}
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
	lose := func() {
		eng.InjectEvent(term.KittyGraphicsEvent{ID: currentID(), Message: "ENOENT:No such image"})
		eng.FlushSync()
	}

	fake.Advance(10 * time.Second)
	lose() // healed at once
	if uploads() != 2 {
		t.Fatalf("first loss: uploads=%d, want 2", uploads())
	}
	fake.Advance(50 * time.Millisecond)
	lose() // inside the debounce window: deferred, timer armed
	if uploads() != 2 || fake.PendingCount() != 1 {
		t.Fatalf("deferred loss: uploads=%d timers=%d, want 2 and 1", uploads(), fake.PendingCount())
	}

	// The timer fires 20ms before the window closes; the frame it wakes cannot heal yet.
	fake.Advance(graphicsHealDebounce - 50*time.Millisecond - 20*time.Millisecond)
	if !eng.hasPendingActivity() {
		t.Fatalf("the fired debounce timer did not ask for a frame")
	}
	eng.FlushSync()
	if uploads() == 2 && fake.PendingCount() == 0 {
		t.Fatalf("the heal is still deferred but no timer is armed for it: nothing will ever wake the loop")
	}

	// Let the re-armed timer(s) run their course: the heal happens, exactly once.
	for i := 0; i < 10 && uploads() == 2; i++ {
		fake.Advance(5 * time.Millisecond)
		if eng.hasPendingActivity() {
			eng.FlushSync()
		}
	}
	if uploads() != 3 {
		t.Fatalf("deferred heal never ran: uploads=%d", uploads())
	}
	fake.Advance(2 * graphicsHealDebounce)
	eng.FlushSync()
	if uploads() != 3 || eng.hasPendingActivity() || fake.PendingCount() != 0 {
		t.Fatalf("heal did not settle: uploads=%d pending=%v timers=%d", uploads(), eng.hasPendingActivity(), fake.PendingCount())
	}
}
