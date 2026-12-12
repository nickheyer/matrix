package matrix_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestNewPixelBufferAllocatesATransparentImage(t *testing.T) {
	cases := []struct {
		w, h         int
		wantW, wantH int
	}{
		{3, 2, 3, 2},
		{0, 0, 0, 0},
		{-1, 4, 0, 4},
		{5, -2, 5, 0},
	}
	for _, tc := range cases {
		pb := ui.NewPixelBuffer(tc.w, tc.h)
		if pb.Width != tc.wantW || pb.Height != tc.wantH || len(pb.Pix) != tc.wantW*tc.wantH*4 {
			t.Errorf("NewPixelBuffer(%d, %d) is %dx%d with %d bytes, want %dx%d with %d bytes",
				tc.w, tc.h, pb.Width, pb.Height, len(pb.Pix), tc.wantW, tc.wantH, tc.wantW*tc.wantH*4)
		}
		if slices.ContainsFunc(pb.Pix, func(b byte) bool { return b != 0 }) {
			t.Errorf("NewPixelBuffer(%d, %d) is not transparent", tc.w, tc.h)
		}
	}
}

func TestClearFillsEveryPixel(t *testing.T) {
	r, g, b := ui.ANSI16(1).ResolveRGB()
	cases := []struct {
		name  string
		color ui.Color
		want  ui.Color
	}{
		{"opaque", ui.RGB(10, 20, 30), ui.RGB(10, 20, 30)},
		{"translucent", ui.RGBA(10, 20, 30, 40), ui.RGBA(10, 20, 30, 40)},
		{"palette", ui.ANSI16(1), ui.RGB(r, g, b)},
		{"NoColor", ui.NoColor, ui.NoColor},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pb := ui.NewPixelBuffer(3, 2)
			pb.Clear(ui.RGB(1, 2, 3))
			pb.Clear(tc.color)
			for y := range 2 {
				for x := range 3 {
					if got := pb.Pixel(x, y); got != tc.want {
						t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, got, tc.want)
					}
				}
			}
		})
	}
}

func TestSetPixelCompositesSourceOverTheExistingPixel(t *testing.T) {
	halfRed := ui.RGBA(255, 0, 0, 128)
	cases := []struct {
		name     string
		dst, src ui.Color
		want     ui.Color
	}{
		{"opaque replaces", ui.RGB(0, 0, 255), ui.RGB(1, 2, 3), ui.RGB(1, 2, 3)},
		{"translucent onto transparent is stored as is", ui.NoColor, halfRed, halfRed},
		{"translucent over opaque blends", ui.RGB(0, 0, 255), halfRed, ui.RGB(128, 0, 127)},
		{"translucent over translucent accumulates alpha", ui.RGBA(0, 0, 255, 128), halfRed, ui.RGBA(170, 0, 85, 192)},
		{"fully transparent leaves the pixel", ui.RGB(0, 0, 255), ui.RGBA(255, 0, 0, 0), ui.RGB(0, 0, 255)},
		{"NoColor leaves the pixel", ui.RGB(0, 0, 255), ui.NoColor, ui.RGB(0, 0, 255)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pb := ui.NewPixelBuffer(1, 1)
			pb.SetPixel(0, 0, tc.dst)
			pb.SetPixel(0, 0, tc.src)
			if got := pb.Pixel(0, 0); got != tc.want {
				t.Fatalf("%v over %v = %v, want %v", tc.src, tc.dst, got, tc.want)
			}
		})
	}
}

func TestPixelIsNoColorWhereTransparentOrOutsideTheBuffer(t *testing.T) {
	pb := ui.NewPixelBuffer(2, 2)
	pb.SetPixel(1, 1, ui.RGB(9, 9, 9))
	for _, p := range []image.Point{{0, 0}, {-1, 0}, {0, -1}, {2, 0}, {0, 2}} {
		if got := pb.Pixel(p.X, p.Y); got != ui.NoColor {
			t.Errorf("Pixel(%d, %d) = %v, want NoColor", p.X, p.Y, got)
		}
	}
	if got := pb.Pixel(1, 1); got != ui.RGB(9, 9, 9) {
		t.Errorf("Pixel(1, 1) = %v, want #090909", got)
	}
}

func TestFillRectPaintsItsRectangleClippedToTheBuffer(t *testing.T) {
	cases := []struct {
		name       string
		x, y, w, h int
		want       []string
	}{
		{"inside", 1, 1, 2, 2, []string{
			"....",
			".##.",
			".##.",
			"....",
		}},
		{"over the top-left corner", -2, -2, 3, 4, []string{
			"#...",
			"#...",
			"....",
			"....",
		}},
		{"over the bottom-right corner", 3, 2, 5, 5, []string{
			"....",
			"....",
			"...#",
			"...#",
		}},
		{"zero width", 1, 1, 0, 2, pixelBlankMask(4, 4)},
		{"negative height", 1, 1, 2, -1, pixelBlankMask(4, 4)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pb := ui.NewPixelBuffer(4, 4)
			pb.FillRect(tc.x, tc.y, tc.w, tc.h, ui.RGB(0, 200, 100))
			expectPixelMask(t, pb, tc.want)
		})
	}
}

func TestStrokeRectOutlinesItsRectangle(t *testing.T) {
	cases := []struct {
		name       string
		x, y, w, h int
		want       []string
	}{
		{"box", 1, 1, 4, 3, []string{
			"......",
			".####.",
			".#..#.",
			".####.",
			"......",
		}},
		{"one row tall", 1, 2, 3, 1, []string{
			"......",
			"......",
			".###..",
			"......",
			"......",
		}},
		{"one column wide", 2, 0, 1, 4, []string{
			"..#...",
			"..#...",
			"..#...",
			"..#...",
			"......",
		}},
		{"empty", 1, 1, 0, 3, pixelBlankMask(6, 5)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pb := ui.NewPixelBuffer(6, 5)
			pb.StrokeRect(tc.x, tc.y, tc.w, tc.h, ui.RGB(255, 255, 255))
			expectPixelMask(t, pb, tc.want)
		})
	}
}

func TestDrawLinePaintsABresenhamLineBetweenItsEndpoints(t *testing.T) {
	cases := []struct {
		name           string
		x0, y0, x1, y1 int
		want           []string
	}{
		{"diagonal", 0, 0, 4, 4, []string{
			"#....",
			".#...",
			"..#..",
			"...#.",
			"....#",
		}},
		{"anti-diagonal drawn upwards", 0, 4, 4, 0, []string{
			"....#",
			"...#.",
			"..#..",
			".#...",
			"#....",
		}},
		{"shallow", 0, 1, 4, 3, []string{
			".....",
			"##...",
			"..##.",
			"....#",
			".....",
		}},
		{"steep", 3, 0, 2, 4, []string{
			"...#.",
			"...#.",
			"...#.",
			"..#..",
			"..#..",
		}},
		{"single point", 2, 2, 2, 2, []string{
			".....",
			".....",
			"..#..",
			".....",
			".....",
		}},
		{"crossing the edge", -3, 2, 2, 2, []string{
			".....",
			".....",
			"###..",
			".....",
			".....",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pb := ui.NewPixelBuffer(5, 5)
			pb.DrawLine(tc.x0, tc.y0, tc.x1, tc.y1, ui.RGB(255, 0, 0))
			expectPixelMask(t, pb, tc.want)
		})
	}
}

