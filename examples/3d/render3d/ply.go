package render3d

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/nickheyer/matrix/style"
)

const (
	plyMaxElements   = 64
	plyMaxProperties = 256
	plyNameComment   = "matrix3d-name "
)

type plyType uint8

const (
	plyInvalid plyType = iota
	plyInt8
	plyUint8
	plyInt16
	plyUint16
	plyInt32
	plyUint32
	plyFloat32
	plyFloat64
)

var plyTypes = map[string]plyType{
	"char": plyInt8, "int8": plyInt8, "uchar": plyUint8, "uint8": plyUint8,
	"short": plyInt16, "int16": plyInt16, "ushort": plyUint16, "uint16": plyUint16,
	"int": plyInt32, "int32": plyInt32, "uint": plyUint32, "uint32": plyUint32,
	"float": plyFloat32, "float32": plyFloat32, "double": plyFloat64, "float64": plyFloat64,
}

func (t plyType) size() int {
	switch t {
	case plyInt8, plyUint8:
		return 1
	case plyInt16, plyUint16:
		return 2
	case plyInt32, plyUint32, plyFloat32:
		return 4
	case plyFloat64:
		return 8
	}
	return 0
}

func (t plyType) float() bool { return t == plyFloat32 || t == plyFloat64 }

// unit scales an integer color channel to 0..1.
func (t plyType) unit(v float64) float64 {
	switch t {
	case plyFloat32, plyFloat64:
		return v
	case plyInt16, plyUint16:
		return v / 65535
	}
	return v / 255
}

type plyProp struct {
	name  string
	typ   plyType
	count plyType
	list  bool
}

type plyElem struct {
	name  string
	count int64
	props []plyProp
}

type plyHeader struct {
	ascii bool
	order binary.ByteOrder
	elems []plyElem
	name  string
	size  int
	lines int
}

type plyReader struct {
	data  []byte
	pos   int
	ascii bool
	order binary.ByteOrder
	line  int
}

type plyFaces struct {
	start []int
	idx   []uint32
}

func (d *Decoder) decodePLY(data []byte) (*Mesh, error) {
	h, err := parsePLYHeader(data)
	if err != nil {
		return nil, err
	}
	r := &plyReader{data: data, pos: h.size, ascii: h.ascii, order: h.order, line: h.lines + 1}
	b := newBuilder(d.limits())
	var faces plyFaces
	for _, el := range h.elems {
		if err := r.element(b, &faces, el); err != nil {
			return nil, r.wrap(err)
		}
	}
	if err := faces.emit(b); err != nil {
		return nil, &DecodeError{Format: FormatPLY, Offset: -1, Err: err}
	}
	m := b.mesh()
	m.Name = h.name
	return m, nil
}

func parsePLYHeader(data []byte) (*plyHeader, error) {
	h := &plyHeader{}
	fail := func(line int, format string, args ...any) (*plyHeader, error) {
		return nil, &DecodeError{Format: FormatPLY, Line: line, Offset: -1, Err: fmt.Errorf(format, args...)}
	}
	pos, lineNo, sawFormat := 0, 0, false
	for {
		end := bytes.IndexByte(data[pos:], '\n')
		if end < 0 {
			return fail(lineNo+1, "header has no end_header line")
		}
		line := strings.TrimRight(string(data[pos:pos+end]), "\r")
		pos += end + 1
		lineNo++
		fields := strings.Fields(line)
		if lineNo == 1 {
			if len(fields) != 1 || fields[0] != "ply" {
				return fail(1, "missing ply magic")
			}
			continue
		}
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "end_header":
			if !sawFormat {
				return fail(lineNo, "header has no format line")
			}
			h.size, h.lines = pos, lineNo
			return h, nil
		case "format":
			if err := h.format(fields); err != nil {
				return fail(lineNo, "%v", err)
			}
			sawFormat = true
		case "element":
			if err := h.element(fields); err != nil {
				return fail(lineNo, "%v", err)
			}
		case "property":
			if err := h.property(fields); err != nil {
				return fail(lineNo, "%v", err)
			}
		case "comment":
			if rest, ok := strings.CutPrefix(line, "comment "+plyNameComment); ok {
				h.name = rest
			}
		case "obj_info":
		default:
			return fail(lineNo, "unknown header keyword %q", fields[0])
		}
	}
}

func (h *plyHeader) format(fields []string) error {
	if len(fields) < 2 {
		return errors.New("format line needs an encoding")
	}
	switch fields[1] {
	case "ascii":
		h.ascii = true
	case "binary_little_endian":
		h.order = binary.LittleEndian
	case "binary_big_endian":
		h.order = binary.BigEndian
	default:
		return fmt.Errorf("unknown encoding %q", fields[1])
	}
	if len(fields) > 2 && fields[2] != "1.0" {
		return fmt.Errorf("%w: PLY version %s", ErrUnsupported, fields[2])
	}
	return nil
}

