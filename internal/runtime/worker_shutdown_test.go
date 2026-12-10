package runtime

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/fiber"
	"github.com/nickheyer/matrix/internal/vdom"
)

// Workers are started from anywhere at any time (UseAsync from an effect, user code from a
// timer), including the very moment the engine shuts down and waits for the workers it has.
// Starting one then must be safe. Run with -race.
func TestSpawnWorkerDuringShutdownIsSafe(t *testing.T) {
	root := func(c *fiber.Ctx) vdom.Node { return vdom.Text("w", vdom.HostProps{}) }
	rounds := 1500
	if testing.Short() {
		rounds = 100
	}
	for round := 0; round < rounds; round++ {
		eng, _, done := startTestEngine(t, root, nil)
		stop := make(chan struct{})
		panicked := make(chan any, 1)
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					panicked <- r
				}
			}()
			for {
				select {
				case <-stop:
					return
				default:
				}
				eng.SpawnWorker(context.Background(), func(ctx context.Context) {})
			}
		}()
		eng.Quit()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("engine did not shut down")
		}
		close(stop)
		wg.Wait()
		select {
		case r := <-panicked:
			t.Fatalf("round %d: starting a worker while the engine shut down panicked: %v", round, r)
		default:
		}
	}
}
