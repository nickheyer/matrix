package matrixtest

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/term"
)

type fatalRecorder struct {
	msgs []string
}

func (f *fatalRecorder) Helper() {}
func (f *fatalRecorder) Fatalf(format string, args ...any) {
	f.msgs = append(f.msgs, fmt.Sprintf(format, args...))
}

func simPixels(w, h int, r, g, b uint8) *term.PixelBuffer {
	pb := term.NewPixelBuffer(w, h)
	for i := 0; i < len(pb.Pix); i += 4 {
		pb.Pix[i], pb.Pix[i+1], pb.Pix[i+2], pb.Pix[i+3] = r, g, b, 255
	}
	// Vary pixels by column so crops are distinguishable (rows repeat, so zlib still shrinks it).
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			pb.Pix[(y*w+x)*4+1] = uint8(x)
		}
	}
	return pb
}

func apc(cmd string) string { return "\x1b_G" + cmd + "\x1b\\" }

func cup(x, y int) string { return fmt.Sprintf("\x1b[%d;%dH", y+1, x+1) }

func bothDialects() []*KittySim {
	return []*KittySim{NewKittySim(KittyDialectKitty), NewKittySim(KittyDialectKonsole)}
}

func TestKittySimTracksUploadsPlacementsCropsAndDeletes(t *testing.T) {
	red := simPixels(16, 16, 200, 0, 0)
	blue := simPixels(8, 8, 0, 0, 200)
	for _, sim := range bothDialects() {
		t.Run(sim.Dialect.String(), func(t *testing.T) {
			// Frame 1: compressed + uncompressed uploads, then placements with ids and a crop.
			frame := "\x1b[?2026h" +
				string(term.AppendKittyTransmit(nil, red, 5, true)) +
				string(term.AppendKittyTransmit(nil, blue, 6, false)) +
				cup(2, 3) + string(term.AppendKittyPlace(nil, term.KittyPlaceOptions{ImageID: 5, PlacementID: 11, Cols: 4, Rows: 2})) +
				cup(10, 3) + string(term.AppendKittyPlace(nil, term.KittyPlaceOptions{ImageID: 5, PlacementID: 12, Cols: 2, Rows: 2, ZIndex: 3, SrcX: 8, SrcY: 0, SrcW: 8, SrcH: 16})) +
				cup(20, 1) + string(term.AppendKittyPlace(nil, term.KittyPlaceOptions{ImageID: 6, PlacementID: 13, Cols: 2, Rows: 1})) +
				"\x1b[?2026l"
			sim.Consume(t, "frame1", frame)

			if sim.PlacementCount() != 3 || sim.StoredImages() != 2 || sim.StoredBytes() != len(red.Pix)+len(blue.Pix) {
				t.Fatalf("placements=%d images=%d bytes=%d", sim.PlacementCount(), sim.StoredImages(), sim.StoredBytes())
			}
			if sim.Stats.Uploads != 2 || sim.Stats.CompressedUploads != 1 || sim.Stats.Puts != 3 || sim.Stats.Frames != 1 ||
				sim.Stats.MaxImageID != 6 || sim.Stats.PeakPlacements != 3 || sim.Stats.PeakStoredImages != 2 ||
				sim.Stats.UploadRawBytes != len(red.Pix)+len(blue.Pix) || sim.Stats.UploadWireBytes == 0 || sim.Stats.PeakStoredBytes == 0 {
				t.Fatalf("unexpected stats: %+v", sim.Stats)
			}
			// Paint order is z-index then creation: the z=3 crop is drawn last.
			pls := sim.Placements()
			if pls[2].PlacementID != 12 || pls[2].ZIndex != 3 || pls[2].Src != (term.PixelRect{X: 8, Y: 0, W: 8, H: 16}) {
				t.Fatalf("unexpected top placement: %+v", pls[2])
			}
			crop := pls[2].Pixels()
			if crop.Width != 8 || crop.Height != 16 || !bytes.Equal(crop.Pix[:4], red.Pix[8*4:8*4+4]) {
				t.Fatalf("crop pixels mismatch")
			}
			if got := sim.PlacementsAt(term.Rect{X: 2, Y: 3, W: 4, H: 2}); len(got) != 1 || got[0].ImageID != 5 {
				t.Fatalf("PlacementsAt mismatch: %+v", got)
			}

			want := []term.ImagePlacement{
				{ID: 11, Rect: term.Rect{X: 2, Y: 3, W: 4, H: 2}, Protocol: term.GraphicsKitty, Pixels: red},
				{ID: 12, Rect: term.Rect{X: 10, Y: 3, W: 2, H: 2}, Protocol: term.GraphicsKitty, Pixels: red, ZIndex: 3, Src: term.PixelRect{X: 8, Y: 0, W: 8, H: 16}},
				{ID: 13, Rect: term.Rect{X: 20, Y: 1, W: 2, H: 1}, Protocol: term.GraphicsKitty, Pixels: blue},
				{ID: 99, Rect: term.Rect{X: 0, Y: 0, W: 1, H: 1}, Protocol: term.GraphicsSixel, Pixels: blue}, // ignored
			}
			if err := sim.CheckPlacements(want); err != nil {
				t.Fatalf("CheckPlacements: %v", err)
			}
			// Every kind of divergence is reported.
			for name, mutate := range map[string]func([]term.ImagePlacement) []term.ImagePlacement{
				"missing": func(w []term.ImagePlacement) []term.ImagePlacement {
					return append(w, term.ImagePlacement{ID: 50, Rect: term.Rect{X: 30, Y: 5, W: 1, H: 1}, Protocol: term.GraphicsKitty, Pixels: blue})
				},
				"stale": func(w []term.ImagePlacement) []term.ImagePlacement { return w[:2] },
				"z":     func(w []term.ImagePlacement) []term.ImagePlacement { w[1].ZIndex = 9; return w },
				"crop": func(w []term.ImagePlacement) []term.ImagePlacement {
					w[1].Src = term.PixelRect{X: 0, Y: 0, W: 4, H: 16}
					return w
				},
				"pixels": func(w []term.ImagePlacement) []term.ImagePlacement {
					w[0].Pixels = simPixels(16, 16, 1, 2, 3)
					return w
				},
				"cropdata": func(w []term.ImagePlacement) []term.ImagePlacement {
					w[1].Src = term.PixelRect{X: 0, Y: 0, W: 8, H: 16}
					return w
				},
			} {
				cp := append([]term.ImagePlacement(nil), want...)
				if err := sim.CheckPlacements(mutate(cp)); err == nil {
					t.Fatalf("CheckPlacements should report %s divergence", name)
				}
			}

			// Frame 2: move p=11 (re-put), swap slot 13 to image 5 then delete the old pair, drop p=12.
			frame = "\x1b[?2026h" +
				cup(4, 6) + string(term.AppendKittyPlace(nil, term.KittyPlaceOptions{ImageID: 5, PlacementID: 11, Cols: 4, Rows: 2})) +
				cup(20, 1) + string(term.AppendKittyPlace(nil, term.KittyPlaceOptions{ImageID: 5, PlacementID: 13, Cols: 2, Rows: 1})) +
				string(term.AppendKittyDeletePlacement(nil, 6, 13)) +
				string(term.AppendKittyDeletePlacement(nil, 5, 12)) +
				"\x1b[?2026l"
			sim.Consume(t, "frame2", frame)
			if sim.PlacementCount() != 2 || len(sim.PlacementsAt(term.Rect{X: 4, Y: 6, W: 4, H: 2})) != 1 || len(sim.PlacementsAt(term.Rect{X: 2, Y: 3, W: 4, H: 2})) != 0 {
				t.Fatalf("frame2 placements wrong: %+v", sim.Placements())
			}

			// Frame 3: free image 6 (no placements left) and image 5 (drops its placements).
			sim.Consume(t, "frame3", string(term.AppendKittyDelete(nil, 6))+string(term.AppendKittyDelete(nil, 5)))
			if sim.PlacementCount() != 0 {
				t.Fatalf("placements survived d=I: %+v", sim.Placements())
			}
			wantStored := 0
			if sim.Dialect == KittyDialectKonsole {
				wantStored = 2 // Konsole never frees stored pixmaps
			}
			if sim.StoredImages() != wantStored {
				t.Fatalf("stored images=%d, want %d", sim.StoredImages(), wantStored)
			}
			if sim.Stats.Deletes != 4 || sim.Stats.DeleteAlls != 0 || sim.Stats.Frames != 3 {
				t.Fatalf("unexpected stats: %+v", sim.Stats)
			}
		})
	}
}

