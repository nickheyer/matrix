package syntax

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/alecthomas/chroma/v2"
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

type blockingTSParser struct {
	inner     Parser
	blockOnce atomic.Bool
	entered   chan struct{}
	release   chan struct{}
}

func (p *blockingTSParser) Parse(src []byte, oldTree SyntaxTree) (SyntaxTree, error) {
	if p.blockOnce.CompareAndSwap(true, false) {
		close(p.entered)
		<-p.release
	}
	return p.inner.Parse(src, oldTree)
}

func TestTreeSitterPrepareDocumentStaleWriteDoesNotOverwriteNil(t *testing.T) {
	bp := &blockingTSParser{
		inner:   goLanguage.NewParser(),
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	bp.blockOnce.Store(true)

	lang := &Language{
		Name:         "GoBlocking",
		NewParser:    func() Parser { return bp },
		DefaultQuery: goDefaultQuery,
	}
	hl, err := NewTreeSitterHighlighter(lang)
	if err != nil {
		t.Fatal(err)
	}

	doc := editor.NewDocument("package main\nfunc main() {}\n")
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		hl.PrepareDocument(doc)
	}()

	<-bp.entered
	hl.PrepareDocument(nil)
	close(bp.release)
	wg.Wait()

	if hl.Tree() != nil {
		t.Fatalf("stale PrepareDocument overwrote PrepareDocument(nil): Tree()=%v, want nil", hl.Tree())
	}
	hl.mu.Lock()
	stillValid := hl.cachedValid
	hl.mu.Unlock()
	if stillValid {
		t.Fatal("expected cachedValid=false after PrepareDocument(nil)")
	}
}

func TestConcurrentPrepareDocumentAndNilInvalidationRace(t *testing.T) {
	goHL, err := NewTreeSitterHighlighter(goLanguage)
	if err != nil {
		t.Fatal(err)
	}
	chromaHL, err := NewChromaHighlighter("go")
	if err != nil {
		t.Fatal(err)
	}

	doc := editor.NewDocument("package main\nfunc main() { println(\"ok\") }\n")
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				if (id+i)%5 == 0 {
					goHL.PrepareDocument(nil)
					chromaHL.PrepareDocument(nil)
				} else {
					goHL.PrepareDocument(doc)
					chromaHL.PrepareDocument(doc)
				}
				_ = goHL.HighlightLine(1, doc.Line(1))
				_ = chromaHL.HighlightLine(1, doc.Line(1))
				_ = goHL.Tree()
			}
		}(g)
	}
	wg.Wait()
}
