package runtime

import (
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/internal/vdom"
)

// TargetFPS is a cap. State that changes faster than the frame rate - a 2ms timer here, a
// widget that reports back from its paint, two intervals in one application - is painted with
// the next frame tick, not the moment the previous frame's write returns: on a terminal that
// drains at once that was one frame per update, however many frames a second were asked for.
func TestStateUpdatesArePacedToTargetFPS(t *testing.T) {
	var set atomic.Pointer[func(func(int) int)]
	root := func(c *fiber.Ctx) vdom.Node {
		n, setN := fiber.UseStateFunc(c, 0)
		set.Store(&setN)
		return vdom.Text("n="+strconv.Itoa(n), vdom.HostProps{})
	}
	const fps = 20
	eng, _, done := startTestEngine(t, root, func(o *Options) { o.TargetFPS = fps })
	defer func() {
		eng.Quit()
		<-done
	}()
	testWaitFor(t, "initial frame", 2*time.Second, func() bool { return eng.MetricsSnapshot().FrameCount > 0 })

	const window = 600 * time.Millisecond
	before := eng.MetricsSnapshot().FrameCount
	start := time.Now()
	updates := 0
	for time.Since(start) < window {
		(*set.Load())(func(n int) int { return n + 1 })
		updates++
		time.Sleep(2 * time.Millisecond)
	}
	elapsed := time.Since(start)
	frames := int(eng.MetricsSnapshot().FrameCount - before)

	want := int(elapsed.Seconds()*fps) + 1
	if frames > want+want/2 {
		t.Fatalf("%d frames in %v at TargetFPS %d (%d updates): want about %d", frames, elapsed.Round(time.Millisecond), fps, updates, want)
	}
	if frames < want/2 {
		t.Fatalf("only %d frames in %v at TargetFPS %d: the updates were not painted", frames, elapsed.Round(time.Millisecond), fps)
	}
}
