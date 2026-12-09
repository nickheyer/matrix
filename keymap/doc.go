// Package keymap provides a declarative keyboard shortcut registry, modal
// multi-key chord matcher, startup conflict validation, and host-interception
// awareness.
//
// Bindings are compiled once via [New], [MustNew], [NewStrict], or [MustNewStrict],
// matched incrementally via [Matcher] or [UseKeymap], audited against hosting
// terminal environments with [DetectHostEnv] and [Registry.EnvironmentWarnings],
// and displayed automatically in [HelpModal] and status bar hints.
package keymap
