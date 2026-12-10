package render3d

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"

	"github.com/nickheyer/matrix/style"
)

type offState struct {
	b       *builder
	normals bool
	colors  bool
	v       []Vec3
	vn      []Vec3
	vc      []style.Color
	corner  cornerSet
	idx     []uint32
	fields  [][]byte
}

func (d *Decoder) decodeOFF(data []byte) (*Mesh, error) {
	s := &offState{b: newBuilder(d.limits())}
	lineNo := 0
	next := func() ([][]byte, bool) {
		for len(data) > 0 {
			line := data
			if i := bytes.IndexByte(data, '\n'); i >= 0 {
				line, data = data[:i], data[i+1:]
			} else {
				data = nil
			}
			lineNo++
			if i := bytes.IndexByte(line, '#'); i >= 0 {
				line = line[:i]
			}
			if s.fields = splitFields(s.fields[:0], line); len(s.fields) > 0 {
				return s.fields, true
			}
		}
		return nil, false
	}
	fail := func(err error) (*Mesh, error) {
		return nil, &DecodeError{Format: FormatOFF, Line: lineNo, Offset: -1, Err: err}
	}
	nv, nf, err := s.header(next)
	if err != nil {
		return fail(err)
	}
	for range nv {
		fields, ok := next()
		if !ok {
			return fail(fmt.Errorf("file ends after %d of %d vertices", len(s.v), nv))
		}
		if err := s.vertex(fields); err != nil {
			return fail(err)
		}
	}
	for i := range nf {
		fields, ok := next()
		if !ok {
			return fail(fmt.Errorf("file ends after %d of %d faces", i, nf))
		}
		if err := s.face(fields); err != nil {
			return fail(err)
		}
	}
	if nf == 0 {
		for i := range s.v {
			if _, err := s.corner1(i, style.NoColor); err != nil {
				return fail(err)
			}
		}
	}
	return s.b.mesh(), nil
}

func (s *offState) header(next func() ([][]byte, bool)) (int, int, error) {
	fields, ok := next()
	if !ok {
		return 0, 0, errors.New("empty file")
	}
	switch string(fields[0]) {
	case "OFF":
	case "COFF":
		s.colors = true
	case "NOFF":
		s.normals = true
	case "CNOFF", "NCOFF":
		s.colors, s.normals = true, true
	default:
		return 0, 0, fmt.Errorf("missing OFF keyword, found %q", fields[0])
	}
	counts := fields[1:]
	if len(counts) == 0 {
		if counts, ok = next(); !ok {
			return 0, 0, errors.New("missing vertex and face counts")
		}
	}
	if len(counts) < 2 {
		return 0, 0, errors.New("counts line needs vertex and face counts")
	}
	nv, err1 := strconv.Atoi(bytesString(counts[0]))
	nf, err2 := strconv.Atoi(bytesString(counts[1]))
	if err1 != nil || err2 != nil || nv < 0 || nf < 0 {
		return 0, 0, fmt.Errorf("bad counts %q %q", counts[0], counts[1])
	}
	if err := s.b.reserve(nv, nf); err != nil {
		return 0, 0, err
	}
	return nv, nf, nil
}

func (s *offState) vertex(fields [][]byte) error {
	p, err := parseVec3(fields)
	if err != nil {
		return err
	}
	rest := fields[3:]
	n := Vec3{}
	if s.normals {
		if n, err = parseVec3(rest); err != nil {
			return err
		}
		rest = rest[3:]
	}
	c := style.NoColor
	if s.colors {
		if c, err = parseOFFColor(rest); err != nil {
			return err
		}
	}
	s.v = append(s.v, p)
	s.vn = append(s.vn, n)
	s.vc = append(s.vc, c)
	return nil
}

func (s *offState) face(fields [][]byte) error {
	n, err := strconv.Atoi(bytesString(fields[0]))
	if err != nil || n < 0 || n > len(fields)-1 {
		return fmt.Errorf("bad face vertex count %q", fields[0])
	}
	fc := style.NoColor
	if extra := fields[1+n:]; len(extra) >= 3 {
		if fc, err = parseOFFColor(extra); err != nil {
			return err
		}
	}
	s.idx = s.idx[:0]
	for _, tok := range fields[1 : 1+n] {
		v, err := strconv.Atoi(bytesString(tok))
		if err != nil || v < 0 || v >= len(s.v) {
			return fmt.Errorf("face vertex %q out of range (%d vertices)", tok, len(s.v))
		}
		idx, err := s.corner1(v, fc)
		if err != nil {
			return err
		}
		s.idx = append(s.idx, idx)
	}
	if n < 3 {
		return fmt.Errorf("face needs at least 3 vertices, got %d", n)
	}
	return s.b.polygon(s.idx)
}

func (s *offState) corner1(v int, fc style.Color) (uint32, error) {
	c := s.vc[v]
	if !c.IsSet() {
		c = fc
	}
	key := cornerKey{v: int32(v), n: -1, c: c}
	return s.corner.vertex(s.b, key, len(s.v), s.v[v], s.vn[v], s.normals)
}

// parseOFFColor reads "r g b [a]" as integers 0..255 or floats 0..1.
func parseOFFColor(fields [][]byte) (style.Color, error) {
	if len(fields) < 3 {
		return style.NoColor, fmt.Errorf("color needs 3 components, got %d", len(fields))
	}
	n := min(len(fields), 4)
	ints := true
	for _, f := range fields[:n] {
		if bytes.ContainsAny(f, ".eE") {
			ints = false
		}
	}
	ch := [4]float64{1, 1, 1, 1}
	for i, f := range fields[:n] {
		v, err := parseFloat(f)
		if err != nil {
			return style.NoColor, err
		}
		if ints {
			v /= 255
		}
		ch[i] = v
	}
	return unitColor(ch[0], ch[1], ch[2], ch[3]), nil
}
