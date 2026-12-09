package term

import (
	"cmp"
	"slices"
	"time"
)

const (
	// kittyImageIDBase offsets every terminal image id this package allocates. Ids are handed out
	// as base+1, base+2, ... from a compact recycled pool: staying clear of the small ids other
	// tools tend to use, while reusing the SAME ids on every run so terminals that never free
	// stored image data (Konsole only overwrites an id on retransmit) stay bounded.
	kittyImageIDBase uint32 = 0x4D580000

	// kittyImageIDSpan bounds the pool ids this package can ever hand out.
	kittyImageIDSpan uint32 = 1 << 24

	// DefaultKittyStoreBudget is the default cap on raw RGBA bytes kept stored in the terminal
	// (placed + cached-for-reuse images) before unreferenced images are evicted LRU-first.
	DefaultKittyStoreBudget = 48 << 20

	// MaxKittyStoreBudget is the largest store budget honoured. kitty frees EVERY unreferenced
	// image (and then the oldest referenced ones) as soon as a screen stores more than 320 MiB,
	// and a frame that re-uploads after [DiffRenderer.InvalidateGraphics] briefly holds the old
	// and the new copy of every placed image, so the budget stays below half of that quota.
	MaxKittyStoreBudget = 128 << 20

	// kittyStoreMaxImages caps the number of images stored at once regardless of byte size.
	kittyStoreMaxImages = 4096

	// kittyMaxImageDimension is the largest image side kitty accepts (graphics.c
	// MAX_IMAGE_DIMENSION); larger transmissions are rejected with EINVAL.
	kittyMaxImageDimension = 10000

	// kittyRejectWindow: an error reported this soon after an image was (re-)uploaded means the
	// terminal refused the image itself, as opposed to having lost a long-stored one.
	kittyRejectWindow = 3 * time.Second
	// kittyRejectStrikes refusals in a row stop native placement of that image ...
	kittyRejectStrikes = 2
	// ... for kittyRejectTTL, after which it is tried again.
	kittyRejectTTL = 60 * time.Second
	// kittyStrikeDecay forgets a single refusal that was not followed by another one.
	kittyStrikeDecay = 30 * time.Second
	// kittyIDQuarantine keeps ids freed by an invalidation out of the pool long enough for error
	// replies about their failed placements to arrive (a frame may still have been in flight
	// when the terminal dropped its images), so a late reply can never be attributed to an
	// unrelated image that happened to reuse the id.
	kittyIDQuarantine = 2 * time.Second
	// kittyQuarantineMax bounds how many freed ids may wait in quarantine at once.
	kittyQuarantineMax = 512
)

// IsKittyStoreImageID reports whether id lies in the terminal image id range that
// [DiffRenderer] allocates from. Graphics replies carrying such an id are answers to the
// renderer's own commands (never to a capability probe) and belong to
// [DiffRenderer.ReportGraphicsError].
func IsKittyStoreImageID(id uint32) bool {
	return id > kittyImageIDBase && id-kittyImageIDBase <= kittyImageIDSpan
}

// kittyImageKey is the content identity of an uploaded image.
type kittyImageKey struct {
	hash uint64
	w, h int
}

// kittyStoredImage is one image currently held by the terminal.
type kittyStoredImage struct {
	id         uint32 // Pool id; the terminal id is kittyImageIDBase + id
	key        kittyImageKey
	size       int       // Raw RGBA byte size, for budget accounting
	refs       int       // Live placements displaying this image
	lastUse    uint64    // Frame stamp of the most recent placement, for LRU eviction
	uploadedAt time.Time // When the pixels were transmitted
	stale      bool      // Forgotten by an invalidation; freed once the next frame is placed
	struck     bool      // An error reply was already counted against this upload
}

// kittySlot is one live placement on the terminal, addressed as (image id, placement id).
// The placement id is the application's stable ImagePlacement.ID.
type kittySlot struct {
	id    uint32
	img   *kittyStoredImage
	rect  Rect
	src   PixelRect
	z     int32
	frame uint64 // Frame stamp of the last frame that contained this slot
}

type kittyDelete struct {
	image, placement uint32
}

// kittyPut is one placement command queued until every upload of the frame has been written.
type kittyPut struct {
	x, y int
	opts KittyPlaceOptions
}

