package input_test

import (
	"testing"

	"github.com/nickheyer/matrix/input"
)

func TestRegistryHintsCommandsAndHelpGroups(t *testing.T) {
	ran := false
	reg := input.MustNewStrict(
		input.Binding{
			ID:         "palette",
			Keys:       input.KeysCommandPalette(),
			Category:   "Navigation",
			Title:      "Command Palette",
			ShortLabel: "Palette",
			Run:        func() { ran = true },
		},
		input.Binding{
			ID:       "quit",
			Keys:     input.KeysQuit(),
			Category: "App",
			Title:    "Quit",
		},
		input.Binding{
			ID:            "only-palette",
			Keys:          []string{"p"},
			Title:         "Hidden From Hints",
			HideFromHints: true,
		},
		input.Binding{
			ID:              "only-hint",
			Keys:            []string{"h"},
			Title:           "Hidden From Palette",
			HideFromPalette: true,
		},
		input.Binding{
			ID:     "secret",
			Keys:   []string{"x"},
			Title:  "Secret",
			Hidden: true,
		},
		input.Binding{
			ID:    "scoped",
			Keys:  []string{"enter"},
			Scope: "editor",
			Title: "Editor Enter",
		},
	)

	if !reg.FocusSensitive() {
		t.Fatal("expected FocusSensitive true")
	}

	vsEnv := input.HostEnv{InVSCode: true}
	ctx := input.EvalContext{Mode: input.ModeNormal}

	hints := reg.Hints(ctx, vsEnv, 0)
	if len(hints) != 3 {
		t.Fatalf("expected 3 visible hints, got %+v", hints)
	}
	if hints[0].Key != ":" || hints[0].Label != "Palette" {
		t.Fatalf("expected VS Code promoted hint ':', got %+v", hints[0])
	}
	if len(reg.Hints(ctx, vsEnv, 1)) != 1 {
		t.Fatal("expected maxHints=1 to truncate hints")
	}

	cmds := reg.Commands(ctx, vsEnv)
	if len(cmds) != 3 {
		t.Fatalf("expected 3 palette commands, got %+v", cmds)
	}
	if cmds[0].ID != "palette" || cmds[0].Shortcut != ":" || cmds[0].Category != "Navigation" {
		t.Fatalf("unexpected palette command: %+v", cmds[0])
	}
	cmds[0].Action()
	if !ran {
		t.Fatal("expected command Action to invoke binding Run")
	}

	groups := reg.HelpGroups(ctx, vsEnv)
	if len(groups) != 3 {
		t.Fatalf("expected 3 help groups, got %+v", groups)
	}
	if groups[0].Category != "Navigation" || groups[0].Entries[0].Title != "Command Palette" {
		t.Fatalf("unexpected first help group: %+v", groups[0])
	}
}
