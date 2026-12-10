package syntax

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// QueryCapture represents a single captured [SyntaxNode] from a [Query] match.
type QueryCapture struct {
	// Name is the capture identifier without the leading '@'.
	Name string
	// Node is the matched concrete syntax tree node.
	Node SyntaxNode
	// Depth is the zero-based CST depth of Node from the query root.
	Depth int
}

// QueryMatch represents one successful pattern match from [Query.Matches].
type QueryMatch struct {
	// PatternIndex is the zero-based index of the matching top-level pattern.
	PatternIndex int
	// Specificity is the pattern's heuristic priority score used for overlap resolution.
	Specificity int
	// Captures holds all nodes captured during the pattern match.
	Captures []QueryCapture
}

// Query is a compiled Tree-sitter S-expression highlight query supporting named
// and anonymous patterns, nested child patterns, field filters, alternations,
// groupings, wildcards, quantifiers, and predicates (#eq?, #not-eq?, #match?,
// #not-match?, #any-of?).
type Query struct {
	patterns     []*compiledPattern
	byType       map[string][]*compiledPattern
	wildcards    []*compiledPattern
	captureNames []string
	// siblingSpans reports whether any pattern matches a sequence of siblings.
	siblingSpans bool
}

type compiledPattern struct {
	index       int
	specificity int
	root        *patternElem
	// spansSiblings marks top-level patterns that match a sequence of siblings
	// starting at the dispatched node rather than the node alone.
	spansSiblings bool
	// quantFirst marks sibling sequences whose first element repeats (`+`/`*`).
	quantFirst bool
}

type elemKind uint8

const (
	elemNode elemKind = iota
	elemWildNamed
	elemWildAny
	elemAnon
	elemAlt
	elemGroup
)

type quantifier uint8

const (
	quantOne quantifier = iota
	quantOpt
	quantStar
	quantPlus
)

type patternElem struct {
	kind         elemKind
	nodeType     string
	field        string
	negFields    []string
	anchorBefore bool
	anchorEnd    bool
	quant        quantifier
	children     []*patternElem
	captures     []string
	preds        []*predicate
}

type predKind uint8

const (
	predEq predKind = iota
	predNotEq
	predMatch
	predNotMatch
	predAnyOf
)

type predicate struct {
	kind   predKind
	name   string
	pos    int
	capA   string
	capB   string
	litVal string
	re     *regexp.Regexp
	anySet map[string]struct{}
}

// ParseQuery compiles a Tree-sitter S-expression query string into a [*Query].
func ParseQuery(scm string) (*Query, error) {
	toks, err := lexQuery(scm)
	if err != nil {
		return nil, err
	}
	p := &queryParser{toks: toks}
	elems, err := p.parseAll()
	if err != nil {
		return nil, err
	}

	q := &Query{
		patterns: make([]*compiledPattern, 0, len(elems)),
		byType:   make(map[string][]*compiledPattern),
	}
	capSeen := make(map[string]struct{})

	for idx, el := range elems {
		predCount := collectElemMeta(el, capSeen)
		pat := &compiledPattern{
			index:         idx,
			specificity:   calcSpecificity(el) + predCount,
			root:          el,
			spansSiblings: spansSiblings(el),
		}
		pat.quantFirst = el.kind == elemGroup && pat.spansSiblings && len(el.children) > 0 &&
			(el.children[0].quant == quantPlus || el.children[0].quant == quantStar)
		q.siblingSpans = q.siblingSpans || pat.spansSiblings
		q.patterns = append(q.patterns, pat)

		keys, isWild := rootDispatchKeys(el)
		if isWild || len(keys) == 0 {
			q.wildcards = append(q.wildcards, pat)
		} else {
			for _, k := range keys {
				q.byType[k] = append(q.byType[k], pat)
			}
		}
	}

	if len(q.wildcards) > 0 {
		for k, pats := range q.byType {
			merged := make([]*compiledPattern, 0, len(pats)+len(q.wildcards))
			merged = append(merged, pats...)
			merged = append(merged, q.wildcards...)
			slices.SortFunc(merged, func(a, b *compiledPattern) int {
				return a.index - b.index
			})
			q.byType[k] = merged
		}
	}

	// Like Tree-sitter, reject predicates naming a capture the query never
	// defines: such a predicate can never hold and would silently disable its
	// pattern (typically a typo in the capture name).
	for _, el := range elems {
		if err := checkPredicateCaptures(el, capSeen); err != nil {
			return nil, err
		}
	}

	for name := range capSeen {
		q.captureNames = append(q.captureNames, name)
	}
	slices.Sort(q.captureNames)

	return q, nil
}

// PatternCount returns the number of top-level patterns compiled into the [Query].
func (q *Query) PatternCount() int {
	if q == nil {
		return 0
	}
	return len(q.patterns)
}

// CaptureNames returns the sorted list of unique capture names declared in the [Query].
func (q *Query) CaptureNames() []string {
	if q == nil || len(q.captureNames) == 0 {
		return nil
	}
	out := make([]string, len(q.captureNames))
	copy(out, q.captureNames)
	return out
}

// Matches executes the [Query] over the CST rooted at root using src for predicate text checks.
//
// As in Tree-sitter, every way a pattern matches at a node is reported as its
// own [QueryMatch] (a repetition reports only its longest run and an
// alternation its first matching branch), with at most 65536 matches per
// pattern and node. The matching work of each pattern is bounded by a constant
// per node of the tree; a pattern whose backtracking exceeds it (nested
// repetitions of sibling groups) stops matching where it ran out.
func (q *Query) Matches(root SyntaxNode, src []byte) []QueryMatch {
	var matches []QueryMatch
	q.walkMatches(root, src, 0, 0, false, func(m QueryMatch) {
		matches = append(matches, m)
	})
	return matches
}

