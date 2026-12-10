package kitty

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/style"
)

const (
	// ImageIDBase offsets every terminal image id allocated by Store.
	ImageIDBase uint32 = 0x4D580000

	// ImageIDSpan bounds the pool ids Store can hand out.
	ImageIDSpan uint32 = 1 << 24

	// DefaultStoreBudget is the default cap on raw RGBA bytes kept stored in the terminal.
	DefaultStoreBudget = 48 << 20

	// MaxStoreBudget is the largest store budget honored.
	MaxStoreBudget = 128 << 20

	storeMaxImages = 4096

	// MaxImageDimension is the largest image side Kitty accepts cleanly.
	MaxImageDimension = 10000

	// RejectWindow is how soon after upload an error counts as rejecting the image itself.
	RejectWindow  = 3 * time.Second
	rejectStrikes = 2
	// RejectTTL is how long a repeatedly rejected image waits before retrying natively.
	RejectTTL = 60 * time.Second
	// StrikeDecay is how long before a lone refusal strike is forgotten.
	StrikeDecay = 30 * time.Second
	// IDQuarantine keeps freed ids out of circulation so late error replies cannot misattribute.
	IDQuarantine = 2 * time.Second
	// QuarantineMax bounds how many freed ids wait in quarantine at once.
	QuarantineMax = 512
)

// IsStoreImageID reports whether id lies in the terminal image id range allocated by Store.
func IsStoreImageID(id uint32) bool {
	return id > ImageIDBase && id-ImageIDBase <= ImageIDSpan
}

// ImageKey identifies an uploaded image by content hash and pixel dimensions.
type ImageKey struct {
	Hash uint64
	W, H int
}

type storedImage struct {
	id         uint32
	key        ImageKey
	size       int
	refs       int
	lastUse    uint64
	uploadedAt time.Time
	stale      bool
	struck     bool
}

type slotState struct {
	id    uint32
	img   *storedImage
	rect  style.Rect
	src   graphics.PixelRect
	z     int32
	frame uint64
}

type pendingDelete struct {
	image, placement uint32
}

type queuedPut struct {
	x, y int
	opts PlaceOptions
}

type quarantinedID struct {
	id    uint32
	until time.Time
}

type rejectState struct {
	strikes       int
	lastStrike    time.Time
	poisonedUntil time.Time
}

// UploadPlan describes what is transmitted for a placement.
type UploadPlan struct {
	Key      ImageKey
	Src      graphics.PixelRect
	Resolved bool
}

// PlanUpload computes the store identity and crop for img.
func PlanUpload(img *graphics.Placement) UploadPlan {
	pb := img.Pixels
	if pb.Width <= MaxImageDimension && pb.Height <= MaxImageDimension {
		return UploadPlan{
			Key: ImageKey{Hash: img.Hash, W: pb.Width, H: pb.Height},
			Src: graphics.NormalizeSourceRect(pb, img.Src),
		}
	}
	vis := img.SourceRect()
	tw := min(vis.W, MaxImageDimension)
	th := min(vis.H, MaxImageDimension)
	h := uint64(14695981039346656037)
	mix := func(v uint64) {
		for range 8 {
			h ^= v & 0xFF
			h *= 1099511628211
			v >>= 8
		}
	}
	mix(img.Hash)
	mix(uint64(uint32(pb.Width))<<32 | uint64(uint32(pb.Height)))
	mix(uint64(uint32(vis.X))<<32 | uint64(uint32(vis.Y)))
	mix(uint64(uint32(vis.W))<<32 | uint64(uint32(vis.H)))
	mix(uint64(uint32(tw))<<32 | uint64(uint32(th)))
	mix(0x63726F70)
	return UploadPlan{Key: ImageKey{Hash: h, W: tw, H: th}, Resolved: true}
}

func validPlacement(img *graphics.Placement) bool {
	pb := img.Pixels
	return img.Protocol == graphics.ModeKitty && pb != nil && pb.Width > 0 && pb.Height > 0 &&
		len(pb.Pix) >= pb.Width*pb.Height*4 && !img.Rect.Empty()
}

func appendCursorPos(buf []byte, row, col int) []byte {
	buf = append(buf, "\x1b["...)
	buf = strconv.AppendInt(buf, int64(row), 10)
	buf = append(buf, ';')
	buf = strconv.AppendInt(buf, int64(col), 10)
	return append(buf, 'H')
}

// Store mirrors the terminal's Kitty graphics state so uploads are deduplicated, replacements are
// atomic, IDs are quarantined/recycled, and unused images are LRU-evicted under budget.
type Store struct {
	// Move overrides cursor positioning before a placement; nil uses CSI row;col H.
	Move func(buf []byte, row, col int) []byte

	images     map[ImageKey]*storedImage
	slots      map[uint32]*slotState
	order      []*slotState
	scratch    []*slotState
	puts       []queuedPut
	deletes    []pendingDelete
	victims    []*storedImage
	stale      []*storedImage
	quarantine []quarantinedID
	freeIDs    []uint32
	highID     uint32
	bytes      int
	frame      uint64

	claimed     map[uint32]struct{}
	rejects     map[ImageKey]*rejectState
	lossPending bool
}

