package matrix

import (
	"bytes"
	"cmp"
	"compress/zlib"
	"encoding/base64"
	"slices"
	"strconv"
	"sync"
	"time"
)

type kittyPlaceOptions struct {
	ImageID     uint32
	PlacementID uint32
	Cols        int
	Rows        int
	ZIndex      int32
	SrcX        int
	SrcY        int
	SrcW        int
	SrcH        int
}

type kittyPooledZlibEncoder struct {
	buf bytes.Buffer
	zw  *zlib.Writer
}

var kittyZlibPool = sync.Pool{
	New: func() any {
		enc := &kittyPooledZlibEncoder{}
		zw, _ := zlib.NewWriterLevel(&enc.buf, zlib.BestSpeed)
		enc.zw = zw
		return enc
	},
}

const (
	kittyChunkB64 = 4096
	kittyChunkRaw = kittyChunkB64 / 4 * 3
)

func kittyCompressPayload(raw []byte) (*kittyPooledZlibEncoder, []byte, bool) {
	zenc := kittyZlibPool.Get().(*kittyPooledZlibEncoder)
	zenc.buf.Reset()
	zenc.zw.Reset(&zenc.buf)
	_, wErr := zenc.zw.Write(raw)
	cErr := zenc.zw.Close()
	if wErr == nil && cErr == nil && zenc.buf.Len() < len(raw) {
		return zenc, zenc.buf.Bytes(), true
	}
	kittyReleaseZlib(zenc)
	return nil, raw, false
}

func kittyReleaseZlib(zenc *kittyPooledZlibEncoder) {
	if zenc != nil && zenc.buf.Cap() <= 2<<20 {
		kittyZlibPool.Put(zenc)
	}
}

func kittyAppendChunks(dst, header, payload []byte) []byte {
	for off := 0; ; off += kittyChunkRaw {
		end := min(off+kittyChunkRaw, len(payload))
		more := byte('0')
		if end < len(payload) {
			more = '1'
		}
		dst = append(dst, "\x1b_G"...)
		if off == 0 {
			dst = append(dst, header...)
			dst = append(dst, ",m="...)
		} else {
			dst = append(dst, "m="...)
		}
		dst = append(dst, more, ';')
		n := base64.StdEncoding.EncodedLen(end - off)
		dst = slices.Grow(dst, n)
		base64.StdEncoding.Encode(dst[len(dst):len(dst)+n], payload[off:end])
		dst = dst[:len(dst)+n]
		dst = append(dst, "\x1b\\"...)
		if end >= len(payload) {
			return dst
		}
	}
}

func kittyAppendTransmit(dst []byte, pb *PixelBuffer, id uint32, compress bool) []byte {
	if id == 0 || pb == nil || pb.Width <= 0 || pb.Height <= 0 || len(pb.Pix) < pb.Width*pb.Height*4 {
		return dst
	}
	raw := pb.Pix[:pb.Width*pb.Height*4]
	compressed := false
	var zenc *kittyPooledZlibEncoder
	if compress {
		zenc, raw, compressed = kittyCompressPayload(raw)
	}

	var hdrBuf [96]byte
	hdr := append(hdrBuf[:0], "a=t,f=32,s="...)
	hdr = strconv.AppendInt(hdr, int64(pb.Width), 10)
	hdr = append(hdr, ",v="...)
	hdr = strconv.AppendInt(hdr, int64(pb.Height), 10)
	hdr = append(hdr, ",i="...)
	hdr = strconv.AppendUint(hdr, uint64(id), 10)
	if compressed {
		hdr = append(hdr, ",o=z"...)
	}
	hdr = append(hdr, ",q=1"...)

	dst = kittyAppendChunks(dst, hdr, raw)
	kittyReleaseZlib(zenc)
	return dst
}

