package router

import (
	"cmp"
	"fmt"
	"net/url"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
)

type paramEntry struct {
	name  string
	value string
	seg   int // index of the pattern segment the value was matched by
}

// Params holds ordered route path parameters extracted during route matching.
// The zero value is empty and safe to query.
type Params struct {
	entries []paramEntry
	index   map[string]int
}

func newParams(entries []paramEntry) Params {
	if len(entries) == 0 {
		return Params{}
	}
	cp := make([]paramEntry, 0, len(entries))
	idx := make(map[string]int, len(entries))
	for _, e := range entries {
		if e.name == "" {
			continue
		}
		if pos, exists := idx[e.name]; exists {
			cp[pos].value = e.value
			continue
		}
		idx[e.name] = len(cp)
		cp = append(cp, e)
	}
	if len(cp) == 0 {
		return Params{}
	}
	return Params{entries: cp, index: idx}
}

// Get returns the parameter value for name, or "" if not present.
func (p Params) Get(name string) string {
	if pos, ok := p.index[name]; ok {
		return p.entries[pos].value
	}
	return ""
}

// Has reports whether parameter name was matched on the route.
func (p Params) Has(name string) bool {
	_, ok := p.index[name]
	return ok
}

// Int parses the named route parameter as a base-10 integer.
func (p Params) Int(name string) (int, error) {
	pos, ok := p.index[name]
	if !ok {
		return 0, fmt.Errorf("router: param %q not found", name)
	}
	v, err := strconv.Atoi(p.entries[pos].value)
	if err != nil {
		return 0, fmt.Errorf("router: param %q=%q: %w", name, p.entries[pos].value, err)
	}
	return v, nil
}

// Keys returns the matched parameter names in route order.
func (p Params) Keys() []string {
	if len(p.entries) == 0 {
		return nil
	}
	out := make([]string, len(p.entries))
	for i, e := range p.entries {
		out[i] = e.name
	}
	return out
}

// Len returns the number of matched parameters.
func (p Params) Len() int {
	return len(p.entries)
}

// Map returns a defensive copy of all matched parameters as a map.
func (p Params) Map() map[string]string {
	if len(p.entries) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(p.entries))
	for _, e := range p.entries {
		out[e.name] = e.value
	}
	return out
}

// Equal reports whether p and other contain the exact same ordered parameters.
func (p Params) Equal(other Params) bool {
	if len(p.entries) != len(other.entries) {
		return false
	}
	for i := range p.entries {
		if p.entries[i] != other.entries[i] {
			return false
		}
	}
	return true
}

// Clone returns an independent copy of p.
func (p Params) Clone() Params {
	return newParams(p.entries)
}

// QueryParams provides typed read and canonical encoding helpers for URL query strings.
// The zero value is empty and safe to use.
type QueryParams struct {
	values url.Values
}

// ParseQuery parses a raw query string (with or without a leading '?') into [QueryParams].
// Malformed escape pairs are ignored gracefully so parsing never panics.
func ParseQuery(raw string) QueryParams {
	raw = strings.TrimPrefix(raw, "?")
	if raw == "" {
		return QueryParams{}
	}
	vals, _ := url.ParseQuery(raw)
	if len(vals) == 0 {
		return QueryParams{}
	}
	return QueryParams{values: vals}
}

// Get returns the first value associated with key, or "" if absent.
func (q QueryParams) Get(key string) string {
	if len(q.values) == 0 {
		return ""
	}
	return q.values.Get(key)
}

// All returns a defensive copy of all values associated with key, or nil if absent.
func (q QueryParams) All(key string) []string {
	if len(q.values) == 0 {
		return nil
	}
	src, ok := q.values[key]
	if !ok || len(src) == 0 {
		return nil
	}
	cp := make([]string, len(src))
	copy(cp, src)
	return cp
}

// Has reports whether key is present in the query string (even with an empty value).
func (q QueryParams) Has(key string) bool {
	if len(q.values) == 0 {
		return false
	}
	_, ok := q.values[key]
	return ok
}

// Int parses the first value for key as a base-10 integer.
func (q QueryParams) Int(key string) (int, error) {
	if !q.Has(key) {
		return 0, fmt.Errorf("router: query param %q not found", key)
	}
	raw := q.Get(key)
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, fmt.Errorf("router: query param %q=%q: %w", key, raw, err)
	}
	return v, nil
}

