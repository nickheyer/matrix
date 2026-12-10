package render3d

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	glbMagic     = 0x46546C67
	glbChunkJSON = 0x4E4F534A
	glbChunkBIN  = 0x004E4942
	gltfMaxNodes = 1 << 20
	gltfMaxDepth = 256
)

type gltfDoc struct {
	Asset struct {
		Version string `json:"version"`
	} `json:"asset"`
	Scene  *int `json:"scene"`
	Scenes []struct {
		Nodes []int `json:"nodes"`
	} `json:"scenes"`
	Nodes              []gltfNode     `json:"nodes"`
	Meshes             []gltfMesh     `json:"meshes"`
	Accessors          []gltfAccessor `json:"accessors"`
	BufferViews        []gltfView     `json:"bufferViews"`
	Buffers            []gltfBuffer   `json:"buffers"`
	Materials          []gltfMaterial `json:"materials"`
	ExtensionsRequired []string       `json:"extensionsRequired"`
}

type gltfNode struct {
	Mesh        *int      `json:"mesh"`
	Children    []int     `json:"children"`
	Matrix      []float64 `json:"matrix"`
	Translation []float64 `json:"translation"`
	Rotation    []float64 `json:"rotation"`
	Scale       []float64 `json:"scale"`
}

type gltfMesh struct {
	Name       string          `json:"name"`
	Primitives []gltfPrimitive `json:"primitives"`
}

type gltfPrimitive struct {
	Attributes map[string]int             `json:"attributes"`
	Indices    *int                       `json:"indices"`
	Mode       *int                       `json:"mode"`
	Material   *int                       `json:"material"`
	Extensions map[string]json.RawMessage `json:"extensions"`
}

type gltfMaterial struct {
	PBR struct {
		BaseColorFactor []float64 `json:"baseColorFactor"`
	} `json:"pbrMetallicRoughness"`
}

// gltfDecoder holds the state of one glTF decode.
type gltfDecoder struct {
	d       *Decoder
	doc     gltfDoc
	b       *builder
	bin     []byte
	buffers [][]byte
	used    int64
	visits  int
	colors  bool
	name    string
}

func (d *Decoder) decodeGLTF(data []byte) (*Mesh, error) {
	g := &gltfDecoder{d: d, b: newBuilder(d.limits()), used: int64(len(data))}
	jsonData, err := g.container(data)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(jsonData, &g.doc); err != nil {
		var se *json.SyntaxError
		if errors.As(err, &se) {
			return nil, &DecodeError{Format: FormatGLTF, Offset: se.Offset, Err: err}
		}
		return nil, gltfErr(err)
	}
	if err := g.check(); err != nil {
		return nil, gltfErr(err)
	}
	g.buffers = make([][]byte, len(g.doc.Buffers))
	g.colors = g.usesColor()
	if err := g.scene(); err != nil {
		return nil, gltfErr(err)
	}
	if len(g.b.tris) == 0 {
		return nil, gltfErr(errors.New("no triangle primitives"))
	}
	m := g.b.mesh()
	m.Name = g.name
	return m, nil
}

func gltfErr(err error) error {
	return &DecodeError{Format: FormatGLTF, Offset: -1, Err: err}
}

// container returns the JSON document, splitting a binary .glb into its JSON and BIN chunks.
func (g *gltfDecoder) container(data []byte) ([]byte, error) {
	if len(data) < 4 || binary.LittleEndian.Uint32(data) != glbMagic {
		return data, nil
	}
	fail := func(off int, format string, args ...any) ([]byte, error) {
		return nil, &DecodeError{Format: FormatGLTF, Offset: int64(off), Err: fmt.Errorf(format, args...)}
	}
	if len(data) < 20 {
		return fail(len(data), "truncated GLB header")
	}
	if v := binary.LittleEndian.Uint32(data[4:]); v != 2 {
		return fail(4, "%w: GLB version %d", ErrUnsupported, v)
	}
	total := int(min(binary.LittleEndian.Uint32(data[8:]), uint32(len(data))))
	var jsonChunk []byte
	for off := 12; off+8 <= total; {
		n := int(binary.LittleEndian.Uint32(data[off:]))
		typ := binary.LittleEndian.Uint32(data[off+4:])
		if n < 0 || n > total-off-8 {
			return fail(off, "chunk length %d overruns the file", n)
		}
		chunk := data[off+8 : off+8+n]
		switch {
		case typ == glbChunkJSON && jsonChunk == nil:
			jsonChunk = chunk
		case typ == glbChunkBIN && g.bin == nil:
			g.bin = chunk
		}
		off += 8 + (n+3)&^3
	}
	if jsonChunk == nil {
		return fail(12, "GLB has no JSON chunk")
	}
	return jsonChunk, nil
}