// walkMatches runs every pattern over the tree in pre-order (parents before
// children, children left to right) using an explicit stack, so arbitrarily
// deep trees cannot exhaust the goroutine stack. When ranged is set, only the
// nodes intersecting [lo, hi) are examined, plus the earlier siblings inside
// an intersecting parent for patterns that span sibling sequences; this yields
// exactly the matches of a full walk whose captures can touch [lo, hi), in the
// same relative order, unless a pattern runs out of matching steps (see
// matchStepAllowance) in one walk and not in the other.
func (q *Query) walkMatches(root SyntaxNode, src []byte, lo, hi uint32, ranged bool, emit func(QueryMatch)) {
	if q == nil || root == nil || len(q.patterns) == 0 {
		return
	}
	type walkFrame struct {
		node, parent SyntaxNode
		siblingIdx   int
		depth        int
		parentID     int
		inRange      bool
	}
	intersects := func(n SyntaxNode) bool {
		return !ranged || (n.StartByte() < hi && n.EndByte() > lo)
	}

	mc := &matchCtx{src: src}
	var repTrack []int
	// Per (pattern, parent), for patterns starting with a repeated element:
	// covered holds the children at which the pattern must not start again,
	// repeatsFailed those at which its repetitions are known to fail, so that
	// only the zero-repetition alternative of a `*` element remains.
	var covered, repeatsFailed map[[2]int]map[int]struct{}
	addRun := func(m *map[[2]int]map[int]struct{}, key [2]int, idxs []int) {
		if *m == nil {
			*m = make(map[[2]int]map[int]struct{})
		}
		set := (*m)[key]
		if set == nil {
			set = make(map[int]struct{})
			(*m)[key] = set
		}
		for _, idx := range idxs {
			set[idx] = struct{}{}
		}
	}
	nextParentID := 1
	// stepsUsed[i] is the matching work pattern i has done so far; walked
	// counts the nodes examined. A pattern may use matchStepAllowance plus
	// matchStepsPerNode for every node walked.
	stepsUsed := make([]int, len(q.patterns))
	walked := 0

	// onMatch is the final continuation of every match attempt. Like
	// Tree-sitter, every way a pattern matches at a node is reported: it
	// records the match and then fails, which makes the matcher backtrack
	// into the next alternative.
	var curPat *compiledPattern
	var curKey [2]int
	perNode := 0
	onMatch := func(int) bool {
		if curPat.quantFirst {
			// Longest-match rule: a run already captured by this pattern
			// does not start a second, overlapping match at each of its
			// later elements.
			addRun(&covered, curKey, repTrack)
		}
		outCaps := make([]QueryCapture, len(mc.caps))
		copy(outCaps, mc.caps)
		emit(QueryMatch{
			PatternIndex: curPat.index,
			Specificity:  curPat.specificity,
			Captures:     outCaps,
		})
		mc.emitted++
		if perNode++; perNode >= maxMatchesPerNode {
			mc.abort = true
		}
		return false
	}

	stack := []walkFrame{{node: root, parent: root.Parent(), inRange: intersects(root)}}
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		node := f.node
		if node == nil {
			continue
		}
		walked++
		candidates := q.byType[node.Type()]
		if candidates == nil {
			candidates = q.wildcards
		}
		for _, pat := range candidates {
			if !f.inRange && !pat.spansSiblings {
				continue
			}
			curPat, perNode = pat, 0
			zeroRepeatsOnly := false
			if pat.quantFirst {
				curKey = [2]int{pat.index, f.parentID}
				if _, skip := covered[curKey][f.siblingIdx]; skip {
					continue
				}
				_, zeroRepeatsOnly = repeatsFailed[curKey][f.siblingIdx]
				mc.repTrack = &repTrack
				mc.repRun = mc.repRun[:0]
			} else {
				mc.repTrack = nil
			}
			mc.caps = mc.caps[:0]
			mc.top = pat.root
			mc.abort = false
			predFails := mc.predFails
			mc.predFailLimit = mc.predFails + maxPredicateRejectionsPerNode
			stepsBefore := mc.steps
			mc.stepLimit = mc.steps + matchStepAllowance + matchStepsPerNode*walked - stepsUsed[pat.index]
			if zeroRepeatsOnly {
				matchTopZeroRepeats(pat.root, node, f.parent, f.siblingIdx, f.depth, mc, onMatch)
			} else {
				matchTopElem(pat.root, node, f.parent, f.siblingIdx, f.depth, mc, onMatch)
			}
			stepsUsed[pat.index] += mc.steps - stepsBefore
			if zeroRepeatsOnly {
				continue
			}
			if pat.quantFirst && singleWayElem(pat.root.children[0]) && perNode == 0 && !mc.abort && mc.predFails == predFails {
				// The attempt failed without any predicate deciding it. The
				// repetitions started at a later element of its run reach
				// the same run end and try the rest of the pattern at a
				// subset of the same positions, so they fail too: do not
				// walk the run again from every one of its elements, which
				// is quadratic in the run length. With `*` a later start
				// still tries the rest of the pattern at the start itself.
				if pat.root.children[0].quant == quantPlus {
					addRun(&covered, curKey, mc.repRun)
				} else {
					addRun(&repeatsFailed, curKey, mc.repRun)
				}
			}
		}
		if !f.inRange {
			continue
		}
		cc := node.ChildCount()
		pid := nextParentID
		nextParentID++
		for i := cc - 1; i >= 0; i-- {
			ch := node.Child(i)
			if ch == nil {
				continue
			}
			in := intersects(ch)
			if ranged && !in && (!q.siblingSpans || ch.StartByte() >= hi) {
				continue
			}
			stack = append(stack, walkFrame{node: ch, parent: node, siblingIdx: i, depth: f.depth + 1, parentID: pid, inRange: in})
		}
	}
}

// Captures executes the [Query] and returns all individual [QueryCapture] hits
// sorted by starting byte offset, then pattern index.
func (q *Query) Captures(root SyntaxNode, src []byte) []QueryCapture {
	matches := q.Matches(root, src)
	if len(matches) == 0 {
		return nil
	}
	type orderedCap struct {
		cap    QueryCapture
		patIdx int
	}
	var all []orderedCap
	for _, m := range matches {
		for _, c := range m.Captures {
			all = append(all, orderedCap{cap: c, patIdx: m.PatternIndex})
		}
	}
	slices.SortStableFunc(all, func(a, b orderedCap) int {
		sa, sb := a.cap.Node.StartByte(), b.cap.Node.StartByte()
		if sa != sb {
			if sa < sb {
				return -1
			}
			return 1
		}
		if a.patIdx != b.patIdx {
			return a.patIdx - b.patIdx
		}
		return a.cap.Depth - b.cap.Depth
	})
	out := make([]QueryCapture, len(all))
	for i := range all {
		out[i] = all[i].cap
	}
	return out
}

// maxMatchesPerNode caps the matches reported for one pattern at one node,
// like Tree-sitter's query match limit, so sibling patterns over a very wide
// node cannot enumerate a combinatorial number of matches.
const maxMatchesPerNode = 1 << 16

// maxPredicateRejectionsPerNode bounds the candidates that predicates may
// reject while one pattern is matched at one node: a failed predicate forces
// the search to try other combinations of children, which is polynomial in the
// node's width with the number of sibling patterns as the exponent.
const maxPredicateRejectionsPerNode = 1 << 18

