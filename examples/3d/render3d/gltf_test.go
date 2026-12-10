package render3d

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickheyer/matrix/style"
)

// gltfDoc builds a one-buffer glTF document. Each accessor is "componentType:type:count:offset"
// over a single buffer view spanning the whole buffer; body is spliced in after the accessors.
func gltfText(buf []byte, accessors []string, body string) string {
	var acc []string
	for _, a := range accessors {
		var ct, count, off int
		var typ string
		fmt.Sscanf(strings.ReplaceAll(a, ":", " "), "%d %s %d %d", &ct, &typ, &count, &off)
		acc = append(acc, fmt.Sprintf(`{"bufferView":0,"byteOffset":%d,"componentType":%d,"count":%d,"type":"%s"}`, off, ct, count, typ))
	}
	return fmt.Sprintf(`{"asset":{"version":"2.0"},
"buffers":[{"byteLength":%d,"uri":"data:application/octet-stream;base64,%s"}],
"bufferViews":[{"buffer":0,"byteLength":%d}],
"accessors":[%s]%s}`, len(buf), base64.StdEncoding.EncodeToString(buf), len(buf), strings.Join(acc, ","), body)
}

func floats(vs ...float32) []byte {
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, vs)
	return b.Bytes()
}

var tetraPos = floats(0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 1)

func tetraDoc(body string) string {
	buf := append(append([]byte{}, tetraPos...), 0, 2, 1, 0, 1, 3, 0, 3, 2, 1, 2, 3)
	return gltfText(buf, []string{"5126:VEC3:4:0", "5121:SCALAR:12:48"}, body)
}

func TestGLTFEmbeddedNodesAndMaterial(t *testing.T) {
	m := load(t, "tri.gltf")
	want := []Vec3{{10, 0, 0}, {12, 0, 0}, {10, 2, 0}}
	if !equalSlices(m.Positions, want) {
		t.Fatalf("positions %v, want %v", m.Positions, want)
	}
	if m.Name != "Triangle" || len(m.Colors) != 3 || m.Colors[0] != style.RGBA(255, 0, 0, 255) {
		t.Fatalf("name %q colors %v", m.Name, m.Colors)
	}
}

func TestGLTFExternalBufferNeedsAFile(t *testing.T) {
	m := load(t, "quad.gltf")
	if len(m.Triangles) != 2 {
		t.Fatalf("strip of 4 gives %d triangles", len(m.Triangles))
	}
	for _, tri := range m.Triangles {
		a, b, c := m.Positions[tri[0]], m.Positions[tri[1]], m.Positions[tri[2]]
		if b.Sub(a).Cross(c.Sub(a)).Z <= 0 {
			t.Fatalf("strip triangle %v is wound backwards", tri)
		}
	}
	_, err := Decode(strings.NewReader(mustRead(t, "testdata/quad.gltf")), FormatGLTF)
	if err == nil || !strings.Contains(err.Error(), "not loaded from a file") {
		t.Fatalf("external buffer from a reader: %v", err)
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "my quad.bin"), []byte(mustRead(t, "testdata/quad.bin")), 0o644)
	doc := strings.Replace(mustRead(t, "testdata/quad.gltf"), `"quad.bin"`, `"my%20quad.bin"`, 1)
	os.WriteFile(filepath.Join(dir, "q.gltf"), []byte(doc), 0o644)
	if _, err := LoadFile(filepath.Join(dir, "q.gltf")); err != nil {
		t.Fatalf("escaped uri: %v", err)
	}
}

func TestGLBInterleavedNormalizedColors(t *testing.T) {
	m := load(t, "box.glb")
	if len(m.Positions) != 24 || len(m.Triangles) != 12 || len(m.Normals) != 24 {
		t.Fatalf("%d vertices, %d triangles, %d normals", len(m.Positions), len(m.Triangles), len(m.Normals))
	}
	if m.Colors[0] != style.RGBA(255, 188, 0, 255) {
		t.Fatalf("COLOR_0 %v, want linear 0.5 green shown as sRGB 188", m.Colors[0])
	}
	lo, hi := m.Bounds()
	if lo.Y != 4 || hi.Y != 6 || m.Name != "Box" {
		t.Fatalf("matrix translation: bounds %v %v name %q", lo, hi, m.Name)
	}
	if v := signedVolume(m); math.Abs(v-8) > 1e-6 {
		t.Fatalf("volume %v", v)
	}
}

