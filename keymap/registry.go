package keymap

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Standard modal keymap mode names (custom mode strings are equally supported).
const (
	ModeAny     = ""
	ModeNormal  = "normal"
	ModeInsert  = "insert"
	ModeVisual  = "visual"
	ModeCommand = "command"
)

// EvalContext provides runtime context for evaluating active key bindings and When predicates.
type EvalContext struct {
	Mode    string
	FocusID string
	Data    any
}

// Binding declares a single keyboard command (single key, multi-key chord, or aliases)
// serving as the single source of truth for key dispatch, StatusBar hints, CommandPalette,
// and Help overlays.
type Binding struct {
	ID              string
	Keys            []string
	Category        string
	Title           string
	ShortLabel      string // Concise label for StatusBar hints (defaults to Title)
	Mode            string // Optional single mode (empty = all modes unless Modes is set)
	Modes           []string
	Scope           string                 // Optional focus ID filter (empty = global)
	When            func(EvalContext) bool // Optional runtime contextual predicate
	Hidden          bool                   // Exclude from StatusBar, CommandPalette, and Help
	HideFromHints   bool                   // Exclude from compact StatusBar only
	HideFromPalette bool                   // Exclude from CommandPalette only
	Priority        int                    // Higher priority wins ties & sorts earlier in StatusBar hints
	Run             func()
}

type compiledBinding struct {
	binding   Binding
	sequences []Sequence
	modes     []string // nil/empty means ModeAny
	order     int
}

func (cb *compiledBinding) matchesMode(mode string) bool {
	if len(cb.modes) == 0 {
		return true
	}
	for _, m := range cb.modes {
		if m == ModeAny || m == mode {
			return true
		}
	}
	return false
}

func (cb *compiledBinding) matchesContext(ctx EvalContext) bool {
	if !cb.matchesMode(ctx.Mode) {
		return false
	}
	if cb.binding.Scope != "" && cb.binding.Scope != ctx.FocusID {
		return false
	}
	if cb.binding.When != nil && !cb.binding.When(ctx) {
		return false
	}
	return true
}

func (cb *compiledBinding) primaryDisplayForEnv(env HostEnv) string {
	if len(cb.sequences) == 0 {
		return ""
	}
	for _, seq := range cb.sequences {
		if _, blocked := HostInterceptReason(seq, env); !blocked {
			return seq.Display()
		}
	}
	return cb.sequences[0].Display()
}

func (cb *compiledBinding) orderedDisplaysForEnv(env HostEnv) string {
	if len(cb.sequences) == 0 {
		return ""
	}
	var safe []string
	var blocked []string
	for _, seq := range cb.sequences {
		if _, isBlocked := HostInterceptReason(seq, env); isBlocked {
			blocked = append(blocked, seq.Display())
		} else {
			safe = append(safe, seq.Display())
		}
	}
	parts := append(safe, blocked...)
	return strings.Join(parts, " / ")
}

// ConflictKind classifies a keymap validation problem.
type ConflictKind uint8

// ConflictKind constants classify keybinding validation failures.
const (
	ConflictDuplicate ConflictKind = iota + 1
	ConflictPrefixShadow
	ConflictDuplicateID
)

// String returns the canonical string name of the ConflictKind.
func (k ConflictKind) String() string {
	switch k {
	case ConflictDuplicate:
		return "duplicate"
	case ConflictPrefixShadow:
		return "prefix-shadow"
	case ConflictDuplicateID:
		return "duplicate-id"
	default:
		return "unknown"
	}
}

// Conflict describes a binding collision or unreachable chord detected at startup/test time.
type Conflict struct {
	Kind          ConflictKind
	FirstID       string
	SecondID      string
	Sequence      string
	OtherSequence string
	Mode          string
	Scope         string
	Message       string
}

// Error implements the error interface by returning the conflict diagnostic message.
func (c Conflict) Error() string { return c.Message }

// Registry is an immutable compiled collection of key bindings with startup conflict validation.
type Registry struct {
	entries []compiledBinding
}

// New compiles bindings into an immutable Registry. Returns an error if any key sequence fails to parse.
func New(bindings ...Binding) (*Registry, error) {
	r := &Registry{entries: make([]compiledBinding, 0, len(bindings))}
	for i, b := range bindings {
		cb, err := compileBinding(b, i)
		if err != nil {
			return nil, err
		}
		r.entries = append(r.entries, cb)
	}
	return r, nil
}

// MustNew compiles bindings and panics if any key sequence is invalid.
func MustNew(bindings ...Binding) *Registry {
	r, err := New(bindings...)
	if err != nil {
		panic(err)
	}
	return r
}

