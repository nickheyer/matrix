package syntax

import (
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	chroma "github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/ui/editor"
)

type blockingLexer struct {
	chroma.Lexer
	blockOnce atomic.Bool
	entered   chan struct{}
	release   chan struct{}
}

func (l *blockingLexer) Tokenise(options *chroma.TokeniseOptions, text string) (chroma.Iterator, error) {
	if l.blockOnce.CompareAndSwap(true, false) {
		close(l.entered)
		<-l.release
	}
	return l.Lexer.Tokenise(options, text)
}

func TestChromaPrepareDocumentStaleWriteDoesNotOverwriteNilOrNewerVersion(t *testing.T) {
	baseLex := chroma.Coalesce(lexers.Get("go"))
	pal := PaletteFromTheme(&style.TokyoNight)

	// 1. Stale PrepareDocument(doc) finishing after PrepareDocument(nil) must not restore stale cache.
	bLex := &blockingLexer{
		Lexer:   baseLex,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	bLex.blockOnce.Store(true)
	chl := &ChromaHighlighter{lexer: bLex, palette: pal}
	doc := editor.NewDocument("package main\nvar x = 1\n")

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		chl.PrepareDocument(doc)
	}()

	<-bLex.entered
	chl.PrepareDocument(nil)
	close(bLex.release)
	wg.Wait()

	chl.mu.RLock()
	validAfterNil := chl.cachedValid
	linesAfterNil := chl.cachedLines
	chl.mu.RUnlock()
	if validAfterNil || linesAfterNil != nil {
		t.Fatalf("stale PrepareDocument overwrote nil invalidation: valid=%v lines=%d", validAfterNil, len(linesAfterNil))
	}

	// 2. Stale PrepareDocument(v1) finishing after PrepareDocument(v2) must not overwrite v2.
	bLex2 := &blockingLexer{
		Lexer:   baseLex,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	bLex2.blockOnce.Store(true)
	chl2 := &ChromaHighlighter{lexer: bLex2, palette: pal}
	doc2 := editor.NewDocument("package main\nvar stale = 1\n")

	wg.Add(1)
	go func() {
		defer wg.Done()
		chl2.PrepareDocument(doc2)
	}()

	<-bLex2.entered
	doc2.SetText("package main\nvar fresh = 2\n")
	wantVer := doc2.Version()
	chl2.PrepareDocument(doc2) // completes v2 immediately while v1 is still paused
	close(bLex2.release)
	wg.Wait()

	chl2.mu.RLock()
	gotVer := chl2.cachedVersion
	gotLine1 := ""
	if len(chl2.cachedLines) > 1 {
		gotLine1 = chl2.cachedLines[1].text
	}
	chl2.mu.RUnlock()
	if gotVer != wantVer || gotLine1 != "var fresh = 2" {
		t.Fatalf("stale v1 overwrote v2 cache: version=%d (want %d), line1=%q", gotVer, wantVer, gotLine1)
	}
}

// withoutChromaDeadlines lifts the wall-clock bounds of Chroma tokenization for
// the rest of the test, so that comparisons of highlighted output do not
// depend on how loaded the machine is. Callers must not run in parallel.
func withoutChromaDeadlines(t *testing.T) {
	t.Helper()
	stall, budget := chromaStallTimeout, chromaFrameBudget
	chromaStallTimeout, chromaFrameBudget = time.Hour, time.Hour
	t.Cleanup(func() { chromaStallTimeout, chromaFrameBudget = stall, budget })
}

// testHangCorpus is ordinary text of the kind a Markdown fence or a file can
// contain: prose, code-like lines with quotes and tabs, comment markers,
// brackets, markup and unicode.
var testHangCorpus = []string{
	"The quick brown fox jumps over the lazy dog. It's 5 o'clock — naïve café, 漢字, emoji 🙂.\n",
	"a\tb = \"x\\ty\" // é ü 漢字\n\tif (x) { return 1; }\n/* c\n d */ s = 'q'\n\n\t\tend\n",
	"# heading\n- item one\n- item two\n> quote\n\n`code` and **bold**\n",
	"foo(bar, [1, 2, 3], {\"k\": v}); // trailing\n",
	"<div class=\"x\">text &amp; more</div>\n<?php echo $x; ?>\n",
	"SELECT * FROM t WHERE a = 'b' -- comment\n;\n",
	"key = value ; comment\n[section]\nname: \"quoted\"\n",
	"(defun f (x) (* x 2)) ; lisp\n#t #f\n",
	"x := 1 + 2*3 - 4/5 % 6\ny = x ** 2 >> 1 << 3 & 7 | 8 ^ 9\n",
	"   \n\t\n\n",
	"\"unterminated string\n'another\n/* unterminated comment\n",
	"@decorator\nclass A:\n    def f(self): pass  # c\n",
	"0x1F 1e10 3.14 -7 1_000 0b101 0o17 'c' \"s\"\n",
	"\\begin{document} $x^2$ \\end{document} % tex\n",
	"$var = @{ key = 'v' }; echo \"${var}\" | grep -v x > out.txt 2>&1\n",
}

// testRunChild re-runs test name in a child process with env=1 and returns
// its combined output; the child is killed after limit.
func testRunChild(t *testing.T, name, env string, limit time.Duration) (string, error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+name+"$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), env+"=1")
	var out strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return out.String(), err
	case <-time.After(limit):
		_ = cmd.Process.Kill()
		<-done
		return out.String(), fmt.Errorf("killed after %v", limit)
	}
}