func kittyAppendPlace(dst []byte, opts kittyPlaceOptions) []byte {
	if opts.ImageID == 0 {
		return dst
	}
	dst = append(dst, "\x1b_Ga=p,i="...)
	dst = strconv.AppendUint(dst, uint64(opts.ImageID), 10)
	if opts.PlacementID > 0 {
		dst = append(dst, ",p="...)
		dst = strconv.AppendUint(dst, uint64(opts.PlacementID), 10)
	}
	if opts.SrcW > 0 && opts.SrcH > 0 {
		dst = append(dst, ",x="...)
		dst = strconv.AppendInt(dst, int64(opts.SrcX), 10)
		dst = append(dst, ",y="...)
		dst = strconv.AppendInt(dst, int64(opts.SrcY), 10)
		dst = append(dst, ",w="...)
		dst = strconv.AppendInt(dst, int64(opts.SrcW), 10)
		dst = append(dst, ",h="...)
		dst = strconv.AppendInt(dst, int64(opts.SrcH), 10)
	}
	if opts.Cols > 0 {
		dst = append(dst, ",c="...)
		dst = strconv.AppendInt(dst, int64(opts.Cols), 10)
	}
	if opts.Rows > 0 {
		dst = append(dst, ",r="...)
		dst = strconv.AppendInt(dst, int64(opts.Rows), 10)
	}
	if opts.ZIndex != 0 {
		dst = append(dst, ",z="...)
		dst = strconv.AppendInt(dst, int64(opts.ZIndex), 10)
	}
	dst = append(dst, ",C=1,q=1\x1b\\"...)
	return dst
}

func kittyAppendDeletePlacement(dst []byte, imageID, placementID uint32) []byte {
	if imageID == 0 || placementID == 0 {
		return dst
	}
	dst = append(dst, "\x1b_Ga=d,d=i,i="...)
	dst = strconv.AppendUint(dst, uint64(imageID), 10)
	dst = append(dst, ",p="...)
	dst = strconv.AppendUint(dst, uint64(placementID), 10)
	dst = append(dst, ",q=2\x1b\\"...)
	return dst
}

func kittyAppendDelete(dst []byte, id uint32) []byte {
	if id == 0 {
		return dst
	}
	dst = append(dst, "\x1b_Ga=d,d=I,i="...)
	dst = strconv.AppendUint(dst, uint64(id), 10)
	dst = append(dst, ",q=2\x1b\\"...)
	return dst
}

const (
	kittyImageIDBase uint32 = 0x4D580000
	kittyImageIDSpan uint32 = 1 << 24

	kittyDefaultStoreBudget = 48 << 20
	kittyMaxStoreBudget     = 128 << 20
	kittyStoreMaxImages     = 4096
	kittyMaxImageDimension  = 10000

	kittyRejectWindow  = 3 * time.Second
	kittyRejectStrikes = 2
	kittyRejectTTL     = 60 * time.Second
	kittyStrikeDecay   = 30 * time.Second
	kittyIDQuarantine  = 2 * time.Second
	kittyQuarantineMax = 512
)

func isKittyStoreImageID(id uint32) bool {
	return id > kittyImageIDBase && id-kittyImageIDBase <= kittyImageIDSpan
}

type kittyImageKey struct {
	Hash uint64
	W, H int
}

type kittyStoredImage struct {
	id         uint32
	key        kittyImageKey
	size       int
	refs       int
	lastUse    uint64
	uploadedAt time.Time
	stale      bool
	struck     bool
}

type kittySlotState struct {
	id    uint32
	img   *kittyStoredImage
	rect  Rect
	src   pixelRect
	z     int32
	frame uint64
}

type kittyPendingDelete struct {
	image, placement uint32
}

type kittyQueuedPut struct {
	x, y int
	opts kittyPlaceOptions
}

type kittyQuarantinedID struct {
	id    uint32
	until time.Time
}

type kittyRejectState struct {
	strikes       int
	lastStrike    time.Time
	poisonedUntil time.Time
}

type kittyUploadPlan struct {
	Key      kittyImageKey
	Src      pixelRect
	Resolved bool
}

