package matrix_test

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	ui "github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/tests/utils"
)

func TestKittySimStoresUploadsAndCountsTheWork(t *testing.T) {
	for _, d := range kittysimDialects {
		t.Run(d.String(), func(t *testing.T) {
			sim := utils.NewKittySim(d)
			red, blue := kittysimMountThree(t, sim)

			raw := len(red.Pix) + len(blue.Pix)
			if got := sim.StoredImages(); got != 2 {
				t.Fatalf("StoredImages() = %d, want 2", got)
			}
			if got := sim.StoredBytes(); got != raw {
				t.Fatalf("StoredBytes() = %d, want %d", got, raw)
			}
			want := utils.KittySimStats{
				Uploads:           2,
				CompressedUploads: 1,
				UploadRawBytes:    raw,
				UploadWireBytes:   base64.StdEncoding.EncodedLen(len(kittysimDeflate(red.Pix))) + base64.StdEncoding.EncodedLen(len(blue.Pix)),
				Puts:              3,
				Frames:            1,
				MaxImageID:        6,
				PeakStoredImages:  2,
				PeakStoredBytes:   raw,
				PeakPlacements:    3,
			}
			if sim.Stats != want {
				t.Fatalf("Stats = %+v\nwant    %+v", sim.Stats, want)
			}
		})
	}
}

func TestKittySimListsPlacementsBottomMostFirst(t *testing.T) {
	for _, d := range kittysimDialects {
		t.Run(d.String(), func(t *testing.T) {
			sim := utils.NewKittySim(d)
			kittysimMountThree(t, sim)
			want := []kittysimShown{
				{ImageID: 5, PlacementID: 11, Rect: ui.Rect{X: 2, Y: 3, W: 4, H: 2}, Src: utils.PixelRect{W: 16, H: 16}, ImageW: 16, ImageH: 16},
				{ImageID: 6, PlacementID: 13, Rect: ui.Rect{X: 20, Y: 1, W: 2, H: 1}, Src: utils.PixelRect{W: 8, H: 8}, ImageW: 8, ImageH: 8},
				{ImageID: 5, PlacementID: 12, Rect: ui.Rect{X: 10, Y: 3, W: 2, H: 2}, ZIndex: 3, Src: utils.PixelRect{X: 8, W: 8, H: 16}, ImageW: 16, ImageH: 16},
			}
			kittysimExpectShown(t, sim, want)
		})
	}
}

func TestKittySimPlacementPixelsAreItsCropOfTheImage(t *testing.T) {
	sim := utils.NewKittySim(utils.KittyDialectKitty)
	red, _ := kittysimMountThree(t, sim)
	pls := sim.Placements()

	if got := pls[0].Pixels(); got.Width != 16 || got.Height != 16 || !bytes.Equal(got.Pix, red.Pix) {
		t.Fatalf("the uncropped placement shows a %dx%d image that differs from the upload", got.Width, got.Height)
	}
	crop := pls[2].Pixels()
	want := red.SubImage(8, 0, 8, 16)
	if crop.Width != 8 || crop.Height != 16 || !bytes.Equal(crop.Pix, want.Pix) {
		t.Fatalf("the x=8 w=8 crop shows a %dx%d image that differs from the right half of the upload", crop.Width, crop.Height)
	}
}

func TestKittySimFindsPlacementsCoveringExactlyARect(t *testing.T) {
	sim := utils.NewKittySim(utils.KittyDialectKitty)
	kittysimMountThree(t, sim)
	if got := sim.PlacementsAt(ui.Rect{X: 2, Y: 3, W: 4, H: 2}); len(got) != 1 || got[0].ImageID != 5 || got[0].PlacementID != 11 {
		t.Fatalf("PlacementsAt(the first placement's rect) = %+v, want image 5 placement 11", kittysimShownOf(got))
	}
	if got := sim.PlacementsAt(ui.Rect{X: 2, Y: 3, W: 4, H: 1}); len(got) != 0 {
		t.Fatalf("PlacementsAt(a rect the placement only partly covers) = %+v, want none", kittysimShownOf(got))
	}
}

func TestKittySimShownIsEqualExactlyWhenThePictureIsTheSame(t *testing.T) {
	red := kittysimPixels(16, 16, 200, 0, 0)
	upload := kittysimTransmit(red, 5, false)
	full := kittysimPut(2, 3, "i=5,p=11,c=4,r=2,C=1,q=1")
	half := kittysimPut(10, 3, "i=5,p=12,x=8,y=0,w=8,h=16,c=2,r=2,z=3,C=1,q=1")
	reference := utils.NewKittySim(utils.KittyDialectKitty)
	reference.Consume(t, "reference", upload+full+half)
	want := reference.Shown()

	cases := []struct {
		name   string
		stream string
		same   bool
	}{
		{"the same picture from other ids and an upload of just the right half",
			kittysimTransmit(red.SubImage(8, 0, 8, 16), 40, true) + kittysimPut(10, 3, "i=40,p=1,c=2,r=2,z=3,C=1,q=1") +
				kittysimTransmit(red, 41, false) + kittysimPut(2, 3, "i=41,p=2,c=4,r=2,C=1,q=1"), true},
		{"a placement moved", upload + kittysimPut(3, 3, "i=5,p=11,c=4,r=2,C=1,q=1") + half, false},
		{"a placement resized", upload + kittysimPut(2, 3, "i=5,p=11,c=5,r=2,C=1,q=1") + half, false},
		{"a placement restacked", upload + full + kittysimPut(10, 3, "i=5,p=12,x=8,y=0,w=8,h=16,c=2,r=2,z=2,C=1,q=1"), false},
		{"another crop", upload + full + kittysimPut(10, 3, "i=5,p=12,x=0,y=0,w=8,h=16,c=2,r=2,z=3,C=1,q=1"), false},
		{"other pixels", kittysimTransmit(kittysimPixels(16, 16, 201, 0, 0), 5, false) + full + half, false},
		{"a placement missing", upload + full, false},
		{"an extra placement", upload + full + half + kittysimPut(20, 1, "i=5,p=13,c=1,r=1,C=1,q=1"), false},
	}
	for _, d := range kittysimDialects {
		for _, tc := range cases {
			t.Run(d.String()+"/"+tc.name, func(t *testing.T) {
				sim := utils.NewKittySim(d)
				sim.Consume(t, tc.name, tc.stream)
				if got := sim.Shown(); slices.Equal(got, want) != tc.same {
					t.Fatalf("Shown() equal to the reference: %v, want %v\n got %q\nwant %q", !tc.same, tc.same, got, want)
				}
			})
		}
	}
}

func TestKittySimPlacingAnExistingPlacementIDMovesIt(t *testing.T) {
	for _, d := range kittysimDialects {
		t.Run(d.String(), func(t *testing.T) {
			sim := utils.NewKittySim(d)
			kittysimMountThree(t, sim)
			sim.Consume(t, "move", kittysimSync(kittysimPut(4, 6, "i=5,p=11,c=4,r=2,C=1,q=1")))
			if got := sim.PlacementCount(); got != 3 {
				t.Fatalf("PlacementCount() = %d after re-placing p=11, want 3", got)
			}
			if got := sim.PlacementsAt(ui.Rect{X: 2, Y: 3, W: 4, H: 2}); len(got) != 0 {
				t.Fatalf("p=11 is still shown where it was: %+v", kittysimShownOf(got))
			}
			if got := sim.PlacementsAt(ui.Rect{X: 4, Y: 6, W: 4, H: 2}); len(got) != 1 || got[0].PlacementID != 11 {
				t.Fatalf("p=11 is not shown where it was re-placed: %+v", kittysimShownOf(sim.Placements()))
			}
		})
	}
}

