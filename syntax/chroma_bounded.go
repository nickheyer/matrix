package syntax

import (
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/nickheyer/matrix/ui/editor"
)

// Chroma lexers are selected from untrusted names (Markdown fence info strings,
// file extensions, content detection) and run for the UI. Some never finish, so
// every tokenization is bounded three ways:
//
//  1. brokenChromaLexers below are never selected: they highlight as plain text.
//  2. A guard below chroma.Coalesce aborts a token stream that stops advancing
//     (a run of more than maxEmptyTokenRun empty tokens) or whose text is not
//     the input text, and the document falls back to plain text.
//  3. Lexing runs on its own goroutine. The UI waits at most chromaFrameBudget
//     between two PrepareDocument calls (one render) and treats a lexer that
//     yields no token for chromaStallTimeout of time in which it could have
//     run as hung (time the process spends suspended or starved does not
//     count; see chromaLexWorker.await): the document falls back to plain
//     text and the lexer is disabled. A Go goroutine cannot be
//     stopped from outside, so a lexer looping inside Chroma without yielding
//     keeps that one goroutine busy; the lexer stays disabled for as long as
//     that goroutine runs (forever, for a true infinite loop), so there is
//     never a second one, and it is enabled again if the goroutine finishes
//     after all (a lexer that was only slow). (1) keeps every lexer known to
//     loop from ever starting.

// brokenChromaLexers lists the Chroma lexers that never finish on ordinary
// text in github.com/alecthomas/chroma/v2 v2.27.0, as found by
// TestChromaLexerSweep, which fails when a lexer outside this list hangs
// or a listed one no longer does (check it after every Chroma upgrade). Both
// have a rule matching the empty string (`[a-zA-Z0-9_]*` in JSONata) that
// emits empty tokens forever; chroma.Coalesce skips empty tokens in an endless
// loop.
var brokenChromaLexers = map[string]struct{}{
	"JSONata": {},
	"Jungle":  {},
}

// isBrokenChromaLexer reports whether lex must never be used for highlighting.
func isBrokenChromaLexer(lex chroma.Lexer) bool {
	if lex == nil || lex.Config() == nil {
		return false
	}
	_, broken := brokenChromaLexers[lex.Config().Name]
	return broken
}

// usableChromaLexer returns lex, or the plain-text fallback lexer when lex is
// nil or listed in brokenChromaLexers.
func usableChromaLexer(lex chroma.Lexer) chroma.Lexer {
	if lex == nil || isBrokenChromaLexer(lex) {
		return lexers.Fallback
	}
	return lex
}

const (
	// maxEmptyTokenRun is the longest run of zero-length tokens accepted
	// before a lexer is considered stuck; the sweep corpus never produces
	// more than 7 in a row.
	maxEmptyTokenRun = 1024
	// chromaPollInterval is how often a waiting caller checks lexer progress.
	chromaPollInterval = 10 * time.Millisecond
	// chromaLookaheadLines is how far past the requested line one request lexes.
	chromaLookaheadLines = 64
	// minStallTicks is the fewest ticks of the wait for a lexer that its
	// stall must be observed over before it is declared hung (see
	// chromaLexWorker.await).
	minStallTicks = 2
)

// The time bounds below are variables only so that tests comparing
// highlighted output can lift them: on a loaded machine a healthy lexer can
// miss them, and the lines it did not reach are plain.
var (
	// chromaStallTimeout is how long a lexer may go without yielding a token,
	// counting only time in which it could have run, before it is considered
	// hung. Healthy lexers yield within ~30ms (~100ms for a first-use regexp
	// compilation under -race) in the sweep corpus.
	chromaStallTimeout = 200 * time.Millisecond
	// chromaFrameBudget bounds the total time HighlightLine calls wait for the
	// lexer between two PrepareDocument calls; lines not lexed by then are
	// plain until a later render. It exceeds chromaStallTimeout so a hung
	// lexer is recognized within one render while the process runs normally.
	chromaFrameBudget = 250 * time.Millisecond
)

