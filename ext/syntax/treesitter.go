package syntax

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/nickheyer/matrix/ui/editor"
)

// Point represents a zero-based (Row, Column) byte position in source text,
// matching Tree-sitter's TSPoint semantics.
type Point struct {
	// Row is the zero-based line index.
	Row uint32
	// Column is the zero-based byte offset within the line.
	Column uint32
}

// InputEdit describes an incremental byte and point edit to an existing [SyntaxTree],
// matching Tree-sitter's TSInputEdit semantics.
type InputEdit struct {
	// StartByte is the byte offset where the edit begins.
	StartByte uint32
	// OldEndByte is the byte offset where the replaced range ended before the edit.
	OldEndByte uint32
	// NewEndByte is the byte offset where the inserted range ends after the edit.
	NewEndByte uint32
	// StartPoint is the zero-based row/column position corresponding to StartByte.
	StartPoint Point
	// OldEndPoint is the zero-based row/column position corresponding to OldEndByte.
	OldEndPoint Point
	// NewEndPoint is the zero-based row/column position corresponding to NewEndByte.
	NewEndPoint Point
}

// SyntaxNode represents a node in a Tree-sitter-compatible concrete syntax tree (CST).
// External CGO or WASM Tree-sitter bindings can implement this interface with a small adapter.
type SyntaxNode interface {
	Type() string
	IsNamed() bool
	StartByte() uint32
	EndByte() uint32
	StartPoint() Point
	EndPoint() Point
	ChildCount() int
	Child(i int) SyntaxNode
	FieldNameForChild(i int) string
	ChildByFieldName(name string) SyntaxNode
	Parent() SyntaxNode
}

// SyntaxTree represents a parsed concrete syntax tree supporting incremental edits.
type SyntaxTree interface {
	RootNode() SyntaxNode
	Edit(edit InputEdit)
}

// Parser parses source bytes into a [SyntaxTree], optionally reusing an edited oldTree.
type Parser interface {
	Parse(src []byte, oldTree SyntaxTree) (SyntaxTree, error)
}

// Language bundles a Tree-sitter-compatible parser factory with a default S-expression highlight query.
type Language struct {
	// Name is the canonical human-readable language identifier (for example, "Go").
	Name string
	// NewParser constructs a [Parser] instance for this language.
	NewParser func() Parser
	// DefaultQuery is the Tree-sitter S-expression highlight query compiled by default.
	DefaultQuery string
}

// TreeSitterHighlighter executes an S-expression [Query] against a [SyntaxTree]
// produced by a [Language]'s [Parser], implementing both [editor.Highlighter]
// and [editor.DocumentHighlighter].
type TreeSitterHighlighter struct {
	lang    *Language
	query   *Query
	parser  Parser
	palette Palette

	parseMu       sync.Mutex
	mu            sync.Mutex
	cacheGen      uint64
	invalidateGen uint64
	cachedValid   bool
	cachedDoc     *editor.Document
	cachedVersion uint64
	cachedSrc     []byte
	cachedTree    SyntaxTree
	cachedLines   []cachedLine
	lineStarts    []int
	chunkDone     []bool
}

// NewTreeSitterHighlighter constructs a [TreeSitterHighlighter] for lang.
// If lang is nil, [WithLanguage] must be supplied in opts.
func NewTreeSitterHighlighter(lang *Language, opts ...Option) (*TreeSitterHighlighter, error) {
	cfg, err := resolveOptions(opts...)
	if err != nil {
		return nil, err
	}
	if lang == nil {
		lang = cfg.language
	}
	if lang == nil {
		return nil, errors.New("syntax: tree-sitter language is nil")
	}
	if lang.NewParser == nil {
		return nil, fmt.Errorf("syntax: language %q has nil NewParser", lang.Name)
	}

	scm := lang.DefaultQuery
	if cfg.hasQuery {
		scm = cfg.query
	}
	q, err := ParseQuery(scm)
	if err != nil {
		return nil, fmt.Errorf("syntax: compile query for %q: %w", lang.Name, err)
	}

	parser := lang.NewParser()
	if parser == nil {
		return nil, fmt.Errorf("syntax: language %q NewParser returned nil", lang.Name)
	}

	return &TreeSitterHighlighter{
		lang:    lang,
		query:   q,
		parser:  parser,
		palette: cfg.palette,
	}, nil
}

