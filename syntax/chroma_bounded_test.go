package syntax

import (
	"sync"
	"testing"
	"time"

	chroma "github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/nickheyer/matrix/ui/editor"
)

// testHangGuard bounds every wait in the tests below that drive the lexer
// wait loop with testWaitClock; none of them takes real time otherwise.
const testHangGuard = 10 * time.Second

// testWaitClock is a waitClock that stands still until the test moves it.
type testWaitClock struct {
	mu      sync.Mutex
	t       time.Time
	pending []testWaitTimer
	// armed receives a value for every timer created.
	armed chan struct{}
}

type testWaitTimer struct {
	due time.Time
	ch  chan time.Time
}

// newTestWaitClock creates a waitClock that stands still until the test moves it.
func newTestWaitClock() *testWaitClock {
	return &testWaitClock{t: time.Unix(1_000_000_000, 0), armed: make(chan struct{}, 4096)}
}

func (c *testWaitClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testWaitClock) timer(d time.Duration) (<-chan time.Time, func()) {
	ch := make(chan time.Time, 1)
	c.mu.Lock()
	c.pending = append(c.pending, testWaitTimer{due: c.t.Add(d), ch: ch})
	c.mu.Unlock()
	c.armed <- struct{}{}
	return ch, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		for i, p := range c.pending {
			if p.ch == ch {
				c.pending = append(c.pending[:i], c.pending[i+1:]...)
				return
			}
		}
	}
}

// fire moves the clock to late after the earliest pending timer is due and
// fires every timer due by then.
func (c *testWaitClock) fire(t *testing.T, late time.Duration) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.pending) == 0 {
		t.Fatal("no timer is pending")
	}
	next := c.pending[0].due
	for _, p := range c.pending {
		if p.due.Before(next) {
			next = p.due
		}
	}
	if next.After(c.t) {
		c.t = next
	}
	c.t = c.t.Add(late)
	kept := c.pending[:0]
	for _, p := range c.pending {
		if p.due.After(c.t) {
			kept = append(kept, p)
		} else {
			p.ch <- c.t
		}
	}
	c.pending = kept
}

// parkedLexer is Chroma's Go lexer under a name of its own whose first token
// waits until release is closed: a worker that gets no chance to run, as in a
// process that is suspended or starved.
type parkedLexer struct {
	chroma.Lexer
	config  *chroma.Config
	parked  chan struct{} // closed when the worker reaches its first token
	release chan struct{}
}

