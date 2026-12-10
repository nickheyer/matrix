package render3d

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strconv"
	"unsafe"

	"github.com/nickheyer/matrix/style"
)

type objState struct {
	d      *Decoder
	b      *builder
	v      []Vec3
	vc     []style.Color
	vn     []Vec3
	mats   map[string]style.Color
	cur    style.Color
	corner cornerSet
	idx    []uint32
	fields [][]byte
	used   int64
	shapes bool
	name   string
}

func (d *Decoder) decodeOBJ(data []byte) (*Mesh, error) {
	s := &objState{
		d:    d,
		b:    newBuilder(d.limits()),
		mats: make(map[string]style.Color),
		used: int64(len(data)),
	}
	var joined []byte
	lineNo, start := 0, 0
	for raw := range bytes.Lines(data) {
		lineNo++
		line := bytes.TrimRight(raw, "\r\n")
		if bytes.HasSuffix(line, []byte("\\")) {
			if joined == nil {
				start = lineNo
			}
			joined = append(joined, line[:len(line)-1]...)
			joined = append(joined, ' ')
			continue
		}
		at := lineNo
		if joined != nil {
			line = append(joined, line...)
			joined, at = nil, start
		}
		if err := s.statement(line); err != nil {
			return nil, &DecodeError{Format: FormatOBJ, Line: at, Offset: -1, Err: err}
		}
	}
	if joined != nil {
		if err := s.statement(joined); err != nil {
			return nil, &DecodeError{Format: FormatOBJ, Line: start, Offset: -1, Err: err}
		}
	}
	return s.finish()
}

func (s *objState) finish() (*Mesh, error) {
	if !s.shapes {
		for i, p := range s.v {
			idx, err := s.b.vertex(p)
			if err != nil {
				return nil, &DecodeError{Format: FormatOBJ, Offset: -1, Err: err}
			}
			if s.vc[i].IsSet() {
				s.b.setColor(idx, s.vc[i])
			}
		}
	}
	if len(s.b.pos) == 0 {
		return nil, &DecodeError{Format: FormatOBJ, Offset: -1, Err: errors.New("no vertices")}
	}
	m := s.b.mesh()
	m.Name = s.name
	return m, nil
}

func (s *objState) statement(line []byte) error {
	if i := bytes.IndexByte(line, '#'); i >= 0 {
		line = line[:i]
	}
	s.fields = splitFields(s.fields[:0], line)
	if len(s.fields) == 0 {
		return nil
	}
	args := s.fields[1:]
	switch string(s.fields[0]) {
	case "v":
		return s.position(args)
	case "vn":
		return s.normal(args)
	case "f", "fo":
		return s.face(args)
	case "l":
		return s.polyline(args)
	case "o":
		if s.name == "" {
			s.name = string(bytes.TrimSpace(restAfter(line, s.fields[0])))
		}
	case "usemtl":
		s.cur = s.mats[string(bytes.TrimSpace(restAfter(line, s.fields[0])))]
	case "mtllib":
		s.loadMaterials(bytes.TrimSpace(restAfter(line, s.fields[0])), args)
	}
	return nil
}

func (s *objState) position(args [][]byte) error {
	if len(args) < 3 {
		return fmt.Errorf("vertex needs 3 coordinates, got %d", len(args))
	}
	if len(s.v) >= s.b.lim.MaxVertices {
		return limitErr("vertices", len(s.v)+1, s.b.lim.MaxVertices)
	}
	p, err := parseVec3(args)
	if err != nil {
		return err
	}
	c := style.NoColor
	if len(args) >= 6 {
		rgb, err := parseVec3(args[3:])
		if err != nil {
			return err
		}
		c = unitColor(rgb.X, rgb.Y, rgb.Z, 1)
	}
	s.v = append(s.v, p)
	s.vc = append(s.vc, c)
	return nil
}

func (s *objState) normal(args [][]byte) error {
	if len(args) < 3 {
		return fmt.Errorf("normal needs 3 components, got %d", len(args))
	}
	if len(s.vn) >= s.b.lim.MaxVertices {
		return limitErr("normals", len(s.vn)+1, s.b.lim.MaxVertices)
	}
	n, err := parseVec3(args)
	if err != nil {
		return err
	}
	s.vn = append(s.vn, n)
	return nil
}

func (s *objState) face(args [][]byte) error {
	if len(args) < 2 {
		return fmt.Errorf("face needs at least 3 vertices, got %d", len(args))
	}
	s.shapes = true
	s.idx = s.idx[:0]
	for _, tok := range args {
		idx, err := s.cornerIndex(tok)
		if err != nil {
			return err
		}
		s.idx = append(s.idx, idx)
	}
	if len(s.idx) == 2 {
		s.b.line(s.idx[0], s.idx[1])
		return nil
	}
	return s.b.polygon(s.idx)
}

