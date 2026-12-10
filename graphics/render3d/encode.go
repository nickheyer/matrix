package render3d

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/nickheyer/matrix/style"
)

// Encode writes m as binary little-endian PLY: positions, normals and RGBA colors when present,
// triangles as faces, Edges as an edge element and the name as a comment. Decoding the output
// reproduces m.
func Encode(w io.Writer, m *Mesh) error {
	if err := m.Validate(); err != nil {
		return err
	}
	bw := bufio.NewWriterSize(w, 64<<10)
	posWide := !float32Exact(m.Positions)
	nrmWide := !float32Exact(m.Normals)
	if err := writePLYHeader(bw, m, posWide, nrmWide); err != nil {
		return err
	}
	var rec []byte
	for i, p := range m.Positions {
		rec = appendVec(rec[:0], p, posWide)
		if len(m.Normals) > 0 {
			rec = appendVec(rec, m.Normals[i], nrmWide)
		}
		if len(m.Colors) > 0 {
			c := m.Colors[i]
			r, g, b := c.ResolveRGB()
			a := uint8(255)
			if c.Kind == style.ColorRGB {
				a = c.A
			}
			rec = append(rec, r, g, b, a)
		}
		if _, err := bw.Write(rec); err != nil {
			return err
		}
	}
	for _, t := range m.Triangles {
		rec = append(rec[:0], 3)
		for _, v := range t {
			rec = binary.LittleEndian.AppendUint32(rec, v)
		}
		if _, err := bw.Write(rec); err != nil {
			return err
		}
	}
	for _, e := range m.Edges {
		rec = binary.LittleEndian.AppendUint32(rec[:0], e[0])
		rec = binary.LittleEndian.AppendUint32(rec, e[1])
		if _, err := bw.Write(rec); err != nil {
			return err
		}
	}
	return bw.Flush()
}

func writePLYHeader(w io.Writer, m *Mesh, posWide, nrmWide bool) error {
	var firstErr error
	printf := func(format string, args ...any) {
		if firstErr == nil {
			_, firstErr = fmt.Fprintf(w, format, args...)
		}
	}
	printf("ply\nformat binary_little_endian 1.0\n")
	if m.Name != "" {
		name := strings.NewReplacer("\r", " ", "\n", " ").Replace(m.Name)
		printf("comment %s%s\n", plyNameComment, name)
	}
	printf("element vertex %d\n", len(m.Positions))
	printf("property %[1]s x\nproperty %[1]s y\nproperty %[1]s z\n", plyFloatName(posWide))
	if len(m.Normals) > 0 {
		printf("property %[1]s nx\nproperty %[1]s ny\nproperty %[1]s nz\n", plyFloatName(nrmWide))
	}
	if len(m.Colors) > 0 {
		printf("property uchar red\nproperty uchar green\nproperty uchar blue\nproperty uchar alpha\n")
	}
	printf("element face %d\nproperty list uchar uint vertex_indices\n", len(m.Triangles))
	if len(m.Edges) > 0 {
		printf("element edge %d\nproperty uint vertex1\nproperty uint vertex2\n", len(m.Edges))
	}
	printf("end_header\n")
	return firstErr
}

func plyFloatName(wide bool) string {
	if wide {
		return "double"
	}
	return "float"
}

func float32Exact(vs []Vec3) bool {
	for _, v := range vs {
		for _, c := range [3]float64{v.X, v.Y, v.Z} {
			if float64(float32(c)) != c {
				return false
			}
		}
	}
	return true
}

func appendVec(dst []byte, v Vec3, wide bool) []byte {
	for _, c := range [3]float64{v.X, v.Y, v.Z} {
		if wide {
			dst = binary.LittleEndian.AppendUint64(dst, math.Float64bits(c))
		} else {
			dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(float32(c)))
		}
	}
	return dst
}
