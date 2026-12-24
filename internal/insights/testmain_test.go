package insights

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	// Skip hardware fsync flushes during unit tests unless explicitly requested;
	// atomic temp-file write + rename + reopen paths remain fully exercised, and
	// TestPersistFile_DurabilityFsync verifies the real fsync code path directly.
	if os.Getenv("PAPRIKA_TEST_FSYNC") != "1" {
		persistFsync.Store(false)
	}
	os.Exit(m.Run())
}

func TestPersistFile_DurabilityFsync(t *testing.T) {
	prev := persistFsync.Swap(true)
	defer persistFsync.Store(prev)

	dir := t.TempDir()
	want := []byte(`{"schemaVersion":1,"id":"durable"}`)
	require.NoError(t, persistFile(dir, "durable", want))

	got, err := os.ReadFile(filepath.Join(dir, "durable.json")) //nolint:gosec // test temp directory
	require.NoError(t, err)
	require.Equal(t, want, got)
}
