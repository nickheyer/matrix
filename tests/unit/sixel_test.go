package matrix_test

import (
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestSixelImageIsADCSStartingAtTheCanvasOrigin(t *testing.T) {
	img := sixelNoise(16, 16, 7)
	page := ui.Box(ui.Props{Style: ui.Style{Padding: ui.Edges{Top: 1, Left: 2}}}, sixelCanvas(img, 2, 1))
	h := utils.Render(t, page, utils.WithSize(6, 3), sixelTerminal(8, 16))
	out := h.Terminal().TakeOutput()
	seq := sixelOnly(t, out)

	// P2=1 leaves the pixels the image does not paint showing the cell behind them; "1;1 declares
	// square pixels and the raster size.
	if want := "\x1bP0;1;0q\"1;1;16;16#"; !strings.HasPrefix(seq, want) {
		t.Fatalf("the Sixel image starts %q, want %q", seq[:min(len(seq), 40)], want)
	}
	vt := utils.NewVT(6, 3)
	vt.Feed(out[:strings.Index(out, seq)])
	if vt.X != 2 || vt.Y != 1 {
		t.Fatalf("the Sixel image starts with the cursor at (%d,%d), want the canvas origin (2,1)", vt.X, vt.Y)
	}
}

func TestSixelReproducesAnImageOfAtMost256ColorsExactly(t *testing.T) {
	img := ui.NewPixelBuffer(32, 32)
	for i := range 32 * 32 {
		k := i % 256
		sixelSet(img, i, uint8(k), uint8(255-k), uint8(k*7), 255)
	}
	if colors, _ := sixelColorCount(img); colors != 256 {
		t.Fatalf("the test image has %d colors, want exactly 256", colors)
	}
	pic := sixelDraw(t, img)
	sixelCheckCoverage(t, img, pic)
	sixelCheckWithin(t, img, pic, sixelPercentError)
	if got := len(pic.registers); got != 256 {
		t.Fatalf("%d color registers defined for 256 colors, want 256", got)
	}
}

func TestSixelPaintsOnlyPixelsAtLeastHalfOpaque(t *testing.T) {
	img := ui.NewPixelBuffer(16, 16)
	for i := range 256 {
		sixelSet(img, i, uint8(i), uint8(255-i), 7, uint8(i))
	}
	pic := sixelDraw(t, img)
	sixelCheckCoverage(t, img, pic)
	sixelCheckWithin(t, img, pic, sixelPercentError)
}

func TestSixelMedianCutKeepsEveryPixelInItsHistogramCell(t *testing.T) {
	img := ui.NewPixelBuffer(64, 48)
	for y := range 48 {
		for x := range 64 {
			block := x/8 + y/8*8
			sixelSet(img, y*64+x, uint8(block%8*32+x%8), uint8(block/8*40+y%8), uint8(128+(x+y)%8), 255)
		}
	}
	colors, cells := sixelColorCount(img)
	if colors <= sixelMaxRegisters || cells != 48 {
		t.Fatalf("the test image has %d colors in %d histogram cells, want more than 256 in 48", colors, cells)
	}
	pic := sixelDraw(t, img)
	sixelCheckCoverage(t, img, pic)
	sixelCheckWithin(t, img, pic, sixelCellError)
	if got := len(pic.registers); got != 48 {
		t.Fatalf("%d color registers defined for 48 histogram cells, want 48", got)
	}
}

func TestSixelMedianCutPaletteEntriesAreTheMeanOfTheirPixels(t *testing.T) {
	img := sixelNoise(64, 48, 1)
	pic := sixelDraw(t, img)
	sixelCheckCoverage(t, img, pic)
	sixelCheckRegisterMeans(t, img, pic)
	sixelCheckCellsShareRegisters(t, img, pic)
	if got := len(pic.registers); got != sixelMaxRegisters {
		t.Fatalf("%d color registers defined for an image of random colors, want all %d", got, sixelMaxRegisters)
	}
}

func TestSixelScalesTheImageToTheCanvasInPixels(t *testing.T) {
	solid := ui.NewPixelBuffer(3, 5)
	solid.Clear(ui.RGB(40, 160, 220))
	cases := []struct {
		name         string
		cellW, cellH int
		wantW, wantH int
	}{
		{"8x16 pixel cells when the terminal reports none", 0, 0, 16, 16},
		{"the terminal's 10x20 pixel cells", 10, 20, 20, 20},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := utils.Render(t, sixelCanvas(solid, 2, 1), utils.WithSize(2, 2), sixelTerminal(tc.cellW, tc.cellH))
			pic := sixelDecode(t, sixelOnly(t, h.Terminal().TakeOutput()))
			want := ui.NewPixelBuffer(tc.wantW, tc.wantH)
			want.Clear(ui.RGB(40, 160, 220))
			sixelCheckCoverage(t, want, pic)
			sixelCheckWithin(t, want, pic, sixelPercentError)
		})
	}
}