func (g *gltfDecoder) check() error {
	if major, _, _ := strings.Cut(g.doc.Asset.Version, "."); major != "2" {
		return fmt.Errorf("%w: glTF version %q (only 2.x is read)", ErrUnsupported, g.doc.Asset.Version)
	}
	for _, ext := range g.doc.ExtensionsRequired {
		switch ext {
		case "KHR_draco_mesh_compression":
			return fmt.Errorf("%w: Draco-compressed meshes (KHR_draco_mesh_compression)", ErrUnsupported)
		case "EXT_meshopt_compression", "KHR_meshopt_compression":
			return fmt.Errorf("%w: meshopt-compressed buffers (%s)", ErrUnsupported, ext)
		}
	}
	return nil
}

// usesColor reports whether any primitive carries vertex colors or a non-white base color.
func (g *gltfDecoder) usesColor() bool {
	for _, m := range g.doc.Meshes {
		for _, p := range m.Primitives {
			if _, ok := p.Attributes["COLOR_0"]; ok {
				return true
			}
			if f := g.baseColor(p.Material); f != [4]float64{1, 1, 1, 1} {
				return true
			}
		}
	}
	return false
}

func (g *gltfDecoder) baseColor(material *int) [4]float64 {
	f := [4]float64{1, 1, 1, 1}
	if material == nil || *material < 0 || *material >= len(g.doc.Materials) {
		return f
	}
	bc := g.doc.Materials[*material].PBR.BaseColorFactor
	if len(bc) == 4 {
		copy(f[:], bc)
	}
	return f
}

func (g *gltfDecoder) scene() error {
	var roots []int
	switch {
	case g.doc.Scene != nil && *g.doc.Scene >= 0 && *g.doc.Scene < len(g.doc.Scenes):
		roots = g.doc.Scenes[*g.doc.Scene].Nodes
	case len(g.doc.Scenes) > 0:
		roots = g.doc.Scenes[0].Nodes
	case len(g.doc.Nodes) > 0:
		roots = g.orphanNodes()
	default:
		for i := range g.doc.Meshes {
			if err := g.mesh(i, identity()); err != nil {
				return err
			}
		}
		return nil
	}
	onPath := make([]bool, len(g.doc.Nodes))
	for _, n := range roots {
		if err := g.node(n, identity(), onPath, 0); err != nil {
			return err
		}
	}
	return nil
}

func (g *gltfDecoder) orphanNodes() []int {
	child := make([]bool, len(g.doc.Nodes))
	for _, n := range g.doc.Nodes {
		for _, c := range n.Children {
			if c >= 0 && c < len(child) {
				child[c] = true
			}
		}
	}
	var roots []int
	for i, isChild := range child {
		if !isChild {
			roots = append(roots, i)
		}
	}
	return roots
}

func (g *gltfDecoder) node(i int, parent mat4, onPath []bool, depth int) error {
	if i < 0 || i >= len(g.doc.Nodes) {
		return fmt.Errorf("node %d does not exist", i)
	}
	if onPath[i] || depth > gltfMaxDepth {
		return fmt.Errorf("node %d: the node hierarchy contains a cycle", i)
	}
	if g.visits++; g.visits > gltfMaxNodes {
		return fmt.Errorf("%w: the scene visits more than %d nodes", ErrLimit, gltfMaxNodes)
	}
	n := g.doc.Nodes[i]
	world := parent.mul(n.local())
	if n.Mesh != nil {
		if err := g.mesh(*n.Mesh, world); err != nil {
			return fmt.Errorf("node %d: %w", i, err)
		}
	}
	onPath[i] = true
	defer func() { onPath[i] = false }()
	for _, c := range n.Children {
		if err := g.node(c, world, onPath, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (n gltfNode) local() mat4 {
	if len(n.Matrix) == 16 {
		var m mat4
		for col := range 4 {
			for row := range 4 {
				m[row*4+col] = n.Matrix[col*4+row]
			}
		}
		return m
	}
	m := identity()
	if len(n.Translation) == 3 {
		m = m.mul(translation(Vec3{n.Translation[0], n.Translation[1], n.Translation[2]}))
	}
	if len(n.Rotation) == 4 {
		m = m.mul(rotationQuat(n.Rotation[0], n.Rotation[1], n.Rotation[2], n.Rotation[3]))
	}
	if len(n.Scale) == 3 {
		m = m.mul(scaling(Vec3{n.Scale[0], n.Scale[1], n.Scale[2]}))
	}
	return m
}

func (g *gltfDecoder) mesh(i int, world mat4) error {
	if i < 0 || i >= len(g.doc.Meshes) {
		return fmt.Errorf("mesh %d does not exist", i)
	}
	mesh := g.doc.Meshes[i]
	if g.name == "" {
		g.name = mesh.Name
	}
	for j, p := range mesh.Primitives {
		if err := g.primitive(p, world); err != nil {
			return fmt.Errorf("mesh %d primitive %d: %w", i, j, err)
		}
	}
	return nil
}
