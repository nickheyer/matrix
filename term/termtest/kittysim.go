package termtest

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nickheyer/matrix/graphics"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

// KittyDialect selects which real terminal's Kitty Graphics Protocol behavior a [KittySim] models.
// The dialects differ exactly where real terminals differ, so a byte stream that keeps both
// simulators consistent renders correctly on both families of terminals.
type KittyDialect uint8

const (
	// KittyDialectKitty models kitty (graphics.c / screen.c):
	//   - placement id 0 means "unspecified": every such put creates another placement,
	//   - retransmitting an existing image id drops that image's placements,
	//   - uppercase deletes (d=I, d=A) free stored image data,
	//   - the main and alternate screens each own their images and placements; switching to the
	//     alternate screen (CSI ? 1049 h) frees EVERY image stored there,
	//   - erasing the display (CSI 2 J / CSI 3 J) removes placements and frees every image left
	//     without one,
	//   - an image with a side over 10000 px is rejected (EINVAL) and never stored.
	KittyDialectKitty KittyDialect = iota
	// KittyDialectKonsole models Konsole (Vt102Emulation.cpp / Screen.cpp):
	//   - the placement id defaults to -1 and any placement with a negative id is silently
	//     removed once later placements fully cover it,
	//   - stored image data is shared by both screens and never freed by delete commands, only
	//     overwritten when the same id is transmitted again; CSI 3 J ("clear scrollback") empties
	//     the whole image store and removes main-screen placements only,
	//   - every placement owns a private copy of the pixels it was created from,
	//   - c= / r= scale the image only when BOTH are given.
	KittyDialectKonsole
)

// String returns the dialect name.
func (d KittyDialect) String() string {
	if d == KittyDialectKonsole {
		return "konsole"
	}
	return "kitty"
}

// KittySimPlacement is one live image placement inside a [KittySim].
type KittySimPlacement struct {
	ImageID     uint32
	PlacementID int64              // 0 (kitty) or -1 (Konsole) when the stream did not specify p=
	Rect        style.Rect         // Cell rectangle covered by the placement
	ZIndex      int32              // Stacking order (z=)
	Src         graphics.PixelRect // Effective source crop in image pixels
	ImageWidth  int
	ImageHeight int

	pix          []byte // Full RGBA pixels of the image this placement displays
	seq          uint64
	atFrameStart bool // Was live when the current frame began
}

// Pixels returns a copy of the pixels this placement displays (its source crop, unscaled).
func (p KittySimPlacement) Pixels() *graphics.PixelBuffer {
	out := graphics.NewPixelBuffer(p.Src.W, p.Src.H)
	for row := 0; row < p.Src.H; row++ {
		so := ((p.Src.Y+row)*p.ImageWidth + p.Src.X) * 4
		copy(out.Pix[row*p.Src.W*4:(row+1)*p.Src.W*4], p.pix[so:so+p.Src.W*4])
	}
	return out
}

// KittySimStats accumulates protocol traffic and high-water marks observed by a [KittySim].
type KittySimStats struct {
	Uploads           int // Completed image transmissions (a=t / a=T)
	CompressedUploads int // Transmissions that used o=z
	UploadRawBytes    int // Decoded RGBA bytes transmitted
	UploadWireBytes   int // Base64 payload bytes on the wire
	Puts              int // Placement commands (a=p, plus the implicit put of a=T)
	Deletes           int // Delete commands of any kind
	DeleteAlls        int // Delete commands that target every placement (d=a / d=A)
	SixelImages       int // DEC Sixel DCS sequences seen in the stream
	Frames            int // Completed frames (DEC 2026 sync blocks, or Feed calls outside sync)
	FailedPuts        int // Placements of an image the terminal does not store (ENOENT)
	RejectedUploads   int // Transmissions the terminal refused to store (EINVAL)
	ErrorReplies      int // Error replies the terminal sent back (commands with q < 2)
	MaxImageID        uint32
	PeakStoredImages  int
	PeakStoredBytes   int
	PeakPlacements    int
}

type kittySimImage struct {
	id   uint32
	w, h int
	pix  []byte
}

type kittySimUpload struct {
	keys    map[byte]string
	payload []byte
	wire    int
}

// kittySimMaxImageDimension is kitty's MAX_IMAGE_DIMENSION.
const kittySimMaxImageDimension = 10000

type kittySimScreen struct {
	placements []*KittySimPlacement
	images     map[uint32]*kittySimImage // kitty only: images are stored per screen
}

type kittySimVacated struct {
	rect style.Rect
	src  graphics.PixelRect
	w    int
	pix  []byte
}

