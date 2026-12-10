package render3d

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

const (
	stlHeader = 84
	stlRecord = 50
)

// binarySTLSize reports whether data is exactly as long as the binary STL its header announces.
// An ASCII file can never pass: its count bytes are text, announcing gigabytes.
func binarySTLSize(data []byte) bool {
	if len(data) < stlHeader {
		return false
	}
	n := int64(binary.LittleEndian.Uint32(data[80:84]))
	return int64(len(data)) == stlHeader+stlRecord*n
}

func (d *Decoder) decodeSTL(data []byte) (*Mesh, error) {
	if binarySTLSize(data) {
		return d.decodeBinarySTL(data)
	}
	head := bytes.TrimLeft(data, " \t\r\n")
	if bytes.HasPrefix(head, []byte("solid")) && isText(data[:min(len(data), 1024)]) {
		return d.decodeASCIISTL(data)
	}
	return d.decodeBinarySTL(data)
}

func isText(b []byte) bool {
	for _, c := range b {
		if c < 0x20 && c != '\t' && c != '\n' && c != '\r' && c != '\f' && c != '\v' {
			return false
		}
		if c == 0x7f {
			return false
		}
	}
	return true
}

type welder struct {
	b    *builder
	seen map[[3]float32]uint32
}

func (w *welder) vertex(x, y, z float32) (uint32, error) {
	key := [3]float32{x, y, z}
	if idx, ok := w.seen[key]; ok {
		return idx, nil
	}
	idx, err := w.b.vertex(Vec3{float64(x), float64(y), float64(z)})
	if err != nil {
		return 0, err
	}
	w.seen[key] = idx
	return idx, nil
}

func (d *Decoder) decodeBinarySTL(data []byte) (*Mesh, error) {
	fail := func(off int64, err error) (*Mesh, error) {
		return nil, &DecodeError{Format: FormatSTL, Offset: off, Err: err}
	}
	if len(data) < stlHeader {
		return fail(int64(len(data)), fmt.Errorf("binary header needs %d bytes, file has %d", stlHeader, len(data)))
	}
	n := int64(binary.LittleEndian.Uint32(data[80:84]))
	b := newBuilder(d.limits())
	if n > int64(b.lim.MaxTriangles) {
		return fail(80, limitErr("triangles", int(min(n, math.MaxInt32)), b.lim.MaxTriangles))
	}
	if need := stlHeader + stlRecord*n; int64(len(data)) < need {
		return fail(int64(len(data)), fmt.Errorf("truncated: %d triangles need %d bytes, file has %d", n, need, len(data)))
	}
	if n == 0 {
		return fail(80, errors.New("no triangles"))
	}
	w := welder{b: b, seen: make(map[[3]float32]uint32, min(n, 1<<20))}
	for t := range n {
		off := stlHeader + stlRecord*t
		rec := data[off+12 : off+48]
		var idx [3]uint32
		for k := range 3 {
			x := math.Float32frombits(binary.LittleEndian.Uint32(rec[k*12:]))
			y := math.Float32frombits(binary.LittleEndian.Uint32(rec[k*12+4:]))
			z := math.Float32frombits(binary.LittleEndian.Uint32(rec[k*12+8:]))
			v, err := w.vertex(x, y, z)
			if err != nil {
				return fail(off+12+int64(k)*12, err)
			}
			idx[k] = v
		}
		if err := b.triangle(idx[0], idx[1], idx[2]); err != nil {
			return fail(off, err)
		}
	}
	m := b.mesh()
	m.Name = stlName(data[:80])
	return m, nil
}

func stlName(header []byte) string {
	name := bytes.TrimRight(header, "\x00 ")
	if after, ok := bytes.CutPrefix(name, []byte("solid")); ok {
		name = after
	}
	name = bytes.TrimSpace(name)
	if !isText(name) || len(name) == 0 {
		return ""
	}
	return string(name)
}

func (d *Decoder) decodeASCIISTL(data []byte) (*Mesh, error) {
	b := newBuilder(d.limits())
	w := welder{b: b, seen: make(map[[3]float32]uint32)}
	var (
		fields [][]byte
		loop   []uint32
		inLoop bool
		name   string
		lineNo int
	)
	fail := func(err error) (*Mesh, error) {
		return nil, &DecodeError{Format: FormatSTL, Line: lineNo, Offset: -1, Err: err}
	}
	for raw := range bytes.Lines(data) {
		lineNo++
		fields = splitFields(fields[:0], raw)
		if len(fields) == 0 {
			continue
		}
		switch string(fields[0]) {
		case "solid":
			if name == "" {
				name = string(bytes.TrimSpace(restAfter(raw, fields[0])))
			}
		case "outer":
			inLoop, loop = true, loop[:0]
		case "vertex":
			if !inLoop {
				return fail(errors.New("vertex outside of an outer loop"))
			}
			p, err := parseVec3(fields[1:])
			if err != nil {
				return fail(err)
			}
			v, err := w.vertex(float32(p.X), float32(p.Y), float32(p.Z))
			if err != nil {
				return fail(err)
			}
			loop = append(loop, v)
		case "endloop":
			if !inLoop {
				return fail(errors.New("endloop without outer loop"))
			}
			inLoop = false
			if err := b.polygon(loop); err != nil {
				return fail(err)
			}
		case "facet", "endfacet", "endsolid":
		default:
			return fail(fmt.Errorf("unexpected %q", fields[0]))
		}
	}
	if len(b.tris) == 0 {
		return fail(errors.New("no triangles"))
	}
	m := b.mesh()
	m.Name = name
	return m, nil
}
