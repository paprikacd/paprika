package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCredentialEnvironment(t *testing.T) {
	t.Setenv("AGENT37_API_TOKEN", " fallback ")
	t.Setenv("AGENT37_API_KEY", " ")
	if key, err := credential(""); err != nil || key != "fallback" {
		t.Fatal("missing token fallback")
	}
	t.Setenv("AGENT37_API_KEY", " preferred ")
	if key, err := credential(""); err != nil || key != "preferred" {
		t.Fatal("key must keep precedence")
	}
}

func TestEnvironmentFileIsIsolated(t *testing.T) {
	t.Setenv("AGENT37_API_KEY", "other-workspace")
	t.Setenv("BOAT_API_KEY", "unrelated")
	path := filepath.Join(t.TempDir(), ".env")
	if _, err := credential(path); err == nil {
		t.Fatal("missing file must fail")
	}
	for _, tc := range []struct {
		input, want string
		fail        bool
	}{
		{"export AGENT37_API_TOKEN='from-file' # local\r\nBOAT_API_KEY=private\n", "from-file", false},
		{"# AGENT37_API_TOKEN=unused\nAGENT37_API_KEY = \"from-file\"\n", "from-file", false},
		{"AGENT37_API_TOKEN=plain\nAGENT37_API_KEY=plain", "plain", false},
		{"# comment\nBOAT_API_KEY=private\n", "", false},
		{"AGENT37_API_TOKEN=private\nAGENT37_API_KEY=second", "", true},
		{"AGENT37_API_KEY=$BOAT_API_KEY", "", true},
		{"AGENT37_API_KEY=$(private)", "", true},
	} {
		if err := os.WriteFile(path, []byte(tc.input), 0600); err != nil {
			t.Fatal(err)
		}
		key, err := credential(path)
		if (err != nil) != tc.fail || key != tc.want || (err != nil && strings.Contains(err.Error(), "private")) {
			t.Fatal("credential selection or error redaction failed")
		}
	}
	if os.Getenv("BOAT_API_KEY") != "unrelated" {
		t.Fatal("unexpected change to the process environment")
	}
}