func (k *Store) init() {
	if k.images == nil {
		k.images = make(map[ImageKey]*storedImage, 64)
		k.slots = make(map[uint32]*slotState, 64)
	}
}

// Active reports whether any image or placement is believed to exist on the terminal.
func (k *Store) Active() bool {
	return len(k.order) > 0 || len(k.images) > 0 || len(k.stale) > 0
}

// Pending reports whether the next frame must run Encode even without any image to place.
func (k *Store) Pending() bool {
	return len(k.order) > 0 || len(k.stale) > 0
}

// LossPending reports whether an error reply flagged a potential terminal image-store loss.
func (k *Store) LossPending() bool {
	return k.lossPending
}

// RejectCount returns the number of active rejection/strike entries tracked by Store.
func (k *Store) RejectCount() int {
	return len(k.rejects)
}

// ImageCount returns the number of images currently tracked as stored on the terminal.
func (k *Store) ImageCount() int {
	return len(k.images)
}

// SlotCount returns the number of live placement slots currently tracked by Store.
func (k *Store) SlotCount() int {
	return len(k.slots)
}

// Bytes returns the raw RGBA byte footprint believed stored in the terminal.
func (k *Store) Bytes() int {
	return k.bytes
}

func (k *Store) allocID() uint32 {
	if n := len(k.freeIDs); n > 0 {
		id := k.freeIDs[n-1]
		k.freeIDs = k.freeIDs[:n-1]
		return id
	}
	k.highID++
	return k.highID
}

func (k *Store) releaseID(id uint32) {
	pos, _ := slices.BinarySearchFunc(k.freeIDs, id, func(a, b uint32) int { return cmp.Compare(b, a) })
	k.freeIDs = slices.Insert(k.freeIDs, pos, id)
}