// waitClock is the time source of chromaLexWorker.await.
type waitClock interface {
	now() time.Time
	// timer returns a channel that receives once d has passed, and a
	// function that releases the timer early.
	timer(d time.Duration) (<-chan time.Time, func())
}

// realWaitClock is the wall clock.
type realWaitClock struct{}

func (realWaitClock) now() time.Time { return time.Now() }

func (realWaitClock) timer(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTimer(d)
	return t.C, func() { t.Stop() }
}

func (h *ChromaHighlighter) waitClock() waitClock {
	if h != nil && h.clock != nil {
		return h.clock
	}
	return realWaitClock{}
}

// hungChromaLexers maps the name of a lexer whose worker stalled to that
// worker, for as long as the worker's goroutine is still running.
var hungChromaLexers sync.Map

func chromaLexerName(lex chroma.Lexer) string {
	if lex == nil || lex.Config() == nil {
		return ""
	}
	return lex.Config().Name
}

func chromaLexerHung(lex chroma.Lexer) bool {
	_, hung := hungChromaLexers.Load(chromaLexerName(lex))
	return hung
}

// lexGuard checks a raw token stream against the text it tokenises.
type lexGuard struct {
	text     string
	pos      int
	emptyRun int
	tripped  bool
	progress *atomic.Int64
}

// guardedLexer applies a lexGuard to the raw (uncoalesced) token stream, where
// empty tokens are still visible.
type guardedLexer struct {
	chroma.Lexer
	guard *lexGuard
}

// Tokenise implements [chroma.Lexer], returning a guarded iterator that ends
// early when the token stream runs away or diverges from text.
func (l guardedLexer) Tokenise(opts *chroma.TokeniseOptions, text string) (chroma.Iterator, error) {
	it, err := l.Lexer.Tokenise(opts, text)
	if err != nil {
		return nil, err
	}
	g := l.guard
	g.text = text
	return func() chroma.Token {
		if g.tripped {
			return chroma.EOF
		}
		tok := it()
		if tok == chroma.EOF {
			return tok
		}
		g.progress.Add(1)
		if tok.Value == "" {
			if g.emptyRun++; g.emptyRun > maxEmptyTokenRun {
				g.tripped = true
				return chroma.EOF
			}
			return tok
		}
		g.emptyRun = 0
		end := g.pos + len(tok.Value)
		aligned := end <= len(g.text) && g.text[g.pos:end] == tok.Value
		if !aligned && end == len(g.text)+1 {
			// Lexers configured with EnsureNL append one '\n' to the text.
			aligned = g.text[g.pos:]+"\n" == tok.Value
		}
		if !aligned {
			g.tripped = true
			return chroma.EOF
		}
		g.pos = end
		return tok
	}, nil
}

// chromaLexResult carries the final spans of lines [from, from+len(spans)).
type chromaLexResult struct {
	from  int
	spans [][]editor.TokenSpan
	// done reports that the rest of the document has no further spans.
	done bool
	// failed reports that the guard aborted the token stream: the document
	// must be shown as plain text.
	failed bool
}

// chromaLexWorker tokenises one document snapshot on its own goroutine, one
// request (lex through line N) at a time.
type chromaLexWorker struct {
	req      chan int
	resp     chan chromaLexResult
	progress atomic.Int64
	lexer    chroma.Lexer
	stopOnce sync.Once
	// cleanup stops the worker if its highlighter becomes unreachable while
	// the worker waits for a request that will never come.
	cleanup runtime.Cleanup

	stateMu   sync.Mutex
	exited    bool // run has returned
	abandoned bool // declared hung while running

	// Owned by the requesting side.
	busy bool
	seen int64
	// stalled is how much time the worker has had to run since its progress
	// last changed, measured over stallTicks ticks of await.
	stalled    time.Duration
	stallTicks int
}

// startChromaLexWorker starts tokenising text, whose lines have the byte
// lengths lineLens, with lexer styled by style. style must not reference the
// highlighter, or the worker would keep it reachable.
func startChromaLexWorker(lexer chroma.Lexer, style func(chroma.TokenType) (TokenStyle, bool), lineLens []int, text string) *chromaLexWorker {
	w := &chromaLexWorker{req: make(chan int, 1), resp: make(chan chromaLexResult, 1), lexer: lexer}
	go w.run(style, lineLens, text)
	return w
}