// Matching backtracks: nested repetitions of sibling groups, such as
// `(((number) ","?)+ (object))`, try every way of splitting a run of siblings
// between them, which is polynomial in the run length with a degree that grows
// with the nesting. Each pattern may therefore take matchStepAllowance steps
// (calls to match a pattern element against a node) plus matchStepsPerNode
// for every node walked, so a query runs in time linear in the tree. Patterns
// that do not backtrack take a few steps per node.
const (
	matchStepAllowance = 1 << 20
	matchStepsPerNode  = 256
)

// matchCtx carries the mutable state of one top-level match attempt.
type matchCtx struct {
	caps []QueryCapture
	src  []byte
	// predFails counts predicate evaluations that rejected a candidate; a
	// sequence state that failed without any such rejection failed for purely
	// structural reasons and can be memoized regardless of captures.
	predFails int
	// top is the top-level pattern element being matched.
	top *patternElem
	// abort stops the search once maxMatchesPerNode matches were reported,
	// predicates rejected maxPredicateRejectionsPerNode candidates, or the
	// pattern ran out of matching steps.
	abort         bool
	predFailLimit int
	// steps counts the pattern elements matched against nodes so far;
	// stepLimit is where the current attempt must stop.
	steps     int
	stepLimit int
	// emitted counts the matches reported so far. A search branch that
	// reported a match is not followed by the alternatives Tree-sitter would
	// discard (shorter repetitions, a skipped optional, later alternation
	// branches).
	emitted int
	// repTrack, when non-nil, holds the child indices consumed by the
	// repetitions of a top-level quantified first element on the current path.
	repTrack *[]int
	// repRun, while repTrack is set, receives the child indices of the
	// further repetitions in the greedy run of that first element.
	repRun []int
}

// singleWayElem reports whether pe can match a node in at most one way (a node,
// wildcard or anonymous pattern without child patterns), so that whether it
// matches and the sibling after it depend only on the node.
func singleWayElem(pe *patternElem) bool {
	switch pe.kind {
	case elemNode, elemWildNamed, elemWildAny, elemAnon:
		return len(pe.children) == 0
	default:
		return false
	}
}

// step records one step of matching work and reports whether the attempt may
// go on.
func (mc *matchCtx) step() bool {
	if mc.steps++; mc.steps > mc.stepLimit {
		mc.abort = true
	}
	return !mc.abort
}

// anchoredElem reports whether pe must be the next named sibling.
func anchoredElem(pe *patternElem) bool {
	return pe.anchorBefore || (pe.kind == elemGroup && len(pe.children) > 0 && pe.children[0].anchorBefore)
}

// hasNamedChildIn reports whether parent has a named child with an index in [from, to).
// Tree-sitter's anchor operator ignores anonymous nodes, so only named
// children can break "first", "last", or "immediate sibling" constraints.
func hasNamedChildIn(parent SyntaxNode, from, to int) bool {
	if parent == nil {
		return false
	}
	for i := max(0, from); i < to; i++ {
		if ch := parent.Child(i); ch != nil && ch.IsNamed() {
			return true
		}
	}
	return false
}

func matchTopElem(el *patternElem, node, parent SyntaxNode, siblingIdx, depth int, mc *matchCtx, cont func(int) bool) bool {
	if el.kind == elemGroup && len(el.children) > 0 && el.children[0].anchorBefore {
		if parent == nil {
			if siblingIdx != 0 {
				return false
			}
		} else if hasNamedChildIn(parent, 0, siblingIdx) {
			return false
		}
	}
	return matchElem(el, parent, siblingIdx, node, depth, mc, cont)
}

// matchTopZeroRepeats matches the top-level group el, whose first element is
// repeated with `*`, at node with no repetition of that element: what
// matchTopElem tries after the repetitions failed.
func matchTopZeroRepeats(el *patternElem, node, parent SyntaxNode, siblingIdx, depth int, mc *matchCtx, cont func(int) bool) bool {
	if node == nil || parent == nil {
		return false
	}
	if el.children[0].anchorBefore && hasNamedChildIn(parent, 0, siblingIdx) {
		return false
	}
	*mc.repTrack = append((*mc.repTrack)[:0], siblingIdx)
	saved := len(mc.caps)
	ok := matchGroupSeq(el.children[1:], el.anchorEnd, parent, siblingIdx, node, depth, mc, false, func(afterIdx int) bool {
		return finishElem(el, node, depth, mc, afterIdx, cont)
	})
	if !ok {
		mc.caps = mc.caps[:saved]
	}
	return ok
}

func finishElem(el *patternElem, node SyntaxNode, depth int, mc *matchCtx, nextIdx int, cont func(int) bool) bool {
	saved := len(mc.caps)
	for _, name := range el.captures {
		mc.caps = append(mc.caps, QueryCapture{Name: name, Node: node, Depth: depth})
	}
	if !evalPredicates(el.preds, mc.caps, mc.src) {
		mc.predFails++
		if mc.predFails >= mc.predFailLimit {
			mc.abort = true
		}
		mc.caps = mc.caps[:saved]
		return false
	}
	if !cont(nextIdx) {
		mc.caps = mc.caps[:saved]
		return false
	}
	return true
}

func matchElem(el *patternElem, parent SyntaxNode, siblingIdx int, node SyntaxNode, depth int, mc *matchCtx, cont func(nextSiblingIdx int) bool) bool {
	if node == nil || !mc.step() {
		return false
	}
	saved := len(mc.caps)
	switch el.kind {
	case elemWildAny:
		return finishElem(el, node, depth, mc, siblingIdx+1, cont)
	case elemWildNamed, elemNode:
		if !node.IsNamed() || (el.kind == elemNode && node.Type() != el.nodeType) {
			return false
		}
		if len(el.negFields) > 0 && hasAnyNegField(node, el.negFields) {
			return false
		}
		if len(el.children) == 0 {
			return finishElem(el, node, depth, mc, siblingIdx+1, cont)
		}
		ok := matchChildrenSeq(node, 0, el.children, el.anchorEnd, depth+1, mc, func(int) bool {
			return finishElem(el, node, depth, mc, siblingIdx+1, cont)
		}, false)
		if !ok {
			mc.caps = mc.caps[:saved]
		}
		return ok
	case elemAnon:
		if node.IsNamed() || node.Type() != el.nodeType {
			return false
		}
		return finishElem(el, node, depth, mc, siblingIdx+1, cont)
	case elemAlt:
		emitted := mc.emitted
		for _, alt := range el.children {
			altSaved := len(mc.caps)
			if matchElem(alt, parent, siblingIdx, node, depth, mc, func(nextIdx int) bool {
				return finishElem(el, node, depth, mc, nextIdx, cont)
			}) {
				return true
			}
			mc.caps = mc.caps[:altSaved]
			if mc.emitted != emitted {
				// Alternations are an ordered choice: the first branch that
				// matched wins.
				return false
			}
		}
		mc.caps = mc.caps[:saved]
		return false
	case elemGroup:
		if len(el.children) == 0 {
			return false
		}
		if len(el.children) == 1 && el.children[0].quant == quantOne && !el.anchorEnd {
			ok := matchElem(el.children[0], parent, siblingIdx, node, depth, mc, func(nextIdx int) bool {
				return finishElem(el, node, depth, mc, nextIdx, cont)
			})
			if !ok {
				mc.caps = mc.caps[:saved]
			}
			return ok
		}
		if parent == nil {
			return false
		}
		ok := matchGroupSeq(el.children, el.anchorEnd, parent, siblingIdx, node, depth, mc, el == mc.top, func(afterIdx int) bool {
			return finishElem(el, node, depth, mc, afterIdx, cont)
		})
		if !ok {
			mc.caps = mc.caps[:saved]
		}
		return ok
	default:
		return false
	}
}

