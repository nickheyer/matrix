package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const totalRows = 1_000_000

var (
	serviceNames = [...]string{
		"api-gateway",
		"auth-edge",
		"fiber-worker",
		"ledger-core",
		"search-idx",
		"stream-ingest",
		"ml-ranker",
		"cache-mesh",
		"telemetry-agg",
		"billing-sync",
	}
	regionNames = [...]string{
		"us-west-2",
		"us-east-1",
		"eu-central-1",
		"ap-northeast-1",
		"sa-east-1",
	}
	statusNames = [...]string{
		"HEALTHY",
		"SCALING",
		"DEGRADED",
		"CRITICAL",
	}
	statusNamesLower = [...]string{
		"healthy",
		"scaling",
		"degraded",
		"critical",
	}
)

type rowMeta struct {
	serviceIdx uint8
	regionIdx  uint8
}

type rowSnapshot struct {
	id         int
	serviceIdx uint8
	regionIdx  uint8
	statusIdx  uint8
	cpuX10     int
	memMB      int
	latX10     int
	reqPerSec  int
	epoch      uint8
}

func (r rowSnapshot) serviceName() string {
	return fmt.Sprintf("%s-%03d", serviceNames[r.serviceIdx], r.id&255)
}

func (r rowSnapshot) regionName() string {
	return regionNames[r.regionIdx]
}

// dataset holds 1,000,000 rows in compact atomic-packed memory for lock-free UI reads
// and off-UI high-frequency mutations without blocking frame rendering.
type dataset struct {
	meta       []rowMeta
	metrics    []uint64
	mutations  atomic.Uint64
	rngState   uint64
	randomSeed uint64
}

type mutateMode int

const (
	mutateRandom mutateMode = iota
	mutateTop
	mutateBottom
)

func packMetrics(statusIdx uint8, cpuX10, memMB, latX10, reqPerSec int, epoch uint8) uint64 {
	s := uint64(statusIdx & 0x3)
	c := uint64(max(0, min(1000, cpuX10)))
	m := uint64(max(0, min(8191, memMB)))
	l := uint64(max(0, min(5000, latX10)))
	q := uint64(max(0, min(262143, reqPerSec)))
	e := uint64(epoch)
	return s | (c << 2) | (m << 12) | (l << 25) | (q << 38) | (e << 56)
}

func unpackMetrics(v uint64) (statusIdx uint8, cpuX10, memMB, latX10, reqPerSec int, epoch uint8) {
	statusIdx = uint8(v & 0x3)
	cpuX10 = int((v >> 2) & 0x3FF)
	memMB = int((v >> 12) & 0x1FFF)
	latX10 = int((v >> 25) & 0x1FFF)
	reqPerSec = int((v >> 38) & 0x3FFFF)
	epoch = uint8(v >> 56)
	return
}

func nextXor64(s uint64) uint64 {
	s ^= s << 13
	s ^= s >> 7
	s ^= s << 17
	return s
}

func newDataset(n int) *dataset {
	ds := &dataset{
		meta:       make([]rowMeta, n),
		metrics:    make([]uint64, n),
		rngState:   0x9E3779B97F4A7C15,
		randomSeed: 0x3C6EF372FE94F82B,
	}
	r := uint64(0x517CC1B727220A95)
	for i := range n {
		r = nextXor64(r)
		svc := uint8(i % len(serviceNames))
		reg := uint8((i / len(serviceNames)) % len(regionNames))
		ds.meta[i] = rowMeta{serviceIdx: svc, regionIdx: reg}

		bucket := r & 0xFF
		var st uint8
		var cpu, lat, req int
		switch {
		case bucket < 168: // ~65% HEALTHY
			st = 0
			cpu = 40 + int(r>>8)%560
			lat = 12 + int(r>>18)%240
			req = 800 + int(r>>28)%18000
		case bucket < 204: // ~14% SCALING
			st = 1
			cpu = 380 + int(r>>8)%340
			lat = 140 + int(r>>18)%280
			req = 4000 + int(r>>28)%32000
		case bucket < 236: // ~13% DEGRADED
			st = 2
			cpu = 560 + int(r>>8)%290
			lat = 340 + int(r>>18)%620
			req = 1200 + int(r>>28)%14000
		default: // ~8% CRITICAL
			st = 3
			cpu = 820 + int(r>>8)%179
			lat = 920 + int(r>>18)%2600
			req = 200 + int(r>>28)%9000
		}
		mem := 128 + int((r>>40)%3968)
		ds.metrics[i] = packMetrics(st, cpu, mem, lat, req, 0)
	}
	return ds
}