func kittyPlanUpload(img *placement) kittyUploadPlan {
	pb := img.pixels
	if pb.Width <= kittyMaxImageDimension && pb.Height <= kittyMaxImageDimension {
		return kittyUploadPlan{
			Key: kittyImageKey{Hash: img.hash, W: pb.Width, H: pb.Height},
			Src: normalizeSourceRect(pb, img.src),
		}
	}
	vis := img.sourceRect()
	tw := min(vis.W, kittyMaxImageDimension)
	th := min(vis.H, kittyMaxImageDimension)
	h := uint64(14695981039346656037)
	mix := func(v uint64) {
		for range 8 {
			h ^= v & 0xFF
			h *= 1099511628211
			v >>= 8
		}
	}
	mix(img.hash)
	mix(uint64(uint32(pb.Width))<<32 | uint64(uint32(pb.Height)))
	mix(uint64(uint32(vis.X))<<32 | uint64(uint32(vis.Y)))
	mix(uint64(uint32(vis.W))<<32 | uint64(uint32(vis.H)))
	mix(uint64(uint32(tw))<<32 | uint64(uint32(th)))
	mix(0x63726F70)
	return kittyUploadPlan{Key: kittyImageKey{Hash: h, W: tw, H: th}, Resolved: true}
}

func kittyValidPlacement(img *placement) bool {
	pb := img.pixels
	return img.protocol == GraphicsKitty && pb != nil && pb.Width > 0 && pb.Height > 0 &&
		len(pb.Pix) >= pb.Width*pb.Height*4 && !img.rect.Empty()
}

func kittyAppendCursorPos(buf []byte, row, col int) []byte {
	buf = append(buf, "\x1b["...)
	buf = strconv.AppendInt(buf, int64(row), 10)
	buf = append(buf, ';')
	buf = strconv.AppendInt(buf, int64(col), 10)
	return append(buf, 'H')
}

type kittyStore struct {
	Move func(buf []byte, row, col int) []byte

	images     map[kittyImageKey]*kittyStoredImage
	slots      map[uint32]*kittySlotState
	order      []*kittySlotState
	scratch    []*kittySlotState
	puts       []kittyQueuedPut
	deletes    []kittyPendingDelete
	victims    []*kittyStoredImage
	stale      []*kittyStoredImage
	quarantine []kittyQuarantinedID
	freeIDs    []uint32
	highID     uint32
	bytes      int
	frame      uint64

	claimed     map[uint32]struct{}
	rejects     map[kittyImageKey]*kittyRejectState
	lossPending bool
}

func (k *kittyStore) init() {
	if k.images == nil {
		k.images = make(map[kittyImageKey]*kittyStoredImage, 64)
		k.slots = make(map[uint32]*kittySlotState, 64)
	}
}

func (k *kittyStore) active() bool {
	return len(k.order) > 0 || len(k.images) > 0 || len(k.stale) > 0
}

func (k *kittyStore) pending() bool {
	return len(k.order) > 0 || len(k.stale) > 0
}

func (k *kittyStore) rejectCount() int {
	return len(k.rejects)
}

func (k *kittyStore) allocID() uint32 {
	if n := len(k.freeIDs); n > 0 {
		id := k.freeIDs[n-1]
		k.freeIDs = k.freeIDs[:n-1]
		return id
	}
	k.highID++
	return k.highID
}

func (k *kittyStore) releaseID(id uint32) {
	pos, _ := slices.BinarySearchFunc(k.freeIDs, id, func(a, b uint32) int { return cmp.Compare(b, a) })
	k.freeIDs = slices.Insert(k.freeIDs, pos, id)
}

func (k *kittyStore) reset() {
	clear(k.images)
	clear(k.slots)
	clear(k.order)
	k.order = k.order[:0]
	clear(k.scratch)
	k.scratch = k.scratch[:0]
	k.puts = k.puts[:0]
	clear(k.stale)
	k.stale = k.stale[:0]
	k.quarantine = k.quarantine[:0]
	k.deletes = k.deletes[:0]
	k.freeIDs = k.freeIDs[:0]
	k.highID = 0
	k.bytes = 0
	k.lossPending = false
}

func (k *kittyStore) invalidate() {
	k.lossPending = false
	if len(k.images) == 0 {
		return
	}
	n := len(k.stale)
	for _, im := range k.images {
		im.stale = true
		k.stale = append(k.stale, im)
	}
	slices.SortFunc(k.stale[n:], func(a, b *kittyStoredImage) int { return cmp.Compare(a.id, b.id) })
	clear(k.images)
	k.bytes = 0
}