func TestSixelRunLengthEncodesRepeatedSixels(t *testing.T) {
	img := ui.NewPixelBuffer(80, 32)
	img.Clear(ui.RGB(255, 0, 0))
	h := utils.Render(t, sixelCanvas(img, 10, 2), utils.WithSize(10, 3), sixelTerminal(8, 16))
	// Each band of six rows is one repeat of the all-rows sixel '~'; the last band holds two rows ('B').
	want := "\x1bP0;1;0q\"1;1;80;32#0;2;100;0;0#0!80~-#0!80~-#0!80~-#0!80~-#0!80~-#0!80B\x1b\\"
	if got := sixelOnly(t, h.Terminal().TakeOutput()); got != want {
		t.Fatalf("a solid 80x32 image is sent as\n%q\nwant\n%q", got, want)
	}
}

func TestSixelSendsNothingWhenThereIsNothingToPaint(t *testing.T) {
	translucent := ui.NewPixelBuffer(16, 16)
	translucent.Clear(ui.RGBA(255, 255, 255, 127))
	cases := []struct {
		name string
		img  *ui.PixelBuffer
	}{
		{"nil image", nil},
		{"empty image", ui.NewPixelBuffer(0, 0)},
		{"fully transparent image", ui.NewPixelBuffer(16, 16)},
		{"image less than half opaque everywhere", translucent},
		{"image with fewer pixels than its size, unscaled", &ui.PixelBuffer{Width: 16, Height: 16}},
		{"image with fewer pixels than its size, scaled", &ui.PixelBuffer{Width: 4, Height: 4}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := utils.Render(t, sixelCanvas(tc.img, 2, 1), utils.WithSize(2, 2), sixelTerminal(8, 16))
			if seqs := sixelSequences(h.Terminal().TakeOutput()); len(seqs) != 0 {
				t.Fatalf("wrote %d Sixel images, want none: %q", len(seqs), seqs)
			}
		})
	}
}

func TestSixelEncodingOfAnImageDoesNotDependOnImagesEncodedBefore(t *testing.T) {
	a, b := sixelNoise(64, 48, 1), sixelNoise(80, 32, 2)
	want := map[*ui.PixelBuffer]string{}
	for _, img := range []*ui.PixelBuffer{a, b} {
		if colors, _ := sixelColorCount(img); colors <= sixelMaxRegisters {
			t.Fatalf("a %dx%d test image has only %d colors; it must take the median-cut path", img.Width, img.Height, colors)
		}
		want[img] = sixelOnly(t, sixelRender(t, img).Terminal().TakeOutput())
	}
	alternate := func(h *utils.Harness, first, second *ui.PixelBuffer) error {
		h.Terminal().ResetOutput()
		for frame := range 10 {
			img := first
			if frame%2 == 1 {
				img = second
			}
			h.ReRender(sixelCanvas(img, img.Width/8, img.Height/16))
			got := sixelSequences(h.Terminal().TakeOutput())
			if len(got) != 1 {
				return fmt.Errorf("frame %d wrote %d Sixel images, want 1", frame, len(got))
			}
			if got[0] != want[img] {
				return fmt.Errorf("frame %d: the %dx%d image encodes differently than on a fresh root", frame, img.Width, img.Height)
			}
		}
		return nil
	}

	if err := alternate(sixelRender(t, a), b, a); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := range 6 {
		first, second := b, a
		if i%2 == 1 {
			first, second = a, b
		}
		h := sixelRender(t, second)
		wg.Go(func() {
			if err := alternate(h, first, second); err != nil {
				t.Errorf("root %d: %v", i, err)
			}
		})
	}
	wg.Wait()
}

