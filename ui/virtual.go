package ui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// VirtualListProps configures an O(viewport) virtualized list capable of 1,000,000+ rows at 60fps.
// Supports both uniform fixed-height rows (RowHeight) and O(log N) variable-height rows
// via RowHeightAt or automatic post-layout measurement (VariableHeight).
type VirtualListProps struct {
	ItemCount int
	// ItemKey optionally names the item at index: unique among the items, and the same for as
	// long as the item exists. With it the list follows items rather than indexes when items are
	// inserted, removed or reordered: the row at the top of the viewport (and the offset into it)
	// stays where it is on screen, also when the list is scrolled to its start; each row node
	// (and any state inside it) stays with its item; and in VariableHeight mode measured heights
	// are remembered per key and applied wherever the item is now, so no row is laid out with
	// another item's height. Up to 4096 heights are remembered; past that the least recently
	// shown half is forgotten. A render costs O(rendered rows) key lookups, plus O(remembered
	// heights) when ItemCount changes or the top row's item does. Selected, OnSelect and
	// OnActivate remain indexes.
	ItemKey        func(index int) string
	RowHeight      int                 // Default / estimated height per row in cells (default 1)
	RowHeightAt    func(index int) int // Optional variable row height callback (O(log N) Fenwick tree)
	VariableHeight bool                // Measure dynamic row heights automatically via OnLayout
	HeightVersion  int                 // Bump to rebuild cached heights when RowHeightAt values change
	Overscan       int                 // Extra rows rendered outside viewport in variable-height mode (default 2)
	Selected       int
	FocusID        string
	AutoFocus      bool
	ShowScroll     bool
	TestID         string
	Style          style.Style
	RenderRow      func(index int, selected bool) matrix.Node
	OnSelect       func(index int)
	OnActivate     func(index int)
}

// VirtualList renders only the visible slice of items + scrollbar, achieving O(viewport) performance
// for both fixed-height and variable-height lists.
func VirtualList(props VirtualListProps) matrix.Node {
	return matrix.FC(virtualListComponent, props)
}

type vlTreeCache struct {
	tree    *heightTree
	count   int
	estH    int
	version int
	hasFn   bool
	keyed   bool
}

// vlKeyedMaxHeights is how many measured heights a keyed VariableHeight VirtualList remembers.
// A render that finds more forgets the least recently shown ones down to half of that (the
// policy of the renderer's tint cache), and the rows they were applied to go back to the height
// estimate until they are shown and measured again.
const vlKeyedMaxHeights = 4096

// vlKeyed is the state of a VirtualList or VirtualTable whose rows are named (ItemKey, RowKey).
type vlKeyed struct {
	// The keys of the rows the last render built (indexes winStart, winStart+1, ...) and the
	// row count it saw: the next render finds where those rows went by their keys.
	winKeys   []string
	winStart  int
	count     int
	maxScroll int // the largest scroll offset the last render allowed

	// VariableHeight lists only. heights remembers measured heights by key; slots lists, by row,
	// the entries whose height is applied to a row of the height tree: a row none of them is
	// applied to is at the estimate.
	heights map[string]*vlHeight
	slots   []*vlHeight
	frame   uint64 // render counter, for recency
	gen     uint64 // bumped when rows change index: measurements made for older renders are dropped

	moves       []vlMove // scratch for relocate
	undoSeq     uint64
	undoBuf     vlUndo
	pendingUndo *vlUndo // rollback log while an uncommitted render mutated htree/slots/heights
}

// vlHeight is a remembered row height.
type vlHeight struct {
	key     string
	h       int    // measured height in cells
	idx     int    // height-tree row the height is applied to, or -1
	seen    uint64 // last render that showed the row
	undoSeq uint64 // render pass that last logged this entry in vlUndo
}

type vlHeightChange struct {
	idx   int
	prevH int
}

type vlEntryUndo struct {
	e        *vlHeight
	prevIdx  int
	prevSeen uint64
}

// vlUndo logs in-place render mutations on htree, slots and heights so an aborted or preempted
// render can roll them back in O(touched) without cloning a million-row heightTree.
type vlUndo struct {
	tree          *heightTree
	seq           uint64
	prevN         int
	newN          int
	prevEst       int
	resized       bool
	slotsSaved    bool
	hasSparseSnap bool
	prevTreeN     int
	prevSparse    []sparseEntry
	preSets       []vlHeightChange
	postSets      []vlHeightChange
	entries       []vlEntryUndo
	deleted       []*vlHeight
	prevSlots     []*vlHeight
}

func (u *vlUndo) clear() {
	u.tree = nil
	u.prevN = 0
	u.newN = 0
	u.prevEst = 0
	u.resized = false
	u.slotsSaved = false
	u.hasSparseSnap = false
	u.prevTreeN = 0
	u.prevSparse = u.prevSparse[:0]
	clear(u.entries)
	u.entries = u.entries[:0]
	clear(u.deleted)
	u.deleted = u.deleted[:0]
	clear(u.prevSlots)
	u.prevSlots = u.prevSlots[:0]
	u.preSets = u.preSets[:0]
	u.postSets = u.postSets[:0]
}

func (u *vlUndo) hasChanges() bool {
	return u.resized || u.slotsSaved || u.hasSparseSnap || len(u.preSets) > 0 || len(u.postSets) > 0 || len(u.entries) > 0 || len(u.deleted) > 0
}

// captureSparse snapshots t.sparse before any heightTree mutations when t is in sparse mode
// and no individual preSets/postSets/resize entries have been recorded yet.
func (u *vlUndo) captureSparse(t *heightTree) bool {
	if u == nil || t == nil || t.isLazy() {
		return false
	}
	if u.hasSparseSnap {
		return true
	}
	if u.resized || len(u.preSets) > 0 || len(u.postSets) > 0 {
		return false
	}
	u.hasSparseSnap = true
	u.prevTreeN = t.n
	u.prevSparse = append(u.prevSparse[:0], t.sparse...)
	return true
}

func (u *vlUndo) saveSlots(slots []*vlHeight) {
	if u == nil || u.slotsSaved {
		return
	}
	u.slotsSaved = true
	u.prevSlots = append(u.prevSlots[:0], slots...)
}

func (u *vlUndo) recordEntry(e *vlHeight) {
	if u == nil || e == nil || e.undoSeq == u.seq {
		return
	}
	e.undoSeq = u.seq
	u.entries = append(u.entries, vlEntryUndo{e: e, prevIdx: e.idx, prevSeen: e.seen})
}

func (u *vlUndo) recordDelete(e *vlHeight) {
	if u == nil || e == nil {
		return
	}
	u.deleted = append(u.deleted, e)
}

func (u *vlUndo) setHeight(t *heightTree, i, h int, pre bool) bool {
	if u == nil || u.hasSparseSnap {
		return t.setHeight(i, h)
	}
	prevH := t.rowHeight(i)
	if !t.setHeight(i, h) {
		return false
	}
	if pre {
		u.preSets = append(u.preSets, vlHeightChange{idx: i, prevH: prevH})
	} else {
		u.postSets = append(u.postSets, vlHeightChange{idx: i, prevH: prevH})
	}
	return true
}

func (u *vlUndo) resize(t *heightTree, n, est int) {
	targetN := max(0, n)
	if u != nil && !u.hasSparseSnap && t != nil && t.n != targetN {
		if targetN < t.n && u.captureSparse(t) {
			t.resize(n, est)
			return
		}
		if !u.resized {
			u.resized = true
			u.prevN = t.n
			u.newN = targetN
			u.prevEst = est
		}
	}
	t.resize(n, est)
}

type vlMove struct {
	e        *vlHeight
	from, to int
}

func newVLKeyed() *vlKeyed {
	return &vlKeyed{heights: map[string]*vlHeight{}}
}

func (k *vlKeyed) beginUndo(t *heightTree) *vlUndo {
	k.undoSeq++
	if k.undoSeq == 0 {
		k.undoSeq = 1
		for _, e := range k.heights {
			e.undoSeq = 0
		}
	}
	u := &k.undoBuf
	u.clear()
	u.tree = t
	u.seq = k.undoSeq
	return u
}

func (k *vlKeyed) rollback() {
	u := k.pendingUndo
	if u == nil {
		return
	}
	t := u.tree
	if t != nil {
		if u.hasSparseSnap {
			t.restoreSparse(u.prevTreeN, u.prevSparse)
		} else {
			for i := len(u.postSets) - 1; i >= 0; i-- {
				c := u.postSets[i]
				t.setHeight(c.idx, c.prevH)
			}
			if u.resized {
				t.resize(u.prevN, u.prevEst)
			}
			for i := len(u.preSets) - 1; i >= 0; i-- {
				c := u.preSets[i]
				t.setHeight(c.idx, c.prevH)
			}
		}
	}
	for _, e := range u.deleted {
		k.heights[e.key] = e
	}
	for _, eu := range u.entries {
		eu.e.idx = eu.prevIdx
		eu.e.seen = eu.prevSeen
	}
	if u.slotsSaved {
		k.slots = append(k.slots[:0], u.prevSlots...)
	}
	u.clear()
	k.pendingUndo = nil
}

type vlTreeResizeUndo struct {
	tree    *heightTree
	prevN   int
	newN    int
	prevEst int
	tail    []sparseEntry
}

func newVLTreeResizeUndo(t *heightTree, newN, prevEst int) *vlTreeResizeUndo {
	u := &vlTreeResizeUndo{
		tree:    t,
		prevN:   t.n,
		newN:    newN,
		prevEst: prevEst,
	}
	if newN < t.n && !t.isLazy() {
		cut, _ := t.sparseSearch(newN)
		if cut < len(t.sparse) {
			u.tail = slices.Clone(t.sparse[cut:])
		}
	}
	return u
}

func (u *vlTreeResizeUndo) rollback() {
	if u == nil || u.tree == nil {
		return
	}
	t := u.tree
	if u.prevN < u.newN {
		t.resize(u.prevN, u.prevEst)
	} else if u.prevN > u.newN {
		if t.isLazy() {
			t.n = u.prevN
			return
		}
		t.n = u.prevN
		if len(u.tail) > 0 {
			t.sparse = append(t.sparse, u.tail...)
			t.prefixDirty = true
			t.ensurePrefix()
		}
	}
}

func vlByRow(a, b *vlHeight) int { return cmp.Compare(a.idx, b.idx) }