func TestKittySimDialectDifferences(t *testing.T) {
	img := simPixels(8, 16, 9, 9, 9)
	up := func(id uint32) string { return string(term.AppendKittyTransmit(nil, img, id, true)) }

	// Konsole: placements without a placement id are silently dropped once covered by later ones.
	k := NewKittySim(KittyDialectKonsole)
	k.Consume(t, "covered",
		up(1)+cup(0, 0)+apc("a=p,i=1,c=2,r=1,C=1,q=2")+ // pid -1, 2x1 at origin
			cup(0, 0)+apc("a=p,i=1,c=4,r=2,z=1,C=1,q=2")) // pid -1, covers it
	if k.PlacementCount() != 1 || k.Placements()[0].Rect.W != 4 || k.Placements()[0].PlacementID != -1 {
		t.Fatalf("konsole covered-removal not modeled: %+v", k.Placements())
	}
	// ...but placements with ids >= 0 are immune and do not count as cover.
	k.Consume(t, "immune", cup(0, 0)+apc("a=p,i=1,p=7,c=1,r=1,C=1,q=2")+cup(0, 0)+apc("a=p,i=1,p=8,c=4,r=2,z=2,C=1,q=2"))
	if k.PlacementCount() != 3 {
		t.Fatalf("konsole dropped an addressed placement: %+v", k.Placements())
	}
	// Konsole: retransmitting an id keeps existing placements (each owns a pixel copy).
	other := simPixels(8, 16, 77, 77, 77)
	k.Consume(t, "retransmit", string(term.AppendKittyTransmit(nil, other, 1, false)))
	if k.PlacementCount() != 3 || k.Placements()[0].Pixels().Pix[0] != 9 {
		t.Fatalf("konsole retransmit should not disturb live placements")
	}
	// Konsole d=A removes placements but never frees stored images.
	k.Consume(t, "delete_all", apc("a=d,d=A,q=2"))
	if k.PlacementCount() != 0 || k.StoredImages() != 1 || k.Stats.DeleteAlls != 1 {
		t.Fatalf("konsole delete-all mismatch: placements=%d images=%d", k.PlacementCount(), k.StoredImages())
	}

	// kitty: unaddressed puts accumulate, addressed puts replace, retransmit drops placements.
	s := NewKittySim(KittyDialectKitty)
	s.Consume(t, "accumulate", up(1)+cup(0, 0)+apc("a=p,i=1,c=2,r=1,C=1,q=2")+cup(0, 0)+apc("a=p,i=1,c=4,r=2,C=1,q=2"))
	if s.PlacementCount() != 2 || s.Placements()[0].PlacementID != 0 {
		t.Fatalf("kitty unaddressed placements should accumulate: %+v", s.Placements())
	}
	s.Consume(t, "retransmit", string(term.AppendKittyTransmit(nil, other, 1, false)))
	if s.PlacementCount() != 0 || s.StoredImages() != 1 {
		t.Fatalf("kitty retransmit must drop the old image's placements")
	}
	// kitty d=i keeps data, d=I with remaining placements keeps data, d=A frees placed images.
	s.Consume(t, "place2", cup(0, 0)+apc("a=p,i=1,p=1,c=1,r=1,C=1,q=2")+cup(5, 0)+apc("a=p,i=1,p=2,c=1,r=1,C=1,q=2"))
	s.Consume(t, "del_one_keep", apc("a=d,d=I,i=1,p=1,q=2"))
	if s.PlacementCount() != 1 || s.StoredImages() != 1 {
		t.Fatalf("kitty d=I with another placement alive must keep the image")
	}
	s.Consume(t, "del_lower", apc("a=d,d=i,i=1,q=2"))
	if s.PlacementCount() != 0 || s.StoredImages() != 1 {
		t.Fatalf("kitty d=i must keep image data")
	}
	s.Consume(t, "place3", cup(0, 0)+apc("a=p,i=1,p=1,c=1,r=1,C=1,q=2"))
	s.Consume(t, "delete_all", apc("a=d,q=2")+apc("a=d,d=A,q=2"))
	if s.StoredImages() != 1 {
		// The first (lowercase default) delete-all removed the placement, so d=A found nothing to free.
		t.Fatalf("kitty d=a must not free image data")
	}
	s.Consume(t, "place4", cup(0, 0)+apc("a=p,i=1,p=1,c=1,r=1,C=1,q=2")+apc("a=d,d=A,q=2"))
	if s.StoredImages() != 0 || s.PlacementCount() != 0 {
		t.Fatalf("kitty d=A must free images whose placements it removed")
	}
}

