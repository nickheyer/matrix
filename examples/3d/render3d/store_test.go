package render3d

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func ids(ms []Model) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.ID)
	}
	return out
}

func TestMemoryStoreHoldsBuiltins(t *testing.T) {
	s, err := NewStore("")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ids(s.Models()), ","); got != "torus,cube,octahedron,bunny" {
		t.Fatalf("models %s", got)
	}
	for _, m := range s.Models() {
		if !m.Builtin || m.Stats.Triangles == 0 {
			t.Fatalf("%+v", m)
		}
		mesh, err := s.Mesh(m.ID)
		if err != nil || mesh.Name != m.Name {
			t.Fatalf("%s: %v", m.ID, err)
		}
	}
	if err := s.Remove("cube"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("remove built-in: %v", err)
	}
	if err := s.Rename("torus", "Donut"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("rename built-in: %v", err)
	}
	if err := s.SetUp("bunny", UpZ); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("SetUp built-in: %v", err)
	}
	if _, err := s.Mesh("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing mesh: %v", err)
	}
	if err := s.Remove("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("remove missing: %v", err)
	}
	if _, ok := s.Get("nope"); ok {
		t.Fatal("Get found a missing model")
	}
	m, err := s.Add("Spare cube", Cube())
	if err != nil || m.ID != "spare-cube" || m.Format != FormatAuto {
		t.Fatalf("Add: %+v %v", m, err)
	}
	if got, err := s.Mesh(m.ID); err != nil || got.Name != "Spare cube" {
		t.Fatalf("memory mesh: %v", err)
	}
	if s.Dir() != "" {
		t.Fatal("memory store has a directory")
	}
}

func TestStoreImportsEveryFormatAndPersists(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	var notified atomic.Int32
	unsub := s.Subscribe(func() { notified.Add(1) })
	files := []string{"cube.obj", "tetra_binary.stl", "cube_le.ply", "cube.off", "box.glb", "quad.gltf", "cube.obj"}
	var imported []Model
	for _, f := range files {
		m, err := s.Import(filepath.Join("testdata", f))
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		imported = append(imported, m)
	}
	if imported[0].ID != "cube" && imported[0].ID != "cube-2" {
		t.Fatalf("first cube id %q", imported[0].ID)
	}
	if imported[6].ID == imported[0].ID {
		t.Fatal("two imports of cube.obj share an id")
	}
	if imported[1].Up != UpZ || imported[0].Up != UpY || imported[1].Format != FormatSTL || imported[4].Format != FormatGLTF {
		t.Fatalf("up axes or formats: %+v %+v", imported[0], imported[1])
	}
	if int(notified.Load()) != len(files) {
		t.Fatalf("%d notifications for %d imports", notified.Load(), len(files))
	}
	mesh, err := s.Mesh(imported[0].ID)
	if err != nil || len(mesh.Colors) == 0 || len(mesh.Normals) == 0 || len(mesh.Edges) != 12 {
		t.Fatalf("canonical cube: %v", err)
	}
	if err := s.Rename(imported[0].ID, "  Red cube  "); err != nil {
		t.Fatal(err)
	}
	if err := s.Rename(imported[0].ID, " "); err == nil {
		t.Fatal("empty name accepted")
	}
	if err := s.SetUp(imported[0].ID, UpZ); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(imported[2].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, imported[2].ID+".ply")); !os.IsNotExist(err) {
		t.Fatal("removed model's file remains")
	}
	unsub()
	before := s.Version()
	s.SetUp(imported[1].ID, UpY)
	if s.Version() == before || int(notified.Load()) != len(files)+3 {
		t.Fatalf("version %d, %d notifications after unsubscribing", s.Version(), notified.Load())
	}

	re, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(re.Skipped()) != 0 {
		t.Fatalf("clean reopen skipped %v", re.Skipped())
	}
	got, want := re.Models(), s.Models()
	if len(got) != len(want) {
		t.Fatalf("reopened %v, want %v", ids(got), ids(want))
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.ID != w.ID || g.Name != w.Name || g.Up != w.Up || g.Format != w.Format || g.File != w.File || g.Stats != w.Stats || !g.Added.Equal(w.Added) {
			t.Fatalf("model %d reopened as %+v, want %+v", i, g, w)
		}
	}
	if g, _ := re.Get(imported[0].ID); g.Name != "Red cube" || g.Up != UpZ {
		t.Fatalf("rename and up axis lost: %+v", g)
	}
	again, err := re.Mesh(imported[0].ID)
	if err != nil || len(again.Triangles) != len(mesh.Triangles) || !equalSlices(again.Positions, mesh.Positions) {
		t.Fatalf("reloaded mesh differs: %v", err)
	}
}