func (w *chromaLexWorker) run(style func(chroma.TokenType) (TokenStyle, bool), lineLens []int, text string) {
	defer func() {
		w.stateMu.Lock()
		w.exited = true
		if w.abandoned {
			// It finished after all: the lexer was slow, not stuck.
			hungChromaLexers.CompareAndDelete(chromaLexerName(w.lexer), w)
		}
		w.stateMu.Unlock()
	}()
	guard := &lexGuard{progress: &w.progress}
	it, err := chroma.Coalesce(guardedLexer{Lexer: w.lexer, guard: guard}).Tokenise(&chroma.TokeniseOptions{
		State:    "root",
		EnsureLF: false,
	}, text)
	w.progress.Add(1)

	line, col := 0, 0
	var pending []editor.TokenSpan
	for target := range w.req {
		if err != nil || it == nil {
			w.resp <- chromaLexResult{done: true}
			return
		}
		res := chromaLexResult{from: line}
		for line <= target && line < len(lineLens) {
			tok := it()
			if tok == chroma.EOF {
				if guard.tripped {
					w.resp <- chromaLexResult{failed: true, done: true}
					return
				}
				res.spans = append(res.spans, NormalizeSpans(lineLens[line], pending))
				line = len(lineLens)
				break
			}
			if tok.Value == "" {
				continue
			}
			ts, styled := style(tok.Type)
			val := tok.Value
			for len(val) > 0 {
				nl := strings.IndexByte(val, '\n')
				seg := val
				if nl >= 0 {
					seg, val = val[:nl], val[nl+1:]
				} else {
					val = ""
				}
				if seg != "" && line < len(lineLens) {
					if styled {
						pending = append(pending, ts.Span(col, col+len(seg)))
					}
					col += len(seg)
				}
				if nl >= 0 {
					if line < len(lineLens) {
						res.spans = append(res.spans, NormalizeSpans(lineLens[line], pending))
					}
					pending = pending[:0]
					line++
					col = 0
				}
			}
		}
		res.done = line >= len(lineLens)
		w.resp <- res
		if res.done {
			return
		}
	}
}

// request asks the worker for lines through target unless a request is
// already outstanding.
func (w *chromaLexWorker) request(target int) {
	if w.busy {
		return
	}
	w.req <- target
	w.busy = true
	w.seen = w.progress.Load()
	w.stalled, w.stallTicks = 0, 0
}

// await waits for the outstanding request's result while *budget (nanoseconds)
// lasts. It reports hung when the lexer has yielded nothing for
// chromaStallTimeout of time in which it could have run.
//
// That time is not read off the wall clock but added up from the ticks of
// the wait itself (one per chromaPollInterval), and only while the worker
// shows no progress. A tick that fires on time shows that the process and its
// scheduler ran throughout the interval while the worker goroutine was
// runnable, so the whole interval counts. A tick that fires late shows that
// the process was suspended (SIGSTOP, a sleeping machine) or starved for the
// excess, when the worker may not have run at all, so it counts for no more
// than twice its interval (stallCredit). Time between waits counts for
// nothing. A suspension of any length thus adds at most two poll intervals to
// the stall, and the lexer is declared hung only after the timeout has been
// observed over at least minStallTicks ticks. The frame budget, which bounds
// how long the UI waits, stays on the wall clock.
func (w *chromaLexWorker) await(budget *atomic.Int64, clock waitClock) (res chromaLexResult, ok, hung bool) {
	if clock == nil {
		clock = realWaitClock{}
	}
	for {
		select {
		case res = <-w.resp:
			w.busy = false
			return res, true, false
		default:
		}
		if p := w.progress.Load(); p != w.seen {
			w.seen, w.stalled, w.stallTicks = p, 0, 0
		} else if w.stalled >= chromaStallTimeout && w.stallTicks >= minStallTicks {
			return res, false, true
		}
		remaining := time.Duration(budget.Load())
		if remaining <= 0 {
			return res, false, false
		}
		wait := min(remaining, chromaPollInterval)
		start := clock.now()
		tick, stop := clock.timer(wait)
		select {
		case res = <-w.resp:
			stop()
			budget.Add(-int64(clock.now().Sub(start)))
			w.busy = false
			return res, true, false
		case <-tick:
			elapsed := clock.now().Sub(start)
			budget.Add(-int64(elapsed))
			w.stalled += stallCredit(wait, elapsed)
			w.stallTicks++
		}
	}
}

