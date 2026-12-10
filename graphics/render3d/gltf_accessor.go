package render3d

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
)

type gltfAccessor struct {
	BufferView    *int            `json:"bufferView"`
	ByteOffset    int             `json:"byteOffset"`
	ComponentType int             `json:"componentType"`
	Normalized    bool            `json:"normalized"`
	Count         int             `json:"count"`
	Type          string          `json:"type"`
	Sparse        json.RawMessage `json:"sparse"`
}

type gltfView struct {
	Buffer     int                        `json:"buffer"`
	ByteOffset int                        `json:"byteOffset"`
	ByteLength int                        `json:"byteLength"`
	ByteStride int                        `json:"byteStride"`
	Extensions map[string]json.RawMessage `json:"extensions"`
}

type gltfBuffer struct {
	URI        string `json:"uri"`
	ByteLength int    `json:"byteLength"`
}

const (
	gltfByte   = 5120
	gltfUByte  = 5121
	gltfShort  = 5122
	gltfUShort = 5123
	gltfUInt   = 5125
	gltfFloat  = 5126
)

func componentSize(t int) int {
	switch t {
	case gltfByte, gltfUByte:
		return 1
	case gltfShort, gltfUShort:
		return 2
	case gltfUInt, gltfFloat:
		return 4
	}
	return 0
}

func typeComponents(t string) int {
	switch t {
	case "SCALAR":
		return 1
	case "VEC2":
		return 2
	case "VEC3":
		return 3
	case "VEC4", "MAT2":
		return 4
	case "MAT3":
		return 9
	case "MAT4":
		return 16
	}
	return 0
}

func (g *gltfDecoder) primitive(p gltfPrimitive, world mat4) error {
	mode := 4
	if p.Mode != nil {
		mode = *p.Mode
	}
	if mode < 4 || mode > 6 {
		return nil
	}
	posIdx, ok := p.Attributes["POSITION"]
	if !ok {
		return errors.New("no POSITION attribute")
	}
	if _, draco := p.Extensions["KHR_draco_mesh_compression"]; draco && !g.hasData(posIdx) {
		return fmt.Errorf("%w: Draco-compressed meshes (KHR_draco_mesh_compression)", ErrUnsupported)
	}
	pos, err := g.floats(posIdx, 3, 3)
	if err != nil {
		return fmt.Errorf("POSITION: %w", err)
	}
	n := len(pos) / 3
	if err := g.b.reserve(len(g.b.pos)+n, 0); err != nil {
		return err
	}
	nrm := g.optionalFloats(p.Attributes, "NORMAL", 3, 3, n)
	col := g.optionalFloats(p.Attributes, "COLOR_0", 3, 4, n)
	indices, err := g.primitiveIndices(p.Indices, n)
	if err != nil {
		return fmt.Errorf("indices: %w", err)
	}
	base, err := g.addVertices(pos, nrm, col, g.baseColor(p.Material), world)
	if err != nil {
		return err
	}
	return g.addTriangles(indices, mode, base, world.det3() < 0)
}

func (g *gltfDecoder) hasData(accessor int) bool {
	if accessor < 0 || accessor >= len(g.doc.Accessors) {
		return false
	}
	return g.doc.Accessors[accessor].BufferView != nil
}

func (g *gltfDecoder) optionalFloats(attrs map[string]int, name string, minC, maxC, n int) []float64 {
	idx, ok := attrs[name]
	if !ok {
		return nil
	}
	vals, err := g.floats(idx, minC, maxC)
	if err != nil || len(vals) == 0 || len(vals)%n != 0 || len(vals)/n < minC {
		return nil
	}
	return vals
}

