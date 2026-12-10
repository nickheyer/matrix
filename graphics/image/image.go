package image

import (
	stdimage "image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"

	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/term"
)

// FitMode controls how source image dimensions map into a target terminal cell box.
type FitMode uint8

// FitMode constants specify aspect-ratio fitting modes.
const (
	// FitContain preserves aspect ratio and centers the image inside the box.
	FitContain FitMode = iota
	// FitCover preserves aspect ratio and fills the box, center-cropping overflow.
	FitCover
	// FitFill stretches the image to fill the box completely.
	FitFill
)

// CellAspect returns the pixel height-to-width aspect ratio of one terminal
// cell reported by caps, defaulting to 2.0 when unavailable.
func CellAspect(caps term.Capabilities) float64 {
	if caps.CellWidthPx > 0 && caps.CellHeightPx > 0 {
		return float64(caps.CellHeightPx) / float64(caps.CellWidthPx)
	}
	return 2.0
}

// Decode decodes a PNG, JPEG, or GIF stream into a [*graphics.PixelBuffer].
func Decode(r io.Reader) (*graphics.PixelBuffer, error) {
	img, _, err := stdimage.Decode(r)
	if err != nil {
		return nil, err
	}
	return graphics.PixelBufferFromImage(img), nil
}

// LoadFile opens and decodes an image file at path into a [*graphics.PixelBuffer].
func LoadFile(path string) (*graphics.PixelBuffer, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return Decode(f)
}

// ContainRect computes a centered sub-rectangle inside box preserving an image
// aspect ratio of imgW:imgH in terminal cells of height/width ratio cellAspect.
func ContainRect(box term.Rect, imgW, imgH int, cellAspect float64) term.Rect {
	if box.Empty() || imgW <= 0 || imgH <= 0 || cellAspect <= 0 {
		return box
	}
	imgAspect := float64(imgW) / float64(imgH)
	boxVisualW := float64(box.W)
	boxVisualH := float64(box.H) * cellAspect

	var targetW, targetH int
	if imgAspect >= boxVisualW/boxVisualH {
		targetW = box.W
		targetH = int(math.Round((float64(targetW) / imgAspect) / cellAspect))
	} else {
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

// CropForCover returns a center-cropped view of pb matching a (cols x rows)
// terminal rectangle at cellAspect so scaling fills without distortion.
func CropForCover(pb *graphics.PixelBuffer, cols, rows int, cellAspect float64) *graphics.PixelBuffer {
	if pb == nil || pb.Width <= 0 || pb.Height <= 0 || cols <= 0 || rows <= 0 || cellAspect <= 0 {
		return pb
	}
	targetAspect := float64(cols) / (float64(rows) * cellAspect)
	srcAspect := float64(pb.Width) / float64(pb.Height)
	if math.Abs(srcAspect-targetAspect) < 1e-3 {
		return pb
	}
	if srcAspect > targetAspect {
		cropW := max(1, int(math.Round(float64(pb.Height)*targetAspect)))
		if cropW >= pb.Width {
			return pb
		}
		return pb.SubImage((pb.Width-cropW)/2, 0, cropW, pb.Height)
	}
	cropH := max(1, int(math.Round(float64(pb.Width)/targetAspect)))
	if cropH >= pb.Height {
		return pb
	}
	return pb.SubImage(0, (pb.Height-cropH)/2, pb.Width, cropH)
}

// CoalesceHalfBlockNoise snaps imperceptible sub-JND RGB deltas horizontally
// and vertically inside a half-block pixel buffer to cut TrueColor SGR output.
func CoalesceHalfBlockNoise(pb *graphics.PixelBuffer, hTol, vTol int) {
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

// ViewState tracks normalized zoom and pan offsets for interactive image viewers.
type ViewState struct {
	Zoom float64
	PanX float64
	PanY float64
}

// Normalized returns v with Zoom clamped to [0.1, 16.0] (defaulting <= 0 or non-finite to 1.0).
func (v ViewState) Normalized() ViewState {
	if math.IsNaN(v.Zoom) || math.IsInf(v.Zoom, 0) || v.Zoom <= 0 {
		v.Zoom = 1.0
	}
	if v.Zoom < 0.1 {
		v.Zoom = 0.1
	} else if v.Zoom > 16.0 {
		v.Zoom = 16.0
	}
	if math.IsNaN(v.PanX) || math.IsInf(v.PanX, 0) {
		v.PanX = 0
	}
	if math.IsNaN(v.PanY) || math.IsInf(v.PanY, 0) {
		v.PanY = 0
	}
	return v
}

// ZoomBy scales Zoom by factor and normalizes.
func (v ViewState) ZoomBy(factor float64) ViewState {
	v = v.Normalized()
	if factor > 0 && !math.IsNaN(factor) && !math.IsInf(factor, 0) {
		v.Zoom *= factor
	}
	return v.Normalized()
}

// PanBy translates PanX and PanY by (dx, dy).
func (v ViewState) PanBy(dx, dy float64) ViewState {
	v = v.Normalized()
	v.PanX += dx
	v.PanY += dy
	return v
}

// Reset restores default 1x unpanned view state.
func (v ViewState) Reset() ViewState {
	return ViewState{Zoom: 1.0}
}
