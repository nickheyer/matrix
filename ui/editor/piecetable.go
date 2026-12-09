package editor

import (
	"sort"
	"strings"
	"unicode/utf8"
)

type rbColor uint8

const (
	rbBlack rbColor = iota
	rbRed
)

// pieceBuffer stores either the immutable initial text (bufOrig) or the append-only edit log (bufAdd),
// paired with a sorted index of '\n' byte offsets for O(log L) line counting and line-start lookup.
type pieceBuffer struct {
	data      []byte
	lfOffsets []int // sorted byte offsets of every '\n' in data
}

func newPieceBuffer(initial string) pieceBuffer {
	b := pieceBuffer{
		data: []byte(initial),
	}
	b.indexRange(0)
	return b
}

func (b *pieceBuffer) appendString(s string) (start, lfCount int) {
	start = len(b.data)
	beforeLF := len(b.lfOffsets)
	b.data = append(b.data, s...)
	b.indexRange(start)
	return start, len(b.lfOffsets) - beforeLF
}

func (b *pieceBuffer) indexRange(from int) {
	for i := from; i < len(b.data); i++ {
		if b.data[i] == '\n' {
			b.lfOffsets = append(b.lfOffsets, i)
		}
	}
}

// countLF returns the number of '\n' bytes in data[start:end) in O(log L).
func (b *pieceBuffer) countLF(start, end int) int {
	if end <= start || len(b.lfOffsets) == 0 {
		return 0
	}
	lo := sort.SearchInts(b.lfOffsets, start)
	hi := sort.SearchInts(b.lfOffsets, end)
	return hi - lo
}

// nthLFOffset returns the byte offset inside b.data of the n-th (0-based) '\n' in [start, end).
func (b *pieceBuffer) nthLFOffset(start, n int) int {
	lo := sort.SearchInts(b.lfOffsets, start)
	return b.lfOffsets[lo+n]
}

const (
	bufOrig = 0
	bufAdd  = 1
)

type piece struct {
	bufIdx  int // bufOrig or bufAdd
	start   int // start byte offset in buffer
	length  int // byte length (> 0)
	lfCount int // '\n' count inside [start, start+length)
}

type rbNode struct {
	piece     piece
	color     rbColor
	left      *rbNode
	right     *rbNode
	parent    *rbNode
	leftBytes int // total byte length of left subtree
	leftLF    int // total '\n' count of left subtree
}

// PieceTable is a balanced Red-Black Tree Piece-Table text buffer (modeled after VS Code's
// PieceTreeTextBuffer) providing O(log P) edits and line/offset queries on 10MB+ files without
// whole-file string copies.
type PieceTable struct {
	buffers    [2]pieceBuffer
	root       *rbNode
	sentinel   *rbNode
	totalBytes int
	totalLF    int
	lastAdded  *rbNode // fast-path coalescing hint for sequential typing at the end of add buffer

	// Line-splice journal: which lines every Insert and Delete replaced, so that whoever keeps
	// something per line (the soft-wrap row index) can bring it up to date with the edits
	// instead of going through the whole document again. spliceSeq counts the splices ever
	// made; the most recent ones are in spliceLog, a ring.
	spliceSeq uint64
	spliceLog [spliceLogSize]lineSplice
}

// lineSplice says that one edit replaced the lines [line, line+removed) by inserted lines.
type lineSplice struct {
	line, removed, inserted int
}

// spliceLogSize is how many edits back the journal reaches. A reader that has fallen further
// behind (a replace-all, a document it has not looked at for a while) starts over.
const spliceLogSize = 256

func (pt *PieceTable) logSplice(line, removed, inserted int) {
	pt.spliceLog[pt.spliceSeq%spliceLogSize] = lineSplice{line: line, removed: removed, inserted: inserted}
	pt.spliceSeq++
}

// splicesSince returns the line splices made after the first seq of them, oldest first. ok is
// false when the journal no longer reaches back that far.
func (pt *PieceTable) splicesSince(seq uint64) (splices []lineSplice, ok bool) {
	if seq > pt.spliceSeq || pt.spliceSeq-seq > spliceLogSize {
		return nil, false
	}
	for s := seq; s < pt.spliceSeq; s++ {
		splices = append(splices, pt.spliceLog[s%spliceLogSize])
	}
	return splices, true
}