// slotOf returns the position in slots of the entry applied to row i, and whether there is one
// (else the position it would take).
func (k *vlKeyed) slotOf(i int) (int, bool) {
	lo, hi := 0, len(k.slots)
	for lo < hi {
		if m := int(uint(lo+hi) >> 1); k.slots[m].idx < i {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo, lo < len(k.slots) && k.slots[lo].idx == i
}

// vlShifts returns the index shifts to try, in this order, when looking for where an item went:
// first, the change in item count d, and no shift, without repeats.
func vlShifts(first, d int) []int {
	shifts := []int{first}
	if d != first {
		shifts = append(shifts, d)
	}
	if first != 0 && d != 0 {
		shifts = append(shifts, 0)
	}
	return shifts
}

// vlKeyIs reports whether index i of n items is the item named key.
func vlKeyIs(keyAt func(int) string, n, i int, key string) bool {
	return i >= 0 && i < n && keyAt(i) == key
}

// vlLocate returns the index the item named key, which was at index was, is at now (of n items),
// trying was shifted by each of shifts, or -1 if it is at none of them.
func vlLocate(keyAt func(int) string, n int, key string, was int, shifts []int) int {
	for _, s := range shifts {
		if vlKeyIs(keyAt, n, was+s, key) {
			return was + s
		}
	}
	return -1
}

// anchor finds a row of the previous render among the n items there are now, to keep it where
// it was on screen: the row that was at the top of the viewport (index top) if it is where a
// uniform shift by the change in item count, or no shift, puts it, or within one rendered window
// of rows of either together with the row after it; otherwise (it was removed, or moved on its
// own) the nearest row of the previous render below, then above, it that is where a uniform
// shift puts it. It returns the row's previous and current index.
func (k *vlKeyed) anchor(keyAt func(int) string, n, top int) (was, now int, ok bool) {
	end := k.winStart + len(k.winKeys)
	if top < k.winStart || top >= end {
		return 0, 0, false
	}
	d := n - k.count
	shifts := vlShifts(d, d)
	key := k.winKeys[top-k.winStart]
	if i := vlLocate(keyAt, n, key, top, shifts); i >= 0 {
		return top, i, true
	}
search:
	for r := 1; r <= len(k.winKeys); r++ {
		for _, i := range [4]int{top + d - r, top + d + r, top - r, top + r} {
			if !vlKeyIs(keyAt, n, i, key) {
				continue
			}
			if top+1 == end || vlKeyIs(keyAt, n, i+1, k.winKeys[top+1-k.winStart]) {
				return top, i, true
			}
			break search // it moved without the row below it
		}
	}
	for c := top + 1; c < end; c++ {
		if i := vlLocate(keyAt, n, k.winKeys[c-k.winStart], c, shifts); i >= 0 {
			return c, i, true
		}
	}
	for c := top - 1; c >= k.winStart; c-- {
		if i := vlLocate(keyAt, n, k.winKeys[c-k.winStart], c, shifts); i >= 0 {
			return c, i, true
		}
	}
	return 0, 0, false
}

// relocate moves every remembered height that is applied to a row of t to the index its item
// is at now (looked for at its previous index shifted by each of shifts, in order), puts the
// rows whose item is not found back to the estimate, and resizes t to n rows. It costs
// O(remembered) key lookups and one O(log N) tree update per row whose height changes.
func (k *vlKeyed) relocate(t *heightTree, keyAt func(int) string, n, est int, shifts []int) {
	k.relocateAt(t, keyAt, n, est, shifts, nil)
	k.gen++
}

func (k *vlKeyed) relocateAt(t *heightTree, keyAt func(int) string, n, est int, shifts []int, u *vlUndo) {
	moves := k.moves[:0]
	for _, e := range k.slots {
		if to := vlLocate(keyAt, n, e.key, e.idx, shifts); to != e.idx {
			u.recordEntry(e)
			moves = append(moves, vlMove{e: e, from: e.idx, to: to})
			e.idx = to
		}
	}
	if len(moves) > 0 {
		u.saveSlots(k.slots)
		k.slots = slices.DeleteFunc(k.slots, func(e *vlHeight) bool { return e.idx < 0 })
		if !slices.IsSortedFunc(k.slots, vlByRow) { // items were reordered, not only shifted
			slices.SortFunc(k.slots, vlByRow)
		}
		if t != nil && !t.isLazy() && u.captureSparse(t) {
			t.syncSparse(n, k.slots)
			clear(moves)
			k.moves = moves[:0]
			return
		}
		// A row left by its height takes the height that moved in, if any, else the estimate;
		// rows past the new end are dropped by resize, rows past the old end are added by it.
		// moves are in row order (slots was), so one pass over slots finds what moved in.
		j := 0
		for _, m := range moves {
			if m.from >= n {
				break
			}
			for j < len(k.slots) && k.slots[j].idx < m.from {
				j++
			}
			h := est
			if j < len(k.slots) && k.slots[j].idx == m.from {
				h = k.slots[j].h
			}
			u.setHeight(t, m.from, h, true)
		}
	}
	u.resize(t, n, est)
	for _, m := range moves {
		if m.to >= 0 {
			u.setHeight(t, m.to, m.e.h, false)
		}
	}
	clear(moves)
	k.moves = moves[:0]
}

// place applies e's height to row i of t, taking it off the row it was applied to before and
// taking row i from the entry that held it. It reports whether a row height changed.
func (k *vlKeyed) place(t *heightTree, e *vlHeight, i, est int) bool {
	return k.placeAt(t, e, i, est, nil)
}

func (k *vlKeyed) placeAt(t *heightTree, e *vlHeight, i, est int, u *vlUndo) bool {
	changed := false
	if e.idx != i {
		u.saveSlots(k.slots)
		u.recordEntry(e)
		if p, ok := k.slotOf(e.idx); ok && k.slots[p] == e {
			k.slots = slices.Delete(k.slots, p, p+1)
			changed = u.setHeight(t, e.idx, est, false)
		}
		if p, ok := k.slotOf(i); ok {
			u.recordEntry(k.slots[p])
			k.slots[p].idx = -1
			k.slots[p] = e
		} else {
			k.slots = slices.Insert(k.slots, p, e)
		}
		e.idx = i
	}
	return u.setHeight(t, i, e.h, false) || changed
}

// measured remembers that the row at index i, the item named key, was laid out h cells tall
// and applies that height to t. It reports whether a row height changed.
func (k *vlKeyed) measured(t *heightTree, key string, i, h, est int) bool {
	e := k.heights[key]
	if e == nil {
		e = &vlHeight{key: key, idx: -1}
		k.heights[key] = e
	}
	e.h, e.seen = h, k.frame
	return k.place(t, e, i, est)
}

// applyWindow gives rows [start, end) of t the heights remembered for their items and marks
// them shown; a row whose remembered height belongs to an item that is no longer there goes
// back to the estimate. Only the first of several rows with the same key gets its height. It
// reports whether a row height changed.
func (k *vlKeyed) applyWindow(t *heightTree, keyAt func(int) string, start, end, est int) bool {
	return k.applyWindowAt(t, keyAt, start, end, est, k.frame, nil)
}

func (k *vlKeyed) applyWindowAt(t *heightTree, keyAt func(int) string, start, end, est int, frame uint64, u *vlUndo) bool {
	changed := false
	for i := start; i < end; i++ {
		if e := k.heights[keyAt(i)]; e != nil {
			if e.seen == frame && e.idx >= start && e.idx < i {
				continue // a duplicate key: this render already placed the height above
			}
			u.recordEntry(e)
			e.seen = frame
			changed = k.placeAt(t, e, i, est, u) || changed
		} else if p, ok := k.slotOf(i); ok {
			u.saveSlots(k.slots)
			u.recordEntry(k.slots[p])
			k.slots[p].idx = -1
			k.slots = slices.Delete(k.slots, p, p+1)
			changed = u.setHeight(t, i, est, false) || changed
		}
	}
	return changed
}

// evict forgets the least recently shown remembered heights once there are more than
// vlKeyedMaxHeights, down to half of that, and puts the rows they were applied to back to the
// estimate. Heights of rows shown by the current render are kept. It reports whether a row
// height changed.
func (k *vlKeyed) evict(t *heightTree, est int) bool {
	return k.evictAt(t, est, k.frame, nil)
}

func (k *vlKeyed) evictAt(t *heightTree, est int, frame uint64, u *vlUndo) bool {
	if len(k.heights) <= vlKeyedMaxHeights {
		return false
	}
	old := make([]*vlHeight, 0, len(k.heights))
	for _, e := range k.heights {
		if e.seen != frame {
			old = append(old, e)
		}
	}
	slices.SortFunc(old, func(a, b *vlHeight) int { return cmp.Compare(a.seen, b.seen) })
	changed := false
	savedSlots := false
	for _, e := range old[:max(0, min(len(old), len(k.heights)-vlKeyedMaxHeights/2))] {
		if !savedSlots && e.idx >= 0 {
			u.saveSlots(k.slots)
			u.captureSparse(t)
			savedSlots = true
		}
		u.recordEntry(e)
		if e.idx >= 0 {
			changed = u.setHeight(t, e.idx, est, false) || changed
			e.idx = -1
		}
		u.recordDelete(e)
		delete(k.heights, e.key)
	}
	if savedSlots {
		k.slots = slices.DeleteFunc(k.slots, func(e *vlHeight) bool { return e.idx < 0 })
	}
	return changed
}

// reset forgets every remembered height (the height tree was rebuilt at the estimate).
func (k *vlKeyed) reset() {
	clear(k.heights)
	clear(k.slots)
	k.slots = k.slots[:0]
	k.gen++
}

// vlFollow is how the rows of a keyed list or table moved since its previous render, and the
// row its viewport stays anchored on.
type vlFollow struct {
	moved  bool // rows changed index: the row count changed, or the top row is another one
	anchor bool // the viewport is anchored on the row at index now
	exact  bool // the anchor is a row of the previous render (else only its index)
	now    int  // the anchor row's index now
	inner  int  // offset of the viewport top from the anchor row's top
	shift  int  // how far the anchor row moved
	count  int  // change in the row count
}

// follow works out how the rows moved since the previous render: there are n rows now, named by
// keyAt, and scroll is the scroll offset (as far as the last render allowed it). With fixed row
// heights the offset counts rows; otherwise it counts cells of old, the previous render's height
// tree.
func (k *vlKeyed) follow(keyAt func(int) string, n, scroll int, fixed bool, old *heightTree) vlFollow {
	f := vlFollow{count: n - k.count}
	top, prevScroll := -1, max(0, min(scroll, k.maxScroll))
	var offsetBefore func(int) int
	switch {
	case fixed:
		top = prevScroll
		offsetBefore = func(i int) int { return i }
	case old != nil && old.n == k.count:
		top, _ = old.indexAtOffset(prevScroll)
		offsetBefore = old.offsetOf
	}
	f.moved = n != k.count
	if win := top - k.winStart; !f.moved && win >= 0 && win < len(k.winKeys) {
		f.moved = keyAt(top) != k.winKeys[win]
	}
	if !f.moved || offsetBefore == nil || n == 0 {
		return f
	}
	was, now, ok := k.anchor(keyAt, n, top)
	if ok {
		f.shift = now - was
	} else {
		was, now = top, min(top, n-1) // none of the previous rows is found: keep the top index
	}
	f.anchor, f.exact, f.now = true, ok, now
	f.inner = prevScroll - offsetBefore(was)
	return f
}

// shifts returns the index shifts to try, in order, when looking for where a row went.
func (f vlFollow) shifts() []int { return vlShifts(f.shift, f.count) }

// scroll returns the scroll offset that keeps the anchor row where it was on screen: in rows
// with fixed row heights (t nil), else in cells of t.
func (f vlFollow) scroll(t *heightTree) int {
	if t == nil {
		return f.now + f.inner
	}
	inner := f.inner
	if !f.exact {
		inner = min(inner, t.rowHeight(f.now)-1) // another row is there now
	}
	return t.offsetOf(f.now) + inner
}

// remap returns the index now of the row the previous render built at index row, or -1 if it
// did not build it or the row is not found where it could have gone.
func (k *vlKeyed) remap(keyAt func(int) string, n, row int, f vlFollow) int {
	if win := row - k.winStart; win >= 0 && win < len(k.winKeys) {
		return vlLocate(keyAt, n, k.winKeys[win], row, f.shifts())
	}
	return -1
}

// find returns the index of the row named key among the n rows there are now: where the row at
// index hint in the previous render could have gone, else wherever it is (O(n)); -1 if there is
// no such row.
func (k *vlKeyed) find(keyAt func(int) string, n int, key string, hint int, f vlFollow) int {
	if i := vlLocate(keyAt, n, key, hint, f.shifts()); i >= 0 {
		return i
	}
	for i := 0; i < n; i++ {
		if keyAt(i) == key {
			return i
		}
	}
	return -1
}

// vlRowKey records that the render builds the row named key next into winKeys and returns
// the key for its node, or "" if an earlier row of this render already used the same key.
func vlRowKey(used map[string]bool, winKeys *[]string, key string) string {
	*winKeys = append(*winKeys, key)
	if used[key] {
		return ""
	}
	used[key] = true
	return "k:" + key
}

// vlKeep is what a VirtualList or VirtualTable keeps across renders for named rows (one hook).
type vlKeep struct {
	shift       int               // scroll correction made while rendering, added to the scroll state
	keyed       *vlKeyed          // state of the named rows; nil without ItemKey / RowKey
	editRow     int               // VirtualTable: index of the edited row in the last render (keyed tables)
	unkeyedUndo *vlTreeResizeUndo // rollback log if an unkeyed autoMeasured render resized htree before commit
}

// keyedState returns the keyed state to use: k (or a new one) when the rows are named, else nil.
func keyedState(k *vlKeyed, hasKey bool) *vlKeyed {
	switch {
	case !hasKey:
		return nil
	case k == nil:
		return newVLKeyed()
	}
	return k
}

// runtimeNow returns the Now of the runtime Clock (a FakeClock in headless tests), else time.Now.
func runtimeNow(c *matrix.Ctx) func() time.Time {
	if svc := c.Services(); svc != nil {
		if clk := svc.Clock(); clk != nil {
			return clk.Now
		}
	}
	return time.Now
}

// letterKey reports whether ev is the letter r typed on its own (Shift apart, which some
// terminals report with an upper-case letter). With Ctrl, Alt or Super it is another key, which
// a widget's single-letter shortcuts must not take from the application's key bindings.
func letterKey(ev *matrix.SyntheticKeyEvent, r rune) bool {
	return ev.Key == term.KeyRune && ev.Rune == r && ev.Mod&^term.ModShift == 0
}

// vlWindow returns the rows [start, end) a variable-height list renders at scroll offset scroll:
// the rows that intersect the viewport plus overscan rows on either side.
func vlWindow(t *heightTree, scroll, viewH, overscan int) (start, end int) {
	if t.n == 0 {
		return 0, 0
	}
	first, _ := t.indexAtOffset(scroll)
	last, _ := t.indexAtOffset(scroll + viewH - 1)
	return max(0, first-overscan), min(t.n, last+1+overscan)
}

func virtualListComponent(c *matrix.Ctx, p VirtualListProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID, AutoFocus: p.AutoFocus})
	// Row index in fixed mode; cell Y offset in variable mode. Always updated functionally so
	// several wheel notches (or measurement adjustments) in one burst all apply. The offset shown
	// is the state plus keep.shift: the corrections a keyed list makes while rendering, to keep
	// its top row in place when items move, live there (they stay 0 for a list without ItemKey).
	// Relative updates therefore apply on top of every correction whatever order they are
	// processed in; an absolute update subtracts the correction its render saw.
	scrollState, setScrollPos := matrix.UseStateFunc(c, 0)
	keep := matrix.UseRef(c, vlKeep{})
	prevSelectedRef := matrix.UseRef(c, p.Selected)
	mountRevealedRef := matrix.UseRef(c, false) // the selection the list mounted with has been revealed
	_, setMeasureVer := matrix.UseStateFunc(c, 0)
	// Auto-measured mode bookkeeping: the first visible row of the previous render (rows above
	// it that change height shift the scroll offset so visible content stays put) and the row
	// that keyboard/selection navigation asked to keep fully visible while rows get measured.
	anchorRef := matrix.UseRef(c, 0)
	revealRef := matrix.UseRef(c, -1)

	// VirtualList only depends on viewport height; ignore horizontal-only resizes (e.g. SplitPane drags)
	// so dragging a sidebar divider never triggers a redundant full-tree re-render!
	measuredH, setMeasuredH := matrix.UseState(c, 0)
	measuredHRef := matrix.UseRef(c, 0)
	onMeasure := func(r term.Rect) {
		if r.H != measuredHRef.Current {
			measuredHRef.Current = r.H
			setMeasuredH(r.H)
		}
	}

	rowH := p.RowHeight
	if rowH <= 0 {
		rowH = 1
	}
	insetH := p.Style.BorderInsets().Vertical() + p.Style.Padding.Vertical()
	viewH := max(1, measuredH-insetH)

	isVariable := p.RowHeightAt != nil || p.VariableHeight
	autoMeasured := isVariable && p.RowHeightAt == nil
	treeCacheRef := matrix.UseRef(c, vlTreeCache{})

	// Roll back any in-place mutations from a previously aborted/preempted render before reading
	// committed keyed/tree state.
	if keep.Current.keyed != nil && keep.Current.keyed.pendingUndo != nil {
		keep.Current.keyed.rollback()
	}
	if keep.Current.unkeyedUndo != nil {
		keep.Current.unkeyedUndo.rollback()
		keep.Current.unkeyedUndo = nil
	}

	committedShift := keep.Current.shift
	committedKeyed := keep.Current.keyed
	committedTreeCache := treeCacheRef.Current
	scrollPos := scrollState + committedShift
	nextKeyed := keyedState(committedKeyed, p.ItemKey != nil)
	// Rows measured during this render's layout compare against the previous render's top row.
	layoutAnchor := anchorRef.Current
	nextAnchor := anchorRef.Current
	nextReveal := revealRef.Current

	// A keyed list first works out whether the items changed index since the previous render
	// and, if so, where the row that was at the top went: that decides the scroll offset below.
	var moved vlFollow
	var nextFrame, nextGen uint64
	if nextKeyed != nil {
		nextFrame = nextKeyed.frame + 1
		nextGen = nextKeyed.gen
		moved = nextKeyed.follow(p.ItemKey, p.ItemCount, scrollPos, !isVariable, committedTreeCache.tree)
	}

	var htree *heightTree
	var nextTreeCache vlTreeCache
	var nextGenBump bool
	var resetHeights bool
	var renderUndo *vlUndo
	htree, nextTreeCache, resetHeights, nextGenBump, renderUndo = vlPrepareTree(
		&keep.Current,
		committedTreeCache,
		p.ItemCount,
		rowH,
		p.HeightVersion,
		p.RowHeightAt,
		p.ItemKey,
		isVariable,
		autoMeasured,
		nextKeyed,
		moved,
	)
	if nextGenBump {
		nextGen++
	}

	overscan := p.Overscan
	if overscan <= 0 {
		overscan = 2
	}
	if moved.moved {
		// Keep the anchor row where it was on screen, and a pending reveal on its item.
		switch {
		case moved.anchor && isVariable:
			scrollPos = moved.scroll(htree)
			layoutAnchor = moved.now
		case moved.anchor:
			scrollPos = moved.scroll(nil)
		case isVariable: // nothing to anchor on
			layoutAnchor, _ = htree.indexAtOffset(scrollPos)
		}
		if nextReveal >= 0 {
			nextReveal = nextKeyed.remap(p.ItemKey, p.ItemCount, nextReveal, moved)
		}
	}
	if nextKeyed != nil && autoMeasured && p.ItemCount > 0 {
		scrollPos, renderUndo = vlApplyAutoMeasuredWindow(
			htree, nextKeyed, p.ItemKey, p.ItemCount, rowH, viewH, overscan,
			nextFrame, resetHeights, renderUndo, layoutAnchor, scrollPos, nextReveal,
		)
	}
	if nextKeyed != nil && renderUndo != nil && renderUndo.hasChanges() {
		nextKeyed.pendingUndo = renderUndo
	}

	// Fixed-height fast path vs variable-height Fenwick path.
	var maxScroll int
	var scrollVisible int
	var scrollTotal int
	if !isVariable {
		visibleCount := max(1, viewH/rowH)
		maxScroll = max(0, p.ItemCount-visibleCount)
		scrollVisible = visibleCount
		scrollTotal = p.ItemCount
	} else {
		totalH := htree.totalHeight()
		maxScroll = max(0, totalH-viewH)
		scrollVisible = viewH
		scrollTotal = totalH
	}

	if scrollPos > maxScroll {
		scrollPos = maxScroll
	}
	if scrollPos < 0 {
		scrollPos = 0
	}

	nextShift := committedShift
	if nextKeyed != nil {
		nextShift = scrollPos - scrollState
	}
	shift := nextShift

	var nextWinKeys []string
	var nextWinStart, nextCount, nextMaxScroll int

	committed := false
	commitRender := func() {
		if committed {
			return
		}
		committed = true
		keep.Current.shift = nextShift
		keep.Current.keyed = nextKeyed
		keep.Current.unkeyedUndo = nil
		anchorRef.Current = nextAnchor
		revealRef.Current = nextReveal
		treeCacheRef.Current = nextTreeCache
		if nextKeyed != nil {
			if resetHeights {
				nextKeyed.reset()
			}
			nextKeyed.pendingUndo = nil
			nextKeyed.undoBuf.clear()
			nextKeyed.frame = nextFrame
			nextKeyed.gen = nextGen
			nextKeyed.winKeys = nextWinKeys
			nextKeyed.winStart = nextWinStart
			nextKeyed.count = nextCount
			nextKeyed.maxScroll = nextMaxScroll
		}
	}

	scrollForIndex := func(idx int, curScroll int) int {
		if p.ItemCount <= 0 {
			return 0
		}
		idx = max(0, min(p.ItemCount-1, idx))
		if !isVariable {
			visibleCount := max(1, viewH/rowH)
			if idx < curScroll {
				return idx
			}
			if idx >= curScroll+visibleCount {
				return min(maxScroll, idx-visibleCount+1)
			}
			return curScroll
		}
		return revealOffset(htree, idx, curScroll, viewH)
	}

	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		commitRender()
		return nil
	})

	// When Selected jumps externally (e.g. via keymap "g g" or "G"), keep it scrolled into view
	// without fighting independent mouse-wheel scrolling. The selection the list mounts with is
	// revealed the same way, once: when the viewport has been measured, which the first render
	// does not know the height of.
	measured := measuredH > 0
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		mountReveal := measured && !mountRevealedRef.Current
		if measured {
			mountRevealedRef.Current = true
		}
		if p.Selected == prevSelectedRef.Current && !mountReveal {
			return nil
		}
		prevSelectedRef.Current = p.Selected
		if p.Selected < 0 {
			return nil // no selection: nothing to reveal
		}
		if autoMeasured {
			revealRef.Current = p.Selected
		}
		nextScroll := scrollForIndex(p.Selected, scrollPos)
		if nextScroll != scrollPos {
			setScrollPos(func(int) int { return nextScroll - shift })
		}
		return nil
	}, p.Selected, viewH, isVariable, measured)

	// setScrollBy / setScrollTo are user-driven scrolls: they end any pending reveal.
	setScrollBy := func(delta int) {
		revealRef.Current = -1
		setScrollPos(func(prev int) int {
			s := keep.Current.shift
			curMax := vlScrollMaxForStep(htree, prev+s, delta, viewH, maxScroll)
			return max(0, min(curMax, max(0, min(curMax, prev+s))+delta)) - s
		})
	}
	setScrollTo := func(next int) {
		revealRef.Current = -1
		setScrollPos(func(int) int { return next - shift })
	}

	// pageStepRows is how many rows PageUp (dir < 0) or PageDown (dir > 0) move: a viewport's
	// worth of rows in that direction.
	pageStepRows := func(dir int) int {
		if !isVariable {
			return max(1, viewH/rowH)
		}
		if p.ItemCount == 0 {
			return 1
		}
		cur := max(0, min(p.ItemCount-1, p.Selected))
		if dir < 0 {
			prevIdx, _ := htree.indexAtOffset(max(0, htree.offsetOf(cur)-viewH))
			return max(1, cur-prevIdx)
		}
		nextIdx, _ := htree.indexAtOffset(htree.offsetOf(cur) + viewH)
		return max(1, nextIdx-cur)
	}

	moveSelection := func(next int) {
		if p.ItemCount <= 0 {
			return
		}
		next = max(0, min(p.ItemCount-1, next))
		if autoMeasured {
			revealRef.Current = next
		}
		nextScroll := scrollForIndex(next, scrollPos)
		if nextScroll != scrollPos {
			setScrollPos(func(int) int { return nextScroll - shift })
		}
		if p.OnSelect != nil {
			p.OnSelect(next)
		}
	}

	handleKey := func(ev *matrix.SyntheticKeyEvent) {
		switch {
		case ev.Key == term.KeyUp || letterKey(ev, 'k'):
			ev.StopPropagation()
			moveSelection(p.Selected - 1)
		case ev.Key == term.KeyDown || letterKey(ev, 'j'):
			ev.StopPropagation()
			moveSelection(p.Selected + 1)
		case ev.Key == term.KeyPageUp || ev.Matches("ctrl+u"):
			ev.StopPropagation()
			moveSelection(p.Selected - pageStepRows(-1))
		case ev.Key == term.KeyPageDown || ev.Matches("ctrl+d"):
			ev.StopPropagation()
			moveSelection(p.Selected + pageStepRows(1))
		case ev.Key == term.KeyHome:
			ev.StopPropagation()
			moveSelection(0)
		case ev.Key == term.KeyEnd || letterKey(ev, 'G'):
			ev.StopPropagation()
			moveSelection(p.ItemCount - 1)
		case ev.Key == term.KeyEnter:
			ev.StopPropagation()
			// Only a row that exists can be activated (Selected may be stale after rows were removed).
			if p.OnActivate != nil && p.Selected >= 0 && p.Selected < p.ItemCount {
				p.OnActivate(p.Selected)
			}
		}
	}

	var startIdx, endIdx, innerScrollY int
	if !isVariable {
		visibleCount := max(1, viewH/rowH)
		startIdx = scrollPos
		endIdx = min(p.ItemCount, scrollPos+visibleCount)
	} else if p.ItemCount > 0 {
		startIdx, endIdx = vlWindow(htree, scrollPos, viewH, overscan)
		firstRenderedTop := htree.offsetOf(startIdx)
		innerScrollY = max(0, scrollPos-firstRenderedTop)
	}
	if isVariable && p.ItemCount > 0 {
		nextAnchor, _ = htree.indexAtOffset(scrollPos)
	}
	var used map[string]bool
	if nextKeyed != nil {
		nVis := max(0, endIdx-startIdx)
		nextWinKeys = make([]string, 0, nVis)
		used = make(map[string]bool, nVis)
	}
	nextWinStart = startIdx
	nextCount = p.ItemCount
	nextMaxScroll = maxScroll
	rowAnchor := layoutAnchor // rows measured below compare against it

	rows := make([]matrix.Node, 0, max(0, endIdx-startIdx))
	for i := startIdx; i < endIdx; i++ {
		idx := i
		isSel := idx == p.Selected
		var content matrix.Node
		if p.RenderRow != nil {
			content = p.RenderRow(idx, isSel)
		}
		// A keyed row node is keyed by its item, so it (and any state inside it) follows the item.
		// Of several rows with the same key only the first is: the others are keyed by index.
		nodeKey, itemKey := "", ""
		if nextKeyed != nil {
			itemKey = p.ItemKey(idx)
			nodeKey = vlRowKey(used, &nextWinKeys, itemKey)
		}
		ownKey := nodeKey != ""
		if nodeKey == "" {
			nodeKey = fmt.Sprintf("vl-%d", idx)
		}
		rowStyle := style.Style{NoShrink: true}
		var onRowLayout func(term.Rect)
		if !isVariable {
			rowStyle.Height = style.Cells(rowH)
		} else if p.RowHeightAt != nil {
			rowStyle.Height = style.Cells(htree.rowHeight(idx))
		} else {
			// Dynamic auto-measured row height via OnLayout (remembered per item when ownKey).
			rowStyle.Height = style.Auto()
			onRowLayout = vlRowMeasureHandler(
				commitRender, keep, treeCacheRef, revealRef, setScrollPos, setMeasureVer,
				htree, idx, rowH, rowAnchor, viewH, itemKey, ownKey, nextKeyed != nil, nextGen,
			)
		}
		rows = append(rows, matrix.Box(
			matrix.HostProps{
				Style:    rowStyle,
				OnLayout: onRowLayout,
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if p.OnSelect != nil {
							p.OnSelect(idx)
						}
					},
				},
			},
			content,
		).WithKey(nodeKey))
	}

	var scrollbar matrix.Node
	if p.ShowScroll && scrollTotal > scrollVisible {
		scrollbar = Scrollbar(ScrollbarProps{
			Offset:   scrollPos,
			Visible:  scrollVisible,
			Total:    scrollTotal,
			Focused:  focus.Focused,
			OnScroll: setScrollTo,
		})
	}

	st := p.Style
	st.FlexDirection = style.Row
	st.Overflow = style.OverflowHidden
	if focus.Focused && st.Border != style.BorderNone {
		st.BorderColor = th.BorderFocused
	}

	wheelStep := 3
	return matrix.Box(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: true,
			TestID:    p.TestID,
			Style:     st,
			OnLayout:  onMeasure,
			Handlers: matrix.EventHandlers{
				OnKeyDown: handleKey,
				OnWheel: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					switch ev.Action {
					case term.MouseWheelUp:
						setScrollBy(-wheelStep)
					case term.MouseWheelDown:
						setScrollBy(wheelStep)
					}
				},
			},
		},
		matrix.Col(matrix.HostProps{
			ScrollY: innerScrollY,
			Style:   style.Style{FlexGrow: 1, Overflow: style.OverflowHidden},
		}, rows...),
		scrollbar,
	)
}

