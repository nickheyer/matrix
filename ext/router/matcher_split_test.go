package router

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

// referenceMatchSegments is the matcher written as its definition: it tries every way of
// dividing the path among the pattern's segments and keeps the best. It takes time cubic in
// the length of the path once a pattern has several wildcards, which is why matchSegments is
// written differently; the two must agree on every input.
func referenceMatchSegments(pat []compiledSegment, pathSegs []string) (matchResult, bool) {
	type stateKey struct {
		pi int
		si int
	}
	memoFailed := make(map[stateKey]bool)

	var solve func(pi, si int) (matchResult, bool)
	solve = func(pi, si int) (matchResult, bool) {
		if pi == len(pat) && si == len(pathSegs) {
			return matchResult{}, true
		}
		if pi == len(pat) {
			return matchResult{}, false
		}
		key := stateKey{pi: pi, si: si}
		if memoFailed[key] {
			return matchResult{}, false
		}

		seg := pat[pi]
		switch seg.kind {
		case segStatic:
			if si < len(pathSegs) && decodePathSegment(pathSegs[si]) == seg.literal {
				if sub, ok := solve(pi+1, si+1); ok {
					ranks := make([]uint8, 1+len(sub.ranks))
					ranks[0] = uint8(segStatic)
					copy(ranks[1:], sub.ranks)
					return matchResult{
						params:         sub.params,
						ranks:          ranks,
						trailingUnused: sub.trailingUnused,
					}, true
				}
			}

		case segParam:
			if si < len(pathSegs) {
				if sub, ok := solve(pi+1, si+1); ok {
					params := make([]paramEntry, 1+len(sub.params))
					params[0] = paramEntry{name: seg.name, value: decodePathSegment(pathSegs[si]), seg: pi}
					copy(params[1:], sub.params)
					ranks := make([]uint8, 1+len(sub.ranks))
					ranks[0] = uint8(segParam)
					copy(ranks[1:], sub.ranks)
					return matchResult{
						params:         params,
						ranks:          ranks,
						trailingUnused: sub.trailingUnused,
					}, true
				}
			}

		case segOptional:
			var best matchResult
			found := false
			if si < len(pathSegs) {
				if sub, ok := solve(pi+1, si+1); ok {
					params := make([]paramEntry, 1+len(sub.params))
					params[0] = paramEntry{name: seg.name, value: decodePathSegment(pathSegs[si]), seg: pi}
					copy(params[1:], sub.params)
					ranks := make([]uint8, 1+len(sub.ranks))
					ranks[0] = uint8(segOptional)
					copy(ranks[1:], sub.ranks)
					best = matchResult{
						params:         params,
						ranks:          ranks,
						trailingUnused: sub.trailingUnused,
					}
					found = true
				}
			}
			if sub, ok := solve(pi+1, si); ok {
				cand := matchResult{
					params:         sub.params,
					ranks:          sub.ranks,
					trailingUnused: sub.trailingUnused + 1,
				}
				if !found || matchResultBetter(cand, best) {
					best = cand
					found = true
				}
			}
			if found {
				return best, true
			}

		case segWildcard:
			// Fast path for standard trailing wildcard.
			if pi == len(pat)-1 {
				rem := pathSegs[si:]
				decoded := make([]string, len(rem))
				ranks := make([]uint8, len(rem))
				for i, s := range rem {
					decoded[i] = decodePathSegment(s)
					ranks[i] = uint8(segWildcard)
				}
				trailing := 0
				if len(rem) == 0 {
					trailing = 1
				}
				return matchResult{
					params:         []paramEntry{{name: seg.name, value: strings.Join(decoded, "/"), seg: pi}},
					ranks:          ranks,
					trailingUnused: trailing,
				}, true
			}

			// General fallback when wildcard appears before additional segments.
			var best matchResult
			found := false
			for take := len(pathSegs) - si; take >= 0; take-- {
				sub, ok := solve(pi+1, si+take)
				if !ok {
					continue
				}
				rem := pathSegs[si : si+take]
				decoded := make([]string, len(rem))
				ranks := make([]uint8, len(rem)+len(sub.ranks))
				for i, s := range rem {
					decoded[i] = decodePathSegment(s)
					ranks[i] = uint8(segWildcard)
				}
				copy(ranks[len(rem):], sub.ranks)
				params := make([]paramEntry, 1+len(sub.params))
				params[0] = paramEntry{name: seg.name, value: strings.Join(decoded, "/"), seg: pi}
				copy(params[1:], sub.params)
				trailing := sub.trailingUnused
				if take == 0 {
					trailing++
				}
				cand := matchResult{
					params:         params,
					ranks:          ranks,
					trailingUnused: trailing,
				}
				if !found || matchResultBetter(cand, best) {
					best = cand
					found = true
				}
			}
			if found {
				return best, true
			}
		}

		memoFailed[key] = true
		return matchResult{}, false
	}

	return solve(0, 0)
}

func randomPattern(rng *rand.Rand) []compiledSegment {
	var parts []string
	for n := rng.IntN(6); n > 0; n-- {
		switch rng.IntN(7) {
		case 0, 1:
			parts = append(parts, []string{"a", "b", "c"}[rng.IntN(3)])
		case 2:
			parts = append(parts, fmt.Sprintf(":p%d", len(parts)))
		case 3:
			parts = append(parts, fmt.Sprintf(":o%d?", len(parts)))
		default:
			parts = append(parts, fmt.Sprintf("*w%d", len(parts)))
		}
	}
	return parsePatternSegments("/" + strings.Join(parts, "/"))
}