func TestKittySimPlacementIDsBelongToTheirImage(t *testing.T) {
	for _, d := range kittysimDialects {
		t.Run(d.String(), func(t *testing.T) {
			sim := utils.NewKittySim(d)
			kittysimMountThree(t, sim)
			rect := ui.Rect{X: 20, Y: 1, W: 2, H: 1}
			image5 := kittysimShown{ImageID: 5, PlacementID: 13, Rect: rect, Src: utils.PixelRect{W: 16, H: 16}, ImageW: 16, ImageH: 16}
			image6 := kittysimShown{ImageID: 6, PlacementID: 13, Rect: rect, Src: utils.PixelRect{W: 8, H: 8}, ImageW: 8, ImageH: 8}

			sim.Consume(t, "same id, other image", kittysimPut(20, 1, "i=5,p=13,c=2,r=1,C=1,q=1"))
			if got, want := kittysimShownOf(sim.PlacementsAt(rect)), []kittysimShown{image6, image5}; !slices.Equal(got, want) {
				t.Fatalf("after placing image 5 as p=13 over image 6's p=13, the rect shows %+v, want both: %+v", got, want)
			}
			sim.Consume(t, "delete the other image's", kittysimAPC("a=d,d=i,i=6,p=13,q=2"))
			if got, want := kittysimShownOf(sim.PlacementsAt(rect)), []kittysimShown{image5}; !slices.Equal(got, want) {
				t.Fatalf("after deleting image 6's p=13, the rect shows %+v, want %+v", got, want)
			}
		})
	}
}

func TestKittySimDeletesPlacementsAndFreesImagesBySelector(t *testing.T) {
	img := kittysimPixels(8, 16, 9, 9, 9)
	twoPlacements := kittysimPut(0, 0, "i=1,p=1,c=1,r=1,C=1,q=2") + kittysimPut(5, 0, "i=1,p=2,c=1,r=1,C=1,q=2")
	cases := []struct {
		dialect    utils.KittyDialect
		name       string
		placements string
		delete     string
		wantPIDs   []int64
		wantStored int
		deleteAll  bool
	}{
		{utils.KittyDialectKitty, "d=i removes the image's placements and keeps its data", twoPlacements, "a=d,d=i,i=1,q=2", nil, 1, false},
		{utils.KittyDialectKitty, "d=I frees the image with its last placement", twoPlacements, "a=d,d=I,i=1,q=2", nil, 0, false},
		{utils.KittyDialectKitty, "d=I of one placement keeps an image another placement shows", twoPlacements, "a=d,d=I,i=1,p=1,q=2", []int64{2}, 1, false},
		{utils.KittyDialectKitty, "d=a removes every placement and keeps the data", twoPlacements, "a=d,d=a,q=2", nil, 1, true},
		{utils.KittyDialectKitty, "a=d without d= means d=a", twoPlacements, "a=d,q=2", nil, 1, true},
		{utils.KittyDialectKitty, "d=A frees the images whose placements it removed", twoPlacements, "a=d,d=A,q=2", nil, 0, true},
		{utils.KittyDialectKitty, "d=A keeps an image that had no placement", "", "a=d,d=A,q=2", nil, 1, true},
		{utils.KittyDialectKonsole, "d=I removes the placements and keeps the data", twoPlacements, "a=d,d=I,i=1,q=2", nil, 1, false},
		{utils.KittyDialectKonsole, "d=I of one placement keeps the other", twoPlacements, "a=d,d=I,i=1,p=1,q=2", []int64{2}, 1, false},
		{utils.KittyDialectKonsole, "d=A removes every placement and keeps the data", twoPlacements, "a=d,d=A,q=2", nil, 1, true},
	}
	for _, tc := range cases {
		t.Run(tc.dialect.String()+"/"+tc.name, func(t *testing.T) {
			sim := utils.NewKittySim(tc.dialect)
			sim.Consume(t, "mount", kittysimTransmit(img, 1, false)+tc.placements)
			sim.Consume(t, "delete", kittysimAPC(tc.delete))

			var pids []int64
			for _, p := range sim.Placements() {
				pids = append(pids, p.PlacementID)
			}
			if !slices.Equal(pids, tc.wantPIDs) {
				t.Fatalf("placements left: %v, want %v", pids, tc.wantPIDs)
			}
			if got := sim.StoredImages(); got != tc.wantStored {
				t.Fatalf("StoredImages() = %d, want %d", got, tc.wantStored)
			}
			wantAlls := 0
			if tc.deleteAll {
				wantAlls = 1
			}
			if sim.Stats.Deletes != 1 || sim.Stats.DeleteAlls != wantAlls {
				t.Fatalf("Deletes = %d, DeleteAlls = %d, want 1 and %d", sim.Stats.Deletes, sim.Stats.DeleteAlls, wantAlls)
			}
		})
	}
}

func TestKittySimKonsoleDropsUnaddressedPlacementsHiddenByLaterOnes(t *testing.T) {
	img := kittysimPixels(8, 16, 9, 9, 9)
	shown := func(pid int64, r ui.Rect, z int32) kittysimShown {
		return kittysimShown{ImageID: 1, PlacementID: pid, Rect: r, ZIndex: z, Src: utils.PixelRect{W: 8, H: 16}, ImageW: 8, ImageH: 16}
	}
	small, large := ui.Rect{W: 2, H: 1}, ui.Rect{W: 4, H: 2}
	cases := []struct {
		name   string
		stream string
		want   []kittysimShown
	}{
		{"covered by a later unaddressed placement",
			kittysimPut(0, 0, "i=1,c=2,r=1,C=1,q=2") + kittysimPut(0, 0, "i=1,c=4,r=2,z=1,C=1,q=2"),
			[]kittysimShown{shown(-1, large, 1)}},
		{"partly covered by a later unaddressed placement",
			kittysimPut(0, 0, "i=1,c=2,r=1,C=1,q=2") + kittysimPut(1, 0, "i=1,c=4,r=2,z=1,C=1,q=2"),
			[]kittysimShown{shown(-1, small, 0), shown(-1, ui.Rect{X: 1, W: 4, H: 2}, 1)}},
		{"covered by a later addressed placement",
			kittysimPut(0, 0, "i=1,c=2,r=1,C=1,q=2") + kittysimPut(0, 0, "i=1,p=8,c=4,r=2,z=1,C=1,q=2"),
			[]kittysimShown{shown(-1, small, 0), shown(8, large, 1)}},
		{"an addressed placement covered by a later unaddressed one",
			kittysimPut(0, 0, "i=1,p=7,c=2,r=1,C=1,q=2") + kittysimPut(0, 0, "i=1,c=4,r=2,z=1,C=1,q=2"),
			[]kittysimShown{shown(7, small, 0), shown(-1, large, 1)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sim := utils.NewKittySim(utils.KittyDialectKonsole)
			sim.Consume(t, "cover", kittysimTransmit(img, 1, false)+tc.stream)
			kittysimExpectShown(t, sim, tc.want)
		})
	}
}