// nonYieldingLexer never returns from its iterator: the shape of a lexer that
// loops inside Chroma without producing tokens.
type nonYieldingLexer struct {
	chroma.Lexer
	block chan struct{}
}

func (l nonYieldingLexer) Tokenise(*chroma.TokeniseOptions, string) (chroma.Iterator, error) {
	return func() chroma.Token {
		<-l.block
		return chroma.EOF
	}, nil
}

// divergingLexer emits tokens whose text is not the input text.
type divergingLexer struct{ chroma.Lexer }

func (l divergingLexer) Tokenise(_ *chroma.TokeniseOptions, text string) (chroma.Iterator, error) {
	i := 0
	return func() chroma.Token {
		if i >= len(text) {
			return chroma.EOF
		}
		i += 2
		return chroma.Token{Type: chroma.Keyword, Value: "xx"}
	}, nil
}

const testHangEnv = "SYNTAX_AUDIT_CHROMA_HANG_CHILD"

// testCheckPlain highlights every line of doc via hl and reports whether any
// call took longer than limit, and whether any line got spans.
func testCheckPlain(hl editor.DocumentHighlighter, doc *editor.Document, prepare bool, limit time.Duration) error {
	return testCheckBounded(hl, doc, prepare, limit, func(int) bool { return true })
}

// testCheckBounded is testCheckPlain where only the lines for which
// mustBePlain reports true must have no spans.
func testCheckBounded(hl editor.DocumentHighlighter, doc *editor.Document, prepare bool, limit time.Duration, mustBePlain func(int) bool) error {
	if prepare {
		start := time.Now()
		hl.PrepareDocument(doc)
		if el := time.Since(start); el > limit {
			return fmt.Errorf("PrepareDocument took %v", el)
		}
	}
	for pass := 0; pass < 2; pass++ {
		for i := 0; i < doc.LineCount(); i++ {
			start := time.Now()
			spans := hl.HighlightLine(i, doc.Line(i))
			if el := time.Since(start); el > limit {
				return fmt.Errorf("HighlightLine(%d) took %v", i, el)
			}
			if len(spans) > 0 && mustBePlain(i) {
				return fmt.Errorf("line %d %q highlighted with %v, want plain text", i, doc.Line(i), spans)
			}
		}
		if prepare {
			hl.PrepareDocument(doc)
		}
	}
	return nil
}