func TestDrawLineAAWeightsEachPixelByTheLinesCoverage(t *testing.T) {
	cases := []struct {
		name           string
		x0, y0, x1, y1 float64
		color          ui.Color
		want           [][]uint8
	}{
		{"on pixel centers, ends half covered", 1, 1, 4, 1, ui.RGB(0, 128, 255), [][]uint8{
			{0, 0, 0, 0, 0, 0},
			{0, 128, 255, 255, 128, 0},
			{0, 0, 0, 0, 0, 0},
		}},
		{"drawn right to left", 4, 1, 1, 1, ui.RGB(0, 128, 255), [][]uint8{
			{0, 0, 0, 0, 0, 0},
			{0, 128, 255, 255, 128, 0},
			{0, 0, 0, 0, 0, 0},
		}},
		{"straddling two rows", 0, 0.5, 5, 0.5, ui.RGB(0, 128, 255), [][]uint8{
			{64, 128, 128, 128, 128, 64},
			{64, 128, 128, 128, 128, 64},
			{0, 0, 0, 0, 0, 0},
		}},
		{"steep", 2, 0, 2, 2, ui.RGB(0, 128, 255), [][]uint8{
			{0, 0, 128, 0, 0, 0},
			{0, 0, 255, 0, 0, 0},
			{0, 0, 128, 0, 0, 0},
		}},
		{"diagonal", 0, 0, 2, 2, ui.RGB(0, 128, 255), [][]uint8{
			{128, 0, 0, 0, 0, 0},
			{0, 255, 0, 0, 0, 0},
			{0, 0, 128, 0, 0, 0},
		}},
		{"translucent color", 1, 1, 4, 1, ui.RGBA(0, 128, 255, 100), [][]uint8{
			{0, 0, 0, 0, 0, 0},
			{0, 50, 100, 100, 50, 0},
			{0, 0, 0, 0, 0, 0},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pb := ui.NewPixelBuffer(6, 3)
			pb.DrawLineAA(tc.x0, tc.y0, tc.x1, tc.y1, tc.color)
			if got := pixelAlphas(pb); !slices.EqualFunc(got, tc.want, slices.Equal) {
				t.Fatalf("alpha per pixel:\n%v\nwant:\n%v", got, tc.want)
			}
			for y := range pb.Height {
				for x := range pb.Width {
					if c := pb.Pixel(x, y); c.IsSet() && (c.R != 0 || c.G != 128 || c.B != 255) {
						t.Fatalf("pixel (%d,%d) = %v, want the line color #0080ff at some alpha", x, y, c)
					}
				}
			}
		})
	}
}

func TestDrawCircleOutlinesAMidpointCircle(t *testing.T) {
	cases := []struct {
		name string
		r    int
		want []string
	}{
		{"radius 3", 3, []string{
			".........",
			"...###...",
			"..#...#..",
			".#.....#.",
			".#.....#.",
			".#.....#.",
			"..#...#..",
			"...###...",
			".........",
		}},
		{"radius 0", 0, []string{
			".........",
			".........",
			".........",
			".........",
			"....#....",
			".........",
			".........",
			".........",
			".........",
		}},
		{"negative radius", -1, pixelBlankMask(9, 9)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pb := ui.NewPixelBuffer(9, 9)
			pb.DrawCircle(4, 4, tc.r, ui.RGB(200, 0, 200))
			expectPixelMask(t, pb, tc.want)
		})
	}
}

func TestFillCirclePaintsEveryPixelWithinTheRadius(t *testing.T) {
	cases := []struct {
		name      string
		cx, cy, r int
		want      []string
	}{
		{"inside", 3, 3, 2, []string{
			".......",
			"...#...",
			"..###..",
			".#####.",
			"..###..",
			"...#...",
			".......",
		}},
		{"over the corner", 0, 0, 2, []string{
			"###....",
			"##.....",
			"#......",
			".......",
			".......",
			".......",
			".......",
		}},
		{"negative radius", 3, 3, -1, pixelBlankMask(7, 7)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pb := ui.NewPixelBuffer(7, 7)
			pb.FillCircle(tc.cx, tc.cy, tc.r, ui.RGB(255, 255, 0))
			expectPixelMask(t, pb, tc.want)
		})
	}
}

func TestFillTriangleFillsItsInterior(t *testing.T) {
	pb := ui.NewPixelBuffer(8, 8)
	pb.FillTriangle(1, 1, 6, 1, 1, 6, ui.RGB(12, 34, 56))
	expectPixelMask(t, pb, []string{
		"........",
		".######.",
		".#####..",
		".####...",
		".###....",
		".##.....",
		"........",
		"........",
	})
}

func TestFillPolygonFillsBetweenAlternateEdgeCrossings(t *testing.T) {
	cases := []struct {
		name string
		pts  [][2]int
		want []string
	}{
		{"concave U", [][2]int{{0, 0}, {2, 0}, {2, 3}, {4, 3}, {4, 0}, {6, 0}, {6, 5}, {0, 5}}, []string{
			"###.###",
			"###.###",
			"###.###",
			"#######",
			"#######",
			".......",
		}},
		{"partly outside", [][2]int{{-4, -4}, {3, -4}, {3, 2}, {-4, 2}}, []string{
			"####...",
			"####...",
			".......",
			".......",
			".......",
			".......",
		}},
		{"two points", [][2]int{{0, 0}, {6, 5}}, pixelBlankMask(7, 6)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pb := ui.NewPixelBuffer(7, 6)
			pb.FillPolygon(tc.pts, ui.RGB(1, 1, 1))
			expectPixelMask(t, pb, tc.want)
		})
	}
}

func TestFillPolygonLeavesTheOverlapOfASelfIntersectingPolygonEmpty(t *testing.T) {
	pb := ui.NewPixelBuffer(11, 11)
	pb.FillPolygon([][2]int{{5, 0}, {8, 10}, {0, 4}, {10, 4}, {2, 10}}, ui.RGB(1, 1, 1))
	expectPixelMask(t, pb, []string{
		".....#.....",
		".....#.....",
		"....###....",
		"....###....",
		".####.####.",
		"..##...##..",
		"...#...#...",
		"...#####...",
		"..###.###..",
		"..##...##..",
		"...........",
	})
}