// matchGroupSeq matches a sibling sequence whose first element must match node
// (child siblingIdx of parent). track records the repetitions of a quantified
// first element in mc.repTrack when the whole match succeeds.
func matchGroupSeq(children []*patternElem, anchorEnd bool, parent SyntaxNode, siblingIdx int, node SyntaxNode, depth int, mc *matchCtx, track bool, cont func(nextIdx int) bool) bool {
	if len(children) == 0 {
		if anchorEnd && hasNamedChildIn(parent, siblingIdx, parent.ChildCount()) {
			return false
		}
		return cont(siblingIdx)
	}
	first := children[0]
	rest := children[1:]

	switch first.quant {
	case quantOne:
		return matchElem(first, parent, siblingIdx, node, depth, mc, func(nextIdx int) bool {
			return matchChildrenSeq(parent, nextIdx, rest, anchorEnd, depth, mc, cont, false)
		})
	case quantOpt:
		saved, emitted := len(mc.caps), mc.emitted
		if matchElem(first, parent, siblingIdx, node, depth, mc, func(nextIdx int) bool {
			return matchChildrenSeq(parent, nextIdx, rest, anchorEnd, depth, mc, cont, false)
		}) {
			return true
		}
		mc.caps = mc.caps[:saved]
		if mc.emitted != emitted {
			return false
		}
		return matchGroupSeq(rest, anchorEnd, parent, siblingIdx, node, depth, mc, false, cont)
	case quantPlus, quantStar:
		saved, emitted := len(mc.caps), mc.emitted
		if track && mc.repTrack != nil {
			*mc.repTrack = append((*mc.repTrack)[:0], siblingIdx)
		}
		if matchElem(first, parent, siblingIdx, node, depth, mc, func(nextIdx int) bool {
			// Further repetitions must be the immediately following named
			// siblings, as in Tree-sitter.
			starFirst := *first
			starFirst.quant = quantStar
			starFirst.anchorBefore = true
			tail := make([]*patternElem, 0, 1+len(rest))
			tail = append(tail, &starFirst)
			tail = append(tail, rest...)
			return matchChildrenSeq(parent, nextIdx, tail, anchorEnd, depth, mc, cont, track)
		}) {
			return true
		}
		mc.caps = mc.caps[:saved]
		if mc.emitted != emitted {
			return false
		}
		if first.quant == quantStar {
			return matchGroupSeq(rest, anchorEnd, parent, siblingIdx, node, depth, mc, false, cont)
		}
		return false
	default:
		return false
	}
}

func hasAnyNegField(node SyntaxNode, negFields []string) bool {
	for _, nf := range negFields {
		if node.ChildByFieldName(nf) != nil {
			return true
		}
	}
	return false
}

// seqMatcher matches the child patterns pats against the children of parent.
//
// Two properties keep matching polynomial and the stack shallow:
//   - Repetitions (`*`, `+`) are expanded iteratively: the greedy chain of
//     matching children is collected in a loop and the remainder of the
//     sequence is tried after the longest prefix first, so the recursion depth
//     depends on the pattern, not on the number of siblings.
//   - A (child, pattern) state that failed without any predicate rejecting a
//     candidate failed structurally and will fail again whatever was captured
//     before it, so it is memoized; a non-anchored scan also stops at the first
//     child already known to fail, since every later child is then excluded.
type seqMatcher struct {
	parent     SyntaxNode
	cc         int
	pats       []*patternElem
	anchorEnd  bool
	childDepth int
	mc         *matchCtx
	cont       func(int) bool
	memo       bool
	failed     []uint64
	trackFirst bool
}

func matchChildrenSeq(parent SyntaxNode, startC int, pats []*patternElem, anchorEnd bool, childDepth int, mc *matchCtx, cont func(nextC int) bool, trackFirst bool) bool {
	s := &seqMatcher{
		parent:     parent,
		cc:         parent.ChildCount(),
		pats:       pats,
		anchorEnd:  anchorEnd,
		childDepth: childDepth,
		mc:         mc,
		cont:       cont,
		memo:       len(pats) > 1,
		trackFirst: trackFirst,
	}
	return s.rec(startC, 0)
}

func (s *seqMatcher) stateBit(cIdx, pIdx int) (int, uint64) {
	k := cIdx*len(s.pats) + pIdx
	return k >> 6, 1 << (uint(k) & 63)
}

func (s *seqMatcher) knownFailed(cIdx, pIdx int) bool {
	if s.failed == nil {
		return false
	}
	w, bit := s.stateBit(cIdx, pIdx)
	return s.failed[w]&bit != 0
}

func (s *seqMatcher) markFailed(cIdx, pIdx int) {
	if !s.memo {
		return
	}
	if s.failed == nil {
		s.failed = make([]uint64, ((s.cc+1)*len(s.pats)+63)/64)
	}
	w, bit := s.stateBit(cIdx, pIdx)
	s.failed[w] |= bit
}