// NewStrict compiles bindings and validates that zero duplicate or prefix-shadowing conflicts exist.
func NewStrict(bindings ...Binding) (*Registry, error) {
	r, err := New(bindings...)
	if err != nil {
		return nil, err
	}
	if conflicts := r.Validate(); len(conflicts) > 0 {
		errs := make([]error, len(conflicts))
		for i, c := range conflicts {
			errs[i] = c
		}
		return nil, errors.Join(errs...)
	}
	return r, nil
}

// MustNewStrict compiles and strictly validates bindings, panicking on any parse error or conflict.
func MustNewStrict(bindings ...Binding) *Registry {
	r, err := NewStrict(bindings...)
	if err != nil {
		panic(err)
	}
	return r
}

// With returns a new Registry containing all existing bindings plus additional bindings.
func (r *Registry) With(bindings ...Binding) (*Registry, error) {
	baseLen := 0
	if r != nil {
		baseLen = len(r.entries)
	}
	out := &Registry{entries: make([]compiledBinding, baseLen, baseLen+len(bindings))}
	if r != nil {
		copy(out.entries, r.entries)
	}
	for i, b := range bindings {
		cb, err := compileBinding(b, baseLen+i)
		if err != nil {
			return nil, err
		}
		out.entries = append(out.entries, cb)
	}
	return out, nil
}

// focusSensitive reports whether which bindings are active can depend on the focused element:
// some binding has a Scope, or a When predicate (which is given the focus to decide by).
func (r *Registry) focusSensitive() bool {
	if r == nil {
		return false
	}
	for i := range r.entries {
		if b := &r.entries[i].binding; b.Scope != "" || b.When != nil {
			return true
		}
	}
	return false
}

// Bindings returns a shallow copy of all registered bindings in declaration order.
func (r *Registry) Bindings() []Binding {
	if r == nil {
		return nil
	}
	out := make([]Binding, len(r.entries))
	for i, e := range r.entries {
		out[i] = e.binding
	}
	return out
}

// Active returns all bindings active in ctx, ordered by specificity (scoped first),
// Priority (descending), and declaration order.
func (r *Registry) Active(ctx EvalContext) []Binding {
	entries := r.activeEntries(ctx)
	out := make([]Binding, len(entries))
	for i, e := range entries {
		out[i] = e.binding
	}
	return out
}

func (r *Registry) activeEntries(ctx EvalContext) []compiledBinding {
	if r == nil || len(r.entries) == 0 {
		return nil
	}
	var out []compiledBinding
	for _, e := range r.entries {
		if e.matchesContext(ctx) {
			out = append(out, e)
		}
	}
	slices.SortStableFunc(out, func(a, b compiledBinding) int {
		aScoped := a.binding.Scope != ""
		bScoped := b.binding.Scope != ""
		if aScoped != bScoped {
			if aScoped {
				return -1
			}
			return 1
		}
		if a.binding.Priority != b.binding.Priority {
			return b.binding.Priority - a.binding.Priority
		}
		return a.order - b.order
	})
	return out
}

