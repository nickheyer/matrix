package keymap

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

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

// HostInterceptReason reports whether any stroke of seq is commonly intercepted by the hosting
// environment (e.g. VS Code workbench taking Ctrl+K, tmux taking Ctrl+B, GNU screen taking Ctrl+A)
// or cannot be reported at all by a terminal without the Kitty keyboard protocol (legacy encodings
// send Ctrl+I as Tab, Ctrl+H as Backspace, Ctrl+M/J as Enter, Ctrl+[ as Esc, Alt+Shift+1 as Alt+!, and
// have no encoding for Ctrl+Shift+<key>, Ctrl+digit/punctuation, Shift+Space, Ctrl/Shift+Enter,
// Ctrl+Tab, Ctrl/Shift+Backspace/Esc, or Super with text keys). Hosts swallow their prefix keys at
// every position of a chord, not just the first.
func HostInterceptReason(seq Sequence, env HostEnv) (string, bool) {
	for _, st := range seq {
		if reason, blocked := strokeInterceptReason(st.Canonical, env); blocked {
			return reason, true
		}
	}
	return "", false
}

func strokeInterceptReason(canon string, env HostEnv) (string, bool) {
	if env.InVSCode {
		switch canon {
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
	if env.InTmux && canon == "ctrl+b" {
		return "tmux intercepts Ctrl+B as its default command prefix", true
	}
	if env.InScreen && canon == "ctrl+a" {
		return "GNU screen intercepts Ctrl+A as its default command prefix", true
	}
	if !env.KittyKeyboard {
		return legacyKeyReason(canon)
	}
	return "", false
}

// legacyCtrlAliases maps Ctrl+<key> chords to the key a legacy terminal encoding reports instead.
var legacyCtrlAliases = map[string]string{"h": "Backspace", "i": "Tab", "j": "Enter", "m": "Enter", "[": "Esc"}

// legacyKeyReason reports why a canonical stroke cannot be received through the legacy (pre-Kitty)
// terminal key encoding, matching what term.InputParser can decode from such terminals.
func legacyKeyReason(canon string) (string, bool) {
	key := canon
	var mods string
	if strings.HasSuffix(canon, "++") {
		key, mods = "+", strings.TrimSuffix(canon, "++")
	} else if i := strings.LastIndexByte(canon, '+'); i > 0 {
		key, mods = canon[i+1:], canon[:i]
	}
	var ctrl, alt, super, shift bool
	for _, m := range strings.Split(mods, "+") {
		switch m {
		case "ctrl":
			ctrl = true
		case "alt":
			alt = true
		case "super":
			super = true
		case "shift":
			shift = true
		}
	}
	textKey := utf8.RuneCountInString(key) == 1
	letter := textKey && key[0] >= 'a' && key[0] <= 'z'
	switch {
	case ctrl && shift && !super && letter:
		return "terminals without Kitty keyboard protocol cannot distinguish Ctrl+Shift+letter from Ctrl+letter", true
	case (key == "enter" && (ctrl || shift)) || (key == "tab" && ctrl):
		// Enter only carries Alt (ESC CR); Tab carries Shift (CSI Z) and Alt (ESC Tab), never Ctrl.
		return "terminals without Kitty keyboard protocol do not reliably report modified Enter/Tab", true
	case super && (textKey || key == "space" || key == "enter" || key == "tab" || key == "backspace" || key == "esc"):
		return "terminals without Kitty keyboard protocol cannot report the Super modifier with this key", true
	case ctrl && textKey:
		if alias, ok := legacyCtrlAliases[key]; ok {
			return fmt.Sprintf("terminals without Kitty keyboard protocol send Ctrl+%s as %s", strings.ToUpper(key), alias), true
		}
		if shift {
			return fmt.Sprintf("terminals without Kitty keyboard protocol cannot report Ctrl+Shift+%s", key), true
		}
		if !letter && !strings.Contains(`\]^_`, key) {
			return fmt.Sprintf("terminals without Kitty keyboard protocol cannot report Ctrl+%s", key), true
		}
	case alt && shift && textKey && !letter:
		// ESC followed by the shifted character arrives as Alt+<that character> ("alt+!", not "alt+shift+1").
		return fmt.Sprintf("terminals without Kitty keyboard protocol send Alt+Shift+%s as Alt plus the shifted character", key), true
	case key == "space" && shift:
		return "terminals without Kitty keyboard protocol send Shift+Space as a plain Space", true
	case (key == "backspace" || key == "esc") && (ctrl || shift):
		return "terminals without Kitty keyboard protocol do not report Ctrl/Shift with Backspace or Esc", true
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

// String formats the environment interception warning for logs and diagnostics.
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

// KeysCommandPalette returns portable multi-alias keys for opening the command palette.
func KeysCommandPalette() []string { return []string{"ctrl+k", ":", "alt+p"} }

// KeysHelp returns portable multi-alias keys for opening the help overlay.
func KeysHelp() []string { return []string{"?", "f1"} }

// KeysSearch returns portable multi-alias keys for focusing search inputs.
func KeysSearch() []string { return []string{"/", "ctrl+f"} }

// KeysQuit returns portable multi-alias keys for quitting an application.
func KeysQuit() []string { return []string{"q", "ctrl+q"} }

// KeysQuitCtrl returns modifier-only portable multi-alias keys for quitting.
func KeysQuitCtrl() []string { return []string{"ctrl+q", "alt+q"} }

// KeysSave returns portable multi-alias keys for saving state or documents.
func KeysSave() []string { return []string{"ctrl+s", "alt+s"} }

// KeysRefresh returns portable multi-alias keys for refreshing views or data.
func KeysRefresh() []string { return []string{"ctrl+r", "f5"} }

// KeysCancel returns portable keys for dismissing dialogs or pending chords.
func KeysCancel() []string { return []string{"esc"} }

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