// Bool parses the first value for key as a boolean using [strconv.ParseBool].
func (q QueryParams) Bool(key string) (bool, error) {
	if !q.Has(key) {
		return false, fmt.Errorf("router: query param %q not found", key)
	}
	raw := q.Get(key)
	v, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return false, fmt.Errorf("router: query param %q=%q: %w", key, raw, err)
	}
	return v, nil
}

// Default returns the first value for key when present and non-empty, or fallback otherwise.
func (q QueryParams) Default(key, fallback string) string {
	if v := q.Get(key); v != "" {
		return v
	}
	return fallback
}

// Encode encodes the query parameters into canonical key-sorted form without a leading '?'.
func (q QueryParams) Encode() string {
	if len(q.values) == 0 {
		return ""
	}
	return q.values.Encode()
}

// Keys returns all query parameter keys in sorted order.
func (q QueryParams) Keys() []string {
	if len(q.values) == 0 {
		return nil
	}
	keys := make([]string, 0, len(q.values))
	for k := range q.values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Len returns the number of distinct query parameter keys.
func (q QueryParams) Len() int {
	return len(q.values)
}

// Values returns a defensive copy of the underlying [url.Values].
func (q QueryParams) Values() url.Values {
	if len(q.values) == 0 {
		return url.Values{}
	}
	cp := make(url.Values, len(q.values))
	for k, v := range q.values {
		vc := make([]string, len(v))
		copy(vc, v)
		cp[k] = vc
	}
	return cp
}

// Clone returns an independent deep copy of q.
func (q QueryParams) Clone() QueryParams {
	if len(q.values) == 0 {
		return QueryParams{}
	}
	return QueryParams{values: q.Values()}
}

// Equal reports whether q and other hold identical query keys and values.
func (q QueryParams) Equal(other QueryParams) bool {
	if len(q.values) != len(other.values) {
		return false
	}
	for k, v := range q.values {
		ov, ok := other.values[k]
		if !ok || !slices.Equal(v, ov) {
			return false
		}
	}
	return true
}

// Location represents a parsed router location with path, query, arbitrary state, and entry key.
type Location struct {
	Path     string      `json:"path"`
	RawQuery string      `json:"raw_query,omitempty"`
	Query    QueryParams `json:"-"`
	State    any         `json:"state,omitempty"`
	Key      string      `json:"key,omitempty"`
}

// ParseLocation parses a raw target string (for example "/users/42?tab=profile") into a normalized [Location].
func ParseLocation(raw string) Location {
	trimmed := strings.TrimSpace(raw)
	pathPart, rawQuery, _ := strings.Cut(trimmed, "?")
	normPath := normalizePath(pathPart)
	qp := ParseQuery(rawQuery)
	return Location{
		Path:     normPath,
		RawQuery: rawQuery,
		Query:    qp,
	}
}

// String formats l preserving its raw query ordering when available.
func (l Location) String() string {
	p := normalizePath(l.Path)
	if l.RawQuery != "" {
		return p + "?" + l.RawQuery
	}
	if enc := l.Query.Encode(); enc != "" {
		return p + "?" + enc
	}
	return p
}

// Canonical formats l with a normalized path and canonically sorted query string.
func (l Location) Canonical() string {
	p := normalizePath(l.Path)
	q := l.Query
	if q.Len() == 0 && l.RawQuery != "" {
		q = ParseQuery(l.RawQuery)
	}
	if enc := q.Encode(); enc != "" {
		return p + "?" + enc
	}
	return p
}

// Equal reports whether l and other have the same normalized path, query, and key.
func (l Location) Equal(other Location) bool {
	return l.Canonical() == other.Canonical() && l.Key == other.Key
}

func (l Location) normalized() Location {
	out := l
	out.Path = normalizePath(out.Path)
	if out.Query.Len() == 0 && out.RawQuery != "" {
		out.Query = ParseQuery(out.RawQuery)
	} else if out.RawQuery == "" && out.Query.Len() > 0 {
		out.RawQuery = out.Query.Encode()
	} else {
		out.Query = out.Query.Clone()
	}
	return out
}

func normalizePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	cleaned := path.Clean(p)
	if cleaned == "." || cleaned == "" || !strings.HasPrefix(cleaned, "/") {
		return "/"
	}
	return cleaned
}

