package main

import (
	"fmt"
	"os"

	"github.com/nickheyer/matrix/devtools"
)

func main() {
	sock := os.Getenv("MATRIX_DEVTOOLS_SOCK")
	args := os.Args[1:]
	if len(args) >= 1 && args[0] == "attach" {
		args = args[1:]
	}
	if len(args) >= 1 && args[0] != "" {
		sock = args[0]
	}
	if sock == "" {
		fmt.Fprintln(os.Stderr, "usage: matrix-devtools attach <unix-socket-path> (or set MATRIX_DEVTOOLS_SOCK)")
		os.Exit(2)
	}
	if err := devtools.RunRemoteTUI(sock); err != nil {
		fmt.Fprintf(os.Stderr, "matrix-devtools error: %v\n", err)
		os.Exit(1)
	}
}