func TestKittySimKittyKeepsUnaddressedPlacementsHiddenByLaterOnes(t *testing.T) {
	sim := utils.NewKittySim(utils.KittyDialectKitty)
	sim.Consume(t, "cover", kittysimTransmit(kittysimPixels(8, 16, 9, 9, 9), 1, false)+
		kittysimPut(0, 0, "i=1,c=2,r=1,C=1,q=2")+
		kittysimPut(0, 0, "i=1,c=4,r=2,z=1,C=1,q=2"))
	full := utils.PixelRect{W: 8, H: 16}
	kittysimExpectShown(t, sim, []kittysimShown{
		{ImageID: 1, Rect: ui.Rect{W: 2, H: 1}, Src: full, ImageW: 8, ImageH: 16},
		{ImageID: 1, Rect: ui.Rect{W: 4, H: 2}, ZIndex: 1, Src: full, ImageW: 8, ImageH: 16},
	})
}

func TestKittySimRetransmittingAnImageIDReplacesItsPixels(t *testing.T) {
	before := kittysimPixels(8, 16, 9, 9, 9)
	after := kittysimPixels(8, 16, 77, 77, 77)
	mount := kittysimTransmit(before, 1, false) + kittysimPut(0, 0, "i=1,p=1,c=1,r=1,C=1,q=2")

	t.Run("kitty drops the old image's placements", func(t *testing.T) {
		sim := utils.NewKittySim(utils.KittyDialectKitty)
		sim.Consume(t, "mount", mount)
		sim.Consume(t, "retransmit", kittysimTransmit(after, 1, false))
		if got := sim.PlacementCount(); got != 0 {
			t.Fatalf("PlacementCount() = %d after retransmitting the image, want 0", got)
		}
		if got := sim.StoredImages(); got != 1 {
			t.Fatalf("StoredImages() = %d, want 1", got)
		}
	})
	t.Run("konsole keeps showing the old pixels in live placements", func(t *testing.T) {
		sim := utils.NewKittySim(utils.KittyDialectKonsole)
		sim.Consume(t, "mount", mount)
		sim.Consume(t, "retransmit", kittysimTransmit(after, 1, false))
		sim.Consume(t, "place again", kittysimPut(2, 0, "i=1,p=2,c=1,r=1,C=1,q=2"))
		pls := sim.Placements()
		if len(pls) != 2 {
			t.Fatalf("placements = %+v, want the live one and the new one", kittysimShownOf(pls))
		}
		if !bytes.Equal(pls[0].Pixels().Pix, before.Pix) {
			t.Fatal("the placement made before the retransmit changed its pixels")
		}
		if !bytes.Equal(pls[1].Pixels().Pix, after.Pix) {
			t.Fatal("the placement made after the retransmit does not show the new pixels")
		}
	})
}

func TestKittySimReassemblesAChunkedTransmitAndDisplay(t *testing.T) {
	big := ui.NewPixelBuffer(40, 40)
	for i := range big.Pix {
		big.Pix[i] = uint8(i*31 + i/7)
	}
	stream := kittysimCursorTo(3, 2) + kittysimChunked("a=T,f=32,s=40,v=40,i=9,C=1,q=2", big.Pix)
	if n := strings.Count(stream, "\x1b_G"); n != 3 {
		t.Fatalf("the 6400 byte upload went out in %d chunks, want 3", n)
	}
	for _, d := range kittysimDialects {
		t.Run(d.String(), func(t *testing.T) {
			sim := utils.NewKittySim(d)
			sim.CellWidthPx, sim.CellHeightPx = 10, 20
			sim.Consume(t, "transmit and display", stream)

			pid := int64(0)
			if d == utils.KittyDialectKonsole {
				pid = -1
			}
			kittysimExpectShown(t, sim, []kittysimShown{
				{ImageID: 9, PlacementID: pid, Rect: ui.Rect{X: 3, Y: 2, W: 4, H: 2}, Src: utils.PixelRect{W: 40, H: 40}, ImageW: 40, ImageH: 40},
			})
			if !bytes.Equal(sim.Placements()[0].Pixels().Pix, big.Pix) {
				t.Fatal("the image shown differs from the chunks' concatenated payload")
			}
			if sim.Stats.Uploads != 1 || sim.Stats.Puts != 1 {
				t.Fatalf("Uploads = %d, Puts = %d, want 1 and 1", sim.Stats.Uploads, sim.Stats.Puts)
			}
		})
	}
}

func TestKittySimPlacesImagesAtTheCursor(t *testing.T) {
	img := kittysimPixels(8, 16, 1, 1, 1)
	cases := []struct {
		name   string
		before string
		x, y   int
	}{
		{"cursor position", kittysimCursorTo(3, 2), 3, 2},
		{"cursor position without parameters", "abc\x1b[H", 0, 0},
		{"horizontal and vertical position", "\x1b[5;7f", 6, 4},
		{"printed text", "text", 4, 0},
		{"wide characters", "a世", 3, 0},
		{"carriage return and line feed", "text\r\nmore", 4, 1},
		{"control characters", "\a\x7f", 0, 0},
		{"OSC, DCS and ESC 7 do not move the cursor",
			"\x1b]8;;https://x.dev\x1b\\link\x1b]8;;\x1b\\\x1b]2;title\a\x1bP0;1;0q\"1;1;1;1#0;2;0;0;0#0~\x1b\\\x1b7", 4, 0},
		{"a placement without C=1 moves the cursor past it", kittysimAPC("a=p,i=1,p=2,c=3,r=1,q=2"), 3, 0},
		{"a placement with C=1 leaves the cursor", kittysimAPC("a=p,i=1,p=2,c=3,r=1,C=1,q=2"), 0, 0},
	}
	for _, d := range kittysimDialects {
		for _, tc := range cases {
			t.Run(d.String()+"/"+tc.name, func(t *testing.T) {
				sim := utils.NewKittySim(d)
				sim.Consume(t, "place", kittysimTransmit(img, 1, false)+tc.before+kittysimAPC("a=p,i=1,p=1,c=1,r=1,C=1,q=2"))
				want := ui.Rect{X: tc.x, Y: tc.y, W: 1, H: 1}
				for _, p := range sim.Placements() {
					if p.PlacementID == 1 {
						if p.Rect != want {
							t.Fatalf("placed at %+v after %q, want %+v", p.Rect, tc.before, want)
						}
						return
					}
				}
				t.Fatalf("placement p=1 is missing: %+v", kittysimShownOf(sim.Placements()))
			})
		}
	}
}

func TestKittySimSizesPlacementsFromColumnsAndRows(t *testing.T) {
	img := kittysimPixels(32, 32, 1, 2, 3)
	cases := []struct {
		dialect utils.KittyDialect
		keys    string
		want    ui.Rect
	}{
		{utils.KittyDialectKonsole, "c=8,r=1", ui.Rect{W: 8, H: 1}},
		{utils.KittyDialectKonsole, "c=8", ui.Rect{W: 4, H: 2}},
		{utils.KittyDialectKonsole, "r=1", ui.Rect{W: 4, H: 2}},
		{utils.KittyDialectKitty, "c=8,r=1", ui.Rect{W: 8, H: 1}},
		{utils.KittyDialectKitty, "c=8", ui.Rect{W: 8, H: 4}},
		{utils.KittyDialectKitty, "r=1", ui.Rect{W: 2, H: 1}},
		{utils.KittyDialectKitty, "z=0", ui.Rect{W: 4, H: 2}},
	}
	for _, tc := range cases {
		t.Run(tc.dialect.String()+"/"+tc.keys, func(t *testing.T) {
			sim := utils.NewKittySim(tc.dialect)
			sim.Consume(t, tc.keys, kittysimTransmit(img, 3, false)+kittysimPut(0, 0, "i=3,p=1,"+tc.keys+",C=1,q=1"))
			if got := sim.Placements(); len(got) != 1 || got[0].Rect != tc.want {
				t.Fatalf("a 32x32 image placed with %s covers %+v, want %+v", tc.keys, kittysimShownOf(got), tc.want)
			}
		})
	}
}