func TestPrimitivesIgnorePixelsOutsideTheBuffer(t *testing.T) {
	c := ui.RGB(255, 255, 255)
	draws := map[string]func(pb *ui.PixelBuffer){
		"SetPixel":     func(pb *ui.PixelBuffer) { pb.SetPixel(-1, 0, c); pb.SetPixel(4, 0, c); pb.SetPixel(0, 4, c) },
		"FillRect":     func(pb *ui.PixelBuffer) { pb.FillRect(4, 4, 3, 3, c); pb.FillRect(-5, 0, 5, 4, c) },
		"StrokeRect":   func(pb *ui.PixelBuffer) { pb.StrokeRect(-10, -10, 3, 3, c) },
		"DrawLine":     func(pb *ui.PixelBuffer) { pb.DrawLine(-5, -5, -1, -1, c) },
		"DrawLineAA":   func(pb *ui.PixelBuffer) { pb.DrawLineAA(-5, -5, -1, -1, c) },
		"DrawCircle":   func(pb *ui.PixelBuffer) { pb.DrawCircle(20, 20, 2, c) },
		"FillCircle":   func(pb *ui.PixelBuffer) { pb.FillCircle(-10, -10, 3, c) },
		"FillTriangle": func(pb *ui.PixelBuffer) { pb.FillTriangle(10, 10, 12, 10, 10, 12, c) },
		"FillPolygon":  func(pb *ui.PixelBuffer) { pb.FillPolygon([][2]int{{5, -3}, {9, -3}, {9, 9}, {5, 9}}, c) },
	}
	for name, draw := range draws {
		for _, size := range [][2]int{{4, 4}, {0, 0}} {
			pb := ui.NewPixelBuffer(size[0], size[1])
			draw(pb)
			if got := pixelMask(pb); !slices.Equal(got, pixelBlankMask(size[0], size[1])) {
				t.Errorf("%s outside a %dx%d buffer painted:\n%s", name, size[0], size[1], strings.Join(got, "\n"))
			}
		}
	}
}

func TestPrimitivesPaintNothingWithATransparentColor(t *testing.T) {
	draws := map[string]func(pb *ui.PixelBuffer, c ui.Color){
		"SetPixel":     func(pb *ui.PixelBuffer, c ui.Color) { pb.SetPixel(1, 1, c) },
		"FillRect":     func(pb *ui.PixelBuffer, c ui.Color) { pb.FillRect(0, 0, 4, 4, c) },
		"StrokeRect":   func(pb *ui.PixelBuffer, c ui.Color) { pb.StrokeRect(0, 0, 4, 4, c) },
		"DrawLine":     func(pb *ui.PixelBuffer, c ui.Color) { pb.DrawLine(0, 0, 3, 3, c) },
		"DrawLineAA":   func(pb *ui.PixelBuffer, c ui.Color) { pb.DrawLineAA(0, 0, 3, 3, c) },
		"DrawCircle":   func(pb *ui.PixelBuffer, c ui.Color) { pb.DrawCircle(2, 2, 1, c) },
		"FillCircle":   func(pb *ui.PixelBuffer, c ui.Color) { pb.FillCircle(2, 2, 1, c) },
		"FillTriangle": func(pb *ui.PixelBuffer, c ui.Color) { pb.FillTriangle(0, 0, 3, 0, 0, 3, c) },
		"FillPolygon":  func(pb *ui.PixelBuffer, c ui.Color) { pb.FillPolygon([][2]int{{0, 0}, {3, 0}, {3, 3}}, c) },
	}
	for name, draw := range draws {
		for _, c := range []ui.Color{ui.NoColor, ui.RGBA(255, 255, 255, 0)} {
			pb := ui.NewPixelBuffer(4, 4)
			draw(pb, c)
			if got := pixelMask(pb); !slices.Equal(got, pixelBlankMask(4, 4)) {
				t.Errorf("%s with %v painted:\n%s", name, c, strings.Join(got, "\n"))
			}
		}
	}
}

func TestPixelBufferIsAStraightAlphaImage(t *testing.T) {
	pb := ui.NewPixelBuffer(3, 2)
	pb.SetPixel(0, 0, ui.RGBA(200, 100, 50, 128))
	pb.SetPixel(2, 1, ui.RGB(1, 2, 3))

	var img image.Image = pb
	if got := img.Bounds(); got != image.Rect(0, 0, 3, 2) {
		t.Errorf("Bounds() = %v, want (0,0)-(3,2)", got)
	}
	if img.ColorModel() != color.NRGBAModel {
		t.Errorf("ColorModel() is not color.NRGBAModel")
	}
	for _, tc := range []struct {
		x, y int
		want color.NRGBA
	}{
		{0, 0, color.NRGBA{200, 100, 50, 128}},
		{2, 1, color.NRGBA{1, 2, 3, 255}},
		{1, 0, color.NRGBA{}},
		{-1, 0, color.NRGBA{}},
		{3, 1, color.NRGBA{}},
	} {
		if got := img.At(tc.x, tc.y); got != tc.want {
			t.Errorf("At(%d, %d) = %v, want %v", tc.x, tc.y, got, tc.want)
		}
	}

	var encoded bytes.Buffer
	if err := png.Encode(&encoded, pb); err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(&encoded)
	if err != nil {
		t.Fatal(err)
	}
	if back := ui.PixelBufferFromImage(decoded); !bytes.Equal(back.Pix, pb.Pix) {
		t.Fatalf("a PNG round trip changed the pixels:\n got %v\nwant %v", back.Pix, pb.Pix)
	}
}