func TestKittySimTransmitAndDisplayChunkingCursorAndScreenClears(t *testing.T) {
	// 40x40 RGBA of incompressible-ish data spans multiple 4096-byte base64 chunks via a=T.
	big := term.NewPixelBuffer(40, 40)
	for i := range big.Pix {
		big.Pix[i] = uint8(i*31 + i/7)
	}
	for _, sim := range bothDialects() {
		t.Run(sim.Dialect.String(), func(t *testing.T) {
			sim.CellWidthPx, sim.CellHeightPx = 10, 20
			stream := "text\r\nmore" + cup(3, 2) +
				string(term.AppendKittyImage(nil, big, term.KittyEncodeOptions{ID: 9, Quiet: 2})) + // no c/r: 4x2 cells from pixels
				"\x1b]8;;https://x.dev\x1b\\link\x1b]8;;\x1b\\" + "\x1b]2;title\x07" + "\x1bP0;1;0q\"1;1;1;1#0;2;0;0;0#0~\x1b\\" + "\x1b7" +
				apc("a=q,i=31,s=1,v=1,t=d,f=24;AAAA")
			sim.Consume(t, "transmit_display", stream)
			pls := sim.Placements()
			if len(pls) != 1 || pls[0].Rect != (term.Rect{X: 3, Y: 2, W: 4, H: 2}) || pls[0].ImageWidth != 40 || pls[0].ImageHeight != 40 {
				t.Fatalf("a=T placement wrong: %+v", pls)
			}
			if !bytes.Equal(pls[0].Pixels().Pix, big.Pix) {
				t.Fatalf("multi-chunk payload was not reassembled")
			}
			if sim.Stats.SixelImages != 1 || sim.Stats.Uploads != 1 {
				t.Fatalf("unexpected stats: %+v", sim.Stats)
			}

			// A put without C=1 advances the cursor; the next put lands to its right.
			sim.Consume(t, "cursor", cup(0, 5)+apc("a=p,i=9,p=1,c=3,r=1,q=2")+apc("a=p,i=9,p=2,c=3,r=1,C=1,q=2"))
			if len(sim.PlacementsAt(term.Rect{X: 3, Y: 5, W: 3, H: 1})) != 1 {
				t.Fatalf("cursor did not advance past the first placement: %+v", sim.Placements())
			}

			// f=24 RGB uploads are expanded to RGBA.
			rgb := base64.StdEncoding.EncodeToString([]byte{1, 2, 3, 4, 5, 6})
			sim.Consume(t, "rgb", apc("a=t,f=24,s=2,v=1,i=10,q=2;"+rgb)+cup(0, 8)+apc("a=p,i=10,p=3,c=1,r=1,C=1,q=2"))
			if got := sim.PlacementsAt(term.Rect{X: 0, Y: 8, W: 1, H: 1}); len(got) != 1 || !bytes.Equal(got[0].Pixels().Pix, []byte{1, 2, 3, 255, 4, 5, 6, 255}) {
				t.Fatalf("RGB upload not expanded: %+v", got)
			}

			// Erasing the display clears every placement (what happens to the stored images is
			// dialect-specific and covered by TestKittySimModelsTerminalSideImageLoss).
			sim.Consume(t, "erase", "\x1b[2J")
			if sim.PlacementCount() != 0 {
				t.Fatalf("ED 2 must clear placements")
			}
			// The a=q capability probe was answered; nothing else replied (everything was q=2).
			if got := sim.TakeReplies(); got != "\x1b_Gi=31;OK\x1b\\" {
				t.Fatalf("unexpected replies %q", got)
			}
			if err := sim.Err(); err != nil {
				t.Fatalf("unexpected violations: %v", err)
			}
			// Truncated escape sequences at the end of a write are tolerated.
			sim.Feed("\x1b")
			sim.Feed("\x1b[12")
			sim.Feed("\x1b]2;unterminated")
			if err := sim.Err(); err != nil {
				t.Fatalf("unexpected violations after truncated sequences: %v", err)
			}
		})
	}
}