func (s *seqMatcher) rec(cIdx, pIdx int) bool {
	if pIdx == len(s.pats) {
		if s.anchorEnd && hasNamedChildIn(s.parent, cIdx, s.cc) {
			return false
		}
		return s.cont(cIdx)
	}
	if s.knownFailed(cIdx, pIdx) {
		return false
	}
	predFails, emitted := s.mc.predFails, s.mc.emitted
	pe := s.pats[pIdx]
	next := func(nextC int) bool { return s.rec(nextC, pIdx+1) }

	var ok bool
	switch pe.quant {
	case quantOne:
		ok = s.scan(cIdx, pIdx, pe, next)
	case quantOpt:
		saved := len(s.mc.caps)
		ok = s.scan(cIdx, pIdx, pe, next)
		if !ok && s.mc.emitted == emitted {
			// Only when the optional element led to no match is it skipped
			// (Tree-sitter keeps the longer of two otherwise equal matches).
			s.mc.caps = s.mc.caps[:saved]
			ok = s.rec(cIdx, pIdx+1)
		}
	case quantStar, quantPlus:
		ok = s.repeat(cIdx, pIdx, pe)
	}
	if !ok && !s.mc.abort && s.mc.predFails == predFails && s.mc.emitted == emitted {
		// Nothing below this state matched and no predicate was involved:
		// it is structurally dead whatever was captured before it.
		s.markFailed(cIdx, pIdx)
	}
	return ok
}

// scan tries pe against the children from cIdx on (only up to the next named
// child when pe is anchored) and continues with cont after each match.
func (s *seqMatcher) scan(cIdx, pIdx int, pe *patternElem, cont func(int) bool) bool {
	anchored := anchoredElem(pe)
	for i := cIdx; i < s.cc; i++ {
		if !anchored && i > cIdx && s.knownFailed(i, pIdx) {
			return false
		}
		if !s.mc.step() {
			return false
		}
		child := s.parent.Child(i)
		if pe.field == "" || s.parent.FieldNameForChild(i) == pe.field {
			saved := len(s.mc.caps)
			if matchElem(pe, s.parent, i, child, s.childDepth, s.mc, cont) {
				return true
			}
			s.mc.caps = s.mc.caps[:saved]
		}
		if anchored && child != nil && child.IsNamed() {
			return false
		}
	}
	return false
}

// matchFirst finds the first child at or after from that matches pe on its own,
// leaving pe's captures appended, and returns its index and the index after it.
func (s *seqMatcher) matchFirst(from int, pe *patternElem, anchored bool) (start, next int, ok bool) {
	for i := from; i < s.cc && s.mc.step(); i++ {
		child := s.parent.Child(i)
		if pe.field == "" || s.parent.FieldNameForChild(i) == pe.field {
			saved := len(s.mc.caps)
			after := i + 1
			if matchElem(pe, s.parent, i, child, s.childDepth, s.mc, func(n int) bool {
				after = n
				return true
			}) {
				return i, after, true
			}
			s.mc.caps = s.mc.caps[:saved]
		}
		if anchored && child != nil && child.IsNamed() {
			break
		}
	}
	return 0, 0, false
}

// repeat matches a `*` or `+` child greedily: it collects the run of matching
// consecutive (named) siblings, then continues with the rest of the sequence
// after the longest run first, giving back one repetition at a time.
func (s *seqMatcher) repeat(cIdx, pIdx int, pe *patternElem) bool {
	type rep struct{ start, next, capsLen int }
	saved := len(s.mc.caps)
	var reps []rep
	cur := cIdx
	for cur < s.cc {
		// Only the first repetition may skip siblings (unless anchored); the
		// following ones must be the immediately next named siblings, as in
		// Tree-sitter, where a repetition's loop-back step is immediate.
		start, next, ok := s.matchFirst(cur, pe, len(reps) > 0 || anchoredElem(pe))
		if !ok || next <= cur {
			break
		}
		reps = append(reps, rep{start: start, next: next, capsLen: len(s.mc.caps)})
		cur = next
	}
	minReps := 0
	if pe.quant == quantPlus {
		minReps = 1
	}
	emitted := s.mc.emitted
	track := s.trackFirst && pIdx == 0 && s.mc.repTrack != nil
	var trackBase int
	if track {
		// Record the whole run once; giving back repetitions only truncates.
		trackBase = len(*s.mc.repTrack)
		s.mc.repRun = s.mc.repRun[:0]
		for _, r := range reps {
			*s.mc.repTrack = append(*s.mc.repTrack, r.start)
			s.mc.repRun = append(s.mc.repRun, r.start)
		}
	}
	for k := len(reps); k >= minReps; k-- {
		next, capsLen := cIdx, saved
		if k > 0 {
			next, capsLen = reps[k-1].next, reps[k-1].capsLen
		}
		s.mc.caps = s.mc.caps[:capsLen]
		if track {
			*s.mc.repTrack = (*s.mc.repTrack)[:trackBase+k]
		}
		if s.rec(next, pIdx+1) {
			return true
		}
		if s.mc.emitted != emitted {
			// Longest match only, as in Tree-sitter.
			break
		}
	}
	if track {
		*s.mc.repTrack = (*s.mc.repTrack)[:trackBase]
	}
	s.mc.caps = s.mc.caps[:saved]
	return false
}

func evalPredicates(preds []*predicate, caps []QueryCapture, src []byte) bool {
	for _, pr := range preds {
		if !evalPredicate(pr, caps, src) {
			return false
		}
	}
	return true
}

func evalPredicate(pr *predicate, caps []QueryCapture, src []byte) bool {
	nodesA := findCapturedNodes(caps, pr.capA)
	if len(nodesA) == 0 {
		return pr.kind == predNotEq || pr.kind == predNotMatch
	}
	for _, na := range nodesA {
		ta := nodeText(na, src)
		switch pr.kind {
		case predEq:
			if pr.capB != "" {
				nodesB := findCapturedNodes(caps, pr.capB)
				if len(nodesB) == 0 {
					return false
				}
				matched := false
				for _, nb := range nodesB {
					if ta == nodeText(nb, src) {
						matched = true
						break
					}
				}
				if !matched {
					return false
				}
			} else if ta != pr.litVal {
				return false
			}
		case predNotEq:
			if pr.capB != "" {
				nodesB := findCapturedNodes(caps, pr.capB)
				if len(nodesB) == 0 {
					continue
				}
				for _, nb := range nodesB {
					if ta == nodeText(nb, src) {
						return false
					}
				}
			} else if ta == pr.litVal {
				return false
			}
		case predMatch:
			if !pr.re.MatchString(ta) {
				return false
			}
		case predNotMatch:
			if pr.re.MatchString(ta) {
				return false
			}
		case predAnyOf:
			if _, ok := pr.anySet[ta]; !ok {
				return false
			}
		}
	}
	return true
}