func TestGLTFPrimitiveModesAndTransforms(t *testing.T) {
	five := floats(0, 0, 0, 1, 0, 0, 1, 1, 0, 0, 1, 0, -1, 0.5, 0)
	for mode, want := range map[int]int{5: 3, 6: 3, 4: 1} {
		doc := gltfText(five, []string{"5126:VEC3:5:0"}, fmt.Sprintf(`,"meshes":[{"primitives":[{"attributes":{"POSITION":0},"mode":%d}]}]`, mode))
		m, err := decodeString(t, FormatGLTF, doc)
		if err != nil || len(m.Triangles) != want {
			t.Fatalf("mode %d: %v, %d triangles", mode, err, len(m.Triangles))
		}
	}
	mirrored := tetraDoc(`,"meshes":[{"primitives":[{"attributes":{"POSITION":0},"indices":1}]}],"nodes":[{"mesh":0,"scale":[-1,1,1]}]`)
	m, err := decodeString(t, FormatGLTF, mirrored)
	if err != nil || signedVolume(m) <= 0 {
		t.Fatalf("mirrored node: %v, volume %v", err, signedVolume(m))
	}
	instanced := tetraDoc(`,"meshes":[{"primitives":[{"attributes":{"POSITION":0},"indices":1}]}],"nodes":[{"mesh":0},{"mesh":0,"translation":[5,0,0],"rotation":[0,0,0,1]}],"scenes":[{"nodes":[0,1]}]`)
	if m, err := decodeString(t, FormatGLTF, instanced); err != nil || len(m.Triangles) != 8 {
		t.Fatalf("instances: %v", err)
	}
	orphans := tetraDoc(`,"meshes":[{"primitives":[{"attributes":{"POSITION":0},"indices":1}]}],"nodes":[{"children":[1]},{"mesh":0}]`)
	if m, err := decodeString(t, FormatGLTF, orphans); err != nil || len(m.Triangles) != 4 {
		t.Fatalf("scene-less nodes: %v", err)
	}
	bare := tetraDoc(`,"meshes":[{"primitives":[{"attributes":{"POSITION":0},"indices":1,"mode":4}]}]`)
	if m, err := decodeString(t, FormatGLTF, bare); err != nil || len(m.Triangles) != 4 {
		t.Fatalf("node-less meshes: %v", err)
	}
}

func TestGLTFComponentTypes(t *testing.T) {
	var buf bytes.Buffer
	binary.Write(&buf, binary.LittleEndian, []int16{0, 0, 0, 32767, 0, 0, 0, -32768, 0, 0})
	binary.Write(&buf, binary.LittleEndian, []uint8{0, 0, 0, 0, 255, 0, 0, 0, 0, 255, 0, 0})
	binary.Write(&buf, binary.LittleEndian, floats(0.5, 0.5, 0.5, 1, 1, 1, 0, 0, 0))
	binary.Write(&buf, binary.LittleEndian, []int8{0, 0, 127, 0, 0, 127, 0, 0, -128, 0, 0, 0})
	doc := gltfText(buf.Bytes(), []string{"5122:VEC3:3:0", "5121:VEC4:3:20", "5126:VEC3:3:32", "5120:VEC3:3:68"}, "")
	doc = strings.ReplaceAll(doc, `"componentType":512`, `"normalized":true,"componentType":512`)
	doc = strings.Replace(doc, `"normalized":true,"componentType":5126`, `"componentType":5126`, 1)
	cases := []struct {
		attrs string
		check func(*Mesh) bool
	}{
		{`"NORMAL":3`, func(m *Mesh) bool { return len(m.Normals) == 3 && m.Normals[2] == (Vec3{0, 0, -1}) }},
		{`"COLOR_0":2`, func(m *Mesh) bool { return m.Colors[0] == style.RGBA(188, 188, 188, 255) }},
		{`"COLOR_0":1`, func(m *Mesh) bool { return m.Colors[1] == style.RGBA(255, 0, 0, 0) }},
	}
	for _, c := range cases {
		src := strings.TrimSuffix(doc, "}") + `,"meshes":[{"primitives":[{"attributes":{"POSITION":0,` + c.attrs + `}}]}]}`
		m, err := decodeString(t, FormatGLTF, src)
		if err != nil {
			t.Fatalf("%s: %v", c.attrs, err)
		}
		if m.Positions[1] != (Vec3{1, 0, 0}) || m.Positions[2] != (Vec3{0, -1, 0}) {
			t.Fatalf("normalized shorts read as %v", m.Positions)
		}
		if !c.check(m) {
			t.Fatalf("%s not applied: normals %v colors %v", c.attrs, m.Normals, m.Colors)
		}
	}
	zeros := gltfText(tetraPos, nil, `,"accessors":[{"componentType":5126,"count":3,"type":"VEC3"}],"meshes":[{"primitives":[{"attributes":{"POSITION":0}}]}]`)
	zeros = strings.Replace(zeros, `"accessors":[],`, "", 1)
	if m, err := decodeString(t, FormatGLTF, zeros); err != nil || len(m.Positions) != 3 {
		t.Fatalf("accessor without a buffer view: %v", err)
	}
}

