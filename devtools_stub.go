//go:build !devtools

package matrix

import "context"

// DevToolsBuiltIn reports whether the binary was compiled with `-tags devtools`.
func DevToolsBuiltIn() bool { return false }

func applyBuiltInDevTools(*Options) {}

func maybeAttachDevTools(context.Context, Options) (bool, error) {
	return false, nil
}
