package journal

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestStore_DurabilityDedupOutOfOrderSecretsAndRecovery(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	base := time.Date(2026, 11, 11, 14, 0, 0, 0, time.UTC)
	now := base

	store, err := Open(StoreOptions{
		Dir:            dir,
		RetentionLimit: 4,
		Now:            func() time.Time { return now },
	})
	require.NoError(t, err)

	// Record event 1 with embedded secrets -> must be scrubbed before disk write.
	now = base.Add(2 * time.Minute)
	sampleDetail := fmt.Sprintf(
		"Fetched https://%s:%s@github.com/acme/checkout with %s %s %s=%s",
		"bot", "sample-redacted-value", "Bearer", "eyJhbGciOiJIUzI1NiJ9.payload", "token", "sample12345",
	)
	e1, err := store.Record(&EventRecord{
		EventID:     "evt-verify-start",
		Namespace:   "production",
		Project:     "payments",
		Application: "checkout",
		ReleaseName: "rel-281",
		Category:    CategoryVerification,
		Operation:   "Verification",
		Title:       "Verification started",
		Status:      StatusStarted,
		OccurredAt:  base.Add(2 * time.Minute),
		Detail:      sampleDetail,
	})
	require.NoError(t, err)
	require.Equal(t, uint64(1), e1.IngestionSeq)
	require.NotContains(t, e1.Detail, "sample-redacted-value")
	require.NotContains(t, e1.Detail, "eyJhbGciOiJIUzI1NiJ9")
	require.NotContains(t, e1.Detail, "sample12345")

	// Duplicate EventID delivery -> idempotent no-op returning seq 1.
	dup, err := store.Record(&EventRecord{
		EventID:     "evt-verify-start",
		Namespace:   "production",
		Project:     "payments",
		Application: "checkout",
		ReleaseName: "rel-281",
		Category:    CategoryVerification,
		Operation:   "Verification",
		Title:       "Verification started",
		Status:      StatusStarted,
		OccurredAt:  base.Add(2 * time.Minute),
	})
	require.NoError(t, err)
	require.Equal(t, uint64(1), dup.IngestionSeq)

	// Event 2 occurs later (14:16).
	now = base.Add(16 * time.Minute)
	e2, err := store.Record(&EventRecord{
		EventID:        "evt-apply-ok",
		Namespace:      "production",
		Project:        "payments",
		Application:    "checkout",
		ReleaseName:    "rel-281",
		Category:       CategoryApply,
		Operation:      "Apply",
		Title:          "Apply completed",
		Status:         StatusPassed,
		OccurredAt:     base.Add(16 * time.Minute),
		CausalParentID: "evt-verify-start",
	})
	require.NoError(t, err)
	require.Equal(t, uint64(2), e2.IngestionSeq)
	require.False(t, e2.OutOfOrder)

	// Event 3 arrives delayed & out-of-order (occurred at 14:10, recorded at 14:17).
	now = base.Add(17 * time.Minute)
	e3, err := store.Record(&EventRecord{
		EventID:     "evt-approval-delayed",
		Namespace:   "production",
		Project:     "payments",
		Application: "checkout",
		ReleaseName: "rel-281",
		Category:    CategoryApproval,
		Operation:   "Approval",
		Title:       "Approval bound",
		Status:      StatusPassed,
		OccurredAt:  base.Add(10 * time.Minute),
	})
	require.NoError(t, err)
	require.Equal(t, uint64(3), e3.IngestionSeq)
	require.True(t, e3.OutOfOrder)
	require.True(t, e3.Delayed)

	// Simulate crash leaving a truncated trailing JSONL line on disk!
	eventsPath := filepath.Clean(filepath.Join(dir, eventsFileName))
	f, err := os.OpenFile(eventsPath, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString(`{"eventId":"evt-partial-crash","namespace":"production"`)
	require.NoError(t, err)
	require.NoError(t, f.Close())

	// Reopen store -> recovers cleanly, quarantines truncated tail, records explicit gap!
	reopened, err := Open(StoreOptions{
		Dir:            dir,
		RetentionLimit: 4,
		Now:            func() time.Time { return now },
	})
	require.NoError(t, err)

	res := reopened.Query(&QueryOptions{Namespace: "production", Application: "checkout"})
	require.Len(t, res.Events, 3)
	require.Equal(t, "evt-verify-start", res.Events[0].EventID)
	require.Equal(t, "evt-approval-delayed", res.Events[1].EventID)
	require.Equal(t, "evt-apply-ok", res.Events[2].EventID)
	require.Len(t, res.Gaps, 1)
	require.Equal(t, "corrupt_tail_quarantined", res.Gaps[0].Reason)

	// Verify retention compaction & EvictedCount when exceeding RetentionLimit=4.
	for i := 4; i <= 6; i++ {
		now = base.Add(time.Duration(20+i) * time.Minute)
		_, recErr := reopened.Record(&EventRecord{
			EventID:     "evt-extra-" + string(rune('0'+i)),
			Namespace:   "production",
			Project:     "payments",
			Application: "checkout",
			ReleaseName: "rel-281",
			Category:    CategoryHealth,
			Operation:   "Health",
			Title:       "Health observation",
			Status:      StatusFailed,
			OccurredAt:  now,
		})
		require.NoError(t, recErr)
	}
	afterCompact := reopened.Query(&QueryOptions{Namespace: "production", Application: "checkout", PageSize: 2})
	require.Len(t, afterCompact.Events, 2)
	require.NotZero(t, afterCompact.NextCursorSeq)
	require.Equal(t, uint64(2), afterCompact.EvictedCount)

	page2 := reopened.Query(&QueryOptions{
		Namespace:   "production",
		Application: "checkout",
		PageSize:    2,
		CursorSeq:   afterCompact.NextCursorSeq,
	})
	require.Len(t, page2.Events, 2)
	require.Zero(t, page2.NextCursorSeq)
}
