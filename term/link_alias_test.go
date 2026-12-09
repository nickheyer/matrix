package term

import (
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
)

func linkCell(b *Buffer, x, y int, r rune, url string) {
	b.SetCell(x, y, Cell{Rune: r, Width: 1, FG: style.Default, BG: style.Default, LinkID: b.InternLink(url)})
}

func flushFrame(t *testing.T, d *DiffRenderer) string {
	t.Helper()
	var sb strings.Builder
	if _, err := d.DiffAndFlush(&sb, false); err != nil {
		t.Fatal(err)
	}
	return sb.String()
}

// Link ids are per frame: Buffer.Clear restarts them at 1. A cell that keeps its glyph and its
// (numeric) link id from one frame to the next may still point somewhere else, and the
// terminal has to be told.
func TestDiffNoticesHyperlinkTargetChangeBehindSameLinkID(t *testing.T) {
	d := NewDiffRenderer(10, 2, style.ProfileTrueColor)

	d.Back.Clear(style.Default)
	linkCell(d.Back, 0, 0, 'x', "https://a.example")
	linkCell(d.Back, 2, 0, 'y', "https://b.example")
	first := flushFrame(t, d)
	if !strings.Contains(first, "https://a.example") || !strings.Contains(first, "https://b.example") {
		t.Fatalf("first frame did not emit both links: %q", first)
	}
	if got := d.Front.LinkURL(d.Front.At(0, 0).LinkID); got != "https://a.example" {
		t.Fatalf("front buffer resolves the cell's link to %q", got)
	}

	// Same glyphs, same positions - and, with a fresh table, the same ids 1 and 2 - but the
	// targets are swapped.
	d.Back.Clear(style.Default)
	linkCell(d.Back, 0, 0, 'x', "https://b.example")
	linkCell(d.Back, 2, 0, 'y', "https://a.example")
	if d.Back.At(0, 0).LinkID != d.Front.At(0, 0).LinkID {
		t.Fatalf("test setup: expected the link ids to collide")
	}
	second := flushFrame(t, d)
	ib, ia := strings.Index(second, "https://b.example"), strings.Index(second, "https://a.example")
	if ib < 0 || ia < 0 || ib > ia {
		t.Fatalf("second frame did not re-emit the cells with their new targets: %q", second)
	}
	if got := d.Front.LinkURL(d.Front.At(0, 0).LinkID); got != "https://b.example" {
		t.Fatalf("front buffer still resolves the cell's link to %q", got)
	}

	// The reverse: the same targets under different ids (interned in another order) are not a
	// change, and nothing is written for them.
	d.Back.Clear(style.Default)
	_ = d.Back.InternLink("https://a.example") // takes id 1 this time
	linkCell(d.Back, 0, 0, 'x', "https://b.example")
	linkCell(d.Back, 2, 0, 'y', "https://a.example")
	if d.Back.At(0, 0).LinkID == d.Front.At(0, 0).LinkID {
		t.Fatalf("test setup: expected the link ids to differ")
	}
	third := flushFrame(t, d)
	if strings.Contains(third, "example") || strings.ContainsAny(third, "xy") {
		t.Fatalf("an unchanged frame with renumbered links was written again: %q", third)
	}
	if got := d.Front.LinkURL(d.Front.At(2, 0).LinkID); got != "https://a.example" {
		t.Fatalf("front buffer resolves the renumbered link to %q", got)
	}

	// A link whose target is gone from the new frame's table altogether.
	d.Back.Clear(style.Default)
	d.Back.SetCell(0, 0, Cell{Rune: 'x', Width: 1, FG: style.Default, BG: style.Default})
	linkCell(d.Back, 2, 0, 'y', "https://c.example")
	fourth := flushFrame(t, d)
	if !strings.Contains(fourth, "https://c.example") || !strings.Contains(fourth, "x") {
		t.Fatalf("cells whose link was removed or replaced were not rewritten: %q", fourth)
	}
	if id := d.Front.At(0, 0).LinkID; id != 0 {
		t.Fatalf("front cell kept link id %d after its link was removed", id)
	}
}

// A frame in which nothing changed writes nothing, and says so.
func TestDiffStatsBytesWrittenIsZeroForNoOpFrame(t *testing.T) {
	d := NewDiffRenderer(10, 2, style.ProfileTrueColor)
	d.SyncOutput = true
	d.Back.Clear(style.Default)
	d.Back.SetCell(0, 0, Cell{Rune: 'x', Width: 1, FG: style.Default, BG: style.Default})
	out, stats := d.DiffEncode(false)
	if len(out) == 0 || stats.BytesWritten != len(out) {
		t.Fatalf("first frame: %d bytes returned, BytesWritten=%d", len(out), stats.BytesWritten)
	}
	out, stats = d.DiffEncode(false)
	if out != nil || stats.BytesWritten != 0 || stats.CellsChanged != 0 {
		t.Fatalf("no-op frame: %d bytes returned, stats=%+v", len(out), stats)
	}
	d.Back.SetCell(1, 0, Cell{Rune: 'y', Width: 1, FG: style.Default, BG: style.Default})
	out, stats = d.DiffEncode(false)
	if len(out) == 0 || stats.BytesWritten != len(out) {
		t.Fatalf("changed frame: %d bytes returned, BytesWritten=%d", len(out), stats.BytesWritten)
	}
}

