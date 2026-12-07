package runtime

import (
	"runtime"
	rtmetrics "runtime/metrics"
	"slices"
	"sync"
	"time"

	"github.com/nickheyer/matrix/fiber"
)

// FrameSample records per-phase timing and cell-diff stats for a single rendered frame.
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
	BytesWritten  int
	LayoutVisited int
	LayoutSkipped int
	UnitsWorked   int
	FibersBailed  int
	Interrupted   bool
}

// MetricsSnapshot is an immutable snapshot of live engine telemetry for DevTools.
type MetricsSnapshot struct {
	FrameCount     uint64
	P50FrameTime   time.Duration
	P95FrameTime   time.Duration
	P99FrameTime   time.Duration
	LastFrame      FrameSample
	History        []FrameSample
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
	heapSample     [1]rtmetrics.Sample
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