// TestChromaRunawayLexersDoNotFreeze: Chroma v2.27.0's JSONata and Jungle
// lexers never finish on ordinary text (a rule matching the empty string emits
// empty tokens forever, which chroma.Coalesce swallows in an endless loop).
// The lexer is chosen from untrusted names (a Markdown fence info string such
// as ```jsonata, a file extension) and run on the UI goroutine, so a README or
// chat reply froze the whole application. Every entry point must return
// promptly, and those documents must render as plain text. The scenarios run
// in a child process so a freeze cannot hang this test binary.
func TestChromaRunawayLexersDoNotFreeze(t *testing.T) {
	text := strings.Join(testHangCorpus[:4], "")
	pal := PaletteFromTheme(nil)
	scenarios := map[string]func() error{}
	for _, name := range []string{"jsonata", "jungle", "JSONata", "Jungle"} {
		name := name
		scenarios["ForLanguage("+name+")"] = func() error {
			return testCheckPlain(ForLanguage(name), editor.NewDocument(text), true, 5*time.Second)
		}
		scenarios["MarkdownHighlighter()("+name+")"] = func() error {
			hl := MarkdownHighlighter()(name)
			dh, _ := hl.(editor.DocumentHighlighter)
			if dh == nil {
				return fmt.Errorf("%T is not a DocumentHighlighter", hl)
			}
			return testCheckPlain(dh, editor.NewDocument(text), true, 5*time.Second)
		}
		scenarios["HighlightLine without PrepareDocument ("+name+")"] = func() error {
			return testCheckPlain(ForLanguage(name), editor.NewDocument(text), false, 5*time.Second)
		}
		scenarios["NewChromaHighlighter("+name+")"] = func() error {
			hl, err := NewChromaHighlighter(name)
			if err != nil {
				return err
			}
			return testCheckPlain(hl, editor.NewDocument(text), true, 5*time.Second)
		}
		scenarios["NewHighlighter("+name+", WithEngine(EngineChroma))"] = func() error {
			hl, err := NewHighlighter(name, WithEngine(EngineChroma))
			if err != nil {
				return err
			}
			return testCheckPlain(hl, editor.NewDocument(text), true, 5*time.Second)
		}
	}
	for _, file := range []string{"query.jsonata", "monkey.jungle", "/abs/dir/Build.JUNGLE"} {
		file := file
		scenarios["ForFile("+file+")"] = func() error {
			if lang := DetectLanguage(file, ""); lang != "" {
				return fmt.Errorf("DetectLanguage(%q) = %q, want no language", file, lang)
			}
			return testCheckPlain(ForFile(file), editor.NewDocument(text), true, 5*time.Second)
		}
	}
	// The bound must hold for any lexer, known or not: inject the raw broken
	// lexers (bypassing the exclusion list) and synthetic misbehaving ones.
	budget := chromaFrameBudget + time.Second
	for _, name := range []string{"JSONata", "Jungle"} {
		raw := lexers.Get(name)
		scenarios["raw "+name+" lexer, viewport path"] = func() error {
			return testCheckPlain(&ChromaHighlighter{lexer: raw, palette: pal}, editor.NewDocument(text), true, budget)
		}
		scenarios["raw "+name+" lexer, single-line path"] = func() error {
			// Lines are tokenised independently here: the prose line (which
			// makes the lexer run away) must be plain, the others may be
			// highlighted.
			return testCheckBounded(&ChromaHighlighter{lexer: raw, palette: pal}, editor.NewDocument(text), false, budget, func(i int) bool { return i == 0 })
		}
	}
	block := make(chan struct{})
	defer close(block)
	scenarios["non-yielding lexer, viewport path"] = func() error {
		lex := nonYieldingLexer{Lexer: lexers.Get("go"), block: block}
		return testCheckPlain(&ChromaHighlighter{lexer: lex, palette: pal}, editor.NewDocument(text), true, budget)
	}
	scenarios["non-yielding lexer, single-line path"] = func() error {
		lex := nonYieldingLexer{Lexer: lexers.Get("python"), block: block}
		return testCheckPlain(&ChromaHighlighter{lexer: lex, palette: pal}, editor.NewDocument(text), false, budget)
	}
	scenarios["lexer emitting text that is not the input"] = func() error {
		return testCheckPlain(&ChromaHighlighter{lexer: divergingLexer{lexers.Get("go")}, palette: pal}, editor.NewDocument(text), true, budget)
	}

	if os.Getenv(testHangEnv) != "1" {
		out, err := testRunChild(t, "TestChromaRunawayLexersDoNotFreeze", testHangEnv, 60*time.Second)
		if err != nil {
			var lines []string
			for _, l := range strings.Split(out, "\n") {
				if strings.Contains(l, "SCENARIO") {
					lines = append(lines, strings.TrimSpace(l))
				}
			}
			t.Fatalf("highlighting froze or did not fall back to plain text (%v):\n%s", err, strings.Join(lines, "\n"))
		}
		return
	}

	type result struct {
		err error
		dur time.Duration
	}
	var mu sync.Mutex
	results := map[string]*result{}
	var wg sync.WaitGroup
	for name, run := range scenarios {
		wg.Add(1)
		go func(name string, run func() error) {
			defer wg.Done()
			start := time.Now()
			err := run()
			mu.Lock()
			results[name] = &result{err: err, dur: time.Since(start)}
			mu.Unlock()
		}(name, run)
	}
	finished := make(chan struct{})
	go func() { wg.Wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(20 * time.Second):
	}
	mu.Lock()
	defer mu.Unlock()
	names := make([]string, 0, len(scenarios))
	for name := range scenarios {
		names = append(names, name)
	}
	sort.Strings(names)
	failed := false
	for _, name := range names {
		r := results[name]
		switch {
		case r == nil:
			failed = true
			fmt.Printf("SCENARIO FROZE   %s (no return after 20s)\n", name)
		case r.err != nil:
			failed = true
			fmt.Printf("SCENARIO FAILED  %s: %v\n", name, r.err)
		default:
			fmt.Printf("SCENARIO ok      %s (%v)\n", name, r.dur.Round(time.Millisecond))
		}
	}
	if failed {
		os.Exit(3)
	}
}

