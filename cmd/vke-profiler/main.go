package main

import (
	"fmt"
	"os"
)

func main() {
	command := newRootCommand(defaultDeps(), os.Stdout, os.Stderr)
	if err := command.Execute(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "vke-profiler:", publicError(err))
		os.Exit(1)
	}
}
