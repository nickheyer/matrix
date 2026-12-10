package runtime

import (
	"runtime"
	rtmetrics "runtime/metrics"
	"slices"
	"sync"
	"time"

	"github.com/nickheyer/matrix/internal/fiber"
)

// FrameSample records per-phase timing and cell-diff stats for a single rendered frame.
type FrameSample struct {
	Timestamp    time.Time
	Total        time.Duration
	Reconcile    time.Duration
	Commit       time.Duration
	Layout       time.Duration
	Paint        time.Duration
	Diff         time.Duration
	CellsChanged int
	TotalCells   int
	CellsPainted int // Cells the paint stage repainted (TotalCells for a paint from scratch)
	// RowsScrolled is the number of rows the terminal moved itself instead of having them
	// written again (see term.DiffRenderer.NoScrollRegions).
	RowsScrolled  int
	BytesWritten  int
	LayoutVisited int
	LayoutSkipped int
	UnitsWorked   int
	FibersBailed  int
	Interrupted   bool
}

// FlameNode is a lightweight, JSON-serializable snapshot of a Fiber node's timing for Commit Flamegraphs.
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

// MetricsSnapshot is an immutable snapshot of live engine telemetry for DevTools.
type MetricsSnapshot struct {
	FrameCount     uint64
	P50FrameTime   time.Duration
	P95FrameTime   time.Duration
	P99FrameTime   time.Duration
	LastFrame      FrameSample
	History        []FrameSample
	Commits        []CommitRecord
	SlowRenders    []fiber.SlowRenderRecord
	Goroutines     int
	HeapAllocBytes uint64
	InterruptCount uint64
}

// Metrics collects rolling frame performance telemetry with bounded memory.
type Metrics struct {
	mu             sync.Mutex
	ring           [120]FrameSample
	head           int
	count          int
	frameCount     uint64
	interruptCount uint64
	slowLog        []fiber.SlowRenderRecord
	commitRing     [32]CommitRecord
	commitHead     int
	commitCount    int
	commitSeq      uint64
	heapSample     [1]rtmetrics.Sample
}

// RecordCommit appends a per-commit Fiber flamegraph record into the bounded commit ring.
func (m *Metrics) RecordCommit(rec CommitRecord) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.commitSeq++
	rec.Seq = m.commitSeq
	m.commitRing[m.commitHead] = rec
	m.commitHead = (m.commitHead + 1) % len(m.commitRing)
	if m.commitCount < len(m.commitRing) {
		m.commitCount++
	}
}

// BuildFlameTree converts a FiberSnapshot into a compact component-level FlameNode tree,
// stripping DevTools' own Portal subtree and collapsing raw host Box/Text/Fragment wrappers
// so the Commit Flamegraph surfaces real components & boundaries cleanly.
// Returns (root, appRendered) where appRendered is true iff at least one non-DevTools fiber rendered.
func BuildFlameTree(s *fiber.FiberSnapshot) (*FlameNode, bool) {
	if s == nil {
		return nil, false
	}
	var collect func(n *fiber.FiberSnapshot) ([]*FlameNode, bool)
	collect = func(n *fiber.FiberSnapshot) ([]*FlameNode, bool) {
		if n == nil {
			return nil, false
		}
		// Exclude the in-process DevTools Portal subtree completely so DevTools never profiles
		// itself. The Portal says what it is (vdom.PortalProps.DevTools): no guessing from the
		// name of whatever component a DevTools factory happens to render.
		if n.Tag == fiber.Portal && n.DevTools {
			return nil, false
		}

		// Collect component children (flattening transparent HostBox/HostText/HostCanvas/Fragment wrappers).
		var kids []*FlameNode
		anyChildRendered := false
		for _, ch := range n.Children {
			ck, cr := collect(ch)
			if cr {
				anyChildRendered = true
			}
			kids = append(kids, ck...)
		}

		keep := n.Tag == fiber.HostRoot ||
			n.Tag == fiber.FunctionComponent ||
			n.Tag == fiber.MemoComponent ||
			n.Tag == fiber.OffscreenComponent ||
			n.Tag == fiber.Suspense ||
			n.Tag == fiber.ErrorBoundary ||
			n.Tag == fiber.Portal

		if !keep {
			return kids, anyChildRendered
		}

		selfNS := int64(0)
		if n.DidRender && !n.Hidden {
			selfNS = int64(n.ActualDuration)
		}
		treeNS := selfNS
		for _, k := range kids {
			treeNS += k.TreeTime
		}
		didRender := n.DidRender || anyChildRendered
		if n.Tag == fiber.OffscreenComponent && n.Hidden {
			// Hidden Activity boundaries do not render visible UI during visible commits.
			selfNS = 0
			treeNS = 0
			didRender = false
		}
		fn := &FlameNode{
			ID:          n.ID,
			Name:        n.Name,
			SelfTime:    selfNS,
			TreeTime:    treeNS,
			RenderCount: n.RenderCount,
			DidRender:   didRender,
			Hidden:      n.Hidden,
			Children:    kids,
		}
		return []*FlameNode{fn}, didRender
	}

	nodes, anyRendered := collect(s)
	if len(nodes) == 0 {
		return nil, false
	}
	return nodes[0], anyRendered
}