// NewPieceTable initializes a PieceTable with the given initial content (normalized to '\n').
func NewPieceTable(initial string) *PieceTable {
	initial = normalizeLineEndings(initial)
	sentinel := &rbNode{color: rbBlack}
	sentinel.left = sentinel
	sentinel.right = sentinel
	sentinel.parent = sentinel

	pt := &PieceTable{
		root:     sentinel,
		sentinel: sentinel,
	}
	pt.buffers[bufOrig] = newPieceBuffer(initial)
	if len(initial) > 0 {
		lf := len(pt.buffers[bufOrig].lfOffsets)
		n := pt.newNode(piece{
			bufIdx:  bufOrig,
			start:   0,
			length:  len(initial),
			lfCount: lf,
		})
		n.color = rbBlack
		pt.root = n
		pt.totalBytes = len(initial)
		pt.totalLF = lf
	}
	return pt
}

func normalizeLineEndings(s string) string {
	if !strings.ContainsRune(s, '\r') {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

func (pt *PieceTable) newNode(p piece) *rbNode {
	return &rbNode{
		piece:  p,
		color:  rbRed,
		left:   pt.sentinel,
		right:  pt.sentinel,
		parent: pt.sentinel,
	}
}

// Len returns the total document size in bytes in O(1).
func (pt *PieceTable) Len() int { return pt.totalBytes }

// LineCount returns the total number of lines (>= 1) in O(1).
func (pt *PieceTable) LineCount() int { return pt.totalLF + 1 }

// Insert inserts text at byteOffset (clamped to [0, Len()]) in O(log P).
// Line endings are normalized to '\n'.
func (pt *PieceTable) Insert(byteOffset int, text string) {
	if text == "" {
		return
	}
	text = normalizeLineEndings(text)
	if byteOffset < 0 {
		byteOffset = 0
	}
	if byteOffset > pt.totalBytes {
		byteOffset = pt.totalBytes
	}

	addStart, addLF := pt.buffers[bufAdd].appendString(text)
	addLen := len(text)
	// The line the text goes into becomes that line and one more for every line feed in it.
	spliceLine, _ := pt.PositionAt(byteOffset)
	pt.logSplice(spliceLine, 1, addLF+1)
	newPiece := piece{
		bufIdx:  bufAdd,
		start:   addStart,
		length:  addLen,
		lfCount: addLF,
	}

	if pt.root == pt.sentinel {
		n := pt.newNode(newPiece)
		n.color = rbBlack
		pt.root = n
		pt.totalBytes = addLen
		pt.totalLF = addLF
		pt.lastAdded = n
		return
	}

	// Fast path: appending at the exact end of the document.
	if byteOffset == pt.totalBytes {
		last := pt.rightmost(pt.root)
		if last == pt.lastAdded && last.piece.bufIdx == bufAdd && last.piece.start+last.piece.length == addStart {
			last.piece.length += addLen
			last.piece.lfCount += addLF
			pt.propagateDelta(last, addLen, addLF)
			pt.totalBytes += addLen
			pt.totalLF += addLF
			return
		}
		n := pt.insertAfter(last, newPiece)
		pt.totalBytes += addLen
		pt.totalLF += addLF
		pt.lastAdded = n
		return
	}

	node, nodeStart := pt.findNodeByOffset(byteOffset)
	rel := byteOffset - nodeStart

	// Fast path: inserting at boundary right after an immediately adjacent add-buffer piece (sequential typing!).
	if rel == 0 {
		if prev := pt.prevNode(node); prev != pt.sentinel && prev == pt.lastAdded &&
			prev.piece.bufIdx == bufAdd && prev.piece.start+prev.piece.length == addStart {
			prev.piece.length += addLen
			prev.piece.lfCount += addLF
			pt.propagateDelta(prev, addLen, addLF)
			pt.totalBytes += addLen
			pt.totalLF += addLF
			return
		}
		n := pt.insertBefore(node, newPiece)
		pt.totalBytes += addLen
		pt.totalLF += addLF
		pt.lastAdded = n
		return
	}

	// Split node into [leftPiece] + [newPiece] + [rightPiece].
	origP := node.piece
	buf := &pt.buffers[origP.bufIdx]
	leftLF := buf.countLF(origP.start, origP.start+rel)
	rightLF := origP.lfCount - leftLF

	rightPiece := piece{
		bufIdx:  origP.bufIdx,
		start:   origP.start + rel,
		length:  origP.length - rel,
		lfCount: rightLF,
	}

	// Shrink existing node in-place to leftPiece.
	dLen := rel - origP.length
	dLF := leftLF - origP.lfCount
	node.piece.length = rel
	node.piece.lfCount = leftLF
	pt.propagateDelta(node, dLen, dLF)

	mid := pt.insertAfter(node, newPiece)
	pt.insertAfter(mid, rightPiece)

	pt.totalBytes += addLen
	pt.totalLF += addLF
	pt.lastAdded = mid
}

// Delete removes length bytes starting at byteOffset in O(log P).
func (pt *PieceTable) Delete(byteOffset, length int) {
	if length <= 0 || pt.totalBytes == 0 {
		return
	}
	if byteOffset < 0 {
		length += byteOffset
		byteOffset = 0
	}
	if byteOffset >= pt.totalBytes || length <= 0 {
		return
	}
	if byteOffset+length > pt.totalBytes {
		length = pt.totalBytes - byteOffset
	}
	pt.lastAdded = nil

	endOffset := byteOffset + length
	// The lines the range touches, first to last, are joined into one.
	spliceStart, _ := pt.PositionAt(byteOffset)
	spliceEnd, _ := pt.PositionAt(endOffset)
	pt.logSplice(spliceStart, spliceEnd-spliceStart+1, 1)
	if byteOffset == 0 && endOffset == pt.totalBytes {
		pt.root = pt.sentinel
		pt.totalBytes = 0
		pt.totalLF = 0
		return
	}

	startNode, startNodeOff := pt.findNodeByOffset(byteOffset)
	endNode, endNodeOff := pt.findNodeByOffset(endOffset - 1)
	startRel := byteOffset - startNodeOff
	endRel := endOffset - endNodeOff // exclusive within endNode (1..endNode.piece.length)

	// Case 1: Deletion completely contained inside a single piece.
	if startNode == endNode {
		p := startNode.piece
		if startRel == 0 && endRel == p.length {
			pt.totalBytes -= p.length
			pt.totalLF -= p.lfCount
			pt.deleteNode(startNode)
			return
		}
		buf := &pt.buffers[p.bufIdx]
		if startRel == 0 {
			// Trim prefix.
			remLF := buf.countLF(p.start, p.start+endRel)
			startNode.piece.start += endRel
			startNode.piece.length -= endRel
			startNode.piece.lfCount -= remLF
			pt.propagateDelta(startNode, -endRel, -remLF)
			pt.totalBytes -= endRel
			pt.totalLF -= remLF
			return
		}
		if endRel == p.length {
			// Trim suffix.
			delLen := p.length - startRel
			delLF := buf.countLF(p.start+startRel, p.start+p.length)
			startNode.piece.length = startRel
			startNode.piece.lfCount -= delLF
			pt.propagateDelta(startNode, -delLen, -delLF)
			pt.totalBytes -= delLen
			pt.totalLF -= delLF
			return
		}
		// Middle cut: keep left in startNode and insert right piece after it.
		leftLF := buf.countLF(p.start, p.start+startRel)
		rightStart := p.start + endRel
		rightLen := p.length - endRel
		rightLF := buf.countLF(rightStart, p.start+p.length)
		delLen := endRel - startRel
		delLF := p.lfCount - leftLF - rightLF

		dLen := startRel - p.length
		dLF := leftLF - p.lfCount
		startNode.piece.length = startRel
		startNode.piece.lfCount = leftLF
		pt.propagateDelta(startNode, dLen, dLF)

		pt.insertAfter(startNode, piece{
			bufIdx:  p.bufIdx,
			start:   rightStart,
			length:  rightLen,
			lfCount: rightLF,
		})
		pt.totalBytes -= delLen
		pt.totalLF -= delLF
		return
	}

	// Case 2: Deletion spans multiple pieces. Collect all full nodes strictly between startNode and endNode.
	var toDelete []*rbNode
	for cur := pt.nextNode(startNode); cur != pt.sentinel && cur != endNode; cur = pt.nextNode(cur) {
		toDelete = append(toDelete, cur)
	}

	// Trim or queue startNode.
	if startRel == 0 {
		toDelete = append(toDelete, startNode)
	} else {
		p := startNode.piece
		buf := &pt.buffers[p.bufIdx]
		delLen := p.length - startRel
		delLF := buf.countLF(p.start+startRel, p.start+p.length)
		startNode.piece.length = startRel
		startNode.piece.lfCount -= delLF
		pt.propagateDelta(startNode, -delLen, -delLF)
		pt.totalBytes -= delLen
		pt.totalLF -= delLF
	}

	// Trim or queue endNode.
	if endRel == endNode.piece.length {
		toDelete = append(toDelete, endNode)
	} else {
		p := endNode.piece
		buf := &pt.buffers[p.bufIdx]
		delLF := buf.countLF(p.start, p.start+endRel)
		endNode.piece.start += endRel
		endNode.piece.length -= endRel
		endNode.piece.lfCount -= delLF
		pt.propagateDelta(endNode, -endRel, -delLF)
		pt.totalBytes -= endRel
		pt.totalLF -= delLF
	}

	for _, n := range toDelete {
		pt.totalBytes -= n.piece.length
		pt.totalLF -= n.piece.lfCount
		pt.deleteNode(n)
	}
}

// Slice returns the substring in byte range [start, end) in O(log P + (end - start)).
func (pt *PieceTable) Slice(start, end int) string {
	if start < 0 {
		start = 0
	}
	if end > pt.totalBytes {
		end = pt.totalBytes
	}
	if end <= start || pt.root == pt.sentinel {
		return ""
	}

	need := end - start
	node, nodeStart := pt.findNodeByOffset(start)
	if node == pt.sentinel {
		return ""
	}
	relStart := start - nodeStart
	if take := node.piece.length - relStart; take >= need {
		buf := pt.buffers[node.piece.bufIdx].data
		return string(buf[node.piece.start+relStart : node.piece.start+relStart+need])
	}

	var sb strings.Builder
	sb.Grow(need)
	curOff := start
	for node != pt.sentinel && curOff < end {
		p := node.piece
		relStart := curOff - nodeStart
		take := min(p.length-relStart, end-curOff)
		buf := pt.buffers[p.bufIdx].data
		sb.Write(buf[p.start+relStart : p.start+relStart+take])
		curOff += take
		nodeStart += p.length
		node = pt.nextNode(node)
	}
	return sb.String()
}

// String returns the entire document contents as a string.
func (pt *PieceTable) String() string {
	return pt.Slice(0, pt.totalBytes)
}

// LineOffset returns the starting byte offset of 0-based line in O(log P + log L).
func (pt *PieceTable) LineOffset(line int) int {
	if line <= 0 || pt.root == pt.sentinel {
		return 0
	}
	if line > pt.totalLF {
		return pt.totalBytes
	}
	// Find the piece containing the (line-1)-th '\n' (0-based).
	targetLF := line - 1
	cur := pt.root
	byteAcc := 0
	lfAcc := 0
	for cur != pt.sentinel {
		if targetLF < lfAcc+cur.leftLF {
			cur = cur.left
		} else if targetLF < lfAcc+cur.leftLF+cur.piece.lfCount {
			localLF := targetLF - (lfAcc + cur.leftLF)
			buf := &pt.buffers[cur.piece.bufIdx]
			lfPosInBuf := buf.nthLFOffset(cur.piece.start, localLF)
			rel := lfPosInBuf - cur.piece.start + 1
			return byteAcc + cur.leftBytes + rel
		} else {
			byteAcc += cur.leftBytes + cur.piece.length
			lfAcc += cur.leftLF + cur.piece.lfCount
			cur = cur.right
		}
	}
	return pt.totalBytes
}

// LineBounds returns the byte range [start, end) of 0-based line, excluding its trailing '\n'.
func (pt *PieceTable) LineBounds(line int) (start, end int) {
	if line < 0 {
		line = 0
	}
	lastLine := pt.totalLF
	if line > lastLine {
		return pt.totalBytes, pt.totalBytes
	}
	start = pt.LineOffset(line)
	if line == lastLine {
		return start, pt.totalBytes
	}
	nextStart := pt.LineOffset(line + 1)
	if nextStart > start {
		end = nextStart - 1 // exclude '\n'
	} else {
		end = start
	}
	return start, end
}

// Line returns the text of 0-based line (without trailing '\n') in O(log P + len(line)).
func (pt *PieceTable) Line(line int) string {
	s, e := pt.LineBounds(line)
	return pt.Slice(s, e)
}

// PositionAt converts a byte offset into (line, byteCol) in O(log P + log L).
func (pt *PieceTable) PositionAt(byteOffset int) (line, byteCol int) {
	if byteOffset <= 0 || pt.root == pt.sentinel {
		return 0, 0
	}
	if byteOffset >= pt.totalBytes {
		line = pt.totalLF
		return line, pt.totalBytes - pt.LineOffset(line)
	}

	cur := pt.root
	byteAcc := 0
	lfAcc := 0
	for cur != pt.sentinel {
		if byteOffset < byteAcc+cur.leftBytes {
			cur = cur.left
		} else if byteOffset < byteAcc+cur.leftBytes+cur.piece.length {
			rel := byteOffset - (byteAcc + cur.leftBytes)
			buf := &pt.buffers[cur.piece.bufIdx]
			localLF := buf.countLF(cur.piece.start, cur.piece.start+rel)
			line = lfAcc + cur.leftLF + localLF
			return line, byteOffset - pt.LineOffset(line)
		} else {
			byteAcc += cur.leftBytes + cur.piece.length
			lfAcc += cur.leftLF + cur.piece.lfCount
			cur = cur.right
		}
	}
	line = pt.totalLF
	return line, pt.totalBytes - pt.LineOffset(line)
}

// RunePositionAt converts a byte offset into (line, runeCol).
func (pt *PieceTable) RunePositionAt(byteOffset int) (line, runeCol int) {
	var byteCol int
	line, byteCol = pt.PositionAt(byteOffset)
	if byteCol == 0 {
		return line, 0
	}
	ls := pt.LineOffset(line)
	return line, utf8.RuneCountInString(pt.Slice(ls, ls+byteCol))
}

// OffsetAt converts (line, runeCol) into a valid UTF-8 byte offset clamped to line bounds.
func (pt *PieceTable) OffsetAt(line, runeCol int) int {
	if line < 0 {
		line = 0
	}
	if line > pt.totalLF {
		line = pt.totalLF
	}
	start, end := pt.LineBounds(line)
	if runeCol <= 0 {
		return start
	}
	txt := pt.Slice(start, end)
	col := 0
	for idx := range txt {
		if col == runeCol {
			return start + idx
		}
		col++
	}
	return end
}

// ClampUTF8Boundary moves byteOffset back to the start of its UTF-8 rune if it lands mid-rune.
func (pt *PieceTable) ClampUTF8Boundary(byteOffset int) int {
	if byteOffset <= 0 {
		return 0
	}
	if byteOffset >= pt.totalBytes {
		return pt.totalBytes
	}
	// Decode-consistent boundary: byteOffset is inside a rune only if a lead byte at most 3 bytes
	// back starts a *valid* sequence that extends past byteOffset. Stray continuation bytes and
	// truncated sequences decode as 1-byte runes (exactly like `for range` / utf8.DecodeRune), so
	// such offsets are already boundaries and must not be moved into a preceding valid rune.
	winStart := max(0, byteOffset-3)
	winEnd := min(pt.totalBytes, byteOffset+3)
	s := pt.Slice(winStart, winEnd)
	rel := byteOffset - winStart
	if utf8.RuneStart(s[rel]) {
		return byteOffset
	}
	for p := rel - 1; p >= 0; p-- {
		if !utf8.RuneStart(s[p]) {
			continue
		}
		if r, sz := utf8.DecodeRuneInString(s[p:]); (r != utf8.RuneError || sz > 1) && p+sz > rel {
			return winStart + p
		}
		break
	}
	return byteOffset
}

// PrevRuneOffset returns the byte offset of the UTF-8 rune immediately preceding byteOffset.
func (pt *PieceTable) PrevRuneOffset(byteOffset int) int {
	if byteOffset <= 0 {
		return 0
	}
	if byteOffset > pt.totalBytes {
		byteOffset = pt.totalBytes
	}
	winStart := max(0, byteOffset-4)
	s := pt.Slice(winStart, byteOffset)
	_, sz := utf8.DecodeLastRuneInString(s)
	if sz <= 0 {
		return max(0, byteOffset-1)
	}
	return byteOffset - sz
}

// NextRuneOffset returns the byte offset immediately after the UTF-8 rune at byteOffset.
func (pt *PieceTable) NextRuneOffset(byteOffset int) int {
	if byteOffset < 0 {
		return 0
	}
	if byteOffset >= pt.totalBytes {
		return pt.totalBytes
	}
	winEnd := min(pt.totalBytes, byteOffset+4)
	s := pt.Slice(byteOffset, winEnd)
	_, sz := utf8.DecodeRuneInString(s)
	if sz <= 0 {
		return min(pt.totalBytes, byteOffset+1)
	}
	return byteOffset + sz
}

// --- Red-Black Tree Navigation & Balanced Maintenance ---

func (pt *PieceTable) findNodeByOffset(byteOffset int) (*rbNode, int) {
	cur := pt.root
	acc := 0
	for cur != pt.sentinel {
		if byteOffset < acc+cur.leftBytes {
			cur = cur.left
		} else if byteOffset < acc+cur.leftBytes+cur.piece.length {
			return cur, acc + cur.leftBytes
		} else {
			acc += cur.leftBytes + cur.piece.length
			cur = cur.right
		}
	}
	return pt.sentinel, acc
}

func (pt *PieceTable) leftmost(n *rbNode) *rbNode {
	for n != pt.sentinel && n.left != pt.sentinel {
		n = n.left
	}
	return n
}

func (pt *PieceTable) rightmost(n *rbNode) *rbNode {
	for n != pt.sentinel && n.right != pt.sentinel {
		n = n.right
	}
	return n
}

func (pt *PieceTable) nextNode(n *rbNode) *rbNode {
	if n == pt.sentinel {
		return pt.sentinel
	}
	if n.right != pt.sentinel {
		return pt.leftmost(n.right)
	}
	p := n.parent
	for p != pt.sentinel && n == p.right {
		n = p
		p = p.parent
	}
	return p
}

func (pt *PieceTable) prevNode(n *rbNode) *rbNode {
	if n == pt.sentinel {
		return pt.sentinel
	}
	if n.left != pt.sentinel {
		return pt.rightmost(n.left)
	}
	p := n.parent
	for p != pt.sentinel && n == p.left {
		n = p
		p = p.parent
	}
	return p
}

func (pt *PieceTable) propagateDelta(n *rbNode, dBytes, dLF int) {
	if dBytes == 0 && dLF == 0 {
		return
	}
	for cur := n; cur != pt.root && cur != pt.sentinel; cur = cur.parent {
		if cur == cur.parent.left {
			cur.parent.leftBytes += dBytes
			cur.parent.leftLF += dLF
		}
	}
}

func (pt *PieceTable) insertBefore(target *rbNode, p piece) *rbNode {
	z := pt.newNode(p)
	if target.left == pt.sentinel {
		target.left = z
		z.parent = target
	} else {
		pred := pt.rightmost(target.left)
		pred.right = z
		z.parent = pred
	}
	pt.propagateDelta(z, p.length, p.lfCount)
	pt.insertFixup(z)
	return z
}

func (pt *PieceTable) insertAfter(target *rbNode, p piece) *rbNode {
	z := pt.newNode(p)
	if target.right == pt.sentinel {
		target.right = z
		z.parent = target
	} else {
		succ := pt.leftmost(target.right)
		succ.left = z
		z.parent = succ
	}
	pt.propagateDelta(z, p.length, p.lfCount)
	pt.insertFixup(z)
	return z
}

func (pt *PieceTable) rotateLeft(x *rbNode) {
	y := x.right
	x.right = y.left
	if y.left != pt.sentinel {
		y.left.parent = x
	}
	y.parent = x.parent
	if x.parent == pt.sentinel {
		pt.root = y
	} else if x == x.parent.left {
		x.parent.left = y
	} else {
		x.parent.right = y
	}
	y.left = x
	x.parent = y

	// O(1) subtree aggregate update: y's new left subtree is x + x's old left subtree.
	y.leftBytes += x.leftBytes + x.piece.length
	y.leftLF += x.leftLF + x.piece.lfCount
}

func (pt *PieceTable) rotateRight(y *rbNode) {
	x := y.left
	y.left = x.right
	if x.right != pt.sentinel {
		x.right.parent = y
	}
	x.parent = y.parent
	if y.parent == pt.sentinel {
		pt.root = x
	} else if y == y.parent.right {
		y.parent.right = x
	} else {
		y.parent.left = x
	}
	x.right = y
	y.parent = x

	// O(1) subtree aggregate update: y's left subtree shrinks by x + x's left subtree.
	y.leftBytes -= x.leftBytes + x.piece.length
	y.leftLF -= x.leftLF + x.piece.lfCount
}

func (pt *PieceTable) insertFixup(z *rbNode) {
	for z.parent.color == rbRed {
		if z.parent == z.parent.parent.left {
			y := z.parent.parent.right
			if y.color == rbRed {
				z.parent.color = rbBlack
				y.color = rbBlack
				z.parent.parent.color = rbRed
				z = z.parent.parent
			} else {
				if z == z.parent.right {
					z = z.parent
					pt.rotateLeft(z)
				}
				z.parent.color = rbBlack
				z.parent.parent.color = rbRed
				pt.rotateRight(z.parent.parent)
			}
		} else {
			y := z.parent.parent.left
			if y.color == rbRed {
				z.parent.color = rbBlack
				y.color = rbBlack
				z.parent.parent.color = rbRed
				z = z.parent.parent
			} else {
				if z == z.parent.left {
					z = z.parent
					pt.rotateRight(z)
				}
				z.parent.color = rbBlack
				z.parent.parent.color = rbRed
				pt.rotateLeft(z.parent.parent)
			}
		}
	}
	pt.root.color = rbBlack
}

func (pt *PieceTable) transplant(u, v *rbNode) {
	if u.parent == pt.sentinel {
		pt.root = v
	} else if u == u.parent.left {
		u.parent.left = v
	} else {
		u.parent.right = v
	}
	v.parent = u.parent
}

func (pt *PieceTable) deleteNode(z *rbNode) {
	// First subtract z's piece from every ancestor whose left subtree contains z.
	pt.propagateDelta(z, -z.piece.length, -z.piece.lfCount)

	var x *rbNode
	y := z
	yOrigColor := y.color

	if z.left == pt.sentinel {
		x = z.right
		pt.transplant(z, z.right)
	} else if z.right == pt.sentinel {
		x = z.left
		pt.transplant(z, z.left)
	} else {
		y = pt.leftmost(z.right)
		yOrigColor = y.color
		x = y.right

		// Remove y's piece contribution from ancestors between y and z before moving y into z's spot.
		for cur := y; cur != z; cur = cur.parent {
			if cur == cur.parent.left {
				cur.parent.leftBytes -= y.piece.length
				cur.parent.leftLF -= y.piece.lfCount
			}
		}

		if y.parent == z {
			x.parent = y
		} else {
			pt.transplant(y, y.right)
			y.right = z.right
			y.right.parent = y
		}
		pt.transplant(z, y)
		y.left = z.left
		y.left.parent = y
		y.leftBytes = z.leftBytes
		y.leftLF = z.leftLF
		y.color = z.color
	}

	if yOrigColor == rbBlack {
		pt.deleteFixup(x)
	}
	pt.sentinel.parent = pt.sentinel
	pt.sentinel.left = pt.sentinel
	pt.sentinel.right = pt.sentinel
}

func (pt *PieceTable) deleteFixup(x *rbNode) {
	for x != pt.root && x.color == rbBlack {
		if x == x.parent.left {
			w := x.parent.right
			if w.color == rbRed {
				w.color = rbBlack
				x.parent.color = rbRed
				pt.rotateLeft(x.parent)
				w = x.parent.right
			}
			if w.left.color == rbBlack && w.right.color == rbBlack {
				w.color = rbRed
				x = x.parent
			} else {
				if w.right.color == rbBlack {
					w.left.color = rbBlack
					w.color = rbRed
					pt.rotateRight(w)
					w = x.parent.right
				}
				w.color = x.parent.color
				x.parent.color = rbBlack
				w.right.color = rbBlack
				pt.rotateLeft(x.parent)
				x = pt.root
			}
		} else {
			w := x.parent.left
			if w.color == rbRed {
				w.color = rbBlack
				x.parent.color = rbRed
				pt.rotateRight(x.parent)
				w = x.parent.left
			}
			if w.right.color == rbBlack && w.left.color == rbBlack {
				w.color = rbRed
				x = x.parent
			} else {
				if w.left.color == rbBlack {
					w.right.color = rbBlack
					w.color = rbRed
					pt.rotateLeft(w)
					w = x.parent.left
				}
				w.color = x.parent.color
				x.parent.color = rbBlack
				w.left.color = rbBlack
				pt.rotateRight(x.parent)
				x = pt.root
			}
		}
	}
	x.color = rbBlack
}
