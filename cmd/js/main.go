// Command js is the Just Share CLI.
package main

import (
	"os"

	"github.com/fsaint/justshare/internal/cli"
)

func main() {
	if err := cli.NewRoot(os.Stdin, os.Stdout, os.Stderr).Execute(); err != nil {
		os.Exit(1)
	}
}
