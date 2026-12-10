package input

import (
	"fmt"
	"strings"
)

// Command describes an executable action surfaced in command palettes,
// menus, or action launchers.
type Command struct {
	ID       string
	Category string
	Title    string
	Subtitle string
	Shortcut string
	Keys     []string
	Disabled bool
	Action   func()
}

// KeyHint describes a compact key-to-label pair for footer or status bars.
type KeyHint struct {
	Key   string
	Label string
	Group string
}

// HelpEntry represents one formatted shortcut entry for a help overlay.
type HelpEntry struct {
	Keys     string
	Title    string
	Category string
	Mode     string
}

// HelpGroup groups [HelpEntry] items under a single category heading.
type HelpGroup struct {
	Category string
	Entries  []HelpEntry
}

// FocusSensitive reports whether any binding in r restricts activation to a
// specific FocusID scope.
func (r *Registry) FocusSensitive() bool {
	return r != nil && r.focusSensitive()
}

// Hints returns up to maxHints (<=0 means unlimited) [KeyHint] items active in
// ctx, excluding hidden bindings and promoting host-safe aliases for env.
func (r *Registry) Hints(ctx EvalContext, env HostEnv, maxHints int) []KeyHint {
	if r == nil {
		return nil
	}
	entries := r.activeEntries(ctx)
	hints := make([]KeyHint, 0, len(entries))
	for _, e := range entries {
		b := e.binding
		if b.Hidden || b.HideFromHints {
			continue
		}
		keyDisp := e.primaryDisplayForEnv(env)
		if keyDisp == "" {
			continue
		}
		lbl := b.ShortLabel
		if lbl == "" {
			lbl = b.Title
		}
		if lbl == "" {
			lbl = b.ID
		}
		hints = append(hints, KeyHint{
			Key:   keyDisp,
			Label: lbl,
			Group: b.Category,
		})
		if maxHints > 0 && len(hints) >= maxHints {
			break
		}
	}
	return hints
}

// Commands returns active [Command] entries filtered by ctx with host-safe
// shortcut labels for env.
func (r *Registry) Commands(ctx EvalContext, env HostEnv) []Command {
	if r == nil {
		return nil
	}
	entries := r.activeEntries(ctx)
	cmds := make([]Command, 0, len(entries))
	for i, e := range entries {
		b := e.binding
		if b.Hidden || b.HideFromPalette {
			continue
		}
		id := b.ID
		if id == "" {
			id = fmt.Sprintf("binding-%d", i)
		}
		cat := b.Category
		if cat == "" {
			cat = "General"
		}
		title := b.Title
		if title == "" {
			title = b.ShortLabel
		}
		if title == "" {
			title = id
		}
		keys := make([]string, 0, len(e.sequences))
		for _, seq := range e.sequences {
			keys = append(keys, seq.Display())
		}
		cmds = append(cmds, Command{
			ID:       id,
			Category: cat,
			Title:    title,
			Shortcut: e.primaryDisplayForEnv(env),
			Keys:     keys,
			Action:   b.Run,
		})
	}
	return cmds
}

// HelpGroups returns active non-hidden bindings grouped by category in
// first-seen order, ordering host-safe aliases before blocked ones.
func (r *Registry) HelpGroups(ctx EvalContext, env HostEnv) []HelpGroup {
	if r == nil {
		return nil
	}
	entries := r.activeEntries(ctx)
	groupIndex := make(map[string]int)
	var groups []HelpGroup
	for _, e := range entries {
		b := e.binding
		if b.Hidden {
			continue
		}
		cat := b.Category
		if cat == "" {
			cat = "General"
		}
		idx, ok := groupIndex[cat]
		if !ok {
			idx = len(groups)
			groupIndex[cat] = idx
			groups = append(groups, HelpGroup{Category: cat})
		}
		title := b.Title
		if title == "" {
			title = b.ShortLabel
		}
		if title == "" {
			title = b.ID
		}
		var modeLabel string
		if len(e.modes) > 0 {
			modeLabel = strings.Join(e.modes, ",")
		}
		groups[idx].Entries = append(groups[idx].Entries, HelpEntry{
			Keys:     e.orderedDisplaysForEnv(env),
			Title:    title,
			Category: cat,
			Mode:     modeLabel,
		})
	}
	return groups
}
