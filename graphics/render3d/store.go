package render3d

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nickheyer/matrix"
)

var (
	// ErrNotFound reports a model id the store does not hold.
	ErrNotFound = errors.New("matrix3d: no such model")
	// ErrReadOnly reports an attempt to change or remove a built-in model.
	ErrReadOnly = errors.New("matrix3d: built-in models cannot be changed")
)

const (
	maxCachedTriangles = 8 << 20
	maxIDLength        = 40
)

// Model describes one entry of a [Store].
type Model struct {
	ID      string
	Name    string
	File    string // Base name of the imported file; empty for built-ins and added meshes
	Format  Format // Format the model was imported from; FormatAuto for built-ins and added meshes
	Up      UpAxis
	Builtin bool
	Added   time.Time
	Stats   Stats
}

// Store is a library of models: the built-in shapes, which cannot be changed, followed by
// imported models in the order they were added. With a directory it keeps imports there as
// PLY files with an index.json, and reopening the directory restores them. A Store is safe for
// concurrent use; imports may run on any goroutine.
type Store struct {
	mu      sync.Mutex
	dir     string
	models  []Model
	meshes  map[string]*Mesh
	lru     []string
	subs    []storeSub
	nextSub uint64
	version uint64
	skipped []error
}

type storeSub struct {
	id uint64
	fn func()
}

// NewStore opens the model store kept in dir, creating the directory if needed, or a store
// held only in memory when dir is empty. Index entries whose file is missing or damaged are
// skipped (see [Store.Skipped]) and model files the index does not list are adopted.
func NewStore(dir string) (*Store, error) {
	s := &Store{dir: dir, meshes: make(map[string]*Mesh)}
	for _, m := range Builtins() {
		id := strings.ToLower(m.Name)
		s.models = append(s.models, Model{ID: id, Name: m.Name, Builtin: true, Stats: m.Stats()})
		s.meshes[id] = m
	}
	if dir == "" {
		return s, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("matrix3d: store: %w", err)
	}
	if err := s.open(); err != nil {
		return nil, err
	}
	return s, nil
}

// Dir returns the directory the store keeps imports in, or "" for a memory-only store.
func (s *Store) Dir() string { return s.dir }

// Models returns every model, built-ins first, then imports in the order they were added.
func (s *Store) Models() []Model {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.models)
}

// Version returns a counter that changes whenever the models change. It is the snapshot to
// give matrix.UseSyncExternalStore together with Subscribe.
func (s *Store) Version() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version
}

// Skipped returns the problems with index entries and files that NewStore passed over.
func (s *Store) Skipped() []error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.skipped)
}

// Get returns the model with the given id.
func (s *Store) Get(id string) (Model, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(id)
	if i < 0 {
		return Model{}, false
	}
	return s.models[i], true
}