func findCapturedNodes(caps []QueryCapture, name string) []SyntaxNode {
	var out []SyntaxNode
	for _, c := range caps {
		if c.Name == name && c.Node != nil {
			out = append(out, c.Node)
		}
	}
	return out
}

func nodeText(n SyntaxNode, src []byte) string {
	sb := max(0, min(len(src), int(n.StartByte())))
	eb := max(sb, min(len(src), int(n.EndByte())))
	return string(src[sb:eb])
}

func checkPredicateCaptures(el *patternElem, capSeen map[string]struct{}) error {
	for _, pr := range el.preds {
		for _, c := range []string{pr.capA, pr.capB} {
			if c == "" {
				continue
			}
			if _, ok := capSeen[c]; !ok {
				return fmt.Errorf("syntax query offset %d: predicate #%s references undefined capture @%s", pr.pos, pr.name, c)
			}
		}
	}
	for _, ch := range el.children {
		if err := checkPredicateCaptures(ch, capSeen); err != nil {
			return err
		}
	}
	return nil
}

func collectElemMeta(el *patternElem, capSeen map[string]struct{}) int {
	for _, c := range el.captures {
		capSeen[c] = struct{}{}
	}
	predCount := len(el.preds)
	for _, ch := range el.children {
		predCount += collectElemMeta(ch, capSeen)
	}
	return predCount
}

// spansSiblings reports whether a top-level element matches a sequence of
// siblings beginning at the dispatched node (a grouping that is not a single,
// unquantified, unanchored pattern).
func spansSiblings(el *patternElem) bool {
	switch el.kind {
	case elemGroup:
		return len(el.children) > 1 || el.anchorEnd ||
			(len(el.children) == 1 && (el.children[0].quant != quantOne || el.children[0].anchorBefore))
	case elemAlt:
		for _, ch := range el.children {
			if spansSiblings(ch) {
				return true
			}
		}
	}
	return false
}

func calcSpecificity(el *patternElem) int {
	score := 0
	switch el.kind {
	case elemWildAny, elemWildNamed:
		score = 1
	case elemNode, elemAnon:
		score = 1
	case elemAlt:
		best := 1
		for _, ch := range el.children {
			if s := calcSpecificity(ch); s > best {
				best = s
			}
		}
		score = best
	case elemGroup:
		for _, ch := range el.children {
			score += calcSpecificity(ch)
		}
	}
	if el.field != "" {
		score++
	}
	score += len(el.negFields)
	if el.kind != elemAlt && el.kind != elemGroup {
		for _, ch := range el.children {
			score += calcSpecificity(ch)
		}
	}
	return score
}

func rootDispatchKeys(el *patternElem) ([]string, bool) {
	switch el.kind {
	case elemNode, elemAnon:
		return []string{el.nodeType}, false
	case elemWildAny, elemWildNamed:
		return nil, true
	case elemGroup:
		if len(el.children) == 0 {
			return nil, true
		}
		var keys []string
		seen := make(map[string]struct{})
		for _, ch := range el.children {
			ck, wild := rootDispatchKeys(ch)
			if wild {
				return nil, true
			}
			for _, k := range ck {
				if _, ok := seen[k]; !ok {
					seen[k] = struct{}{}
					keys = append(keys, k)
				}
			}
			if ch.quant != quantOpt && ch.quant != quantStar {
				break
			}
		}
		return keys, len(keys) == 0
	case elemAlt:
		var keys []string
		seen := make(map[string]struct{})
		for _, ch := range el.children {
			ck, wild := rootDispatchKeys(ch)
			if wild {
				return nil, true
			}
			for _, k := range ck {
				if _, ok := seen[k]; !ok {
					seen[k] = struct{}{}
					keys = append(keys, k)
				}
			}
		}
		return keys, len(keys) == 0
	default:
		return nil, true
	}
}

// --- S-expression query lexer & parser ---

type qTokKind uint8

const (
	qEOF qTokKind = iota
	qLParen
	qRParen
	qLBracket
	qRBracket
	qDot
	qStar
	qPlus
	qQuestion
	qString
	qCapture
	qPredicate
	qField
	qNegField
	qWildcard
	qIdent
)

type qToken struct {
	kind qTokKind
	val  string
	pos  int
}

// describe names t the way it is written in the query, for error messages
// (val holds a capture, predicate or field name without its sigil).
func (t qToken) describe() string {
	switch t.kind {
	case qEOF:
		return "end of query"
	case qCapture:
		return fmt.Sprintf("capture %q", "@"+t.val)
	case qPredicate:
		return fmt.Sprintf("predicate %q", "#"+t.val)
	case qField:
		return fmt.Sprintf("field %q", t.val+":")
	case qNegField:
		return fmt.Sprintf("negated field %q", "!"+t.val)
	case qIdent:
		return fmt.Sprintf("node name %q", t.val)
	case qString:
		return fmt.Sprintf("string %q", t.val)
	default:
		return fmt.Sprintf("%q", t.val)
	}
}