func TestGLTFUnsupportedFeatures(t *testing.T) {
	prim := `,"meshes":[{"primitives":[{"attributes":{"POSITION":0},"indices":1}]}]`
	cases := map[string]string{
		"Draco-compressed":          tetraDoc(prim + `,"extensionsRequired":["KHR_draco_mesh_compression"]`),
		"meshopt-compressed":        tetraDoc(prim + `,"extensionsRequired":["EXT_meshopt_compression"]`),
		"sparse accessors":          strings.Replace(tetraDoc(prim), `"type":"VEC3"}`, `"type":"VEC3","sparse":{"count":1}}`, 1),
		"glTF version \"1.0\"":      strings.Replace(tetraDoc(prim), `"2.0"`, `"1.0"`, 1),
		"meshopt-compressed buffer": strings.Replace(tetraDoc(prim), `"bufferViews":[{"buffer":0,`, `"bufferViews":[{"extensions":{"EXT_meshopt_compression":{}},"buffer":0,`, 1),
	}
	for want, doc := range cases {
		_, err := decodeString(t, FormatGLTF, doc)
		if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), strings.TrimSuffix(want, " buffer")) {
			t.Errorf("%s: %v", want, err)
		}
	}
	draco := strings.Replace(tetraDoc(`,"meshes":[{"primitives":[{"attributes":{"POSITION":2},"extensions":{"KHR_draco_mesh_compression":{}}}]}]`),
		`"accessors":[`, `"accessors":[{"componentType":5126,"count":3,"type":"VEC3"},{"componentType":5126,"count":3,"type":"VEC3"},{"componentType":5126,"count":3,"type":"VEC3"},`, 1)
	if _, err := decodeString(t, FormatGLTF, draco); err == nil {
		t.Fatal("draco primitive without data decoded")
	}
	dracoOnly := tetraDoc(`,"meshes":[{"primitives":[{"attributes":{"POSITION":2},"extensions":{"KHR_draco_mesh_compression":{}}}]}]`)
	dracoOnly = strings.Replace(dracoOnly, `"accessors":[`, `"accessors":[{"componentType":5126,"count":3,"type":"VEC3"},`, 1)
	dracoOnly = strings.Replace(dracoOnly, `"POSITION":2`, `"POSITION":0`, 1)
	if _, err := decodeString(t, FormatGLTF, dracoOnly); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("draco primitive: %v", err)
	}
}

