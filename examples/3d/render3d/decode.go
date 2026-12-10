package render3d

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Format identifies a 3D model file format.
type Format uint8

const (
	// FormatAuto asks the decoder to detect the format from the data.
	FormatAuto Format = iota
	// FormatOBJ is Wavefront OBJ, with optional MTL material colors.
	FormatOBJ
	// FormatSTL is STL, binary or ASCII.
	FormatSTL
	// FormatPLY is the Stanford polygon format, ASCII or binary.
	FormatPLY
	// FormatOFF is the Object File Format, including COFF vertex colors.
	FormatOFF
	// FormatGLTF is glTF 2.0, as a .gltf JSON document or a binary .glb container.
	FormatGLTF
)

var (
	// ErrFormat reports data in no format the decoder recognizes.
	ErrFormat = errors.New("matrix3d: unrecognized model format")
	// ErrLimit reports input that exceeds the decoder's [Limits].
	ErrLimit = errors.New("matrix3d: model exceeds decoder limits")
	// ErrUnsupported reports a valid file that uses a feature this package does not implement.
	ErrUnsupported = errors.New("matrix3d: unsupported model feature")
)

// Limits bounds the resources a decoder may use. Zero fields take the [DefaultLimits] value.
type Limits struct {
	MaxBytes     int64 // Input size, including files a model references
	MaxVertices  int
	MaxTriangles int
}

// DefaultLimits are the limits a zero [Limits] field stands for.
var DefaultLimits = Limits{
	MaxBytes:     256 << 20,
	MaxVertices:  4 << 20,
	MaxTriangles: 8 << 20,
}

// Decoder decodes model files under configurable limits. The zero value is ready to use.
type Decoder struct {
	Limits Limits
	// FS resolves files a model references (OBJ material libraries, glTF buffers) relative
	// to the model. When nil they are not read: materials are ignored and external glTF
	// buffers are an error. LoadFile sets it to the model's directory.
	FS fs.FS
}

// DecodeError describes malformed input: the format, where in the input, and what was wrong.
type DecodeError struct {
	Format Format
	Line   int   // 1-based line of a text format, or 0
	Offset int64 // Byte offset in a binary format, or -1
	Err    error
}

// Error formats the error as "FORMAT line N: message" or "FORMAT offset N: message".
func (e *DecodeError) Error() string {
	switch {
	case e.Line > 0:
		return fmt.Sprintf("%v line %d: %v", e.Format, e.Line, e.Err)
	case e.Offset >= 0:
		return fmt.Sprintf("%v offset %d: %v", e.Format, e.Offset, e.Err)
	default:
		return fmt.Sprintf("%v: %v", e.Format, e.Err)
	}
}

// Unwrap returns the underlying error.
func (e *DecodeError) Unwrap() error { return e.Err }

// String returns the conventional name of the format.
func (f Format) String() string {
	switch f {
	case FormatOBJ:
		return "OBJ"
	case FormatSTL:
		return "STL"
	case FormatPLY:
		return "PLY"
	case FormatOFF:
		return "OFF"
	case FormatGLTF:
		return "glTF"
	default:
		return "auto"
	}
}

// Extensions returns the lowercase file extensions this package decodes, with leading dots.
func Extensions() []string {
	return []string{".obj", ".stl", ".ply", ".off", ".gltf", ".glb"}
}

// FormatOf returns the format a file name's extension names, or FormatAuto if it names none.
func FormatOf(name string) Format {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".obj":
		return FormatOBJ
	case ".stl":
		return FormatSTL
	case ".ply":
		return FormatPLY
	case ".off":
		return FormatOFF
	case ".gltf", ".glb":
		return FormatGLTF
	}
	return FormatAuto
}

// DetectFormat identifies the format of data from its leading bytes and size, or returns
// FormatAuto when nothing matches.
func DetectFormat(data []byte) Format {
	head := bytes.TrimLeft(data[:min(len(data), 512)], " \t\r\n\ufeff")
	switch {
	case bytes.HasPrefix(data, []byte("glTF")):
		return FormatGLTF
	case bytes.HasPrefix(head, []byte("ply")) && len(head) > 3 && (head[3] == '\n' || head[3] == '\r'):
		return FormatPLY
	case isOFFHeader(head):
		return FormatOFF
	case binarySTLSize(data):
		return FormatSTL
	case bytes.HasPrefix(head, []byte("solid")):
		return FormatSTL
	case bytes.HasPrefix(head, []byte("{")) && bytes.Contains(data[:min(len(data), 4096)], []byte(`"asset"`)):
		return FormatGLTF
	case looksLikeOBJ(head):
		return FormatOBJ
	}
	return FormatAuto
}

// Decode reads a model in format f (FormatAuto detects it) with the default limits.
func Decode(r io.Reader, f Format) (*Mesh, error) {
	var d Decoder
	return d.Decode(r, f)
}