// Reset clears all tracked store state without emitting terminal commands.
func (k *Store) Reset() {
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

// Invalidate marks every currently believed-stored image as stale so the next Encode re-uploads
// placed images under fresh IDs before freeing forgotten ones.
func (k *Store) Invalidate() {
	k.lossPending = false
	if len(k.images) == 0 {
		return
	}
	n := len(k.stale)
	for _, im := range k.images {
		im.stale = true
		k.stale = append(k.stale, im)
	}
	slices.SortFunc(k.stale[n:], func(a, b *storedImage) int { return cmp.Compare(a.id, b.id) })
	clear(k.images)
	k.bytes = 0
}

// ReportError records a terminal error response for termID, returning true if termID belongs to an
// image believed stored.
func (k *Store) ReportError(termID uint32, now time.Time) bool {
	if !IsStoreImageID(termID) {
		return false
	}
	pool := termID - ImageIDBase
	var im *storedImage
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
	if !im.struck && now.Sub(im.uploadedAt) <= RejectWindow {
		im.struck = true
		if k.rejects == nil {
			k.rejects = make(map[ImageKey]*rejectState, 4)
		}
		r := k.rejects[im.key]
		if r == nil {
			r = &rejectState{}
			k.rejects[im.key] = r
		}
		if now.Sub(r.lastStrike) > StrikeDecay {
			r.strikes = 0
		}
		r.strikes++
		r.lastStrike = now
		if r.strikes >= rejectStrikes {
			r.strikes = 0
			r.poisonedUntil = now.Add(RejectTTL)
		}
	}
	return true
}

// Rejected reports whether key is currently poisoned from native Kitty uploads.
func (k *Store) Rejected(key ImageKey, now time.Time) bool {
	r := k.rejects[key]
	if r == nil {
		return false
	}
	if now.Before(r.poisonedUntil) {
		return true
	}
	if r.strikes == 0 || now.Sub(r.lastStrike) > StrikeDecay {
		delete(k.rejects, key)
	}
	return false
}

// Encode diffs images against the terminal store state and appends minimal Kitty upload, place,
// placement-delete, stale-free, and LRU-eviction commands onto buf.
func (k *Store) Encode(buf []byte, images []graphics.Placement, budget int, now time.Time, touched func(style.Rect) bool) ([]byte, bool) {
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
		if !validPlacement(img) {
			continue
		}
		pb := img.Pixels
		plan := PlanUpload(img)

		stored := k.images[plan.Key]
		if stored == nil {
			pixels := pb
			if plan.Resolved {
				pixels = img.ResolvePixels(plan.Key.W, plan.Key.H)
				if pixels == nil || pixels.Width <= 0 || pixels.Height <= 0 || len(pixels.Pix) < pixels.Width*pixels.Height*4 {
					continue
				}
			}
			stored = &storedImage{id: k.allocID(), key: plan.Key, size: plan.Key.W * plan.Key.H * 4, uploadedAt: now}
			k.images[plan.Key] = stored
			k.bytes += stored.size
			buf = AppendTransmit(buf, pixels, ImageIDBase+stored.id, true)
			emitted = true
		}
		stored.lastUse = k.frame

		slotID := graphics.SanitizePlacementID(img.ID)
		slot := k.slots[slotID]
		if slot != nil && slot.frame == k.frame {
			if !claimedBuilt {
				claimedBuilt = true
				if k.claimed == nil {
					k.claimed = make(map[uint32]struct{}, len(images))
				}
				clear(k.claimed)
				for j := range images {
					if validPlacement(&images[j]) {
						k.claimed[graphics.SanitizePlacementID(images[j].ID)] = struct{}{}
					}
				}
			}
			for {
				slotID = graphics.SanitizePlacementID(slotID*1664525 + 1013904223)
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
			slot = &slotState{id: slotID}
			k.slots[slotID] = slot
			put = true
		case slot.img != stored || slot.rect != img.Rect || slot.z != img.ZIndex || slot.src != plan.Src:
			put = true
		case touched != nil && touched(img.Rect):
			put = true
		}

		if put {
			puts = append(puts, queuedPut{x: img.Rect.X, y: img.Rect.Y, opts: PlaceOptions{
				ImageID:     ImageIDBase + stored.id,
				PlacementID: slot.id,
				Cols:        img.Rect.W,
				Rows:        img.Rect.H,
				ZIndex:      img.ZIndex,
				SrcX:        plan.Src.X,
				SrcY:        plan.Src.Y,
				SrcW:        plan.Src.W,
				SrcH:        plan.Src.H,
			}})
		}
		if slot.img != stored {
			if slot.img != nil {
				if !slot.img.stale {
					deletes = append(deletes, pendingDelete{image: slot.img.id, placement: slot.id})
				}
				slot.img.refs--
			}
			stored.refs++
			slot.img = stored
		}
		slot.rect, slot.src, slot.z, slot.frame = img.Rect, plan.Src, img.ZIndex, k.frame
		next = append(next, slot)
	}

	for i := range puts {
		if k.Move != nil {
			buf = k.Move(buf, puts[i].y+1, puts[i].x+1)
		} else {
			buf = appendCursorPos(buf, puts[i].y+1, puts[i].x+1)
		}
		buf = AppendPlace(buf, puts[i].opts)
		emitted = true
	}
	k.puts = puts[:0]

	for _, slot := range k.order {
		if slot.frame == k.frame {
			continue
		}
		if !slot.img.stale {
			deletes = append(deletes, pendingDelete{image: slot.img.id, placement: slot.id})
		}
		slot.img.refs--
		delete(k.slots, slot.id)
	}
	for _, del := range deletes {
		buf = AppendDeletePlacement(buf, ImageIDBase+del.image, del.placement)
		emitted = true
	}

	if len(k.stale) > 0 {
		until := now.Add(IDQuarantine)
		for _, im := range k.stale {
			buf = AppendDelete(buf, ImageIDBase+im.id)
			k.quarantine = append(k.quarantine, quarantinedID{id: im.id, until: until})
		}
		if over := len(k.quarantine) - QuarantineMax; over > 0 {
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
	buf, evicted = k.Evict(buf, budget)
	return buf, emitted || evicted
}

// Evict frees least-recently-used unreferenced images while the store exceeds budget.
func (k *Store) Evict(buf []byte, budget int) ([]byte, bool) {
	if budget <= 0 {
		budget = DefaultStoreBudget
	}
	budget = min(budget, MaxStoreBudget)
	if k.bytes <= budget && len(k.images) <= storeMaxImages {
		return buf, false
	}
	victims := k.victims[:0]
	for _, im := range k.images {
		if im.refs == 0 {
			victims = append(victims, im)
		}
	}
	slices.SortFunc(victims, func(a, b *storedImage) int {
		if c := cmp.Compare(a.lastUse, b.lastUse); c != 0 {
			return c
		}
		return cmp.Compare(a.id, b.id)
	})
	byteTarget := budget - budget/8
	countTarget := storeMaxImages - storeMaxImages/8
	emitted := false
	for _, im := range victims {
		if k.bytes <= byteTarget && len(k.images) <= countTarget {
			break
		}
		buf = AppendDelete(buf, ImageIDBase+im.id)
		emitted = true
		delete(k.images, im.key)
		k.bytes -= im.size
		k.releaseID(im.id)
	}
	clear(victims)
	k.victims = victims[:0]
	return buf, emitted
}

// Free appends delete-and-free commands for every stored image and resets store state.
func (k *Store) Free(buf []byte) []byte {
	ids := make([]uint32, 0, len(k.images)+len(k.stale))
	for _, im := range k.images {
		ids = append(ids, im.id)
	}
	for _, im := range k.stale {
		ids = append(ids, im.id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		buf = AppendDelete(buf, ImageIDBase+id)
	}
	k.Reset()
	return buf
}
