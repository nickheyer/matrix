package ui

import (
	"sync"
	"sync/atomic"
	"time"
)

// fbWaitBudget is how long one render waits for directory reads before it goes on without
// them. A local directory is read in well under a millisecond, so in the common case the
// listing is simply there, as if it had been read in place. A huge or remote directory is not
// allowed to hold the UI goroutine any longer than this: its rows show up when the read lands.
const fbWaitBudget = 30 * time.Millisecond

// fbReadGate, when set, is called before every directory read, and fbReadLanded once its listing
// has been stored and the re-render it needs (if any) requested. Tests use them to simulate a
// slow or hung filesystem and to know when a read has landed.
var (
	fbReadGate   atomic.Pointer[func(dir string)]
	fbReadLanded atomic.Pointer[func(dir string)]
)

// fbLoader reads directories for one FileBrowser off the UI goroutine and keeps the listings.
// Listings are refreshed by generation: invalidate marks every listing stale, a stale listing is
// still shown until its replacement has been read (stale-while-revalidate).
type fbLoader struct {
	mu     sync.Mutex
	dirs   map[string]*fbDir
	gen    uint64 // Listings read in an older generation are stale
	build  uint64 // Sequence number of the row build in progress
	closed bool
	missed bool   // A read landed while closed: re-render as soon as the browser is back
	notify func() // Asks for a re-render; called from reader goroutines
}

type fbDir struct {
	entries  []fbListEntry
	have     bool          // entries is a finished read (possibly a stale one)
	gen      uint64        // Generation entries was read in
	inflight chan struct{} // Closed when the read in progress has finished
	slow     bool          // The last read outlasted the budget: renders do not wait for this one again
	late     bool          // A render went on without the read in progress: no render waits for it again, re-render when it lands
	seen     uint64        // Last row build that asked for this directory
}

func newFBLoader() *fbLoader {
	return &fbLoader{dirs: map[string]*fbDir{}}
}

// invalidate marks every listing stale: the next build re-reads what it shows.
func (l *fbLoader) invalidate() {
	l.mu.Lock()
	l.gen++
	l.mu.Unlock()
}

// reset forgets every listing (the browser moved to another root).
func (l *fbLoader) reset() {
	l.mu.Lock()
	l.gen++
	l.dirs = map[string]*fbDir{}
	l.mu.Unlock()
}

// setClosed stops (or resumes) re-render requests from reads that finish late: a browser that is
// unmounted or hidden has nothing to re-render.
func (l *fbLoader) setClosed(closed bool) {
	l.mu.Lock()
	l.closed = closed
	catchUp := !closed && l.missed
	if catchUp {
		l.missed = false
	}
	notify := l.notify
	l.mu.Unlock()
	if catchUp && notify != nil {
		notify()
	}
}

// beginBuild starts a row build; endBuild drops the listings the build did not ask for, so the
// cache holds what is visible and nothing else.
func (l *fbLoader) beginBuild() {
	l.mu.Lock()
	l.build++
	l.mu.Unlock()
}

func (l *fbLoader) endBuild() {
	l.mu.Lock()
	for dir, d := range l.dirs {
		if d.seen != l.build {
			delete(l.dirs, dir)
		}
	}
	l.mu.Unlock()
}

// list returns the entries of dir. A missing or stale listing is read on a separate goroutine
// and waited for until deadline; past it the previous listing is returned as it is (ok reports
// whether there is one at all) and a re-render is requested for when the read has finished.
func (l *fbLoader) list(dir string, deadline time.Time) (entries []fbListEntry, ok bool) {
	l.mu.Lock()
	d := l.dirs[dir]
	if d == nil {
		d = &fbDir{}
		l.dirs[dir] = d
	}
	d.seen = l.build
	for {
		if d.have && d.gen == l.gen {
			break
		}
		ch := d.inflight
		if ch == nil {
			ch = make(chan struct{})
			d.inflight = ch
			go l.read(dir, d, l.gen, ch)
		}
		// Never wait for a read a render has already given up on (a hung read would otherwise
		// hold every render, e.g. each filter keystroke, for the whole budget), nor for a
		// directory known to be slow that already has something to show.
		wait := time.Until(deadline)
		if d.late || (d.slow && d.have) {
			wait = 0
		}
		finished := false
		if wait > 0 {
			l.mu.Unlock()
			timer := time.NewTimer(wait)
			select {
			case <-ch:
				finished = true
			case <-timer.C:
			}
			timer.Stop()
			l.mu.Lock()
		}
		if !finished {
			select {
			case <-ch:
				finished = true
			default:
			}
		}
		if !finished {
			d.late = true
			break
		}
		// The read landed; it may still belong to an older generation, in which case the loop
		// starts the next one within what is left of the budget.
	}
	entries, ok = d.entries, d.have
	l.mu.Unlock()
	return entries, ok
}

func (l *fbLoader) read(dir string, d *fbDir, gen uint64, done chan struct{}) {
	start := time.Now()
	if gate := fbReadGate.Load(); gate != nil {
		(*gate)(dir)
	}
	entries := readFileBrowserDir(dir)
	took := time.Since(start)

	l.mu.Lock()
	d.entries, d.have, d.gen = entries, true, gen
	d.inflight = nil
	d.slow = took > fbWaitBudget
	late := d.late
	d.late = false
	notify := l.notify
	if late && l.closed {
		l.missed = true
		late = false
	}
	close(done)
	l.mu.Unlock()

	if late && notify != nil {
		notify()
	}
	if landed := fbReadLanded.Load(); landed != nil {
		(*landed)(dir)
	}
}