// Language returns the [Language] configured on this highlighter.
func (h *TreeSitterHighlighter) Language() *Language {
	if h == nil {
		return nil
	}
	return h.lang
}

// Query returns the compiled S-expression [Query] used by this highlighter.
func (h *TreeSitterHighlighter) Query() *Query {
	if h == nil {
		return nil
	}
	return h.query
}

// Tree returns the most recently parsed [SyntaxTree] cached by [TreeSitterHighlighter.PrepareDocument].
func (h *TreeSitterHighlighter) Tree() SyntaxTree {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cachedTree
}

// PrepareDocument parses doc once per document instance and [editor.Document.Version],
// applies incremental [InputEdit] updates when the same document is edited and the
// parser reuses old trees, and caches the tree. Highlight spans are computed
// lazily by [TreeSitterHighlighter.HighlightLine], one block of lines at a time,
// by running the query only over the nodes that intersect that block, so an
// edit followed by a render costs a parse plus the visible lines rather than a
// query and span pass over the whole document.
func (h *TreeSitterHighlighter) PrepareDocument(doc *editor.Document) {
	if h == nil {
		return
	}
	if doc == nil {
		h.mu.Lock()
		h.cacheGen++
		h.invalidateGen++
		h.cachedValid = false
		h.cachedDoc = nil
		h.cachedVersion = 0
		h.cachedSrc = nil
		h.cachedTree = nil
		h.cachedLines = nil
		h.lineStarts = nil
		h.chunkDone = nil
		h.mu.Unlock()
		return
	}

	h.parseMu.Lock()
	defer h.parseMu.Unlock()

	ver := doc.Version()

	h.mu.Lock()
	if h.cachedValid && h.cachedDoc == doc && h.cachedVersion == ver {
		h.mu.Unlock()
		return
	}
	gen := h.cacheGen
	invGen := h.invalidateGen
	var oldTree SyntaxTree
	var oldSrc []byte
	if _, scratch := h.parser.(scratchParser); !scratch && h.cachedValid && h.cachedDoc == doc && h.cachedTree != nil {
		oldTree = h.cachedTree
		oldSrc = h.cachedSrc
	}
	h.mu.Unlock()

	text := doc.Text()
	for {
		afterVer := doc.Version()
		if afterVer == ver {
			break
		}
		ver = afterVer
		text = doc.Text()
	}
	src := []byte(text)

	if oldTree != nil {
		if edit, changed := computeInputEdit(oldSrc, src); changed {
			oldTree.Edit(edit)
		}
	}

	tree, err := h.parser.Parse(src, oldTree)
	if err != nil {
		tree = nil
	}
	lines, starts := splitLines(text)
	chunks := make([]bool, (len(lines)+tsChunkLines-1)/tsChunkLines)
	if tree == nil {
		// Nothing to query: every line is final with no spans.
		for i := range chunks {
			chunks[i] = true
		}
	}

	h.mu.Lock()
	if h.invalidateGen == invGen && (h.cacheGen == gen || (h.cachedValid && h.cachedDoc == doc && ver > h.cachedVersion)) {
		h.cacheGen++
		h.cachedValid = true
		h.cachedDoc = doc
		h.cachedVersion = ver
		h.cachedSrc = src
		h.cachedTree = tree
		h.cachedLines = lines
		h.lineStarts = starts
		h.chunkDone = chunks
	}
	h.mu.Unlock()
}

// scratchParser is implemented by parsers (the built-in Go, JSON and TOML
// parsers) that always parse from scratch, so diffing the source and editing
// the previous tree before each parse would be wasted work.
type scratchParser interface{ ignoresOldTree() }

// tsChunkLines is the number of lines highlighted together on demand.
const tsChunkLines = 64