func TestKittySimFlagsDeleteThenRecreateGap(t *testing.T) {
	img := simPixels(8, 16, 1, 1, 1)
	for _, sim := range bothDialects() {
		t.Run(sim.Dialect.String(), func(t *testing.T) {
			sim.Consume(t, "mount", "\x1b[?2026h"+string(term.AppendKittyTransmit(nil, img, 1, true))+
				cup(0, 0)+string(term.AppendKittyPlace(nil, term.KittyPlaceOptions{ImageID: 1, PlacementID: 4, Cols: 1, Rows: 1}))+"\x1b[?2026l")

			// Replacing in place and moving are fine (the slot never disappears).
			sim.Consume(t, "replace", "\x1b[?2026h"+cup(2, 0)+string(term.AppendKittyPlace(nil, term.KittyPlaceOptions{ImageID: 1, PlacementID: 4, Cols: 1, Rows: 1}))+"\x1b[?2026l")

			// Deleting a surviving slot and then re-creating it inside one frame is the flash bug.
			sim.Feed("\x1b[?2026h" + string(term.AppendKittyDeletePlacement(nil, 1, 4)) +
				cup(2, 0) + string(term.AppendKittyPlace(nil, term.KittyPlaceOptions{ImageID: 1, PlacementID: 4, Cols: 1, Rows: 1})) + "\x1b[?2026l")
			err := sim.Err()
			if err == nil || !strings.Contains(err.Error(), "deleted and re-created inside one frame") {
				t.Fatalf("expected a gap violation, got %v", err)
			}
			rec := &fatalRecorder{}
			sim.Require(rec, "gap")
			if len(rec.msgs) != 1 || !strings.Contains(rec.msgs[0], sim.Dialect.String()) {
				t.Fatalf("Require should fail the test once: %v", rec.msgs)
			}

			// Deleting in one frame and re-creating in a LATER frame is a legitimate unmount/remount.
			sim2 := NewKittySim(sim.Dialect)
			sim2.Consume(t, "mount", string(term.AppendKittyTransmit(nil, img, 1, true))+cup(0, 0)+string(term.AppendKittyPlace(nil, term.KittyPlaceOptions{ImageID: 1, PlacementID: 4, Cols: 1, Rows: 1})))
			sim2.Consume(t, "unmount", string(term.AppendKittyDeletePlacement(nil, 1, 4)))
			sim2.Consume(t, "remount", cup(0, 0)+string(term.AppendKittyPlace(nil, term.KittyPlaceOptions{ImageID: 1, PlacementID: 4, Cols: 1, Rows: 1})))
			if sim2.Stats.Frames != 3 {
				t.Fatalf("each unsynchronized Feed is one frame, got %d", sim2.Stats.Frames)
			}
		})
	}

	// kitty only: retransmitting an id that still has a live slot drops it -> re-put is a gap.
	s := NewKittySim(KittyDialectKitty)
	s.Consume(t, "mount", string(term.AppendKittyTransmit(nil, img, 1, true))+cup(0, 0)+apc("a=p,i=1,p=4,c=1,r=1,C=1,q=2"))
	s.Feed(string(term.AppendKittyTransmit(nil, img, 1, true)) + cup(0, 0) + apc("a=p,i=1,p=4,c=1,r=1,C=1,q=2"))
	if s.Err() == nil {
		t.Fatalf("kitty retransmit-then-replace must be flagged as a gap")
	}
}

