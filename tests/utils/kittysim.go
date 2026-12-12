package utils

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

	"github.com/nickheyer/matrix"
)

// KittyDialect selects which terminal's implementation of the Kitty graphics protocol a
// [KittySim] reproduces. The two differ where the specification leaves room: where images are
// stored, what a retransmitted id does to live placements, and what clearing the screen frees.
type KittyDialect uint8

// The Kitty graphics implementations a [KittySim] can reproduce.
const (
	KittyDialectKitty KittyDialect = iota
	KittyDialectKonsole
)

// String returns the dialect's terminal name.
func (d KittyDialect) String() string {
	if d == KittyDialectKonsole {
		return "konsole"
	}
	return "kitty"
}

// PixelRect is a rectangle in image pixels.
type PixelRect struct {
	X, Y, W, H int
}

// KittySimPlacement is one image a [KittySim] currently shows: which stored image it displays,
// the cells it covers, and the pixel region of the image visible there.
type KittySimPlacement struct {
	ImageID     uint32
	PlacementID int64
	Rect        matrix.Rect
	ZIndex      int32
	Src         PixelRect
	ImageWidth  int
	ImageHeight int

	pix          []byte
	seq          uint64
	atFrameStart bool
}

// Pixels returns a copy of the pixels the placement shows (its Src crop of the stored image).
func (p KittySimPlacement) Pixels() *matrix.PixelBuffer {
	out := matrix.NewPixelBuffer(p.Src.W, p.Src.H)
	for row := 0; row < p.Src.H; row++ {
		so := ((p.Src.Y+row)*p.ImageWidth + p.Src.X) * 4
		copy(out.Pix[row*p.Src.W*4:(row+1)*p.Src.W*4], p.pix[so:so+p.Src.W*4])
	}
	return out
}

// KittySimStats counts what a [KittySim] has been asked to do since it was created.
type KittySimStats struct {
	Uploads           int
	CompressedUploads int
	UploadRawBytes    int
	UploadWireBytes   int
	Puts              int
	Deletes           int
	DeleteAlls        int
	SixelImages       int
	Frames            int
	FailedPuts        int
	RejectedUploads   int
	ErrorReplies      int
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

const kittySimMaxImageDimension = 10000

type kittySimScreen struct {
	placements []*KittySimPlacement
	images     map[uint32]*kittySimImage
}

type kittySimVacated struct {
	rect matrix.Rect
	src  PixelRect
	w    int
	pix  []byte
}

// KittySim is a terminal-side model of the Kitty graphics protocol. Fed the bytes an application
// writes, it tracks the images the terminal stores and the placements it shows, produces the
// replies a real terminal would send, and records every command a real terminal would reject or
// that could make it paint a visible gap (see [KittySim.Err]).
type KittySim struct {
	Dialect                   KittyDialect
	CellWidthPx, CellHeightPx int

	Stats KittySimStats

	curX, curY int
	screens    [2]kittySimScreen
	alt        bool
	shared     map[uint32]*kittySimImage
	pending    *kittySimUpload
	seq        uint64
	replies    []byte

	inSync     bool
	feedSync   bool
	frameSlots map[int64]bool
	gapped     map[int64]bool
	vacated    []kittySimVacated

	violations []string
}

// NewKittySim returns a simulator for dialect with 8x16 pixel cells and nothing on screen.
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

func (s *KittySim) screen() *kittySimScreen {
	if s.alt {
		return &s.screens[1]
	}
	return &s.screens[0]
}

func (s *KittySim) store() map[uint32]*kittySimImage {
	if s.Dialect == KittyDialectKonsole {
		return s.shared
	}
	return s.screen().images
}

// AltScreen reports whether the application has switched to the alternate screen.
func (s *KittySim) AltScreen() bool { return s.alt }

// TakeReplies returns the replies the terminal has queued for the application and clears them.
func (s *KittySim) TakeReplies() string {
	out := string(s.replies)
	s.replies = s.replies[:0]
	return out
}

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
	if pid > 0 && (s.Dialect == KittyDialectKitty || !isErr) {
		s.replies = append(s.replies, ",p="...)
		s.replies = strconv.AppendInt(s.replies, pid, 10)
	}
	s.replies = append(s.replies, ';')
	s.replies = append(s.replies, msg...)
	s.replies = append(s.replies, "\x1b\\"...)
}

// Err describes every protocol violation seen so far, or returns nil when the stream was clean.
func (s *KittySim) Err() error {
	if len(s.violations) == 0 {
		return nil
	}
	return errors.New(strings.Join(s.violations, "\n"))
}

// Require fails the test when the stream fed so far contained a protocol violation.
func (s *KittySim) Require(tb TB, phase string) {
	tb.Helper()
	if err := s.Err(); err != nil {
		tb.Fatalf("[%s/%s] kitty graphics stream violations:\n%v", s.Dialect, phase, err)
	}
}