// KittySim is a deterministic model of a terminal's Kitty Graphics Protocol state. Feed it the
// raw bytes an application wrote and it tracks the stored images and live placements exactly as
// the modeled terminal would (including the ways a terminal loses images on its own: screen
// switches, display erases, size limits), produces the replies the terminal would send back
// ([KittySim.TakeReplies]), and checks protocol invariants:
//
//   - every command is well formed (keys, chunking, base64, zlib, exact RGBA byte counts),
//   - a placement of an image the terminal does not store is never silenced with q=2,
//   - no placement id that was live when a frame began is ever deleted and then re-created
//     inside that frame, and no image is moved away from a cell rectangle and then re-created
//     there under a new placement id (either can be painted as a surface flashing away), and
//   - traffic statistics and id / storage high-water marks are recorded for budget assertions.
//
// Violations are collected rather than panicking; read them with [KittySim.Err] or fail a test
// with [KittySim.Require].
type KittySim struct {
	Dialect KittyDialect
	// Cell pixel size used when a placement omits c=/r= (defaults to 8x16).
	CellWidthPx, CellHeightPx int

	Stats KittySimStats

	curX, curY int
	screens    [2]kittySimScreen         // 0 = main, 1 = alternate
	alt        bool                      // The alternate screen is active
	shared     map[uint32]*kittySimImage // Konsole only: one image store for both screens
	pending    *kittySimUpload
	seq        uint64
	replies    []byte

	inSync     bool
	feedSync   bool           // The current Feed call contained a DEC 2026 sync marker
	frameSlots map[int64]bool // Placement ids live when the current frame began
	gapped     map[int64]bool // Of those, ids that currently have no live placement
	vacated    []kittySimVacated

	violations []string
}

// NewKittySim returns an empty simulator for the given dialect.
func NewKittySim(dialect KittyDialect) *KittySim {
	s := &KittySim{
		Dialect:      dialect,
		CellWidthPx:  8,
		CellHeightPx: 16,
		shared:       make(map[uint32]*kittySimImage),
		frameSlots:   make(map[int64]bool),
		gapped:       make(map[int64]bool),
	}
	s.screens[0].images = make(map[uint32]*kittySimImage)
	s.screens[1].images = make(map[uint32]*kittySimImage)
	return s
}

// screen returns the active screen.
func (s *KittySim) screen() *kittySimScreen {
	if s.alt {
		return &s.screens[1]
	}
	return &s.screens[0]
}

// store returns the image store commands on the active screen operate on.
func (s *KittySim) store() map[uint32]*kittySimImage {
	if s.Dialect == KittyDialectKonsole {
		return s.shared
	}
	return s.screen().images
}

// AltScreen reports whether the alternate screen is active.
func (s *KittySim) AltScreen() bool { return s.alt }

// TakeReplies returns the bytes the terminal has written back to the application since the last
// call (graphics acknowledgements and error replies) and clears them. Feed them to a
// [term.InputParser] or [term.MemoryTerminal.PushInput] to complete the round trip.
func (s *KittySim) TakeReplies() string {
	out := string(s.replies)
	s.replies = s.replies[:0]
	return out
}

// reply queues a graphics response if the command's quiet level allows it: q=0 reports
// everything, q=1 only errors, q=2 nothing.
func (s *KittySim) reply(keys map[byte]string, id uint32, pid int64, msg string) {
	isErr := msg != "OK"
	switch keys['q'] {
	case "2":
		return
	case "1":
		if !isErr {
			return
		}
	}
	if isErr {
		s.Stats.ErrorReplies++
	}
	s.replies = append(s.replies, "\x1b_Gi="...)
	s.replies = strconv.AppendUint(s.replies, uint64(id), 10)
	// kitty echoes the placement id; Konsole only does so for successful puts.
	if pid > 0 && (s.Dialect == KittyDialectKitty || !isErr) {
		s.replies = append(s.replies, ",p="...)
		s.replies = strconv.AppendInt(s.replies, pid, 10)
	}
	s.replies = append(s.replies, ';')
	s.replies = append(s.replies, msg...)
	s.replies = append(s.replies, "\x1b\\"...)
}

// Err returns every invariant violation recorded so far, or nil.
func (s *KittySim) Err() error {
	if len(s.violations) == 0 {
		return nil
	}
	return errors.New(strings.Join(s.violations, "\n"))
}

// Require fails tb immediately if any invariant violation has been recorded.
func (s *KittySim) Require(tb TB, phase string) {
	tb.Helper()
	if err := s.Err(); err != nil {
		tb.Fatalf("[%s/%s] kitty graphics stream violations:\n%v", s.Dialect, phase, err)
	}
}

