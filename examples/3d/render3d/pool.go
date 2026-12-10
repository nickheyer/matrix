package render3d

import (
	"sync"
	"sync/atomic"
)

// maxPoolWorkers bounds the goroutines the shared pool keeps.
const maxPoolWorkers = 256

// pool is the worker goroutines every Renderer shares. Renders on other goroutines simply
// queue behind each other; the goroutine that renders always works on its own frame too.
var pool struct {
	mu      sync.Mutex
	jobs    chan poolJob
	started int
}

type poolJob struct {
	st     *renderState
	phase  phase
	total  int
	worker int
}

type poolSync struct {
	next atomic.Int64
	wg   sync.WaitGroup
}

// run executes job indices [0, total) of a phase on up to st.workers goroutines, the calling
// one included. Which goroutine runs an index never changes what it writes.
func (r *Renderer) run(st *renderState, p phase, total int) {
	k := min(st.workers, total)
	if k <= 1 {
		for i := range total {
			st.do(p, i, 0)
		}
		return
	}
	jobs := startWorkers(k - 1)
	st.next.Store(0)
	st.wg.Add(k - 1)
	for w := 1; w < k; w++ {
		jobs <- poolJob{st: st, phase: p, total: total, worker: w}
	}
	work(st, p, total, 0)
	st.wg.Wait()
}

func startWorkers(n int) chan poolJob {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if pool.jobs == nil {
		pool.jobs = make(chan poolJob, maxPoolWorkers)
	}
	for ; pool.started < min(n, maxPoolWorkers); pool.started++ {
		go poolWorker(pool.jobs)
	}
	return pool.jobs
}

func poolWorker(jobs chan poolJob) {
	for j := range jobs {
		work(j.st, j.phase, j.total, j.worker)
		j.st.wg.Done()
	}
}

func work(st *renderState, p phase, total, worker int) {
	for {
		i := int(st.next.Add(1)) - 1
		if i >= total {
			return
		}
		st.do(p, i, worker)
	}
}
