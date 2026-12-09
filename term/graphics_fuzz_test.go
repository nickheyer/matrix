package term

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nickheyer/matrix/style"
)

func FuzzSixelAndKittyEncode(f *testing.F) {
	f.Add(uint8(4), uint8(4), []byte{255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255, 255, 255, 255, 255}, true, uint32(1), uint8(2), uint8(2), uint8(2))
	f.Add(uint8(32), uint8(16), []byte{10, 20, 30, 255, 200, 150, 80, 255, 90, 40, 220, 200}, false, uint32(99), uint8(8), uint8(4), uint8(0))
	f.Add(uint8(2), uint8(2), []byte{0, 0, 0, 0}, false, uint32(0), uint8(0), uint8(0), uint8(1))

	f.Fuzz(func(t *testing.T, w8, h8 uint8, pixSeed []byte, compress bool, id uint32, cols, rows, quiet uint8) {
		w := int(w8%40) + 1
		h := int(h8%28) + 1
		pb := NewPixelBuffer(w, h)
		anyOpaqueForSixel := false
		if len(pixSeed) > 0 {
			for i := 0; i < len(pb.Pix); i += 4 {
				// Vary pixel bytes deterministically so >256 color quantization paths get hit too.
				base := pixSeed[(i/4)%len(pixSeed)]
				r := base ^ uint8(i)
				g := pixSeed[(i/4+1)%len(pixSeed)] ^ uint8(i>>3)
				b := pixSeed[(i/4+2)%len(pixSeed)] ^ uint8(i>>5)
				a := pixSeed[(i/4+3)%len(pixSeed)]
				pb.Pix[i+0] = r
				pb.Pix[i+1] = g
				pb.Pix[i+2] = b
				pb.Pix[i+3] = a
				if a >= 128 {
					anyOpaqueForSixel = true
				}
			}
		}

		// Kitty encoding invariants
		kitty := EncodeKittyImage(pb, KittyEncodeOptions{
			ID:       id,
			Cols:     int(cols),
			Rows:     int(rows),
			Compress: compress,
			Quiet:    int(quiet % 3),
		})
		if len(kitty) == 0 {
			t.Fatal("EncodeKittyImage produced empty output for non-empty PixelBuffer")
		}
		if !bytes.HasPrefix(kitty, []byte("\x1b_G")) || !bytes.HasSuffix(kitty, []byte("\x1b\\")) {
			t.Fatalf("Kitty output missing APC framing")
		}
		frames := bytes.Split(kitty[:len(kitty)-2], []byte("\x1b\\"))
		for idx, frame := range frames {
			if !bytes.HasPrefix(frame, []byte("\x1b_G")) {
				t.Fatalf("chunk %d missing APC G prefix", idx)
			}
			semi := bytes.IndexByte(frame, ';')
			if semi < 0 {
				t.Fatalf("chunk %d missing ';' separator", idx)
			}
			header := string(frame[3:semi])
			payload := frame[semi+1:]
			if len(payload) > 4096 {
				t.Fatalf("chunk %d payload len %d exceeds 4096 limit", idx, len(payload))
			}
			if _, err := base64.StdEncoding.DecodeString(string(payload)); err != nil {
				t.Fatalf("chunk %d invalid base64: %v", idx, err)
			}
			isLast := idx == len(frames)-1
			if isLast && !strings.Contains(header, "m=0") {
				t.Fatalf("final chunk %d header missing m=0: %q", idx, header)
			}
			if !isLast && !strings.Contains(header, "m=1") {
				t.Fatalf("non-final chunk %d header missing m=1: %q", idx, header)
			}
		}

		// Sixel encoding invariants
		sixel := EncodeSixelImage(pb)
		if !anyOpaqueForSixel {
			if len(sixel) != 0 {
				t.Fatalf("expected empty Sixel output when all pixels have alpha < 128, got %d bytes", len(sixel))
			}
			return
		}
		if !bytes.HasPrefix(sixel, []byte("\x1bP0;1;0q\"1;1;")) || !bytes.HasSuffix(sixel, []byte("\x1b\\")) {
			t.Fatalf("invalid Sixel DCS framing")
		}
		body := sixel[2 : len(sixel)-2]
		if bytes.IndexByte(body, 0x1b) >= 0 {
			t.Fatalf("unexpected ESC byte inside Sixel DCS body")
		}
	})
}