// Consume feeds raw into the simulator and fails tb on any invariant violation.
func (s *KittySim) Consume(tb TB, phase, raw string) {
	tb.Helper()
	s.Feed(raw)
	s.Require(tb, phase)
}

// TB is the subset of testing.TB used by [KittySim] assertion helpers.
type TB interface {
	Helper()
	Fatalf(format string, args ...any)
}

func (s *KittySim) violate(format string, args ...any) {
	s.violations = append(s.violations, fmt.Sprintf(format, args...))
}

// Placements returns a snapshot of the live placements on the active screen in paint order
// (z-index, then creation).
func (s *KittySim) Placements() []KittySimPlacement {
	pls := s.screen().placements
	out := make([]KittySimPlacement, len(pls))
	for i, p := range pls {
		out[i] = *p
	}
	return out
}

// PlacementsAt returns the live placements whose cell rectangle equals rect.
func (s *KittySim) PlacementsAt(rect style.Rect) []KittySimPlacement {
	var out []KittySimPlacement
	for _, p := range s.screen().placements {
		if p.Rect == rect {
			out = append(out, *p)
		}
	}
	return out
}

// PlacementCount returns the number of live placements on the active screen.
func (s *KittySim) PlacementCount() int { return len(s.screen().placements) }

// StoredImages returns the number of images the terminal currently stores for the active
// screen. Under [KittyDialectKonsole] delete commands never shrink it: it is the number of
// distinct image ids transmitted since the store was last emptied.
func (s *KittySim) StoredImages() int { return len(s.store()) }

// StoredBytes returns the RGBA bytes the terminal currently stores for the active screen.
func (s *KittySim) StoredBytes() int {
	n := 0
	for _, im := range s.store() {
		n += len(im.pix)
	}
	return n
}

// CheckPlacements verifies that the live placements are exactly the Kitty placements in want
// (typically the Images of the Buffer the application just rendered): same cell rectangles,
// z-indices, and visible pixels, with nothing missing and nothing left over.
//
// A wanted placement whose source is larger than the terminal accepts may be shown from a
// resolved copy of its visible region; it then only has to match in rectangle and z-index.
func (s *KittySim) CheckPlacements(want []graphics.Placement) error {
	pls := s.screen().placements
	used := make([]bool, len(pls))
	wanted := 0
	for _, w := range want {
		if w.Protocol != graphics.ModeKitty || w.Pixels == nil || w.Pixels.Width <= 0 || w.Pixels.Height <= 0 || w.Rect.Empty() {
			continue
		}
		wanted++
		src := w.SourceRect()
		resolved := w.Pixels.Width > kittySimMaxImageDimension || w.Pixels.Height > kittySimMaxImageDimension
		found := false
		var near string
		for i, p := range pls {
			if used[i] || p.Rect != w.Rect {
				continue
			}
			switch {
			case p.ZIndex != w.ZIndex:
				near = fmt.Sprintf("z=%d, want %d", p.ZIndex, w.ZIndex)
			case resolved:
				if !sameResolvedPixels(p, w) {
					near = "different pixels in its resolved visible region"
				} else {
					used[i] = true
					found = true
				}
			case p.Src.W != src.W || p.Src.H != src.H:
				near = fmt.Sprintf("crop %dx%d, want %dx%d", p.Src.W, p.Src.H, src.W, src.H)
			case !samePixels(p, w.Pixels, src):
				near = "different pixels"
			default:
				used[i] = true
				found = true
			}
			if found {
				break
			}
		}
		if !found {
			if near != "" {
				return fmt.Errorf("placement id=%d rect=%+v is live but wrong: %s", w.ID, w.Rect, near)
			}
			return fmt.Errorf("placement id=%d rect=%+v z=%d has no live terminal placement (%d live)", w.ID, w.Rect, w.ZIndex, len(pls))
		}
	}
	for i, p := range pls {
		if !used[i] {
			return fmt.Errorf("stale terminal placement image=%d p=%d rect=%+v z=%d (want %d placements, %d live)",
				p.ImageID, p.PlacementID, p.Rect, p.ZIndex, wanted, len(pls))
		}
	}
	return nil
}

func samePixels(p *KittySimPlacement, pb *graphics.PixelBuffer, src graphics.PixelRect) bool {
	for row := 0; row < src.H; row++ {
		po := ((p.Src.Y+row)*p.ImageWidth + p.Src.X) * 4
		wo := ((src.Y+row)*pb.Width + src.X) * 4
		if !bytes.Equal(p.pix[po:po+src.W*4], pb.Pix[wo:wo+src.W*4]) {
			return false
		}
	}
	return true
}