func TestStoreSurvivesDamage(t *testing.T) {
	dir := t.TempDir()
	s, _ := NewStore(dir)
	a, _ := s.Import("testdata/cube.off")
	b, _ := s.Import("testdata/tetra.coff")
	c, _ := s.Import("testdata/box.glb")
	os.Remove(filepath.Join(dir, a.ID+".ply"))
	data, _ := os.ReadFile(filepath.Join(dir, b.ID+".ply"))
	os.WriteFile(filepath.Join(dir, b.ID+".ply"), data[:len(data)-5], 0o644)
	stray, _ := os.ReadFile(filepath.Join(dir, c.ID+".ply"))
	os.WriteFile(filepath.Join(dir, "stray-model.ply"), stray, 0o644)
	os.WriteFile(filepath.Join(dir, "Bad Name.ply"), stray, 0o644)
	os.WriteFile(filepath.Join(dir, "broken.ply"), []byte("ply\nformat ascii 1.0\nend_header\n"), 0o644)
	old := filepath.Join(dir, tempPrefix+"old")
	os.WriteFile(old, []byte("x"), 0o644)
	past := time.Now().Add(-time.Hour)
	os.Chtimes(old, past, past)

	re, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(ids(re.Models()), ",")
	if got != "torus,cube,octahedron,bunny,"+c.ID+",stray-model" {
		t.Fatalf("models after damage: %s", got)
	}
	if n := len(re.Skipped()); n != 4 {
		t.Fatalf("skipped %d: %v", n, re.Skipped())
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("stale temporary file kept")
	}
	if m, err := re.Mesh("stray-model"); err != nil || m.Name != c.Name && m.Name != "box" {
		t.Fatalf("adopted model: %v", err)
	}
	if third, err := NewStore(dir); err != nil || len(third.Models()) != len(re.Models()) {
		t.Fatalf("adoption was not recorded in the index: %v", err)
	}

	os.WriteFile(filepath.Join(dir, indexFile), []byte("{not json"), 0o644)
	re, err = NewStore(dir)
	if err != nil || len(re.Skipped()) == 0 {
		t.Fatalf("corrupt index: %v %v", err, re.Skipped())
	}
	if _, ok := re.Get(c.ID); !ok {
		t.Fatal("files were not adopted after the index was lost")
	}
	os.WriteFile(filepath.Join(dir, indexFile), []byte(`{"version":1,"models":[{"id":"../x"},{"id":"`+c.ID+`"},{"id":"`+c.ID+`"}]}`), 0o644)
	if re, err = NewStore(dir); err != nil || len(re.Skipped()) < 2 {
		t.Fatalf("hostile index entries: %v %v", err, re.Skipped())
	}
	os.Remove(filepath.Join(dir, c.ID+".ply"))
	if _, err := re.Mesh(c.ID); err == nil {
		t.Fatal("mesh of a deleted file decoded")
	}
}

func TestStoreConcurrentImports(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for i := range 16 {
		wg.Go(func() {
			if _, err := s.Import("testdata/cube.obj"); err != nil {
				errs <- err
			}
			if _, err := s.ImportReader(fmt.Sprintf("model %d.stl", i), strings.NewReader(mustRead(t, "testdata/tetra_ascii.stl"))); err != nil {
				errs <- err
			}
			s.Models()
			s.Mesh("torus")
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, m := range s.Models() {
		if seen[m.ID] {
			t.Fatalf("duplicate id %s", m.ID)
		}
		seen[m.ID] = true
	}
	if len(seen) != 4+32 {
		t.Fatalf("%d models", len(seen))
	}
}

func TestStoreErrors(t *testing.T) {
	s, _ := NewStore("")
	if _, err := s.Import("testdata/nope.obj"); err == nil {
		t.Fatal("imported a missing file")
	}
	if _, err := s.ImportReader("x.obj", strings.NewReader("garbage")); err == nil {
		t.Fatal("imported garbage")
	}
	if _, err := s.Add("bad", &Mesh{}); err == nil {
		t.Fatal("added an invalid mesh")
	}
	if m, err := s.Add("", Cube()); err != nil || m.Name != "model" {
		t.Fatalf("unnamed mesh: %+v %v", m, err)
	}
	file := filepath.Join(t.TempDir(), "file")
	os.WriteFile(file, nil, 0o644)
	if _, err := NewStore(filepath.Join(file, "sub")); err == nil {
		t.Fatal("store inside a file")
	}
	for in, want := range map[string]string{"Tea Pot!": "tea-pot", "ÜBER": "ber", "///": "model", strings.Repeat("a", 90): strings.Repeat("a", maxIDLength), "index": "index"} {
		if got := slug(in); got != want {
			t.Errorf("slug(%q) = %q, want %q", in, got, want)
		}
	}
	if id := s.uniqueID("index"); id == "index" {
		t.Fatal("id collides with the index file")
	}
	dir := t.TempDir()
	ro, _ := NewStore(dir)
	os.Chmod(dir, 0o500)
	defer os.Chmod(dir, 0o755)
	if _, err := ro.Add("x", Cube()); err == nil && os.Geteuid() != 0 {
		t.Fatal("write to a read-only directory succeeded")
	}
	if n := len(ro.Models()); n != 4 && os.Geteuid() != 0 {
		t.Fatalf("failed import left %d models", n)
	}
}

func TestStoreMeshCacheIsBounded(t *testing.T) {
	s, _ := NewStore(t.TempDir())
	big := icosphere(5)
	limit := len(big.Triangles) * 2
	var added []Model
	for i := range 4 {
		m, err := s.Add(fmt.Sprintf("sphere %d", i), big)
		if err != nil {
			t.Fatal(err)
		}
		added = append(added, m)
	}
	s.mu.Lock()
	s.trimCache(limit)
	cached := len(s.lru)
	s.mu.Unlock()
	if cached != 2 {
		t.Fatalf("%d meshes cached under a two-mesh budget", cached)
	}
	if _, err := s.Mesh(added[0].ID); err != nil {
		t.Fatalf("evicted mesh did not reload: %v", err)
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