type kittyQuarantined struct {
	id    uint32
	until time.Time
}

// kittyReject tracks an image the terminal refused to store or place.
type kittyReject struct {
	strikes       int
	lastStrike    time.Time
	poisonedUntil time.Time
}

// kittyStore mirrors the terminal's Kitty graphics state: which images it stores and which
// placements are live. DiffRenderer diffs every frame's placements against it so that
//
//   - pixels are uploaded once per unique content and then only re-placed (a=p),
//   - a frame's uploads (large, and invisible until placed) all precede its placement changes,
//     which form one short run of small commands at the end of the frame: a terminal that
//     paints while a frame is still arriving shows the previous frame's images intact for
//     nearly all of it,
//   - a placement that survives a frame is replaced atomically and never deleted first, so no
//     intermediate terminal state shows a surface without its image,
//   - image ids are recycled lowest-first with unreferenced images evicted LRU against a budget,
//   - the mirror can be thrown away (invalidate) when the terminal may have lost its images:
//     the next frame then re-uploads everything it places under ids not in use, re-puts every
//     slot, and only afterwards frees the forgotten images.
type kittyStore struct {
	// move overrides how the cursor is positioned before a placement (an inline renderer
	// cannot use absolute addressing); nil selects absolute cursor positioning.
	move       func(buf []byte, row, col int) []byte
	images     map[kittyImageKey]*kittyStoredImage
	slots      map[uint32]*kittySlot
	order      []*kittySlot // Live slots after the previous frame, in emission order
	scratch    []*kittySlot
	puts       []kittyPut
	deletes    []kittyDelete
	victims    []*kittyStoredImage
	stale      []*kittyStoredImage // Forgotten images still to be freed on the terminal
	quarantine []kittyQuarantined  // Freed stale ids waiting before reuse
	freeIDs    []uint32            // Recycled pool ids, sorted descending (smallest popped from the end)
	highID     uint32              // Highest pool id ever allocated
	bytes      int
	frame      uint64

	claimed map[uint32]struct{} // Placement ids present in the current frame (built on demand)

	rejects     map[kittyImageKey]*kittyReject
	lossPending bool // The terminal reported an error for an image believed stored
}

func (k *kittyStore) init() {
	if k.images == nil {
		k.images = make(map[kittyImageKey]*kittyStoredImage, 64)
		k.slots = make(map[uint32]*kittySlot, 64)
	}
}

// active reports whether any image or placement is believed to exist on the terminal.
func (k *kittyStore) active() bool {
	return len(k.order) > 0 || len(k.images) > 0 || len(k.stale) > 0
}

// pending reports whether the next frame must run encode even without any image to place.
func (k *kittyStore) pending() bool {
	return len(k.order) > 0 || len(k.stale) > 0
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
	// Keep freeIDs sorted descending so the smallest id is always reused first.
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

// invalidate forgets every image the terminal is believed to store. Their ids stay reserved and
// the placements showing them stay tracked, so the next encode uploads whatever it places under
// other ids, puts every slot, and then frees the forgotten images wholesale: correct whether the
// terminal still had them (no gap: the replacement is live before the old image goes) or had
// already dropped them (the frees are no-ops).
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
	// Map iteration order is random; keep the emitted byte stream deterministic.
	slices.SortFunc(k.stale[n:], func(a, b *kittyStoredImage) int { return cmp.Compare(a.id, b.id) })
	clear(k.images)
	k.bytes = 0
}