const testSweepEnv = "SYNTAX_AUDIT_CHROMA_SWEEP_CHILD"

// TestChromaLexerSweep runs every registered Chroma lexer over
// testHangCorpus (in a child process, since a runaway lexer cannot be stopped)
// and lists the ones that never finish: those emitting an endless run of empty
// tokens, and those not done within the deadline. It fails when a lexer that
// hangs is missing from brokenChromaLexers, or a listed one no longer hangs,
// so the list is re-verified on every Chroma upgrade. Lexers in the list must
// also be unreachable by name, alias and filename.
func TestChromaLexerSweep(t *testing.T) {
	const deadline = 10 * time.Second
	if os.Getenv(testSweepEnv) == "1" {
		// lex reports whether lex runs away on text (an endless run of
		// empty tokens) or does not finish within deadline.
		lex := func(lex chroma.Lexer, text string) (runaway, timedOut bool) {
			result := make(chan bool, 1)
			go func() {
				it, err := lex.Tokenise(&chroma.TokeniseOptions{State: "root"}, text)
				if err != nil {
					result <- false
					return
				}
				run := 0
				for tok := it(); tok != chroma.EOF; tok = it() {
					if tok.Value != "" {
						run = 0
					} else if run++; run > maxEmptyTokenRun {
						result <- true
						return
					}
				}
				result <- false
			}()
			select {
			case r := <-result:
				return r, false
			case <-time.After(deadline):
				return false, true
			}
		}
		type slow struct {
			name    string
			lex     chroma.Lexer
			snippet int
		}
		names := lexers.Names(false)
		var mu sync.Mutex
		var slowLexers []slow
		sem := make(chan struct{}, 16)
		var wg sync.WaitGroup
		for _, name := range names {
			l := lexers.Get(name)
			if l == nil {
				continue
			}
			wg.Add(1)
			go func(name string, l chroma.Lexer) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				for si, text := range testHangCorpus {
					runaway, timedOut := lex(l, text)
					mu.Lock()
					switch {
					case runaway:
						fmt.Printf("HANG %s\temits empty tokens forever (corpus snippet %d)\n", name, si)
					case timedOut:
						slowLexers = append(slowLexers, slow{name, l, si})
					}
					mu.Unlock()
					if runaway || timedOut {
						return
					}
				}
			}(name, l)
		}
		wg.Wait()
		// A lexer can miss the deadline because sixteen of them compile their
		// regular expressions at once on a loaded machine: only one that
		// still does not finish when run on its own hangs.
		for _, s := range slowLexers {
			if runaway, timedOut := lex(s.lex, testHangCorpus[s.snippet]); runaway || timedOut {
				fmt.Printf("HANG %s\tnot finished after %v (corpus snippet %d)\n", s.name, deadline, s.snippet)
			}
		}
		fmt.Printf("SWEPT %d lexers\n", len(names))
		os.Exit(0) // leave any runaway goroutines behind
	}

	out, err := testRunChild(t, "TestChromaLexerSweep", testSweepEnv, 6*deadline+60*time.Second)
	if err != nil {
		t.Fatalf("sweep child failed: %v\n%s", err, out)
	}
	hung := map[string]string{}
	swept := false
	for _, line := range strings.Split(out, "\n") {
		if rest, ok := strings.CutPrefix(line, "HANG "); ok {
			name, why, _ := strings.Cut(rest, "\t")
			hung[name] = why
		}
		swept = swept || strings.HasPrefix(line, "SWEPT ")
	}
	if !swept {
		t.Fatalf("sweep did not complete:\n%s", out)
	}
	var names []string
	for name := range hung {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		t.Logf("hangs: %s (%s)", name, hung[name])
		if _, listed := brokenChromaLexers[name]; !listed {
			t.Errorf("Chroma lexer %q hangs on ordinary text (%s) but is not in brokenChromaLexers", name, hung[name])
		}
	}
	for _, lang := range Languages() {
		if _, broken := brokenChromaLexers[lang]; broken {
			t.Errorf("Languages() lists the broken lexer %q", lang)
		}
	}
	for name := range brokenChromaLexers {
		if _, still := hung[name]; !still {
			t.Errorf("brokenChromaLexers lists %q but it no longer hangs: remove it", name)
		}
		lex := lexers.Get(name)
		if lex == nil {
			continue
		}
		probes := []string{name, strings.ToLower(name)}
		probes = append(probes, lex.Config().Aliases...)
		for _, glob := range lex.Config().Filenames {
			probes = append(probes, strings.ReplaceAll(glob, "*", "file"))
		}
		for _, probe := range probes {
			if got := resolveChromaLexer(probe); isBrokenChromaLexer(got) {
				t.Errorf("resolveChromaLexer(%q) selected the broken lexer %q", probe, name)
			}
		}
	}
}