func TestPixelBufferFromImageConvertsEachImageType(t *testing.T) {
	cases := []struct {
		name         string
		img          func() image.Image
		at           image.Point
		want         ui.Color
		wantW, wantH int
	}{
		{"RGBA un-premultiplies translucent pixels", func() image.Image {
			m := image.NewRGBA(image.Rect(0, 0, 2, 2))
			m.SetRGBA(1, 1, color.RGBA{R: 100, A: 128})
			return m
		}, image.Pt(1, 1), ui.RGBA(199, 0, 0, 128), 2, 2},
		{"RGBA keeps opaque pixels", func() image.Image {
			m := image.NewRGBA(image.Rect(0, 0, 2, 2))
			m.SetRGBA(1, 0, color.RGBA{10, 20, 30, 255})
			return m
		}, image.Pt(1, 0), ui.RGB(10, 20, 30), 2, 2},
		{"RGBA sub-image starts at its own origin", func() image.Image {
			m := image.NewRGBA(image.Rect(0, 0, 4, 4))
			m.SetRGBA(2, 3, color.RGBA{7, 8, 9, 255})
			return m.SubImage(image.Rect(1, 1, 4, 4))
		}, image.Pt(1, 2), ui.RGB(7, 8, 9), 3, 3},
		{"NRGBA copies straight alpha", func() image.Image {
			m := image.NewNRGBA(image.Rect(0, 0, 2, 2))
			m.SetNRGBA(0, 0, color.NRGBA{40, 50, 60, 200})
			return m
		}, image.Pt(0, 0), ui.RGBA(40, 50, 60, 200), 2, 2},
		{"NRGBA sub-image starts at its own origin", func() image.Image {
			m := image.NewNRGBA(image.Rect(0, 0, 3, 3))
			m.SetNRGBA(2, 2, color.NRGBA{4, 5, 6, 255})
			return m.SubImage(image.Rect(1, 1, 3, 3))
		}, image.Pt(1, 1), ui.RGB(4, 5, 6), 2, 2},
		{"YCbCr converts to opaque RGB", func() image.Image {
			m := image.NewYCbCr(image.Rect(0, 0, 2, 2), image.YCbCrSubsampleRatio444)
			m.Y[0], m.Cb[0], m.Cr[0] = 128, 128, 128
			return m
		}, image.Pt(0, 0), ui.RGB(128, 128, 128), 2, 2},
		{"Gray goes through the color model", func() image.Image {
			m := image.NewGray(image.Rect(0, 0, 2, 2))
			m.SetGray(1, 1, color.Gray{Y: 180})
			return m
		}, image.Pt(1, 1), ui.RGB(180, 180, 180), 2, 2},
		{"Paletted keeps transparent entries", func() image.Image {
			return image.NewPaletted(image.Rect(0, 0, 1, 1), color.Palette{color.Transparent})
		}, image.Pt(0, 0), ui.NoColor, 1, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pb := ui.PixelBufferFromImage(tc.img())
			if pb.Width != tc.wantW || pb.Height != tc.wantH {
				t.Fatalf("converted image is %dx%d, want %dx%d", pb.Width, pb.Height, tc.wantW, tc.wantH)
			}
			if got := pb.Pixel(tc.at.X, tc.at.Y); got != tc.want {
				t.Fatalf("pixel %v = %v, want %v", tc.at, got, tc.want)
			}
		})
	}
}

func TestPixelBufferFromImageCopiesAPixelBuffer(t *testing.T) {
	src := pixelPhoto(5, 3)
	cp := ui.PixelBufferFromImage(src)
	if cp == src || cp.Width != 5 || cp.Height != 3 || !bytes.Equal(cp.Pix, src.Pix) {
		t.Fatalf("PixelBufferFromImage(*PixelBuffer) is not an equal copy")
	}
	cp.SetPixel(0, 0, ui.RGB(1, 1, 1))
	if src.Pixel(0, 0) == ui.RGB(1, 1, 1) {
		t.Fatal("drawing into the copy changed the original")
	}
}

func TestPixelBufferFromImageWithoutPixelsIsEmpty(t *testing.T) {
	cases := []struct {
		name         string
		img          image.Image
		wantW, wantH int
	}{
		{"nil image", nil, 0, 0},
		{"zero-width image", image.NewRGBA(image.Rect(3, 3, 3, 5)), 0, 2},
	}
	for _, tc := range cases {
		if pb := ui.PixelBufferFromImage(tc.img); pb.Width != tc.wantW || pb.Height != tc.wantH || len(pb.Pix) != 0 {
			t.Errorf("PixelBufferFromImage(%s) is %dx%d with %d bytes, want %dx%d with none",
				tc.name, pb.Width, pb.Height, len(pb.Pix), tc.wantW, tc.wantH)
		}
	}
}

func TestSubImageCopiesARectangleClampedToTheBuffer(t *testing.T) {
	src := pixelPhoto(4, 3)
	cases := []struct {
		name         string
		x, y, w, h   int
		fromX, fromY int
		wantW, wantH int
	}{
		{"inside", 1, 1, 2, 2, 1, 1, 2, 2},
		{"over the top-left corner", -1, -1, 3, 3, 0, 0, 2, 2},
		{"over the bottom-right corner", 3, 2, 5, 5, 3, 2, 1, 1},
		{"outside", 99, 99, 2, 2, 0, 0, 0, 0},
		{"empty", 1, 1, 0, 2, 0, 0, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sub := src.SubImage(tc.x, tc.y, tc.w, tc.h)
			if sub.Width != tc.wantW || sub.Height != tc.wantH {
				t.Fatalf("SubImage(%d, %d, %d, %d) is %dx%d, want %dx%d", tc.x, tc.y, tc.w, tc.h, sub.Width, sub.Height, tc.wantW, tc.wantH)
			}
			for y := range sub.Height {
				for x := range sub.Width {
					if got, want := sub.Pixel(x, y), src.Pixel(tc.fromX+x, tc.fromY+y); got != want {
						t.Fatalf("sub pixel (%d,%d) = %v, want source pixel (%d,%d) %v", x, y, got, tc.fromX+x, tc.fromY+y, want)
					}
				}
			}
		})
	}

	sub := src.SubImage(0, 0, 2, 2)
	before := src.Pixel(0, 0)
	sub.Clear(ui.RGB(1, 1, 1))
	if src.Pixel(0, 0) != before {
		t.Fatal("drawing into a SubImage changed the source")
	}
}

func TestScaleToAveragesPixelsWhenShrinking(t *testing.T) {
	red, blue := ui.RGB(255, 0, 0), ui.RGB(0, 0, 255)
	pb := ui.NewPixelBuffer(4, 4)
	pb.FillRect(0, 0, 2, 1, red)
	pb.FillRect(2, 0, 2, 2, blue)
	pb.FillRect(0, 2, 2, 2, red)
	pb.SetPixel(0, 3, blue)
	pb.SetPixel(1, 2, blue)

	small := pb.ScaleTo(2, 2)
	want := [2][2]ui.Color{
		{ui.RGBA(255, 0, 0, 128), blue},
		{ui.RGB(128, 0, 128), ui.NoColor},
	}
	for y, row := range want {
		for x, w := range row {
			if got := small.Pixel(x, y); got != w {
				t.Errorf("shrunk pixel (%d,%d) = %v, want %v", x, y, got, w)
			}
		}
	}
}

func TestScaleToInterpolatesWhenEnlarging(t *testing.T) {
	white := ui.RGB(255, 255, 255)
	cases := []struct {
		name        string
		left, right ui.Color
		want        []ui.Color
	}{
		{"black to white", ui.RGB(0, 0, 0), white, []ui.Color{ui.RGB(0, 0, 0), ui.RGB(64, 64, 64), ui.RGB(191, 191, 191), white}},
		{"white fading out keeps its color", white, ui.NoColor, []ui.Color{white, ui.RGBA(255, 255, 255, 191), ui.RGBA(255, 255, 255, 64), ui.NoColor}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pb := ui.NewPixelBuffer(2, 1)
			pb.SetPixel(0, 0, tc.left)
			pb.SetPixel(1, 0, tc.right)
			wide := pb.ScaleTo(4, 1)
			for x, want := range tc.want {
				if got := wide.Pixel(x, 0); got != want {
					t.Errorf("enlarged pixel %d = %v, want %v", x, got, want)
				}
			}
		})
	}
}

