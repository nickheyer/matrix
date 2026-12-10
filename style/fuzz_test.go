package style

import "testing"

func FuzzColorParsingAndOps(f *testing.F) {
	f.Add("#ff00aa", uint8(10), uint8(20), uint8(30), uint8(128))
	f.Add("abc", uint8(255), uint8(255), uint8(255), uint8(255))
	f.Add("11223344", uint8(0), uint8(0), uint8(0), uint8(0))
	f.Add("invalid", uint8(50), uint8(100), uint8(150), uint8(64))

	f.Fuzz(func(t *testing.T, hexStr string, r, g, b, a uint8) {
		c := Hex(hexStr)
		bg := RGBA(r, g, b, a)
		_ = c.BlendOver(bg)
		_ = c.BlendOverBackdrop(bg, RGB(0, 0, 0))
		_ = c.Lerp(bg, 0.5)
		_ = bg.ToANSI256()
		_ = bg.ToANSI16()
		_ = bg.ContrastRatio(c)
		ok := FromColor(bg)
		_ = ok.ToColor()
		_ = ok.InGamut()
	})
}