// sameResolvedPixels compares a placement against the resolved (cropped, and if still over the
// terminal limit, scaled) visible region of an oversize source.
func sameResolvedPixels(p *KittySimPlacement, w graphics.Placement) bool {
	if p.Src.X != 0 || p.Src.Y != 0 || p.Src.W != p.ImageWidth || p.Src.H != p.ImageHeight {
		return false
	}
	ref := w.ResolvePixels(p.ImageWidth, p.ImageHeight)
	return ref != nil && ref.Width == p.ImageWidth && ref.Height == p.ImageHeight && bytes.Equal(ref.Pix, p.pix)
}

// Feed parses raw terminal output and applies every Kitty graphics command it contains.
func (s *KittySim) Feed(raw string) {
	s.feedSync = false
	if !s.inSync {
		s.beginFrame()
	}
	i := 0
	for i < len(raw) {
		c := raw[i]
		if c != 0x1b {
			switch c {
			case '\r':
				s.curX = 0
				i++
			case '\n':
				s.curY++
				i++
			default:
				if c < utf8.RuneSelf {
					// ASCII fast path: printable bytes advance one column.
					if c >= 0x20 && c != 0x7f {
						s.curX++
					}
					i++
					continue
				}
				_, sz := utf8.DecodeRuneInString(raw[i:])
				s.curX += max(0, term.StringWidth(raw[i:i+sz]))
				i += sz
			}
			continue
		}
		if i+1 >= len(raw) {
			break
		}
		switch raw[i+1] {
		case '[':
			j := i + 2
			for j < len(raw) && (raw[j] < 0x40 || raw[j] > 0x7E) {
				j++
			}
			if j >= len(raw) {
				i = len(raw)
				continue
			}
			s.applyCSI(raw[i+2:j], raw[j])
			i = j + 1
		case '_':
			end := strings.Index(raw[i+2:], "\x1b\\")
			if end < 0 {
				s.violate("unterminated APC sequence")
				i = len(raw)
				continue
			}
			body := raw[i+2 : i+2+end]
			i += 2 + end + 2
			if strings.HasPrefix(body, "G") {
				s.applyGraphics(body[1:])
			}
		case ']', 'P':
			rest := raw[i+2:]
			if raw[i+1] == 'P' && isSixelDCS(rest) {
				s.Stats.SixelImages++
			}
			st := strings.Index(rest, "\x1b\\")
			bel := -1
			if raw[i+1] == ']' {
				bel = strings.IndexByte(rest, 0x07)
			}
			switch {
			case bel >= 0 && (st < 0 || bel < st):
				i += 2 + bel + 1
			case st >= 0:
				i += 2 + st + 2
			default:
				i = len(raw)
			}
		default:
			i += 2
		}
	}
	if !s.inSync {
		// Outside synchronized output every Feed call is one frame.
		s.closeFrame(!s.feedSync)
	}
}

// isSixelDCS reports whether a device control string (what follows ESC P) is a Sixel image:
// numeric parameters, then the introducer q - "0;1;0q...". Other control strings travel as DCS
// too and are not images: a DECRQSS request ("$q..."), an XTGETTCAP query ("+q..."), tmux
// passthrough ("tmux;..."), the legacy synchronized-update marks ("=1s", "=2s").
func isSixelDCS(body string) bool {
	for i := 0; i < len(body); i++ {
		switch c := body[i]; {
		case c >= '0' && c <= '9', c == ';':
		default:
			return c == 'q'
		}
	}
	return false
}

func (s *KittySim) applyCSI(params string, final byte) {
	switch final {
	case 'H', 'f':
		row, col := 1, 1
		parts := strings.Split(params, ";")
		if len(parts) >= 1 && parts[0] != "" {
			row, _ = strconv.Atoi(parts[0])
		}
		if len(parts) >= 2 && parts[1] != "" {
			col, _ = strconv.Atoi(parts[1])
		}
		s.curY = max(0, row-1)
		s.curX = max(0, col-1)
	case 'J':
		switch params {
		case "2":
			s.eraseDisplay(false)
		case "3":
			s.eraseDisplay(true)
		}
	case 'h', 'l':
		switch params {
		case "?2026":
			s.feedSync = true
			if final == 'h' {
				s.closeFrame(false)
				s.inSync = true
			} else {
				s.inSync = false
				s.closeFrame(true)
			}
			s.beginFrame()
		case "?1049":
			s.switchScreen(final == 'h')
		}
	}
}