func TestSixelReencodingAFrameReusesTheQuantizerScratch(t *testing.T) {
	a, b := sixelNoise(64, 48, 3), sixelNoise(64, 48, 4)
	h := sixelRender(t, a)
	h.Terminal().ResetOutput()
	h.ReRender(sixelCanvas(b, 8, 3))
	if n := len(sixelSequences(h.Terminal().TakeOutput())); n != 1 {
		t.Fatalf("re-rendering with another image wrote %d Sixel images, want 1", n)
	}

	perFrame := make([]uint64, 31)
	var ms runtime.MemStats
	for i := range perFrame {
		img := a
		if i%2 == 1 {
			img = b
		}
		runtime.ReadMemStats(&ms)
		before := ms.TotalAlloc
		h.ReRender(sixelCanvas(img, 8, 3))
		runtime.ReadMemStats(&ms)
		perFrame[i] = ms.TotalAlloc - before
		h.Terminal().ResetOutput()
	}
	// The quantizer's histogram scratch takes about 1.5 MB to rebuild. A frame that reuses it
	// allocates about 19 KB, mostly the 6 KB pixel-to-palette index slice and the 8 KB exact-color
	// map the quantizer fills before it falls back to median cut. sync.Pool still loses the scratch
	// now and then (at a GC, when the goroutine changes P, and on a quarter of Puts under the race
	// detector), so the bound is on the lower quartile: it fails when most frames rebuild it.
	slices.Sort(perFrame)
	if quartile := perFrame[len(perFrame)/4]; quartile > 256<<10 {
		t.Fatalf("three quarters of the frames re-encoding a 64x48 image allocated at least %d bytes (frames: %v): the quantizer scratch is not reused",
			quartile, perFrame)
	}
}

func FuzzSixelEncode(f *testing.F) {
	f.Add(uint8(4), uint8(4), []byte{255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255, 255, 255, 255, 255})
	f.Add(uint8(32), uint8(16), []byte{10, 20, 30, 255, 200, 150, 80, 255, 90, 40, 220, 200})
	f.Add(uint8(39), uint8(27), []byte{200, 150, 129, 255})
	f.Add(uint8(2), uint8(2), []byte{0, 0, 0, 0})

	f.Fuzz(func(t *testing.T, w8, h8 uint8, seed []byte) {
		w, h := int(w8%40)+1, int(h8%28)+1
		img := ui.NewPixelBuffer(w, h)
		if len(seed) > 0 {
			for i := 0; i < len(img.Pix); i += 4 {
				p := i / 4
				img.Pix[i+0] = seed[p%len(seed)] ^ uint8(i)
				img.Pix[i+1] = seed[(p+1)%len(seed)] ^ uint8(i>>3)
				img.Pix[i+2] = seed[(p+2)%len(seed)] ^ uint8(i>>5)
				img.Pix[i+3] = seed[(p+3)%len(seed)]
			}
		}
		// One cell of exactly w x h pixels, so the encoder sees the image unscaled.
		out := utils.Render(t, sixelCanvas(img, 1, 1), utils.WithSize(1, 2), sixelTerminal(w, h)).Terminal().TakeOutput()
		seqs := sixelSequences(out)
		colors, cells := sixelColorCount(img)
		if colors == 0 {
			if len(seqs) != 0 {
				t.Fatalf("an image with no pixel at least half opaque wrote %d Sixel images", len(seqs))
			}
			return
		}
		if len(seqs) != 1 {
			t.Fatalf("wrote %d Sixel images, want 1", len(seqs))
		}
		pic := sixelDecode(t, seqs[0])
		sixelCheckCoverage(t, img, pic)
		if colors <= sixelMaxRegisters {
			sixelCheckWithin(t, img, pic, sixelPercentError)
			return
		}
		sixelCheckRegisterMeans(t, img, pic)
		sixelCheckCellsShareRegisters(t, img, pic)
		if cells <= sixelMaxRegisters {
			sixelCheckWithin(t, img, pic, sixelCellError)
		}
	})
}

