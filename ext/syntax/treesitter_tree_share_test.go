package syntax

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickheyer/matrix/ui/editor"
)

// incrementalGoParser parses with the built-in Go parser but, unlike it, does not carry the
// scratchParser marker, so TreeSitterHighlighter treats it like an incremental external
// parser: it edits the cached tree in place and passes it back as oldTree. wrap, when set,
// converts each fresh tree into the tree type under test.
type incrementalGoParser struct {
	mu   sync.Mutex
	olds []SyntaxTree
	wrap func(*cstTree) SyntaxTree
}

func (p *incrementalGoParser) Parse(src []byte, old SyntaxTree) (SyntaxTree, error) {
	p.mu.Lock()
	p.olds = append(p.olds, old)
	wrap := p.wrap
	p.mu.Unlock()
	t, err := goLanguage.NewParser().Parse(src, nil)
	if err != nil || wrap == nil {
		return t, err
	}
	return wrap(t.(*cstTree)), nil
}

func (p *incrementalGoParser) lastOld() SyntaxTree {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.olds[len(p.olds)-1]
}

func newIncrementalGoHighlighter(t *testing.T, p *incrementalGoParser) *TreeSitterHighlighter {
	t.Helper()
	hl, err := NewTreeSitterHighlighter(&Language{
		Name:         "IncrementalGo",
		NewParser:    func() Parser { return p },
		DefaultQuery: goDefaultQuery,
	})
	if err != nil {
		t.Fatal(err)
	}
	return hl
}

// treePositions renders every node's byte and point range, so two calls compare equal only if
// nothing in the tree moved in between.
func treePositions(n SyntaxNode) string {
	if n == nil {
		return ""
	}
	s := fmt.Sprintf("(%s %d-%d %v-%v", n.Type(), n.StartByte(), n.EndByte(), n.StartPoint(), n.EndPoint())
	for i := 0; i < n.ChildCount(); i++ {
		s += treePositions(n.Child(i))
	}
	return s + ")"
}

// TestTreeSitterTreeIsNotEditedAfterHandOut: PrepareDocument edited the cached tree in place
// before an incremental reparse even after Tree had handed it to a caller, so the caller's
// tree shifted under it (and, on another goroutine, raced with the edit).
func TestTreeSitterTreeIsNotEditedAfterHandOut(t *testing.T) {
	p := &incrementalGoParser{}
	hl := newIncrementalGoHighlighter(t, p)
	doc := editor.NewDocument("package main\n\nfunc main() {}\n")
	hl.PrepareDocument(doc)

	lent := hl.Tree()
	before := treePositions(lent.RootNode())

	doc.SetCursor(0)
	doc.Insert("// header\n")
	hl.PrepareDocument(doc)
	if after := treePositions(lent.RootNode()); after != before {
		t.Fatalf("the tree returned by Tree was edited by a later PrepareDocument:\nbefore %s\nafter  %s", before, after)
	}
	if p.lastOld() == lent {
		t.Fatal("the tree returned by Tree was passed to the parser as oldTree")
	}

	// A tree nobody else holds is still edited and reused incrementally.
	hl.mu.Lock()
	unshared := hl.cachedTree
	hl.mu.Unlock()
	if unshared == lent {
		t.Fatal("PrepareDocument did not replace the cached tree")
	}
	doc.SetCursor(doc.Len())
	doc.Insert("var x = 1\n")
	hl.PrepareDocument(doc)
	if p.lastOld() != unshared {
		t.Fatalf("an unshared cached tree must still be passed back as oldTree, got %v", p.lastOld())
	}
	if tr := hl.Tree(); tr == unshared || tr == lent || tr == nil {
		t.Fatalf("Tree returned %p, want the latest parse", tr)
	}
}

// copyableTree is a tree that can copy itself, as Tree-sitter trees can with ts_tree_copy.
type copyableTree struct {
	*cstTree
	copies *atomic.Int32
}

func (t copyableTree) Copy() SyntaxTree {
	t.copies.Add(1)
	return copyableTree{&cstTree{root: cloneCSTNode(t.root, nil)}, t.copies}
}

func cloneCSTNode(n, parent *cstNode) *cstNode {
	if n == nil {
		return nil
	}
	c := *n
	c.parent = parent
	c.children = make([]*cstNode, len(n.children))
	for i, ch := range n.children {
		c.children[i] = cloneCSTNode(ch, &c)
	}
	c.fields = append([]string(nil), n.fields...)
	return &c
}

// TestTreeSitterSharedTreeIsCopiedBeforeEdit: a tree that can copy itself keeps the
// incremental path after Tree has handed it out; the copy, not the caller's tree, is edited
// and passed to the parser.
func TestTreeSitterSharedTreeIsCopiedBeforeEdit(t *testing.T) {
	var copies atomic.Int32
	p := &incrementalGoParser{wrap: func(t *cstTree) SyntaxTree { return copyableTree{t, &copies} }}
	hl := newIncrementalGoHighlighter(t, p)
	doc := editor.NewDocument("package main\n\nfunc main() {}\n")
	hl.PrepareDocument(doc)

	lent := hl.Tree()
	before := treePositions(lent.RootNode())
	doc.SetCursor(0)
	doc.Insert("// header\n")
	hl.PrepareDocument(doc)

	if copies.Load() != 1 {
		t.Fatalf("Copy called %d times, want 1", copies.Load())
	}
	if after := treePositions(lent.RootNode()); after != before {
		t.Fatalf("the tree returned by Tree was edited:\nbefore %s\nafter  %s", before, after)
	}
	old := p.lastOld()
	if old == nil || old == lent {
		t.Fatalf("the parser must receive an edited copy of the shared tree, got %v", old)
	}
	if got, want := old.RootNode().EndByte(), lent.RootNode().EndByte()+uint32(len("// header\n")); got != want {
		t.Fatalf("the copy passed as oldTree was not edited: root ends at %d, want %d", got, want)
	}
}

