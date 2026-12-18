package journal

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestKubeConfigMapMirror_DurabilityAcrossPodRestart(t *testing.T) {
	t.Parallel()

	client := fake.NewSimpleClientset()
	mirror, err := NewKubeConfigMapMirror(client, "paprika-e2e", "paprika-e2e-execution-journal")
	require.NoError(t, err)

	baseTime := time.Date(2026, 12, 15, 4, 0, 0, 0, time.UTC)
	dir1 := t.TempDir()
	store1, err := Open(StoreOptions{
		Dir:    dir1,
		Mirror: mirror,
		Now:    func() time.Time { return baseTime },
	})
	require.NoError(t, err)

	rec1, err := store1.RecordPipelineRun(t.Context(), &EventRecord{
		EventID:     "pipeline-run/prod/ci/exec-1/succeeded",
		Namespace:   "prod",
		Application: "checkout",
		Category:    CategoryPipelineRun,
		Operation:   "pipeline.run",
		Title:       "Pipeline ci succeeded",
		Status:      StatusPassed,
		PipelineRun: &PipelineRunFacts{
			PipelineNamespace: "prod",
			PipelineName:      "ci",
			RunName:           "exec-1",
			Outcome:           "succeeded",
		},
	})
	require.NoError(t, err)
	require.Equal(t, uint64(1), rec1.PipelineRun.RunNumber)

	require.NoError(t, store1.RecordGap(&RecorderGap{
		GapID:  "gap-restart-note",
		Reason: "operator_restart",
		Detail: "Planned pod replacement",
	}))

	cm, err := client.CoreV1().ConfigMaps("paprika-e2e").Get(t.Context(), "paprika-e2e-execution-journal", metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, kubeJournalValue, cm.Labels[kubeJournalLabel])
	require.NotEmpty(t, cm.BinaryData[kubeEventsGzipKey])
	require.NotEmpty(t, cm.BinaryData[kubeGapsGzipKey])
	require.NotEmpty(t, cm.Data[kubeMetaKey])

	// Simulate pod restart onto a brand-new emptyDir working directory.
	dir2 := t.TempDir()
	store2, err := Open(StoreOptions{
		Dir:    dir2,
		Mirror: mirror,
		Now:    func() time.Time { return baseTime.Add(time.Minute) },
	})
	require.NoError(t, err)

	loaded, ok := store2.GetPipelineRun("prod", "exec-1")
	require.True(t, ok)
	require.Equal(t, uint64(1), loaded.PipelineRun.RunNumber)
	q := store2.Query(&QueryOptions{Namespace: "prod", Categories: []EventCategory{CategoryPipelineRun}})
	require.Len(t, q.Events, 1)
	require.Len(t, q.Gaps, 1)

	// Monotonic run numbering continues across restart from the hydrated ConfigMap.
	rec2, err := store2.RecordPipelineRun(t.Context(), &EventRecord{
		EventID:     "pipeline-run/prod/ci/exec-2/failed",
		Namespace:   "prod",
		Application: "checkout",
		Category:    CategoryPipelineRun,
		Operation:   "pipeline.run",
		Title:       "Pipeline ci failed",
		Status:      StatusFailed,
		PipelineRun: &PipelineRunFacts{
			PipelineNamespace: "prod",
			PipelineName:      "ci",
			RunName:           "exec-2",
			Outcome:           "failed",
		},
	})
	require.NoError(t, err)
	require.Equal(t, uint64(2), rec2.PipelineRun.RunNumber)
}

func TestKubeConfigMapMirror_SeedsExistingLocalFilesOnMigration(t *testing.T) {
	t.Parallel()

	localDir := t.TempDir()
	localStore, err := Open(StoreOptions{Dir: localDir})
	require.NoError(t, err)
	_, err = localStore.RecordPipelineRun(t.Context(), &EventRecord{
		EventID:     "pipeline-run/prod/migrate/exec-1/succeeded",
		Namespace:   "prod",
		Application: "payments",
		Category:    CategoryPipelineRun,
		Operation:   "pipeline.run",
		Title:       "Migrated run",
		Status:      StatusPassed,
		PipelineRun: &PipelineRunFacts{
			PipelineNamespace: "prod",
			PipelineName:      "migrate",
			RunName:           "exec-1",
			Outcome:           "succeeded",
		},
	})
	require.NoError(t, err)

	client := fake.NewSimpleClientset()
	mirror, err := NewKubeConfigMapMirror(client, "paprika-system", "paprika-execution-journal")
	require.NoError(t, err)

	migrated, err := Open(StoreOptions{Dir: localDir, Mirror: mirror})
	require.NoError(t, err)
	run, ok := migrated.GetPipelineRun("prod", "exec-1")
	require.True(t, ok)
	require.Equal(t, uint64(1), run.PipelineRun.RunNumber)

	cm, err := client.CoreV1().ConfigMaps("paprika-system").Get(t.Context(), "paprika-execution-journal", metav1.GetOptions{})
	require.NoError(t, err)
	require.NotEmpty(t, cm.BinaryData[kubeEventsGzipKey])
}