func TestKittySimExpandsRGBUploadsToOpaquePixels(t *testing.T) {
	rgb := base64.StdEncoding.EncodeToString([]byte{1, 2, 3, 4, 5, 6})
	for _, d := range kittysimDialects {
		t.Run(d.String(), func(t *testing.T) {
			sim := utils.NewKittySim(d)
			sim.Consume(t, "rgb", kittysimAPC("a=t,f=24,s=2,v=1,i=10,q=2;"+rgb)+kittysimPut(0, 8, "i=10,p=3,c=1,r=1,C=1,q=2"))
			got := sim.PlacementsAt(ui.Rect{X: 0, Y: 8, W: 1, H: 1})
			if len(got) != 1 {
				t.Fatalf("the RGB image is not shown: %+v", kittysimShownOf(sim.Placements()))
			}
			if px := got[0].Pixels().Pix; !bytes.Equal(px, []byte{1, 2, 3, 255, 4, 5, 6, 255}) {
				t.Fatalf("RGB pixels 1,2,3 4,5,6 are shown as RGBA %v", px)
			}
		})
	}
}

func TestKittySimTreatsAControlWithoutActionAsATransmit(t *testing.T) {
	sim := utils.NewKittySim(utils.KittyDialectKitty)
	sim.Consume(t, "default action", kittysimAPC("f=32,s=2,v=2,i=3,q=2;"+base64.StdEncoding.EncodeToString(make([]byte, 16))))
	if sim.StoredImages() != 1 || sim.Stats.Uploads != 1 || sim.PlacementCount() != 0 {
		t.Fatalf("StoredImages() = %d, Uploads = %d, PlacementCount() = %d, want 1, 1, 0",
			sim.StoredImages(), sim.Stats.Uploads, sim.PlacementCount())
	}
}

func TestKittySimCropWithoutWidthAndHeightRunsToTheImageEdge(t *testing.T) {
	sim := utils.NewKittySim(utils.KittyDialectKitty)
	sim.Consume(t, "crop", kittysimTransmit(kittysimPixels(2, 2, 1, 1, 1), 3, false)+kittysimPut(1, 1, "i=3,p=1,x=1,y=1,c=1,r=1,C=1"))
	if pl := sim.Placements(); len(pl) != 1 || pl[0].Src != (utils.PixelRect{X: 1, Y: 1, W: 1, H: 1}) {
		t.Fatalf("an x=1,y=1 crop of a 2x2 image shows %+v, want the 1x1 corner at 1,1", kittysimShownOf(pl))
	}
}

func TestKittySimAnswersAQueryWithoutStoringTheImage(t *testing.T) {
	for _, d := range kittysimDialects {
		t.Run(d.String(), func(t *testing.T) {
			sim := utils.NewKittySim(d)
			sim.Consume(t, "query", kittysimAPC("a=q,i=31,s=1,v=1,t=d,f=24;AAAA"))
			if got := sim.TakeReplies(); got != "\x1b_Gi=31;OK\x1b\\" {
				t.Fatalf("TakeReplies() = %q, want the OK reply for i=31", got)
			}
			if got := sim.TakeReplies(); got != "" {
				t.Fatalf("a second TakeReplies() = %q, want the queue emptied", got)
			}
			if sim.StoredImages() != 0 || sim.Stats.Uploads != 0 {
				t.Fatalf("the query stored %d images (%d uploads), want none", sim.StoredImages(), sim.Stats.Uploads)
			}
		})
	}
}

func TestKittySimAcknowledgesAnUploadAtQuietLevelZero(t *testing.T) {
	img := kittysimPixels(8, 16, 5, 5, 5)
	for _, d := range kittysimDialects {
		t.Run(d.String(), func(t *testing.T) {
			sim := utils.NewKittySim(d)
			sim.Consume(t, "upload", kittysimChunked("a=t,f=32,s=8,v=16,i=7", img.Pix))
			if got, want := kittysimParseReplies(t, sim.TakeReplies()), []kittysimReply{{ImageID: 7, Message: "OK"}}; !slices.Equal(got, want) {
				t.Fatalf("replies = %+v, want %+v", got, want)
			}
		})
	}
}

func TestKittySimRepliesToPlacementsFollowTheQuietLevel(t *testing.T) {
	img := kittysimPixels(8, 16, 5, 5, 5)
	cases := []struct {
		name  string
		keys  string
		reply string
	}{
		{"q=0 acknowledges a placement", "i=7,p=3", "OK"},
		{"q=0 reports a failed placement", "i=99,p=5", "ENOENT"},
		{"q=1 stays silent on success", "i=7,p=3,q=1", ""},
		{"q=1 reports a failed placement", "i=99,p=5,q=1", "ENOENT"},
		{"q=2 stays silent on success", "i=7,p=3,q=2", ""},
		{"q=2 silences a failed placement", "i=99,p=5,q=2", ""},
	}
	for _, d := range kittysimDialects {
		for _, tc := range cases {
			t.Run(d.String()+"/"+tc.name, func(t *testing.T) {
				sim := utils.NewKittySim(d)
				sim.Consume(t, "upload", kittysimTransmit(img, 7, false))
				sim.Feed(kittysimPut(0, 0, tc.keys+",c=1,r=1,C=1"))
				replies := kittysimParseReplies(t, sim.TakeReplies())
				if tc.reply == "" {
					if len(replies) != 0 {
						t.Fatalf("replies = %+v, want none", replies)
					}
					return
				}
				id := uint32(7)
				if strings.HasPrefix(tc.keys, "i=99") {
					id = 99
				}
				if len(replies) != 1 || replies[0].ImageID != id || !strings.HasPrefix(replies[0].Message, tc.reply) {
					t.Fatalf("replies = %+v, want one %s reply for image %d", replies, tc.reply, id)
				}
			})
		}
	}
}

func TestKittySimErrorRepliesUseEachTerminalsWording(t *testing.T) {
	cases := []struct {
		dialect utils.KittyDialect
		want    kittysimReply
	}{
		{utils.KittyDialectKitty, kittysimReply{ImageID: 99, PlacementID: 5, Message: "ENOENT:Put command refers to non-existent image with id: 99 and number: 0"}},
		{utils.KittyDialectKonsole, kittysimReply{ImageID: 99, Message: "ENOENT:No such image"}},
	}
	for _, tc := range cases {
		t.Run(tc.dialect.String(), func(t *testing.T) {
			sim := utils.NewKittySim(tc.dialect)
			sim.Consume(t, "missing image", kittysimPut(4, 0, "i=99,p=5,c=1,r=1,C=1,q=1"))
			if got := kittysimParseReplies(t, sim.TakeReplies()); !slices.Equal(got, []kittysimReply{tc.want}) {
				t.Fatalf("replies = %+v, want %+v", got, tc.want)
			}
			if sim.Stats.FailedPuts != 1 || sim.Stats.ErrorReplies != 1 || sim.PlacementCount() != 0 {
				t.Fatalf("FailedPuts = %d, ErrorReplies = %d, PlacementCount() = %d, want 1, 1, 0",
					sim.Stats.FailedPuts, sim.Stats.ErrorReplies, sim.PlacementCount())
			}
		})
	}
}

