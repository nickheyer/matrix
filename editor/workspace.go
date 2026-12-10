package editor

import (
	"path/filepath"
	"slices"
	"strings"
)

// Tab represents one open document buffer inside a [Workspace].
type Tab struct {
	ID       string
	Path     string
	Title    string
	Language string
	Doc      *Document
	SavedGen uint64
}

// Dirty reports whether the tab's document has unsaved edits relative to SavedGen.
func (t Tab) Dirty() bool {
	if t.Doc == nil {
		return false
	}
	return t.Doc.Version() != t.SavedGen
}

// Workspace manages a list of open editor tabs, the active tab index, and
// clean open/switch/close/save-mark transitions without duplicate UI boilerplate.
type Workspace struct {
	Tabs   []Tab
	Active int
	seq    uint64
}

// Open activates an existing tab matching path (when non-empty) or appends a
// new tab backed by doc, making it active and returning the updated workspace.
func (w Workspace) Open(path, title, language string, content string) Workspace {
	if path != "" {
		for i, tab := range w.Tabs {
			if tab.Path == path {
				w.Active = i
				return w
			}
		}
	}
	if title == "" {
		if path != "" {
			title = filepath.Base(path)
		} else {
			title = "untitled"
		}
	}
	w.seq++
	id := path
	if id == "" {
		id = strings.ToLower(strings.ReplaceAll(title, " ", "-"))
	}
	doc := NewDocument(content)
	tab := Tab{
		ID:       id,
		Path:     path,
		Title:    title,
		Language: language,
		Doc:      doc,
		SavedGen: doc.Version(),
	}
	w.Tabs = append(slices.Clone(w.Tabs), tab)
	w.Active = len(w.Tabs) - 1
	return w
}

// ActiveTab returns the currently selected tab and true, or zero value and false.
func (w Workspace) ActiveTab() (Tab, bool) {
	if w.Active < 0 || w.Active >= len(w.Tabs) {
		return Tab{}, false
	}
	return w.Tabs[w.Active], true
}

// Activate selects tab idx (clamped to valid range).
func (w Workspace) Activate(idx int) Workspace {
	if len(w.Tabs) == 0 {
		w.Active = -1
		return w
	}
	w.Active = max(0, min(len(w.Tabs)-1, idx))
	return w
}

// Next switches to the next tab (wrapping around).
func (w Workspace) Next() Workspace {
	if len(w.Tabs) == 0 {
		return w
	}
	w.Active = (max(0, w.Active) + 1) % len(w.Tabs)
	return w
}

// Prev switches to the previous tab (wrapping around).
func (w Workspace) Prev() Workspace {
	if len(w.Tabs) == 0 {
		return w
	}
	w.Active = (max(0, w.Active) - 1 + len(w.Tabs)) % len(w.Tabs)
	return w
}

// Close removes tab idx and selects a valid neighboring tab.
func (w Workspace) Close(idx int) Workspace {
	if idx < 0 || idx >= len(w.Tabs) {
		return w
	}
	next := slices.Clone(w.Tabs)
	next = slices.Delete(next, idx, idx+1)
	w.Tabs = next
	if len(w.Tabs) == 0 {
		w.Active = -1
		return w
	}
	if w.Active > idx || w.Active >= len(w.Tabs) {
		w.Active = max(0, min(len(w.Tabs)-1, w.Active-1))
	}
	return w
}

// MarkSaved records the active tab's current document version as saved.
func (w Workspace) MarkSaved(idx int) Workspace {
	if idx < 0 || idx >= len(w.Tabs) {
		return w
	}
	next := slices.Clone(w.Tabs)
	if next[idx].Doc != nil {
		next[idx].SavedGen = next[idx].Doc.Version()
	}
	w.Tabs = next
	return w
}