func (h *plyHeader) element(fields []string) error {
	if len(fields) != 3 {
		return errors.New("element line needs a name and a count")
	}
	if len(h.elems) >= plyMaxElements {
		return fmt.Errorf("more than %d elements", plyMaxElements)
	}
	n, err := strconv.ParseInt(fields[2], 10, 64)
	if err != nil || n < 0 {
		return fmt.Errorf("bad element count %q", fields[2])
	}
	h.elems = append(h.elems, plyElem{name: fields[1], count: n})
	return nil
}

func (h *plyHeader) property(fields []string) error {
	if len(h.elems) == 0 {
		return errors.New("property before any element")
	}
	el := &h.elems[len(h.elems)-1]
	if len(el.props) >= plyMaxProperties {
		return fmt.Errorf("more than %d properties", plyMaxProperties)
	}
	if len(fields) == 5 && fields[1] == "list" {
		ct, it := plyTypes[fields[2]], plyTypes[fields[3]]
		if ct == plyInvalid || it == plyInvalid || ct.float() {
			return fmt.Errorf("bad list property types %q %q", fields[2], fields[3])
		}
		el.props = append(el.props, plyProp{name: fields[4], typ: it, count: ct, list: true})
		return nil
	}
	if len(fields) != 3 {
		return errors.New("property line needs a type and a name")
	}
	t := plyTypes[fields[1]]
	if t == plyInvalid {
		return fmt.Errorf("unknown property type %q", fields[1])
	}
	el.props = append(el.props, plyProp{name: fields[2], typ: t})
	return nil
}

func (r *plyReader) wrap(err error) error {
	var de *DecodeError
	if errors.As(err, &de) {
		return err
	}
	if r.ascii {
		return &DecodeError{Format: FormatPLY, Line: r.line, Offset: -1, Err: err}
	}
	return &DecodeError{Format: FormatPLY, Offset: int64(r.pos), Err: err}
}

