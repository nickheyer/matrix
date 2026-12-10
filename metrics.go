package matrix

import (
	"time"

	iruntime "github.com/nickheyer/matrix/internal/runtime"
)

// FrameSample records per-phase timing and cell-diff statistics for a single rendered frame.
type FrameSample struct {
	Timestamp     time.Time
	Total         time.Duration
	Reconcile     time.Duration
	Commit        time.Duration
	Layout        time.Duration
	Paint         time.Duration
	Diff          time.Duration
	CellsChanged  int
	TotalCells    int
	CellsPainted  int
	RowsScrolled  int
	BytesWritten  int
	LayoutVisited int
	LayoutSkipped int
	UnitsWorked   int
	FibersBailed  int
	Interrupted   bool
}

// FlameNode is a JSON-serializable snapshot of a Fiber node's timing for commit flamegraphs.
type FlameNode struct {
	ID          uint64       `json:"id"`
	Name        string       `json:"name"`
	SelfTime    int64        `json:"self_ns"`
	TreeTime    int64        `json:"tree_ns"`
	RenderCount uint64       `json:"renders"`
	DidRender   bool         `json:"did_render,omitempty"`
	Hidden      bool         `json:"hidden,omitempty"`
	Children    []*FlameNode `json:"children,omitempty"`
}

// CommitRecord captures timing and Fiber flamegraph data for one committed render pass.
type CommitRecord struct {
	Seq          uint64     `json:"seq"`
	Timestamp    time.Time  `json:"timestamp"`
	Total        int64      `json:"total_ns"`
	Reconcile    int64      `json:"reconcile_ns"`
	Commit       int64      `json:"commit_ns"`
	Lanes        uint32     `json:"lanes"`
	UnitsWorked  int        `json:"units"`
	FibersBailed int        `json:"bailed"`
	Root         *FlameNode `json:"root,omitempty"`
}

// SlowRenderRecord flags any component whose render exceeded the frame budget.
type SlowRenderRecord struct {
	Name     string
	Duration time.Duration
}

// MetricsSnapshot is an immutable snapshot of live engine performance telemetry.
type MetricsSnapshot struct {
	FrameCount     uint64
	P50FrameTime   time.Duration
	P95FrameTime   time.Duration
	P99FrameTime   time.Duration
	LastFrame      FrameSample
	History        []FrameSample
	Commits        []CommitRecord
	SlowRenders    []SlowRenderRecord
	Goroutines     int
	HeapAllocBytes uint64
	InterruptCount uint64
}

func frameSampleFromInternal(s iruntime.FrameSample) FrameSample {
	return FrameSample{
		Timestamp:     s.Timestamp,
		Total:         s.Total,
		Reconcile:     s.Reconcile,
		Commit:        s.Commit,
		Layout:        s.Layout,
		Paint:         s.Paint,
		Diff:          s.Diff,
		CellsChanged:  s.CellsChanged,
		TotalCells:    s.TotalCells,
		CellsPainted:  s.CellsPainted,
		RowsScrolled:  s.RowsScrolled,
		BytesWritten:  s.BytesWritten,
		LayoutVisited: s.LayoutVisited,
		LayoutSkipped: s.LayoutSkipped,
		UnitsWorked:   s.UnitsWorked,
		FibersBailed:  s.FibersBailed,
		Interrupted:   s.Interrupted,
	}
}

func flameNodeFromInternal(n *iruntime.FlameNode) *FlameNode {
	if n == nil {
		return nil
	}
	out := &FlameNode{
		ID:          n.ID,
		Name:        n.Name,
		SelfTime:    n.SelfTime,
		TreeTime:    n.TreeTime,
		RenderCount: n.RenderCount,
		DidRender:   n.DidRender,
		Hidden:      n.Hidden,
	}
	if len(n.Children) > 0 {
		out.Children = make([]*FlameNode, len(n.Children))
		for i, ch := range n.Children {
			out.Children[i] = flameNodeFromInternal(ch)
		}
	}
	return out
}

func metricsSnapshotFromInternal(s iruntime.MetricsSnapshot) MetricsSnapshot {
	out := MetricsSnapshot{
		FrameCount:     s.FrameCount,
		P50FrameTime:   s.P50FrameTime,
		P95FrameTime:   s.P95FrameTime,
		P99FrameTime:   s.P99FrameTime,
		LastFrame:      frameSampleFromInternal(s.LastFrame),
		Goroutines:     s.Goroutines,
		HeapAllocBytes: s.HeapAllocBytes,
		InterruptCount: s.InterruptCount,
	}
	if len(s.History) > 0 {
		out.History = make([]FrameSample, len(s.History))
		for i, h := range s.History {
			out.History[i] = frameSampleFromInternal(h)
		}
	}
	if len(s.Commits) > 0 {
		out.Commits = make([]CommitRecord, len(s.Commits))
		for i, c := range s.Commits {
			out.Commits[i] = CommitRecord{
				Seq:          c.Seq,
				Timestamp:    c.Timestamp,
				Total:        c.Total,
				Reconcile:    c.Reconcile,
				Commit:       c.Commit,
				Lanes:        c.Lanes,
				UnitsWorked:  c.UnitsWorked,
				FibersBailed: c.FibersBailed,
				Root:         flameNodeFromInternal(c.Root),
			}
		}
	}
	if len(s.SlowRenders) > 0 {
		out.SlowRenders = make([]SlowRenderRecord, len(s.SlowRenders))
		for i, r := range s.SlowRenders {
			out.SlowRenders[i] = SlowRenderRecord{Name: r.Name, Duration: r.Duration}
		}
	}
	return out
}