// Record stores a completed frame sample and any slow component warnings.
func (m *Metrics) Record(s FrameSample, slow []fiber.SlowRenderRecord) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ring[m.head] = s
	m.head = (m.head + 1) % len(m.ring)
	if m.count < len(m.ring) {
		m.count++
	}
	m.frameCount++
	if s.Interrupted {
		m.interruptCount++
	}
	if len(slow) > 0 {
		m.slowLog = append(m.slowLog, slow...)
		if len(m.slowLog) > 24 {
			m.slowLog = m.slowLog[len(m.slowLog)-24:]
		}
	}
}

// Snapshot returns an immutable copy of current performance metrics.
func (m *Metrics) Snapshot() MetricsSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()

	snap := MetricsSnapshot{
		FrameCount:     m.frameCount,
		Goroutines:     runtime.NumGoroutine(),
		InterruptCount: m.interruptCount,
	}

	if m.heapSample[0].Name == "" {
		m.heapSample[0].Name = "/memory/classes/heap/objects:bytes"
	}
	rtmetrics.Read(m.heapSample[:])
	if m.heapSample[0].Value.Kind() == rtmetrics.KindUint64 {
		snap.HeapAllocBytes = m.heapSample[0].Value.Uint64()
	}

	if m.count == 0 {
		return snap
	}

	hist := make([]FrameSample, m.count)
	start := (m.head - m.count + len(m.ring)) % len(m.ring)
	durations := make([]time.Duration, m.count)
	for i := 0; i < m.count; i++ {
		sample := m.ring[(start+i)%len(m.ring)]
		hist[i] = sample
		durations[i] = sample.Total
	}
	snap.History = hist
	snap.LastFrame = hist[len(hist)-1]

	slices.Sort(durations)
	snap.P50FrameTime = percentile(durations, 0.50)
	snap.P95FrameTime = percentile(durations, 0.95)
	snap.P99FrameTime = percentile(durations, 0.99)

	if len(m.slowLog) > 0 {
		snap.SlowRenders = make([]fiber.SlowRenderRecord, len(m.slowLog))
		copy(snap.SlowRenders, m.slowLog)
	}
	if m.commitCount > 0 {
		commits := make([]CommitRecord, m.commitCount)
		cStart := (m.commitHead - m.commitCount + len(m.commitRing)) % len(m.commitRing)
		for i := 0; i < m.commitCount; i++ {
			commits[i] = m.commitRing[(cStart+i)%len(m.commitRing)]
		}
		snap.Commits = commits
	}
	return snap
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(float64(len(sorted)-1) * p)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}