// LoadFile decodes the model file at path, detecting its format from the extension and then
// the contents, and resolving referenced files relative to it.
func LoadFile(path string) (*Mesh, error) {
	var d Decoder
	return d.LoadFile(path)
}

// Decode reads a model in format f (FormatAuto detects it) from r.
func (d *Decoder) Decode(r io.Reader, f Format) (*Mesh, error) {
	m, _, err := d.decode(r, f)
	return m, err
}

// LoadFile decodes the model file at path. Files the model references are resolved in its
// directory unless d.FS is set.
func (d *Decoder) LoadFile(name string) (*Mesh, error) {
	m, _, err := d.loadFile(name)
	return m, err
}

func (d *Decoder) decode(r io.Reader, f Format) (*Mesh, Format, error) {
	data, err := d.readAll(r)
	if err != nil {
		return nil, f, err
	}
	return d.decodeBytes(data, f)
}

func (d *Decoder) loadFile(name string) (*Mesh, Format, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, FormatAuto, err
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.IsDir() {
		return nil, FormatAuto, fmt.Errorf("matrix3d: %s is a directory", name)
	}
	data, err := d.readAll(f)
	if err != nil {
		return nil, FormatAuto, err
	}
	dd := *d
	if dd.FS == nil {
		dd.FS = os.DirFS(filepath.Dir(name))
	}
	format, detected := FormatOf(name), DetectFormat(data)
	if format == FormatAuto {
		format = detected
	}
	m, used, err := dd.decodeBytes(data, format)
	if err != nil && detected != FormatAuto && detected != format {
		if alt, altUsed, altErr := dd.decodeBytes(data, detected); altErr == nil {
			m, used, err = alt, altUsed, nil
		}
	}
	if err != nil {
		return nil, used, err
	}
	if m.Name == "" {
		m.Name = strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	}
	return m, used, nil
}

func (d *Decoder) limits() Limits {
	l := d.Limits
	if l.MaxBytes <= 0 {
		l.MaxBytes = DefaultLimits.MaxBytes
	}
	if l.MaxVertices <= 0 {
		l.MaxVertices = DefaultLimits.MaxVertices
	}
	if l.MaxTriangles <= 0 {
		l.MaxTriangles = DefaultLimits.MaxTriangles
	}
	return l
}

func (d *Decoder) readAll(r io.Reader) ([]byte, error) {
	limit := d.limits().MaxBytes
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: input is larger than %d bytes", ErrLimit, limit)
	}
	return data, nil
}

// readRef reads a file the model references, within the remaining byte budget.
func (d *Decoder) readRef(name string, budget int64) ([]byte, error) {
	if d.FS == nil {
		return nil, fmt.Errorf("%q is referenced but the model was not loaded from a file", name)
	}
	name = strings.ReplaceAll(name, "\\", "/")
	clean := path.Clean(name)
	if !fs.ValidPath(clean) {
		clean = path.Base(clean)
	}
	f, err := d.FS.Open(clean)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, budget+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > budget {
		return nil, fmt.Errorf("%w: %q makes the model larger than %d bytes", ErrLimit, name, d.limits().MaxBytes)
	}
	return data, nil
}

func (d *Decoder) decodeBytes(data []byte, f Format) (*Mesh, Format, error) {
	if f == FormatAuto {
		f = DetectFormat(data)
	}
	var (
		m   *Mesh
		err error
	)
	switch f {
	case FormatOBJ:
		m, err = d.decodeOBJ(data)
	case FormatSTL:
		m, err = d.decodeSTL(data)
	case FormatPLY:
		m, err = d.decodePLY(data)
	case FormatOFF:
		m, err = d.decodeOFF(data)
	case FormatGLTF:
		m, err = d.decodeGLTF(data)
	default:
		return nil, f, ErrFormat
	}
	if err != nil {
		return nil, f, err
	}
	if err := m.Validate(); err != nil {
		return nil, f, &DecodeError{Format: f, Offset: -1, Err: err}
	}
	return m, f, nil
}

func isOFFHeader(head []byte) bool {
	line, _, _ := bytes.Cut(head, []byte("\n"))
	fields := bytes.Fields(line)
	if len(fields) == 0 {
		return false
	}
	switch string(fields[0]) {
	case "OFF", "COFF", "NOFF", "CNOFF", "NCOFF":
		return true
	}
	return false
}

func looksLikeOBJ(head []byte) bool {
	for line := range bytes.Lines(head) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		for _, kw := range []string{"v ", "vn ", "vt ", "f ", "o ", "g ", "mtllib ", "usemtl ", "s "} {
			if bytes.HasPrefix(line, []byte(kw)) {
				return true
			}
		}
		return false
	}
	return false
}
