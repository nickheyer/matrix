package term

import (
	"bytes"
	"encoding/base64"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/graphics/kitty"
	"github.com/nickheyer/matrix/graphics/sixel"
	"github.com/nickheyer/matrix/style"
)

func FuzzSixelAndKittyEncode(f *testing.F) {
	f.Add(uint8(4), uint8(4), []byte{255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255, 255, 255, 255, 255}, true, uint32(1), uint8(2), uint8(2), uint8(2))
	f.Add(uint8(32), uint8(16), []byte{10, 20, 30, 255, 200, 150, 80, 255, 90, 40, 220, 200}, false, uint32(99), uint8(8), uint8(4), uint8(0))
	f.Add(uint8(2), uint8(2), []byte{0, 0, 0, 0}, false, uint32(0), uint8(0), uint8(0), uint8(1))

	f.Fuzz(func(t *testing.T, w8, h8 uint8, pixSeed []byte, compress bool, id uint32, cols, rows, quiet uint8) {
		w := int(w8%40) + 1
		h := int(h8%28) + 1
		pb := graphics.NewPixelBuffer(w, h)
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
		kittySeq := kitty.EncodeImage(pb, kitty.EncodeOptions{
			ID:       id,
			Cols:     int(cols),
			Rows:     int(rows),
			Compress: compress,
			Quiet:    int(quiet % 3),
		})
		if len(kittySeq) == 0 {
			t.Fatal("kitty.EncodeImage produced empty output for non-empty PixelBuffer")
		}
		if !bytes.HasPrefix(kittySeq, []byte("\x1b_G")) || !bytes.HasSuffix(kittySeq, []byte("\x1b\\")) {
			t.Fatalf("Kitty output missing APC framing")
		}
		frames := bytes.Split(kittySeq[:len(kittySeq)-2], []byte("\x1b\\"))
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
		sixelSeq := sixel.EncodeImage(pb)
		if !anyOpaqueForSixel {
			if len(sixelSeq) != 0 {
				t.Fatalf("expected empty Sixel output when all pixels have alpha < 128, got %d bytes", len(sixelSeq))
			}
			return
		}
		if !bytes.HasPrefix(sixelSeq, []byte("\x1bP0;1;0q\"1;1;")) || !bytes.HasSuffix(sixelSeq, []byte("\x1b\\")) {
			t.Fatalf("invalid Sixel DCS framing")
		}
		body := sixelSeq[2 : len(sixelSeq)-2]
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

func FuzzInputParserFeed(f *testing.F) {
	seeds := [][]byte{
		[]byte("hello world"),
		[]byte("\x1b"),
		[]byte("\x1b["),
		[]byte("\x1bO"),
		[]byte("\x1b]"),
		[]byte("\x1bP"),
		[]byte("\x1b_"),
		[]byte("\x1b\x1b"),
		[]byte("\x1b[A\x1b[1;5C\x1b[24~"),
		[]byte("\x1b[107;5u\x1b[9;2:2u\x1b[97;1:3u"),
		[]byte("\x1b[<0;15;8M\x1b[<64;1;1M\x1b[<35;10;20m"),
		[]byte("\x1b[200~hello \x1b[201~world"),
		[]byte("\x1b[?2026;2$y\x1b[?997;1n\x1b[6;20;10t\x1b[?1u"),
		[]byte("\x1b]11;rgb:1a1a/1b1b/2626\x07\x1b]11;#ffffff\x1b\\"),
		[]byte("\x1bP>|kitty(0.35.2)\x1b\\\x1b_Gi=31;OK\x1b\\"),
		[]byte("\x1b[?62;1;4;22c"),
		[]byte("e\u0301 世界 🚀"),
		{0x00, 0x01, 0x08, 0x09, 0x0d, 0x7f, 0xff, 0x1b, 'x'},
	}
	for _, s := range seeds {
		f.Add(s, uint8(0))
		f.Add(s, uint8(1))
		f.Add(s, uint8(len(s)/2))
		f.Add(s, uint8(255))
	}

	f.Fuzz(func(t *testing.T, data []byte, split uint8) {
		var pWhole InputParser
		evsWhole := pWhole.Feed(data, false)
		evsWhole = append(evsWhole, pWhole.Feed(nil, true)...)
		if pWhole.HasPendingEscape() {
			t.Fatalf("HasPendingEscape() still true after Feed(nil, true) on whole input")
		}
		for i, ev := range evsWhole {
			if ev == nil {
				t.Fatalf("nil event at index %d (whole)", i)
			}
		}

		var pChunk InputParser
		var evsChunk []Event
		if split == 255 && len(data) <= 256 {
			for i := 0; i < len(data); i++ {
				evsChunk = append(evsChunk, pChunk.Feed(data[i:i+1], false)...)
			}
		} else {
			cut := int(split) % (len(data) + 1)
			evsChunk = append(evsChunk, pChunk.Feed(data[:cut], false)...)
			evsChunk = append(evsChunk, pChunk.Feed(data[cut:], false)...)
		}
		evsChunk = append(evsChunk, pChunk.Feed(nil, true)...)
		if pChunk.HasPendingEscape() {
			t.Fatalf("HasPendingEscape() still true after Feed(nil, true) on chunked input")
		}
		for i, ev := range evsChunk {
			if ev == nil {
				t.Fatalf("nil event at index %d (chunked)", i)
			}
		}
		if !reflect.DeepEqual(evsWhole, evsChunk) {
			t.Fatalf("chunked parse diverged from whole parse:\nwhole=%#v\nchunk=%#v", evsWhole, evsChunk)
		}
	})
}

func FuzzParseOSC11Color(f *testing.F) {
	for _, s := range []string{
		"",
		"rgb:1616/1616/1e1e",
		"rgb:ffff/0000/8080",
		"rgb:1a/1b/26",
		"rgb:f/0/8",
		"rgb:fff/800/000",
		"rgba:1010/2020/3030/ffff",
		"#f6f8fa",
		"#fff",
		"#1a1a1b1b2626",
		"rgb:1234/5678",
		"rgb:zzzz/0000/0000",
		"#12345",
		"RGB:0000/ffff/1234",
	} {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, spec string) {
		c, ok := ParseOSC11Color(spec)
		if ok {
			if c.Kind != style.ColorRGB || !c.IsSet() || !c.IsOpaque() || c.A != 255 {
				t.Fatalf("ParseOSC11Color(%q) returned invalid opaque RGB color: %+v", spec, c)
			}
		} else if c != style.NoColor {
			t.Fatalf("ParseOSC11Color(%q) ok=false returned non-NoColor: %+v", spec, c)
		}
	})
}

// FuzzInputParserAmbiguousPrefixes checks the parser invariants (chunking never changes
// the result, Feed(nil, true) always resolves every pending escape, no nil events) on inputs
// built around the prefixes that now wait for more bytes: ESC ESC, ESC [ [, ESC [ M, and SS3
// with modifier digits.
func FuzzInputParserAmbiguousPrefixes(f *testing.F) {
	for _, s := range []string{
		"\x1b\x1b", "\x1b\x1b[", "\x1b\x1bO", "\x1b\x1b[A", "\x1b\x1b[1;5", "\x1b\x1b[[", "\x1b\x1b[M !",
		"\x1b[[", "\x1b[[A", "\x1b[[Z", "\x1b[M", "\x1b[M !!", "\x1b[M\x1b\x1b\x1b", "\x1b[M\x00\x00\x00",
		"\x1bO", "\x1bO5", "\x1bO55", "\x1bO555", "\x1bO5555P", "\x1bO5P", "\x1bO;P",
		"\x1b[3$", "\x1b[3$x", "\x1b[?3$y", "\x1b[27;5;13~", "\x1b[57414u", "\x1b[<128;1;1M",
		"\x1b\x1b[200~x\x1b[201~", "\x1c\x1d\x1e\x1f",
	} {
		f.Add(s, uint8(0))
		f.Add(s, uint8(1))
		f.Add(s, uint8(3))
		f.Add(s, uint8(255))
	}
	f.Fuzz(func(t *testing.T, data string, split uint8) {
		whole := feedAll(data)
		var p InputParser
		cut := int(split) % (len(data) + 1)
		chunked := append(p.Feed([]byte(data[:cut]), false), p.Feed([]byte(data[cut:]), false)...)
		chunked = append(chunked, p.Feed(nil, true)...)
		if p.HasPendingEscape() {
			t.Fatal("pending escape survives a flush")
		}
		bytewise := whole
		if len(data) <= 64 {
			bytewise = feedBytewise(data)
		}
		for _, evs := range [][]Event{whole, chunked, bytewise} {
			for i, ev := range evs {
				if ev == nil {
					t.Fatalf("nil event %d", i)
				}
			}
		}
		if !reflect.DeepEqual(whole, chunked) || !reflect.DeepEqual(whole, bytewise) {
			t.Fatalf("chunking changed the result:\nwhole=%#v\nchunk=%#v\nbytes=%#v", whole, chunked, bytewise)
		}
	})
}