// eraseDisplay models CSI 2 J (scrollback == false) and CSI 3 J (scrollback == true).
func (s *KittySim) eraseDisplay(scrollback bool) {
	if s.Dialect == KittyDialectKonsole {
		if !scrollback {
			// Screen::clearEntireScreen: placements of the active screen go, images stay.
			s.removeWhere(func(*KittySimPlacement) bool { return true })
			return
		}
		// Vt102Emulation::clearHistory: the image store shared by both screens is emptied and
		// the MAIN screen's placements are dropped; alternate-screen placements keep showing
		// their private pixel copies, but nothing stored can be placed again.
		clear(s.shared)
		if s.alt {
			s.screens[0].placements = nil
		} else {
			s.removeWhere(func(*KittySimPlacement) bool { return true })
		}
		return
	}
	// kitty screen_erase_in_display -> grman_clear: every placement on the screen goes and every
	// image left without a placement is freed, whether or not it had one before.
	s.removeWhere(func(*KittySimPlacement) bool { return true })
	clear(s.screen().images)
}

// switchScreen models CSI ? 1049 h / l.
func (s *KittySim) switchScreen(toAlt bool) {
	if s.Dialect == KittyDialectKonsole {
		if toAlt {
			// saveCursor(); _screen[1]->clearEntireScreen(); setMode(MODE_AppScreen)
			if s.alt {
				s.removeWhere(func(*KittySimPlacement) bool { return true })
			} else {
				s.screens[1].placements = nil
			}
		}
		s.setAlt(toAlt)
		return
	}
	// kitty screen_toggle_screen_buffer: only acts when the mode actually changes; entering the
	// alternate screen runs grman_clear(alt_grman, all=true), freeing every image stored there.
	if toAlt == s.alt {
		return
	}
	if toAlt {
		s.screens[1].placements = nil
		clear(s.screens[1].images)
	}
	s.setAlt(toAlt)
}

func (s *KittySim) setAlt(alt bool) {
	if s.alt == alt {
		return
	}
	s.alt = alt
	// The frame's gap bookkeeping describes the screen that was just left.
	s.beginFrame()
}

func (s *KittySim) beginFrame() {
	clear(s.frameSlots)
	clear(s.gapped)
	s.vacated = s.vacated[:0]
	for _, p := range s.screen().placements {
		p.atFrameStart = true
		if p.PlacementID > 0 {
			s.frameSlots[p.PlacementID] = true
		}
	}
}

func (s *KittySim) closeFrame(count bool) {
	if s.pending != nil {
		s.violate("frame ended with an unfinished multi-chunk image upload")
		s.pending = nil
	}
	if count {
		s.Stats.Frames++
	}
}

func (s *KittySim) applyGraphics(cmd string) {
	hdr, payload := cmd, ""
	if semi := strings.IndexByte(cmd, ';'); semi >= 0 {
		hdr, payload = cmd[:semi], cmd[semi+1:]
	}
	keys := make(map[byte]string, 12)
	for _, tok := range strings.Split(hdr, ",") {
		if tok == "" {
			continue
		}
		if len(tok) < 3 || tok[1] != '=' {
			s.violate("malformed kitty control key %q in %q", tok, hdr)
			return
		}
		keys[tok[0]] = tok[2:]
	}

	if s.pending != nil {
		// Continuation chunk: the spec only allows the m key here.
		if len(keys) != 1 || (keys['m'] != "0" && keys['m'] != "1") {
			s.violate("continuation chunk carried extra keys: %q", hdr)
			s.pending = nil
			return
		}
		s.appendChunk(payload, keys['m'] == "1")
		if keys['m'] == "0" {
			s.finishUpload()
		}
		return
	}

	action := keys['a']
	if action == "" {
		action = "t"
	}
	switch action {
	case "q":
		// Capability query: answered (unless silenced), no state change.
		s.reply(keys, s.uintKey(keys, 'i'), 0, "OK")
	case "t", "T":
		s.pending = &kittySimUpload{keys: keys}
		more := keys['m'] == "1"
		s.appendChunk(payload, more)
		if !more {
			s.finishUpload()
		}
	case "p":
		if payload != "" {
			s.violate("a=p carried a payload")
		}
		s.place(keys, s.uintKey(keys, 'i'))
	case "d":
		s.deletePlacements(keys)
	default:
		s.violate("unexpected kitty action a=%q in %q", action, hdr)
	}
}

func (s *KittySim) appendChunk(payload string, more bool) {
	up := s.pending
	if len(payload) > 4096 {
		s.violate("base64 chunk of %d bytes exceeds the 4096 byte limit", len(payload))
	}
	if more && len(payload)%4 != 0 {
		// Konsole (and the spec) decode every chunk on its own.
		s.violate("non-final base64 chunk length %d is not a multiple of 4", len(payload))
	}
	dec, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		s.violate("invalid base64 chunk: %v", err)
		return
	}
	up.payload = append(up.payload, dec...)
	up.wire += len(payload)
}

