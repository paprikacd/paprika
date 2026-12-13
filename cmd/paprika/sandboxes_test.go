package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSandboxesCLISubcommands(t *testing.T) {
	ctx := context.Background()

	// 1) check-policy passes for valid alpine/restricted request.
	outFmt := outputJSON
	cmd := newSandboxesCmd(ctx, &outFmt)
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetArgs([]string{"check-policy", "--project", "team-alpha", "--ns", "alpha-ns", "--image", "alpine:3.20"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("check-policy valid: %v (out=%s)", err, stdout.String())
	}
	if !strings.Contains(stdout.String(), `"policyAuthorized": true`) {
		t.Fatalf("expected authorized json, got %s", stdout.String())
	}

	// 2) benchmark emits JSON report with warm hit rate.
	stdout.Reset()
	cmd = newSandboxesCmd(ctx, &outFmt)
	cmd.SetOut(&stdout)
	cmd.SetArgs([]string{"benchmark", "--samples", "4", "--warm-enabled=true"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("benchmark: %v", err)
	}
	if !strings.Contains(stdout.String(), `"warmHitRate": 1`) {
		t.Fatalf("expected warmHitRate 1 in benchmark output, got %s", stdout.String())
	}

	// 3) vk-check accepts clean Pod and rejects hostNetwork Pod.
	dir := t.TempDir()
	goodPath := filepath.Join(dir, "good.yaml")
	badPath := filepath.Join(dir, "bad.yaml")
	_ = os.WriteFile(goodPath, []byte("apiVersion: v1\nkind: Pod\nmetadata:\n  name: clean-pod\n  namespace: default\nspec:\n  containers:\n    - name: runner\n      image: alpine:3.20\n      command: [\"/bin/true\"]\n"), 0o600)
	_ = os.WriteFile(badPath, []byte("apiVersion: v1\nkind: Pod\nmetadata:\n  name: bad-pod\n  namespace: default\nspec:\n  hostNetwork: true\n  containers:\n    - name: runner\n      image: alpine:3.20\n      command: [\"/bin/true\"]\n"), 0o600)

	stdout.Reset()
	cmd = newSandboxesCmd(ctx, &outFmt)
	cmd.SetOut(&stdout)
	cmd.SetArgs([]string{"vk-check", goodPath})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("vk-check good pod: %v", err)
	}

	stdout.Reset()
	cmd = newSandboxesCmd(ctx, &outFmt)
	cmd.SetOut(&stdout)
	cmd.SetArgs([]string{"vk-check", badPath})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "hostNetwork") {
		t.Fatalf("expected vk-check rejection for hostNetwork, got err=%v", err)
	}
}