func (g *gltfDecoder) primitiveIndices(acc *int, n int) ([]uint32, error) {
	if acc == nil {
		out := make([]uint32, n)
		for i := range out {
			out[i] = uint32(i)
		}
		return out, nil
	}
	vals, err := g.floats(*acc, 1, 1)
	if err != nil {
		return nil, err
	}
	out := make([]uint32, len(vals))
	for i, v := range vals {
		if v < 0 || v >= float64(n) {
			return nil, fmt.Errorf("index %v out of range (%d vertices)", v, n)
		}
		out[i] = uint32(v)
	}
	return out, nil
}

func (g *gltfDecoder) addVertices(pos, nrm, col []float64, factor [4]float64, world mat4) (uint32, error) {
	n := len(pos) / 3
	base := uint32(len(g.b.pos))
	nm := world.normalMatrix()
	stride := 0
	if col != nil {
		stride = len(col) / n
	}
	for i := range n {
		idx, err := g.b.vertex(world.point(Vec3{pos[i*3], pos[i*3+1], pos[i*3+2]}))
		if err != nil {
			return 0, err
		}
		if nrm != nil {
			g.b.setNormal(idx, nm.dir(Vec3{nrm[i*3], nrm[i*3+1], nrm[i*3+2]}).Normalize())
		}
		if !g.colors {
			continue
		}
		c := factor
		if col != nil {
			for k := range stride {
				c[k] *= col[i*stride+k]
			}
		}
		g.b.setColor(idx, unitColor(linearToSRGB(c[0]), linearToSRGB(c[1]), linearToSRGB(c[2]), c[3]))
	}
	return base, nil
}

func (g *gltfDecoder) addTriangles(idx []uint32, mode int, base uint32, flip bool) error {
	emit := func(a, b, c uint32) error {
		if flip {
			b, c = c, b
		}
		return g.b.triangle(base+a, base+b, base+c)
	}
	switch mode {
	case 4:
		for i := 0; i+2 < len(idx); i += 3 {
			if err := emit(idx[i], idx[i+1], idx[i+2]); err != nil {
				return err
			}
		}
	case 5:
		for i := 0; i+2 < len(idx); i++ {
			a, b := idx[i], idx[i+1]
			if i%2 == 1 {
				a, b = b, a
			}
			if err := emit(a, b, idx[i+2]); err != nil {
				return err
			}
		}
	case 6:
		for i := 1; i+1 < len(idx); i++ {
			if err := emit(idx[0], idx[i], idx[i+1]); err != nil {
				return err
			}
		}
	}
	return nil
}

// floats reads an accessor as float64 values, converting normalized integers per the glTF
// specification; it requires between minC and maxC components per element.
func (g *gltfDecoder) floats(i, minC, maxC int) ([]float64, error) {
	if i < 0 || i >= len(g.doc.Accessors) {
		return nil, fmt.Errorf("accessor %d does not exist", i)
	}
	a := g.doc.Accessors[i]
	if len(a.Sparse) > 0 && string(a.Sparse) != "null" {
		return nil, fmt.Errorf("%w: sparse accessors (accessor %d)", ErrUnsupported, i)
	}
	comps, size := typeComponents(a.Type), componentSize(a.ComponentType)
	if comps < minC || comps > maxC || size == 0 {
		return nil, fmt.Errorf("accessor %d: unexpected type %s of component type %d", i, a.Type, a.ComponentType)
	}
	limit := g.b.lim.MaxVertices
	if minC == 1 {
		limit = 3 * g.b.lim.MaxTriangles
	}
	if a.Count < 0 || a.Count > limit {
		return nil, fmt.Errorf("%w: accessor %d holds %d elements", ErrLimit, i, a.Count)
	}
	if a.BufferView == nil {
		return make([]float64, a.Count*comps), nil
	}
	data, stride, err := g.viewData(*a.BufferView, a.ByteOffset, a.Count, comps*size)
	if err != nil {
		return nil, fmt.Errorf("accessor %d: %w", i, err)
	}
	out := make([]float64, 0, a.Count*comps)
	for e := range a.Count {
		for c := range comps {
			out = append(out, component(data[e*stride+c*size:], a.ComponentType, a.Normalized))
		}
	}
	return out, nil
}

