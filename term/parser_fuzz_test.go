package term

import (
	"reflect"
	"testing"

	"github.com/nickheyer/matrix/style"
)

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
		[]byte{0x00, 0x01, 0x08, 0x09, 0x0d, 0x7f, 0xff, 0x1b, 'x'},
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
