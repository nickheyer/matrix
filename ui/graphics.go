package ui

import (
	"hash/fnv"
	"image"
	"math"
	"sync"
	"time"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/fiber"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// ImageFit controls how ui.Image maps source image aspect ratios into its layout box.
type ImageFit uint8

const (
	// FitContain preserves aspect ratio and centers the image inside the box (letterboxed).
	FitContain ImageFit = iota
	// FitCover preserves aspect ratio and fills the entire box, center-cropping overflow.
	FitCover
	// FitFill stretches the image to fill the box exactly.
	FitFill
)

// ImageProps configures the ui.Image widget.
type ImageProps struct {
	Source image.Image // Any stdlib image.Image (PNG, JPEG, GIF, *term.PixelBuffer, etc.)
	// Pixels is an optional pre-built PixelBuffer (takes precedence over Source). The buffer is
	// identified by its pointer: scaled copies, crops and the content hash are cached per
	// buffer, so show new pixels by passing a different buffer (swap two for animation) rather
	// than by writing into the one already on screen.
	Pixels *term.PixelBuffer
	Mode   term.GraphicsMode // Defaults to GraphicsAuto (Kitty -> Sixel -> HalfBlock)
	Fit    ImageFit          // Defaults to FitContain (preserves aspect ratio)
	BG     style.Color       // Optional letterbox background fill
	Style  style.Style
	TestID string
}

// Image displays any Go image.Image or *term.PixelBuffer using the highest-fidelity terminal
// graphics protocol available (Kitty -> Sixel -> HalfBlock, or an explicit GraphicsMode) with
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
	src          *term.PixelBuffer
	fit          ImageFit
	mode         term.GraphicsMode
	cellW        int
	cellH        int
	scaledSrc    *term.PixelBuffer
	scaledW      int
	scaledH      int
	scaledDraft  bool
	scratch      *term.PixelBuffer // cache-owned reusable PixelBuffer for ScaleInto
	coverBoxW    int
	coverBoxH    int
	coverCropped *term.PixelBuffer
	// Content hash of the buffer last handed to a native graphics protocol. Hashing reads every
	// pixel, so it is done once per buffer (and again after scratch is refilled), not per paint.
	hashed   *term.PixelBuffer
	drawHash uint64

	lastDstRect  term.Rect
	lastMoveTime time.Time
	inDraft      bool
	refineGen    uint64
	cancelRefine fiber.Cleanup
}

