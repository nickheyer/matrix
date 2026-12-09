package style

import (
	"math"
	"testing"
)

func FuzzColorParsingAndOps(f *testing.F) {
	f.Add("#7aa2f7", uint8(255), uint8(0), uint8(255), uint8(128), int16(50))
	f.Add("#0f8", uint8(12), uint8(34), uint8(56), uint8(0), int16(-10))
	f.Add("ff00aa80", uint8(255), uint8(255), uint8(255), uint8(255), int16(100))
	f.Add("invalid", uint8(128), uint8(128), uint8(128), uint8(64), int16(200))
	f.Add("", uint8(0), uint8(0), uint8(0), uint8(1), int16(25))
	f.Add("#zzzzzz", uint8(10), uint8(240), uint8(30), uint8(200), int16(75))

	f.Fuzz(func(t *testing.T, hexStr string, r, g, b, a uint8, tPct int16) {
		parsed := Hex(hexStr)
		_ = parsed.String()
		if idx16 := parsed.ToANSI16(); idx16 >= 16 {
			t.Fatalf("parsed.ToANSI16() = %d, want < 16", idx16)
		}
		_ = parsed.ToANSI256()

		lum := parsed.Luminance()
		if math.IsNaN(lum) || lum < 0 || lum > 1.0001 {
			t.Fatalf("Luminance out of bounds: %f", lum)
		}

		if wa := parsed.WithAlpha(a); parsed.IsSet() {
			if wa.Kind != ColorRGB || wa.A != a {
				t.Fatalf("WithAlpha mismatch: %+v", wa)
			}
		} else if wa != NoColor {
			t.Fatalf("NoColor.WithAlpha must remain NoColor, got %+v", wa)
		}

		src := RGBA(r, g, b, a)
		if idx16 := src.ToANSI16(); idx16 >= 16 {
			t.Fatalf("src.ToANSI16() = %d, want < 16", idx16)
		}
		idx256 := src.ToANSI256()
		if a256 := ANSI256(idx256); a256.ToANSI16() >= 16 || a256.ToANSI256() != idx256 {
			t.Fatalf("ANSI256 roundtrip/conversion invariant failed for %d", idx256)
		}
		if a16 := ANSI16(r); a16.ToANSI16() >= 16 || a16.ToANSI256() >= 16 {
			t.Fatalf("ANSI16 invariant failed: %+v", a16)
		}

		blended := src.BlendOver(parsed)
		if a == 0 && blended != parsed {
			t.Fatalf("alpha=0 BlendOver changed dst: got %+v want %+v", blended, parsed)
		}
		if a == 255 && blended != src {
			t.Fatalf("alpha=255 BlendOver did not return src: got %+v want %+v", blended, src)
		}
		if a > 0 && a < 255 && (!blended.IsOpaque() || blended.Kind != ColorRGB) {
			t.Fatalf("translucent BlendOver produced non-opaque result: %+v", blended)
		}

		tf := float64(tPct) / 100.0
		lerped := src.Lerp(parsed, tf)
		if tf <= 0 && lerped != src {
			t.Fatalf("Lerp(t<=0) != src: %+v vs %+v", lerped, src)
		}
		if tf >= 1 && lerped != parsed {
			t.Fatalf("Lerp(t>=1) != parsed: %+v vs %+v", lerped, parsed)
		}
		if lerped.ToANSI16() >= 16 {
			t.Fatalf("lerped.ToANSI16() >= 16")
		}

		// Style.Equal reflexivity, symmetry, and deep pointer/slice equality.
		mkStyle := func(v1, v2, v3, v4 uint8, copyPtrs bool) Style {
			st := Style{
				Width:       Cells(int(v1)),
				Height:      Pct(float64(v2 % 101)),
				Display:     Display(v3 % 2),
				FG:          src,
				BG:          parsed,
				Border:      BorderKind(v4 % 8),
				BorderSides: BorderSides(v1 & 0x0F),
				ZIndex:      int(int8(v2)),
				Layer:       v3%2 == 1,
				BorderTitle: hexStr,
			}
			if v1&1 != 0 {
				p := int(int8(v2))
				st.Top = &p
			}
			if v1&2 != 0 {
				p := int(int8(v3))
				st.Right = &p
			}
			if v1&4 != 0 {
				p := int(int8(v4))
				st.Bottom = &p
			}
			if v1&8 != 0 {
				p := int(int8(a))
				st.Left = &p
			}
			if v2&1 != 0 {
				st.GridTemplateColumns = []GridTrack{TrackCells(int(v3)), Fr(float64(v4%5 + 1))}
			}
			if copyPtrs {
				if st.Top != nil {
					v := *st.Top
					st.Top = &v
				}
				if st.Right != nil {
					v := *st.Right
					st.Right = &v
				}
				if st.Bottom != nil {
					v := *st.Bottom
					st.Bottom = &v
				}
				if st.Left != nil {
					v := *st.Left
					st.Left = &v
				}
				if st.GridTemplateColumns != nil {
					cp := make([]GridTrack, len(st.GridTemplateColumns))
					copy(cp, st.GridTemplateColumns)
					st.GridTemplateColumns = cp
				}
			}
			return st
		}

		s1 := mkStyle(r, g, b, a, false)
		s1Copy := mkStyle(r, g, b, a, true)
		s2 := mkStyle(g, b, a, r, false)

		if !s1.Equal(s1) || !s2.Equal(s2) {
			t.Fatal("Style.Equal failed reflexivity")
		}
		if !s1.Equal(s1Copy) || !s1Copy.Equal(s1) {
			t.Fatal("Style.Equal failed deep pointer/slice equality")
		}
		if s1.Equal(s2) != s2.Equal(s1) {
			t.Fatal("Style.Equal failed symmetry")
		}
	})
}