func TestScaleToTheSameSizeIsAnIndependentCopy(t *testing.T) {
	pb := pixelPhoto(3, 2)
	same := pb.ScaleTo(3, 2)
	if same == pb || !bytes.Equal(same.Pix, pb.Pix) {
		t.Fatal("ScaleTo the same size is not an equal copy")
	}
	same.Clear(ui.RGB(1, 1, 1))
	if bytes.Equal(same.Pix, pb.Pix) {
		t.Fatal("drawing into the copy changed the original")
	}
}

func TestScaleToEmptySizesAndSources(t *testing.T) {
	cases := []struct {
		name         string
		src          *ui.PixelBuffer
		w, h         int
		wantW, wantH int
	}{
		{"empty source", ui.NewPixelBuffer(0, 0), 3, 2, 3, 2},
		{"zero target width", pixelPhoto(3, 2), 0, 2, 0, 2},
		{"negative target height", pixelPhoto(3, 2), 3, -1, 3, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := tc.src.ScaleTo(tc.w, tc.h)
			if out.Width != tc.wantW || out.Height != tc.wantH {
				t.Fatalf("ScaleTo(%d, %d) is %dx%d, want %dx%d", tc.w, tc.h, out.Width, out.Height, tc.wantW, tc.wantH)
			}
			if got := pixelMask(out); !slices.Equal(got, pixelBlankMask(tc.wantW, tc.wantH)) {
				t.Fatalf("ScaleTo(%d, %d) is not transparent:\n%s", tc.w, tc.h, strings.Join(got, "\n"))
			}
		})
	}
}

func TestScaleIntoResizesTheDestination(t *testing.T) {
	src := ui.NewPixelBuffer(2, 2)
	src.Clear(ui.RGB(9, 9, 9))
	for _, dst := range []*ui.PixelBuffer{pixelPhoto(8, 8), ui.NewPixelBuffer(1, 1)} {
		src.ScaleInto(dst, 3, 3)
		if dst.Width != 3 || dst.Height != 3 || len(dst.Pix) != 36 {
			t.Fatalf("destination is %dx%d with %d bytes after ScaleInto(3, 3)", dst.Width, dst.Height, len(dst.Pix))
		}
		for i := 0; i < len(dst.Pix); i += 4 {
			if px := dst.Pix[i : i+4]; !bytes.Equal(px, []byte{9, 9, 9, 255}) {
				t.Fatalf("destination pixel %d = %v, want [9 9 9 255]", i/4, px)
			}
		}
	}
}

func TestResizeChangesTheSizeAndClears(t *testing.T) {
	pb := pixelPhoto(4, 4)
	for _, size := range [][2]int{{2, 3}, {5, 5}, {-1, 2}, {2, -1}} {
		pb.Resize(size[0], size[1])
		w, h := max(0, size[0]), max(0, size[1])
		if pb.Width != w || pb.Height != h || len(pb.Pix) != w*h*4 {
			t.Fatalf("after Resize(%d, %d): %dx%d with %d bytes", size[0], size[1], pb.Width, pb.Height, len(pb.Pix))
		}
		if got := pixelMask(pb); !slices.Equal(got, pixelBlankMask(w, h)) {
			t.Fatalf("after Resize(%d, %d) the buffer is not transparent:\n%s", size[0], size[1], strings.Join(got, "\n"))
		}
	}
}

func TestContentHashIsEqualForEqualPixels(t *testing.T) {
	for _, size := range [][2]int{{1, 1}, {3, 5}, {7, 9}, {64, 33}, {640, 480}} {
		a, b := pixelPhoto(size[0], size[1]), pixelPhoto(size[0], size[1])
		if a.ContentHash() != b.ContentHash() {
			t.Errorf("%dx%d: equal pixels hash differently", size[0], size[1])
		}
		if a.ContentHash() != ui.PixelBufferFromImage(a).ContentHash() {
			t.Errorf("%dx%d: a copy hashes differently", size[0], size[1])
		}
	}
}

func TestContentHashChangesWhenAnyByteChanges(t *testing.T) {
	for _, size := range [][2]int{{1, 1}, {3, 5}, {7, 9}, {64, 33}, {640, 480}} {
		base := pixelPhoto(size[0], size[1])
		seen := map[uint64]int{base.ContentHash(): -1}
		n := len(base.Pix)
		for _, off := range []int{0, 1, 3, n / 2, n - 1} {
			c := pixelPhoto(size[0], size[1])
			c.Pix[off] ^= 0x01
			h := c.ContentHash()
			if prev, dup := seen[h]; dup && prev != off {
				t.Errorf("%dx%d: flipping byte %d gives the same hash as flipping byte %d (-1 = no flip)", size[0], size[1], off, prev)
			}
			seen[h] = off
		}
	}
}

func TestContentHashDependsOnTheShape(t *testing.T) {
	wide := &ui.PixelBuffer{Width: 4, Height: 2, Pix: make([]byte, 32)}
	tall := &ui.PixelBuffer{Width: 2, Height: 4, Pix: make([]byte, 32)}
	if wide.ContentHash() == tall.ContentHash() {
		t.Fatal("the same bytes as 4x2 and 2x4 images hash equally")
	}
}

func TestContentHashOfANilBufferIsZero(t *testing.T) {
	var pb *ui.PixelBuffer
	if got := pb.ContentHash(); got != 0 {
		t.Fatalf("nil ContentHash() = %#x, want 0", got)
	}
}

func TestContentHashIsXXH64SeededWithTheDimensions(t *testing.T) {
	// The seed packs width and height, so a 0x0 buffer hashes its bytes with seed 0 and must
	// match the reference XXH64 test vectors.
	for _, v := range []struct {
		in   string
		want uint64
	}{
		{"", 0xEF46DB3751D8E999},
		{"a", 0xD24EC4F1A98C6E5B},
		{"abc", 0x44BC2CF5AD770999},
		{"Nobody inspects the spammish repetition", 0xFBCEA83C8A378BF1},
	} {
		pb := &ui.PixelBuffer{Pix: []byte(v.in)}
		if got := pb.ContentHash(); got != v.want {
			t.Errorf("XXH64(%q) = %#x, want %#x", v.in, got, v.want)
		}
	}
}

func TestGraphicsModeString(t *testing.T) {
	for mode, want := range map[ui.GraphicsMode]string{
		ui.GraphicsAuto:      "auto",
		ui.GraphicsHalfBlock: "halfblock",
		ui.GraphicsQuadrant:  "quadrant",
		ui.GraphicsSextant:   "sextant",
		ui.GraphicsBraille:   "braille",
		ui.GraphicsASCII:     "ascii",
		ui.GraphicsSixel:     "sixel",
		ui.GraphicsKitty:     "kitty",
		ui.GraphicsMode(99):  "unknown",
	} {
		if got := mode.String(); got != want {
			t.Errorf("GraphicsMode(%d).String() = %q, want %q", uint8(mode), got, want)
		}
	}
}