func component(b []byte, t int, normalized bool) float64 {
	var v, scale float64
	switch t {
	case gltfByte:
		v, scale = float64(int8(b[0])), 127
	case gltfUByte:
		v, scale = float64(b[0]), 255
	case gltfShort:
		v, scale = float64(int16(binary.LittleEndian.Uint16(b))), 32767
	case gltfUShort:
		v, scale = float64(binary.LittleEndian.Uint16(b)), 65535
	case gltfUInt:
		v, scale = float64(binary.LittleEndian.Uint32(b)), math.MaxUint32
	default:
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(b)))
	}
	if !normalized {
		return v
	}
	return max(v/scale, -1)
}

// viewData returns the bytes from an accessor's first element on and the element stride, after
// checking that count elements of elemSize bytes fit inside the buffer view.
func (g *gltfDecoder) viewData(i, offset, count, elemSize int) ([]byte, int, error) {
	if i < 0 || i >= len(g.doc.BufferViews) {
		return nil, 0, fmt.Errorf("buffer view %d does not exist", i)
	}
	v := g.doc.BufferViews[i]
	if _, ok := v.Extensions["EXT_meshopt_compression"]; ok {
		return nil, 0, fmt.Errorf("%w: meshopt-compressed buffers (EXT_meshopt_compression)", ErrUnsupported)
	}
	buf, err := g.buffer(v.Buffer)
	if err != nil {
		return nil, 0, err
	}
	stride := elemSize
	if v.ByteStride > 0 {
		stride = v.ByteStride
	}
	if v.ByteOffset < 0 || v.ByteLength < 0 || v.ByteOffset > len(buf) || v.ByteLength > len(buf)-v.ByteOffset {
		return nil, 0, fmt.Errorf("buffer view %d lies outside buffer %d", i, v.Buffer)
	}
	view := buf[v.ByteOffset : v.ByteOffset+v.ByteLength]
	if count == 0 {
		return nil, stride, nil
	}
	if offset < 0 || stride < elemSize || int64(offset)+int64(stride)*int64(count-1)+int64(elemSize) > int64(len(view)) {
		return nil, 0, fmt.Errorf("%d elements at offset %d overrun buffer view %d", count, offset, i)
	}
	return view[offset:], stride, nil
}

func (g *gltfDecoder) buffer(i int) ([]byte, error) {
	if i < 0 || i >= len(g.doc.Buffers) {
		return nil, fmt.Errorf("buffer %d does not exist", i)
	}
	if g.buffers[i] != nil {
		return g.buffers[i], nil
	}
	uri := g.doc.Buffers[i].URI
	var data []byte
	switch {
	case uri == "":
		if i != 0 || g.bin == nil {
			return nil, fmt.Errorf("buffer %d has no uri and no GLB binary chunk", i)
		}
		data = g.bin
	case strings.HasPrefix(uri, "data:"):
		_, payload, ok := strings.Cut(uri, ";base64,")
		if !ok {
			return nil, fmt.Errorf("buffer %d: data URI is not base64", i)
		}
		decoded, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			return nil, fmt.Errorf("buffer %d: %w", i, err)
		}
		data = decoded
	default:
		name, err := url.PathUnescape(uri)
		if err != nil {
			name = uri
		}
		ref, err := g.d.readRef(name, g.b.lim.MaxBytes-g.used)
		if err != nil {
			return nil, fmt.Errorf("buffer %d: %w", i, err)
		}
		g.used += int64(len(ref))
		data = ref
	}
	if n := g.doc.Buffers[i].ByteLength; n > 0 && n < len(data) {
		data = data[:n]
	}
	g.buffers[i] = data
	return data, nil
}

func linearToSRGB(v float64) float64 {
	if v <= 0.0031308 {
		return 12.92 * v
	}
	return 1.055*math.Pow(v, 1/2.4) - 0.055
}
