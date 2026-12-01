package insights

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOwnershipStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store, err := newOwnershipStore(dir)
	require.NoError(t, err)

	record := Ownership{Manager: "cli", Source: "git@example.test:team/dashboards.git", AppliedAt: "2026-12-01T01:02:03Z"}
	require.NoError(t, store.set(ownershipDashboards, "checkout-health", record))

	got, ok := store.get(ownershipDashboards, "checkout-health")
	require.True(t, ok)
	require.Equal(t, record, got)

	reopened, err := newOwnershipStore(dir)
	require.NoError(t, err)
	got, ok = reopened.get(ownershipDashboards, "checkout-health")
	require.True(t, ok, "a record survives a reopen")
	require.Equal(t, record, got)

	_, ok = reopened.get(ownershipSavedQueries, "checkout-health")
	require.False(t, ok, "kinds do not share ids")

	stored, err := os.ReadFile(filepath.Join(dir, "ownership", ownershipDashboards, "checkout-health.json")) //nolint:gosec // Test reads its own temporary directory.
	require.NoError(t, err)
	require.JSONEq(t, `{"manager":"cli","source":"git@example.test:team/dashboards.git","appliedAt":"2026-12-01T01:02:03Z"}`, string(stored))
}

func TestOwnershipStoreClearIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	store, err := newOwnershipStore(dir)
	require.NoError(t, err)

	require.NoError(t, store.clear(ownershipDashboards, "never-set"), "no record is not an error")

	require.NoError(t, store.set(ownershipSavedQueries, "errors", Ownership{Manager: "mcp", Source: "repo", AppliedAt: "2026-12-01T00:00:00Z"}))
	require.NoError(t, store.clear(ownershipSavedQueries, "errors"))
	require.NoError(t, store.clear(ownershipSavedQueries, "errors"), "a second clear is not an error")

	_, ok := store.get(ownershipSavedQueries, "errors")
	require.False(t, ok)
	_, err = os.Stat(filepath.Join(dir, "ownership", ownershipSavedQueries, "errors.json"))
	require.ErrorIs(t, err, os.ErrNotExist, "the file is removed")

	reopened, err := newOwnershipStore(dir)
	require.NoError(t, err)
	require.Empty(t, reopened.all(ownershipSavedQueries))
}

func TestOwnershipStoreRefusesBadKindAndID(t *testing.T) {
	store, err := newOwnershipStore(t.TempDir())
	require.NoError(t, err)
	record := Ownership{Manager: "cli", Source: "repo", AppliedAt: "2026-12-01T00:00:00Z"}

	require.Error(t, store.set("widgets", "ok", record), "an unknown kind is refused")
	require.Error(t, store.set(ownershipDashboards, "../escape", record), "an invalid id is refused")
	require.Error(t, store.clear("widgets", "ok"))
	require.Error(t, store.clear(ownershipDashboards, "../escape"))
}

func TestOwnershipStoreSkipsBadFiles(t *testing.T) {
	dir := t.TempDir()
	kindDir := filepath.Join(dir, "ownership", ownershipDashboards)
	require.NoError(t, os.MkdirAll(kindDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(kindDir, "_bad-stem.json"), []byte(`{"manager":"cli","source":"repo","appliedAt":"2026-12-01T00:00:00Z"}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(kindDir, "broken.json"), []byte("{not json"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(kindDir, "good.json"), []byte(`{"manager":"terraform","source":"ws","appliedAt":"2026-12-01T00:00:00Z"}`), 0o600))

	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	store, err := newOwnershipStore(dir)
	require.NoError(t, err, "bad files never stop startup")

	require.Len(t, store.all(ownershipDashboards), 1)
	got, ok := store.get(ownershipDashboards, "good")
	require.True(t, ok)
	require.Equal(t, "terraform", got.Manager)

	require.Contains(t, logs.String(), "level=WARN")
	require.Contains(t, logs.String(), filepath.Join(kindDir, "_bad-stem.json"), "the warning names the file")
	require.Contains(t, logs.String(), filepath.Join(kindDir, "broken.json"), "the warning names the file")

	for _, name := range []string{"_bad-stem.json", "broken.json"} {
		_, err := os.Stat(filepath.Join(kindDir, name))
		require.NoError(t, err, "a skipped file is left in place")
	}
}

func TestOwnershipStoreGenerationMoves(t *testing.T) {
	store, err := newOwnershipStore(t.TempDir())
	require.NoError(t, err)
	start := store.generation()

	require.NoError(t, store.set(ownershipDashboards, "a", Ownership{Manager: "cli", Source: "repo", AppliedAt: "2026-12-01T00:00:00Z"}))
	afterSet := store.generation()
	require.Greater(t, afterSet, start, "a set moves the generation")

	require.NoError(t, store.clear(ownershipDashboards, "a"))
	require.Greater(t, store.generation(), afterSet, "a clear moves the generation")
}

func TestOwnershipStoreAllIsACopy(t *testing.T) {
	store, err := newOwnershipStore(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, store.set(ownershipDashboards, "a", Ownership{Manager: "cli", Source: "repo", AppliedAt: "2026-12-01T00:00:00Z"}))

	copied := store.all(ownershipDashboards)
	require.Len(t, copied, 1)
	delete(copied, "a")
	copied["b"] = Ownership{Manager: "mcp"}

	again := store.all(ownershipDashboards)
	require.Len(t, again, 1, "changing the copy does not change the store")
	_, ok := again["a"]
	require.True(t, ok)
}