func TestKittySimAlternateScreenImageStore(t *testing.T) {
	img := kittysimPixels(8, 16, 5, 5, 5)
	cases := []struct {
		dialect     utils.KittyDialect
		name        string
		imagesOnAlt int
		mainOnAlt   []kittysimReply
	}{
		{utils.KittyDialectKitty, "the alternate screen has its own", 0,
			[]kittysimReply{{ImageID: 1, PlacementID: 2, Message: "ENOENT:Put command refers to non-existent image with id: 1 and number: 0"}}},
		{utils.KittyDialectKonsole, "both screens share one", 1, nil},
	}
	for _, tc := range cases {
		t.Run(tc.dialect.String()+"/"+tc.name, func(t *testing.T) {
			sim := utils.NewKittySim(tc.dialect)
			sim.Consume(t, "main", kittysimTransmit(img, 1, false)+kittysimPut(0, 0, "i=1,p=1,c=1,r=1,C=1,q=1"))

			sim.Consume(t, "enter alt", "\x1b[?1049h")
			if !sim.AltScreen() || sim.PlacementCount() != 0 || sim.StoredImages() != tc.imagesOnAlt {
				t.Fatalf("on the alternate screen: AltScreen() = %v, %d placements, %d images, want true, 0, %d",
					sim.AltScreen(), sim.PlacementCount(), sim.StoredImages(), tc.imagesOnAlt)
			}
			sim.Consume(t, "place the main screen's image", kittysimPut(2, 0, "i=1,p=2,c=1,r=1,C=1,q=1"))
			if got := kittysimParseReplies(t, sim.TakeReplies()); !slices.Equal(got, tc.mainOnAlt) {
				t.Fatalf("placing the main screen's image on the alternate screen replied %+v, want %+v", got, tc.mainOnAlt)
			}

			sim.Consume(t, "leave alt", "\x1b[?1049l")
			if pls := sim.Placements(); sim.AltScreen() || len(pls) != 1 || pls[0].ImageID != 1 || pls[0].PlacementID != 1 {
				t.Fatalf("back on the main screen: AltScreen() = %v, placements %+v, want false and image 1's p=1",
					sim.AltScreen(), kittysimShownOf(pls))
			}
		})
	}
}

func TestKittySimReenteringTheAlternateScreenDropsItsPlacements(t *testing.T) {
	img := kittysimPixels(8, 16, 5, 5, 5)
	cases := []struct {
		dialect    utils.KittyDialect
		name       string
		wantImages int
		placeAgain []kittysimReply
	}{
		{utils.KittyDialectKitty, "and frees its images", 0,
			[]kittysimReply{{ImageID: 2, PlacementID: 1, Message: "ENOENT:Put command refers to non-existent image with id: 2 and number: 0"}}},
		{utils.KittyDialectKonsole, "and keeps its images", 1, nil},
	}
	for _, tc := range cases {
		t.Run(tc.dialect.String()+"/"+tc.name, func(t *testing.T) {
			sim := utils.NewKittySim(tc.dialect)
			sim.Consume(t, "alt content", "\x1b[?1049h"+kittysimTransmit(img, 2, false)+kittysimPut(0, 0, "i=2,p=1,c=1,r=1,C=1,q=1"))
			sim.Consume(t, "suspend and resume", "\x1b[?1049l\x1b[?1049h")
			if sim.PlacementCount() != 0 || sim.StoredImages() != tc.wantImages {
				t.Fatalf("the re-entered alternate screen has %d placements and %d images, want 0 and %d",
					sim.PlacementCount(), sim.StoredImages(), tc.wantImages)
			}
			sim.Consume(t, "place again", kittysimPut(0, 0, "i=2,p=1,c=1,r=1,C=1,q=1"))
			if got := kittysimParseReplies(t, sim.TakeReplies()); !slices.Equal(got, tc.placeAgain) {
				t.Fatalf("placing the image again replied %+v, want %+v", got, tc.placeAgain)
			}
		})
	}
}

func TestKittySimSwitchingToTheScreenAlreadyShown(t *testing.T) {
	img := kittysimPixels(8, 16, 5, 5, 5)
	cases := []struct {
		dialect        utils.KittyDialect
		name           string
		alt            bool
		switchTo       string
		wantPlacements int
	}{
		{utils.KittyDialectKitty, "1049h on the alternate screen changes nothing", true, "\x1b[?1049h", 1},
		{utils.KittyDialectKonsole, "1049h on the alternate screen clears its placements", true, "\x1b[?1049h", 0},
		{utils.KittyDialectKitty, "1049l on the main screen changes nothing", false, "\x1b[?1049l", 1},
		{utils.KittyDialectKonsole, "1049l on the main screen changes nothing", false, "\x1b[?1049l", 1},
	}
	for _, tc := range cases {
		t.Run(tc.dialect.String()+"/"+tc.name, func(t *testing.T) {
			sim := utils.NewKittySim(tc.dialect)
			if tc.alt {
				sim.Consume(t, "enter alt", "\x1b[?1049h")
			}
			sim.Consume(t, "mount", kittysimTransmit(img, 2, false)+kittysimPut(0, 0, "i=2,p=1,c=1,r=1,C=1,q=1"))
			sim.Consume(t, "switch again", tc.switchTo)
			if sim.AltScreen() != tc.alt || sim.PlacementCount() != tc.wantPlacements || sim.StoredImages() != 1 {
				t.Fatalf("AltScreen() = %v with %d placements and %d images, want %v, %d, 1",
					sim.AltScreen(), sim.PlacementCount(), sim.StoredImages(), tc.alt, tc.wantPlacements)
			}
		})
	}
}

func TestKittySimErasingTheDisplayDropsPlacementsAndImages(t *testing.T) {
	img := kittysimPixels(8, 16, 5, 5, 5)
	cases := []struct {
		dialect        utils.KittyDialect
		alt            bool
		ed             int
		wantPlacements int
		wantImages     int
	}{
		{utils.KittyDialectKitty, false, 2, 0, 0},
		{utils.KittyDialectKitty, false, 3, 0, 0},
		{utils.KittyDialectKitty, true, 2, 0, 0},
		{utils.KittyDialectKitty, true, 3, 0, 0},
		{utils.KittyDialectKonsole, false, 2, 0, 1},
		{utils.KittyDialectKonsole, true, 2, 0, 1},
		{utils.KittyDialectKonsole, false, 3, 0, 0},
		{utils.KittyDialectKonsole, true, 3, 1, 0},
	}
	for _, tc := range cases {
		screen := "main screen"
		if tc.alt {
			screen = "alternate screen"
		}
		t.Run(fmt.Sprintf("%s/ED %d on the %s", tc.dialect, tc.ed, screen), func(t *testing.T) {
			sim := utils.NewKittySim(tc.dialect)
			if tc.alt {
				sim.Consume(t, "enter alt", "\x1b[?1049h")
			}
			sim.Consume(t, "mount", kittysimTransmit(img, 1, false)+kittysimPut(0, 0, "i=1,p=1,c=1,r=1,C=1,q=1"))
			sim.Consume(t, "erase", fmt.Sprintf("\x1b[%dJ", tc.ed))
			if sim.PlacementCount() != tc.wantPlacements || sim.StoredImages() != tc.wantImages {
				t.Fatalf("%d placements and %d images left, want %d and %d",
					sim.PlacementCount(), sim.StoredImages(), tc.wantPlacements, tc.wantImages)
			}
		})
	}
}