func TestMatchSegmentsAgreesWithTryingEverySplit(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 9))
	matched, simple := 0, 0
	for i := 0; i < 60000; i++ {
		pat := randomPattern(rng)
		if _, _, ok := matchSimpleSegments(pat, nil); ok {
			simple++
		}
		var segs []string
		for n := rng.IntN(9); n > 0; n-- {
			segs = append(segs, []string{"a", "b", "c", "d", "%61", "x%2Fy"}[rng.IntN(6)])
		}
		got, gotOK := matchSegments(pat, segs)
		want, wantOK := referenceMatchSegments(pat, segs)
		if gotOK != wantOK {
			t.Fatalf("pattern %+v, path %q: matched=%v, trying every split says %v", pat, segs, gotOK, wantOK)
		}
		if !gotOK {
			continue
		}
		matched++
		if !slices.Equal(got.params, want.params) || !slices.Equal(got.ranks, want.ranks) || got.trailingUnused != want.trailingUnused {
			t.Fatalf("pattern %+v, path %q:\n got %+v\nwant %+v", pat, segs, got, want)
		}
	}
	if matched < 5000 || simple < 5000 || simple > 55000 {
		t.Fatalf("%d of the random cases matched and %d had a pattern without choices; the generator no longer exercises both ways of matching", matched, simple)
	}
}

// The prefixes and suffixes of a path that a pattern matches, which place a parent route's part
// of the path, are the ones the matcher itself accepts.
func TestMatchablePrefixesAndSuffixesAgreeWithTheMatcher(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 2))
	for i := 0; i < 20000; i++ {
		pat := randomPattern(rng)
		var segs []string
		for n := rng.IntN(9); n > 0; n-- {
			segs = append(segs, []string{"a", "b", "c", "d"}[rng.IntN(4)])
		}
		prefixes, suffixes := matchablePrefixes(pat, segs), matchableSuffixes(pat, segs)
		for k := 0; k <= len(segs); k++ {
			if _, want := referenceMatchSegments(pat, segs[:k]); prefixes[k] != want {
				t.Fatalf("pattern %+v matches the first %d of %q: %v, the matcher says %v", pat, k, segs, prefixes[k], want)
			}
			if _, want := referenceMatchSegments(pat, segs[k:]); suffixes[k] != want {
				t.Fatalf("pattern %+v matches %q from %d on: %v, the matcher says %v", pat, segs, k, suffixes[k], want)
			}
		}
	}
}

// A path can come from outside the program (a deep link, a restored session). Matching it
// against a pattern with several wildcards must not take time cubic in its length: 3,000
// segments took minutes.
func TestMatchingLongPathAgainstSeveralWildcardsIsFast(t *testing.T) {
	patterns := []string{"/*a/*b/*c/z", "/*a/x/*b/y/*c/z", "/*a/:p/*b/:q?/*c/z", "/*a/x/*b/y"}
	wantOK := []bool{true, true, true, false}

	// At a length the reference can still handle, the two agree.
	short := splitPathSegments("/" + strings.Repeat("x/y/z/", 30))
	for i, pattern := range patterns {
		pat := parsePatternSegments(pattern)
		got, gotOK := matchSegments(pat, short)
		want, refOK := referenceMatchSegments(pat, short)
		if gotOK != wantOK[i] || refOK != wantOK[i] {
			t.Fatalf("%s: matched=%v, trying every split says %v, want %v", pattern, gotOK, refOK, wantOK[i])
		}
		if !slices.Equal(got.params, want.params) || !slices.Equal(got.ranks, want.ranks) || got.trailingUnused != want.trailingUnused {
			t.Fatalf("%s:\n got %+v\nwant %+v", pattern, got, want)
		}
	}

	long := "/" + strings.Repeat("x/y/z/", 1000)
	done := make(chan []bool, 1)
	go func() {
		var oks []bool
		for _, pattern := range patterns {
			_, ok := MatchPath(pattern, long)
			oks = append(oks, ok)
		}
		done <- oks
	}()
	select {
	case got := <-done:
		if !slices.Equal(got, wantOK) {
			t.Fatalf("matched %v, want %v", got, wantOK)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("still matching a 3,000-segment path after 20s")
	}
}

// A parent route's part of a long path ends where its own pattern stops and the child's begins.
func TestNestedRouteCoversItsPartOfALongPath(t *testing.T) {
	m := NewMatcher([]Route{{
		Path:     "/files/*dir",
		Children: []Route{{Path: "raw/*rest"}},
	}})
	path := "/files/" + strings.Repeat("d/", 2000) + "raw/" + strings.Repeat("r/", 2000) + "end"
	matches, ok := m.Match(path)
	if !ok || len(matches) != 2 {
		t.Fatalf("matched=%v with %d levels, want the parent and the child", ok, len(matches))
	}
	if want := "/files/" + strings.TrimSuffix(strings.Repeat("d/", 2000), "/"); matches[0].Path != want {
		t.Fatalf("the parent covers %d bytes of the path, want %d", len(matches[0].Path), len(want))
	}
	if got := matches[1].Params.Get("rest"); !strings.HasSuffix(got, "r/end") || strings.Count(got, "/") != 2000 {
		t.Fatalf("the child's wildcard holds %d segments ending in %q", strings.Count(got, "/")+1, got[max(0, len(got)-5):])
	}
}