func (ds *dataset) len() int {
	return len(ds.meta)
}

func (ds *dataset) rowAt(idx int) rowSnapshot {
	m := ds.meta[idx]
	st, cpu, mem, lat, req, ep := unpackMetrics(atomic.LoadUint64(&ds.metrics[idx]))
	return rowSnapshot{
		id:         idx + 1,
		serviceIdx: m.serviceIdx,
		regionIdx:  m.regionIdx,
		statusIdx:  st,
		cpuX10:     cpu,
		memMB:      mem,
		latX10:     lat,
		reqPerSec:  req,
		epoch:      ep,
	}
}

func (ds *dataset) mutateRow(idx int, epoch uint8) {
	v := atomic.LoadUint64(&ds.metrics[idx])
	st, cpu, mem, lat, req, _ := unpackMetrics(v)
	r := nextXor64(ds.rngState ^ uint64(idx+1))
	ds.rngState = r

	deltaCPU := int(int64(r%81) - 40)
	deltaLat := int(int64((r>>8)%101) - 50)
	deltaReq := int(int64((r>>16)%601) - 300)

	cpu = max(10, min(999, cpu+deltaCPU))
	lat = max(5, min(4800, lat+deltaLat))
	req = max(50, min(250000, req+deltaReq))

	if cpu >= 850 || lat >= 1100 {
		st = 3
	} else if cpu >= 580 || lat >= 380 {
		st = 2
	} else if req >= 18000 {
		st = 1
	} else {
		st = 0
	}

	atomic.StoreUint64(&ds.metrics[idx], packMetrics(st, cpu, mem, lat, req, epoch))
}

func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

func coprimeStep(n int) int {
	if n <= 2 {
		return 1
	}
	step := int(uint64(n) * 6180339887 / 10000000000)
	if step < 1 {
		step = 1
	}
	for gcd(step, n) != 1 {
		step++
		if step >= n {
			step = 1
		}
	}
	return step
}

// mutateBatch atomically updates count rows within the selected target pool of the dataset.
// targetRows sets the pool size (clamped to [1, visLen]), and mode picks whether that pool
// consists of random positions across the table, the top rows, or the bottom rows.
func (ds *dataset) mutateBatch(count int, targetRows int, mode mutateMode, visible []int, epoch uint8) {
	n := len(ds.meta)
	if n == 0 || count <= 0 {
		return
	}
	visLen := n
	if visible != nil {
		visLen = len(visible)
	}
	if visLen <= 0 {
		return
	}
	pool := max(1, min(visLen, targetRows))
	step := uint64(1)
	if mode == mutateRandom {
		step = uint64(coprimeStep(visLen))
	}
	seed := ds.randomSeed % uint64(visLen)
	uVisLen := uint64(visLen)

	r := ds.rngState
	for range count {
		r = nextXor64(r)
		slot := int(r % uint64(pool))
		var vPos int
		switch mode {
		case mutateTop:
			vPos = slot
		case mutateBottom:
			vPos = (visLen - pool) + slot
		default:
			vPos = int((uint64(slot)*step + seed) % uVisLen)
		}
		rowIdx := vPos
		if visible != nil {
			rowIdx = visible[vPos]
		}
		ds.mutateRow(rowIdx, epoch)
	}
	ds.rngState = r
	ds.mutations.Add(uint64(count))
}