// TestChromaMisalignedTokensFallBackToPlain: spans are byte offsets
// computed by adding up token lengths, so they are only right while the tokens
// spell out the document. Chroma v2.27.0's Sed lexer emits text that is not in
// the input on some documents (19 extra bytes on this one), which shifted
// every later span onto the wrong characters. Such a document now falls back
// to plain text.
func TestChromaMisalignedTokensFallBackToPlain(t *testing.T) {
	src := testLargeGoSource(30) + strings.Repeat(testHangCorpus[1], 20)
	hl, err := NewChromaHighlighter("sed")
	if err != nil {
		t.Fatal(err)
	}
	// Find where Sed's raw token stream stops spelling out the document.
	it, err := lexers.Get("sed").Tokenise(&chroma.TokeniseOptions{State: "root"}, src)
	if err != nil {
		t.Fatal(err)
	}
	diverge := -1
	for pos, tok := 0, it(); tok != chroma.EOF; tok = it() {
		if !strings.HasPrefix(src[pos:], tok.Value) {
			diverge = pos
			break
		}
		pos += len(tok.Value)
	}
	if diverge < 0 {
		t.Skip("this Chroma version's Sed lexer no longer diverges on this input")
	}
	divergeLine := strings.Count(src[:diverge], "\n")

	doc := editor.NewDocument(src)
	for i, spans := range testHighlightAll(hl, doc) {
		if i >= divergeLine && len(spans) > 0 {
			t.Fatalf("line %d %q (the token stream diverges at line %d) has spans %v", i, doc.Line(i), divergeLine, spans)
		}
	}
	// Once the mismatch is found the whole document is plain text.
	for i, spans := range testHighlightAll(hl, doc) {
		if len(spans) > 0 {
			t.Fatalf("line %d %q still has spans %v after the token stream diverged", i, doc.Line(i), spans)
		}
	}
	// A healthy lexer on the same document is unaffected.
	withoutChromaDeadlines(t)
	goHL, _ := NewChromaHighlighter("go")
	last := doc.LineCount() - 2
	if spans := testHighlightAll(goHL, doc)[last]; len(spans) == 0 {
		t.Fatalf("go lexer produced no spans for %q", doc.Line(last))
	}
}

// testHighlightAll highlights every line of doc top to bottom the way an
// editor scrolling through it would: one render (PrepareDocument, which renews
// the lexer wait budget) per line.
func testHighlightAll(hl editor.DocumentHighlighter, doc *editor.Document) [][]editor.TokenSpan {
	out := make([][]editor.TokenSpan, doc.LineCount())
	for i := range out {
		hl.PrepareDocument(doc)
		out[i] = hl.HighlightLine(i, doc.Line(i))
	}
	return out
}