func assertNoOrphanedWideCells(t *testing.T, buf *Buffer, label string) {
	t.Helper()
	for y := 0; y < buf.Height; y++ {
		for x := 0; x < buf.Width; x++ {
			c := buf.At(x, y)
			if c.Width == 0 && !c.IsTransparent() {
				if x == 0 || buf.At(x-1, y).Width != 2 {
					t.Fatalf("%s: orphaned continuation cell at (%d,%d): %+v (left=%+v)", label, x, y, c, buf.At(x-1, y))
				}
			}
			if c.Width == 2 {
				if x+1 >= buf.Width || buf.At(x+1, y).Width != 0 {
					t.Fatalf("%s: wide char without continuation at (%d,%d): %+v", label, x, y, c)
				}
			}
		}
	}
}

func FuzzWrapTextTruncateAndDiff(f *testing.F) {
	f.Add("hello world", 5, uint8(0), uint8(16), uint8(4), uint8(0), false)
	f.Add("Hi世界🚀! e\u0301", 4, uint8(2), uint8(10), uint8(3), uint8(1), true)
	f.Add("supercalifragilisticexpialidocious\n\nline2", 6, uint8(3), uint8(20), uint8(6), uint8(2), false)
	f.Add("", 0, uint8(1), uint8(4), uint8(2), uint8(3), true)

	f.Fuzz(func(t *testing.T, text string, maxW int, modeRaw, bwRaw, bhRaw, profRaw uint8, forceFull bool) {
		if maxW > 120 {
			maxW = maxW % 121
		}
		if maxW < -10 {
			maxW = -1
		}

		trunc := Truncate(text, maxW, "…")
		if maxW <= 0 {
			if trunc != "" {
				t.Fatalf("Truncate(%q, %d) = %q, want empty", text, maxW, trunc)
			}
		} else if utf8.ValidString(text) && StringWidth(trunc) > maxW {
			t.Fatalf("Truncate(%q, %d) = %q width %d > %d", text, maxW, trunc, StringWidth(trunc), maxW)
		}

		mode := style.TextWrap(modeRaw % 4)
		lines := WrapText(text, maxW, mode)
		if maxW <= 0 {
			if lines != nil {
				t.Fatalf("WrapText maxW=%d returned non-nil: %v", maxW, lines)
			}
		} else {
			if len(lines) == 0 {
				t.Fatalf("WrapText(%q, %d, %d) returned 0 lines", text, maxW, mode)
			}
			if mode == style.WrapTruncate && utf8.ValidString(text) {
				for _, l := range lines {
					if StringWidth(l) > maxW {
						t.Fatalf("WrapTruncate line %q width %d > %d", l, StringWidth(l), maxW)
					}
				}
			}
		}

		bw := int(bwRaw%32) + 1
		bh := int(bhRaw%12) + 1
		prof := style.ColorProfile(profRaw % 4)
		dr := NewDiffRenderer(bw, bh, prof)
		dr.Back.Clear(style.RGB(15, 20, 30))

		// Paint wrapped text & wide-char overwrites to stress cell invariants and DiffEncode.
		drawLines := WrapText(text, bw, mode)
		for y := 0; y < bh && y < len(drawLines); y++ {
			dr.Back.DrawText(0, y, bw, drawLines[y], style.RGB(200, 220, 240), style.RGBA(40, 10, 80, 180), style.RGB(255, 200, 0), style.AttrBold|style.AttrUnderline, "https://fuzz.dev")
		}
		// Overwrite a cell near the middle to test wide-char split cleanup.
		dr.Back.SetCell(bw/2, 0, Cell{Rune: 'X', Width: 1, FG: style.RGB(255, 0, 0), BG: style.RGB(0, 0, 0)})
		dr.Back.SetCell(0, bh-1, Cell{Rune: '界', Width: 2, FG: style.RGB(0, 255, 0), BG: style.RGB(0, 0, 0)})

		assertNoOrphanedWideCells(t, dr.Back, "Back-before")
		_, _ = dr.DiffEncode(forceFull)
		assertNoOrphanedWideCells(t, dr.Front, "Front-after")

		for i := range dr.Back.Cells {
			if !dr.Front.Cells[i].Equal(dr.Back.Cells[i]) {
				t.Fatalf("Front[%d] != Back[%d]: front=%+v back=%+v", i, i, dr.Front.Cells[i], dr.Back.Cells[i])
			}
		}
	})
}