func TestKittySimKonsoleClearingHistoryOnTheAlternateScreenDropsTheMainScreensImages(t *testing.T) {
	img := kittysimPixels(8, 16, 5, 5, 5)
	sim := utils.NewKittySim(utils.KittyDialectKonsole)
	sim.Consume(t, "main", kittysimTransmit(img, 1, false)+kittysimPut(0, 0, "i=1,p=1,c=1,r=1,C=1,q=1"))
	sim.Consume(t, "alt", "\x1b[?1049h"+kittysimTransmit(img, 2, false)+kittysimPut(0, 0, "i=2,p=1,c=1,r=1,C=1,q=1"))
	sim.Consume(t, "clear history", "\x1b[3J")
	sim.Consume(t, "leave alt", "\x1b[?1049l")
	if got := sim.PlacementCount(); got != 0 {
		t.Fatalf("the main screen still shows %d placements", got)
	}
	sim.Consume(t, "stale put", kittysimPut(0, 0, "i=1,p=1,c=1,r=1,C=1,q=1"))
	want := []kittysimReply{{ImageID: 1, Message: "ENOENT:No such image"}}
	if got := kittysimParseReplies(t, sim.TakeReplies()); !slices.Equal(got, want) {
		t.Fatalf("placing the cleared image replied %+v, want %+v", got, want)
	}
}

func TestKittySimKittyRejectsImagesOverTenThousandPixels(t *testing.T) {
	tall := ui.NewPixelBuffer(4, 10001)
	sim := utils.NewKittySim(utils.KittyDialectKitty)
	sim.Consume(t, "oversize", kittysimTransmit(tall, 9, true)+kittysimPut(0, 0, "i=9,p=1,c=1,r=1,C=1,q=1"))

	replies := kittysimParseReplies(t, sim.TakeReplies())
	if len(replies) != 2 || replies[0].Message != "EINVAL:Image too large, width or height greater than 10000" ||
		!strings.HasPrefix(replies[1].Message, "ENOENT:") {
		t.Fatalf("replies = %+v, want EINVAL for the upload and then ENOENT for the placement", replies)
	}
	if sim.StoredImages() != 0 || sim.PlacementCount() != 0 {
		t.Fatalf("the rejected image left %d images and %d placements", sim.StoredImages(), sim.PlacementCount())
	}
	if sim.Stats.RejectedUploads != 1 || sim.Stats.FailedPuts != 1 || sim.Stats.Uploads != 0 {
		t.Fatalf("RejectedUploads = %d, FailedPuts = %d, Uploads = %d, want 1, 1, 0",
			sim.Stats.RejectedUploads, sim.Stats.FailedPuts, sim.Stats.Uploads)
	}
}

func TestKittySimFlagsAnOversizeUploadWhoseRejectionIsSilenced(t *testing.T) {
	sim := utils.NewKittySim(utils.KittyDialectKitty)
	sim.Feed(kittysimChunked("a=t,f=32,s=4,v=10001,i=9,q=2", make([]byte, 4*10001*4)))
	if err := sim.Err(); err == nil || !strings.Contains(err.Error(), "exceeds the terminal's 10000 px limit and q=2 hides the rejection") {
		t.Fatalf("Err() = %v, want the silenced rejection flagged", err)
	}
}

func TestKittySimKonsoleHasNoDimensionLimit(t *testing.T) {
	sim := utils.NewKittySim(utils.KittyDialectKonsole)
	sim.Consume(t, "oversize", kittysimTransmit(ui.NewPixelBuffer(4, 10001), 9, true)+kittysimPut(0, 0, "i=9,p=1,c=1,r=1,C=1,q=1"))
	if sim.StoredImages() != 1 || sim.PlacementCount() != 1 {
		t.Fatalf("a 4x10001 image left %d images and %d placements, want 1 and 1", sim.StoredImages(), sim.PlacementCount())
	}
	if got := sim.TakeReplies(); got != "" {
		t.Fatalf("replies = %q, want none", got)
	}
}

func TestKittySimFlagsAPlacementDeletedAndRecreatedInOneFrame(t *testing.T) {
	img := kittysimPixels(8, 16, 1, 1, 1)
	mount := kittysimSync(kittysimTransmit(img, 1, false) + kittysimPut(0, 0, "i=1,p=4,c=1,r=1,C=1,q=1"))
	const gap = "placement p=4 was deleted and re-created inside one frame"
	cases := []struct {
		name           string
		frames         []string
		kitty, konsole string
	}{
		{"re-placing the id moves it",
			[]string{kittysimSync(kittysimPut(2, 0, "i=1,p=4,c=1,r=1,C=1,q=1"))}, "", ""},
		{"deleting and re-creating the id in one frame",
			[]string{kittysimSync(kittysimAPC("a=d,d=i,i=1,p=4,q=2") + kittysimPut(2, 0, "i=1,p=4,c=1,r=1,C=1,q=1"))}, gap, gap},
		{"deleting and re-creating the id in separate frames",
			[]string{kittysimAPC("a=d,d=i,i=1,p=4,q=2"), kittysimPut(0, 0, "i=1,p=4,c=1,r=1,C=1,q=1")}, "", ""},
		{"retransmitting the image and re-placing it in one frame",
			[]string{kittysimTransmit(img, 1, false) + kittysimPut(0, 0, "i=1,p=4,c=1,r=1,C=1,q=1")}, gap, ""},
	}
	for _, d := range kittysimDialects {
		for _, tc := range cases {
			t.Run(d.String()+"/"+tc.name, func(t *testing.T) {
				sim := utils.NewKittySim(d)
				sim.Consume(t, "mount", mount)
				for _, f := range tc.frames {
					sim.Feed(f)
				}
				want := tc.kitty
				if d == utils.KittyDialectKonsole {
					want = tc.konsole
				}
				kittysimExpectViolation(t, sim, want)
			})
		}
	}
}

func TestKittySimFlagsAnImageRecreatedWhereItWasMovedAwayFrom(t *testing.T) {
	img := kittysimPixels(8, 16, 1, 1, 1)
	other := kittysimPixels(8, 16, 9, 9, 9)
	at := func(image, placement, x int) string {
		return kittysimPut(x, 0, fmt.Sprintf("i=%d,p=%d,c=1,r=1,C=1,q=1", image, placement))
	}
	mount := kittysimTransmit(img, 1, false) + kittysimTransmit(other, 2, false) + at(1, 4, 5) + at(1, 5, 6)
	const gap = "was moved away or deleted and then re-created there as p=77 inside one frame"
	cases := []struct {
		name   string
		frames []string
		want   string
	}{
		{"moving it away and placing it anew there", []string{at(1, 4, 9) + at(1, 77, 5)}, gap},
		{"deleting it and placing it anew there", []string{kittysimAPC("a=d,d=i,i=1,p=4,q=2") + at(1, 77, 5)}, gap},
		{"placing it anew before moving the old placement away", []string{at(1, 77, 5) + at(1, 4, 9)}, ""},
		{"showing a different image where it moved away from", []string{at(1, 4, 9) + at(2, 78, 5)}, ""},
		{"showing a crop of it where it moved away from",
			[]string{at(1, 4, 9) + kittysimPut(5, 0, "i=1,p=78,x=0,y=0,w=4,h=16,c=1,r=1,C=1,q=1")}, ""},
		{"shifting neighbouring placements by one column", []string{at(1, 4, 4) + at(1, 5, 5)}, ""},
		{"moving it away and placing it anew in separate frames", []string{at(1, 4, 9), at(1, 77, 5)}, ""},
	}
	for _, d := range kittysimDialects {
		for _, tc := range cases {
			t.Run(d.String()+"/"+tc.name, func(t *testing.T) {
				sim := utils.NewKittySim(d)
				sim.Consume(t, "mount", mount)
				for _, f := range tc.frames {
					sim.Feed(f)
				}
				kittysimExpectViolation(t, sim, tc.want)
			})
		}
	}
}