// BlitRect copies cells between two Buffers with tables of their own: a hyperlink has to
// arrive with its target, whatever id that target has on either side.
func TestBlitRectRemapsHyperlinks(t *testing.T) {
	src := NewBuffer(10, 3)
	src.Clear(style.RGB(0, 0, 0))
	linkCell(src, 1, 1, 'a', "https://first.example")  // id 1 in src
	linkCell(src, 2, 1, 'b', "https://second.example") // id 2 in src

	dst := NewBuffer(10, 3)
	dst.Clear(style.RGB(0, 0, 0))
	// dst numbers the same targets the other way round, and has one of its own.
	linkCell(dst, 5, 0, 'z', "https://second.example") // id 1 in dst
	linkCell(dst, 6, 0, 'y', "https://other.example")  // id 2 in dst

	dst.BlitRect(src, Rect{X: 0, Y: 1, W: 10, H: 1})

	for _, want := range []struct {
		x, y int
		r    rune
		url  string
	}{
		{1, 1, 'a', "https://first.example"},
		{2, 1, 'b', "https://second.example"},
		{5, 0, 'z', "https://second.example"},
		{6, 0, 'y', "https://other.example"},
	} {
		c := dst.At(want.x, want.y)
		if c.Rune != want.r || dst.LinkURL(c.LinkID) != want.url {
			t.Fatalf("cell (%d,%d): %q linking to %q, want %q linking to %q",
				want.x, want.y, c.Rune, dst.LinkURL(c.LinkID), want.r, want.url)
		}
	}
	if c := dst.At(4, 1); c.LinkID != 0 {
		t.Fatalf("an unlinked cell arrived with link id %d", c.LinkID)
	}
}

// A source with native image placements cannot be copied cell by cell: the placements have to
// come along, clipped to the region.
func TestBlitRectCarriesImagePlacements(t *testing.T) {
	src := kittyBuffer(20, 6)
	src.Clear(style.RGB(0, 0, 0))
	pb := NewPixelBuffer(64, 64)
	fill(pb, 255)
	src.DrawImageWithID(9, Rect{X: 2, Y: 1, W: 8, H: 4}, pb, GraphicsKitty)

	dst := kittyBuffer(20, 6)
	dst.Clear(style.RGB(0, 0, 0))
	dst.BlitRect(src, Rect{X: 0, Y: 1, W: 20, H: 2})
	if len(dst.Images) != 1 {
		t.Fatalf("%d placements arrived, want 1", len(dst.Images))
	}
	if got, want := dst.Images[0].Rect, (Rect{X: 2, Y: 1, W: 8, H: 2}); got != want {
		t.Fatalf("placement arrived as %+v, want it clipped to the region: %+v", got, want)
	}
	if dst.Clip() != (Rect{X: 0, Y: 0, W: 20, H: 6}) {
		t.Fatalf("BlitRect left the clip at %+v", dst.Clip())
	}
}

// A translucent fill over a cell with the terminal's default background blends with what the
// terminal's background is known to be - light on a light terminal - not with a dark stand-in.
func TestTranslucentFillOverDefaultBackgroundUsesTerminalBackground(t *testing.T) {
	veil := style.RGBA(255, 255, 255, 128)
	for _, tc := range []struct {
		name string
		caps Capabilities
		want style.Color
	}{
		{"reported background", Capabilities{HasBackground: true, BackgroundColor: style.RGB(253, 246, 227)}, veil.BlendOver(style.RGB(253, 246, 227))},
		{"known to be light", Capabilities{HasBackground: true, BackgroundIsDark: false}, veil.BlendOver(style.AssumedLightBackdrop)},
		{"known to be dark", Capabilities{HasBackground: true, BackgroundIsDark: true}, veil.BlendOver(style.AssumedDarkBackdrop)},
		{"unknown", Capabilities{}, veil.BlendOver(style.AssumedDarkBackdrop)},
	} {
		b := NewBuffer(4, 1)
		b.Caps = tc.caps
		b.Clear(style.Default)
		b.FillRect(Rect{X: 0, Y: 0, W: 2, H: 1}, veil, 0)
		if got := b.At(0, 0).BG; got != tc.want {
			t.Errorf("%s: preserve-glyph fill gave %+v, want %+v", tc.name, got, tc.want)
		}
		b.FillRect(Rect{X: 2, Y: 0, W: 1, H: 1}, veil, ' ')
		if got := b.At(2, 0).BG; got != tc.want {
			t.Errorf("%s: fill gave %+v, want %+v", tc.name, got, tc.want)
		}
		b.SetCell(3, 0, Cell{Rune: 'x', Width: 1, FG: style.Default, BG: veil})
		if got := b.At(3, 0).BG; got != tc.want {
			t.Errorf("%s: SetCell gave %+v, want %+v", tc.name, got, tc.want)
		}
	}
}
