package ui

import (
	"hash/fnv"
	"image"
	"sync"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/graphics"
	gimage "github.com/nickheyer/matrix/graphics/image"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// ImageProps configures the ui.Image widget.
type ImageProps struct {
	Source image.Image // Any stdlib image.Image (PNG, JPEG, GIF, *graphics.PixelBuffer, etc.)
	// Pixels is an optional pre-built PixelBuffer (takes precedence over Source). The buffer is
	// identified by its pointer: scaled copies, crops and the content hash are cached per
	// buffer, so show new pixels by passing a different buffer (swap two for animation) rather
	// than by writing into the one already on screen.
	Pixels *graphics.PixelBuffer
	Mode   graphics.Mode // Defaults to ModeAuto (Kitty -> Sixel -> HalfBlock)
	Fit    ImageFit      // Defaults to FitContain (preserves aspect ratio)
	BG     style.Color   // Optional letterbox background fill
	Style  style.Style
	TestID string
}

// Image displays any Go image.Image or *graphics.PixelBuffer using the highest-fidelity terminal
// graphics protocol available (Kitty -> Sixel -> HalfBlock, or an explicit graphics.Mode) with
// aspect-ratio preservation and stable Kitty placement caching across frames.
func Image(props ImageProps) matrix.Node {
	return matrix.FC(imageComponent, props)
}

const (
	halfBlockDraftMinCells  = 400
	halfBlockDraftBlockW    = 4
	halfBlockDraftWindow    = 180 * time.Millisecond
	halfBlockRefineDebounce = 110 * time.Millisecond
)

type imageScaleCache struct {
	mu           sync.Mutex
	src          *graphics.PixelBuffer
	fit          ImageFit
	mode         graphics.Mode
	cellW        int
	cellH        int
	scaledSrc    *graphics.PixelBuffer
	scaledW      int
	scaledH      int
	scaledDraft  bool
	scratch      *graphics.PixelBuffer // cache-owned reusable PixelBuffer for ScaleInto
	coverBoxW    int
	coverBoxH    int
	coverCropped *graphics.PixelBuffer
	// Content hash of the buffer last handed to a native graphics protocol. Hashing reads every
	// pixel, so it is done once per buffer (and again after scratch is refilled), not per paint.
	hashed   *graphics.PixelBuffer
	drawHash uint64

	lastDstRect  term.Rect
	lastMoveTime time.Time
	inDraft      bool
	refineGen    uint64
	cancelRefine matrix.Cleanup
}

func imageComponent(c *matrix.Ctx, p ImageProps) matrix.Node {
	idStr := matrix.UseID(c)
	imgID := matrix.UseMemo(c, func() uint32 {
		h := fnv.New32a()
		_, _ = h.Write([]byte(idStr))
		v := h.Sum32()
		if v == 0 {
			v = 1
		}
		return v
	}, idStr)

	// Convert image.Image -> *graphics.PixelBuffer once per Source pointer change.
	pb := matrix.UseMemo(c, func() *graphics.PixelBuffer {
		if p.Pixels != nil {
			return p.Pixels
		}
		if p.Source == nil {
			return nil
		}
		return graphics.PixelBufferFromImage(p.Source)
	}, p.Pixels, p.Source)

	_, setRefineTick := matrix.UseStateFunc(c, 0)
	cacheRef := matrix.UseRef(c, &imageScaleCache{})
	svc := c.Services()

	matrix.UseEffect(c, func() matrix.Cleanup {
		return func() {
			cache := cacheRef.Current
			cache.mu.Lock()
			cancel := cache.cancelRefine
			cache.cancelRefine = nil
			cache.mu.Unlock()
			if cancel != nil {
				cancel()
			}
		}
	}, matrix.OnMount)

	st := p.Style
	if st.Width.IsAuto() && st.Height.IsAuto() && st.FlexGrow == 0 {
		st.FlexGrow = 1
	}

	return matrix.Canvas(func(buf *term.Buffer, rect term.Rect) {
		if rect.Empty() {
			return
		}
		if p.BG.IsSet() {
			buf.FillRect(rect, p.BG, ' ')
		}
		if pb == nil || pb.Width <= 0 || pb.Height <= 0 {
			return
		}

		gcaps := buf.Caps.GraphicsCaps()
		resolved := graphics.ResolveMode(p.Mode, gcaps)
		cw, ch := graphics.SubcellDimensions(resolved, gcaps)
		cellAspect := gimage.CellAspect(buf.Caps)

		cache := cacheRef.Current
		cache.mu.Lock()
		// Reset interactive draft state immediately if image source, fit mode, or protocol changed.
		if cache.src != pb || cache.fit != p.Fit || cache.mode != resolved || cache.cellW != cw || cache.cellH != ch {
			cache.src = pb
			cache.fit = p.Fit
			cache.mode = resolved
			cache.cellW = cw
			cache.cellH = ch
			cache.scaledSrc = nil
			cache.scaledW = 0
			cache.scaledH = 0
			cache.coverBoxW = 0
			cache.coverBoxH = 0
			cache.coverCropped = nil
			cache.lastDstRect = term.Rect{}
			cache.lastMoveTime = time.Time{}
			cache.inDraft = false
			cache.refineGen++
			if cache.cancelRefine != nil {
				cache.cancelRefine()
				cache.cancelRefine = nil
			}
		}

		relBox := term.Rect{W: rect.W, H: rect.H}
		relDst := relBox
		src := pb
		switch p.Fit {
		case FitContain:
			relDst = gimage.ContainRect(relBox, pb.Width, pb.Height, cellAspect)
		case FitCover:
			if cache.coverCropped != nil && cache.coverBoxW == rect.W && cache.coverBoxH == rect.H {
				src = cache.coverCropped
			} else {
				src = gimage.CropForCover(pb, rect.W, rect.H, cellAspect)
				cache.coverBoxW = rect.W
				cache.coverBoxH = rect.H
				cache.coverCropped = src
			}
		case FitFill:
		}

		dstRect := term.Rect{
			X: rect.X + relDst.X,
			Y: rect.Y + relDst.Y,
			W: relDst.W,
			H: relDst.H,
		}
		if dstRect.Empty() || src.Width <= 0 || src.Height <= 0 {
			cache.mu.Unlock()
			return
		}

		// For large HalfBlock images undergoing continuous live resize drags (2nd+ dstRect move/resize
		// within halfBlockDraftWindow), temporarily blit ultra-compact 4x1 solid-BG runs (~7x smaller
		// ANSI payload -> ~2.5ms in xterm.js instead of ~18ms) and snap back to full 24-bit HalfBlock
		// 110ms after the drag pauses or ends. Single resizes and mount always render full-res!
		useDraft := false
		if resolved == graphics.ModeHalfBlock {
			var clk matrix.Clock
			if svc != nil {
				clk = svc.Clock()
			}
			now := time.Now()
			if clk != nil {
				now = clk.Now()
			}
			moved := !cache.lastDstRect.Empty() && cache.lastDstRect != dstRect
			if moved {
				if dstRect.W*dstRect.H >= halfBlockDraftMinCells &&
					!cache.lastMoveTime.IsZero() && now.Sub(cache.lastMoveTime) < halfBlockDraftWindow {
					cache.inDraft = true
				}
				cache.lastMoveTime = now
				if cache.inDraft && clk != nil {
					if cache.cancelRefine != nil {
						cache.cancelRefine()
					}
					cache.refineGen++
					gen := cache.refineGen
					cache.cancelRefine = clk.AfterFunc(halfBlockRefineDebounce, func() {
						cache.mu.Lock()
						if cache.refineGen != gen {
							cache.mu.Unlock()
							return
						}
						cache.inDraft = false
						cache.cancelRefine = nil
						cache.mu.Unlock()
						setRefineTick(func(v int) int { return v + 1 })
					})
				}
			}
			cache.lastDstRect = dstRect
			useDraft = cache.inDraft
		}

		if useDraft {
			blockW := halfBlockDraftBlockW
			if dstRect.W*dstRect.H >= 8000 {
				blockW = 6
			}
			coarseW := max(1, (dstRect.W+blockW-1)/blockW)
			coarseH := max(1, dstRect.H)
			if cache.scaledSrc != src || cache.scaledW != coarseW || cache.scaledH != coarseH || !cache.scaledDraft || cache.scratch == nil {
				if cache.scratch == nil {
					cache.scratch = graphics.NewPixelBuffer(coarseW, coarseH)
				}
				src.ScaleInto(cache.scratch, coarseW, coarseH)
				cache.hashed = nil
				cache.scaledSrc = src
				cache.scaledW = coarseW
				cache.scaledH = coarseH
				cache.scaledDraft = true
			}
			draftPB := cache.scratch
			cache.mu.Unlock()
			buf.BlitBlockRuns(dstRect, draftPB, blockW)
			return
		}

		var drawPB *graphics.PixelBuffer
		if resolved == graphics.ModeKitty {
			drawPB = src
		} else {
			targetW := dstRect.W * cw
			targetH := dstRect.H * ch
			// Key ScaleInto strictly on (src, targetW, targetH) so shifting FitContain horizontally
			// without changing target pixel dimensions skips ScaleInto completely!
			if cache.scaledSrc != src || cache.scaledW != targetW || cache.scaledH != targetH || cache.scaledDraft || cache.scratch == nil {
				if cache.scratch == nil {
					cache.scratch = graphics.NewPixelBuffer(targetW, targetH)
				}
				src.ScaleInto(cache.scratch, targetW, targetH)
				if resolved == graphics.ModeHalfBlock && dstRect.W*dstRect.H >= halfBlockDraftMinCells {
					gimage.CoalesceHalfBlockNoise(cache.scratch, 8, 6)
				}
				cache.hashed = nil
				cache.scaledSrc = src
				cache.scaledW = targetW
				cache.scaledH = targetH
				cache.scaledDraft = false
			}
			drawPB = cache.scratch
		}
		if drawPB == nil || drawPB.Width <= 0 || drawPB.Height <= 0 {
			cache.mu.Unlock()
			return
		}
		native := resolved == graphics.ModeKitty || resolved == graphics.ModeSixel
		var hash uint64
		if native {
			if cache.hashed != drawPB {
				cache.drawHash = drawPB.ContentHash()
				cache.hashed = drawPB
			}
			hash = cache.drawHash
		}
		cache.mu.Unlock()

		if native {
			buf.DrawImagePrehashed(imgID, dstRect, drawPB, hash, resolved)
		} else {
			buf.DrawImageWithID(imgID, dstRect, drawPB, resolved)
		}
	}, matrix.HostProps{
		Style:  st,
		TestID: p.TestID,
	})
}