func TestPixelCanvasDrawsWithTheModeTheTerminalSupports(t *testing.T) {
	kitty := ui.Capabilities{KittyGraphics: true}
	sixel := ui.Capabilities{Sixel: true}
	both := ui.Capabilities{KittyGraphics: true, Sixel: true}
	none := ui.Capabilities{}
	cases := []struct {
		mode  ui.GraphicsMode
		caps  ui.Capabilities
		terms string
		want  ui.GraphicsMode
	}{
		{ui.GraphicsAuto, both, "kitty+sixel", ui.GraphicsKitty},
		{ui.GraphicsAuto, sixel, "sixel", ui.GraphicsSixel},
		{ui.GraphicsAuto, none, "plain", ui.GraphicsHalfBlock},
		{ui.GraphicsKitty, kitty, "kitty", ui.GraphicsKitty},
		{ui.GraphicsKitty, sixel, "sixel", ui.GraphicsSixel},
		{ui.GraphicsKitty, none, "plain", ui.GraphicsHalfBlock},
		{ui.GraphicsSixel, both, "kitty+sixel", ui.GraphicsSixel},
		{ui.GraphicsSixel, kitty, "kitty", ui.GraphicsHalfBlock},
		{ui.GraphicsHalfBlock, both, "kitty+sixel", ui.GraphicsHalfBlock},
		{ui.GraphicsQuadrant, both, "kitty+sixel", ui.GraphicsQuadrant},
		{ui.GraphicsSextant, none, "plain", ui.GraphicsSextant},
		{ui.GraphicsBraille, both, "kitty+sixel", ui.GraphicsBraille},
		{ui.GraphicsASCII, none, "plain", ui.GraphicsASCII},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%v on %s", tc.mode, tc.terms), func(t *testing.T) {
			if got := pixelCanvasDrawnMode(t, tc.mode, tc.caps); got != tc.want {
				t.Fatalf("drawn as %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPixelCanvasBufferHasTheResolutionOfItsMode(t *testing.T) {
	sized := ui.Capabilities{KittyGraphics: true, Sixel: true, CellWidthPx: 10, CellHeightPx: 20}
	plain := ui.Capabilities{}
	cases := []struct {
		mode         ui.GraphicsMode
		caps         ui.Capabilities
		terms        string
		wantW, wantH int
	}{
		{ui.GraphicsHalfBlock, plain, "plain", 4, 4},
		{ui.GraphicsQuadrant, plain, "plain", 8, 4},
		{ui.GraphicsSextant, plain, "plain", 8, 6},
		{ui.GraphicsBraille, plain, "plain", 8, 8},
		{ui.GraphicsASCII, plain, "plain", 4, 2},
		{ui.GraphicsKitty, sized, "10x20 px cells", 40, 40},
		{ui.GraphicsSixel, sized, "10x20 px cells", 40, 40},
		{ui.GraphicsAuto, sized, "10x20 px cells", 40, 40},
		{ui.GraphicsKitty, ui.Capabilities{KittyGraphics: true}, "kitty of unknown cell size", 32, 32},
		{ui.GraphicsSixel, ui.Capabilities{Sixel: true}, "sixel of unknown cell size", 32, 32},
		{ui.GraphicsKitty, plain, "plain", 4, 4},
		{ui.GraphicsAuto, plain, "plain", 4, 4},
		{ui.GraphicsMode(99), plain, "plain", 4, 4},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%v on %s", tc.mode, tc.terms), func(t *testing.T) {
			var w, h int
			size := func(pb *ui.PixelBuffer) { w, h = pb.Width, pb.Height }
			utils.Render(t, ui.PixelCanvas(tc.mode, size, pixelCanvasProps(4, 2)), utils.WithCapabilities(tc.caps))
			if w != tc.wantW || h != tc.wantH {
				t.Fatalf("a 4x2 cell canvas got a %dx%d pixel buffer, want %dx%d", w, h, tc.wantW, tc.wantH)
			}
		})
	}
}

func TestPixelCanvasRedrawsIntoOneClearedBuffer(t *testing.T) {
	rec := &pixelCanvasRecorder{}
	h := utils.Render(t, rec.canvas(ui.GraphicsHalfBlock, 4, 2, pixelCanvasInk))
	for range 3 {
		h.ReRender(rec.canvas(ui.GraphicsHalfBlock, 4, 2, pixelCanvasInk))
	}
	rec.expectFresh(t)
	if got := pixelBufferIdentities(rec.buffers); got != "AAAA" {
		t.Fatalf("frames drew into buffers %s, want AAAA: one buffer reused every frame", got)
	}
	if c := h.Screen().At(0, 0); c.BG != pixelCanvasInk {
		t.Fatalf("cell (0,0) bg = %v, want the drawn %v", c.BG, pixelCanvasInk)
	}
}

func TestPixelCanvasNeverDrawsIntoPixelsTheTerminalStillShows(t *testing.T) {
	for _, mode := range []ui.GraphicsMode{ui.GraphicsKitty, ui.GraphicsSixel} {
		t.Run(mode.String(), func(t *testing.T) {
			rec := &pixelCanvasRecorder{}
			h := utils.Render(t, rec.canvas(mode, 2, 1, pixelCanvasInk), utils.WithCapabilities(ui.Capabilities{KittyGraphics: true, Sixel: true}))
			for range 3 {
				h.ReRender(rec.canvas(mode, 2, 1, pixelCanvasInk))
			}
			rec.expectFresh(t)
			if got := pixelBufferIdentities(rec.buffers); got != "ABAB" {
				t.Fatalf("frames drew into buffers %s, want ABAB: two buffers taking turns", got)
			}
		})
	}
}

func TestPixelCanvasKeepsPixelsAScreenshotHoldsUntilItIsCollected(t *testing.T) {
	rec := &pixelCanvasRecorder{}
	h := utils.Render(t, rec.canvas(ui.GraphicsKitty, 2, 1, pixelCanvasInk), utils.WithCapabilities(ui.Capabilities{KittyGraphics: true}))
	shot := ui.NewBuffer(h.Screen().Width, h.Screen().Height)
	shot.Blit(h.Screen(), 0, 0)
	for range 3 {
		h.ReRender(rec.canvas(ui.GraphicsKitty, 2, 1, pixelCanvasInk))
	}
	if got := pixelBufferIdentities(rec.buffers); got != "ABCB" {
		t.Fatalf("frames drew into buffers %s, want ABCB: never A while the screenshot shows it", got)
	}
	runtime.KeepAlive(shot)

	shot = nil
	runtime.GC()
	runtime.GC()
	h.ReRender(rec.canvas(ui.GraphicsKitty, 2, 1, pixelCanvasInk))
	if got := pixelBufferIdentities(rec.buffers); got != "ABCBA" {
		t.Fatalf("frames drew into buffers %s, want ABCBA: A reused once the screenshot is collected", got)
	}
	rec.expectFresh(t)
}

func TestPixelCanvasReleasesBuffersOfASizeItStoppedDrawing(t *testing.T) {
	rec := &pixelCanvasRecorder{}
	h := utils.Render(t, rec.canvas(ui.GraphicsHalfBlock, 4, 2, pixelCanvasInk))
	for range 3 {
		h.ReRender(rec.canvas(ui.GraphicsHalfBlock, 3, 2, pixelCanvasInk))
	}
	h.ReRender(rec.canvas(ui.GraphicsHalfBlock, 4, 2, pixelCanvasInk))
	if got := pixelBufferIdentities(rec.buffers); got != "ABBBA" {
		t.Fatalf("frames drew into buffers %s, want ABBBA: the 4x2 buffer kept while 3x2 is drawn for three frames", got)
	}

	for range 100 {
		h.ReRender(rec.canvas(ui.GraphicsHalfBlock, 3, 2, pixelCanvasInk))
	}
	h.ReRender(rec.canvas(ui.GraphicsHalfBlock, 4, 2, pixelCanvasInk))
	if got := pixelBufferIdentities(rec.buffers); got[len(got)-1] != 'C' {
		t.Fatalf("after a hundred 3x2 frames the 4x2 canvas drew into buffer %c, want a new buffer C", got[len(got)-1])
	}
	rec.expectFresh(t)
}

func TestKittyPixelCanvasesEachShowTheirOwnDrawing(t *testing.T) {
	const canvases = 10
	shade := func(canvas, frame int) ui.Color { return ui.RGB(uint8(20*canvas), uint8(60*frame), 100) }
	rec := &pixelCanvasRecorder{}
	row := func(frame int) *ui.Element {
		kids := make([]ui.Node, canvases)
		for i := range kids {
			kids[i] = rec.canvas(ui.GraphicsKitty, 1, 1, shade(i, frame))
		}
		return ui.Row(ui.Props{}, kids...)
	}
	h := utils.Render(t, row(0), utils.WithSize(12, 1),
		utils.WithCapabilities(ui.Capabilities{KittyGraphics: true, CellWidthPx: 2, CellHeightPx: 2}))
	sim := utils.NewKittySim(utils.KittyDialectKitty)
	for frame := range 4 {
		if frame > 0 {
			h.ReRender(row(frame))
		}
		sim.Consume(t, fmt.Sprintf("frame %d", frame), h.Terminal().TakeOutput())
		for i := range canvases {
			want := ui.NewPixelBuffer(2, 2)
			want.Clear(shade(i, frame))
			pls := sim.PlacementsAt(ui.Rect{X: i, W: 1, H: 1})
			if len(pls) != 1 || !bytes.Equal(pls[0].Pixels().Pix, want.Pix) {
				t.Fatalf("frame %d: canvas %d does not show its own drawing (%d placements there)", frame, i, len(pls))
			}
		}
	}
	rec.expectFresh(t)
}

func TestKittyImagePartlyClippedShowsOnlyItsVisiblePixels(t *testing.T) {
	img := pixelPhoto(40, 20)
	rect := ui.Rect{X: 2, Y: 3, W: 4, H: 2}
	cases := []struct {
		name     string
		clip     ui.Rect
		wantRect ui.Rect
		wantSrc  utils.PixelRect
	}{
		{"unclipped", ui.Rect{W: 12, H: 6}, rect, utils.PixelRect{W: 40, H: 20}},
		{"first column hidden", ui.Rect{X: 3, Y: 3, W: 3, H: 2}, ui.Rect{X: 3, Y: 3, W: 3, H: 2}, utils.PixelRect{X: 10, W: 30, H: 20}},
		{"only the first column", ui.Rect{X: 0, Y: 0, W: 3, H: 6}, ui.Rect{X: 2, Y: 3, W: 1, H: 2}, utils.PixelRect{W: 10, H: 20}},
		{"only the bottom row", ui.Rect{X: 0, Y: 4, W: 12, H: 2}, ui.Rect{X: 2, Y: 4, W: 4, H: 1}, utils.PixelRect{Y: 10, W: 40, H: 10}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sim := pixelKittyFrame(t, func(buf *ui.Buffer) {
				buf.PushClip(tc.clip)
				buf.DrawImage(rect, img, ui.GraphicsKitty)
				buf.PopClip()
			})
			pls := sim.Placements()
			if len(pls) != 1 {
				t.Fatalf("terminal shows %d placements, want 1", len(pls))
			}
			p := pls[0]
			if p.Rect != tc.wantRect || p.Src != tc.wantSrc {
				t.Fatalf("placement covers %+v showing pixels %+v, want %+v showing %+v", p.Rect, p.Src, tc.wantRect, tc.wantSrc)
			}
			want := img.SubImage(tc.wantSrc.X, tc.wantSrc.Y, tc.wantSrc.W, tc.wantSrc.H)
			if !bytes.Equal(p.Pixels().Pix, want.Pix) {
				t.Fatal("the terminal shows different pixels than the visible part of the image")
			}
		})
	}
}

