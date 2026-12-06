package ui

import (
	"hash/fnv"
	"image"
	"math"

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
	Source image.Image       // Any stdlib image.Image (PNG, JPEG, GIF, *term.PixelBuffer, etc.)
	Pixels *term.PixelBuffer // Optional pre-built PixelBuffer (takes precedence over Source)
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

		// Determine terminal cell aspect ratio (cellHeight / cellWidth, typically ~2.0).
		cellAspect := 2.0
		if buf.Caps.CellWidthPx > 0 && buf.Caps.CellHeightPx > 0 {
			cellAspect = float64(buf.Caps.CellHeightPx) / float64(buf.Caps.CellWidthPx)
		}

		dstRect := rect
		src := pb

		switch p.Fit {
		case FitContain:
			dstRect = fitContainCellRect(rect, pb.Width, pb.Height, cellAspect)
		case FitCover:
			src = cropForCover(pb, rect.W, rect.H, cellAspect)
		case FitFill:
			// Use full rect and full source directly.
		}

		if dstRect.Empty() || src.Width <= 0 || src.Height <= 0 {
			return
		}
		buf.DrawImageWithID(imgID, dstRect, src, p.Mode)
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
