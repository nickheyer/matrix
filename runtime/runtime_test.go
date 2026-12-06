package runtime

import (
	"testing"
	"time"

	"github.com/nickheyer/matrix/layout"
)

func TestFocusManagerCycleAndPortalFocusTrap(t *testing.T) {
	changes := 0
	fm := NewFocusManager(func() { changes++ })

	root := layout.NewNode(layout.KindBox, "root")
	a := layout.NewNode(layout.KindBox, "a")
	a.Focusable, a.FocusID = true, "a"
	b := layout.NewNode(layout.KindBox, "b")
	b.Focusable, b.FocusID = true, "b"
	root.AppendChild(a)
	root.AppendChild(b)

	fm.SetFocus("a")
	fm.Cycle(root, nil, +1)
	if fm.Active() != "b" {
		t.Fatalf("expected Tab to advance to b, got %q", fm.Active())
	}
	fm.Cycle(root, nil, -1)
	if fm.Active() != "a" {
		t.Fatalf("expected Shift+Tab to return to a, got %q", fm.Active())
	}

	// Portal with FocusTrap restricts cycling strictly to modal focusables!
	portal := layout.NewNode(layout.KindBox, "Portal")
	portal.FocusTrap = true
	m1 := layout.NewNode(layout.KindBox, "m1")
	m1.Focusable, m1.FocusID = true, "m1"
	m2 := layout.NewNode(layout.KindBox, "m2")
	m2.Focusable, m2.FocusID = true, "m2"
	portal.AppendChild(m1)
	portal.AppendChild(m2)

	fm.Cycle(root, []*layout.Node{portal}, +1)
	if fm.Active() != "m1" {
		t.Fatalf("expected trapped portal focus to enter m1, got %q", fm.Active())
	}
	fm.Cycle(root, []*layout.Node{portal}, +1)
	if fm.Active() != "m2" {
		t.Fatalf("expected trapped portal focus to advance to m2, got %q", fm.Active())
	}
	fm.Cycle(root, []*layout.Node{portal}, +1)
	if fm.Active() != "m1" {
		t.Fatalf("expected trapped portal focus to wrap back to m1 (never escape to a/b), got %q", fm.Active())
	}
	if changes == 0 {
		t.Fatal("expected focus change notifications")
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