func (s *KittySim) uintKey(keys map[byte]string, k byte) uint32 {
	v := keys[k]
	if v == "" {
		return 0
	}
	n, err := strconv.ParseUint(v, 10, 32)
	if err != nil || n > 0x7FFFFFFF {
		// Konsole parses every key as a signed 32-bit int.
		s.violate("key %c=%q is not a positive 31-bit integer", k, v)
		return 0
	}
	return uint32(n)
}

func (s *KittySim) intKey(keys map[byte]string, k byte) int {
	v := keys[k]
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		s.violate("key %c=%q is not an integer", k, v)
		return 0
	}
	return n
}

func (s *KittySim) finishUpload() {
	up := s.pending
	s.pending = nil
	keys := up.keys

	id := s.uintKey(keys, 'i')
	if id == 0 {
		s.violate("image transmitted without an id (i=) cannot be placed or freed later")
		return
	}
	w, h := s.intKey(keys, 's'), s.intKey(keys, 'v')
	bpp := 4
	switch keys['f'] {
	case "", "32":
	case "24":
		bpp = 3
	default:
		s.violate("image %d: unsupported pixel format f=%q", id, keys['f'])
		return
	}
	if t := keys['t']; t != "" && t != "d" {
		s.violate("image %d: unsupported transmission medium t=%q", id, t)
		return
	}
	data := up.payload
	if keys['o'] == "z" {
		zr, err := zlib.NewReader(bytes.NewReader(data))
		if err != nil {
			s.violate("image %d: o=z payload is not a zlib stream: %v", id, err)
			return
		}
		inflated, err := io.ReadAll(zr)
		if err != nil {
			s.violate("image %d: zlib inflate failed: %v", id, err)
			return
		}
		data = inflated
		s.Stats.CompressedUploads++
	} else if keys['o'] != "" {
		s.violate("image %d: unsupported compression o=%q", id, keys['o'])
		return
	}
	if w <= 0 || h <= 0 || len(data) != w*h*bpp {
		s.violate("image %d: payload is %d bytes, want %d (%dx%dx%d)", id, len(data), w*h*bpp, w, h, bpp)
		return
	}
	if s.Dialect == KittyDialectKitty && (w > kittySimMaxImageDimension || h > kittySimMaxImageDimension) {
		// graphics.c handle_add_command: ABRT("EINVAL", ...) before the image is created, so
		// nothing is stored under the id and every later put of it fails with ENOENT.
		s.Stats.RejectedUploads++
		if keys['q'] == "2" {
			s.violate("image %d: %dx%d exceeds the terminal's %d px limit and q=2 hides the rejection", id, w, h, kittySimMaxImageDimension)
		}
		s.reply(keys, id, 0, fmt.Sprintf("EINVAL:Image too large, width or height greater than %d", kittySimMaxImageDimension))
		return
	}
	pix := data
	if bpp == 3 {
		pix = make([]byte, w*h*4)
		for i := 0; i < w*h; i++ {
			copy(pix[i*4:i*4+3], data[i*3:i*3+3])
			pix[i*4+3] = 255
		}
	}

	store := s.store()
	if _, exists := store[id]; exists && s.Dialect == KittyDialectKitty {
		// kitty replaces the image and drops every placement of the old one.
		s.removeWhere(func(p *KittySimPlacement) bool { return p.ImageID == id })
	}
	store[id] = &kittySimImage{id: id, w: w, h: h, pix: pix}

	s.Stats.Uploads++
	s.Stats.UploadRawBytes += len(pix)
	s.Stats.UploadWireBytes += up.wire
	s.Stats.MaxImageID = max(s.Stats.MaxImageID, id)
	s.Stats.PeakStoredImages = max(s.Stats.PeakStoredImages, len(store))
	s.Stats.PeakStoredBytes = max(s.Stats.PeakStoredBytes, s.StoredBytes())

	if keys['a'] == "T" {
		s.place(keys, id)
		return
	}
	s.reply(keys, id, 0, "OK")
}

