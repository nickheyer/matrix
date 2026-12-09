package term

import "testing"

// withTintCacheLimits runs fn against an empty tint cache with the given limits.
func withTintCacheLimits(t *testing.T, maxEntries, maxBytes int, fn func()) {
	t.Helper()
	tintCache.Lock()
	savedM, savedBytes, savedE, savedB := tintCache.m, tintCache.bytes, tintCache.maxEntries, tintCache.maxBytes
	tintCache.m, tintCache.bytes = map[tintCacheKey]*tintCacheEntry{}, 0
	tintCache.maxEntries, tintCache.maxBytes = maxEntries, maxBytes
	tintCache.Unlock()
	defer func() {
		tintCache.Lock()
		tintCache.m, tintCache.bytes, tintCache.maxEntries, tintCache.maxBytes = savedM, savedBytes, savedE, savedB
		tintCache.Unlock()
	}()
	fn()
}

func tintCacheState() (entries, bytes int) {
	tintCache.Lock()
	defer tintCache.Unlock()
	sum := 0
	for _, e := range tintCache.m {
		sum += len(e.pb.Pix)
	}
	if sum != tintCache.bytes {
		panic("tint cache byte accounting is off")
	}
	return len(tintCache.m), tintCache.bytes
}

// Eviction brings the cache under half of both limits, also when the bytes sit in a few large
// recently used variants that halving the entry count would never reach.
func TestTintCacheEvictsUntilUnderByteBudget(t *testing.T) {
	const maxBytes = 64 << 10
	withTintCacheLimits(t, 1000, maxBytes, func() {
		small := NewPixelBuffer(2, 2) // 16 bytes a variant
		big := NewPixelBuffer(64, 64) // 16 KiB a variant
		full := PixelRect{W: 2, H: 2}
		// Many small old variants...
		for i := 0; i < 40; i++ {
			tintedPixels(small, uint64(1000+i), full, 1, 2, 3, 128)
		}
		// ...then large ones until the byte limit is crossed.
		for i := 0; i < 5; i++ {
			tintedPixels(big, uint64(2000+i), PixelRect{W: 64, H: 64}, 1, 2, 3, 128)
			if _, bytes := tintCacheState(); bytes > maxBytes {
				t.Fatalf("after large variant %d the cache holds %d bytes, limit %d", i, bytes, maxBytes)
			}
		}
		entries, bytes := tintCacheState()
		if bytes > maxBytes/2+len(big.Pix) {
			t.Fatalf("eviction left %d bytes in %d entries, want about half of %d", bytes, entries, maxBytes)
		}
		// The variant added last survives its own eviction and is served from the cache.
		pb1, h1 := tintedPixels(big, 2004, PixelRect{W: 64, H: 64}, 1, 2, 3, 128)
		pb2, h2 := tintedPixels(big, 2004, PixelRect{W: 64, H: 64}, 1, 2, 3, 128)
		if pb1 != pb2 || h1 != h2 {
			t.Fatalf("the most recent variant was evicted by its own insertion")
		}
	})
}

// A variant larger than the whole budget is not cached (it could never fit), still gets the
// same identity every time, and does not push anything else out.
func TestTintCacheSkipsVariantsLargerThanBudget(t *testing.T) {
	withTintCacheLimits(t, 1000, 8<<10, func() {
		small := NewPixelBuffer(2, 2)
		for i := 0; i < 10; i++ {
			tintedPixels(small, uint64(i), PixelRect{W: 2, H: 2}, 9, 9, 9, 100)
		}
		before, _ := tintCacheState()

		huge := NewPixelBuffer(64, 64) // 16 KiB > 8 KiB budget
		huge.Pix[3] = 255
		pb1, h1 := tintedPixels(huge, 77, PixelRect{W: 64, H: 64}, 9, 9, 9, 100)
		pb2, h2 := tintedPixels(huge, 77, PixelRect{W: 64, H: 64}, 9, 9, 9, 100)
		if h1 != h2 {
			t.Fatalf("an uncached variant changed identity between calls: %x vs %x", h1, h2)
		}
		if pb1 == nil || pb2 == nil || pb1.Pix[0] == huge.Pix[0] && pb1.Pix[0] != 0 {
			t.Fatalf("uncached variant was not tinted")
		}
		after, bytes := tintCacheState()
		if after != before || bytes > 8<<10 {
			t.Fatalf("an oversized variant changed the cache: %d -> %d entries, %d bytes", before, after, bytes)
		}
	})
}

// The entry count is brought down to half its limit as well.
func TestTintCacheEvictsUntilUnderEntryBudget(t *testing.T) {
	withTintCacheLimits(t, 20, 1<<20, func() {
		small := NewPixelBuffer(2, 2)
		for i := 0; i < 21; i++ {
			tintedPixels(small, uint64(i), PixelRect{W: 2, H: 2}, 9, 9, 9, 100)
		}
		if entries, _ := tintCacheState(); entries > 10 {
			t.Fatalf("eviction left %d entries, want at most 10", entries)
		}
		// Least recently used go first: the newest are still there.
		tintCache.Lock()
		_, newest := tintCache.m[tintCacheKey{hash: 20, w: 2, h: 2, region: PixelRect{W: 2, H: 2}, r: 9, g: 9, b: 9, a: 100}]
		_, oldest := tintCache.m[tintCacheKey{hash: 0, w: 2, h: 2, region: PixelRect{W: 2, H: 2}, r: 9, g: 9, b: 9, a: 100}]
		tintCache.Unlock()
		if !newest || oldest {
			t.Fatalf("eviction is not least-recently-used: newest kept=%v, oldest kept=%v", newest, oldest)
		}
	})
}