// sixelTerminal is a truecolor terminal that shows Sixel graphics in cells of cellW x cellH pixels.
func sixelTerminal(cellW, cellH int) utils.Option {
	return utils.WithCapabilities(ui.Capabilities{ColorProfile: ui.ProfileTrueColor, Sixel: true, CellWidthPx: cellW, CellHeightPx: cellH})
}

func sixelCanvas(img *ui.PixelBuffer, cols, rows int) ui.Node {
	return ui.Canvas(func(buf *ui.Buffer, rect ui.Rect) {
		buf.DrawImage(rect, img, ui.GraphicsSixel)
	}, ui.Props{Style: ui.Style{Width: ui.Cells(cols), Height: ui.Cells(rows)}})
}

// sixelRender shows img unscaled in 8x16 pixel cells, on a screen big enough for any image of up
// to 80x48 pixels plus the bottom row, which the renderer keeps free of Sixel images because
// drawing on it would scroll the screen.
func sixelRender(tb utils.TB, img *ui.PixelBuffer) *utils.Harness {
	return utils.Render(tb, sixelCanvas(img, img.Width/8, img.Height/16), utils.WithSize(10, 4), sixelTerminal(8, 16))
}

// sixelDraw shows img unscaled and decodes the Sixel image written for it.
func sixelDraw(t *testing.T, img *ui.PixelBuffer) *sixelPicture {
	t.Helper()
	return sixelDecode(t, sixelOnly(t, sixelRender(t, img).Terminal().TakeOutput()))
}

// sixelSequences returns the Sixel images (DCS sequences whose parameters end in 'q') in out.
func sixelSequences(out string) []string {
	var seqs []string
	for {
		start := strings.Index(out, "\x1bP")
		if start < 0 {
			return seqs
		}
		end := strings.Index(out[start:], "\x1b\\")
		if end < 0 {
			return seqs
		}
		seq := out[start : start+end+2]
		params, _, isSixel := strings.Cut(seq[2:], "q")
		if isSixel && strings.Trim(params, "0123456789;") == "" {
			seqs = append(seqs, seq)
		}
		out = out[start+end+2:]
	}
}

func sixelOnly(t *testing.T, out string) string {
	t.Helper()
	seqs := sixelSequences(out)
	if len(seqs) != 1 {
		t.Fatalf("the frame holds %d Sixel images, want 1:\n%q", len(seqs), out)
	}
	return seqs[0]
}

// sixelPicture is what a terminal paints for one Sixel image.
type sixelPicture struct {
	w, h      int
	registers map[int][3]uint8 // the color registers the image defines, in 0-255 per channel
	painted   []int            // the register each pixel was last painted with, -1 if it was not
}