// Mesh returns the mesh of a model, decoding an import on first use. The mesh is shared:
// treat it as read-only.
func (s *Store) Mesh(id string) (*Mesh, error) {
	s.mu.Lock()
	if m, ok := s.meshes[id]; ok {
		s.touch(id)
		s.mu.Unlock()
		return m, nil
	}
	if s.index(id) < 0 || s.dir == "" {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	path := s.modelPath(id)
	s.mu.Unlock()
	m, err := decodeFile(path, FormatPLY)
	if err != nil {
		return nil, fmt.Errorf("matrix3d: model %q: %w", id, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cached, ok := s.meshes[id]; ok {
		return cached, nil
	}
	if s.index(id) >= 0 {
		s.cache(id, m)
	}
	return m, nil
}

// Import decodes the model file at path (with the files it references) and adds it to the
// store under the file's name.
func (s *Store) Import(path string) (Model, error) {
	var d Decoder
	m, format, err := d.loadFile(path)
	if err != nil {
		return Model{}, err
	}
	base := filepath.Base(path)
	return s.add(strings.TrimSuffix(base, filepath.Ext(base)), base, format, m)
}

// ImportReader decodes a model from r, detecting its format from the name's extension or the
// data, and adds it under the name without its extension.
func (s *Store) ImportReader(name string, r io.Reader) (Model, error) {
	var d Decoder
	m, format, err := d.decode(r, FormatOf(name))
	if err != nil {
		return Model{}, err
	}
	base := filepath.Base(name)
	return s.add(strings.TrimSuffix(base, filepath.Ext(base)), base, format, m)
}

// Add stores a copy of m under name.
func (s *Store) Add(name string, m *Mesh) (Model, error) {
	return s.add(name, "", FormatAuto, m)
}

// Remove deletes an imported model and its file.
func (s *Store) Remove(id string) error {
	return s.update(id, func(i int) (func(), error) {
		removed := s.models[i]
		s.models = slices.Delete(s.models, i, i+1)
		if err := s.saveIndex(); err != nil {
			s.models = slices.Insert(s.models, i, removed)
			return nil, err
		}
		delete(s.meshes, id)
		s.lru = slices.DeleteFunc(s.lru, func(v string) bool { return v == id })
		path := s.modelPath(id)
		return func() {
			if path != "" {
				os.Remove(path)
			}
		}, nil
	})
}

// Rename changes the display name of an imported model; its id stays the same.
func (s *Store) Rename(id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("matrix3d: model name is empty")
	}
	return s.update(id, func(i int) (func(), error) {
		old := s.models[i].Name
		s.models[i].Name = name
		if err := s.saveIndex(); err != nil {
			s.models[i].Name = old
			return nil, err
		}
		return nil, nil
	})
}

// SetUp changes the up axis recorded for an imported model.
func (s *Store) SetUp(id string, up UpAxis) error {
	return s.update(id, func(i int) (func(), error) {
		old := s.models[i].Up
		s.models[i].Up = up
		if err := s.saveIndex(); err != nil {
			s.models[i].Up = old
			return nil, err
		}
		return nil, nil
	})
}

// Subscribe registers fn to be called after every change to the store and returns a function
// that unregisters it. Its signature fits matrix.UseSyncExternalStore.
func (s *Store) Subscribe(fn func()) matrix.Cleanup {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextSub++
	id := s.nextSub
	s.subs = append(s.subs, storeSub{id: id, fn: fn})
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.subs = slices.DeleteFunc(s.subs, func(sub storeSub) bool { return sub.id == id })
	}
}

// update runs change on the model id under the lock, then publishes the change and runs the
// returned follow-up outside it.
func (s *Store) update(id string, change func(i int) (func(), error)) error {
	s.mu.Lock()
	i := s.index(id)
	switch {
	case i < 0:
		s.mu.Unlock()
		return fmt.Errorf("%w: %q", ErrNotFound, id)
	case s.models[i].Builtin:
		s.mu.Unlock()
		return ErrReadOnly
	}
	after, err := change(i)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	subs := s.changed()
	s.mu.Unlock()
	if after != nil {
		after()
	}
	notify(subs)
	return nil
}

func (s *Store) add(name, file string, format Format, m *Mesh) (Model, error) {
	if err := m.Validate(); err != nil {
		return Model{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "model"
	}
	canon := m.Normalized()
	if len(canon.Normals) == 0 {
		canon = canon.WithNormals(DefaultCrease)
	}
	canon.Name = name
	model := Model{Name: name, File: file, Format: format, Added: time.Now().UTC(), Stats: canon.Stats()}
	if format == FormatSTL {
		model.Up = UpZ
	}
	var data bytes.Buffer
	if s.dir != "" {
		if err := Encode(&data, canon); err != nil {
			return Model{}, err
		}
	}
	s.mu.Lock()
	model.ID = s.uniqueID(name)
	if err := s.persist(model, data.Bytes()); err != nil {
		s.mu.Unlock()
		return Model{}, err
	}
	s.cache(model.ID, canon)
	subs := s.changed()
	s.mu.Unlock()
	notify(subs)
	return model, nil
}

// persist writes the model file and the index with the model appended, undoing both on
// failure. The lock is held.
func (s *Store) persist(model Model, data []byte) error {
	s.models = append(s.models, model)
	if s.dir == "" {
		return nil
	}
	path := s.modelPath(model.ID)
	err := writeAtomic(path, data)
	if err == nil {
		err = s.saveIndex()
		if err != nil {
			os.Remove(path)
		}
	}
	if err != nil {
		s.models = s.models[:len(s.models)-1]
		return fmt.Errorf("matrix3d: store: %w", err)
	}
	return nil
}

func (s *Store) changed() []storeSub {
	s.version++
	return slices.Clone(s.subs)
}

func notify(subs []storeSub) {
	for _, sub := range subs {
		sub.fn()
	}
}

func (s *Store) index(id string) int {
	return slices.IndexFunc(s.models, func(m Model) bool { return m.ID == id })
}

func (s *Store) cache(id string, m *Mesh) {
	s.meshes[id] = m
	s.touch(id)
	if s.dir != "" {
		s.trimCache(maxCachedTriangles)
	}
}

// trimCache drops the least recently used imported meshes until the rest hold at most limit
// triangles, always keeping the latest.
func (s *Store) trimCache(limit int) {
	total := 0
	for _, k := range s.lru {
		total += len(s.meshes[k].Triangles)
	}
	for total > limit && len(s.lru) > 1 {
		victim := s.lru[0]
		total -= len(s.meshes[victim].Triangles)
		delete(s.meshes, victim)
		s.lru = s.lru[1:]
	}
}

// touch marks an imported mesh as most recently used.
func (s *Store) touch(id string) {
	i := s.index(id)
	if i < 0 || s.models[i].Builtin {
		return
	}
	s.lru = slices.DeleteFunc(s.lru, func(v string) bool { return v == id })
	s.lru = append(s.lru, id)
}

// uniqueID derives a filesystem-safe id from name that no model uses yet.
func (s *Store) uniqueID(name string) string {
	base := slug(name)
	id := base
	for n := 2; s.index(id) >= 0 || id == "index"; n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	return id
}

func slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= maxIDLength {
			break
		}
	}
	id := strings.Trim(b.String(), "-")
	if id == "" {
		return "model"
	}
	return id
}

func (s *Store) modelPath(id string) string {
	if s.dir == "" {
		return ""
	}
	return filepath.Join(s.dir, id+".ply")
}