func TestKubeConfigMapMirror_RetriesConflictAndSurfacesHardWriteErrors(t *testing.T) {
	t.Parallel()

	client := fake.NewSimpleClientset()
	var conflicts atomic.Int32
	client.PrependReactor("update", "configmaps", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		if conflicts.Add(1) == 1 {
			return true, nil, apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, "journal-cm", errors.New("stale resourceVersion"))
		}
		return false, nil, nil
	})

	mirror, err := NewKubeConfigMapMirror(client, "paprika-system", "journal-cm")
	require.NoError(t, err)

	store, err := Open(StoreOptions{Dir: t.TempDir(), Mirror: mirror})
	require.NoError(t, err)

	_, err = store.RecordPipelineRun(t.Context(), &EventRecord{
		EventID:     "evt-1",
		Namespace:   "prod",
		Application: "web",
		Category:    CategoryPipelineRun,
		Operation:   "pipeline.run",
		Title:       "First run",
		Status:      StatusPassed,
		PipelineRun: &PipelineRunFacts{PipelineNamespace: "prod", PipelineName: "ci", RunName: "r1", Outcome: "succeeded"},
	})
	require.NoError(t, err)

	// Second write hits an update conflict on attempt 1 and succeeds on retry.
	_, err = store.RecordPipelineRun(t.Context(), &EventRecord{
		EventID:     "evt-2",
		Namespace:   "prod",
		Application: "web",
		Category:    CategoryPipelineRun,
		Operation:   "pipeline.run",
		Title:       "Second run",
		Status:      StatusPassed,
		PipelineRun: &PipelineRunFacts{PipelineNamespace: "prod", PipelineName: "ci", RunName: "r2", Outcome: "succeeded"},
	})
	require.NoError(t, err)
	require.GreaterOrEqual(t, conflicts.Load(), int32(2))

	// Hard API failure surfaces an error and records a storage_write_error gap.
	client.PrependReactor("update", "configmaps", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("etcd unavailable")
	})
	_, err = store.RecordPipelineRun(t.Context(), &EventRecord{
		EventID:     "evt-3",
		Namespace:   "prod",
		Application: "web",
		Category:    CategoryPipelineRun,
		Operation:   "pipeline.run",
		Title:       "Third run",
		Status:      StatusPassed,
		PipelineRun: &PipelineRunFacts{PipelineNamespace: "prod", PipelineName: "ci", RunName: "r3", Outcome: "succeeded"},
	})
	require.ErrorContains(t, err, "etcd unavailable")
	res := store.Query(&QueryOptions{Namespace: "prod"})
	require.NotEmpty(t, res.Gaps)
	require.Equal(t, "storage_write_error", res.Gaps[len(res.Gaps)-1].Reason)
}

func TestNewKubeConfigMapMirror_Validation(t *testing.T) {
	t.Parallel()

	client := fake.NewSimpleClientset()
	_, err := NewKubeConfigMapMirror(nil, "ns", "cm")
	require.Error(t, err)
	_, err = NewKubeConfigMapMirror(client, "", "cm")
	require.Error(t, err)
	_, err = NewKubeConfigMapMirror(client, "ns", "")
	require.Error(t, err)

	// Hard Bootstrap error fails closed.
	client.PrependReactor("get", "configmaps", func(_ k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("forbidden")
	})
	mirror, err := NewKubeConfigMapMirror(client, "ns", "cm")
	require.NoError(t, err)
	_, err = Open(StoreOptions{Dir: t.TempDir(), Mirror: mirror, BootstrapContext: context.Background()})
	require.ErrorContains(t, err, "forbidden")
}