// stallCredit returns how much of a tick of await that was due after wait and
// fired after elapsed counts towards a lexer's stall: all of it when the tick
// is on time, no more than twice wait when it is late.
func stallCredit(wait, elapsed time.Duration) time.Duration {
	return min(elapsed, 2*wait)
}

// stop tells the worker to exit after its current request. It may be called
// more than once.
func (w *chromaLexWorker) stop() {
	w.stopOnce.Do(func() { close(w.req) })
}

// markHung disables the worker's lexer while its goroutine keeps running.
func (w *chromaLexWorker) markHung() {
	w.stateMu.Lock()
	if !w.exited {
		w.abandoned = true
		hungChromaLexers.Store(chromaLexerName(w.lexer), w)
	}
	w.stateMu.Unlock()
	w.stop()
}

// tokenizeSingleLine tokenises one line on its own under the same bounds as a
// document.
func (h *ChromaHighlighter) tokenizeSingleLine(lineText string) []editor.TokenSpan {
	if h.lexer == nil || chromaLexerHung(h.lexer) {
		return nil
	}
	w := startChromaLexWorker(h.lexer, h.tokenStyler(), []int{len(lineText)}, strings.ReplaceAll(lineText, "\r\n", "\n"))
	w.request(0)
	var budget atomic.Int64
	budget.Store(int64(chromaFrameBudget))
	res, ok, hung := w.await(&budget, h.waitClock())
	if hung {
		w.markHung()
		return nil
	}
	w.stop()
	if !ok || res.failed || len(res.spans) == 0 {
		return nil
	}
	return res.spans[0]
}

// lexThrough has the worker lex until line target has final spans, waiting no
// longer than the remaining frame budget. Callers hold mu.
func (h *ChromaHighlighter) lexThrough(target int) {
	for h.linesDone <= target && h.worker != nil {
		w := h.worker
		w.request(target + chromaLookaheadLines)
		res, ok, hung := w.await(&h.waitBudget, h.waitClock())
		if hung {
			w.markHung()
			h.stopWorker()
			h.plainDocument()
			return
		}
		if !ok {
			return // out of budget: these lines stay plain until a later render
		}
		if res.failed {
			h.stopWorker()
			h.plainDocument()
			return
		}
		for i, spans := range res.spans {
			h.cachedLines[res.from+i].spans = spans
		}
		h.linesDone = res.from + len(res.spans)
		if res.done {
			h.linesDone = len(h.cachedLines)
			h.stopWorker()
		}
	}
}

// startWorker starts lexing the cached document, whose lines have the byte
// lengths lineLens. Callers hold mu.
func (h *ChromaHighlighter) startWorker(lineLens []int, text string) {
	w := startChromaLexWorker(h.lexer, h.tokenStyler(), lineLens, text)
	// Between renders the worker waits for its next request. If the
	// highlighter is dropped first (a closed file, every Markdown render),
	// that request never comes: stop the worker once the highlighter is
	// unreachable instead of leaking it with the document.
	w.cleanup = runtime.AddCleanup(h, (*chromaLexWorker).stop, w)
	h.worker = w
}

// plainDocument drops every span of the cached document. Callers hold mu.
func (h *ChromaHighlighter) plainDocument() {
	for i := range h.cachedLines {
		h.cachedLines[i].spans = nil
	}
	h.linesDone = len(h.cachedLines)
}

// stopWorker stops the current document's worker, if any. Callers hold mu.
func (h *ChromaHighlighter) stopWorker() {
	if h.worker != nil {
		h.worker.cleanup.Stop()
		h.worker.stop()
		h.worker = nil
	}
}