func TestGLTFErrors(t *testing.T) {
	prim := func(p string) string { return tetraDoc(`,"meshes":[{"primitives":[` + p + `]}]`) }
	cases := map[string]string{
		"no POSITION attribute":        prim(`{"attributes":{}}`),
		"accessor 7 does not exist":    prim(`{"attributes":{"POSITION":7}}`),
		"index 3 out of range":         strings.Replace(prim(`{"attributes":{"POSITION":0},"indices":1}`), `"count":4,`, `"count":3,`, 1),
		"no triangle primitives":       prim(`{"attributes":{"POSITION":0},"mode":0}`),
		"node 0: the node hierarchy":   tetraDoc(`,"nodes":[{"children":[1]},{"children":[0]}],"scenes":[{"nodes":[0]}]`),
		"node 5 does not exist":        tetraDoc(`,"nodes":[{"children":[5]}],"scenes":[{"nodes":[0]}]`),
		"mesh 3 does not exist":        tetraDoc(`,"nodes":[{"mesh":3}],"scenes":[{"nodes":[0]}]`),
		"overrun buffer view 0":        strings.Replace(prim(`{"attributes":{"POSITION":0}}`), `"count":4,`, `"count":40,`, 1),
		"unexpected type VEC2":         strings.Replace(prim(`{"attributes":{"POSITION":0}}`), `"VEC3"`, `"VEC2"`, 1),
		"buffer view 0 lies outside":   strings.Replace(prim(`{"attributes":{"POSITION":0}}`), `"bufferViews":[{"buffer":0,"byteLength":60}`, `"bufferViews":[{"buffer":0,"byteLength":600}`, 1),
		"buffer view 4 does not exist": strings.Replace(prim(`{"attributes":{"POSITION":0}}`), `"bufferView":0,`, `"bufferView":4,`, 1),
		"buffer 2 does not exist":      strings.Replace(prim(`{"attributes":{"POSITION":0}}`), `{"buffer":0,`, `{"buffer":2,`, 1),
		"data URI is not base64":       strings.Replace(prim(`{"attributes":{"POSITION":0}}`), `;base64,`, `,`, 1),
		"illegal base64":               strings.Replace(prim(`{"attributes":{"POSITION":0}}`), `;base64,`, `;base64,!!`, 1),
		"has no uri and no GLB":        strings.Replace(prim(`{"attributes":{"POSITION":0}}`), `"uri":`, `"x":`, 1),
		"holds -1 elements":            strings.Replace(prim(`{"attributes":{"POSITION":0}}`), `"count":4,`, `"count":-1,`, 1),
		"the scene visits more than":   chainDoc(),
		"unexpected end of JSON":       `{"asset":`,
		"cannot unmarshal":             `{"asset":{"version":2}}`,
	}
	for want, doc := range cases {
		mustFail(t, FormatGLTF, doc, want)
	}
	var de *DecodeError
	if _, err := decodeString(t, FormatGLTF, `{"asset": nope}`); !errors.As(err, &de) || de.Offset <= 0 {
		t.Fatalf("syntax error offset: %v", err)
	}
}

// chainDoc is a node graph whose every node lists the next twice: a tiny file whose
// traversal doubles per level.
func chainDoc() string {
	var nodes []string
	for i := range 40 {
		nodes = append(nodes, fmt.Sprintf(`{"children":[%d,%d]}`, i+1, i+1))
	}
	nodes = append(nodes, `{"mesh":0}`)
	return tetraDoc(`,"meshes":[{"primitives":[{"attributes":{"POSITION":0},"indices":1}]}],"nodes":[` + strings.Join(nodes, ",") + `],"scenes":[{"nodes":[0]}]`)
}

func glbBytes(json, bin []byte, version uint32) []byte {
	for len(json)%4 != 0 {
		json = append(json, ' ')
	}
	var b bytes.Buffer
	total := 12 + 8 + len(json)
	if bin != nil {
		total += 8 + len(bin)
	}
	binary.Write(&b, binary.LittleEndian, []uint32{glbMagic, version, uint32(total), uint32(len(json)), glbChunkJSON})
	b.Write(json)
	if bin != nil {
		binary.Write(&b, binary.LittleEndian, []uint32{uint32(len(bin)), glbChunkBIN})
		b.Write(bin)
	}
	return b.Bytes()
}

func TestGLBContainerErrors(t *testing.T) {
	doc := []byte(`{"asset":{"version":"2.0"},"buffers":[{"byteLength":48}],"bufferViews":[{"buffer":0,"byteLength":48}],"accessors":[{"bufferView":0,"componentType":5126,"count":3,"type":"VEC3"}],"meshes":[{"primitives":[{"attributes":{"POSITION":0}}]}]}`)
	if m, err := Decode(bytes.NewReader(glbBytes(doc, tetraPos, 2)), FormatAuto); err != nil || len(m.Triangles) != 1 {
		t.Fatalf("minimal GLB: %v", err)
	}
	cases := map[string][]byte{
		"truncated GLB header":  glbBytes(doc, nil, 2)[:16],
		"GLB version 1":         glbBytes(doc, tetraPos, 1),
		"has no uri and no GLB": glbBytes(doc, nil, 2),
		"GLB has no JSON chunk": append(glbBytes(nil, nil, 2)[:12:12], 0, 0, 0, 0, 1, 2, 3, 4),
		"overruns the file":     append(binary.LittleEndian.AppendUint32(glbBytes(doc, nil, 2)[:12:12], 9999), glbBytes(doc, nil, 2)[16:]...),
	}
	for want, data := range cases {
		_, err := Decode(bytes.NewReader(data), FormatGLTF)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}
