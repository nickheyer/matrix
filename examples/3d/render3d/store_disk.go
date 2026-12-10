package render3d

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	indexFile    = "index.json"
	indexVersion = 1
	tempPrefix   = ".tmp-"
	staleTemp    = time.Minute
)

type indexDoc struct {
	Version int          `json:"version"`
	Models  []indexEntry `json:"models"`
}

type indexEntry struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	File      string    `json:"file,omitempty"`
	Format    string    `json:"format,omitempty"`
	Up        string    `json:"up"`
	Added     time.Time `json:"added"`
	Vertices  int       `json:"vertices"`
	Triangles int       `json:"triangles"`
	Edges     int       `json:"edges"`
}

// open loads the index, checks every listed file and adopts unlisted model files.
func (s *Store) open() error {
	s.removeStaleTemps()
	listed := make(map[string]bool)
	data, err := os.ReadFile(filepath.Join(s.dir, indexFile))
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return fmt.Errorf("matrix3d: store: %w", err)
	default:
		var doc indexDoc
		if err := json.Unmarshal(data, &doc); err != nil {
			s.skipped = append(s.skipped, fmt.Errorf("matrix3d: store index: %w", err))
		}
		for _, e := range doc.Models {
			s.load(e, listed)
		}
	}
	adopted, err := s.adoptStrays(listed)
	if err != nil {
		return err
	}
	if adopted {
		return s.saveIndex()
	}
	return nil
}

func (s *Store) load(e indexEntry, listed map[string]bool) {
	if e.ID == "" || slug(e.ID) != e.ID || listed[e.ID] || s.index(e.ID) >= 0 {
		s.skipped = append(s.skipped, fmt.Errorf("matrix3d: store index: invalid or duplicate id %q", e.ID))
		return
	}
	listed[e.ID] = true
	if err := checkPLY(s.modelPath(e.ID)); err != nil {
		s.skipped = append(s.skipped, fmt.Errorf("matrix3d: store: model %q: %w", e.ID, err))
		return
	}
	up := UpY
	if e.Up == "Z" {
		up = UpZ
	}
	name := e.Name
	if name == "" {
		name = e.ID
	}
	s.models = append(s.models, Model{
		ID: e.ID, Name: name, File: e.File, Format: parseFormat(e.Format), Up: up, Added: e.Added,
		Stats: Stats{Vertices: e.Vertices, Triangles: e.Triangles, Edges: e.Edges},
	})
}

// adoptStrays adds model files that no index entry lists, as left behind by an interrupted
// import.
func (s *Store) adoptStrays(listed map[string]bool) (bool, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return false, fmt.Errorf("matrix3d: store: %w", err)
	}
	adopted := false
	for _, ent := range entries {
		id, ok := strings.CutSuffix(ent.Name(), ".ply")
		if !ok || ent.IsDir() || listed[id] {
			continue
		}
		if slug(id) != id || s.index(id) >= 0 {
			s.skipped = append(s.skipped, fmt.Errorf("matrix3d: store: %s is not a model file name", ent.Name()))
			continue
		}
		m, err := decodeFile(filepath.Join(s.dir, ent.Name()), FormatPLY)
		if err != nil {
			s.skipped = append(s.skipped, fmt.Errorf("matrix3d: store: model %q: %w", id, err))
			continue
		}
		added := time.Now().UTC()
		if info, err := ent.Info(); err == nil {
			added = info.ModTime().UTC()
		}
		name := m.Name
		if name == "" {
			name = id
		}
		s.models = append(s.models, Model{ID: id, Name: name, Format: FormatPLY, Added: added, Stats: m.Stats()})
		adopted = true
	}
	return adopted, nil
}

func (s *Store) removeStaleTemps() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if !strings.HasPrefix(ent.Name(), tempPrefix) {
			continue
		}
		if info, err := ent.Info(); err == nil && time.Since(info.ModTime()) > staleTemp {
			os.Remove(filepath.Join(s.dir, ent.Name()))
		}
	}
}

// saveIndex writes index.json atomically. The lock is held.
func (s *Store) saveIndex() error {
	if s.dir == "" {
		return nil
	}
	doc := indexDoc{Version: indexVersion, Models: []indexEntry{}}
	for _, m := range s.models {
		if m.Builtin {
			continue
		}
		format := ""
		if m.Format != FormatAuto {
			format = m.Format.String()
		}
		doc.Models = append(doc.Models, indexEntry{
			ID: m.ID, Name: m.Name, File: m.File, Format: format, Up: m.Up.String(), Added: m.Added,
			Vertices: m.Stats.Vertices, Triangles: m.Stats.Triangles, Edges: m.Stats.Edges,
		})
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.dir, indexFile), append(data, '\n'))
}

// writeAtomic replaces path with data through a synced temporary file and a rename.
func writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), tempPrefix+"*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

func decodeFile(path string, f Format) (*Mesh, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var d Decoder
	return d.Decode(file, f)
}

// checkPLY verifies that a stored model file exists and is as long as its header says.
func checkPLY(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	head := make([]byte, min(info.Size(), 64<<10))
	if _, err := io.ReadFull(f, head); err != nil {
		return err
	}
	h, err := parsePLYHeader(head)
	if err != nil {
		return err
	}
	if h.ascii {
		return nil
	}
	want := int64(h.size)
	for _, el := range h.elems {
		rec := int64(0)
		for _, p := range el.props {
			rec += int64(p.typ.size())
			if p.list {
				rec += int64(p.count.size()) + 2*int64(p.typ.size())
			}
		}
		want += rec * el.count
	}
	if info.Size() != want {
		return fmt.Errorf("file holds %d bytes, its header describes %d", info.Size(), want)
	}
	return nil
}

func parseFormat(s string) Format {
	for _, f := range []Format{FormatOBJ, FormatSTL, FormatPLY, FormatOFF, FormatGLTF} {
		if strings.EqualFold(s, f.String()) {
			return f
		}
	}
	return FormatAuto
}