func (k *kittyStore) reportError(termID uint32, now time.Time) bool {
	if !isKittyStoreImageID(termID) {
		return false
	}
	pool := termID - kittyImageIDBase
	var im *kittyStoredImage
	for _, cand := range k.images {
		if cand.id == pool {
			im = cand
			break
		}
	}
	if im == nil {
		return false
	}
	k.lossPending = true
	if !im.struck && now.Sub(im.uploadedAt) <= kittyRejectWindow {
		im.struck = true
		if k.rejects == nil {
			k.rejects = make(map[kittyImageKey]*kittyRejectState, 4)
		}
		r := k.rejects[im.key]
		if r == nil {
			r = &kittyRejectState{}
			k.rejects[im.key] = r
		}
		if now.Sub(r.lastStrike) > kittyStrikeDecay {
			r.strikes = 0
		}
		r.strikes++
		r.lastStrike = now
		if r.strikes >= kittyRejectStrikes {
			r.strikes = 0
			r.poisonedUntil = now.Add(kittyRejectTTL)
		}
	}
	return true
}

func (k *kittyStore) rejected(key kittyImageKey, now time.Time) bool {
	r := k.rejects[key]
	if r == nil {
		return false
	}
	if now.Before(r.poisonedUntil) {
		return true
	}
	if r.strikes == 0 || now.Sub(r.lastStrike) > kittyStrikeDecay {
		delete(k.rejects, key)
	}
	return false
}

func (k *kittyStore) encode(buf []byte, images []placement, budget int, now time.Time, touched func(Rect) bool) ([]byte, bool) {
	k.init()
	k.frame++
	emitted := false
	next := k.scratch[:0]
	puts := k.puts[:0]
	deletes := k.deletes[:0]
	claimedBuilt := false

	if len(k.quarantine) > 0 {
		kept := k.quarantine[:0]
		for _, q := range k.quarantine {
			if now.Before(q.until) {
				kept = append(kept, q)
			} else {
				k.releaseID(q.id)
			}
		}
		k.quarantine = kept
	}

	for i := range images {
		img := &images[i]
		if !kittyValidPlacement(img) {
			continue
		}
		pb := img.pixels
		plan := kittyPlanUpload(img)

		stored := k.images[plan.Key]
		if stored == nil {
			pixels := pb
			if plan.Resolved {
				pixels = img.resolvePixels(plan.Key.W, plan.Key.H)
				if pixels == nil || pixels.Width <= 0 || pixels.Height <= 0 || len(pixels.Pix) < pixels.Width*pixels.Height*4 {
					continue
				}
			}
			stored = &kittyStoredImage{id: k.allocID(), key: plan.Key, size: plan.Key.W * plan.Key.H * 4, uploadedAt: now}
			k.images[plan.Key] = stored
			k.bytes += stored.size
			buf = kittyAppendTransmit(buf, pixels, kittyImageIDBase+stored.id, true)
			emitted = true
		}
		stored.lastUse = k.frame

		slotID := sanitizePlacementID(img.id)
		slot := k.slots[slotID]
		if slot != nil && slot.frame == k.frame {
			if !claimedBuilt {
				claimedBuilt = true
				if k.claimed == nil {
					k.claimed = make(map[uint32]struct{}, len(images))
				}
				clear(k.claimed)
				for j := range images {
					if kittyValidPlacement(&images[j]) {
						k.claimed[sanitizePlacementID(images[j].id)] = struct{}{}
					}
				}
			}
			for {
				slotID = sanitizePlacementID(slotID*1664525 + 1013904223)
				if _, taken := k.claimed[slotID]; !taken {
					break
				}
			}
			k.claimed[slotID] = struct{}{}
			slot = k.slots[slotID]
		}

		put := false
		switch {
		case slot == nil:
			slot = &kittySlotState{id: slotID}
			k.slots[slotID] = slot
			put = true
		case slot.img != stored || slot.rect != img.rect || slot.z != img.zIndex || slot.src != plan.Src:
			put = true
		case touched != nil && touched(img.rect):
			put = true
		}

		if put {
			puts = append(puts, kittyQueuedPut{x: img.rect.X, y: img.rect.Y, opts: kittyPlaceOptions{
				ImageID:     kittyImageIDBase + stored.id,
				PlacementID: slot.id,
				Cols:        img.rect.W,
				Rows:        img.rect.H,
				ZIndex:      img.zIndex,
				SrcX:        plan.Src.X,
				SrcY:        plan.Src.Y,
				SrcW:        plan.Src.W,
				SrcH:        plan.Src.H,
			}})
		}
		if slot.img != stored {
			if slot.img != nil {
				if !slot.img.stale {
					deletes = append(deletes, kittyPendingDelete{image: slot.img.id, placement: slot.id})
				}
				slot.img.refs--
			}
			stored.refs++
			slot.img = stored
		}
		slot.rect, slot.src, slot.z, slot.frame = img.rect, plan.Src, img.zIndex, k.frame
		next = append(next, slot)
	}

	for i := range puts {
		if k.Move != nil {
			buf = k.Move(buf, puts[i].y+1, puts[i].x+1)
		} else {
			buf = kittyAppendCursorPos(buf, puts[i].y+1, puts[i].x+1)
		}
		buf = kittyAppendPlace(buf, puts[i].opts)
		emitted = true
	}
	k.puts = puts[:0]

	for _, slot := range k.order {
		if slot.frame == k.frame {
			continue
		}
		if !slot.img.stale {
			deletes = append(deletes, kittyPendingDelete{image: slot.img.id, placement: slot.id})
		}
		slot.img.refs--
		delete(k.slots, slot.id)
	}
	for _, del := range deletes {
		buf = kittyAppendDeletePlacement(buf, kittyImageIDBase+del.image, del.placement)
		emitted = true
	}

	if len(k.stale) > 0 {
		until := now.Add(kittyIDQuarantine)
		for _, im := range k.stale {
			buf = kittyAppendDelete(buf, kittyImageIDBase+im.id)
			k.quarantine = append(k.quarantine, kittyQuarantinedID{id: im.id, until: until})
		}
		if over := len(k.quarantine) - kittyQuarantineMax; over > 0 {
			for _, q := range k.quarantine[:over] {
				k.releaseID(q.id)
			}
			k.quarantine = append(k.quarantine[:0], k.quarantine[over:]...)
		}
		clear(k.stale)
		k.stale = k.stale[:0]
		emitted = true
	}

	clear(k.order)
	k.order, k.scratch = next, k.order[:0]
	k.deletes = deletes[:0]

	var evicted bool
	buf, evicted = k.evict(buf, budget)
	return buf, emitted || evicted
}