// blockingEditTree blocks its first Edit until released.
type blockingEditTree struct {
	*cstTree
	entered chan struct{}
	release chan struct{}
}

func (t *blockingEditTree) Edit(e InputEdit) {
	if t.entered != nil {
		close(t.entered)
		<-t.release
	}
	t.cstTree.Edit(e)
}

// TestTreeSitterTreeWaitsForInFlightEdit: Tree read the cached tree under mu only, while
// PrepareDocument edits it under parseMu alone, so Tree could hand out a tree that was being
// edited at that moment.
func TestTreeSitterTreeWaitsForInFlightEdit(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	first.Store(true)
	p := &incrementalGoParser{wrap: func(t *cstTree) SyntaxTree {
		if first.CompareAndSwap(true, false) {
			return &blockingEditTree{cstTree: t, entered: entered, release: release}
		}
		return &blockingEditTree{cstTree: t}
	}}
	hl := newIncrementalGoHighlighter(t, p)
	doc := editor.NewDocument("package main\n\nfunc main() {}\n")
	hl.PrepareDocument(doc)
	editing := hl.cachedTree

	doc.SetCursor(0)
	doc.Insert("// header\n")
	prepared := make(chan struct{})
	go func() {
		defer close(prepared)
		hl.PrepareDocument(doc)
	}()
	<-entered

	got := make(chan SyntaxTree, 1)
	go func() { got <- hl.Tree() }()
	select {
	case tr := <-got:
		close(release)
		<-prepared
		t.Fatalf("Tree returned %p while PrepareDocument was editing %p", tr, editing)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	<-prepared
	if tr := <-got; tr == editing || tr == nil {
		t.Fatalf("Tree returned %p after the reparse, want the new tree (old %p)", tr, editing)
	}
}

// TestTreeSitterTreeReadersDoNotRaceWithReparse walks the tree returned by Tree on one
// goroutine while another edits the document and reparses it. Run with -race.
func TestTreeSitterTreeReadersDoNotRaceWithReparse(t *testing.T) {
	p := &incrementalGoParser{}
	hl := newIncrementalGoHighlighter(t, p)
	doc := editor.NewDocument("package main\n\nfunc main() {\n\tprintln(1)\n}\n")
	hl.PrepareDocument(doc)

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if tr := hl.Tree(); tr != nil {
				_ = treePositions(tr.RootNode())
			}
		}
	}()
	for i := 0; i < 200; i++ {
		doc.SetCursor(0)
		doc.Insert("// c\n")
		hl.PrepareDocument(doc)
	}
	close(stop)
	wg.Wait()
}

// exclusiveParser counts the parsers a Language hands out and records whether any Parse call
// overlapped another on the same instance, which a real Tree-sitter parser does not allow.
type exclusiveParser struct {
	active  atomic.Int32
	overlap atomic.Bool
	parses  atomic.Int32
}

func (p *exclusiveParser) Parse(src []byte, _ SyntaxTree) (SyntaxTree, error) {
	if p.active.Add(1) > 1 {
		p.overlap.Store(true)
	}
	defer p.active.Add(-1)
	p.parses.Add(1)
	runtime.Gosched()
	return goLanguage.NewParser().Parse(src, nil)
}

func (p *exclusiveParser) ignoresOldTree() {}

// TestTreeSitterUncachedHighlightLineReusesParser: HighlightLine on a line PrepareDocument has
// not cached built a new Parser per call (for a Tree-sitter binding, a parser allocation per
// rendered line). It must reuse the highlighter's parser, serialized with every other use.
func TestTreeSitterUncachedHighlightLineReusesParser(t *testing.T) {
	p := &exclusiveParser{}
	var made atomic.Int32
	hl, err := NewTreeSitterHighlighter(&Language{
		Name:         "ExclusiveGo",
		NewParser:    func() Parser { made.Add(1); return p },
		DefaultQuery: goDefaultQuery,
	})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := NewTreeSitterHighlighter(goLanguage)
	if err != nil {
		t.Fatal(err)
	}
	made.Store(0)

	const line = `func main() { println("hi", 42) }`
	want := ref.HighlightLine(0, line)
	if len(want) == 0 {
		t.Fatal("reference highlighter produced no spans")
	}
	for i := 0; i < 20; i++ {
		if got := hl.HighlightLine(i, line); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("uncached spans %v, want %v", got, want)
		}
	}
	if n := made.Load(); n != 0 {
		t.Fatalf("uncached HighlightLine called NewParser %d times, want 0", n)
	}

	// Uncached lines on several goroutines, racing with PrepareDocument on the same
	// highlighter, must never use the shared parser concurrently.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			doc := editor.NewDocument(fmt.Sprintf("package p\n\nvar v%d = %d\n", g, g))
			for i := 0; i < 50; i++ {
				if g%2 == 0 {
					doc.SetCursor(doc.Len())
					doc.Insert("// c\n")
					hl.PrepareDocument(doc)
				}
				_ = hl.HighlightLine(1000+i, fmt.Sprintf("x := %d", i))
			}
		}(g)
	}
	wg.Wait()
	if p.overlap.Load() {
		t.Fatal("the shared parser was used by two goroutines at once")
	}
	if n := made.Load(); n != 0 {
		t.Fatalf("NewParser called %d times after construction, want 0", n)
	}

	// A highlighter built without a parser must not panic on an uncached line.
	if sp := (&TreeSitterHighlighter{}).HighlightLine(0, "x"); sp != nil {
		t.Fatalf("zero TreeSitterHighlighter returned %v, want nil", sp)
	}
}
