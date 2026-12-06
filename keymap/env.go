package keymap

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nickheyer/matrix/term"
)

// HostEnv describes the hosting terminal, IDE, or multiplexer environment so keymap can
// detect host-intercepted bindings and automatically promote safe working aliases in hints.
type HostEnv struct {
	InVSCode      bool
	InTmux        bool
	InScreen      bool
	InSSH         bool
	KittyKeyboard bool
}

// HostEnvFromCapabilities derives a HostEnv from detected (or test-simulated) term.Capabilities.
func HostEnvFromCapabilities(caps term.Capabilities) HostEnv {
	return HostEnv{
		InVSCode:      caps.InVSCode,
		InTmux:        caps.InTmux,
		InScreen:      caps.InScreen,
		InSSH:         caps.InSSH,
		KittyKeyboard: caps.KittyKeyboard,
	}
}

// DetectHostEnv inspects the live OS terminal environment.
func DetectHostEnv() HostEnv {
	return HostEnvFromCapabilities(term.DetectCapabilities())
}

// HostInterceptReason reports whether seq's leading stroke is commonly intercepted by the
// hosting environment (e.g. VS Code workbench taking Ctrl+K, tmux taking Ctrl+B, or legacy
// terminals unable to report Ctrl+Shift+letter without Kitty CSI u).
func HostInterceptReason(seq Sequence, env HostEnv) (string, bool) {
	if len(seq) == 0 {
		return "", false
	}
	lead := seq[0].Canonical

	if env.InVSCode {
		switch lead {
		case "ctrl+k":
			return "VS Code integrated terminal intercepts Ctrl+K as a chord prefix", true
		case "ctrl+p":
			return "VS Code integrated terminal intercepts Ctrl+P for Quick Open", true
		case "ctrl+b":
			return "VS Code integrated terminal intercepts Ctrl+B for Sidebar toggle", true
		case "ctrl+shift+p":
			return "VS Code integrated terminal intercepts Ctrl+Shift+P for Command Palette", true
		case "f1":
			return "VS Code integrated terminal intercepts F1 for Command Palette", true
		}
	}

	if env.InTmux && lead == "ctrl+b" {
		return "tmux intercepts Ctrl+B as its default command prefix", true
	}
	if env.InScreen && lead == "ctrl+a" {
		return "GNU screen intercepts Ctrl+A as its default command prefix", true
	}

	if !env.KittyKeyboard {
		if strings.HasPrefix(lead, "ctrl+shift+") && len(lead) == len("ctrl+shift+a") {
			return "terminals without Kitty keyboard protocol cannot distinguish Ctrl+Shift+letter from Ctrl+letter", true
		}
		if lead == "ctrl+enter" || lead == "shift+enter" || lead == "ctrl+tab" {
			return "terminals without Kitty keyboard protocol do not reliably report modified Enter/Tab", true
		}
	}

	return "", false
}

// EnvWarning describes a keybinding sequence that is shadowed by the host terminal environment.
type EnvWarning struct {
	BindingID       string
	Sequence        string
	Reason          string
	HasSafeFallback bool
	SafeFallback    string
}

func (w EnvWarning) String() string {
	if w.HasSafeFallback {
		return fmt.Sprintf("keymap warning (%s): %s is intercepted (%s); using fallback %s",
			w.BindingID, w.Sequence, w.Reason, w.SafeFallback)
	}
	return fmt.Sprintf("keymap warning (%s): %s is intercepted (%s) and has no safe fallback alias",
		w.BindingID, w.Sequence, w.Reason)
}

// EnvironmentWarnings audits every binding in r against env, reporting intercepted keys
// and whether a safe fallback alias is available.
func (r *Registry) EnvironmentWarnings(env HostEnv) []EnvWarning {
	if r == nil {
		return nil
	}
	var out []EnvWarning
	for i, e := range r.entries {
		safeFallback := ""
		for _, seq := range e.sequences {
			if _, blocked := HostInterceptReason(seq, env); !blocked {
				safeFallback = seq.Display()
				break
			}
		}
		for _, seq := range e.sequences {
			if reason, blocked := HostInterceptReason(seq, env); blocked {
				out = append(out, EnvWarning{
					BindingID:       bindingLabel(e.binding, i),
					Sequence:        seq.Display(),
					Reason:          reason,
					HasSafeFallback: safeFallback != "",
					SafeFallback:    safeFallback,
				})
			}
		}
	}
	return out
}

// Standard portable multi-alias key presets. When paired with UseKeymap, host-intercepted
// chords (such as Ctrl+K in VS Code) automatically promote the first safe fallback (such as ":")
// in StatusBar hints, CommandPalette badges, and HelpModal.

func KeysCommandPalette() []string { return []string{"ctrl+k", ":", "alt+p"} }
func KeysHelp() []string           { return []string{"?", "f1"} }
func KeysSearch() []string         { return []string{"/", "ctrl+f"} }
func KeysQuit() []string           { return []string{"q", "ctrl+q"} }
func KeysQuitCtrl() []string       { return []string{"ctrl+q", "alt+q"} }
func KeysSave() []string           { return []string{"ctrl+s", "alt+s"} }
func KeysRefresh() []string        { return []string{"ctrl+r", "f5"} }
func KeysCancel() []string         { return []string{"esc"} }

// Overrides maps Binding.ID to replacement key sequence specs (an empty slice disables the binding).
// Suitable for loading user-customized keybindings from JSON/YAML/TOML configuration files.
type Overrides map[string][]string

// ParseOverridesJSON parses a JSON object mapping binding IDs to arrays of key strings,
// e.g. `{"palette": ["ctrl+g", ":"], "quit": ["ctrl+q"]}`.
func ParseOverridesJSON(data []byte) (Overrides, error) {
	var ov Overrides
	if err := json.Unmarshal(data, &ov); err != nil {
		return nil, fmt.Errorf("keymap: parse overrides json: %w", err)
	}
	return ov, nil
}

// WithOverrides returns a new Registry with user key overrides applied by Binding.ID.
// Bindings whose ID appears with an empty slice are unbound cleanly.
func (r *Registry) WithOverrides(overrides Overrides) (*Registry, error) {
	if r == nil || len(overrides) == 0 {
		return r, nil
	}
	nextBindings := make([]Binding, 0, len(r.entries))
	for _, e := range r.entries {
		b := e.binding
		if customKeys, ok := overrides[b.ID]; ok && b.ID != "" {
			if len(customKeys) == 0 {
				continue
			}
			cp := make([]string, len(customKeys))
			copy(cp, customKeys)
			b.Keys = cp
		}
		nextBindings = append(nextBindings, b)
	}
	return New(nextBindings...)
}