// reportError records that the terminal rejected a command for terminal image id termID. It
// returns true when that id is an image currently believed stored, i.e. the terminal's store
// has diverged and must be invalidated; replies about ids that are already forgotten (late
// answers to an earlier frame) are ignored.
func (k *kittyStore) reportError(termID uint32, now time.Time) bool {
	if !IsKittyStoreImageID(termID) {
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
		// Refused right after its upload: the terminal does not accept this image at all.
		im.struck = true
		if k.rejects == nil {
			k.rejects = make(map[kittyImageKey]*kittyReject, 4)
		}
		r := k.rejects[im.key]
		if r == nil {
			r = &kittyReject{}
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

// rejected reports whether the terminal keeps refusing the image with this identity, in which
// case it must not be uploaded or placed natively for now.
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

// kittyUploadPlan describes what is transmitted for a placement: normally the entire shared
// source (cropped server-side by the put), but a source with a side over the terminal's image
// dimension limit is resolved to just its visible region under a derived identity.
type kittyUploadPlan struct {
	key      kittyImageKey
	src      PixelRect // Crop sent with the put (zero = entire stored image)
	resolved bool      // Upload ResolvePixels(key.w, key.h) instead of the shared source
}

func planKittyUpload(img *ImagePlacement) kittyUploadPlan {
	pb := img.Pixels
	if pb.Width <= kittyMaxImageDimension && pb.Height <= kittyMaxImageDimension {
		return kittyUploadPlan{
			key: kittyImageKey{hash: img.Hash, w: pb.Width, h: pb.Height},
			src: normalizeSourceRect(pb, img.Src),
		}
	}
	// Too large for the terminal as a whole: store only what this placement shows, downscaled
	// if even that exceeds the limit (the put's c/r keys stretch it back over the cells).
	vis := img.SourceRect()
	tw := min(vis.W, kittyMaxImageDimension)
	th := min(vis.H, kittyMaxImageDimension)
	h := uint64(14695981039346656037)
	mix := func(v uint64) {
		for i := 0; i < 8; i++ {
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
	mix(0x63726F70) // "crop" domain separator
	return kittyUploadPlan{key: kittyImageKey{hash: h, w: tw, h: th}, resolved: true}
}

func validKittyPlacement(img *ImagePlacement) bool {
	pb := img.Pixels
	return img.Protocol == GraphicsKitty && pb != nil && pb.Width > 0 && pb.Height > 0 &&
		len(pb.Pix) >= pb.Width*pb.Height*4 && !img.Rect.Empty()
}

// encode diffs this frame's Kitty placements against the terminal state and appends the minimal
// command stream: every upload of never-seen pixels, then the placement puts, then deletes of
// replaced/vanished placements, then frees of forgotten images and evictions. touched reports
// whether any cell inside a rect was rewritten this frame (terminals that attach images to cells
// drop them when overwritten).
func (k *kittyStore) encode(buf []byte, images []ImagePlacement, budget int, now time.Time, touched func(Rect) bool) ([]byte, bool) {
	k.init()
	k.frame++
	emitted := false
	next := k.scratch[:0]
	puts := k.puts[:0]
	deletes := k.deletes[:0]
	claimedBuilt := false

	// Ids freed by an invalidation return to the pool once late replies can no longer name them.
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
		if !validKittyPlacement(img) {
			continue
		}
		pb := img.Pixels
		plan := planKittyUpload(img)

		stored := k.images[plan.key]
		if stored == nil {
			pixels := pb
			if plan.resolved {
				pixels = img.ResolvePixels(plan.key.w, plan.key.h)
				if pixels == nil || pixels.Width <= 0 || pixels.Height <= 0 || len(pixels.Pix) < pixels.Width*pixels.Height*4 {
					// Nothing came of cropping and scaling the visible part (a source crop
					// that lies outside the pixels). There is nothing to transmit, and
					// AppendKittyTransmit would write nothing - so the image must not be
					// recorded as stored, nor placed: the terminal would answer the put
					// with an error for an image it was never sent, and the store would
					// keep believing in it.
					continue
				}
			}
			stored = &kittyStoredImage{id: k.allocID(), key: plan.key, size: plan.key.w * plan.key.h * 4, uploadedAt: now}
			k.images[plan.key] = stored
			k.bytes += stored.size
			buf = AppendKittyTransmit(buf, pixels, kittyImageIDBase+stored.id, true)
			emitted = true
		}
		stored.lastUse = k.frame

		slotID := sanitizeImageID(img.ID)
		slot := k.slots[slotID]
		if slot != nil && slot.frame == k.frame {
			// Two placements claimed the same id this frame. Give this one an id that no
			// placement of the frame uses: taking an id that a LATER placement still owns
			// would first move that placement away and only re-create it afterwards.
			if !claimedBuilt {
				claimedBuilt = true
				if k.claimed == nil {
					k.claimed = make(map[uint32]struct{}, len(images))
				}
				clear(k.claimed)
				for j := range images {
					if validKittyPlacement(&images[j]) {
						k.claimed[sanitizeImageID(images[j].ID)] = struct{}{}
					}
				}
			}
			for {
				slotID = sanitizeImageID(slotID*1664525 + 1013904223)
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
			slot = &kittySlot{id: slotID}
			k.slots[slotID] = slot
			put = true
		case slot.img != stored || slot.rect != img.Rect || slot.z != img.ZIndex || slot.src != plan.src:
			put = true
		case touched != nil && touched(img.Rect):
			put = true
		}

		if put {
			puts = append(puts, kittyPut{x: img.Rect.X, y: img.Rect.Y, opts: KittyPlaceOptions{
				ImageID:     kittyImageIDBase + stored.id,
				PlacementID: slot.id,
				Cols:        img.Rect.W,
				Rows:        img.Rect.H,
				ZIndex:      img.ZIndex,
				SrcX:        plan.src.X,
				SrcY:        plan.src.Y,
				SrcW:        plan.src.W,
				SrcH:        plan.src.H,
			}})
		}
		if slot.img != stored {
			if slot.img != nil {
				// The slot now shows a different image under the same placement id: the new
				// placement is already live, so the old (image, placement) pair can go. A
				// forgotten image is freed wholesale below, placements included.
				if !slot.img.stale {
					deletes = append(deletes, kittyDelete{image: slot.img.id, placement: slot.id})
				}
				slot.img.refs--
			}
			stored.refs++
			slot.img = stored
		}
		slot.rect, slot.src, slot.z, slot.frame = img.Rect, plan.src, img.ZIndex, k.frame
		next = append(next, slot)
	}

	// Every upload is written; now the placement changes, in paint order.
	for i := range puts {
		if k.move != nil {
			buf = k.move(buf, puts[i].y+1, puts[i].x+1)
		} else {
			buf = appendCursorPos(buf, puts[i].y+1, puts[i].x+1)
		}
		buf = AppendKittyPlace(buf, puts[i].opts)
		emitted = true
	}
	k.puts = puts[:0]

	// Placements that did not survive into this frame.
	for _, slot := range k.order {
		if slot.frame == k.frame {
			continue
		}
		if !slot.img.stale {
			deletes = append(deletes, kittyDelete{image: slot.img.id, placement: slot.id})
		}
		slot.img.refs--
		delete(k.slots, slot.id)
	}
	for _, del := range deletes {
		buf = AppendKittyDeletePlacement(buf, kittyImageIDBase+del.image, del.placement)
		emitted = true
	}

	// Every surviving slot now shows a freshly stored image: free what an invalidation forgot.
	if len(k.stale) > 0 {
		until := now.Add(kittyIDQuarantine)
		for _, im := range k.stale {
			buf = AppendKittyDelete(buf, kittyImageIDBase+im.id)
			k.quarantine = append(k.quarantine, kittyQuarantined{id: im.id, until: until})
		}
		// Bound the quarantine: a window being dragged to a new size invalidates on every
		// resize event, and terminals that never free image data (Konsole) keep one pixmap per
		// id ever used, so the oldest waiting ids go back to the pool early.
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

// evict frees least-recently-used images with no live placements while the store is over budget.
func (k *kittyStore) evict(buf []byte, budget int) ([]byte, bool) {
	if budget <= 0 {
		budget = DefaultKittyStoreBudget
	}
	budget = min(budget, MaxKittyStoreBudget)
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
	// Evict with hysteresis so a store hovering at its budget does not rescan every frame.
	byteTarget := budget - budget/8
	countTarget := kittyStoreMaxImages - kittyStoreMaxImages/8
	emitted := false
	for _, im := range victims {
		if k.bytes <= byteTarget && len(k.images) <= countTarget {
			break
		}
		buf = AppendKittyDelete(buf, kittyImageIDBase+im.id)
		emitted = true
		delete(k.images, im.key)
		k.bytes -= im.size
		k.releaseID(im.id)
	}
	clear(victims)
	k.victims = victims[:0]
	return buf, emitted
}

// free appends delete-and-free commands for every stored image (which also removes all of their
// placements) and forgets the terminal state.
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
		buf = AppendKittyDelete(buf, kittyImageIDBase+id)
	}
	k.reset()
	return buf
}