func TestKittySimReportsProtocolViolations(t *testing.T) {
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	_, _ = zw.Write(make([]byte, 16))
	_ = zw.Close()
	zl := base64.StdEncoding.EncodeToString(z.Bytes())
	raw16 := base64.StdEncoding.EncodeToString(make([]byte, 16))
	longChunk := strings.Repeat("A", 4100)

	cases := map[string]string{
		"unterminated APC":              "\x1b_Ga=p,i=1",
		"malformed kitty control key":   apc("a=p,i"),
		"unexpected kitty action":       apc("a=f,i=1"),
		"a=p carried a payload":         apc("a=t,f=32,s=2,v=2,i=1,q=2;"+raw16) + apc("a=p,i=1,p=1,c=1,r=1;AAAA"),
		"does not store":                apc("a=p,i=42,p=1,c=1,r=1,q=2"),
		"without an id":                 apc("a=t,f=32,s=2,v=2,q=2;" + raw16),
		"unsupported pixel format":      apc("a=t,f=100,s=2,v=2,i=1;" + raw16),
		"unsupported transmission":      apc("a=t,t=f,f=32,s=2,v=2,i=1;" + raw16),
		"not a zlib stream":             apc("a=t,f=32,s=2,v=2,i=1,o=z;" + raw16),
		"unsupported compression":       apc("a=t,f=32,s=2,v=2,i=1,o=x;" + raw16),
		"payload is 16 bytes, want 36":  apc("a=t,f=32,s=3,v=3,i=1;" + raw16),
		"payload is 16 bytes, want 4":   apc("a=t,f=32,s=1,v=1,i=1,o=z;" + zl),
		"invalid base64 chunk":          apc("a=t,f=32,s=2,v=2,i=1;!!!!"),
		"exceeds the 4096 byte limit":   apc("a=t,f=32,s=2,v=2,i=1;" + longChunk),
		"not a multiple of 4":           apc("a=t,f=32,s=2,v=2,i=1,m=1;AAA") + apc("m=0;A"),
		"continuation chunk carried":    apc("a=t,f=32,s=2,v=2,i=1,m=1;AAAA") + apc("m=0,i=1;AAAA"),
		"unfinished multi-chunk":        "\x1b[?2026h" + apc("a=t,f=32,s=2,v=2,i=1,m=1;AAAA") + "\x1b[?2026l",
		"not a positive 31-bit integer": apc("a=p,i=4294967295,p=1,c=1,r=1"),
		"is not an integer":             apc("a=t,f=32,s=2,v=2,i=1;"+raw16) + apc("a=p,i=1,p=1,c=x,r=1"),
		"crops x=":                      apc("a=t,f=32,s=2,v=2,i=1;"+raw16) + apc("a=p,i=1,p=1,x=1,y=0,w=5,h=1,c=1,r=1"),
		"placement id p=":               apc("a=t,f=32,s=2,v=2,i=1;"+raw16) + apc("a=p,i=1,p=-3,c=1,r=1"),
		"delete by id without":          apc("a=d,d=i,q=2"),
		"delete placement id p=":        apc("a=d,d=i,i=1,p=zz,q=2"),
		"unsupported kitty delete":      apc("a=d,d=z,z=1"),
	}
	for want, stream := range cases {
		for _, sim := range bothDialects() {
			sim.Feed(stream)
			err := sim.Err()
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("[%s] stream %q: want violation containing %q, got %v", sim.Dialect, stream, want, err)
			}
		}
	}

	// A crop that omits w/h extends to the image edge, and a default action is transmit.
	sim := NewKittySim(KittyDialectKitty)
	sim.Consume(t, "default_action", apc("f=32,s=2,v=2,i=3,q=2;"+raw16)+cup(1, 1)+apc("a=p,i=3,p=1,x=1,y=1,c=1,r=1,C=1"))
	if pl := sim.Placements(); len(pl) != 1 || pl[0].Src != (term.PixelRect{X: 1, Y: 1, W: 1, H: 1}) {
		t.Fatalf("open-ended crop wrong: %+v", pl)
	}
	if NewKittySim(KittyDialectKitty).Err() != nil {
		t.Fatal("fresh simulator must have no violations")
	}
}