func resolveRelativeLocation(basePath, to string) Location {
	trimmed := strings.TrimSpace(to)
	if trimmed == "" {
		return ParseLocation("/")
	}
	if strings.HasPrefix(trimmed, "?") {
		rawQuery := strings.TrimPrefix(trimmed, "?")
		return Location{
			Path:     normalizePath(basePath),
			RawQuery: rawQuery,
			Query:    ParseQuery(rawQuery),
		}
	}
	if strings.HasPrefix(trimmed, "/") {
		return ParseLocation(trimmed)
	}
	pathPart, rawQuery, _ := strings.Cut(trimmed, "?")
	joined := path.Join(normalizePath(basePath), pathPart)
	return Location{
		Path:     normalizePath(joined),
		RawQuery: rawQuery,
		Query:    ParseQuery(rawQuery),
	}
}

func splitPathSegments(p string) []string {
	norm := normalizePath(p)
	if norm == "/" {
		return nil
	}
	raw := strings.Split(strings.TrimPrefix(norm, "/"), "/")
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func decodePathSegment(s string) string {
	if s == "" || !strings.ContainsRune(s, '%') {
		return s
	}
	u, err := url.PathUnescape(s)
	if err != nil {
		return s
	}
	return u
}

type segmentKind uint8

const (
	segStatic   segmentKind = 4
	segParam    segmentKind = 3
	segOptional segmentKind = 2
	segWildcard segmentKind = 1
)

type compiledSegment struct {
	kind segmentKind
	// literal is the percent-decoded text of a static segment; path segments are decoded
	// before they are compared with it, so "/café" and "/caf%C3%A9" name the same route.
	literal string
	name    string
}

func parsePatternSegments(pattern string) []compiledSegment {
	trimmed := strings.TrimSpace(pattern)
	if trimmed == "" || trimmed == "/" {
		return nil
	}
	parts := strings.Split(trimmed, "/")
	out := make([]compiledSegment, 0, len(parts))
	for _, part := range parts {
		if part == "" {
			continue
		}
		if strings.HasPrefix(part, "*") {
			name := strings.TrimPrefix(part, "*")
			if name == "" {
				name = "*"
			}
			out = append(out, compiledSegment{kind: segWildcard, name: name})
			continue
		}
		if strings.HasPrefix(part, ":") {
			if strings.HasSuffix(part, "?") && len(part) > 2 {
				name := part[1 : len(part)-1]
				out = append(out, compiledSegment{kind: segOptional, name: name})
				continue
			}
			if len(part) > 1 && !strings.HasSuffix(part, "?") {
				out = append(out, compiledSegment{kind: segParam, name: part[1:]})
				continue
			}
		}
		out = append(out, compiledSegment{kind: segStatic, literal: decodePathSegment(part)})
	}
	return out
}

func joinPatterns(parent, child string) string {
	c := strings.TrimSpace(child)
	if c == "" || c == "/" {
		return normalizePath(parent)
	}
	c = strings.TrimPrefix(c, "/")
	p := normalizePath(parent)
	if p == "/" {
		return normalizePath("/" + c)
	}
	return normalizePath(p + "/" + c)
}

// Match represents a matched route pattern and its extracted path parameters.
type Match struct {
	Pattern string
	Path    string
	Params  Params
	Name    string
	Title   string
	Meta    map[string]any
	Route   Route
}

// MatchPath matches a single route pattern against path and returns the extracted [Match].
func MatchPath(pattern, targetPath string) (*Match, bool) {
	loc := ParseLocation(targetPath)
	segs := parsePatternSegments(pattern)
	pathSegs := splitPathSegments(loc.Path)
	res, ok := matchSegments(segs, pathSegs)
	if !ok {
		return nil, false
	}
	normPat := normalizePath(pattern)
	if strings.TrimSpace(pattern) == "*" {
		normPat = "/*"
	}
	return &Match{
		Pattern: normPat,
		Path:    loc.Path,
		Params:  newParams(res.params),
	}, true
}

type matchResult struct {
	params         []paramEntry
	ranks          []uint8
	trailingUnused int
}

func matchResultBetter(a, b matchResult) bool {
	limit := min(len(a.ranks), len(b.ranks))
	for i := 0; i < limit; i++ {
		if a.ranks[i] != b.ranks[i] {
			return a.ranks[i] > b.ranks[i]
		}
	}
	if len(a.ranks) != len(b.ranks) {
		return len(a.ranks) > len(b.ranks)
	}
	return a.trailingUnused < b.trailingUnused
}

// matchCell is the best way to match the rest of a pattern against the rest of a path from one
// state of matchSegments. The ranks of that match are not stored: head is the first of them and
// tail names the others by their class among the matches that start one path segment later,
// numbered so that a higher class is a lexicographically greater list of ranks.
type matchCell struct {
	ok       bool
	head     uint8
	tail     int32
	trailing int32
	class    int32 // class of (head, tail) among the cells of the same path position
}

// betterCell is matchResultBetter for two matches that start at the same path position (their
// rank lists are equally long).
func betterCell(a, b matchCell) bool {
	if a.head != b.head {
		return a.head > b.head
	}
	if a.tail != b.tail {
		return a.tail > b.tail
	}
	return a.trailing < b.trailing
}

const (
	matchNone uint8 = iota
	matchEnd        // pattern and path are both used up
	matchTake       // the pattern segment takes the path segment
	matchSkip       // the pattern segment is left: an optional that is absent, a wildcard that ends
)

// matchSegments matches a whole pattern against a whole path and returns the best match: the one
// whose ranks (one per path segment, by the kind of pattern segment that took it) compare
// highest, then the one with the fewest pattern segments left empty. Where two ways of dividing
// the path are equally good, the earlier wildcard or optional takes more.
//
// A path can be long and come from outside the program, so the divisions are not tried one by
// one. A state is a pattern position, a path position and, for a wildcard, whether it has taken
// a segment yet; every state has at most two moves, take the next path segment or leave the
// pattern segment. The best move of every state is worked out from the end of the path to its
// start, which takes time proportional to len(pat) * len(pathSegs).
func matchSegments(pat []compiledSegment, pathSegs []string) (matchResult, bool) {
	n, np := len(pathSegs), len(pat)
	if res, ok, simple := matchSimpleSegments(pat, pathSegs); simple {
		return res, ok
	}
	decoded := make([]string, n)
	for i, s := range pathSegs {
		decoded[i] = decodePathSegment(s)
	}

	// Two cells per pattern position: index 1 is a wildcard that has already taken a segment.
	width := 2 * (np + 1)
	moves := make([]uint8, (n+1)*width)
	cur, next := make([]matchCell, width), make([]matchCell, width)
	order := make([]int, 0, width)
	for si := n; si >= 0; si-- {
		row := moves[si*width : (si+1)*width]
		for pi := np; pi >= 0; pi-- {
			if pi == np {
				cur[pi*2], cur[pi*2+1] = matchCell{}, matchCell{}
				if si == n {
					cur[pi*2] = matchCell{ok: true}
					row[pi*2] = matchEnd
				}
				continue
			}
			seg := pat[pi]
			after := cur[(pi+1)*2] // the rest of the pattern from this same path position
			for used := 0; used < 2; used++ {
				var take, skip matchCell
				if seg.kind == segWildcard {
					if si < n {
						if t := next[pi*2+1]; t.ok {
							take = matchCell{ok: true, head: uint8(segWildcard), tail: t.class, trailing: t.trailing}
						}
					}
					if after.ok {
						skip = after
						if used == 0 {
							skip.trailing++
						}
					}
				} else if used == 0 {
					if si < n && (seg.kind != segStatic || decoded[si] == seg.literal) {
						if t := next[(pi+1)*2]; t.ok {
							take = matchCell{ok: true, head: uint8(seg.kind), tail: t.class, trailing: t.trailing}
						}
					}
					if seg.kind == segOptional && after.ok {
						skip = after
						skip.trailing++
					}
				}
				switch {
				case take.ok && !(skip.ok && betterCell(skip, take)):
					cur[pi*2+used], row[pi*2+used] = take, matchTake
				case skip.ok:
					cur[pi*2+used], row[pi*2+used] = skip, matchSkip
				default:
					cur[pi*2+used] = matchCell{}
				}
			}
		}
		// Number the rank lists of this path position in ascending order for the position before.
		order = order[:0]
		for i := range cur {
			if cur[i].ok {
				order = append(order, i)
			}
		}
		slices.SortFunc(order, func(a, b int) int {
			if c := cmp.Compare(cur[a].head, cur[b].head); c != 0 {
				return c
			}
			return cmp.Compare(cur[a].tail, cur[b].tail)
		})
		class := int32(0)
		for k, i := range order {
			if k > 0 {
				if prev := cur[order[k-1]]; prev.head != cur[i].head || prev.tail != cur[i].tail {
					class++
				}
			}
			cur[i].class = class
		}
		cur, next = next, cur
	}
	if moves[0] == matchNone {
		return matchResult{}, false
	}

	// Walk the chosen moves from the start to collect the parameters and ranks.
	res := matchResult{ranks: make([]uint8, 0, n)}
	pi, si, used := 0, 0, 0
	wildStart := 0
	for {
		move := moves[si*width+pi*2+used]
		if move == matchEnd {
			return res, true
		}
		seg := pat[pi]
		if move == matchTake {
			res.ranks = append(res.ranks, uint8(seg.kind))
			switch seg.kind {
			case segParam, segOptional:
				res.params = append(res.params, paramEntry{name: seg.name, value: decoded[si], seg: pi})
			case segWildcard:
				if used == 0 {
					wildStart = si
				}
			}
			si++
			if seg.kind == segWildcard {
				used = 1
			} else {
				pi++
			}
			continue
		}
		// The segment is left.
		if seg.kind == segWildcard {
			value := ""
			if used == 1 {
				value = strings.Join(decoded[wildStart:si], "/")
			} else {
				res.trailingUnused++
			}
			res.params = append(res.params, paramEntry{name: seg.name, value: value, seg: pi})
		} else {
			res.trailingUnused++
		}
		pi, used = pi+1, 0
	}
}

// matchSimpleSegments matches the patterns that leave nothing to choose, which is nearly all of
// them: static and parameter segments, with at most a wildcard at the very end. simple is false
// for any other pattern.
func matchSimpleSegments(pat []compiledSegment, pathSegs []string) (res matchResult, ok, simple bool) {
	fixed := len(pat)
	for i, seg := range pat {
		switch {
		case seg.kind == segOptional:
			return matchResult{}, false, false
		case seg.kind == segWildcard && i != len(pat)-1:
			return matchResult{}, false, false
		case seg.kind == segWildcard:
			fixed--
		}
	}
	n := len(pathSegs)
	if n < fixed || (n > fixed && fixed == len(pat)) {
		return matchResult{}, false, true
	}
	res.ranks = make([]uint8, n)
	for i, seg := range pat[:fixed] {
		value := decodePathSegment(pathSegs[i])
		if seg.kind == segStatic {
			if value != seg.literal {
				return matchResult{}, false, true
			}
		} else {
			res.params = append(res.params, paramEntry{name: seg.name, value: value, seg: i})
		}
		res.ranks[i] = uint8(seg.kind)
	}
	if fixed < len(pat) {
		rest := make([]string, n-fixed)
		for i := range rest {
			rest[i] = decodePathSegment(pathSegs[fixed+i])
			res.ranks[fixed+i] = uint8(segWildcard)
		}
		if len(rest) == 0 {
			res.trailingUnused = 1
		}
		res.params = append(res.params, paramEntry{name: pat[fixed].name, value: strings.Join(rest, "/"), seg: fixed})
	}
	return res, true, true
}

// matchablePrefixes reports for every k whether pat matches the first k of the (decoded) path
// segments as a whole.
func matchablePrefixes(pat []compiledSegment, segs []string) []bool {
	n := len(segs)
	cur, next := make([]bool, n+1), make([]bool, n+1)
	cur[0] = true
	for _, seg := range pat {
		clear(next)
		switch seg.kind {
		case segWildcard:
			seen := false
			for s := 0; s <= n; s++ {
				seen = seen || cur[s]
				next[s] = seen
			}
		default:
			for s := 0; s <= n; s++ {
				if !cur[s] {
					continue
				}
				if seg.kind == segOptional {
					next[s] = true
				}
				if s < n && (seg.kind != segStatic || segs[s] == seg.literal) {
					next[s+1] = true
				}
			}
		}
		cur, next = next, cur
	}
	return cur
}

// matchableSuffixes reports for every k whether pat matches the (decoded) path segments from
// the k-th on as a whole.
func matchableSuffixes(pat []compiledSegment, segs []string) []bool {
	n := len(segs)
	cur, next := make([]bool, n+1), make([]bool, n+1)
	cur[n] = true
	for pi := len(pat) - 1; pi >= 0; pi-- {
		seg := pat[pi]
		clear(next)
		switch seg.kind {
		case segWildcard:
			seen := false
			for s := n; s >= 0; s-- {
				seen = seen || cur[s]
				next[s] = seen
			}
		default:
			for s := 0; s <= n; s++ {
				if seg.kind == segOptional && cur[s] {
					next[s] = true
				}
				if s < n && cur[s+1] && (seg.kind != segStatic || segs[s] == seg.literal) {
					next[s] = true
				}
			}
		}
		cur, next = next, cur
	}
	return cur
}

type compiledNode struct {
	route        Route
	routeKey     string
	fullPattern  string
	segments     []compiledSegment
	patternRanks []uint8
	hasWildcard  bool
	segCount     int
	parent       *compiledNode
	matchable    bool
	order        int
	childCount   int // len(route.Children) when the node was compiled
}

type routeCandidate struct {
	chain []*compiledNode
	res   matchResult
	leaf  *compiledNode
	order int
}

// Matcher compiles a hierarchical [Route] tree for fast, specificity-ranked path matching.
type Matcher struct {
	// nodes holds every route of the tree in the order they are compiled (a parent before
	// its children); candidates the ones a path can end at.
	nodes      []*compiledNode
	candidates []*compiledNode
	// keepAlive holds the route keys of every KeepAlive route (leaf or layout).
	keepAlive map[string]bool
}

// NewMatcher compiles routes into a specificity-ranked [Matcher].
func NewMatcher(routes []Route) *Matcher {
	m := &Matcher{}
	patternCounts := make(map[string]int)
	order := 0

	var compile func(list []Route, parent *compiledNode)
	compile = func(list []Route, parent *compiledNode) {
		for _, r := range list {
			var fullPattern string
			var segs []compiledSegment
			if parent == nil {
				if strings.TrimSpace(r.Path) == "*" {
					fullPattern = "/*"
					segs = parsePatternSegments(r.Path)
				} else {
					fullPattern = normalizePath(r.Path)
					segs = parsePatternSegments(r.Path)
				}
			} else {
				trimmed := strings.TrimSpace(r.Path)
				if trimmed == "" || trimmed == "/" {
					fullPattern = parent.fullPattern
					segs = slices.Clone(parent.segments)
				} else {
					fullPattern = joinPatterns(parent.fullPattern, trimmed)
					childSegs := parsePatternSegments(trimmed)
					segs = make([]compiledSegment, 0, len(parent.segments)+len(childSegs))
					segs = append(segs, parent.segments...)
					segs = append(segs, childSegs...)
				}
			}

			// Parents are counted before their children, so an index route (which shares its
			// parent's pattern) is always numbered here too.
			patternCounts[fullPattern]++
			count := patternCounts[fullPattern]
			routeKey := fullPattern
			if count > 1 {
				routeKey = fmt.Sprintf("%s#%d", fullPattern, count)
			}

			patRanks := make([]uint8, len(segs))
			hasWild := false
			for si, seg := range segs {
				patRanks[si] = uint8(seg.kind)
				if seg.kind == segWildcard {
					hasWild = true
				}
			}

			node := &compiledNode{
				route:        r,
				routeKey:     routeKey,
				fullPattern:  fullPattern,
				segments:     segs,
				patternRanks: patRanks,
				hasWildcard:  hasWild,
				segCount:     len(segs),
				parent:       parent,
				matchable:    routeMatchable(r),
				order:        order,
				childCount:   len(r.Children),
			}
			order++
			m.nodes = append(m.nodes, node)
			if r.KeepAlive {
				if m.keepAlive == nil {
					m.keepAlive = make(map[string]bool)
				}
				m.keepAlive[routeKey] = true
			}

			if len(r.Children) > 0 {
				compile(r.Children, node)
			}
			if node.matchable {
				m.candidates = append(m.candidates, node)
			}
		}
	}

	compile(routes, nil)
	return m
}

// routeMatchable reports whether a path can end at r: at a leaf, or at a layout that renders
// something itself or redirects.
func routeMatchable(r Route) bool {
	return len(r.Children) == 0 || r.Component != nil || r.Redirect != ""
}

// sameShape reports whether routes compile to this matcher's structure: the same tree of the
// same paths, with the same routes kept alive and the same ones matchable. Everything else
// about a route (its component, guards, redirect target, title, name, metadata) is carried
// by the matcher but does not shape it.
func (m *Matcher) sameShape(routes []Route) bool {
	i := 0
	var same func(list []Route) bool
	same = func(list []Route) bool {
		for _, r := range list {
			if i >= len(m.nodes) {
				return false
			}
			n := m.nodes[i]
			i++
			if r.Path != n.route.Path || r.KeepAlive != n.route.KeepAlive ||
				len(r.Children) != n.childCount || routeMatchable(r) != n.matchable {
				return false
			}
			if !same(r.Children) {
				return false
			}
		}
		return true
	}
	return m != nil && same(routes) && i == len(m.nodes)
}

// withRoutes returns a matcher for routes, which must have this matcher's shape (see
// sameShape): the compiled patterns are shared and only the routes themselves are taken
// anew - the closures of a route table that is written out in a render function are new
// with every render, its paths are not. The receiver is left as it is (a navigation may be
// reading it).
func (m *Matcher) withRoutes(routes []Route) *Matcher {
	out := &Matcher{
		nodes:      make([]*compiledNode, 0, len(m.nodes)),
		candidates: make([]*compiledNode, 0, len(m.candidates)),
		keepAlive:  m.keepAlive,
	}
	i := 0
	var walk func(list []Route, parent *compiledNode)
	walk = func(list []Route, parent *compiledNode) {
		for _, r := range list {
			node := new(compiledNode)
			*node = *m.nodes[i]
			i++
			node.route, node.parent = r, parent
			out.nodes = append(out.nodes, node)
			if len(r.Children) > 0 {
				walk(r.Children, node)
			}
			if node.matchable {
				out.candidates = append(out.candidates, node)
			}
		}
	}
	walk(routes, nil)
	return out
}

// Match resolves targetPath against the compiled route tree, returning the ordered chain of
// matched routes from root layout to leaf route (plus accumulated params at each level).
func (m *Matcher) Match(targetPath string) ([]Match, bool) {
	compiled, ok := m.matchCompiled(targetPath)
	if !ok {
		return nil, false
	}
	out := make([]Match, len(compiled))
	for i, cm := range compiled {
		out[i] = cm.match
	}
	return out, true
}

func (m *Matcher) matchCompiled(targetPath string) ([]compiledMatch, bool) {
	if m == nil || len(m.candidates) == 0 {
		return nil, false
	}
	loc := ParseLocation(targetPath)
	pathSegs := splitPathSegments(loc.Path)

	var best *routeCandidate
	for _, candNode := range m.candidates {
		res, ok := matchSegments(candNode.segments, pathSegs)
		if !ok {
			continue
		}
		chain := buildNodeChain(candNode)
		rc := &routeCandidate{
			chain: chain,
			res:   res,
			leaf:  candNode,
			order: candNode.order,
		}
		if best == nil || candidateBetter(rc, best) {
			best = rc
		}
	}
	if best == nil {
		return nil, false
	}

	out := make([]compiledMatch, len(best.chain))
	allParams := newParams(best.res.params)
	for i, n := range best.chain {
		var segPath string
		if i == len(best.chain)-1 {
			segPath = loc.Path
		} else {
			segPath = concretePrefixPath(n, best.chain[len(best.chain)-1], pathSegs)
		}
		levelParams := allParams
		if i < len(best.chain)-1 {
			levelParams = prefixParams(n, best.res.params)
		}
		out[i] = compiledMatch{
			node: n,
			match: Match{
				Pattern: n.fullPattern,
				Path:    segPath,
				Params:  levelParams,
				Name:    n.route.Name,
				Title:   n.route.Title,
				Meta:    n.route.Meta,
				Route:   n.route,
			},
			allParams: allParams,
		}
	}
	return out, true
}

type compiledMatch struct {
	node      *compiledNode
	match     Match
	allParams Params
}

func buildNodeChain(leaf *compiledNode) []*compiledNode {
	depth := 0
	for cur := leaf; cur != nil; cur = cur.parent {
		depth++
	}
	chain := make([]*compiledNode, depth)
	cur := leaf
	for i := depth - 1; i >= 0; i-- {
		chain[i] = cur
		cur = cur.parent
	}
	return chain
}

func candidateBetter(a, b *routeCandidate) bool {
	limit := min(len(a.res.ranks), len(b.res.ranks))
	for i := 0; i < limit; i++ {
		if a.res.ranks[i] != b.res.ranks[i] {
			return a.res.ranks[i] > b.res.ranks[i]
		}
	}
	if len(a.res.ranks) != len(b.res.ranks) {
		return len(a.res.ranks) > len(b.res.ranks)
	}
	aExact := a.res.trailingUnused == 0
	bExact := b.res.trailingUnused == 0
	if aExact != bExact {
		return aExact
	}
	if a.leaf != nil && b.leaf != nil && a.leaf.hasWildcard != b.leaf.hasWildcard {
		return !a.leaf.hasWildcard
	}
	if a.res.trailingUnused != b.res.trailingUnused {
		return a.res.trailingUnused < b.res.trailingUnused
	}
	if a.leaf != nil && b.leaf != nil {
		pLimit := min(len(a.leaf.patternRanks), len(b.leaf.patternRanks))
		for i := 0; i < pLimit; i++ {
			if a.leaf.patternRanks[i] != b.leaf.patternRanks[i] {
				return a.leaf.patternRanks[i] > b.leaf.patternRanks[i]
			}
		}
		if len(a.leaf.patternRanks) != len(b.leaf.patternRanks) {
			return len(a.leaf.patternRanks) < len(b.leaf.patternRanks)
		}
	}
	if len(a.chain) != len(b.chain) {
		return len(a.chain) > len(b.chain)
	}
	return a.order < b.order
}

// concretePrefixPath is the part of the path that n, an ancestor of the matched leaf, covers:
// the longest prefix that n's own pattern matches while the rest of the leaf's pattern matches
// the remainder.
func concretePrefixPath(n, leaf *compiledNode, pathSegs []string) string {
	if n.segCount == 0 {
		return "/"
	}
	decoded := make([]string, len(pathSegs))
	for i, s := range pathSegs {
		decoded[i] = decodePathSegment(s)
	}
	prefixes := matchablePrefixes(n.segments, decoded)
	suffixes := matchableSuffixes(leaf.segments[n.segCount:], decoded)
	for k := len(pathSegs); k >= 0; k-- {
		if !prefixes[k] || !suffixes[k] {
			continue
		}
		if k == 0 {
			return "/"
		}
		return "/" + strings.Join(pathSegs[:k], "/")
	}
	limit := min(n.segCount, len(pathSegs))
	if limit == 0 {
		return "/"
	}
	return "/" + strings.Join(pathSegs[:limit], "/")
}

// prefixParams returns the parameters of n, an ancestor of the matched leaf: those matched by
// the segments of n's own pattern, which are the first n.segCount of the leaf's. They are told
// apart by segment, not by name: a route further down may use a parameter name again
// ("/users/:id/posts/:id"), and its value belongs to that route, not to the ancestor.
func prefixParams(n *compiledNode, all []paramEntry) Params {
	if len(all) == 0 || n.segCount == 0 {
		return Params{}
	}
	var out []paramEntry
	for _, e := range all {
		if e.seg < n.segCount {
			out = append(out, e)
		}
	}
	return newParams(out)
}

func splitRedirectTarget(pattern string) (pathPart, rawQuery string, hasQ bool) {
	if idx := strings.Index(pattern, "??"); idx >= 0 {
		// Explicit "?rawQuery" immediately after an optional param like "/target/:sec??tab=1".
		return pattern[:idx+1], pattern[idx+2:], true
	}
	for i := 0; i < len(pattern); i++ {
		if pattern[i] != '?' {
			continue
		}
		// Check whether this '?' terminates a ":name?" optional path token.
		segStart := strings.LastIndexByte(pattern[:i], '/') + 1
		isOptionalToken := segStart < i && pattern[segStart] == ':' && (i+1 == len(pattern) || pattern[i+1] == '/')
		if isOptionalToken {
			continue
		}
		return pattern[:i], pattern[i+1:], true
	}
	return pattern, "", false
}

// interpolateRedirect fills the parameters of the redirecting route into its Redirect target:
// ":name" and ":name?" segments, and "*name" or a bare "*" for the wildcard's remainder. The
// target stays the kind of target it is - one that starts with "/" is absolute, any other is
// relative to the path that is being redirected (see resolveRelativeLocation).
func interpolateRedirect(pattern string, params Params) string {
	if pattern == "" || !strings.ContainsAny(pattern, ":*") {
		return pattern
	}
	pathPart, rawQuery, hasQ := splitRedirectTarget(pattern)
	parts := strings.Split(pathPart, "/")
	for i, part := range parts {
		if strings.HasPrefix(part, "*") {
			name := part[1:]
			if name == "" {
				name = "*" // an unnamed wildcard is matched under this name
			}
			if params.Has(name) {
				// The value is the decoded remainder of the matched path: escape each of its
				// segments again so characters such as '?', '#' and '%' stay part of the path.
				segs := strings.Split(params.Get(name), "/")
				for j, s := range segs {
					segs[j] = url.PathEscape(s)
				}
				parts[i] = strings.Join(segs, "/")
			} else {
				parts[i] = ""
			}
		} else if strings.HasPrefix(part, ":") && len(part) > 1 {
			name := strings.TrimSuffix(part[1:], "?")
			if params.Has(name) {
				parts[i] = url.PathEscape(params.Get(name))
			} else if strings.HasSuffix(part, "?") {
				parts[i] = ""
			}
		}
	}
	joined := strings.Join(parts, "/")
	if strings.HasPrefix(strings.TrimSpace(pathPart), "/") {
		joined = normalizePath(joined)
	} else {
		// Relative: cleaned of the empty segments that parameters without a value leave, and
		// left relative ("." is the redirected path itself).
		joined = path.Clean(joined)
	}
	if hasQ {
		return joined + "?" + rawQuery
	}
	return joined
}