func lexQuery(src string) ([]qToken, error) {
	var toks []qToken
	n := len(src)
	i := 0
	for i < n {
		ch := src[i]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			i++
			continue
		}
		if ch == ';' {
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		pos := i
		switch ch {
		case '(':
			toks = append(toks, qToken{kind: qLParen, val: "(", pos: pos})
			i++
		case ')':
			toks = append(toks, qToken{kind: qRParen, val: ")", pos: pos})
			i++
		case '[':
			toks = append(toks, qToken{kind: qLBracket, val: "[", pos: pos})
			i++
		case ']':
			toks = append(toks, qToken{kind: qRBracket, val: "]", pos: pos})
			i++
		case '*':
			toks = append(toks, qToken{kind: qStar, val: "*", pos: pos})
			i++
		case '+':
			toks = append(toks, qToken{kind: qPlus, val: "+", pos: pos})
			i++
		case '?':
			toks = append(toks, qToken{kind: qQuestion, val: "?", pos: pos})
			i++
		case '.':
			toks = append(toks, qToken{kind: qDot, val: ".", pos: pos})
			i++
		case '"':
			i++
			var sb strings.Builder
			closed := false
			for i < n {
				c := src[i]
				if c == '\\' {
					if i+1 >= n {
						return nil, fmt.Errorf("syntax query offset %d: unterminated string escape", pos)
					}
					next := src[i+1]
					switch next {
					case '"':
						sb.WriteByte('"')
					case '\\':
						sb.WriteByte('\\')
					case 'n':
						sb.WriteByte('\n')
					case 'r':
						sb.WriteByte('\r')
					case 't':
						sb.WriteByte('\t')
					case '0':
						sb.WriteByte(0)
					default:
						sb.WriteByte('\\')
						sb.WriteByte(next)
					}
					i += 2
					continue
				}
				if c == '"' {
					i++
					closed = true
					break
				}
				sb.WriteByte(c)
				i++
			}
			if !closed {
				return nil, fmt.Errorf("syntax query offset %d: unterminated string literal", pos)
			}
			toks = append(toks, qToken{kind: qString, val: sb.String(), pos: pos})
		case '@':
			i++
			start := i
			i = scanQueryIdent(src, i, isQueryIdentContinue)
			if i == start {
				return nil, fmt.Errorf("syntax query offset %d: empty capture name after '@'", pos)
			}
			toks = append(toks, qToken{kind: qCapture, val: src[start:i], pos: pos})
		case '#':
			i++
			start := i
			i = scanQueryIdent(src, i, isQueryPredChar)
			if i == start {
				return nil, fmt.Errorf("syntax query offset %d: empty predicate name after '#'", pos)
			}
			toks = append(toks, qToken{kind: qPredicate, val: src[start:i], pos: pos})
		case '!':
			i++
			start := i
			i = scanQueryIdent(src, i, isQueryIdentContinue)
			if i == start {
				return nil, fmt.Errorf("syntax query offset %d: empty field name after '!'", pos)
			}
			toks = append(toks, qToken{kind: qNegField, val: src[start:i], pos: pos})
		default:
			r, sz := utf8.DecodeRuneInString(src[i:])
			if !(r == utf8.RuneError && sz == 1) && isQueryIdentStart(r) {
				start := i
				i += sz
				i = scanQueryIdent(src, i, isQueryIdentContinue)
				word := src[start:i]
				if i < n && src[i] == ':' {
					i++
					toks = append(toks, qToken{kind: qField, val: word, pos: pos})
					continue
				}
				if word == "_" {
					toks = append(toks, qToken{kind: qWildcard, val: "_", pos: pos})
					continue
				}
				toks = append(toks, qToken{kind: qIdent, val: word, pos: pos})
				continue
			}
			return nil, fmt.Errorf("syntax query offset %d: unexpected character %q", pos, r)
		}
	}
	toks = append(toks, qToken{kind: qEOF, pos: n})
	return toks, nil
}

func scanQueryIdent(src string, i int, match func(rune) bool) int {
	for i < len(src) {
		r, sz := utf8.DecodeRuneInString(src[i:])
		if sz <= 0 || (r == utf8.RuneError && sz == 1) || !match(r) {
			break
		}
		i += sz
	}
	return i
}

func isQueryIdentStart(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' || (r > 127 && unicode.IsLetter(r))
}

func isQueryIdentContinue(r rune) bool {
	return isQueryIdentStart(r) || (r >= '0' && r <= '9') || r == '-' || r == '.' || r == '/' ||
		(r > 127 && (unicode.IsDigit(r) || unicode.IsMark(r)))
}

func isQueryPredChar(r rune) bool {
	return isQueryIdentContinue(r) || r == '?' || r == '!'
}

type queryParser struct {
	toks []qToken
	pos  int
}

func (p *queryParser) peek() qToken {
	if p.pos >= len(p.toks) {
		return qToken{kind: qEOF}
	}
	return p.toks[p.pos]
}

func (p *queryParser) peekAt(off int) qToken {
	idx := p.pos + off
	if idx < 0 || idx >= len(p.toks) {
		return qToken{kind: qEOF}
	}
	return p.toks[idx]
}

func (p *queryParser) next() qToken {
	tok := p.peek()
	if p.pos < len(p.toks) {
		p.pos++
	}
	return tok
}

func (p *queryParser) parseAll() ([]*patternElem, error) {
	var out []*patternElem
	for p.peek().kind != qEOF {
		el, err := p.parseElemQuant(false, true)
		if err != nil {
			return nil, err
		}
		switch el.quant {
		case quantOpt, quantStar:
			return nil, fmt.Errorf("syntax query offset %d: top-level pattern quantified with %q could match nothing", p.peekAt(-1).pos, quantifierText(el.quant))
		case quantPlus:
			// `(comment)+ @doc` (the Tree-sitter documentation's example)
			// matches a run of sibling comments, exactly like the grouped
			// form `((comment)+ @doc)`.
			el = &patternElem{kind: elemGroup, children: []*patternElem{el}}
		}
		if k := p.peek().kind; k == qStar || k == qPlus || k == qQuestion {
			return nil, fmt.Errorf("syntax query offset %d: quantifier %q cannot appear at top level", p.peek().pos, p.peek().val)
		}
		out = append(out, el)
	}
	return out, nil
}

func (p *queryParser) parseElem(allowField bool) (*patternElem, error) {
	return p.parseElemQuant(allowField, allowField)
}

// parseElemQuant parses one pattern element; allowQuant permits a trailing
// quantifier (inside node patterns and groupings, and at the top level).
func (p *queryParser) parseElemQuant(allowField, allowQuant bool) (*patternElem, error) {
	var field string
	if allowField && p.peek().kind == qField {
		field = p.next().val
	}

	tok := p.peek()
	var el *patternElem
	var err error

	switch tok.kind {
	case qLParen:
		el, err = p.parseParen()
	case qLBracket:
		el, err = p.parseAlt()
	case qString:
		p.next()
		el = &patternElem{kind: elemAnon, nodeType: tok.val}
	case qWildcard:
		p.next()
		el = &patternElem{kind: elemWildAny}
	default:
		return nil, fmt.Errorf("syntax query offset %d: unexpected %s", tok.pos, tok.describe())
	}
	if err != nil {
		return nil, err
	}
	el.field = field

	// A quantifier may come before or after the captures: `(pat)* @cap` and
	// `(pat) @cap*` are equivalent.
	if q := p.parseQuantifier(); q != quantOne {
		if !allowQuant {
			return nil, fmt.Errorf("syntax query offset %d: quantifier cannot appear inside an alternation", p.peekAt(-1).pos)
		}
		el.quant = q
	}
	for p.peek().kind == qCapture {
		el.captures = append(el.captures, p.next().val)
	}
	if el.quant == quantOne {
		if q := p.parseQuantifier(); q != quantOne {
			if !allowQuant {
				return nil, fmt.Errorf("syntax query offset %d: quantifier cannot appear inside an alternation", p.peekAt(-1).pos)
			}
			el.quant = q
		}
	}
	for p.peek().kind == qCapture {
		el.captures = append(el.captures, p.next().val)
	}
	return el, nil
}