func (s *KittySim) place(keys map[byte]string, id uint32) {
	s.Stats.Puts++

	pid := int64(0)
	if s.Dialect == KittyDialectKonsole {
		pid = -1
	}
	if v, ok := keys['p']; ok {
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil || n < 0 {
			s.violate("placement id p=%q is not a non-negative 31-bit integer", v)
			return
		}
		pid = n
	}

	im := s.store()[id]
	if id == 0 || im == nil {
		// Not a malformed stream: the terminal may have dropped the image on its own. It answers
		// with ENOENT unless the command asked for silence, in which case nobody can ever notice.
		s.Stats.FailedPuts++
		if keys['q'] == "2" {
			s.violate("placement references image %d which the terminal does not store, and q=2 hides the error", id)
		}
		msg := "ENOENT:No such image"
		if s.Dialect == KittyDialectKitty {
			msg = fmt.Sprintf("ENOENT:Put command refers to non-existent image with id: %d and number: 0", id)
		}
		s.reply(keys, id, pid, msg)
		return
	}

	src := graphics.PixelRect{W: im.w, H: im.h}
	x, y, w, h := s.intKey(keys, 'x'), s.intKey(keys, 'y'), s.intKey(keys, 'w'), s.intKey(keys, 'h')
	if x != 0 || y != 0 || w != 0 || h != 0 {
		if w == 0 {
			w = im.w - x
		}
		if h == 0 {
			h = im.h - y
		}
		if x < 0 || y < 0 || w <= 0 || h <= 0 || x+w > im.w || y+h > im.h {
			s.violate("placement of image %d crops x=%d y=%d w=%d h=%d outside its %dx%d pixels", id, x, y, w, h, im.w, im.h)
			return
		}
		src = graphics.PixelRect{X: x, Y: y, W: w, H: h}
	}

	cellW, cellH := max(1, s.CellWidthPx), max(1, s.CellHeightPx)
	cols, rows := s.intKey(keys, 'c'), s.intKey(keys, 'r')
	natCols := (src.W + cellW - 1) / cellW
	natRows := (src.H + cellH - 1) / cellH
	switch {
	case cols > 0 && rows > 0:
	case s.Dialect == KittyDialectKonsole:
		// Vt102Emulation: `if (keys['c'] && keys['r']) pixmap.scaled(...)` - a lone c= or r= is
		// ignored and the image keeps its natural pixel size.
		cols, rows = natCols, natRows
	case cols > 0:
		// kitty keeps the aspect ratio when only one dimension is given.
		rows = max(1, (src.H*cols*cellW/max(1, src.W)+cellH-1)/cellH)
	case rows > 0:
		cols = max(1, (src.W*rows*cellH/max(1, src.H)+cellW-1)/cellW)
	default:
		cols, rows = natCols, natRows
	}
	z := s.intKey(keys, 'z')

	s.seq++
	np := &KittySimPlacement{
		ImageID:     id,
		PlacementID: pid,
		Rect:        style.Rect{X: s.curX, Y: s.curY, W: cols, H: rows},
		ZIndex:      int32(z),
		Src:         src,
		ImageWidth:  im.w,
		ImageHeight: im.h,
		pix:         im.pix,
		seq:         s.seq,
	}

	if pid > 0 && s.gapped[pid] && s.frameSlots[pid] {
		s.violate("placement p=%d was deleted and re-created inside one frame: the terminal can paint the gap", pid)
		delete(s.gapped, pid)
	}
	if pid <= 0 || !s.frameSlots[pid] {
		// A placement id that did not exist when the frame began appearing exactly where an
		// identical image was just moved away from or deleted: the image flashes off and on.
		for i, v := range s.vacated {
			if v.rect == np.Rect && sameVisible(v, np) {
				s.violate("image at %+v was moved away or deleted and then re-created there as p=%d inside one frame: the terminal can paint the gap", np.Rect, pid)
				s.vacated = slices.Delete(s.vacated, i, i+1)
				break
			}
		}
	}

	scr := s.screen()
	// A put that names an existing (image, placement) pair replaces it atomically.
	replaces := (s.Dialect == KittyDialectKonsole && pid >= 0) || (s.Dialect == KittyDialectKitty && pid > 0)
	var replaced []*KittySimPlacement
	if replaces {
		kept := scr.placements[:0]
		for _, p := range scr.placements {
			if p.ImageID == id && p.PlacementID == pid {
				replaced = append(replaced, p)
				continue
			}
			kept = append(kept, p)
		}
		clear(scr.placements[len(kept):])
		scr.placements = kept
	}
	// Insert after every placement with z <= the new one (stable paint order).
	at := len(scr.placements)
	for i, p := range scr.placements {
		if p.ZIndex > np.ZIndex {
			at = i
			break
		}
	}
	scr.placements = slices.Insert(scr.placements, at, np)
	for _, p := range replaced {
		s.noteRemoved(p)
	}

	if s.Dialect == KittyDialectKonsole {
		s.konsoleDropCovered()
	}
	s.Stats.PeakPlacements = max(s.Stats.PeakPlacements, len(scr.placements))

	if keys['C'] != "1" {
		s.curX += cols
	}
	s.reply(keys, id, pid, "OK")
}