func (ds *dataset) totalMutations() uint64 {
	return ds.mutations.Load()
}

type tokenMatcher struct {
	raw      string
	svcMask  uint16
	regMask  uint8
	statMask uint8
	fastOnly bool
}

func compileTokens(query string) []tokenMatcher {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	if len(fields) == 0 {
		return nil
	}
	matchers := make([]tokenMatcher, len(fields))
	for ti, tok := range fields {
		var m tokenMatcher
		m.raw = tok
		for i, name := range serviceNames {
			if strings.Contains(name, tok) {
				m.svcMask |= 1 << i
			}
		}
		for i, name := range regionNames {
			if strings.Contains(name, tok) {
				m.regMask |= 1 << i
			}
		}
		for i, name := range statusNamesLower {
			if strings.Contains(name, tok) {
				m.statMask |= 1 << i
			}
		}
		m.fastOnly = m.svcMask != 0 || m.regMask != 0 || m.statMask != 0
		matchers[ti] = m
	}
	// Evaluate immutable metadata-only matchers first so non-matching rows skip
	// atomic metric loads and fallback string formatting.
	for i := 1; i < len(matchers); i++ {
		cur := matchers[i]
		curRank := matcherRank(cur)
		j := i - 1
		for j >= 0 && matcherRank(matchers[j]) > curRank {
			matchers[j+1] = matchers[j]
			j--
		}
		matchers[j+1] = cur
	}
	return matchers
}

func matcherRank(m tokenMatcher) int {
	if m.fastOnly && m.statMask == 0 {
		return 0
	}
	if m.fastOnly {
		return 1
	}
	return 2
}

func (ds *dataset) matchRow(idx int, matchers []tokenMatcher) bool {
	meta := ds.meta[idx]
	statusLoaded := false
	var st uint8
	for _, m := range matchers {
		if (m.svcMask&(1<<meta.serviceIdx)) != 0 ||
			(m.regMask&(1<<meta.regionIdx)) != 0 {
			continue
		}
		if m.statMask != 0 {
			if !statusLoaded {
				st = uint8(atomic.LoadUint64(&ds.metrics[idx]) & 0x3)
				statusLoaded = true
			}
			if (m.statMask & (1 << st)) != 0 {
				continue
			}
		}
		if m.fastOnly {
			return false
		}
		// Fallback for numeric ID or service suffix searches (e.g., "1000", "#42", "099").
		needle := strings.TrimPrefix(m.raw, "#")
		idStr := strconv.Itoa(idx + 1)
		if strings.Contains(idStr, needle) {
			continue
		}
		fullSvc := fmt.Sprintf("%s-%03d", serviceNames[meta.serviceIdx], (idx+1)&255)
		if strings.Contains(fullSvc, m.raw) {
			continue
		}
		return false
	}
	return true
}

// queryAndSort filters and sorts up to 1,000,000 rows off the UI thread.
func (ds *dataset) queryAndSort(ctx context.Context, query, sortKey string, sortDesc bool) ([]int, time.Duration, error) {
	start := time.Now()
	n := len(ds.meta)
	matchers := compileTokens(query)

	if len(matchers) == 0 && sortKey == "id" && !sortDesc {
		return nil, 0, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}

	var idxs []int
	if len(matchers) == 0 {
		idxs = make([]int, n)
		for i := range n {
			idxs[i] = i
		}
	} else {
		idxs = make([]int, 0, 1024)
		for i := range n {
			if (i & 0xFFF) == 0 {
				if err := ctx.Err(); err != nil {
					return nil, 0, err
				}
			}
			if ds.matchRow(i, matchers) {
				idxs = append(idxs, i)
			}
		}
	}

	if len(idxs) > 1 && (sortKey != "id" || sortDesc) {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		ds.sortIndices(idxs, sortKey, sortDesc)
	}
	return idxs, time.Since(start), nil
}