func TestKittyImageClippedToSingleCellsShowsTheMatchingPixelInEach(t *testing.T) {
	red, blue := ui.RGB(255, 0, 0), ui.RGB(0, 0, 255)
	tiny := ui.NewPixelBuffer(2, 1)
	tiny.SetPixel(0, 0, red)
	tiny.SetPixel(1, 0, blue)
	full := ui.Rect{W: 8, H: 4}
	sim := pixelKittyFrame(t, func(buf *ui.Buffer) {
		for y := range full.H {
			for x := range full.W {
				buf.PushClip(ui.Rect{X: x, Y: y, W: 1, H: 1})
				buf.DrawImage(full, tiny, ui.GraphicsKitty)
				buf.PopClip()
			}
		}
	})
	if n := sim.PlacementCount(); n != full.W*full.H {
		t.Fatalf("terminal shows %d placements, want one per cell (%d)", n, full.W*full.H)
	}
	for _, p := range sim.Placements() {
		want := red
		if p.Rect.X >= 4 {
			want = blue
		}
		px := p.Pixels()
		if p.Rect.W != 1 || p.Rect.H != 1 || px.Width != 1 || px.Height != 1 || px.Pixel(0, 0) != want {
			t.Errorf("cell %+v shows %dx%d pixels starting %v, want the single %v pixel", p.Rect, px.Width, px.Height, px.Pixel(0, 0), want)
		}
	}
}