func TestKittySimCountsFrames(t *testing.T) {
	sim := utils.NewKittySim(utils.KittyDialectKitty)
	for range 3 {
		sim.Feed("text")
	}
	if got := sim.Stats.Frames; got != 3 {
		t.Fatalf("three unsynchronized writes counted as %d frames, want 3", got)
	}
	sim.Feed("\x1b[?2026hhalf a frame")
	sim.Feed(" and the rest\x1b[?2026l")
	if got := sim.Stats.Frames; got != 4 {
		t.Fatalf("a synchronized update split over two writes brought Frames to %d, want 4", got)
	}
}

func TestKittySimReportsProtocolViolations(t *testing.T) {
	raw16 := base64.StdEncoding.EncodeToString(make([]byte, 16))
	deflated := kittysimDeflate(make([]byte, 16))
	cases := []struct{ want, stream string }{
		{"unterminated APC", "\x1b_Ga=p,i=1"},
		{"malformed kitty control key", kittysimAPC("a=p,i")},
		{"unexpected kitty action", kittysimAPC("a=f,i=1")},
		{"a=p carried a payload", kittysimAPC("a=t,f=32,s=2,v=2,i=1,q=2;"+raw16) + kittysimAPC("a=p,i=1,p=1,c=1,r=1;AAAA")},
		{"does not store, and q=2 hides the error", kittysimAPC("a=p,i=42,p=1,c=1,r=1,q=2")},
		{"without an id", kittysimAPC("a=t,f=32,s=2,v=2,q=2;" + raw16)},
		{"unsupported pixel format", kittysimAPC("a=t,f=100,s=2,v=2,i=1;" + raw16)},
		{"unsupported transmission", kittysimAPC("a=t,t=f,f=32,s=2,v=2,i=1;" + raw16)},
		{"not a zlib stream", kittysimAPC("a=t,f=32,s=2,v=2,i=1,o=z;" + raw16)},
		{"zlib inflate failed", kittysimAPC("a=t,f=32,s=2,v=2,i=1,o=z;" + base64.StdEncoding.EncodeToString(deflated[:len(deflated)-4]))},
		{"unsupported compression", kittysimAPC("a=t,f=32,s=2,v=2,i=1,o=x;" + raw16)},
		{"payload is 16 bytes, want 36", kittysimAPC("a=t,f=32,s=3,v=3,i=1;" + raw16)},
		{"payload is 16 bytes, want 4", kittysimAPC("a=t,f=32,s=1,v=1,i=1,o=z;" + base64.StdEncoding.EncodeToString(deflated))},
		{"invalid base64 chunk", kittysimAPC("a=t,f=32,s=2,v=2,i=1;!!!!")},
		{"exceeds the 4096 byte limit", kittysimAPC("a=t,f=32,s=2,v=2,i=1;" + strings.Repeat("A", 4100))},
		{"not a multiple of 4", kittysimAPC("a=t,f=32,s=2,v=2,i=1,m=1;AAA") + kittysimAPC("m=0;A")},
		{"continuation chunk carried extra keys", kittysimAPC("a=t,f=32,s=2,v=2,i=1,m=1;AAAA") + kittysimAPC("m=0,i=1;AAAA")},
		{"unfinished multi-chunk", kittysimSync(kittysimAPC("a=t,f=32,s=2,v=2,i=1,m=1;AAAA"))},
		{"not a positive 31-bit integer", kittysimAPC("a=p,i=4294967295,p=1,c=1,r=1")},
		{"is not an integer", kittysimAPC("a=t,f=32,s=2,v=2,i=1;"+raw16) + kittysimAPC("a=p,i=1,p=1,c=x,r=1")},
		{"crops x=1 y=0 w=5 h=1 outside its 2x2 pixels", kittysimAPC("a=t,f=32,s=2,v=2,i=1;"+raw16) + kittysimAPC("a=p,i=1,p=1,x=1,y=0,w=5,h=1,c=1,r=1")},
		{"placement id p=", kittysimAPC("a=t,f=32,s=2,v=2,i=1;"+raw16) + kittysimAPC("a=p,i=1,p=-3,c=1,r=1")},
		{"delete by id without", kittysimAPC("a=d,d=i,q=2")},
		{"delete placement id p=", kittysimAPC("a=d,d=i,i=1,p=zz,q=2")},
		{"unsupported kitty delete", kittysimAPC("a=d,d=z,z=1")},
	}
	for _, d := range kittysimDialects {
		for _, tc := range cases {
			t.Run(d.String()+"/"+tc.want, func(t *testing.T) {
				sim := utils.NewKittySim(d)
				sim.Feed(tc.stream)
				kittysimExpectViolation(t, sim, tc.want)
			})
		}
	}
}

func TestKittySimIgnoresTruncatedEscapeSequences(t *testing.T) {
	for _, stream := range []string{"\x1b", "\x1b[12", "\x1b]2;unterminated", "\x1bP0;1q#0~"} {
		sim := utils.NewKittySim(utils.KittyDialectKitty)
		sim.Feed(stream)
		if err := sim.Err(); err != nil {
			t.Fatalf("Feed(%q) reported %v, want no violation", stream, err)
		}
	}
}

func TestKittySimRequireFailsTheTestWhileViolationsExist(t *testing.T) {
	sim := utils.NewKittySim(utils.KittyDialectKonsole)
	rec := &kittysimRecorder{}
	sim.Consume(rec, "clean", kittysimTransmit(kittysimPixels(8, 16, 1, 1, 1), 1, false))
	if len(rec.failures) != 0 {
		t.Fatalf("a clean stream failed the test: %q", rec.failures)
	}

	sim.Consume(rec, "broken", kittysimAPC("a=p,i=42,p=1,c=1,r=1,q=2"))
	if len(rec.failures) != 1 || !strings.Contains(rec.failures[0], "[konsole/broken]") || !strings.Contains(rec.failures[0], "image 42") {
		t.Fatalf("Consume of a violating stream failed the test with %q, want one failure naming the dialect, phase and violation", rec.failures)
	}
	sim.Require(rec, "later")
	if len(rec.failures) != 2 || !strings.Contains(rec.failures[1], "[konsole/later]") {
		t.Fatalf("a later Require failed the test with %q, want the earlier violation reported again", rec.failures)
	}
}