func (ds *dataset) sortIndices(idxs []int, sortKey string, desc bool) {
	switch sortKey {
	case "id":
		if desc {
			for i, j := 0, len(idxs)-1; i < j; i, j = i+1, j-1 {
				idxs[i], idxs[j] = idxs[j], idxs[i]
			}
		}
	case "service":
		countingSortByBucket(idxs, len(serviceNames), desc, func(row int) int {
			return int(ds.meta[row].serviceIdx)
		})
	case "region":
		countingSortByBucket(idxs, len(regionNames), desc, func(row int) int {
			return int(ds.meta[row].regionIdx)
		})
	case "status":
		countingSortByBucket(idxs, len(statusNames), desc, func(row int) int {
			return int(atomic.LoadUint64(&ds.metrics[row]) & 0x3)
		})
	case "cpu":
		countingSortByBucket(idxs, 1001, desc, func(row int) int {
			return int((atomic.LoadUint64(&ds.metrics[row]) >> 2) & 0x3FF)
		})
	case "mem":
		countingSortByBucket(idxs, 8192, desc, func(row int) int {
			return int((atomic.LoadUint64(&ds.metrics[row]) >> 12) & 0x1FFF)
		})
	case "lat":
		countingSortByBucket(idxs, 5001, desc, func(row int) int {
			return int((atomic.LoadUint64(&ds.metrics[row]) >> 25) & 0x1FFF)
		})
	case "req":
		radixSort18(idxs, desc, func(row int) int {
			return int((atomic.LoadUint64(&ds.metrics[row]) >> 38) & 0x3FFFF)
		})
	}
}

func countingSortByBucket(idxs []int, buckets int, desc bool, keyFn func(int) int) {
	n := len(idxs)
	if n <= 1 {
		return
	}
	counts := make([]int, buckets)
	keys := make([]uint16, n)
	for i, r := range idxs {
		k := keyFn(r)
		if k < 0 {
			k = 0
		} else if k >= buckets {
			k = buckets - 1
		}
		keys[i] = uint16(k)
		counts[k]++
	}

	offsets := make([]int, buckets)
	pos := 0
	if desc {
		for b := buckets - 1; b >= 0; b-- {
			offsets[b] = pos
			pos += counts[b]
		}
	} else {
		for b := 0; b < buckets; b++ {
			offsets[b] = pos
			pos += counts[b]
		}
	}

	out := make([]int, n)
	for i, r := range idxs {
		k := keys[i]
		out[offsets[k]] = r
		offsets[k]++
	}
	copy(idxs, out)
}

func radixSort18(idxs []int, desc bool, keyFn func(int) int) {
	n := len(idxs)
	if n <= 1 {
		return
	}
	const radix = 512 // 9 bits per pass -> 2 passes cover 18 bits
	keys := make([]uint32, n)
	for i, r := range idxs {
		keys[i] = uint32(keyFn(r))
	}

	tmpIdx := make([]int, n)
	tmpKey := make([]uint32, n)
	var counts [radix]int
	var offsets [radix]int

	for pass := 0; pass < 2; pass++ {
		shift := pass * 9
		clear(counts[:])
		for _, k := range keys {
			counts[(k>>shift)&0x1FF]++
		}
		pos := 0
		if desc {
			for b := radix - 1; b >= 0; b-- {
				offsets[b] = pos
				pos += counts[b]
			}
		} else {
			for b := 0; b < radix; b++ {
				offsets[b] = pos
				pos += counts[b]
			}
		}
		for i, r := range idxs {
			k := keys[i]
			b := (k >> shift) & 0x1FF
			dst := offsets[b]
			offsets[b]++
			tmpIdx[dst] = r
			tmpKey[dst] = k
		}
		copy(idxs, tmpIdx)
		copy(keys, tmpKey)
	}
}