// revealOffset returns the scroll offset (cells) closest to cur that shows row idx entirely,
// or its top when the row is taller than the viewport.
func revealOffset(t *heightTree, idx, cur, viewH int) int {
	if t == nil || idx < 0 || idx >= t.n {
		maxS := max(0, t.totalHeight()-viewH)
		return max(0, min(maxS, cur))
	}
	top := t.offsetOf(idx)
	h := t.rowHeight(idx)
	maxS := max(0, t.totalHeight()-viewH)
	cur = max(0, min(maxS, cur))
	if top < cur || h >= viewH {
		return min(maxS, top)
	}
	if top+h > cur+viewH {
		return min(maxS, top+h-viewH)
	}
	return cur
}

func vlPrepareTree(
	keep *vlKeep,
	cache vlTreeCache,
	count, rowH, version int,
	heightAt func(int) int,
	keyAt func(int) string,
	isVariable, autoMeasured bool,
	nextKeyed *vlKeyed,
	moved vlFollow,
) (htree *heightTree, nextCache vlTreeCache, resetHeights bool, nextGenBump bool, renderUndo *vlUndo) {
	nextCache = cache
	if !isVariable {
		return nil, nextCache, false, false, nil
	}
	hasFn := heightAt != nil
	isKeyed := nextKeyed != nil
	switch {
	case cache.tree != nil && autoMeasured && !cache.hasFn && cache.estH == rowH && cache.version == version && cache.keyed == isKeyed:
		// Measured heights are real layout results: keep them when rows are appended or
		// removed instead of resetting every row to the estimate. A keyed list moves them
		// to where their items are now.
		htree = cache.tree
		if nextKeyed != nil {
			if moved.moved {
				renderUndo = nextKeyed.beginUndo(htree)
				nextKeyed.relocateAt(htree, keyAt, count, rowH, moved.shifts(), renderUndo)
				nextGenBump = true
			} else if cache.count != count {
				renderUndo = nextKeyed.beginUndo(htree)
				renderUndo.resize(htree, count, rowH)
			}
		} else if cache.count != count {
			targetN := max(0, count)
			if htree.n != targetN {
				keep.unkeyedUndo = newVLTreeResizeUndo(htree, targetN, rowH)
			}
			htree.resize(count, rowH)
		}
		nextCache.count = count
	case cache.tree == nil || cache.count != count || cache.estH != rowH || cache.version != version || cache.hasFn != hasFn || cache.keyed != isKeyed:
		htree = newHeightTree(count, rowH, heightAt)
		nextCache = vlTreeCache{
			tree:    htree,
			count:   count,
			estH:    rowH,
			version: version,
			hasFn:   hasFn,
			keyed:   isKeyed,
		}
		if isKeyed {
			resetHeights = true
			nextGenBump = true
		}
	default:
		htree = cache.tree
		htree.setHeightAt(heightAt)
	}
	return htree, nextCache, resetHeights, nextGenBump, renderUndo
}