// sixelDecode paints seq the way a terminal does and fails on anything a terminal would reject or
// that would paint outside the raster the image declares.
func sixelDecode(t testing.TB, seq string) *sixelPicture {
	t.Helper()
	_, body, ok := strings.Cut(seq, "q")
	if !strings.HasPrefix(seq, "\x1bP") || !ok || !strings.HasSuffix(body, "\x1b\\") {
		t.Fatalf("%q is not a Sixel DCS", seq)
	}
	body = strings.TrimSuffix(body, "\x1b\\")
	pic := &sixelPicture{registers: make(map[int][3]uint8)}
	color, x, band := -1, 0, 0
	i := 0
	numbers := func() []int {
		var ns []int
		for {
			n, digits := 0, 0
			for ; i < len(body) && body[i] >= '0' && body[i] <= '9'; i++ {
				n = n*10 + int(body[i]-'0')
				digits++
			}
			if digits == 0 {
				t.Fatalf("Sixel byte %d: missing number in %q", i, body[:min(len(body), i+8)])
			}
			ns = append(ns, n)
			if i >= len(body) || body[i] != ';' {
				return ns
			}
			i++
		}
	}
	paint := func(repeat int, sixel byte) {
		if pic.painted == nil || color < 0 {
			t.Fatalf("Sixel byte %d: data before the raster attributes and a color", i)
		}
		for col := x; col < x+repeat; col++ {
			for bit := range 6 {
				if (sixel-'?')&(1<<bit) == 0 {
					continue
				}
				y := band*6 + bit
				if col >= pic.w || y >= pic.h {
					t.Fatalf("Sixel byte %d paints (%d,%d) outside the declared %dx%d raster", i, col, y, pic.w, pic.h)
				}
				pic.painted[y*pic.w+col] = color
			}
		}
		x += repeat
	}
	for i < len(body) {
		c := body[i]
		i++
		switch {
		case c == '"':
			ns := numbers()
			if len(ns) != 4 || ns[0] != 1 || ns[1] != 1 || pic.painted != nil {
				t.Fatalf("raster attributes %v, want 1;1;width;height once before any data", ns)
			}
			pic.w, pic.h = ns[2], ns[3]
			pic.painted = slices.Repeat([]int{-1}, pic.w*pic.h)
		case c == '#':
			ns := numbers()
			switch {
			case len(ns) == 1:
				if _, ok := pic.registers[ns[0]]; !ok {
					t.Fatalf("color %d is selected before it is defined", ns[0])
				}
				color = ns[0]
			case len(ns) == 5 && ns[1] == 2 && max(ns[2], ns[3], ns[4]) <= 100:
				pic.registers[ns[0]] = [3]uint8{sixelFromPercent(ns[2]), sixelFromPercent(ns[3]), sixelFromPercent(ns[4])}
			default:
				t.Fatalf("color introducer #%v, want a register number or an RGB percent definition", ns)
			}
		case c == '!':
			n := numbers()
			if len(n) != 1 || i >= len(body) || body[i] < '?' || body[i] > '~' {
				t.Fatalf("Sixel byte %d: repeat introducer without a count and a sixel", i)
			}
			i++
			paint(n[0], body[i-1])
		case c == '$':
			x = 0
		case c == '-':
			x, band = 0, band+1
		case c >= '?' && c <= '~':
			paint(1, c)
		default:
			t.Fatalf("Sixel byte %d: unexpected %q", i-1, c)
		}
	}
	if pic.painted == nil {
		t.Fatal("the Sixel image declares no raster size")
	}
	if len(pic.registers) > sixelMaxRegisters {
		t.Fatalf("the Sixel image defines %d color registers, more than %d", len(pic.registers), sixelMaxRegisters)
	}
	return pic
}

func sixelFromPercent(p int) uint8 { return uint8((p*255 + 50) / 100) }

// sixelCheckCoverage fails unless pic has src's size and paints exactly the pixels of src that are
// at least half opaque: Sixel has no partial transparency.
func sixelCheckCoverage(t testing.TB, src *ui.PixelBuffer, pic *sixelPicture) {
	t.Helper()
	if pic.w != src.Width || pic.h != src.Height {
		t.Fatalf("the Sixel raster is %dx%d, want %dx%d", pic.w, pic.h, src.Width, src.Height)
	}
	for i, reg := range pic.painted {
		if alpha := src.Pix[i*4+3]; (alpha >= 128) != (reg >= 0) {
			t.Fatalf("pixel (%d,%d) with alpha %d is painted: %v", i%src.Width, i/src.Width, alpha, reg >= 0)
		}
	}
}

// sixelCheckWithin fails when a painted pixel shows a color more than tol away from src in any channel.
func sixelCheckWithin(t testing.TB, src *ui.PixelBuffer, pic *sixelPicture, tol int) {
	t.Helper()
	for i, reg := range pic.painted {
		if reg < 0 {
			continue
		}
		got, want := pic.registers[reg], [3]uint8(src.Pix[i*4:i*4+3])
		for ch := range 3 {
			if d := int(got[ch]) - int(want[ch]); d > tol || d < -tol {
				t.Fatalf("pixel (%d,%d) shows %v, want %v within %d", i%src.Width, i/src.Width, got, want, tol)
			}
		}
	}
}