// parseReplies runs terminal reply bytes through the real input parser, exactly as an
// application would receive them.
func parseReplies(t *testing.T, raw string) []term.KittyGraphicsEvent {
	t.Helper()
	var p term.InputParser
	var out []term.KittyGraphicsEvent
	for _, ev := range p.Feed([]byte(raw), true) {
		ge, ok := ev.(term.KittyGraphicsEvent)
		if !ok {
			t.Fatalf("reply bytes %q surfaced as non-graphics input event %#v", raw, ev)
		}
		out = append(out, ge)
	}
	return out
}

func TestKittySimRepliesFollowQuietLevels(t *testing.T) {
	img := simPixels(8, 16, 5, 5, 5)
	b64 := base64.StdEncoding.EncodeToString(img.Pix)
	for _, sim := range bothDialects() {
		t.Run(sim.Dialect.String(), func(t *testing.T) {
			// q=0: uploads and puts are acknowledged.
			sim.Consume(t, "q0", apc("a=t,f=32,s=8,v=16,i=7;"+b64)+cup(0, 0)+apc("a=p,i=7,p=3,c=1,r=1,C=1"))
			evs := parseReplies(t, sim.TakeReplies())
			if len(evs) != 2 || !evs[0].OK || !evs[1].OK || evs[0].ID != 7 || evs[1].ID != 7 {
				t.Fatalf("q=0 must acknowledge upload and put, got %+v", evs)
			}
			// q=1: success is silent, a put of an image the terminal does not store is reported.
			sim.Consume(t, "q1_ok", cup(2, 0)+apc("a=p,i=7,p=4,c=1,r=1,C=1,q=1"))
			if got := sim.TakeReplies(); got != "" {
				t.Fatalf("q=1 must stay silent on success, got %q", got)
			}
			sim.Consume(t, "q1_missing", cup(4, 0)+apc("a=p,i=99,p=5,c=1,r=1,C=1,q=1"))
			raw := sim.TakeReplies()
			evs = parseReplies(t, raw)
			if len(evs) != 1 || evs[0].OK || evs[0].ID != 99 || !strings.HasPrefix(evs[0].Message, "ENOENT") {
				t.Fatalf("q=1 must report the failed put, got %+v from %q", evs, raw)
			}
			// kitty echoes the placement id in its error reply; Konsole does not.
			if hasP := strings.Contains(raw, ",p=5;"); hasP != (sim.Dialect == KittyDialectKitty) {
				t.Fatalf("[%s] unexpected reply shape %q", sim.Dialect, raw)
			}
			if sim.Stats.FailedPuts != 1 || sim.Stats.ErrorReplies != 1 || sim.PlacementCount() != 2 {
				t.Fatalf("unexpected stats %+v placements=%d", sim.Stats, sim.PlacementCount())
			}
			if err := sim.Err(); err != nil {
				t.Fatalf("a reported failure is not a stream violation: %v", err)
			}
			// q=2: nobody can ever learn about the failure, which IS a defect of the stream.
			sim.Feed(cup(6, 0) + apc("a=p,i=99,p=6,c=1,r=1,C=1,q=2"))
			if sim.TakeReplies() != "" || sim.Err() == nil {
				t.Fatalf("q=2 must silence the reply and be flagged")
			}
		})
	}
}

