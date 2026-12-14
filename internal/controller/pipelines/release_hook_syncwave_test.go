package pipelines

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	paprikav1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/engine/hooks"
)

func TestSetHookStatusRecordsSyncWave(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	rel := &paprikav1.Release{}

	paprikaWaveObj := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "batch/v1",
			"kind":       "Job",
			"metadata": map[string]any{
				"name":        "migrate",
				"namespace":   "prod",
				"annotations": map[string]any{syncWaveAnnotation: "-1"},
			},
		},
	}
	argoWaveObj := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "batch/v1",
			"kind":       "Job",
			"metadata": map[string]any{
				"name":        "seed",
				"namespace":   "prod",
				"annotations": map[string]any{argoSyncWaveAnnotation: "3"},
			},
		},
	}
	defaultWaveObj := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "batch/v1",
			"kind":       "Job",
			"metadata": map[string]any{
				"name":      "smoke",
				"namespace": "prod",
			},
		},
	}

	idx0 := setHookStatus(rel, -1, paprikaWaveObj, hooks.PhasePreSync, hookStatusRunning, "", now)
	setHookStatus(rel, idx0, paprikaWaveObj, hooks.PhasePreSync, hookStatusSucceeded, "done", now.Add(5*time.Second))
	setHookStatus(rel, -1, argoWaveObj, hooks.PhaseSync, hookStatusRunning, "", now)
	setHookStatus(rel, -1, defaultWaveObj, hooks.PhasePostSync, hookStatusSucceeded, "ok", now)

	require.Len(t, rel.Status.HookStatuses, 3)
	assert.Equal(t, int32(-1), rel.Status.HookStatuses[0].SyncWave)
	assert.Equal(t, hookStatusSucceeded, rel.Status.HookStatuses[0].Status)
	assert.Equal(t, int32(3), rel.Status.HookStatuses[1].SyncWave)
	assert.Equal(t, int32(0), rel.Status.HookStatuses[2].SyncWave)
}
