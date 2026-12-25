package main

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

var (
	codeFence     = regexp.MustCompile("(?ms)^[ \t]*```([a-z]*)[^\n]*\n(.*?)^[ \t]*```")
	commandEnd    = regexp.MustCompile(`\s+(\||>|&&|;|#|2>).*$`)
	documentRoots = []string{
		"README.md", "demo", "docs/cli.md", "docs/features.md", "docs/getting-started.md", "docs/guides",
		"landing/content", "plugins",
	}
)

// Every paprika command in a shell block of the published docs must exist, with the flags it is shown with.
func TestDocumentedCommandsExist(t *testing.T) {
	root := filepath.Join("..", "..")
	checked := 0
	for _, base := range documentRoots {
		err := filepath.WalkDir(filepath.Join(root, base), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || filepath.Ext(path) != ".md" {
				return err
			}
			content, err := os.ReadFile(path) // #nosec G304 G122 -- a documentation file found by walking the repository.
			if err != nil {
				return err
			}
			for _, fence := range codeFence.FindAllStringSubmatch(string(content), -1) {
				switch fence[1] {
				case "", "sh", "bash", "shell", "console":
				default:
					continue
				}
				for _, line := range strings.Split(strings.ReplaceAll(fence[2], "\\\n", " "), "\n") {
					line = strings.TrimPrefix(strings.TrimSpace(line), "$ ")
					if strings.HasPrefix(line, "paprika ") {
						checked++
						checkDocumentedCommand(t, path, line)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", base, err)
		}
	}
	if checked < 50 {
		t.Fatalf("checked only %d commands; this test no longer finds the documented ones", checked)
	}
}

func checkDocumentedCommand(t *testing.T, path, line string) {
	t.Helper()
	args := strings.Fields(commandEnd.ReplaceAllString(line, ""))[1:]
	root := newRootCmd(context.Background())
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	root.InitDefaultVersionFlag()
	command, rest, err := root.Find(args)
	if err != nil {
		t.Errorf("%s shows %q: %v", path, line, err)
		return
	}
	if command.HasSubCommands() && !command.Runnable() && len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		t.Errorf("%s shows %q, but %q has no command %q", path, line, command.CommandPath(), rest[0])
		return
	}
	for _, arg := range args {
		name, isFlag := strings.CutPrefix(arg, "--")
		name, _, _ = strings.Cut(name, "=")
		if !isFlag || name == "" || hasFlag(command, name) {
			continue
		}
		t.Errorf("%s shows %q, but %q has no flag --%s", path, line, command.CommandPath(), name)
	}
}

func hasFlag(command *cobra.Command, name string) bool {
	command.InitDefaultHelpFlag()
	return command.Flags().Lookup(name) != nil || command.InheritedFlags().Lookup(name) != nil
}