func sameVisible(v kittySimVacated, p *KittySimPlacement) bool {
	if v.src.W != p.Src.W || v.src.H != p.Src.H {
		return false
	}
	for row := 0; row < v.src.H; row++ {
		vo := ((v.src.Y+row)*v.w + v.src.X) * 4
		po := ((p.Src.Y+row)*p.ImageWidth + p.Src.X) * 4
		if !bytes.Equal(v.pix[vo:vo+v.src.W*4], p.pix[po:po+p.Src.W*4]) {
			return false
		}
	}
	return true
}

// konsoleDropCovered mirrors Konsole's Screen::addPlacement: walking from the top of the stack,
// a placement with a negative id is dropped once the placements above it cover its whole cell
// rectangle (placements with ids >= 0 are skipped and never count as cover).
func (s *KittySim) konsoleDropCovered() {
	scr := s.screen()
	var cover []style.Rect
	for i := len(scr.placements) - 1; i >= 0; i-- {
		p := scr.placements[i]
		if p.PlacementID >= 0 {
			continue
		}
		if rectCoveredBy(p.Rect, cover) {
			scr.placements = slices.Delete(scr.placements, i, i+1)
			s.noteRemoved(p)
			continue
		}
		cover = append(cover, p.Rect)
	}
}

func rectCoveredBy(r style.Rect, cover []style.Rect) bool {
	if len(cover) == 0 {
		return false
	}
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			hit := false
			for _, c := range cover {
				if c.Contains(x, y) {
					hit = true
					break
				}
			}
			if !hit {
				return false
			}
		}
	}
	return true
}

// noteRemoved records that p (already taken out of the active screen's placements) is gone, for
// the frame's gap bookkeeping.
func (s *KittySim) noteRemoved(p *KittySimPlacement) {
	if !p.atFrameStart {
		return
	}
	live := s.screen().placements
	if p.PlacementID > 0 && s.frameSlots[p.PlacementID] {
		still := false
		for _, q := range live {
			if q.PlacementID == p.PlacementID {
				still = true
				break
			}
		}
		if !still {
			s.gapped[p.PlacementID] = true
		}
	}
	for _, q := range live {
		if q.Rect == p.Rect {
			return // Something is still shown exactly there: no hole opened up.
		}
	}
	s.vacated = append(s.vacated, kittySimVacated{rect: p.Rect, src: p.Src, w: p.ImageWidth, pix: p.pix})
}

func (s *KittySim) removeWhere(match func(*KittySimPlacement) bool) {
	scr := s.screen()
	var removed []*KittySimPlacement
	kept := scr.placements[:0]
	for _, p := range scr.placements {
		if match(p) {
			removed = append(removed, p)
			continue
		}
		kept = append(kept, p)
	}
	clear(scr.placements[len(kept):])
	scr.placements = kept
	for _, p := range removed {
		s.noteRemoved(p)
	}
}

func (s *KittySim) deletePlacements(keys map[byte]string) {
	s.Stats.Deletes++
	sel := keys['d']
	if sel == "" {
		sel = "a"
	}
	free := sel[0] >= 'A' && sel[0] <= 'Z' && s.Dialect == KittyDialectKitty
	store := s.store()
	switch sel {
	case "a", "A":
		s.Stats.DeleteAlls++
		touched := make(map[uint32]bool)
		for _, p := range s.screen().placements {
			touched[p.ImageID] = true
		}
		s.removeWhere(func(*KittySimPlacement) bool { return true })
		if free {
			for id := range touched {
				delete(store, id)
			}
		}
	case "i", "I":
		id := s.uintKey(keys, 'i')
		if id == 0 {
			s.violate("delete by id without a valid i= key")
			return
		}
		pid, hasPID := int64(0), false
		if v, ok := keys['p']; ok {
			n, err := strconv.ParseInt(v, 10, 32)
			if err != nil || n < 0 {
				s.violate("delete placement id p=%q is invalid", v)
				return
			}
			pid = n
			hasPID = (s.Dialect == KittyDialectKonsole) || n > 0
		}
		s.removeWhere(func(p *KittySimPlacement) bool {
			return p.ImageID == id && (!hasPID || p.PlacementID == pid)
		})
		if free {
			remaining := false
			for _, p := range s.screen().placements {
				if p.ImageID == id {
					remaining = true
					break
				}
			}
			if !remaining {
				delete(store, id)
			}
		}
	default:
		s.violate("unsupported kitty delete selector d=%q", sel)
	}
}
