//go:build unix && !linux

package term

import (
	"os"
	"testing"
)

func openTestPTY(t *testing.T) (master, slave *os.File, ok bool) {
	t.Helper()
	return nil, nil, false
}