func vlApplyAutoMeasuredWindow(
	htree *heightTree,
	nextKeyed *vlKeyed,
	keyAt func(int) string,
	count, rowH, viewH, overscan int,
	nextFrame uint64,
	resetHeights bool,
	renderUndo *vlUndo,
	layoutAnchor, scrollPos, nextReveal int,
) (int, *vlUndo) {
	// Give the rows about to be rendered their remembered heights before they are laid out,
	// keeping the previous top row where it is when rows above it change height, and keep
	// a row the keyboard asked for fully visible.
	anchor := max(0, min(count, layoutAnchor))
	anchorTop := htree.offsetOf(anchor)
	target := func() int {
		s := scrollPos + htree.offsetOf(anchor) - anchorTop
		if nextReveal >= 0 {
			s = revealOffset(htree, nextReveal, s, viewH)
		}
		return s
	}
	if !resetHeights {
		if renderUndo == nil {
			renderUndo = nextKeyed.beginUndo(htree)
		}
		for pass := 0; pass < 4; pass++ {
			start, end := vlWindow(htree, max(0, min(max(0, htree.totalHeight()-viewH), target())), viewH, overscan)
			if !nextKeyed.applyWindowAt(htree, keyAt, start, end, rowH, nextFrame, renderUndo) {
				break
			}
		}
		nextKeyed.evictAt(htree, rowH, nextFrame, renderUndo)
	}
	return target(), renderUndo
}

func vlScrollMaxForStep(htree *heightTree, curScroll, delta, viewH, maxScroll int) int {
	if delta > 0 && htree != nil && htree.isLazy() {
		htree.ensureOffset(max(0, curScroll) + delta + viewH)
		return max(0, htree.totalHeight()-viewH)
	}
	return maxScroll
}

func vlRowMeasureHandler(
	commitRender func(),
	keep *matrix.Ref[vlKeep],
	treeCacheRef *matrix.Ref[vlTreeCache],
	revealRef *matrix.Ref[int],
	setScrollPos func(func(int) int),
	setMeasureVer func(func(int) int),
	rowTree *heightTree,
	idx, rowH, rowAnchor, viewH int,
	itemKey string,
	ownKey, hasKeyed bool,
	gen uint64,
) func(term.Rect) {
	return func(r term.Rect) {
		commitRender()
		k := keep.Current.keyed
		if k != nil && k.pendingUndo != nil {
			k.rollback()
		}
		if keep.Current.unkeyedUndo != nil {
			keep.Current.unkeyedUndo.rollback()
			keep.Current.unkeyedUndo = nil
		}
		tree := treeCacheRef.Current.tree
		if r.H <= 0 || tree == nil || tree != rowTree {
			return
		}
		if hasKeyed && (k == nil || k.gen != gen) {
			return
		}
		if ownKey {
			if k == nil {
				return
			}
			anchor := max(0, min(tree.n, rowAnchor))
			anchorTop := tree.offsetOf(anchor)
			if !k.measured(tree, itemKey, idx, r.H, rowH) {
				return
			}
			if adjust := tree.offsetOf(anchor) - anchorTop; adjust != 0 {
				setScrollPos(func(prev int) int { return prev + adjust })
			}
			setMeasureVer(func(v int) int { return v + 1 })
			return
		}
		delta := r.H - tree.rowHeight(idx)
		if !tree.setHeight(idx, r.H) {
			return
		}
		above := idx < rowAnchor
		reveal := revealRef.Current
		setScrollPos(func(prev int) int {
			if above {
				prev += delta // scroll anchoring: rows above the viewport grew/shrank
			}
			if reveal >= 0 {
				s := keep.Current.shift
				prev = revealOffset(tree, reveal, prev+s, viewH) - s
			}
			return prev
		})
		setMeasureVer(func(v int) int { return v + 1 })
	}
}

// ColumnPin controls whether a VirtualTable column stays pinned to the left or right viewport edge.
type ColumnPin uint8

// ColumnPin constants control horizontal column pinning inside a [VirtualTable].
const (
	PinNone ColumnPin = iota
	PinLeft
	PinRight
)

// Column defines one column in a VirtualTable.
type Column struct {
	Key       string
	Title     string
	Width     style.Dimension // Fixed Cells(n) or Auto/Flex
	FlexGrow  float64
	MinWidth  int // Minimum width in cells when resized (default 4)
	MaxWidth  int // Optional maximum width in cells when resized
	Align     style.TextAlign
	Sortable  bool
	Pin       ColumnPin // PinLeft or PinRight keeps column visible during horizontal scroll
	Resizable bool      // Allow mouse-dragging the right header edge to resize
	Editable  bool      // Allow inline editing of cells in this column
}

// VirtualTableProps configures a high-speed enterprise virtualized data grid.
// Handles 1,000,000+ rows at 60fps with optional variable row heights, mouse-draggable column
// resizing and reordering, pinned left/right columns with horizontal scrolling, and inline cell editing.
type VirtualTableProps struct {
	Columns  []Column
	RowCount int
	// RowKey optionally names the row at index row: unique among the rows, and the same for as
	// long as the row exists. With it the table follows rows rather than indexes when rows are
	// inserted, removed or reordered: the row at the top of the viewport (and the offset into it)
	// stays where it is on screen, also when the table is scrolled to its start; each row node
	// (and any state inside it, such as a cell from RenderCell) stays with its row; and a cell
	// edit in progress stays on its row, wherever the row goes, until the row is removed. A
	// render costs O(rendered rows) key lookups, plus O(RowCount) when the row being edited moved
	// other than with the rows around the viewport (a sort). Selected and the row arguments of
	// the callbacks remain indexes.
	RowKey             func(row int) string
	RowHeight          int               // Default / estimated height per row in cells (default 1)
	RowHeightAt        func(row int) int // Optional variable height per row (default 1 cell)
	VariableHeight     bool              // Measure dynamic row heights automatically via OnLayout
	HeightVersion      int               // Bump to rebuild cached heights when RowHeightAt values change
	Overscan           int               // Extra rows rendered outside viewport in variable-height mode (default 2)
	Selected           int
	SortKey            string
	SortDesc           bool
	FocusID            string
	AutoFocus          bool
	TestID             string
	Zebra              bool
	ResizableColumns   bool // Enable drag-resizing on all columns
	ReorderableColumns bool // Enable drag-reordering on column headers
	Editable           bool // Enable inline cell editing on all columns (Enter/F2/double-click)
	ColumnWidths       map[string]int
	Style              style.Style
	CellValue          func(row int, colKey string) (text string, color style.Color, attrs style.TextAttr)
	RenderCell         func(row int, colKey string, selected bool) matrix.Node // Optional rich cell renderer
	OnSelect           func(row int)
	OnActivate         func(row int)
	OnSort             func(colKey string, desc bool)
	OnColumnResize     func(colKey string, width int)
	OnColumnReorder    func(order []string)
	OnCellEdit         func(row int, colKey string, newValue string)
}

// VirtualTable renders a pinned sortable header + O(viewport) virtualized rows + scrollbar.
// Handles 1,000,000+ rows effortlessly at 60fps.
func VirtualTable(props VirtualTableProps) matrix.Node {
	return matrix.FC(virtualTableComponent, props)
}

type colResizeDrag struct {
	active bool
	colKey string
	startX int
	startW int
	minW   int
	maxW   int
}

type colReorderDrag struct {
	pending  bool
	active   bool
	colKey   string
	pin      ColumnPin
	startX   int
	curX     int
	hoverKey string
}

type cellEditState struct {
	active bool
	row    int    // the edited row's index when the edit started
	key    string // the edited row's RowKey, in a keyed table
	colKey string
	value  string
	cursor int // byte offset of the caret in value (snapped to grapheme-cluster boundaries)
}

type lastCellClick struct {
	nodeKey string
	colKey  string
	at      time.Time
}