func TestKittySimCountsOnlySixelDCSAsImages(t *testing.T) {
	for _, tc := range []struct {
		name, stream string
		want         int
	}{
		{"sixel with parameters", "\x1bP0;1;0q\"1;1;2;2#0;2;0;0;0#0~~\x1b\\", 1},
		{"sixel without parameters", "\x1bPq#0~~\x1b\\", 1},
		{"two sixels around text", "\x1bPq~\x1b\\hello\x1bP9q~\x1b\\", 2},
		{"DECRQSS request", "\x1bP$qm\x1b\\", 0},
		{"XTGETTCAP query", "\x1bP+q544e\x1b\\", 0},
		{"XTGETTCAP reply", "\x1bP1+r544e=787465726d\x1b\\", 0},
		{"legacy synchronized update", "\x1bP=1s\x1b\\text\x1bP=2s\x1b\\", 0},
		{"tmux passthrough", "\x1bPtmux;\x1b\x1b]52;c;aGk=\a\x1b\\", 0},
		{"empty DCS", "\x1bP\x1b\\", 0},
		{"parameters only", "\x1bP0;1\x1b\\", 0},
		{"cut off in its parameters", "\x1bP0;1", 0},
		{"OSC is not DCS", "\x1b]0;q title\a", 0},
		{"query then sixel", "\x1bP+q544e\x1b\\\x1bP0;0;0q~\x1b\\", 1},
	} {
		sim := utils.NewKittySim(utils.KittyDialectKitty)
		sim.Feed(tc.stream)
		if got := sim.Stats.SixelImages; got != tc.want {
			t.Errorf("%s: SixelImages = %d, want %d", tc.name, got, tc.want)
		}
	}
}

var kittysimDialects = []utils.KittyDialect{utils.KittyDialectKitty, utils.KittyDialectKonsole}

// kittysimMountThree feeds sim one synchronized frame that uploads a 16x16 image as id 5
// (compressed) and an 8x8 image as id 6, then shows all of image 5 at (2,3), the right half of
// image 5 above everything else (z=3) at (10,3), and image 6 at (20,1). It returns the two images.
func kittysimMountThree(t *testing.T, sim *utils.KittySim) (red, blue *ui.PixelBuffer) {
	t.Helper()
	red = kittysimPixels(16, 16, 200, 0, 0)
	blue = kittysimPixels(8, 8, 0, 0, 200)
	sim.Consume(t, "mount", kittysimSync(
		kittysimTransmit(red, 5, true)+
			kittysimTransmit(blue, 6, false)+
			kittysimPut(2, 3, "i=5,p=11,c=4,r=2,C=1,q=1")+
			kittysimPut(10, 3, "i=5,p=12,x=8,y=0,w=8,h=16,c=2,r=2,z=3,C=1,q=1")+
			kittysimPut(20, 1, "i=6,p=13,c=2,r=1,C=1,q=1")))
	return red, blue
}

// kittysimPixels returns an opaque w x h image of one color whose green channel is replaced by
// the column, so that crops of it differ.
func kittysimPixels(w, h int, r, g, b uint8) *ui.PixelBuffer {
	pb := ui.NewPixelBuffer(w, h)
	pb.Clear(ui.RGB(r, g, b))
	for y := range h {
		for x := range w {
			pb.Pix[(y*w+x)*4+1] = uint8(x)
		}
	}
	return pb
}

func kittysimAPC(control string) string { return "\x1b_G" + control + "\x1b\\" }

func kittysimCursorTo(x, y int) string { return fmt.Sprintf("\x1b[%d;%dH", y+1, x+1) }

func kittysimSync(frame string) string { return "\x1b[?2026h" + frame + "\x1b[?2026l" }

// kittysimPut moves the cursor to (x, y) and places an image there (a=p) with the given keys.
func kittysimPut(x, y int, keys string) string {
	return kittysimCursorTo(x, y) + kittysimAPC("a=p,"+keys)
}

// kittysimTransmit uploads pb as RGBA image id (a=t) without showing it and, like an
// application, asks to hear only about failures (q=1).
func kittysimTransmit(pb *ui.PixelBuffer, id uint32, compress bool) string {
	control := fmt.Sprintf("a=t,f=32,s=%d,v=%d,i=%d", pb.Width, pb.Height, id)
	payload := pb.Pix
	if compress {
		control += ",o=z"
		payload = kittysimDeflate(pb.Pix)
	}
	return kittysimChunked(control+",q=1", payload)
}

// kittysimChunked sends payload base64 encoded in APC chunks of at most 4096 bytes. Only the first
// chunk carries the control keys; every chunk says whether more follow (m=1) or not (m=0).
func kittysimChunked(control string, payload []byte) string {
	b64 := base64.StdEncoding.EncodeToString(payload)
	var sb strings.Builder
	for first := true; first || b64 != ""; first = false {
		chunk := b64[:min(len(b64), 4096)]
		b64 = b64[len(chunk):]
		keys := "m=0"
		if b64 != "" {
			keys = "m=1"
		}
		if first {
			keys = control + "," + keys
		}
		sb.WriteString(kittysimAPC(keys + ";" + chunk))
	}
	return sb.String()
}

func kittysimDeflate(raw []byte) []byte {
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	if _, err := zw.Write(raw); err != nil {
		panic(err)
	}
	if err := zw.Close(); err != nil {
		panic(err)
	}
	return z.Bytes()
}

// kittysimShown is the comparable part of a utils.KittySimPlacement.
type kittysimShown struct {
	ImageID        uint32
	PlacementID    int64
	Rect           ui.Rect
	ZIndex         int32
	Src            utils.PixelRect
	ImageW, ImageH int
}

func kittysimShownOf(pls []utils.KittySimPlacement) []kittysimShown {
	out := make([]kittysimShown, len(pls))
	for i, p := range pls {
		out[i] = kittysimShown{p.ImageID, p.PlacementID, p.Rect, p.ZIndex, p.Src, p.ImageWidth, p.ImageHeight}
	}
	return out
}

func kittysimExpectShown(t *testing.T, sim *utils.KittySim, want []kittysimShown) {
	t.Helper()
	if got := kittysimShownOf(sim.Placements()); !slices.Equal(got, want) {
		t.Fatalf("placements shown, bottom-most first:\n got %+v\nwant %+v", got, want)
	}
}

// kittysimExpectViolation fails unless sim reported a violation containing want, or no violation
// at all when want is empty.
func kittysimExpectViolation(t *testing.T, sim *utils.KittySim, want string) {
	t.Helper()
	err := sim.Err()
	switch {
	case want == "" && err != nil:
		t.Fatalf("unexpected violation: %v", err)
	case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
		t.Fatalf("violations = %v, want one containing %q", err, want)
	}
}

// kittysimReply is a terminal's answer to a graphics command: ESC _ G i=<id>[,p=<id>];<message> ESC \.
type kittysimReply struct {
	ImageID     uint32
	PlacementID uint32
	Message     string
}

func kittysimParseReplies(t *testing.T, raw string) []kittysimReply {
	t.Helper()
	var out []kittysimReply
	for rest := raw; rest != ""; {
		body, after, ok := strings.Cut(strings.TrimPrefix(rest, "\x1b_G"), "\x1b\\")
		keys, msg, hasMsg := strings.Cut(body, ";")
		if !strings.HasPrefix(rest, "\x1b_G") || !ok || !hasMsg {
			t.Fatalf("%q is not a sequence of graphics replies", raw)
		}
		r := kittysimReply{Message: msg}
		for _, kv := range strings.Split(keys, ",") {
			k, v, _ := strings.Cut(kv, "=")
			n, err := strconv.ParseUint(v, 10, 32)
			switch {
			case err != nil:
				t.Fatalf("reply %q: key %q is not a number", body, kv)
			case k == "i":
				r.ImageID = uint32(n)
			case k == "p":
				r.PlacementID = uint32(n)
			default:
				t.Fatalf("reply %q has unexpected key %q", body, k)
			}
		}
		out = append(out, r)
		rest = after
	}
	return out
}

// kittysimRecorder is a utils.TB that records failures instead of ending the test.
type kittysimRecorder struct{ failures []string }

func (r *kittysimRecorder) Helper() {}

func (r *kittysimRecorder) Fatalf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}

func (r *kittysimRecorder) Cleanup(func()) {}
