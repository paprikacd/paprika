package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == oidcRunnerMarker {
		os.Exit(runOIDCRunnerProcess(os.Args, os.Stdin, os.Stdout, os.Stderr))
	}
	command := newRootCommand(defaultDeps(), os.Stdout, os.Stderr)
	if err := command.Execute(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "vke-profiler:", err)
		os.Exit(1)
	}
}