// splitLines splits text on '\n' into cachedLine entries (without spans) and
// the byte offset at which each line starts.
func splitLines(text string) ([]cachedLine, []int) {
	n := strings.Count(text, "\n") + 1
	lines := make([]cachedLine, 0, n)
	starts := make([]int, 0, n)
	off := 0
	for {
		starts = append(starts, off)
		i := strings.IndexByte(text[off:], '\n')
		if i < 0 {
			lines = append(lines, cachedLine{text: text[off:]})
			return lines, starts
		}
		lines = append(lines, cachedLine{text: text[off : off+i]})
		off += i + 1
	}
}

// HighlightLine returns sorted, non-overlapping [editor.TokenSpan] values for
// lineIdx. When [TreeSitterHighlighter.PrepareDocument] has cached a matching lineIdx
// and lineText, multi-line AST spans for the block containing the line are
// computed on first use and cached; otherwise it parses lineText standalone as
// a single-line fallback.
func (h *TreeSitterHighlighter) HighlightLine(lineIdx int, lineText string) []editor.TokenSpan {
	if h == nil || lineText == "" {
		return nil
	}

	h.mu.Lock()
	if h.cachedValid && lineIdx >= 0 && lineIdx < len(h.cachedLines) && h.cachedLines[lineIdx].text == lineText {
		if h.chunkDone[lineIdx/tsChunkLines] {
			spans := h.cachedLines[lineIdx].spans
			h.mu.Unlock()
			return spans
		}
		// Computing a block reads the cached tree, which PrepareDocument may
		// edit while holding parseMu; take parseMu first (same lock order as
		// PrepareDocument) and re-validate.
		h.mu.Unlock()
		h.parseMu.Lock()
		h.mu.Lock()
		if h.cachedValid && lineIdx < len(h.cachedLines) && h.cachedLines[lineIdx].text == lineText {
			if c := lineIdx / tsChunkLines; !h.chunkDone[c] {
				h.fillChunk(c)
			}
			spans := h.cachedLines[lineIdx].spans
			h.mu.Unlock()
			h.parseMu.Unlock()
			return spans
		}
		h.mu.Unlock()
		h.parseMu.Unlock()
	} else {
		h.mu.Unlock()
	}

	p := h.lang.NewParser()
	if p == nil {
		return nil
	}
	src := []byte(lineText)
	tree, err := p.Parse(src, nil)
	if err != nil || tree == nil {
		return nil
	}
	lines := h.highlightTree(tree, lineText, src)
	if len(lines) == 0 {
		return nil
	}
	return lines[0].spans
}

// fillChunk computes and caches the spans of every line in chunk c. Callers
// hold parseMu and mu.
func (h *TreeSitterHighlighter) fillChunk(c int) {
	first := c * tsChunkLines
	last := min(first+tsChunkLines, len(h.cachedLines)) - 1
	lo := h.lineStarts[first]
	hi := h.lineStarts[last] + len(h.cachedLines[last].text)
	perLine := h.lineSpans(h.cachedTree, h.cachedSrc, h.lineStarts, h.cachedLines, first, last, lo, hi, true)
	for i := first; i <= last; i++ {
		h.cachedLines[i].spans = perLine[i-first]
	}
	h.chunkDone[c] = true
}

type styledCapture struct {
	startByte   int
	endByte     int
	style       TokenStyle
	specificity int
	patternIdx  int
	nodeDepth   int
	captureOrd  int
}

// highlightTree computes the spans of every line of text in one pass.
func (h *TreeSitterHighlighter) highlightTree(tree SyntaxTree, text string, src []byte) []cachedLine {
	lines, starts := splitLines(text)
	perLine := h.lineSpans(tree, src, starts, lines, 0, len(lines)-1, 0, len(src), false)
	for i := range lines {
		lines[i].spans = perLine[i]
	}
	return lines
}