func (s *objState) polyline(args [][]byte) error {
	s.shapes = true
	var prev uint32
	for i, tok := range args {
		idx, err := s.cornerIndex(tok)
		if err != nil {
			return err
		}
		if i > 0 {
			s.b.line(prev, idx)
		}
		prev = idx
	}
	return nil
}

// cornerIndex resolves a "v", "v/vt", "v//vn" or "v/vt/vn" reference to a mesh vertex.
func (s *objState) cornerIndex(tok []byte) (uint32, error) {
	vTok, rest, _ := bytes.Cut(tok, []byte("/"))
	v, err := resolveIndex(vTok, len(s.v), "vertex")
	if err != nil {
		return 0, err
	}
	n := -1
	if _, nTok, ok := bytes.Cut(rest, []byte("/")); ok && len(nTok) > 0 {
		if n, err = resolveIndex(nTok, len(s.vn), "normal"); err != nil {
			return 0, err
		}
	}
	c := s.vc[v]
	if !c.IsSet() {
		c = s.cur
	}
	key := cornerKey{v: int32(v), n: int32(n), c: c}
	var nrm Vec3
	if n >= 0 {
		nrm = s.vn[n]
	}
	return s.corner.vertex(s.b, key, len(s.v), s.v[v], nrm, n >= 0)
}

func resolveIndex(tok []byte, count int, what string) (int, error) {
	i, err := strconv.Atoi(bytesString(tok))
	if err != nil {
		return 0, fmt.Errorf("bad %s index %q", what, tok)
	}
	switch {
	case i > 0 && i <= count:
		return i - 1, nil
	case i < 0 && -i <= count:
		return count + i, nil
	case i == 0:
		return 0, fmt.Errorf("%s index 0 is invalid (indices start at 1)", what)
	}
	return 0, fmt.Errorf("%s index %d out of range (%d defined)", what, i, count)
}

func (s *objState) loadMaterials(whole []byte, names [][]byte) {
	if s.d.FS == nil || len(whole) == 0 {
		return
	}
	if s.loadMTL(string(whole)) {
		return
	}
	for _, n := range names {
		s.loadMTL(string(n))
	}
}

func (s *objState) loadMTL(name string) bool {
	budget := s.b.lim.MaxBytes - s.used
	data, err := s.d.readRef(name, budget)
	if err != nil {
		return false
	}
	s.used += int64(len(data))
	var current string
	var fields [][]byte
	for raw := range bytes.Lines(data) {
		line := bytes.TrimSpace(raw)
		fields = splitFields(fields[:0], line)
		if len(fields) == 0 {
			continue
		}
		switch string(fields[0]) {
		case "newmtl":
			current = string(bytes.TrimSpace(restAfter(line, fields[0])))
			if _, ok := s.mats[current]; !ok {
				s.mats[current] = style.RGB(204, 204, 204)
			}
		case "Kd":
			if rgb, err := parseVec3(fields[1:]); err == nil && current != "" {
				s.mats[current] = unitColor(rgb.X, rgb.Y, rgb.Z, 1)
			}
		}
	}
	return true
}

// splitFields appends the whitespace-separated fields of line to dst without allocating
// strings.
func splitFields(dst [][]byte, line []byte) [][]byte {
	i := 0
	for i < len(line) {
		for i < len(line) && isSpace(line[i]) {
			i++
		}
		j := i
		for j < len(line) && !isSpace(line[j]) {
			j++
		}
		if j > i {
			dst = append(dst, line[i:j])
		}
		i = j
	}
	return dst
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\v' || c == '\f'
}

// restAfter returns the text of line following field, which must be a subslice of line.
func restAfter(line, field []byte) []byte {
	off := int(uintptr(unsafe.Pointer(unsafe.SliceData(field))) - uintptr(unsafe.Pointer(unsafe.SliceData(line))))
	return line[off+len(field):]
}

func parseVec3(args [][]byte) (Vec3, error) {
	if len(args) < 3 {
		return Vec3{}, fmt.Errorf("expected 3 numbers, got %d", len(args))
	}
	var v [3]float64
	for i := range 3 {
		f, err := parseFloat(args[i])
		if err != nil {
			return Vec3{}, err
		}
		v[i] = f
	}
	return Vec3{v[0], v[1], v[2]}, nil
}

func parseFloat(b []byte) (float64, error) {
	f, err := strconv.ParseFloat(bytesString(b), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("bad number %q", string(b))
	}
	return f, nil
}

// bytesString views b as a string for parsing; b must not change while the string is used.
func bytesString(b []byte) string {
	return unsafe.String(unsafe.SliceData(b), len(b))
}

// unitColor converts 0..1 components (clamped) to an sRGB color.
func unitColor(r, g, b, a float64) style.Color {
	return style.RGBA(unitByte(r), unitByte(g), unitByte(b), unitByte(a))
}

func unitByte(v float64) uint8 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(math.Round(v * 255))
}
