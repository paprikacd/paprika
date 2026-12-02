package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLocalSandboxLifecycle(t *testing.T) {
	assets := os.Getenv("KUBEBUILDER_ASSETS")
	if assets == "" {
		t.Skip("make test supplies the envtest binaries")
	}
	// Even with ambient credentials configured, the lab must create its own control plane.
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "unusable-config"))
	t.Setenv("USE_EXISTING_CLUSTER", "true")
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	var out bytes.Buffer
	require.NoError(t, runLab(ctx, &options{root: filepath.Join("..", ".."), assets: assets}, &out, io.Discard))
	var result report
	require.NoError(t, json.Unmarshal(out.Bytes(), &result))
	require.NotEmpty(t, result.Kubernetes)
	require.True(t, result.RecoveredReceipt)
	require.True(t, result.ReplacementProtected)
	require.Equal(t, "hello from Paprika\n", result.Stdout)
	require.Equal(t, []string{"idle", "maximum"}, result.TTLReclaimed)
	require.Zero(t, result.RemainingInstances)
}