// sixelCheckRegisterMeans fails unless every register shows the mean color of the source pixels
// painted with it. The encoder rounds the mean to a whole channel value and then to a percent.
func sixelCheckRegisterMeans(t testing.TB, src *ui.PixelBuffer, pic *sixelPicture) {
	t.Helper()
	sums := make(map[int][4]int)
	for i, reg := range pic.painted {
		if reg >= 0 {
			s := sums[reg]
			s[0], s[1], s[2], s[3] = s[0]+int(src.Pix[i*4]), s[1]+int(src.Pix[i*4+1]), s[2]+int(src.Pix[i*4+2]), s[3]+1
			sums[reg] = s
		}
	}
	for reg, s := range sums {
		got := pic.registers[reg]
		for ch := range 3 {
			if mean := float64(s[ch]) / float64(s[3]); math.Abs(float64(got[ch])-mean) > 0.5+sixelPercentError {
				t.Fatalf("register %d shows %v for %d pixels whose channel %d averages %.2f", reg, got, s[3], ch, mean)
			}
		}
	}
}

// sixelCheckCellsShareRegisters fails unless pixels in the same histogram cell of the quantizer
// (the same top 5 bits in every channel) are painted with the same register.
func sixelCheckCellsShareRegisters(t testing.TB, src *ui.PixelBuffer, pic *sixelPicture) {
	t.Helper()
	regOf := make(map[int]int)
	for i, reg := range pic.painted {
		if reg < 0 {
			continue
		}
		cell := sixelCell(src.Pix[i*4:])
		if prev, ok := regOf[cell]; ok && prev != reg {
			t.Fatalf("pixel (%d,%d) is painted with register %d, another pixel of its histogram cell with %d", i%src.Width, i/src.Width, reg, prev)
		}
		regOf[cell] = reg
	}
}

// sixelColorCount returns how many distinct colors the at least half opaque pixels of img have,
// and how many histogram cells of the quantizer they fall into.
func sixelColorCount(img *ui.PixelBuffer) (colors, cells int) {
	colorSet, cellSet := make(map[[3]uint8]bool), make(map[int]bool)
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i+3] >= 128 {
			colorSet[[3]uint8(img.Pix[i:i+3])] = true
			cellSet[sixelCell(img.Pix[i:])] = true
		}
	}
	return len(colorSet), len(cellSet)
}

func sixelCell(rgb []byte) int { return int(rgb[0]>>3)<<10 | int(rgb[1]>>3)<<5 | int(rgb[2]>>3) }

func sixelSet(img *ui.PixelBuffer, i int, r, g, b, a uint8) {
	img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = r, g, b, a
}

// sixelNoise returns a w x h image of random colors with about one pixel in 17 transparent.
func sixelNoise(w, h int, seed uint64) *ui.PixelBuffer {
	rng := rand.New(rand.NewPCG(seed, seed))
	img := ui.NewPixelBuffer(w, h)
	for i := range w * h {
		alpha := uint8(255)
		if rng.IntN(17) == 0 {
			alpha = 0
		}
		sixelSet(img, i, uint8(rng.IntN(256)), uint8(rng.IntN(256)), uint8(rng.IntN(256)), alpha)
	}
	return img
}

const (
	// Sixel color registers hold whole percentages: a channel converted to the nearest percent and
	// back moves by at most 1 (1 -> 0% -> 0).
	sixelPercentError = 1
	// The median-cut quantizer histograms colors by the top 5 bits of each channel and gives every
	// pixel the mean color of the histogram cells sharing its palette entry. With at most 256
	// occupied cells each cell gets an entry of its own, whose mean has the pixel's top 5 bits and
	// so is at most 7 away from it.
	sixelCellError = 7 + sixelPercentError
	// The encoder defines at most 256 color registers, the number xterm and most Sixel terminals have.
	sixelMaxRegisters = 256
)

func BenchmarkSixelEncode320x240(b *testing.B) {
	imgA := sixelNoise(320, 240, 42)
	imgB := sixelNoise(320, 240, 99)
	h := utils.Render(b, sixelCanvas(imgA, 40, 15), utils.WithSize(40, 16), sixelTerminal(8, 16))
	h.Terminal().ResetOutput()

	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		img := imgA
		if i&1 == 0 {
			img = imgB
		}
		i++
		h.ReRender(sixelCanvas(img, 40, 15))
		h.Terminal().ResetOutput()
	}
}