func newParkedLexer(t *testing.T, name string) *parkedLexer {
	base := lexers.Get("go")
	cfg := *base.Config()
	cfg.Name = name
	l := &parkedLexer{Lexer: base, config: &cfg, parked: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(l.unpark)
	return l
}

func (l *parkedLexer) Config() *chroma.Config { return l.config }

func (l *parkedLexer) Tokenise(opts *chroma.TokeniseOptions, text string) (chroma.Iterator, error) {
	it, err := l.Lexer.Tokenise(opts, text)
	if err != nil {
		return nil, err
	}
	var once sync.Once
	return func() chroma.Token {
		once.Do(func() {
			close(l.parked)
			<-l.release
		})
		return it()
	}, nil
}

// unpark lets the worker run; it may be called more than once.
func (l *parkedLexer) unpark() {
	select {
	case <-l.release:
	default:
		close(l.release)
	}
}

const testParkedSrc = "package main\n\nfunc main() {}\n"

// testRender runs one render of line on its own goroutine, as the UI does:
// PrepareDocument, then HighlightLine.
func testRender(hl *ChromaHighlighter, doc *editor.Document, line int) <-chan []editor.TokenSpan {
	out := make(chan []editor.TokenSpan, 1)
	go func() {
		hl.PrepareDocument(doc)
		out <- hl.HighlightLine(line, doc.Line(line))
	}()
	return out
}

// testWaitFor waits for ch to be closed or to receive.
func testWaitFor(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(testHangGuard):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// testRenderDone returns the spans of a render that must finish.
func testRenderDone(t *testing.T, render <-chan []editor.TokenSpan) []editor.TokenSpan {
	t.Helper()
	select {
	case spans := <-render:
		return spans
	case <-time.After(testHangGuard):
		t.Fatal("the render did not return")
		return nil
	}
}

// testNextTick waits until the render arms its next tick and reports true,
// or reports false with the render's spans if it returns instead.
func testNextTick(t *testing.T, clk *testWaitClock, render <-chan []editor.TokenSpan) (bool, []editor.TokenSpan) {
	t.Helper()
	select {
	case <-clk.armed:
		return true, nil
	case spans := <-render:
		return false, spans
	case <-time.After(testHangGuard):
		t.Fatal("the render neither armed a tick nor returned")
		return false, nil
	}
}

// TestChromaStalledLexerIsCondemnedOnTicksOnTime: a worker that makes no
// progress while the wait loop's ticks arrive on time had every chance to run,
// and is declared hung once chromaStallTimeout of them have passed, within
// one render: the document is plain and the lexer is disabled. Ticks that
// arrive late count for no more than twice their interval, so such a lexer is
// still declared hung, only after more of them.
func TestChromaStalledLexerIsCondemnedOnTicksOnTime(t *testing.T) {
	t.Run("ticks on time", func(t *testing.T) {
		clk := newTestWaitClock()
		lex := newParkedLexer(t, "Go (stalled, ticks on time)")
		hl := &ChromaHighlighter{lexer: lex, palette: PaletteFromTheme(nil), clock: clk}
		doc := editor.NewDocument(testParkedSrc)

		render := testRender(hl, doc, 0)
		testWaitFor(t, lex.parked, "the worker to reach its first token")
		ticks := 0
		for {
			armed, _ := testNextTick(t, clk, render)
			if !armed {
				break
			}
			ticks++
			clk.fire(t, 0)
		}
		if !chromaLexerHung(lex) {
			t.Fatalf("a worker that did not run through %d ticks on time (%v) is not declared hung", ticks, time.Duration(ticks)*chromaPollInterval)
		}
		if waited := time.Duration(ticks) * chromaPollInterval; waited < chromaStallTimeout || waited >= chromaFrameBudget {
			t.Errorf("declared hung after %v of ticks, want at least the stall timeout %v and less than one render's budget %v", waited, chromaStallTimeout, chromaFrameBudget)
		}
		for i := 0; i < doc.LineCount(); i++ {
			if spans := testRenderDone(t, testRender(hl, doc, i)); len(spans) > 0 {
				t.Errorf("line %d %q of the condemned document has spans %v", i, doc.Line(i), spans)
			}
		}
	})

	t.Run("ticks an hour late", func(t *testing.T) {
		clk := newTestWaitClock()
		lex := newParkedLexer(t, "Go (stalled, ticks late)")
		hl := &ChromaHighlighter{lexer: lex, palette: PaletteFromTheme(nil), clock: clk}
		doc := editor.NewDocument(testParkedSrc)

		// Each render's budget is spent by its first, late tick.
		renders := 0
		for !chromaLexerHung(lex) {
			renders++
			if renders > 100 {
				t.Fatal("the stalled lexer is never declared hung when every tick is late")
			}
			render := testRender(hl, doc, 0)
			if renders == 1 {
				testWaitFor(t, lex.parked, "the worker to reach its first token")
			}
			for {
				armed, _ := testNextTick(t, clk, render)
				if !armed {
					break
				}
				clk.fire(t, time.Hour)
			}
		}
		credit := 2 * chromaPollInterval
		if least := int((chromaStallTimeout + credit - 1) / credit); renders < least {
			t.Errorf("declared hung after %d late ticks; each may count %v at most, so it takes %d", renders, credit, least)
		}
	})
}