// Validate inspects the Registry for duplicate IDs, duplicate key bindings in overlapping
// mode+scope, and prefix-shadowing conflicts (e.g. binding both "g" and "g g" in the same mode+scope).
func (r *Registry) Validate() []Conflict {
	if r == nil || len(r.entries) == 0 {
		return nil
	}
	var conflicts []Conflict

	// 1. Check duplicate non-empty IDs.
	seenIDs := make(map[string]int, len(r.entries))
	for i, e := range r.entries {
		if e.binding.ID == "" {
			continue
		}
		if prevIdx, ok := seenIDs[e.binding.ID]; ok {
			conflicts = append(conflicts, Conflict{
				Kind:     ConflictDuplicateID,
				FirstID:  r.entries[prevIdx].binding.ID,
				SecondID: e.binding.ID,
				Message:  fmt.Sprintf("keymap conflict: duplicate binding ID %q", e.binding.ID),
			})
		} else {
			seenIDs[e.binding.ID] = i
		}
	}

	// 2. Pairwise key sequence duplicate and prefix-shadow checks.
	for i := 0; i < len(r.entries); i++ {
		a := &r.entries[i]
		for j := i + 1; j < len(r.entries); j++ {
			b := &r.entries[j]
			sameScope := a.binding.Scope == b.binding.Scope
			if !sameScope && a.binding.Scope != "" && b.binding.Scope != "" {
				continue // never active together
			}
			overlapMode, ok := overlappingMode(a.modes, b.modes)
			if !ok {
				continue
			}
			// Two bindings that both specify contextual When predicates may intentionally be mutually exclusive.
			if a.binding.When != nil && b.binding.When != nil {
				continue
			}

			for _, sa := range a.sequences {
				for _, sb := range b.sequences {
					if !sameScope {
						// A scoped binding deliberately overrides a global one with the same keys (or a
						// global chord) inside its scope. But a global binding that is a strict prefix of a
						// scoped chord fires first wherever the scoped binding is active (exact matches win
						// over pending chords), so the scoped chord can never complete.
						global, scoped, gs, ss, gi, si := a, b, sa, sb, i, j
						if a.binding.Scope != "" {
							global, scoped, gs, ss, gi, si = b, a, sb, sa, j, i
						}
						if len(gs) < len(ss) && ss.HasPrefix(gs) {
							shortID, longID := bindingLabel(global.binding, gi), bindingLabel(scoped.binding, si)
							conflicts = append(conflicts, Conflict{
								Kind:          ConflictPrefixShadow,
								FirstID:       shortID,
								SecondID:      longID,
								Sequence:      gs.Canonical(),
								OtherSequence: ss.Canonical(),
								Mode:          overlapMode,
								Scope:         scoped.binding.Scope,
								Message: fmt.Sprintf("keymap conflict: global %q (%s) shadows chord %q (%s) (mode=%q scope=%q)",
									gs.Display(), shortID, ss.Display(), longID, overlapMode, scoped.binding.Scope),
							})
						}
						continue
					}
					if sa.Equal(sb) {
						// Allow a prioritized conditional override (one has When + distinct Priority).
						if (a.binding.When != nil || b.binding.When != nil) && a.binding.Priority != b.binding.Priority {
							continue
						}
						conflicts = append(conflicts, Conflict{
							Kind:          ConflictDuplicate,
							FirstID:       bindingLabel(a.binding, i),
							SecondID:      bindingLabel(b.binding, j),
							Sequence:      sa.Canonical(),
							OtherSequence: sb.Canonical(),
							Mode:          overlapMode,
							Scope:         a.binding.Scope,
							Message: fmt.Sprintf("keymap conflict: %q bound by both %s and %s (mode=%q scope=%q)",
								sa.Display(), bindingLabel(a.binding, i), bindingLabel(b.binding, j), overlapMode, a.binding.Scope),
						})
						continue
					}
					if sa.HasPrefix(sb) || sb.HasPrefix(sa) {
						shorter, longer := sa, sb
						shortID, longID := bindingLabel(a.binding, i), bindingLabel(b.binding, j)
						if len(sb) < len(sa) {
							shorter, longer = sb, sa
							shortID, longID = longID, shortID
						}
						conflicts = append(conflicts, Conflict{
							Kind:          ConflictPrefixShadow,
							FirstID:       shortID,
							SecondID:      longID,
							Sequence:      shorter.Canonical(),
							OtherSequence: longer.Canonical(),
							Mode:          overlapMode,
							Scope:         a.binding.Scope,
							Message: fmt.Sprintf("keymap conflict: %q (%s) shadows chord %q (%s) (mode=%q scope=%q)",
								shorter.Display(), shortID, longer.Display(), longID, overlapMode, a.binding.Scope),
						})
					}
				}
			}
		}
	}

	return conflicts
}

func compileBinding(b Binding, order int) (compiledBinding, error) {
	seqs := make([]Sequence, 0, len(b.Keys))
	for _, ks := range b.Keys {
		seq, err := ParseSequence(ks)
		if err != nil {
			return compiledBinding{}, fmt.Errorf("binding %q: %w", bindingLabel(b, order), err)
		}
		seqs = append(seqs, seq)
	}
	var modes []string
	if b.Mode != "" {
		modes = append(modes, b.Mode)
	}
	for _, m := range b.Modes {
		if m == ModeAny {
			modes = nil
			break
		}
		if !slices.Contains(modes, m) {
			modes = append(modes, m)
		}
	}
	return compiledBinding{
		binding:   b,
		sequences: seqs,
		modes:     modes,
		order:     order,
	}, nil
}

func overlappingMode(a, b []string) (string, bool) {
	if len(a) == 0 && len(b) == 0 {
		return ModeAny, true
	}
	if len(a) == 0 {
		return b[0], true
	}
	if len(b) == 0 {
		return a[0], true
	}
	for _, ma := range a {
		if slices.Contains(b, ma) {
			return ma, true
		}
	}
	return "", false
}

func bindingLabel(b Binding, idx int) string {
	if b.ID != "" {
		return b.ID
	}
	if b.Title != "" {
		return b.Title
	}
	return fmt.Sprintf("#%d", idx)
}