func TestKittySimModelsTerminalSideImageLoss(t *testing.T) {
	img := simPixels(8, 16, 5, 5, 5)
	up := func(id uint32) string { return string(term.AppendKittyTransmit(nil, img, id, true)) }
	put := func(id, pid uint32, x int) string {
		return cup(x, 0) + string(term.AppendKittyPlace(nil, term.KittyPlaceOptions{ImageID: id, PlacementID: pid, Cols: 1, Rows: 1}))
	}

	// --- kitty: screen.c screen_toggle_screen_buffer / screen_erase_in_display -> grman_clear ---
	k := NewKittySim(KittyDialectKitty)
	k.Consume(t, "main", up(1)+put(1, 1, 0))
	k.Consume(t, "enter_alt", "\x1b[?1049h")
	if !k.AltScreen() || k.PlacementCount() != 0 || k.StoredImages() != 0 {
		t.Fatalf("kitty alternate screen has its own (empty) image store: placements=%d images=%d", k.PlacementCount(), k.StoredImages())
	}
	k.Consume(t, "alt_content", up(2)+up(3)+put(2, 1, 0))
	k.Consume(t, "enter_alt_again", "\x1b[?1049h") // already there: no-op
	if k.PlacementCount() != 1 || k.StoredImages() != 2 {
		t.Fatalf("1049h while already on the alternate screen must not clear anything")
	}
	// Suspend / resume: leave and re-enter the alternate screen -> EVERY image stored there is freed.
	k.Consume(t, "suspend", "\x1b[?1049l")
	if k.AltScreen() || k.PlacementCount() != 1 || k.StoredImages() != 1 {
		t.Fatalf("the main screen keeps its own image and placement")
	}
	k.Consume(t, "resume", "\x1b[?1049h")
	if k.PlacementCount() != 0 || k.StoredImages() != 0 {
		t.Fatalf("kitty frees every alternate-screen image on 1049h: placements=%d images=%d", k.PlacementCount(), k.StoredImages())
	}
	// A put of an image believed stored now fails and is reported.
	k.Consume(t, "stale_put", put(2, 1, 0))
	if evs := parseReplies(t, k.TakeReplies()); len(evs) != 1 || evs[0].OK || evs[0].ID != 2 {
		t.Fatalf("expected ENOENT for the freed image, got %+v", evs)
	}
	// ED 2 removes placements and frees every image left without one, cached ones included.
	k.Consume(t, "refill", up(4)+up(5)+put(4, 1, 0))
	k.Consume(t, "ed2", "\x1b[2J")
	if k.PlacementCount() != 0 || k.StoredImages() != 0 {
		t.Fatalf("kitty ED 2 must free unreferenced images: placements=%d images=%d", k.PlacementCount(), k.StoredImages())
	}
	k.Consume(t, "refill2", up(4)+put(4, 1, 0))
	k.Consume(t, "ed3", "\x1b[3J")
	if k.PlacementCount() != 0 || k.StoredImages() != 0 {
		t.Fatalf("kitty ED 3 must free everything")
	}

	// --- Konsole: Vt102Emulation.cpp / Screen.cpp ---
	c := NewKittySim(KittyDialectKonsole)
	c.Consume(t, "main", up(1)+put(1, 1, 0))
	c.Consume(t, "enter_alt", "\x1b[?1049h")
	if !c.AltScreen() || c.PlacementCount() != 0 || c.StoredImages() != 1 {
		t.Fatalf("Konsole shares one image store between screens: placements=%d images=%d", c.PlacementCount(), c.StoredImages())
	}
	c.Consume(t, "alt_content", up(2)+put(2, 1, 0)+put(1, 2, 2))
	// Suspend / resume keeps the store; 1049h clears the alternate screen's placements.
	c.Consume(t, "suspend_resume", "\x1b[?1049l\x1b[?1049h")
	if c.PlacementCount() != 0 || c.StoredImages() != 2 {
		t.Fatalf("Konsole 1049h clears alternate placements but keeps images: placements=%d images=%d", c.PlacementCount(), c.StoredImages())
	}
	c.Consume(t, "replace", put(2, 1, 0))
	// ED 2 drops the active screen's placements only.
	c.Consume(t, "ed2", "\x1b[2J")
	if c.PlacementCount() != 0 || c.StoredImages() != 2 {
		t.Fatalf("Konsole ED 2 keeps stored images")
	}
	c.Consume(t, "replace2", put(2, 1, 0))
	// "Clear Scrollback" (ED 3): the whole store is emptied; alternate-screen placements keep
	// their private pixel copies, main-screen placements are dropped.
	c.Consume(t, "clear_history", "\x1b[3J")
	if c.PlacementCount() != 1 || c.StoredImages() != 0 {
		t.Fatalf("Konsole ED 3 on the alternate screen: placements=%d images=%d", c.PlacementCount(), c.StoredImages())
	}
	c.Consume(t, "leave_alt", "\x1b[?1049l")
	if c.PlacementCount() != 0 {
		t.Fatalf("Konsole ED 3 must drop main-screen placements, %d left", c.PlacementCount())
	}
	c.Consume(t, "stale_put", put(1, 1, 0))
	if evs := parseReplies(t, c.TakeReplies()); len(evs) != 1 || evs[0].OK || evs[0].ID != 1 || evs[0].Message != "ENOENT:No such image" {
		t.Fatalf("expected Konsole ENOENT for the cleared store, got %+v", evs)
	}
	// On the main screen ED 3 drops its placements too.
	c.Consume(t, "main_again", up(6)+put(6, 1, 0)+"\x1b[3J")
	if c.PlacementCount() != 0 || c.StoredImages() != 0 {
		t.Fatalf("Konsole ED 3 on the main screen must clear placements and images")
	}
	for _, sim := range []*KittySim{k, c} {
		if err := sim.Err(); err != nil {
			t.Fatalf("[%s] terminal-side loss is not a stream violation: %v", sim.Dialect, err)
		}
	}
}