func (r *plyReader) element(b *builder, faces *plyFaces, el plyElem) error {
	if len(el.props) == 0 || el.count == 0 {
		return nil
	}
	if !r.ascii && el.count > int64(len(r.data)-r.pos) {
		return fmt.Errorf("element %q announces %d records but only %d bytes remain", el.name, el.count, len(r.data)-r.pos)
	}
	switch el.name {
	case "vertex":
		return r.vertices(b, el)
	case "face":
		return r.faces(b, faces, el)
	case "edge":
		return r.edges(b, el)
	}
	for range el.count {
		for _, p := range el.props {
			if _, err := r.prop(p, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

type plyVertexMap struct {
	pos, nrm [3]int
	col      [4]int
	hasN     bool
	colors   int
}

func vertexLayout(props []plyProp) plyVertexMap {
	m := plyVertexMap{pos: [3]int{-1, -1, -1}, nrm: [3]int{-1, -1, -1}, col: [4]int{-1, -1, -1, -1}}
	for i, p := range props {
		if p.list {
			continue
		}
		switch p.name {
		case "x":
			m.pos[0] = i
		case "y":
			m.pos[1] = i
		case "z":
			m.pos[2] = i
		case "nx":
			m.nrm[0] = i
		case "ny":
			m.nrm[1] = i
		case "nz":
			m.nrm[2] = i
		case "red", "r", "diffuse_red":
			m.col[0] = i
		case "green", "g", "diffuse_green":
			m.col[1] = i
		case "blue", "b", "diffuse_blue":
			m.col[2] = i
		case "alpha", "a", "diffuse_alpha":
			m.col[3] = i
		}
	}
	m.hasN = m.nrm[0] >= 0 && m.nrm[1] >= 0 && m.nrm[2] >= 0
	if m.col[0] >= 0 && m.col[1] >= 0 && m.col[2] >= 0 {
		m.colors = 3
		if m.col[3] >= 0 {
			m.colors = 4
		}
	}
	return m
}

func (r *plyReader) vertices(b *builder, el plyElem) error {
	if err := b.reserve(int(min(el.count, math.MaxInt32)), 0); err != nil {
		return err
	}
	lay := vertexLayout(el.props)
	if lay.pos[0] < 0 || lay.pos[1] < 0 || lay.pos[2] < 0 {
		return errors.New("vertex element lacks x, y or z")
	}
	vals := make([]float64, len(el.props))
	for range el.count {
		for i, p := range el.props {
			v, err := r.prop(p, nil)
			if err != nil {
				return err
			}
			vals[i] = v
		}
		idx, err := b.vertex(Vec3{vals[lay.pos[0]], vals[lay.pos[1]], vals[lay.pos[2]]})
		if err != nil {
			return err
		}
		if lay.hasN {
			b.setNormal(idx, Vec3{vals[lay.nrm[0]], vals[lay.nrm[1]], vals[lay.nrm[2]]})
		}
		if lay.colors > 0 {
			b.setColor(idx, plyColor(el.props, lay, vals))
		}
	}
	return nil
}

func plyColor(props []plyProp, lay plyVertexMap, vals []float64) style.Color {
	ch := func(k int) float64 { return props[lay.col[k]].typ.unit(vals[lay.col[k]]) }
	a := 1.0
	if lay.colors == 4 {
		a = ch(3)
	}
	return unitColor(ch(0), ch(1), ch(2), a)
}

func (r *plyReader) faces(b *builder, faces *plyFaces, el plyElem) error {
	if err := b.reserve(0, int(min(el.count, math.MaxInt32))); err != nil {
		return err
	}
	list := -1
	for i, p := range el.props {
		if p.list && (p.name == "vertex_indices" || p.name == "vertex_index" || list < 0) {
			list = i
		}
	}
	if list < 0 {
		return errors.New("face element has no vertex index list")
	}
	for range el.count {
		for i, p := range el.props {
			if err := r.faceProp(p, i == list, faces); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *plyReader) faceProp(p plyProp, indices bool, faces *plyFaces) error {
	if !indices {
		_, err := r.prop(p, nil)
		return err
	}
	faces.start = append(faces.start, len(faces.idx))
	_, err := r.prop(p, faces)
	return err
}

func (r *plyReader) edges(b *builder, el plyElem) error {
	a, c := -1, -1
	for i, p := range el.props {
		switch {
		case p.list:
		case p.name == "vertex1" || p.name == "v1":
			a = i
		case p.name == "vertex2" || p.name == "v2":
			c = i
		}
	}
	vals := make([]float64, len(el.props))
	for range el.count {
		for i, p := range el.props {
			v, err := r.prop(p, nil)
			if err != nil {
				return err
			}
			vals[i] = v
		}
		if a < 0 || c < 0 {
			continue
		}
		i, j, err := edgeEnds(vals[a], vals[c], len(b.pos))
		if err != nil {
			return err
		}
		b.line(i, j)
	}
	return nil
}

func edgeEnds(a, c float64, n int) (uint32, uint32, error) {
	if a < 0 || c < 0 || a >= float64(n) || c >= float64(n) || a != math.Trunc(a) || c != math.Trunc(c) {
		return 0, 0, fmt.Errorf("edge %v-%v out of range (%d vertices)", a, c, n)
	}
	return uint32(a), uint32(c), nil
}

// prop reads one property value; a list is read into faces when it is non-nil and skipped
// otherwise.
func (r *plyReader) prop(p plyProp, faces *plyFaces) (float64, error) {
	if !p.list {
		return r.value(p.typ)
	}
	n, err := r.value(p.count)
	if err != nil {
		return 0, err
	}
	if n < 0 || n != math.Trunc(n) || n > float64(len(r.data)-r.pos) {
		return 0, fmt.Errorf("bad list length %v", n)
	}
	for range int(n) {
		v, err := r.value(p.typ)
		if err != nil {
			return 0, err
		}
		if faces == nil {
			continue
		}
		if v < 0 || v > math.MaxUint32 || v != math.Trunc(v) {
			return 0, fmt.Errorf("bad vertex index %v", v)
		}
		faces.idx = append(faces.idx, uint32(v))
	}
	return n, nil
}

func (r *plyReader) value(t plyType) (float64, error) {
	if r.ascii {
		return r.asciiValue(t)
	}
	n := t.size()
	if r.pos+n > len(r.data) {
		return 0, errors.New("unexpected end of data")
	}
	b := r.data[r.pos : r.pos+n]
	r.pos += n
	switch t {
	case plyInt8:
		return float64(int8(b[0])), nil
	case plyUint8:
		return float64(b[0]), nil
	case plyInt16:
		return float64(int16(r.order.Uint16(b))), nil
	case plyUint16:
		return float64(r.order.Uint16(b)), nil
	case plyInt32:
		return float64(int32(r.order.Uint32(b))), nil
	case plyUint32:
		return float64(r.order.Uint32(b)), nil
	case plyFloat32:
		return float64(math.Float32frombits(r.order.Uint32(b))), nil
	}
	return math.Float64frombits(r.order.Uint64(b)), nil
}

func (r *plyReader) asciiValue(t plyType) (float64, error) {
	last := r.line
	for r.pos < len(r.data) && isSpace(r.data[r.pos]) {
		if r.data[r.pos] == '\n' {
			r.line++
		}
		r.pos++
	}
	start := r.pos
	for r.pos < len(r.data) && !isSpace(r.data[r.pos]) {
		r.pos++
	}
	if start == r.pos {
		r.line = last
		return 0, errors.New("unexpected end of data")
	}
	tok := r.data[start:r.pos]
	if t.float() {
		return parseFloat(tok)
	}
	v, err := strconv.ParseInt(bytesString(tok), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("bad integer %q", string(tok))
	}
	return float64(v), nil
}

func (f *plyFaces) emit(b *builder) error {
	n := uint32(len(b.pos))
	for i, s := range f.start {
		end := len(f.idx)
		if i+1 < len(f.start) {
			end = f.start[i+1]
		}
		face := f.idx[s:end]
		for _, v := range face {
			if v >= n {
				return fmt.Errorf("face %d references vertex %d of %d", i, v, n)
			}
		}
		if err := b.polygon(face); err != nil {
			return err
		}
	}
	return nil
}
