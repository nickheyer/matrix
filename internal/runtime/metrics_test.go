package runtime

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix/internal/fiber"
)

func TestMetricsCommitsFlameTreeAndBounds(t *testing.T) {
	var m Metrics
	emptySnap := m.Snapshot()
	if emptySnap.FrameCount != 0 {
		t.Fatalf("expected 0 FrameCount initially, got %d", emptySnap.FrameCount)
	}
	if percentile(nil, 0.5) != 0 {
		t.Fatal("expected percentile(nil) = 0")
	}

	// Record > 24 slow renders and > 32 commits to verify bounded ring buffers.
	slowBatch := make([]fiber.SlowRenderRecord, 30)
	for i := range slowBatch {
		slowBatch[i] = fiber.SlowRenderRecord{Name: "SlowComp", Duration: time.Millisecond}
	}
	m.Record(FrameSample{Total: time.Millisecond, Interrupted: true}, slowBatch)
	for i := 0; i < 35; i++ {
		m.RecordCommit(CommitRecord{Total: int64(i)})
	}
	snap := m.Snapshot()
	if len(snap.SlowRenders) != 24 || len(snap.Commits) != 32 || snap.InterruptCount != 1 {
		t.Fatalf("unexpected bounded metrics: slow=%d commits=%d interrupts=%d",
			len(snap.SlowRenders), len(snap.Commits), snap.InterruptCount)
	}

	// BuildFlameTree covering nil, DevTools portal skip, Offscreen hidden skip, and component roll-up.
	if root, ok := BuildFlameTree(nil); root != nil || ok {
		t.Fatal("BuildFlameTree(nil) should return nil, false")
	}
	tree := &fiber.FiberSnapshot{
		ID:        1,
		Tag:       fiber.HostRoot,
		Name:      "HostRoot",
		DidRender: true,
		Children: []*fiber.FiberSnapshot{
			{
				ID:       2,
				Tag:      fiber.Portal,
				DevTools: true,
				Children: []*fiber.FiberSnapshot{
					{ID: 3, Tag: fiber.FunctionComponent, Name: "devtools.devToolsComponent"},
				},
			},
			{
				ID:        4,
				Tag:       fiber.OffscreenComponent,
				Name:      "Activity",
				Hidden:    true,
				DidRender: true,
			},
			{
				ID:   5,
				Tag:  fiber.HostComponent,
				Name: "Box",
				Children: []*fiber.FiberSnapshot{
					{ID: 6, Tag: fiber.FunctionComponent, Name: "App", DidRender: true, ActualDuration: 5000},
				},
			},
		},
	}
	flame, appRendered := BuildFlameTree(tree)
	if flame == nil || !appRendered || len(flame.Children) != 2 {
		t.Fatalf("unexpected BuildFlameTree result: flame=%+v appRendered=%v", flame, appRendered)
	}
}

func TestMetricsPercentilesAndBoundedSlowLog(t *testing.T) {
	var m Metrics
	now := time.Now()
	for i := 1; i <= 100; i++ {
		m.Record(FrameSample{
			Timestamp: now,
			Total:     time.Duration(i) * 100 * time.Microsecond,
		}, nil)
	}
	snap := m.Snapshot()
	if snap.FrameCount != 100 {
		t.Fatalf("expected 100 frames, got %d", snap.FrameCount)
	}
	if snap.P50FrameTime < 4*time.Millisecond || snap.P50FrameTime > 6*time.Millisecond {
		t.Fatalf("unexpected P50: %v", snap.P50FrameTime)
	}
	if snap.P99FrameTime < 9*time.Millisecond {
		t.Fatalf("unexpected P99: %v", snap.P99FrameTime)
	}
}