func TestKittySimDimensionLimitAndScalingRules(t *testing.T) {
	// A 4x10001 image: kitty refuses it (MAX_IMAGE_DIMENSION), Konsole stores it.
	tall := term.NewPixelBuffer(4, 10001)
	upload := string(term.AppendKittyTransmit(nil, tall, 9, true))
	put := cup(0, 0) + string(term.AppendKittyPlace(nil, term.KittyPlaceOptions{ImageID: 9, PlacementID: 1, Cols: 1, Rows: 1}))

	k := NewKittySim(KittyDialectKitty)
	k.Consume(t, "oversize", upload+put)
	evs := parseReplies(t, k.TakeReplies())
	if len(evs) != 2 || evs[0].OK || !strings.HasPrefix(evs[0].Message, "EINVAL") || evs[1].OK || !strings.HasPrefix(evs[1].Message, "ENOENT") {
		t.Fatalf("kitty must reject the upload (EINVAL) and then the put (ENOENT), got %+v", evs)
	}
	if k.StoredImages() != 0 || k.PlacementCount() != 0 || k.Stats.RejectedUploads != 1 || k.Stats.FailedPuts != 1 || k.Stats.Uploads != 0 {
		t.Fatalf("rejected upload must not be stored: %+v", k.Stats)
	}
	// Silencing the rejection is a stream defect.
	k2 := NewKittySim(KittyDialectKitty)
	k2.Feed(strings.Replace(upload, ",q=1", ",q=2", 1))
	if k2.Err() == nil || !strings.Contains(k2.Err().Error(), "exceeds the terminal's 10000 px limit") {
		t.Fatalf("expected a violation for a silenced oversize upload, got %v", k2.Err())
	}

	c := NewKittySim(KittyDialectKonsole)
	c.Consume(t, "oversize", upload+put)
	if c.StoredImages() != 1 || c.PlacementCount() != 1 || c.TakeReplies() != "" {
		t.Fatalf("Konsole has no dimension limit")
	}

	// c= / r=: Konsole scales only when BOTH are present; kitty derives the missing one.
	img := simPixels(32, 32, 1, 2, 3) // 4x2 cells at 8x16
	up := string(term.AppendKittyTransmit(nil, img, 3, true))
	for _, tc := range []struct {
		dialect KittyDialect
		keys    string
		want    term.Rect
	}{
		{KittyDialectKonsole, "c=8,r=1", term.Rect{W: 8, H: 1}},
		{KittyDialectKonsole, "c=8", term.Rect{W: 4, H: 2}},
		{KittyDialectKonsole, "r=1", term.Rect{W: 4, H: 2}},
		{KittyDialectKitty, "c=8,r=1", term.Rect{W: 8, H: 1}},
		{KittyDialectKitty, "c=8", term.Rect{W: 8, H: 4}},
		{KittyDialectKitty, "r=1", term.Rect{W: 2, H: 1}},
		{KittyDialectKitty, "z=0", term.Rect{W: 4, H: 2}},
	} {
		sim := NewKittySim(tc.dialect)
		sim.Consume(t, tc.keys, up+cup(0, 0)+apc("a=p,i=3,p=1,"+tc.keys+",C=1,q=1"))
		if got := sim.Placements(); len(got) != 1 || got[0].Rect != tc.want {
			t.Fatalf("[%s] %s placed %+v, want rect %+v", tc.dialect, tc.keys, got, tc.want)
		}
	}
}

func TestKittySimFlagsMovedAwayThenRecreated(t *testing.T) {
	img := simPixels(8, 16, 1, 1, 1)
	other := simPixels(8, 16, 9, 9, 9)
	at := func(id, pid uint32, x int) string {
		return cup(x, 0) + string(term.AppendKittyPlace(nil, term.KittyPlaceOptions{ImageID: id, PlacementID: pid, Cols: 1, Rows: 1}))
	}
	for _, d := range []KittyDialect{KittyDialectKitty, KittyDialectKonsole} {
		mount := string(term.AppendKittyTransmit(nil, img, 1, true)) + string(term.AppendKittyTransmit(nil, other, 2, true)) + at(1, 4, 5)

		// The unchanged image at x=5 is first MOVED to x=9 under its old id and only afterwards
		// re-created at x=5 under a new id: between the two commands the cell shows nothing.
		sim := NewKittySim(d)
		sim.Consume(t, "mount", mount)
		sim.Feed(at(1, 4, 9) + at(1, 77, 5))
		if err := sim.Err(); err == nil || !strings.Contains(err.Error(), "moved away or deleted and then re-created") {
			t.Fatalf("[%s] expected a moved-away-then-re-created violation, got %v", d, err)
		}

		// Creating the newcomer first and moving afterwards never opens a hole.
		sim = NewKittySim(d)
		sim.Consume(t, "mount", mount)
		sim.Consume(t, "cover_then_move", at(1, 77, 5)+at(1, 4, 9))

		// A different image appearing where one moved away is a content change, not a flash.
		sim = NewKittySim(d)
		sim.Consume(t, "mount", mount)
		sim.Consume(t, "move_and_replace", at(1, 4, 9)+at(2, 78, 5))

		// A slot that existed when the frame began may move into a vacated rect (scrolling).
		sim = NewKittySim(d)
		sim.Consume(t, "mount", mount+at(1, 5, 6))
		sim.Consume(t, "scroll", at(1, 4, 4)+at(1, 5, 5))

		// Across frames the same sequence is an ordinary unmount and remount.
		sim = NewKittySim(d)
		sim.Consume(t, "mount", mount)
		sim.Consume(t, "move", at(1, 4, 9))
		sim.Consume(t, "create", at(1, 77, 5))
	}
}