func (k *kittyStore) evict(buf []byte, budget int) ([]byte, bool) {
	if budget <= 0 {
		budget = kittyDefaultStoreBudget
	}
	budget = min(budget, kittyMaxStoreBudget)
	if k.bytes <= budget && len(k.images) <= kittyStoreMaxImages {
		return buf, false
	}
	victims := k.victims[:0]
	for _, im := range k.images {
		if im.refs == 0 {
			victims = append(victims, im)
		}
	}
	slices.SortFunc(victims, func(a, b *kittyStoredImage) int {
		if c := cmp.Compare(a.lastUse, b.lastUse); c != 0 {
			return c
		}
		return cmp.Compare(a.id, b.id)
	})
	byteTarget := budget - budget/8
	countTarget := kittyStoreMaxImages - kittyStoreMaxImages/8
	emitted := false
	for _, im := range victims {
		if k.bytes <= byteTarget && len(k.images) <= countTarget {
			break
		}
		buf = kittyAppendDelete(buf, kittyImageIDBase+im.id)
		emitted = true
		delete(k.images, im.key)
		k.bytes -= im.size
		k.releaseID(im.id)
	}
	clear(victims)
	k.victims = victims[:0]
	return buf, emitted
}

func (k *kittyStore) free(buf []byte) []byte {
	ids := make([]uint32, 0, len(k.images)+len(k.stale))
	for _, im := range k.images {
		ids = append(ids, im.id)
	}
	for _, im := range k.stale {
		ids = append(ids, im.id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		buf = kittyAppendDelete(buf, kittyImageIDBase+id)
	}
	k.reset()
	return buf
}