func imageComponent(c *fiber.Ctx, p ImageProps) matrix.Node {
	idStr := fiber.UseId(c)
	imgID := fiber.UseMemo(c, func() uint32 {
		h := fnv.New32a()
		_, _ = h.Write([]byte(idStr))
		v := h.Sum32()
		if v == 0 {
			v = 1
		}
		return v
	}, idStr)

	// Convert image.Image -> *term.PixelBuffer once per Source pointer change.
	pb := fiber.UseMemo(c, func() *term.PixelBuffer {
		if p.Pixels != nil {
			return p.Pixels
		}
		if p.Source == nil {
			return nil
		}
		return term.PixelBufferFromImage(p.Source)
	}, p.Pixels, p.Source)

	_, setRefineTick := fiber.UseStateFunc(c, 0)
	cacheRef := fiber.UseRef(c, &imageScaleCache{})
	svc := c.Services()

	fiber.UseEffect(c, func() fiber.Cleanup {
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
	}, fiber.OnMount)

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

		resolved := term.ResolveGraphicsMode(p.Mode, buf.Caps)
		cw, ch := term.SubcellDimensions(resolved, buf.Caps)
		cellAspect := 2.0
		if buf.Caps.CellWidthPx > 0 && buf.Caps.CellHeightPx > 0 {
			cellAspect = float64(buf.Caps.CellHeightPx) / float64(buf.Caps.CellWidthPx)
		}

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
			relDst = fitContainCellRect(relBox, pb.Width, pb.Height, cellAspect)
		case FitCover:
			if cache.coverCropped != nil && cache.coverBoxW == rect.W && cache.coverBoxH == rect.H {
				src = cache.coverCropped
			} else {
				src = cropForCover(pb, rect.W, rect.H, cellAspect)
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
		if resolved == term.GraphicsHalfBlock {
			var clk fiber.Clock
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
					cache.scratch = term.NewPixelBuffer(coarseW, coarseH)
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

		var drawPB *term.PixelBuffer
		if resolved == term.GraphicsKitty {
			drawPB = src
		} else {
			targetW := dstRect.W * cw
			targetH := dstRect.H * ch
			// Key ScaleInto strictly on (src, targetW, targetH) so shifting FitContain horizontally
			// without changing target pixel dimensions skips ScaleInto completely!
			if cache.scaledSrc != src || cache.scaledW != targetW || cache.scaledH != targetH || cache.scaledDraft || cache.scratch == nil {
				if cache.scratch == nil {
					cache.scratch = term.NewPixelBuffer(targetW, targetH)
				}
				src.ScaleInto(cache.scratch, targetW, targetH)
				if resolved == term.GraphicsHalfBlock && dstRect.W*dstRect.H >= halfBlockDraftMinCells {
					coalesceHalfBlockNoise(cache.scratch, 8, 6)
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
		native := resolved == term.GraphicsKitty || resolved == term.GraphicsSixel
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

func fitContainCellRect(box term.Rect, imgW, imgH int, cellAspect float64) term.Rect {
	if box.Empty() || imgW <= 0 || imgH <= 0 || cellAspect <= 0 {
		return box
	}
	// Compare visual aspect ratios in square-pixel space:
	// box visual width = box.W, box visual height = box.H * cellAspect.
	imgAspect := float64(imgW) / float64(imgH)
	boxVisualW := float64(box.W)
	boxVisualH := float64(box.H) * cellAspect

	var targetW, targetH int
	if imgAspect >= boxVisualW/boxVisualH {
		// Image is wider than box -> fit width.
		targetW = box.W
		targetH = int(math.Round((float64(targetW) / imgAspect) / cellAspect))
	} else {
		// Image is taller than box -> fit height.
		targetH = box.H
		targetW = int(math.Round(float64(targetH) * cellAspect * imgAspect))
	}
	targetW = max(1, min(box.W, targetW))
	targetH = max(1, min(box.H, targetH))
	return term.Rect{
		X: box.X + (box.W-targetW)/2,
		Y: box.Y + (box.H-targetH)/2,
		W: targetW,
		H: targetH,
	}
}

func cropForCover(pb *term.PixelBuffer, cols, rows int, cellAspect float64) *term.PixelBuffer {
	if pb == nil || pb.Width <= 0 || pb.Height <= 0 || cols <= 0 || rows <= 0 || cellAspect <= 0 {
		return pb
	}
	targetAspect := float64(cols) / (float64(rows) * cellAspect)
	srcAspect := float64(pb.Width) / float64(pb.Height)
	if math.Abs(srcAspect-targetAspect) < 1e-3 {
		return pb
	}
	if srcAspect > targetAspect {
		// Source is wider -> crop left/right.
		cropW := max(1, int(math.Round(float64(pb.Height)*targetAspect)))
		if cropW >= pb.Width {
			return pb
		}
		return pb.SubImage((pb.Width-cropW)/2, 0, cropW, pb.Height)
	}
	// Source is taller -> crop top/bottom.
	cropH := max(1, int(math.Round(float64(pb.Width)/targetAspect)))
	if cropH >= pb.Height {
		return pb
	}
	return pb.SubImage(0, (pb.Height-cropH)/2, pb.Width, cropH)
}

// coalesceHalfBlockNoise snaps imperceptible sub-JND RGB deltas (Manhattan <= hTol horizontally,
// <= vTol vertically out of 765, ~1%) inside the cached HalfBlock image buffer. Cuts full-screen
// TrueColor ANSI output by ~30-35% while preserving smooth gradients and vertical half-block detail.
func coalesceHalfBlockNoise(pb *term.PixelBuffer, hTol, vTol int) {
	if pb == nil || pb.Width <= 1 || pb.Height <= 1 || (hTol <= 0 && vTol <= 0) {
		return
	}
	pix := pb.Pix
	w := pb.Width
	h := pb.Height
	absDiff := func(a, b uint8) int {
		if a >= b {
			return int(a - b)
		}
		return int(b - a)
	}
	// Horizontal run coalescing so adjacent cells reuse curFG / curBG without re-emitting SGR.
	if hTol > 0 {
		for y := 0; y < h; y++ {
			row := y * w * 4
			for x := 1; x < w; x++ {
				cur := row + x*4
				prev := cur - 4
				if pix[cur+3] == 255 && pix[prev+3] == 255 {
					if absDiff(pix[cur], pix[prev])+absDiff(pix[cur+1], pix[prev+1])+absDiff(pix[cur+2], pix[prev+2]) <= hTol {
						pix[cur] = pix[prev]
						pix[cur+1] = pix[prev+1]
						pix[cur+2] = pix[prev+2]
					}
				}
			}
		}
	}
	// Vertical half-block pair snapping so near-uniform cells emit plain ' ' (0 FG SGR bytes).
	if vTol > 0 {
		for y := 0; y+1 < h; y += 2 {
			tRow := y * w * 4
			bRow := (y + 1) * w * 4
			for x := 0; x < w; x++ {
				to := tRow + x*4
				bo := bRow + x*4
				if pix[to+3] == 255 && pix[bo+3] == 255 {
					if absDiff(pix[to], pix[bo])+absDiff(pix[to+1], pix[bo+1])+absDiff(pix[to+2], pix[bo+2]) <= vTol {
						pix[bo] = pix[to]
						pix[bo+1] = pix[to+1]
						pix[bo+2] = pix[to+2]
					}
				}
			}
		}
	}
}