func virtualTableComponent(c *matrix.Ctx, p VirtualTableProps) matrix.Node {
	th := matrix.UseTheme(c)
	focus := matrix.UseFocus(c, matrix.FocusOpts{ID: p.FocusID, AutoFocus: p.AutoFocus})
	// Scroll offsets and the active column are updated functionally so several wheel notches or
	// key repeats handled in one input burst all apply. The vertical offset shown is the state
	// plus keep.shift, the corrections a keyed table makes while rendering to keep its top row
	// in place (0 without RowKey), as in VirtualList.
	scrollState, setScrollPosFn := matrix.UseStateFunc(c, 0)
	keep := matrix.UseRef(c, vlKeep{editRow: -1})
	_, setMeasureVer := matrix.UseStateFunc(c, 0)
	anchorRef := matrix.UseRef(c, 0)
	revealRef := matrix.UseRef(c, -1)

	// Roll back any in-place mutations from a previously aborted/preempted render before reading
	// committed keyed/tree state.
	if keep.Current.keyed != nil && keep.Current.keyed.pendingUndo != nil {
		keep.Current.keyed.rollback()
	}
	if keep.Current.unkeyedUndo != nil {
		keep.Current.unkeyedUndo.rollback()
		keep.Current.unkeyedUndo = nil
	}

	committedShift := keep.Current.shift
	committedKeyed := keep.Current.keyed
	scrollPos := scrollState + committedShift
	scrollX, setScrollXFn := matrix.UseStateFunc(c, 0)
	activeColIdx, setActiveColIdxFn := matrix.UseStateFunc(c, 0)
	setScrollX := func(v int) { setScrollXFn(func(int) int { return v }) }
	setActiveColIdx := func(v int) { setActiveColIdxFn(func(int) int { return v }) }
	prevSelRef := matrix.UseRef(c, p.Selected)
	mountRevealedRef := matrix.UseRef(c, false) // the selection the table mounted with has been revealed

	measuredSize, setMeasuredSize := matrix.UseState(c, term.Rect{})
	measuredRef := matrix.UseRef(c, term.Rect{})
	onMeasure := func(r term.Rect) {
		if r.W != measuredRef.Current.W || r.H != measuredRef.Current.H {
			measuredRef.Current = r
			setMeasuredSize(r)
		}
	}

	// Internal uncontrolled column width overrides & column order.
	localWidths, setLocalWidths := matrix.UseState(c, map[string]int{})
	localOrder, setLocalOrder := matrix.UseState(c, []string(nil))
	resizeDrag, setResizeDrag := matrix.UseState(c, colResizeDrag{})
	reorderDrag, setReorderDrag := matrix.UseState(c, colReorderDrag{})
	editSt, setEditStFn := matrix.UseStateFunc(c, cellEditState{})
	// liveEdit is the edit as the handlers have left it, readable at once: several of them can
	// run before the next render (two keys in one read, a key and the Enter that commits it),
	// and each has to build on what the one before it did, not on the state of the last render.
	liveEdit := matrix.UseRef(c, cellEditState{})
	headerRectsRef := matrix.UseRef(c, map[string]term.Rect{})
	lastClickRef := matrix.UseRef(c, lastCellClick{})
	clockNow := runtimeNow(c) // double-click timing

	// Build ordered column map reconciling p.Columns with localOrder.
	colByKey := make(map[string]Column, len(p.Columns))
	for _, col := range p.Columns {
		colByKey[col.Key] = col
	}
	orderedCols := make([]Column, 0, len(p.Columns))
	seen := make(map[string]bool, len(p.Columns))
	for _, key := range localOrder {
		if col, ok := colByKey[key]; ok && !seen[key] {
			orderedCols = append(orderedCols, col)
			seen[key] = true
		}
	}
	for _, col := range p.Columns {
		if !seen[col.Key] {
			orderedCols = append(orderedCols, col)
			seen[col.Key] = true
		}
	}

	// Partition into PinLeft, PinNone (scrollable middle), PinRight.
	var leftCols, midCols, rightCols []Column
	for _, col := range orderedCols {
		switch col.Pin {
		case PinLeft:
			leftCols = append(leftCols, col)
		case PinRight:
			rightCols = append(rightCols, col)
		default:
			midCols = append(midCols, col)
		}
	}
	displayCols := make([]Column, 0, len(orderedCols))
	displayCols = append(displayCols, leftCols...)
	displayCols = append(displayCols, midCols...)
	displayCols = append(displayCols, rightCols...)

	if activeColIdx >= len(displayCols) {
		activeColIdx = max(0, len(displayCols)-1)
	}

	hasPinned := len(leftCols) > 0 || len(rightCols) > 0

	// Resolve effective column widths (controlled > local override > style.Width / FlexGrow).
	insetW := p.Style.BorderInsets().Horizontal() + p.Style.Padding.Horizontal()
	insetH := p.Style.BorderInsets().Vertical() + p.Style.Padding.Vertical() + 2 // header + divider
	viewW := max(1, measuredSize.W-insetW)
	viewH := max(1, measuredSize.H-insetH)

	rowH := p.RowHeight
	if rowH <= 0 {
		rowH = 1
	}
	overscan := p.Overscan
	if overscan <= 0 {
		overscan = 2
	}
	isVariable := p.RowHeightAt != nil || p.VariableHeight
	autoMeasured := isVariable && p.RowHeightAt == nil
	treeCacheRef := matrix.UseRef(c, vlTreeCache{})
	committedTreeCache := treeCacheRef.Current
	nextKeyed := keyedState(committedKeyed, p.RowKey != nil)
	layoutAnchor := anchorRef.Current
	nextAnchor := anchorRef.Current
	nextReveal := revealRef.Current

	// A keyed table works out where the rows went since the previous render (with the previous
	// height tree) before the tree is rebuilt for the rows now.
	var moved vlFollow
	var nextFrame, nextGen uint64
	if nextKeyed != nil {
		nextFrame = nextKeyed.frame + 1
		nextGen = nextKeyed.gen
		moved = nextKeyed.follow(p.RowKey, p.RowCount, scrollPos, !isVariable, committedTreeCache.tree)
	}
	htree, nextTreeCache, resetHeights, nextGenBump, renderUndo := vlPrepareTree(
		&keep.Current,
		committedTreeCache,
		p.RowCount,
		rowH,
		p.HeightVersion,
		p.RowHeightAt,
		p.RowKey,
		isVariable,
		autoMeasured,
		nextKeyed,
		moved,
	)
	if nextGenBump {
		nextGen++
	}
	if moved.moved {
		switch {
		case moved.anchor && isVariable:
			scrollPos = moved.scroll(htree) // keep the anchor row where it was on screen
			layoutAnchor = moved.now
		case moved.anchor:
			scrollPos = moved.scroll(nil)
		case isVariable:
			layoutAnchor, _ = htree.indexAtOffset(scrollPos)
		}
		if nextReveal >= 0 {
			nextReveal = nextKeyed.remap(p.RowKey, p.RowCount, nextReveal, moved)
		}
	}
	if nextKeyed != nil && autoMeasured && p.RowCount > 0 {
		scrollPos, renderUndo = vlApplyAutoMeasuredWindow(
			htree, nextKeyed, p.RowKey, p.RowCount, rowH, viewH, overscan,
			nextFrame, resetHeights, renderUndo, layoutAnchor, scrollPos, nextReveal,
		)
	}
	if nextKeyed != nil && renderUndo != nil && renderUndo.hasChanges() {
		nextKeyed.pendingUndo = renderUndo
	}

	var maxScroll, scrollVisible, scrollTotal int
	if !isVariable {
		visibleCount := max(1, viewH/rowH)
		maxScroll = max(0, p.RowCount-visibleCount)
		scrollVisible = visibleCount
		scrollTotal = p.RowCount
	} else {
		totalH := htree.totalHeight()
		maxScroll = max(0, totalH-viewH)
		scrollVisible = viewH
		scrollTotal = totalH
	}
	// Column widths depend on the width left beside the vertical scrollbar; the horizontal
	// scrollbar the columns may need takes a row, and with one row less the rows may no longer
	// fit - which brings in the vertical scrollbar after all, and makes the columns narrower.
	// So the columns are resolved for a given availTableW, and resolved again if the vertical
	// scrollbar turns out to be needed only because of the horizontal one.
	hasVScroll := scrollTotal > scrollVisible
	var availTableW int
	var resolvedW map[string]int
	var leftPinnedW, midTotalW, rightPinnedW, pinSepW, midViewportW, maxScrollX int
	// flexGrow is, for each flexible column, the flex-grow its cells are laid out with where
	// the layout engine rather than resolvedW sizes them: its weight, scaled so that the
	// weights of all flexible columns add up to their number. (Flexbox hands out only part of
	// the free space when the factors sum to less than one; the columns of a table always
	// share all of it.)
	flexGrow := make(map[string]float64, len(displayCols))
	resolveColumns := func() {
		availTableW = viewW
		if hasVScroll {
			availTableW = max(1, availTableW-1)
		}
		resolvedW = make(map[string]int, len(displayCols))
		fixedWidth := func(col Column) (int, bool) {
			if p.ColumnWidths != nil {
				if w, ok := p.ColumnWidths[col.Key]; ok && w > 0 {
					return w, true
				}
			}
			if w, ok := localWidths[col.Key]; ok && w > 0 {
				return w, true
			}
			if !col.Width.IsAuto() {
				if w, ok := col.Width.Resolve(availTableW); ok && w > 0 {
					return w, true
				}
			}
			return 0, false
		}
		flexOf := func(col Column) float64 {
			if col.FlexGrow <= 0 {
				return 1
			}
			return col.FlexGrow
		}

		fixedSum := 0
		flexSum, flexCount := 0.0, 0
		for _, col := range displayCols {
			if w, ok := fixedWidth(col); ok {
				resolvedW[col.Key] = w
				fixedSum += w
			} else {
				flexSum += flexOf(col)
				flexCount++
			}
		}
		clear(flexGrow)
		for _, col := range displayCols {
			if _, ok := resolvedW[col.Key]; !ok {
				flexGrow[col.Key] = flexOf(col) / flexSum * float64(flexCount)
			}
		}
		remW := max(0, availTableW-fixedSum)
		for _, col := range displayCols {
			if _, ok := resolvedW[col.Key]; ok {
				continue
			}
			// FlexGrow values are weights: each flexible column gets its share of the width
			// that is left, whatever the weights add up to (two columns of 0.5 fill it like
			// two columns of 1 do). flexSum is positive: every weight is.
			w := int(math.Floor(float64(remW) * flexOf(col) / flexSum))
			minW := col.MinWidth
			if minW <= 0 {
				minW = max(6, term.StringWidth(col.Title)+4)
			}
			if w < minW {
				w = minW
			}
			resolvedW[col.Key] = w
		}

		leftPinnedW, midTotalW, rightPinnedW = 0, 0, 0
		for _, col := range leftCols {
			leftPinnedW += resolvedW[col.Key]
		}
		for _, col := range midCols {
			midTotalW += resolvedW[col.Key]
		}
		for _, col := range rightCols {
			rightPinnedW += resolvedW[col.Key]
		}
		pinSepW = 0
		if len(leftCols) > 0 {
			pinSepW++
		}
		if len(rightCols) > 0 {
			pinSepW++
		}
		midViewportW = max(1, availTableW-leftPinnedW-rightPinnedW-pinSepW)
		maxScrollX = max(0, midTotalW-midViewportW)
	}
	resolveColumns()

	// Adjust vertical scroll viewport height if horizontal indicator bar is shown.
	showHBar := maxScrollX > 0
	if showHBar {
		viewH = max(1, viewH-1)
		if !isVariable {
			visibleCount := max(1, viewH/rowH)
			maxScroll = max(0, p.RowCount-visibleCount)
			scrollVisible = visibleCount
		} else {
			maxScroll = max(0, htree.totalHeight()-viewH)
			scrollVisible = viewH
		}
		if !hasVScroll && scrollTotal > scrollVisible {
			// The rows fitted until the horizontal bar took its row. The vertical scrollbar
			// takes a column in turn; that leaves the columns no less in need of the
			// horizontal bar (the viewport shrinks by the full column, the columns by at most
			// as much), so this settles it.
			hasVScroll = true
			resolveColumns()
		}
		if nextKeyed != nil && autoMeasured && p.RowCount > 0 && nextReveal >= 0 {
			scrollPos = revealOffset(htree, nextReveal, scrollPos, viewH)
		}
	}
	if scrollX > maxScrollX {
		scrollX = maxScrollX
	}
	if scrollX < 0 {
		scrollX = 0
	}

	if scrollPos > maxScroll {
		scrollPos = maxScroll
	}
	if scrollPos < 0 {
		scrollPos = 0
	}
	nextShift := committedShift
	if nextKeyed != nil {
		nextShift = scrollPos - scrollState
	}
	shift := nextShift
	setScrollPos := func(v int) {
		revealRef.Current = -1
		setScrollPosFn(func(int) int { return v - shift })
	}

	nextEditRow := keep.Current.editRow
	var nextWinKeys []string
	var nextWinStart, nextCount, nextMaxScroll int

	committed := false
	commitRender := func() {
		if committed {
			return
		}
		committed = true
		keep.Current.shift = nextShift
		keep.Current.keyed = nextKeyed
		keep.Current.editRow = nextEditRow
		keep.Current.unkeyedUndo = nil
		anchorRef.Current = nextAnchor
		revealRef.Current = nextReveal
		treeCacheRef.Current = nextTreeCache
		if nextKeyed != nil {
			if resetHeights {
				nextKeyed.reset()
			}
			nextKeyed.pendingUndo = nil
			nextKeyed.undoBuf.clear()
			nextKeyed.frame = nextFrame
			nextKeyed.gen = nextGen
			nextKeyed.winKeys = nextWinKeys
			nextKeyed.winStart = nextWinStart
			nextKeyed.count = nextCount
			nextKeyed.maxScroll = nextMaxScroll
		}
	}

	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		commitRender()
		return nil
	})

	scrollForRow := func(row, cur int) int {
		if p.RowCount <= 0 {
			return 0
		}
		row = max(0, min(p.RowCount-1, row))
		if !isVariable {
			visibleCount := max(1, viewH/rowH)
			if row < cur {
				return row
			}
			if row >= cur+visibleCount {
				return min(maxScroll, row-visibleCount+1)
			}
			return cur
		}
		return revealOffset(htree, row, cur, viewH)
	}

	// A selection that changes is scrolled into view, and so is the one the table mounts with,
	// once: when the viewport has been measured, which the first render does not know the
	// height of.
	measured := measuredSize.H > 0
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		mountReveal := measured && !mountRevealedRef.Current
		if measured {
			mountRevealedRef.Current = true
		}
		if p.Selected == prevSelRef.Current && !mountReveal {
			return nil
		}
		prevSelRef.Current = p.Selected
		if p.Selected < 0 {
			return nil
		}
		if autoMeasured {
			revealRef.Current = p.Selected
		}
		nextScroll := scrollForRow(p.Selected, scrollPos)
		if nextScroll != scrollPos {
			setScrollPosFn(func(int) int { return nextScroll - shift })
		}
		return nil
	}, p.Selected, viewH, isVariable, measured)

	scrollYBy := func(delta int) {
		revealRef.Current = -1
		setScrollPosFn(func(prev int) int {
			s := keep.Current.shift
			curMax := vlScrollMaxForStep(htree, prev+s, delta, viewH, maxScroll)
			return max(0, min(curMax, max(0, min(curMax, prev+s))+delta)) - s
		})
	}
	scrollXBy := func(delta int) {
		if maxScrollX > 0 {
			setScrollXFn(func(prev int) int { return max(0, min(maxScrollX, min(maxScrollX, prev)+delta)) })
		}
	}

	// pageRows is how many rows PageUp (dir < 0) or PageDown (dir > 0) move: a viewport's worth
	// of rows in that direction, counted by their heights when rows are taller than one cell.
	pageRows := func(dir int) int {
		if !isVariable || p.RowCount <= 0 {
			return max(1, viewH/rowH)
		}
		cur := max(0, min(p.RowCount-1, p.Selected))
		if dir < 0 {
			prev, _ := htree.indexAtOffset(max(0, htree.offsetOf(cur)-viewH))
			return max(1, cur-prev)
		}
		next, _ := htree.indexAtOffset(htree.offsetOf(cur) + viewH)
		return max(1, next-cur)
	}

	moveSel := func(next int) {
		if p.RowCount <= 0 {
			return
		}
		next = max(0, min(p.RowCount-1, next))
		if autoMeasured {
			revealRef.Current = next
		}
		nextScroll := scrollForRow(next, scrollPos)
		if nextScroll != scrollPos {
			setScrollPosFn(func(int) int { return nextScroll - shift })
		}
		if p.OnSelect != nil {
			p.OnSelect(next)
		}
	}

	isColEditable := func(col Column) bool {
		return (p.Editable || col.Editable) && p.OnCellEdit != nil
	}
	// Left/Right pick the active (editable) column when any column can be edited.
	anyEditable := p.Editable
	for _, col := range p.Columns {
		anyEditable = anyEditable || col.Editable
	}

	// The row of the edit in progress: in a keyed table the row with its key, wherever rows
	// inserted, removed or reordered took it; else its index. An edit whose row is gone, or
	// whose column is gone or no longer editable, has nowhere to be committed: it is dropped
	// rather than reported for a row or column that is not there.
	editRow := -1
	switch {
	case !editSt.active:
	case nextKeyed != nil:
		editRow = nextKeyed.find(p.RowKey, p.RowCount, editSt.key, keep.Current.editRow, moved)
		nextEditRow = editRow
	case editSt.row < p.RowCount:
		editRow = editSt.row
	}
	editCol, editColOK := colByKey[editSt.colKey]
	editStale := editSt.active && (editRow < 0 || !editColOK || !isColEditable(editCol))
	if editStale {
		editSt = cellEditState{}
	}
	liveEdit.Current = editSt
	// applyEdit changes the edit in progress: at once in liveEdit, and as a functional state
	// update, so that every change is applied to the one before it in the order they were made.
	applyEdit := func(fn func(cellEditState) cellEditState) {
		liveEdit.Current = fn(liveEdit.Current)
		setEditStFn(fn)
	}
	endEdit := func(cellEditState) cellEditState { return cellEditState{} }
	matrix.UseLayoutEffect(c, func() matrix.Cleanup {
		if editStale {
			setEditStFn(endEdit)
		}
		return nil
	}, editStale)

	startEdit := func(row int, col Column) {
		if !isColEditable(col) || row < 0 || row >= p.RowCount {
			return
		}
		initial := ""
		if p.CellValue != nil {
			initial, _, _ = p.CellValue(row, col.Key)
		}
		// The field edits one line of text. A value with line breaks, tabs or other control
		// characters in it is edited as the single line it is shown as - what typing and
		// pasting into the field are held to as well.
		initial = sanitizeSingleLine(initial)
		key := ""
		if nextKeyed != nil {
			key = p.RowKey(row)
			keep.Current.editRow = row
		}
		started := cellEditState{
			active: true,
			row:    row,
			key:    key,
			colKey: col.Key,
			value:  initial,
			cursor: len(initial),
		}
		applyEdit(func(cellEditState) cellEditState { return started })
	}

	commitEdit := func() {
		e := liveEdit.Current
		if !e.active {
			return
		}
		r := editRow
		if !editSt.active || editSt.key != e.key || editSt.colKey != e.colKey {
			r = e.row // started since the last render: its row has not been followed anywhere yet
		}
		applyEdit(endEdit)
		if p.OnCellEdit != nil {
			p.OnCellEdit(r, e.colKey, e.value)
		}
	}

	cancelEdit := func() {
		if liveEdit.Current.active {
			applyEdit(endEdit)
		}
	}

	applyResize := func(colKey string, nextW int) {
		next := make(map[string]int, len(localWidths)+1)
		for k, v := range localWidths {
			next[k] = v
		}
		next[colKey] = nextW
		setLocalWidths(next)
		if p.OnColumnResize != nil {
			p.OnColumnResize(colKey, nextW)
		}
	}

	applyReorder := func(srcKey, dstKey string) {
		if srcKey == "" || dstKey == "" || srcKey == dstKey {
			return
		}
		keys := make([]string, len(orderedCols))
		srcIdx, dstIdx := -1, -1
		for i, col := range orderedCols {
			keys[i] = col.Key
			if col.Key == srcKey {
				srcIdx = i
			}
			if col.Key == dstKey {
				dstIdx = i
			}
		}
		if srcIdx < 0 || dstIdx < 0 || srcIdx == dstIdx {
			return
		}
		// Only reorder within the same pin group so pinned columns stay cleanly grouped.
		if orderedCols[srcIdx].Pin != orderedCols[dstIdx].Pin {
			return
		}
		moving := keys[srcIdx]
		keys = append(keys[:srcIdx], keys[srcIdx+1:]...)
		keys = append(keys[:dstIdx], append([]string{moving}, keys[dstIdx:]...)...)
		setLocalOrder(keys)
		if p.OnColumnReorder != nil {
			p.OnColumnReorder(keys)
		}
	}

	findHeaderAtX := func(x int, pin ColumnPin) string {
		best := ""
		bestDist := math.MaxInt
		for _, col := range displayCols {
			if col.Pin != pin {
				continue
			}
			r, ok := headerRectsRef.Current[col.Key]
			if !ok || r.Empty() {
				continue
			}
			if x >= r.X && x < r.X+r.W {
				return col.Key
			}
			cx := r.X + r.W/2
			d := absInt(x - cx)
			if d < bestDist {
				bestDist = d
				best = col.Key
			}
		}
		return best
	}

	// Style helper for each column (supports exact width when overridden, resized, or horizontally scrollable).
	useExactWidths := hasPinned || maxScrollX > 0 || p.ResizableColumns || len(localWidths) > 0 || len(p.ColumnWidths) > 0
	colWidthStyle := func(col Column) (style.Dimension, float64, bool) {
		if useExactWidths || !col.Width.IsAuto() {
			if w, ok := resolvedW[col.Key]; ok && w > 0 {
				return style.Cells(w), 0, true
			}
		}
		return col.Width, flexGrow[col.Key], !col.Width.IsAuto()
	}

	// Build header cell helper.
	buildHeaderCell := func(col Column) matrix.Node {
		colCopy := col
		title := col.Title
		if p.SortKey == col.Key {
			if p.SortDesc {
				title += " ▼"
			} else {
				title += " ▲"
			}
		}
		fg := th.TextSecondary
		bg := style.NoColor
		if p.SortKey == col.Key {
			fg = th.Accent
		}
		if reorderDrag.active && reorderDrag.colKey == col.Key {
			bg = th.AccentSubtle
			fg = th.Accent
		} else if reorderDrag.active && reorderDrag.hoverKey == col.Key && reorderDrag.colKey != col.Key {
			bg = th.SurfaceHover
		}

		wDim, grow, noShrink := colWidthStyle(col)
		resizable := p.ResizableColumns || col.Resizable
		var gripNode matrix.Node
		if resizable {
			gripColor := th.BorderSubtle
			gripChar := "│"
			if resizeDrag.active && resizeDrag.colKey == col.Key {
				gripColor = th.Accent
				gripChar = "┃"
			}
			minW := col.MinWidth
			if minW <= 0 {
				minW = 4
			}
			maxW := col.MaxWidth
			gripNode = matrix.Box(
				matrix.HostProps{
					TestID: subTestID(p.TestID, "col-resize-"+col.Key),
					Style:  style.Style{Width: style.Cells(1), Height: style.Cells(1), NoShrink: true},
					Handlers: matrix.EventHandlers{
						OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
							if ev.Button != term.MouseLeft {
								return
							}
							ev.StopPropagation()
							curW := resolvedW[colCopy.Key]
							if r, ok := headerRectsRef.Current[colCopy.Key]; ok && r.W > 0 {
								curW = r.W
							}
							setResizeDrag(colResizeDrag{
								active: true,
								colKey: colCopy.Key,
								startX: ev.X,
								startW: curW,
								minW:   minW,
								maxW:   maxW,
							})
						},
						OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
							if resizeDrag.active && resizeDrag.colKey == colCopy.Key {
								ev.StopPropagation()
								nw := max(resizeDrag.startW+(ev.X-resizeDrag.startX), resizeDrag.minW)
								if resizeDrag.maxW > 0 && nw > resizeDrag.maxW {
									nw = resizeDrag.maxW
								}
								if nw != resolvedW[colCopy.Key] {
									applyResize(colCopy.Key, nw)
								}
							}
						},
						OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
							if resizeDrag.active && resizeDrag.colKey == colCopy.Key {
								ev.StopPropagation()
								setResizeDrag(colResizeDrag{})
							}
						},
					},
				},
				matrix.Text(gripChar, style.Style{FG: gripColor, TextWrap: style.WrapNone}),
			)
		}

		cellStyle := style.Style{
			Width:          wDim,
			FlexGrow:       grow,
			NoShrink:       noShrink,
			Height:         style.Cells(1),
			BG:             bg,
			FlexDirection:  style.Row,
			JustifyContent: style.JustifySpaceBetween,
			Overflow:       style.OverflowHidden,
		}
		pad := style.PadXY(1, 0)
		if resizable {
			pad.Right = 0
		}

		return matrix.Box(
			matrix.HostProps{
				TestID: subTestID(p.TestID, "col-hdr-"+col.Key),
				Style:  cellStyle,
				OnLayout: func(r term.Rect) {
					headerRectsRef.Current[colCopy.Key] = r
				},
				Handlers: matrix.EventHandlers{
					OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
						if ev.Button != term.MouseLeft || !p.ReorderableColumns {
							return
						}
						ev.StopPropagation()
						setReorderDrag(colReorderDrag{
							pending:  true,
							colKey:   colCopy.Key,
							pin:      colCopy.Pin,
							startX:   ev.X,
							curX:     ev.X,
							hoverKey: colCopy.Key,
						})
					},
					OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
						if (reorderDrag.pending || reorderDrag.active) && reorderDrag.colKey == colCopy.Key && ev.Action == term.MouseDrag {
							ev.StopPropagation()
							active := reorderDrag.active || absInt(ev.X-reorderDrag.startX) >= 2
							hk := findHeaderAtX(ev.X, reorderDrag.pin)
							setReorderDrag(colReorderDrag{
								pending:  true,
								active:   active,
								colKey:   reorderDrag.colKey,
								pin:      reorderDrag.pin,
								startX:   reorderDrag.startX,
								curX:     ev.X,
								hoverKey: hk,
							})
						}
					},
					OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
						if (reorderDrag.pending || reorderDrag.active) && reorderDrag.colKey == colCopy.Key {
							ev.StopPropagation()
							wasDragging := reorderDrag.active
							src := reorderDrag.colKey
							dst := findHeaderAtX(ev.X, reorderDrag.pin)
							setReorderDrag(colReorderDrag{})
							if wasDragging && dst != "" && dst != src {
								applyReorder(src, dst)
								return
							}
							// Short click without drag -> sort!
							if colCopy.Sortable && p.OnSort != nil {
								desc := false
								if p.SortKey == colCopy.Key {
									desc = !p.SortDesc
								}
								commitEdit() // a header click ends the edit, on its row as it is before the sort
								p.OnSort(colCopy.Key, desc)
							}
						}
					},
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						if p.ReorderableColumns {
							return // Handled in OnMouseUp to distinguish drag vs click
						}
						if !colCopy.Sortable || p.OnSort == nil {
							return
						}
						ev.StopPropagation()
						desc := false
						if p.SortKey == colCopy.Key {
							desc = !p.SortDesc
						}
						commitEdit() // a header click ends the edit, on its row as it is before the sort
						p.OnSort(colCopy.Key, desc)
					},
				},
			},
			matrix.Box(
				matrix.HostProps{Style: style.Style{FlexGrow: 1, Padding: pad, Height: style.Cells(1), Overflow: style.OverflowHidden}},
				matrix.Text(title, style.Style{FG: fg, Attrs: style.AttrBold, TextAlign: col.Align, TextWrap: style.WrapTruncate}),
			),
			gripNode,
		).WithKey("hdr-" + col.Key)
	}

	buildStrip := func(cols []Column, fn func(col Column) matrix.Node) []matrix.Node {
		out := make([]matrix.Node, 0, len(cols))
		for _, col := range cols {
			out = append(out, fn(col))
		}
		return out
	}

	pinDivider := func(height int, key string) matrix.Node {
		st := style.Style{Width: style.Cells(1), NoShrink: true}
		if height > 0 {
			st.Height = style.Cells(height)
		} else {
			st.AlignSelf = style.AlignStretch
			st.HasAlignSelf = true
		}
		return matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
			for y := r.Y; y < r.Y+r.H; y++ {
				buf.SetCell(r.X, y, term.Cell{Rune: '│', Width: 1, FG: th.Border})
			}
		}, matrix.HostProps{Style: st}).WithKey(key)
	}

	var header matrix.Node
	if hasPinned || maxScrollX > 0 {
		var hParts []matrix.Node
		if len(leftCols) > 0 {
			hParts = append(hParts, matrix.Row(matrix.HostProps{Style: style.Style{NoShrink: true, Height: style.Cells(1)}}, buildStrip(leftCols, buildHeaderCell)...).WithKey("hl"))
			hParts = append(hParts, pinDivider(1, "hsep-l"))
		}
		hParts = append(hParts, matrix.Row(
			matrix.HostProps{
				ScrollX: scrollX,
				Style:   style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Height: style.Cells(1), Overflow: style.OverflowHidden},
			},
			buildStrip(midCols, buildHeaderCell)...,
		).WithKey("hm"))
		if len(rightCols) > 0 {
			hParts = append(hParts, pinDivider(1, "hsep-r"))
			hParts = append(hParts, matrix.Row(matrix.HostProps{Style: style.Style{NoShrink: true, Height: style.Cells(1)}}, buildStrip(rightCols, buildHeaderCell)...).WithKey("hr"))
		}
		header = matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), BG: th.SurfaceElevated, NoShrink: true}},
			hParts...,
		)
	} else {
		header = matrix.Row(
			matrix.HostProps{Style: style.Style{Height: style.Cells(1), BG: th.SurfaceElevated, NoShrink: true}},
			buildStrip(displayCols, buildHeaderCell)...,
		)
	}

	// Determine visible row range!
	var startRow, endRow, innerScrollY int
	if !isVariable {
		visibleCount := max(1, viewH/rowH)
		startRow = scrollPos
		endRow = min(p.RowCount, scrollPos+visibleCount)
	} else if p.RowCount > 0 {
		startRow, endRow = vlWindow(htree, scrollPos, viewH, overscan)
		innerScrollY = max(0, scrollPos-htree.offsetOf(startRow))
	}
	if isVariable && p.RowCount > 0 {
		nextAnchor, _ = htree.indexAtOffset(scrollPos)
	}
	rowAnchor := layoutAnchor // rows measured below compare against it

	colIndexMap := make(map[string]int, len(displayCols))
	for i, col := range displayCols {
		colIndexMap[col.Key] = i
	}

	// Build ONLY visible rows! A keyed table keys each row node by its row (rows sharing a key
	// after the first are keyed by index), so the row and any state inside it follow the row.
	var used map[string]bool
	if nextKeyed != nil {
		nVis := max(0, endRow-startRow)
		nextWinKeys = make([]string, 0, nVis)
		used = make(map[string]bool, nVis)
	}
	nextWinStart = startRow
	nextCount = p.RowCount
	nextMaxScroll = maxScroll
	rowNodes := make([]matrix.Node, 0, max(0, endRow-startRow))
	for i := startRow; i < endRow; i++ {
		rowIdx := i
		rawKey, nodeKey := "", ""
		if nextKeyed != nil {
			rawKey = p.RowKey(rowIdx)
			nodeKey = vlRowKey(used, &nextWinKeys, rawKey)
		}
		ownKey := nodeKey != ""
		if nodeKey == "" {
			nodeKey = fmt.Sprintf("row-%d", rowIdx)
		}
		isSel := rowIdx == p.Selected
		cellH := rowH
		if isVariable && !autoMeasured {
			cellH = htree.rowHeight(rowIdx)
		}
		cellDim := style.Cells(cellH)
		if autoMeasured {
			cellDim = style.Auto()
		}
		bg := style.NoColor
		if isSel {
			if focus.Focused {
				bg = th.SelectionBG
			} else {
				bg = th.SurfaceActive
			}
		} else if p.Zebra && rowIdx%2 == 1 {
			bg = th.SurfaceElevated.WithAlpha(90)
		}

		buildDataCell := func(col Column) matrix.Node {
			colCopy := col
			cIdx := colIndexMap[col.Key]
			wDim, grow, noShrink := colWidthStyle(col)
			isEditingThis := editSt.active && editRow == rowIdx && editSt.colKey == col.Key

			cs := style.Style{
				Width:    wDim,
				FlexGrow: grow,
				NoShrink: noShrink,
				Padding:  style.PadXY(1, 0),
				Height:   cellDim,
				Overflow: style.OverflowHidden,
			}

			if isEditingThis {
				cs.BG = th.SurfaceElevated
				// Window the value by display cells so the caret always stays inside the cell.
				segs := segmentClusters(editSt.value)
				cur := segs.boundaryAtOrAfter(editSt.cursor)
				availW := max(1, resolvedW[col.Key]-cs.Padding.Horizontal())
				start := 0
				for start < cur && segs.col[cur]-segs.col[start] > availW-1 {
					start++
				}
				end := start
				for end < segs.count() && segs.col[end+1]-segs.col[start] <= availW {
					end++
				}
				return matrix.Box(
					matrix.HostProps{
						TestID: subTestID(p.TestID, fmt.Sprintf("cell-edit-%d-%s", rowIdx, col.Key)),
						Style:  cs,
						Cursor: matrix.CursorRequest{
							Active: true,
							X:      segs.col[cur] - segs.col[start],
							Y:      0,
							Shape:  term.CursorBar,
						},
					},
					matrix.Text(editSt.value[segs.off[start]:segs.off[end]], style.Style{FG: th.Accent, Attrs: style.AttrBold, TextWrap: style.WrapNone}),
				).WithKey(col.Key)
			}

			var cellContent matrix.Node
			if p.RenderCell != nil {
				cellContent = p.RenderCell(rowIdx, col.Key, isSel)
			}
			if cellContent == nil {
				txt := ""
				fg := th.TextPrimary
				var attrs style.TextAttr
				if p.CellValue != nil {
					txt, fg, attrs = p.CellValue(rowIdx, col.Key)
					if !fg.IsSet() {
						fg = th.TextPrimary
					}
				}
				if isSel && focus.Focused && fg == th.TextPrimary {
					fg = th.SelectionFG
				}
				if isSel && focus.Focused && anyEditable && cIdx == activeColIdx {
					attrs |= style.AttrUnderline
				}
				wrap := style.WrapTruncate
				if autoMeasured || cellH > 1 {
					wrap = style.WrapWord
				}
				cellContent = matrix.Text(txt, style.Style{
					FG:        fg,
					Attrs:     attrs,
					TextAlign: col.Align,
					TextWrap:  wrap,
				})
			}

			var cellHandlers matrix.EventHandlers
			if isColEditable(colCopy) {
				cellHandlers.OnClick = func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					// This handler stops the click before the row's, so it commits an edit in
					// progress elsewhere itself (the cell being edited has no handler).
					commitEdit()
					setActiveColIdx(cIdx)
					if p.OnSelect != nil {
						p.OnSelect(rowIdx)
					}
					now := clockNow()
					prev := lastClickRef.Current
					lastClickRef.Current = lastCellClick{nodeKey: nodeKey, colKey: colCopy.Key, at: now}
					sameRow := prev.nodeKey != "" && prev.nodeKey == nodeKey
					if sameRow && prev.colKey == colCopy.Key && now.Sub(prev.at) <= 400*time.Millisecond {
						startEdit(rowIdx, colCopy)
					}
				}
			}

			return matrix.Box(
				matrix.HostProps{Style: cs, Handlers: cellHandlers},
				cellContent,
			).WithKey(col.Key)
		}

		var rowChildren []matrix.Node
		if hasPinned || maxScrollX > 0 {
			divH := cellH
			if autoMeasured {
				divH = 0
			}
			if len(leftCols) > 0 {
				rowChildren = append(rowChildren, matrix.Row(matrix.HostProps{Style: style.Style{NoShrink: true, Height: cellDim}}, buildStrip(leftCols, buildDataCell)...).WithKey("rl"))
				rowChildren = append(rowChildren, pinDivider(divH, "rsep-l"))
			}
			rowChildren = append(rowChildren, matrix.Row(
				matrix.HostProps{
					ScrollX: scrollX,
					Style:   style.Style{FlexGrow: 1, FlexBasis: style.Cells(0), Height: cellDim, Overflow: style.OverflowHidden},
				},
				buildStrip(midCols, buildDataCell)...,
			).WithKey("rm"))
			if len(rightCols) > 0 {
				rowChildren = append(rowChildren, pinDivider(divH, "rsep-r"))
				rowChildren = append(rowChildren, matrix.Row(matrix.HostProps{Style: style.Style{NoShrink: true, Height: cellDim}}, buildStrip(rightCols, buildDataCell)...).WithKey("rr"))
			}
		} else {
			rowChildren = buildStrip(displayCols, buildDataCell)
		}

		var onRowLayout func(term.Rect)
		if autoMeasured {
			onRowLayout = vlRowMeasureHandler(
				commitRender, keep, treeCacheRef, revealRef, setScrollPosFn, setMeasureVer,
				htree, rowIdx, rowH, rowAnchor, viewH, rawKey, ownKey, nextKeyed != nil, nextGen,
			)
		}
		rowNodes = append(rowNodes, matrix.Row(
			matrix.HostProps{
				Style: style.Style{
					Height:   cellDim,
					BG:       bg,
					NoShrink: true,
				},
				OnLayout: onRowLayout,
				Handlers: matrix.EventHandlers{
					OnClick: func(ev *matrix.SyntheticMouseEvent) {
						ev.StopPropagation()
						if editSt.active && editRow != rowIdx {
							commitEdit()
						}
						if p.OnSelect != nil {
							p.OnSelect(rowIdx)
						}
					},
				},
			},
			rowChildren...,
		).WithKey(nodeKey))
	}

	var scrollbar matrix.Node
	if hasVScroll {
		scrollbar = Scrollbar(ScrollbarProps{
			Offset:   scrollPos,
			Visible:  scrollVisible,
			Total:    scrollTotal,
			Focused:  focus.Focused,
			TestID:   subTestID(p.TestID, "table-scrollbar"),
			OnScroll: setScrollPos,
		})
	}

	var hBar matrix.Node
	if showHBar {
		hBar = matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
			if r.Empty() || midTotalW <= midViewportW {
				return
			}
			thumbW := max(2, int(math.Round(float64(r.W)*float64(midViewportW)/float64(midTotalW))))
			if thumbW > r.W {
				thumbW = r.W
			}
			scrollable := max(1, r.W-thumbW)
			thumbStart := int(math.Round(float64(scrollX) / float64(max(1, maxScrollX)) * float64(scrollable)))
			for x := 0; x < r.W; x++ {
				ch := '─'
				fg := th.BorderSubtle
				if x >= thumbStart && x < thumbStart+thumbW {
					ch = '━'
					fg = th.Accent
				}
				buf.SetCell(r.X+x, r.Y, term.Cell{Rune: ch, Width: 1, FG: fg})
			}
		}, matrix.HostProps{
			TestID: subTestID(p.TestID, "table-hscrollbar"),
			Style:  style.Style{Height: style.Cells(1), NoShrink: true},
			Handlers: matrix.EventHandlers{
				OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
					if ev.Button != term.MouseLeft || availTableW <= 1 {
						return
					}
					ev.StopPropagation()
					ratio := float64(ev.LocalX) / float64(max(1, availTableW-1))
					setScrollX(max(0, min(maxScrollX, int(math.Round(ratio*float64(maxScrollX))))))
				},
			},
		})
	}

	handleTableKey := func(ev *matrix.SyntheticKeyEvent) {
		if liveEdit.Current.active {
			// Every key is a function of the edit as the key before it left it (see applyEdit):
			// the caret position and the clusters around it are worked out from that edit, not
			// from the one this render was made of.
			change := func(fn func(e cellEditState, segs lineClusters, cur int) cellEditState) {
				applyEdit(func(e cellEditState) cellEditState {
					if !e.active {
						return e
					}
					segs := segmentClusters(e.value)
					return fn(e, segs, segs.boundaryAtOrAfter(e.cursor))
				})
			}
			// replace puts ins in place of the clusters [cur+from, cur+to) and the caret after it.
			replace := func(from, to int, ins string) {
				change(func(e cellEditState, segs lineClusters, cur int) cellEditState {
					lo, hi := cur+from, cur+to
					if lo < 0 || hi > segs.count() {
						return e
					}
					a, b := segs.off[lo], segs.off[hi]
					e.value = e.value[:a] + ins + e.value[b:]
					e.cursor = a + len(ins)
					return e
				})
			}
			move := func(delta int) {
				change(func(e cellEditState, segs lineClusters, cur int) cellEditState {
					if to := cur + delta; to >= 0 && to <= segs.count() {
						e.cursor = segs.off[to]
					}
					return e
				})
			}
			switch {
			case ev.Key == term.KeyEscape:
				ev.StopPropagation()
				cancelEdit()
			case ev.Key == term.KeyEnter:
				ev.StopPropagation()
				commitEdit()
			case ev.Key == term.KeyLeft:
				ev.StopPropagation()
				move(-1)
			case ev.Key == term.KeyRight:
				ev.StopPropagation()
				move(1)
			case ev.Key == term.KeyBackspace:
				ev.StopPropagation()
				replace(-1, 0, "")
			case ev.Key == term.KeyDelete:
				ev.StopPropagation()
				replace(0, 1, "")
			case ev.Key == term.KeySpace && ev.Mod == term.ModNone:
				ev.StopPropagation()
				replace(0, 0, " ")
			case ev.Key == term.KeyRune && !ev.Mod.Has(term.ModCtrl) && !ev.Mod.Has(term.ModAlt):
				ev.StopPropagation()
				replace(0, 0, sanitizeSingleLine(string(ev.Rune)))
			}
			return
		}

		switch {
		case ev.Key == term.KeyUp || letterKey(ev, 'k'):
			ev.StopPropagation()
			moveSel(p.Selected - 1)
		case ev.Key == term.KeyDown || letterKey(ev, 'j'):
			ev.StopPropagation()
			moveSel(p.Selected + 1)
		case ev.Key == term.KeyLeft:
			if maxScrollX > 0 || anyEditable {
				ev.StopPropagation()
				setActiveColIdxFn(func(prev int) int { return max(0, min(len(displayCols)-1, prev)-1) })
				scrollXBy(-4)
			}
		case ev.Key == term.KeyRight:
			if maxScrollX > 0 || anyEditable {
				ev.StopPropagation()
				setActiveColIdxFn(func(prev int) int { return max(0, min(len(displayCols)-1, prev+1)) })
				scrollXBy(4)
			}
		case ev.Key == term.KeyPageUp:
			ev.StopPropagation()
			moveSel(p.Selected - pageRows(-1))
		case ev.Key == term.KeyPageDown:
			ev.StopPropagation()
			moveSel(p.Selected + pageRows(1))
		case ev.Key == term.KeyHome:
			ev.StopPropagation()
			moveSel(0)
		case ev.Key == term.KeyEnd || letterKey(ev, 'G'):
			ev.StopPropagation()
			moveSel(p.RowCount - 1)
		case ev.Key == term.KeyF2:
			if len(displayCols) > 0 && activeColIdx < len(displayCols) && isColEditable(displayCols[activeColIdx]) {
				ev.StopPropagation()
				startEdit(p.Selected, displayCols[activeColIdx])
			}
		case ev.Key == term.KeyEnter:
			ev.StopPropagation()
			if len(displayCols) > 0 && activeColIdx < len(displayCols) && isColEditable(displayCols[activeColIdx]) && p.OnActivate == nil {
				startEdit(p.Selected, displayCols[activeColIdx])
				return
			}
			if p.OnActivate != nil && p.Selected >= 0 && p.Selected < p.RowCount {
				p.OnActivate(p.Selected)
			}
		}
	}

	st := p.Style
	if !st.BG.IsSet() {
		st.BG = th.Surface
	}
	if st.Border != style.BorderNone && focus.Focused {
		st.BorderColor = th.BorderFocused
	}
	st.FlexDirection = style.Column
	st.Overflow = style.OverflowHidden

	return matrix.Box(
		matrix.HostProps{
			FocusID:   focus.ID,
			Focusable: true,
			TestID:    p.TestID,
			Style:     st,
			OnLayout:  onMeasure,
			Handlers: matrix.EventHandlers{
				OnKeyDown: handleTableKey,
				OnPaste: func(ev term.PasteEvent) {
					if !liveEdit.Current.active {
						return
					}
					ins := sanitizeSingleLine(ev.Text)
					applyEdit(func(e cellEditState) cellEditState {
						if !e.active {
							return e
						}
						segs := segmentClusters(e.value)
						at := segs.off[segs.boundaryAtOrAfter(e.cursor)]
						e.value = e.value[:at] + ins + e.value[at:]
						e.cursor = at + len(ins)
						return e
					})
				},
				OnWheel: func(ev *matrix.SyntheticMouseEvent) {
					ev.StopPropagation()
					switch ev.Action {
					case term.MouseWheelUp:
						if ev.Mod.Has(term.ModShift) && maxScrollX > 0 {
							scrollXBy(-4)
						} else {
							scrollYBy(-3)
						}
					case term.MouseWheelDown:
						if ev.Mod.Has(term.ModShift) && maxScrollX > 0 {
							scrollXBy(4)
						} else {
							scrollYBy(3)
						}
					case term.MouseWheelLeft:
						scrollXBy(-4)
					case term.MouseWheelRight:
						scrollXBy(4)
					}
				},
			},
		},
		header,
		Divider(""),
		matrix.Row(
			matrix.HostProps{Style: style.Style{FlexGrow: 1, Overflow: style.OverflowHidden}},
			matrix.Col(matrix.HostProps{
				ScrollY: innerScrollY,
				Style:   style.Style{FlexGrow: 1, Overflow: style.OverflowHidden},
			}, rowNodes...),
			scrollbar,
		),
		hBar,
	)
}

