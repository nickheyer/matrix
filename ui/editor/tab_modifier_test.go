package editor_test

import (
	"testing"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
	"github.com/nickheyer/matrix/matrixtest"
	"github.com/nickheyer/matrix/ui/editor"
)

// With TabIndents, Tab indents and Shift+Tab outdents. Tab with Ctrl, Alt or Super held is
// another key (Ctrl+Tab switches panes and tabs in most applications): the editor leaves the
// text alone and the key goes on to the application's bindings.
func TestTabIndentsLeavesModifiedTabToTheApplication(t *testing.T) {
	doc := editor.NewDocument("one\ntwo")
	var passed []term.KeyEvent // Tab keys that reached a global subscriber
	h, err := matrixtest.New(func(c *matrix.Ctx) matrix.Node {
		matrix.UseKey(c, func(ev *matrix.SyntheticKeyEvent) {
			if ev.Key == term.KeyTab || ev.Key == term.KeyBackTab {
				passed = append(passed, ev.KeyEvent)
				ev.StopPropagation() // keep the focus ring out of it
			}
		})
		return editor.CodeEditor(editor.Props{
			Document:   doc,
			AutoFocus:  true,
			TabIndents: true,
			Style:      style.Style{Width: style.Pct(100), Height: style.Pct(100)},
		})
	}, 30, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	for _, ev := range []term.KeyEvent{
		{Key: term.KeyTab, Mod: term.ModCtrl},
		{Key: term.KeyTab, Mod: term.ModCtrl | term.ModShift},
		{Key: term.KeyTab, Mod: term.ModAlt},
		{Key: term.KeyTab, Mod: term.ModSuper},
		{Key: term.KeyBackTab, Mod: term.ModCtrl},
		{Key: term.KeyBackTab, Mod: term.ModCtrl | term.ModShift},
	} {
		passed = passed[:0]
		h.SendKey(ev)
		if got := doc.Text(); got != "one\ntwo" {
			t.Fatalf("key %d with modifiers %d edited the text: %q", ev.Key, ev.Mod, got)
		}
		if len(passed) != 1 {
			t.Fatalf("key %d with modifiers %d did not reach the application's key subscriber", ev.Key, ev.Mod)
		}
	}

	// Tab and Shift+Tab (in both forms a terminal reports it) indent and outdent as before, and
	// stay with the editor.
	passed = passed[:0]
	h.SendKey(term.KeyEvent{Key: term.KeyTab})
	indented := doc.Text()
	if indented == "one\ntwo" {
		t.Fatalf("Tab did not indent: %q", indented)
	}
	h.SendKey(term.KeyEvent{Key: term.KeyTab, Mod: term.ModShift})
	if got := doc.Text(); got != "one\ntwo" {
		t.Fatalf("Shift+Tab did not outdent: %q", got)
	}
	h.SendKey(term.KeyEvent{Key: term.KeyTab})
	h.SendKey(term.KeyEvent{Key: term.KeyBackTab})
	if got := doc.Text(); got != "one\ntwo" {
		t.Fatalf("BackTab did not outdent: %q", got)
	}
	h.SendKey(term.KeyEvent{Key: term.KeyTab})
	h.SendKey(term.KeyEvent{Key: term.KeyBackTab, Mod: term.ModShift})
	if got := doc.Text(); got != "one\ntwo" {
		t.Fatalf("BackTab reported with Shift did not outdent: %q", got)
	}
	if len(passed) != 0 {
		t.Fatalf("plain Tab keys of an indenting editor reached the application: %v", passed)
	}
}