// Consume feeds raw and fails the test when it contained a protocol violation.
func (s *KittySim) Consume(tb TB, phase, raw string) {
	tb.Helper()
	s.Feed(raw)
	s.Require(tb, phase)
}

func (s *KittySim) violate(format string, args ...any) {
	s.violations = append(s.violations, fmt.Sprintf(format, args...))
}

// Placements returns the placements on the active screen, bottom-most first.
func (s *KittySim) Placements() []KittySimPlacement {
	pls := s.screen().placements
	out := make([]KittySimPlacement, len(pls))
	for i, p := range pls {
		out[i] = *p
	}
	return out
}

// PlacementsAt returns the placements covering exactly rect.
func (s *KittySim) PlacementsAt(rect matrix.Rect) []KittySimPlacement {
	var out []KittySimPlacement
	for _, p := range s.screen().placements {
		if p.Rect == rect {
			out = append(out, *p)
		}
	}
	return out
}

// Shown returns one line per placement on the active screen describing what a user sees of it:
// the cells it covers, its stacking order and its visible pixels. The lines are sorted, so two
// terminals showing the same images compare equal whatever image and placement ids, uploads and
// crops were used to get there.
func (s *KittySim) Shown() []string {
	pls := s.screen().placements
	out := make([]string, len(pls))
	for i, p := range pls {
		out[i] = fmt.Sprintf("%+v z=%d %dx%d pixels %016x", p.Rect, p.ZIndex, p.Src.W, p.Src.H, p.Pixels().ContentHash())
	}
	slices.Sort(out)
	return out
}

// PlacementCount returns the number of placements on the active screen.
func (s *KittySim) PlacementCount() int { return len(s.screen().placements) }

// StoredImages returns the number of images the terminal holds in memory.
func (s *KittySim) StoredImages() int { return len(s.store()) }

// StoredBytes returns the decoded size of the images the terminal holds in memory.
func (s *KittySim) StoredBytes() int {
	n := 0
	for _, im := range s.store() {
		n += len(im.pix)
	}
	return n
}

// Feed interprets terminal output. Output outside a synchronized update counts as one frame.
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
					if c >= 0x20 && c != 0x7f {
						s.curX++
					}
					i++
					continue
				}
				_, sz := utf8.DecodeRuneInString(raw[i:])
				s.curX += max(0, matrix.StringWidth(raw[i:i+sz]))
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
		s.closeFrame(!s.feedSync)
	}
}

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

func (s *KittySim) eraseDisplay(scrollback bool) {
	if s.Dialect == KittyDialectKonsole {
		if !scrollback {
			s.removeWhere(func(*KittySimPlacement) bool { return true })
			return
		}
		clear(s.shared)
		if s.alt {
			s.screens[0].placements = nil
		} else {
			s.removeWhere(func(*KittySimPlacement) bool { return true })
		}
		return
	}
	s.removeWhere(func(*KittySimPlacement) bool { return true })
	clear(s.screen().images)
}

func (s *KittySim) switchScreen(toAlt bool) {
	if s.Dialect == KittyDialectKonsole {
		if toAlt {
			if s.alt {
				s.removeWhere(func(*KittySimPlacement) bool { return true })
			} else {
				s.screens[1].placements = nil
			}
		}
		s.setAlt(toAlt)
		return
	}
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

	src := PixelRect{W: im.w, H: im.h}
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
		src = PixelRect{X: x, Y: y, W: w, H: h}
	}

	cellW, cellH := max(1, s.CellWidthPx), max(1, s.CellHeightPx)
	cols, rows := s.intKey(keys, 'c'), s.intKey(keys, 'r')
	natCols := (src.W + cellW - 1) / cellW
	natRows := (src.H + cellH - 1) / cellH
	switch {
	case cols > 0 && rows > 0:
	case s.Dialect == KittyDialectKonsole:
		cols, rows = natCols, natRows
	case cols > 0:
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
		Rect:        matrix.Rect{X: s.curX, Y: s.curY, W: cols, H: rows},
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
		for i, v := range s.vacated {
			if v.rect == np.Rect && sameVisible(v, np) {
				s.violate("image at %+v was moved away or deleted and then re-created there as p=%d inside one frame: the terminal can paint the gap", np.Rect, pid)
				s.vacated = slices.Delete(s.vacated, i, i+1)
				break
			}
		}
	}

	scr := s.screen()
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
		if !bytes.Equal(v.pix[vo:vo+v.src.W*4], p.pix[po:po+v.src.W*4]) {
			return false
		}
	}
	return true
}

func (s *KittySim) konsoleDropCovered() {
	scr := s.screen()
	var cover []matrix.Rect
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

func rectCoveredBy(r matrix.Rect, cover []matrix.Rect) bool {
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
			return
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