// ScrollbarProps configures an interactive, draggable vertical scrollbar with stepper arrows.
type ScrollbarProps struct {
	Offset   int
	Visible  int
	Total    int
	Focused  bool
	Step     int // Lines stepped per ▲/▼ arrow click (default 1)
	TestID   string
	Style    style.Style // laid over the scrollbar's own style; it stays one column wide
	OnScroll func(nextOffset int)
}

type scrollPending struct {
	valid    bool
	from, to int
}

// Scrollbar renders an interactive vertical scrollbar supporting:
//   - ▲ / ▼ stepper arrow clicks (when height >= 5)
//   - Direct track click to jump thumb to that position & start scrubbing
//   - Smooth pointer-captured thumb dragging (works even when cursor drifts horizontally)
//   - Mouse wheel scrolling and hover/drag visual feedback
func Scrollbar(props ScrollbarProps) matrix.Node {
	return matrix.FC(scrollbarComponent, props)
}

func scrollbarComponent(c *matrix.Ctx, p ScrollbarProps) matrix.Node {
	th := matrix.UseTheme(c)
	dragging, setDragging := matrix.UseState(c, false)
	grabOffset, setGrabOffset := matrix.UseState(c, 0)
	hoverY, setHoverY := matrix.UseState(c, -1)
	rectRef := matrix.UseRef(c, term.Rect{})
	pendingRef := matrix.UseRef(c, scrollPending{})
	onMeasure := func(r term.Rect) {
		rectRef.Current = r
	}

	if p.Total <= p.Visible {
		return nil
	}

	step := p.Step
	if step <= 0 {
		step = 1
	}
	maxOff := max(1, p.Total-p.Visible)
	offset := max(0, min(maxOff, p.Offset))
	// Once the Offset prop has moved off the value a pending request was based on, the request
	// was applied (or superseded): later steps start from the shown offset again, even if it
	// returns to that value.
	if pend := pendingRef.Current; pend.valid && pend.from != p.Offset {
		pendingRef.Current = scrollPending{}
	}

	// Compute track and thumb geometry for height h.
	geom := func(h int) (hasArrows bool, trackTop, trackH, thumbStart, thumbH, scrollable int) {
		if h <= 0 {
			return false, 0, 0, 0, 0, 0
		}
		hasArrows = h >= 5
		trackTop = 0
		trackH = h
		if hasArrows {
			trackTop = 1
			trackH = h - 2
		}
		thumbH = max(1, int(math.Round(float64(trackH)*float64(p.Visible)/float64(p.Total))))
		if thumbH > trackH {
			thumbH = trackH
		}
		scrollable = trackH - thumbH
		thumbPos := 0
		if scrollable > 0 {
			thumbPos = int(math.Round(float64(offset) / float64(maxOff) * float64(scrollable)))
		}
		thumbStart = trackTop + thumbPos
		return
	}

	offsetFromPos := func(pos, scrollable int) int {
		if scrollable <= 0 {
			return 0
		}
		pos = max(0, min(scrollable, pos))
		ratio := float64(pos) / float64(scrollable)
		return max(0, min(maxOff, int(math.Round(ratio*float64(maxOff)))))
	}

	emit := func(next int) {
		next = max(0, min(maxOff, next))
		if p.OnScroll != nil && next != offset {
			p.OnScroll(next)
		}
	}
	// emitBy scrolls relative to the last offset this scrollbar requested while the Offset prop
	// has not caught up yet, so wheel notches / arrow clicks handled before the next render
	// accumulate instead of all requesting Offset±step.
	emitBy := func(delta int) {
		base := offset
		if pend := pendingRef.Current; pend.valid && pend.from == p.Offset {
			base = pend.to
		}
		next := max(0, min(maxOff, base+delta))
		if next == base {
			return
		}
		pendingRef.Current = scrollPending{valid: true, from: p.Offset, to: next}
		if p.OnScroll != nil {
			p.OnScroll(next)
		}
	}

	return matrix.Canvas(func(buf *term.Buffer, r term.Rect) {
		rectRef.Current = r
		if r.Empty() || p.Total <= p.Visible {
			return
		}
		hasArrows, trackTop, trackH, thumbStart, thumbH, _ := geom(r.H)
		thumbEnd := thumbStart + thumbH

		// Stepper arrows (top & bottom cells)
		if hasArrows {
			upCol := th.TextMuted
			if hoverY == 0 {
				upCol = th.Accent
			} else if p.Focused {
				upCol = th.TextSecondary
			}
			downCol := th.TextMuted
			if hoverY == r.H-1 {
				downCol = th.Accent
			} else if p.Focused {
				downCol = th.TextSecondary
			}
			buf.SetCell(r.X, r.Y, term.Cell{Rune: '▲', Width: 1, FG: upCol})
			buf.SetCell(r.X, r.Y+r.H-1, term.Cell{Rune: '▼', Width: 1, FG: downCol})
		}

		// Track and thumb
		thumbColor := th.Border
		thumbRune := '┃'
		if dragging {
			thumbColor = th.AccentHover
			thumbRune = '█'
		} else if hoverY >= thumbStart && hoverY < thumbEnd {
			thumbColor = th.Accent
			thumbRune = '█'
		} else if p.Focused {
			thumbColor = th.Accent
		}

		trackColor := th.BorderSubtle
		if hoverY >= trackTop && hoverY < trackTop+trackH {
			trackColor = th.Border
		}

		for y := trackTop; y < trackTop+trackH; y++ {
			ch := '│'
			fg := trackColor
			if y >= thumbStart && y < thumbEnd {
				ch = thumbRune
				fg = thumbColor
			}
			buf.SetCell(r.X, r.Y+y, term.Cell{Rune: ch, Width: 1, FG: fg})
		}
	}, matrix.HostProps{
		TestID:   p.TestID,
		OnLayout: onMeasure,
		Style:    style.Style{NoShrink: true}.Merge(p.Style).Merge(style.Style{Width: style.Cells(1)}),
		Handlers: matrix.EventHandlers{
			OnMouseDown: func(ev *matrix.SyntheticMouseEvent) {
				if ev.Button != term.MouseLeft {
					return
				}
				ev.StopPropagation()
				h := rectRef.Current.H
				if h <= 0 {
					return
				}
				hasArrows, trackTop, _, thumbStart, thumbH, scrollable := geom(h)
				ly := ev.LocalY

				// Click on ▲ arrow
				if hasArrows && ly == 0 {
					emitBy(-step)
					return
				}
				// Click on ▼ arrow
				if hasArrows && ly == h-1 {
					emitBy(step)
					return
				}
				// Click directly on thumb: preserve grab offset for zero-jump drag
				if ly >= thumbStart && ly < thumbStart+thumbH {
					setDragging(true)
					setGrabOffset(ly - thumbStart)
					return
				}
				// Click anywhere on track: jump thumb center to click point and begin dragging!
				centerOff := thumbH / 2
				targetPos := (ly - trackTop) - centerOff
				emit(offsetFromPos(targetPos, scrollable))
				setDragging(true)
				setGrabOffset(centerOff)
			},
			OnMouseMove: func(ev *matrix.SyntheticMouseEvent) {
				if dragging {
					ev.StopPropagation()
					h := rectRef.Current.H
					if h <= 0 {
						return
					}
					_, trackTop, _, _, _, scrollable := geom(h)
					targetPos := (ev.LocalY - trackTop) - grabOffset
					emit(offsetFromPos(targetPos, scrollable))
					return
				}
				if hoverY != ev.LocalY {
					setHoverY(ev.LocalY)
				}
			},
			OnMouseUp: func(ev *matrix.SyntheticMouseEvent) {
				if dragging {
					ev.StopPropagation()
					setDragging(false)
				}
			},
			OnMouseLeave: func(_ *matrix.SyntheticMouseEvent) {
				if !dragging && hoverY != -1 {
					setHoverY(-1)
				}
			},
			OnWheel: func(ev *matrix.SyntheticMouseEvent) {
				ev.StopPropagation()
				switch ev.Action {
				case term.MouseWheelUp:
					emitBy(-3)
				case term.MouseWheelDown:
					emitBy(3)
				}
			},
		},
	})
}