func TestSixelImageIsScaledToTheCellsItCovers(t *testing.T) {
	img := pixelPhoto(40, 20)
	rect := ui.Rect{X: 1, Y: 1, W: 4, H: 2}
	cases := []struct {
		name string
		clip ui.Rect
		want string
	}{
		{"unclipped", ui.Rect{W: 12, H: 6}, "40x40"},
		{"first column hidden", ui.Rect{X: 2, Y: 0, W: 10, H: 6}, "30x40"},
		{"only the top row", ui.Rect{W: 12, H: 2}, "40x20"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			draw := func(buf *ui.Buffer, _ ui.Rect) {
				buf.PushClip(tc.clip)
				buf.DrawImage(rect, img, ui.GraphicsSixel)
				buf.PopClip()
			}
			h := utils.Render(t, ui.Canvas(draw, pixelCanvasProps(12, 6)), utils.WithSize(12, 6),
				utils.WithCapabilities(ui.Capabilities{Sixel: true, CellWidthPx: 10, CellHeightPx: 20}))
			sizes := regexp.MustCompile("\x1bP[0-9;]*q\"1;1;([0-9]+);([0-9]+)").FindAllStringSubmatch(h.Terminal().TakeOutput(), -1)
			if len(sizes) != 1 {
				t.Fatalf("terminal received %d sixel images, want 1", len(sizes))
			}
			if got := sizes[0][1] + "x" + sizes[0][2]; got != tc.want {
				t.Fatalf("sixel image is %s pixels, want %s", got, tc.want)
			}
		})
	}
}

var pixelCanvasInk = ui.RGB(200, 40, 40)

// pixelCanvasRecorder is a PixelCanvas draw callback that records every buffer it is handed and
// whether that buffer still held pixels from an earlier frame, then paints it.
type pixelCanvasRecorder struct {
	buffers []*ui.PixelBuffer
	stale   []int
}

func (r *pixelCanvasRecorder) canvas(mode ui.GraphicsMode, w, h int, ink ui.Color) *ui.Element {
	return ui.PixelCanvas(mode, func(pb *ui.PixelBuffer) {
		if slices.ContainsFunc(pb.Pix, func(b byte) bool { return b != 0 }) {
			r.stale = append(r.stale, len(r.buffers))
		}
		r.buffers = append(r.buffers, pb)
		pb.Clear(ink)
	}, pixelCanvasProps(w, h))
}

func (r *pixelCanvasRecorder) expectFresh(t *testing.T) {
	t.Helper()
	if len(r.stale) > 0 {
		t.Fatalf("frames %v were handed a buffer that still held pixels from an earlier frame", r.stale)
	}
}

// pixelBufferIdentities names each distinct buffer by a letter in order of first use, so "ABAB"
// means two buffers taking turns.
func pixelBufferIdentities(buffers []*ui.PixelBuffer) string {
	names := make(map[*ui.PixelBuffer]byte)
	var ids strings.Builder
	for _, pb := range buffers {
		name, ok := names[pb]
		if !ok {
			name = byte('A' + len(names))
			names[pb] = name
		}
		ids.WriteByte(name)
	}
	return ids.String()
}

func pixelCanvasProps(w, h int) ui.Props {
	return ui.Props{Style: ui.Style{Width: ui.Cells(w), Height: ui.Cells(h)}}
}

// pixelCanvasDrawnMode renders a one-cell PixelCanvas holding a single white pixel in its top-left
// corner and reports which graphics mode reached the terminal.
func pixelCanvasDrawnMode(t *testing.T, mode ui.GraphicsMode, caps ui.Capabilities) ui.GraphicsMode {
	t.Helper()
	dot := func(pb *ui.PixelBuffer) { pb.SetPixel(0, 0, ui.RGB(255, 255, 255)) }
	h := utils.Render(t, ui.PixelCanvas(mode, dot, pixelCanvasProps(1, 1)), utils.WithSize(4, 2), utils.WithCapabilities(caps))
	sim := utils.NewKittySim(utils.KittyDialectKitty)
	sim.Consume(t, "first frame", h.Terminal().TakeOutput())
	switch kitty, sixel := sim.PlacementCount(), sim.Stats.SixelImages; {
	case kitty > 0 && sixel > 0:
		t.Fatalf("the terminal received %d kitty placements and %d sixel images", kitty, sixel)
	case kitty > 0:
		return ui.GraphicsKitty
	case sixel > 0:
		return ui.GraphicsSixel
	}
	glyphs := map[rune]ui.GraphicsMode{
		'▀':          ui.GraphicsHalfBlock,
		'▘':          ui.GraphicsQuadrant,
		'\U0001FB00': ui.GraphicsSextant,
		'⠁':          ui.GraphicsBraille,
		'@':          ui.GraphicsASCII,
	}
	r := h.Screen().At(0, 0).Rune
	got, ok := glyphs[r]
	if !ok {
		t.Fatalf("the canvas cell shows %q, which no graphics mode draws for a top-left dot", r)
	}
	return got
}

// pixelKittyFrame renders one frame of a 12x6 terminal with Kitty graphics and 10x10 pixel cells,
// whose whole screen is a canvas painted by draw, and returns what the terminal shows.
func pixelKittyFrame(t *testing.T, draw func(buf *ui.Buffer)) *utils.KittySim {
	t.Helper()
	canvas := ui.Canvas(func(buf *ui.Buffer, _ ui.Rect) { draw(buf) }, pixelCanvasProps(12, 6))
	h := utils.Render(t, canvas, utils.WithSize(12, 6),
		utils.WithCapabilities(ui.Capabilities{KittyGraphics: true, CellWidthPx: 10, CellHeightPx: 10}))
	sim := utils.NewKittySim(utils.KittyDialectKitty)
	sim.CellWidthPx, sim.CellHeightPx = 10, 10
	sim.Consume(t, "first frame", h.Terminal().TakeOutput())
	return sim
}

// pixelPhoto returns a w x h opaque image whose neighboring pixels all differ.
func pixelPhoto(w, h int) *ui.PixelBuffer {
	pb := ui.NewPixelBuffer(w, h)
	for i := range w * h {
		pb.Pix[i*4+0] = uint8(i * 31)
		pb.Pix[i*4+1] = uint8(i * 67)
		pb.Pix[i*4+2] = uint8(i * 113)
		pb.Pix[i*4+3] = 255
	}
	return pb
}

// pixelMask draws pb as rows of '#' (opaque), '+' (translucent) and '.' (transparent).
func pixelMask(pb *ui.PixelBuffer) []string {
	rows := make([]string, pb.Height)
	for y := range pb.Height {
		var row strings.Builder
		for x := range pb.Width {
			switch a := pb.Pix[(y*pb.Width+x)*4+3]; a {
			case 0:
				row.WriteByte('.')
			case 255:
				row.WriteByte('#')
			default:
				row.WriteByte('+')
			}
		}
		rows[y] = row.String()
	}
	return rows
}

func pixelBlankMask(w, h int) []string {
	rows := make([]string, h)
	for y := range rows {
		rows[y] = strings.Repeat(".", w)
	}
	return rows
}

func expectPixelMask(t *testing.T, pb *ui.PixelBuffer, want []string) {
	t.Helper()
	if got := pixelMask(pb); !slices.Equal(got, want) {
		t.Fatalf("painted pixels:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func pixelAlphas(pb *ui.PixelBuffer) [][]uint8 {
	rows := make([][]uint8, pb.Height)
	for y := range rows {
		rows[y] = make([]uint8, pb.Width)
		for x := range pb.Width {
			rows[y][x] = pb.Pix[(y*pb.Width+x)*4+3]
		}
	}
	return rows
}