// lineSpans returns the normalized spans of lines first..last. With ranged set,
// only matches whose captures can touch the byte range [lo, hi) are computed.
func (h *TreeSitterHighlighter) lineSpans(tree SyntaxTree, src []byte, lineStarts []int, lines []cachedLine, first, last, lo, hi int, ranged bool) [][]editor.TokenSpan {
	perLine := make([][]editor.TokenSpan, last-first+1)
	var root SyntaxNode
	if tree != nil {
		root = tree.RootNode()
	}
	if root == nil || h.query == nil || h.query.PatternCount() == 0 || hi <= lo {
		return perLine
	}

	var styled []styledCapture
	ord := 0
	srcLen := len(src)
	h.query.walkMatches(root, src, uint32(lo), uint32(hi), ranged, func(m QueryMatch) {
		for _, cap := range m.Captures {
			if cap.Node == nil {
				continue
			}
			ts, ok := h.palette.StyleForCapture(cap.Name)
			if !ok || ts.IsZero() {
				continue
			}
			sb := max(0, min(srcLen, int(cap.Node.StartByte())))
			eb := max(sb, min(srcLen, int(cap.Node.EndByte())))
			if sb >= eb || sb >= hi || eb <= lo {
				continue
			}
			styled = append(styled, styledCapture{
				startByte:   sb,
				endByte:     eb,
				style:       ts,
				specificity: m.Specificity,
				patternIdx:  m.PatternIndex,
				nodeDepth:   cap.Depth,
				captureOrd:  ord,
			})
			ord++
		}
	})

	// Order captures from lowest priority to highest priority so equal-width
	// overlaps on a line resolve cleanly in favor of more specific / later / deeper captures.
	slices.SortStableFunc(styled, func(a, b styledCapture) int {
		if a.specificity != b.specificity {
			return a.specificity - b.specificity
		}
		if a.patternIdx != b.patternIdx {
			return a.patternIdx - b.patternIdx
		}
		if a.nodeDepth != b.nodeDepth {
			return a.nodeDepth - b.nodeDepth
		}
		return a.captureOrd - b.captureOrd
	})

	for _, sc := range styled {
		startLine := max(first, findLineForByte(lineStarts, sc.startByte))
		endLine := min(last, findLineForByte(lineStarts, max(sc.startByte, sc.endByte-1)))
		for li := startLine; li <= endLine; li++ {
			ls := lineStarts[li]
			le := ls + len(lines[li].text)
			s := max(sc.startByte, ls) - ls
			e := min(sc.endByte, le) - ls
			if s < e {
				perLine[li-first] = append(perLine[li-first], sc.style.Span(s, e))
			}
		}
	}
	for li := first; li <= last; li++ {
		perLine[li-first] = NormalizeSpans(len(lines[li].text), perLine[li-first])
	}
	return perLine
}

func findLineForByte(lineStarts []int, pos int) int {
	// Binary search for greatest lineStarts[i] <= pos.
	lo, hi := 0, len(lineStarts)-1
	res := 0
	for lo <= hi {
		mid := lo + (hi-lo)/2
		if lineStarts[mid] <= pos {
			res = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return res
}

func computeInputEdit(oldSrc, newSrc []byte) (InputEdit, bool) {
	if bytes.Equal(oldSrc, newSrc) {
		return InputEdit{}, false
	}

	minLen := min(len(oldSrc), len(newSrc))
	prefix := 0
	for prefix < minLen && oldSrc[prefix] == newSrc[prefix] {
		prefix++
	}

	remOld := len(oldSrc) - prefix
	remNew := len(newSrc) - prefix
	maxSuffix := min(remOld, remNew)
	suffix := 0
	for suffix < maxSuffix && oldSrc[len(oldSrc)-1-suffix] == newSrc[len(newSrc)-1-suffix] {
		suffix++
	}

	oldEnd := len(oldSrc) - suffix
	newEnd := len(newSrc) - suffix

	startPt := pointForOffset(oldSrc, prefix)
	oldEndPt := pointForOffset(oldSrc, oldEnd)
	newEndPt := pointForOffset(newSrc, newEnd)

	return InputEdit{
		StartByte:   uint32(prefix),
		OldEndByte:  uint32(oldEnd),
		NewEndByte:  uint32(newEnd),
		StartPoint:  startPt,
		OldEndPoint: oldEndPt,
		NewEndPoint: newEndPt,
	}, true
}

func pointForOffset(src []byte, offset int) Point {
	if offset < 0 {
		offset = 0
	}
	if offset > len(src) {
		offset = len(src)
	}
	var row, col uint32
	for _, b := range src[:offset] {
		if b == '\n' {
			row++
			col = 0
		} else {
			col++
		}
	}
	return Point{Row: row, Column: col}
}