func quantifierText(q quantifier) string {
	switch q {
	case quantOpt:
		return "?"
	case quantStar:
		return "*"
	case quantPlus:
		return "+"
	default:
		return ""
	}
}

func (p *queryParser) parseQuantifier() quantifier {
	switch p.peek().kind {
	case qQuestion:
		p.next()
		return quantOpt
	case qStar:
		p.next()
		return quantStar
	case qPlus:
		p.next()
		return quantPlus
	default:
		return quantOne
	}
}

func (p *queryParser) parseParen() (*patternElem, error) {
	openTok := p.next() // consume '('
	if p.peek().kind == qRParen {
		return nil, fmt.Errorf("syntax query offset %d: empty pattern '()'", openTok.pos)
	}
	if p.peek().kind == qPredicate {
		return nil, fmt.Errorf("syntax query offset %d: predicate %q must be enclosed inside a pattern", openTok.pos, "#"+p.peek().val)
	}

	var el *patternElem
	switch p.peek().kind {
	case qWildcard:
		p.next()
		el = &patternElem{kind: elemWildNamed}
	case qIdent:
		nt := p.next()
		el = &patternElem{kind: elemNode, nodeType: nt.val}
	default:
		el = &patternElem{kind: elemGroup}
	}

	pendingAnchor := false
	for {
		cur := p.peek()
		if cur.kind == qEOF {
			return nil, fmt.Errorf("syntax query offset %d: unclosed '('", openTok.pos)
		}
		if cur.kind == qRParen {
			if pendingAnchor {
				el.anchorEnd = true
			}
			p.next()
			break
		}
		if cur.kind == qDot {
			p.next()
			if p.peek().kind == qRParen {
				el.anchorEnd = true
			} else {
				pendingAnchor = true
			}
			continue
		}
		if cur.kind == qNegField {
			if el.kind == elemGroup {
				return nil, fmt.Errorf("syntax query offset %d: negated field !%s not valid inside grouping", cur.pos, cur.val)
			}
			p.next()
			el.negFields = append(el.negFields, cur.val)
			continue
		}
		if cur.kind == qLParen && p.peekAt(1).kind == qPredicate {
			pred, err := p.parsePredicate()
			if err != nil {
				return nil, err
			}
			el.preds = append(el.preds, pred)
			continue
		}

		child, err := p.parseElem(true)
		if err != nil {
			return nil, err
		}
		if pendingAnchor {
			child.anchorBefore = true
			pendingAnchor = false
		}
		el.children = append(el.children, child)
	}

	if el.kind == elemGroup && len(el.children) == 0 {
		return nil, fmt.Errorf("syntax query offset %d: grouping contains no node pattern", openTok.pos)
	}
	return el, nil
}

func (p *queryParser) parseAlt() (*patternElem, error) {
	openTok := p.next() // consume '['
	el := &patternElem{kind: elemAlt}
	for {
		cur := p.peek()
		if cur.kind == qEOF {
			return nil, fmt.Errorf("syntax query offset %d: unclosed '['", openTok.pos)
		}
		if cur.kind == qRBracket {
			p.next()
			break
		}
		alt, err := p.parseElem(false)
		if err != nil {
			return nil, err
		}
		el.children = append(el.children, alt)
	}
	if len(el.children) == 0 {
		return nil, fmt.Errorf("syntax query offset %d: empty alternation '[]'", openTok.pos)
	}
	return el, nil
}

func (p *queryParser) parsePredicate() (*predicate, error) {
	openTok := p.next() // consume '('
	predTok := p.next() // consume '#...'
	name := predTok.val

	var args []qToken
	for {
		cur := p.peek()
		if cur.kind == qEOF {
			return nil, fmt.Errorf("syntax query offset %d: unclosed predicate (%s", openTok.pos, "#"+name)
		}
		if cur.kind == qRParen {
			p.next()
			break
		}
		if cur.kind != qCapture && cur.kind != qString && cur.kind != qIdent {
			return nil, fmt.Errorf("syntax query offset %d: unexpected predicate argument %q", cur.pos, cur.val)
		}
		args = append(args, p.next())
	}

	switch name {
	case "eq?", "not-eq?":
		if len(args) != 2 {
			return nil, fmt.Errorf("syntax query offset %d: #%s expects 2 arguments, got %d", predTok.pos, name, len(args))
		}
		if args[0].kind != qCapture {
			return nil, fmt.Errorf("syntax query offset %d: #%s first argument must be a @capture", args[0].pos, name)
		}
		kind := predEq
		if name == "not-eq?" {
			kind = predNotEq
		}
		pr := &predicate{kind: kind, name: name, pos: predTok.pos, capA: args[0].val}
		if args[1].kind == qCapture {
			pr.capB = args[1].val
		} else {
			pr.litVal = args[1].val
		}
		return pr, nil

	case "match?", "not-match?":
		if len(args) != 2 {
			return nil, fmt.Errorf("syntax query offset %d: #%s expects 2 arguments, got %d", predTok.pos, name, len(args))
		}
		if args[0].kind != qCapture {
			return nil, fmt.Errorf("syntax query offset %d: #%s first argument must be a @capture", args[0].pos, name)
		}
		if args[1].kind != qString {
			return nil, fmt.Errorf("syntax query offset %d: #%s pattern must be a string literal", args[1].pos, name)
		}
		re, err := regexp.Compile(args[1].val)
		if err != nil {
			return nil, fmt.Errorf("syntax query offset %d: invalid regex in #%s: %w", args[1].pos, name, err)
		}
		kind := predMatch
		if name == "not-match?" {
			kind = predNotMatch
		}
		return &predicate{kind: kind, name: name, pos: predTok.pos, capA: args[0].val, litVal: args[1].val, re: re}, nil

	case "any-of?":
		if len(args) < 2 {
			return nil, fmt.Errorf("syntax query offset %d: #any-of? expects at least 2 arguments", predTok.pos)
		}
		if args[0].kind != qCapture {
			return nil, fmt.Errorf("syntax query offset %d: #any-of? first argument must be a @capture", args[0].pos)
		}
		set := make(map[string]struct{}, len(args)-1)
		for _, a := range args[1:] {
			if a.kind == qCapture {
				return nil, fmt.Errorf("syntax query offset %d: #any-of? values must be string literals", a.pos)
			}
			set[a.val] = struct{}{}
		}
		return &predicate{kind: predAnyOf, name: name, pos: predTok.pos, capA: args[0].val, anySet: set}, nil

	default:
		return nil, fmt.Errorf("syntax query offset %d: unknown predicate #%s", predTok.pos, name)
	}
}
