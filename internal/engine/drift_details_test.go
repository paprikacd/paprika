package engine

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

func TestComputeObjectFieldDrift_F21DeploymentReplicasAndCPURequest(t *testing.T) {
	t.Parallel()

	observedAt := metav1.NewTime(time.Date(2026, 11, 10, 14, 15, 0, 0, time.UTC))
	desired := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			"metadata": map[string]any{
				"name":      "checkout-service",
				"namespace": "payments",
				"labels":    map[string]any{"app": "checkout"},
			},
			"spec": map[string]any{
				"replicas": int64(4),
				"template": map[string]any{
					"spec": map[string]any{
						"containers": []any{
							map[string]any{
								"name":  "app",
								"image": "ghcr.io/acme/checkout:v2.8.0",
								"resources": map[string]any{
									"requests": map[string]any{
										"cpu":    "200m",
										"memory": "1Gi",
									},
								},
							},
						},
					},
				},
			},
		},
	}

	live := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			"metadata": map[string]any{
				"name":            "checkout-service",
				"namespace":       "payments",
				"resourceVersion": "99120",
				"labels":          map[string]any{"app": "checkout", "extra": "server-label"},
				"annotations": map[string]any{
					"deployment.kubernetes.io/revision": "14",
				},
			},
			"spec": map[string]any{
				"replicas": int64(3),
				"template": map[string]any{
					"spec": map[string]any{
						"containers": []any{
							map[string]any{
								"name":  "app",
								"image": "ghcr.io/acme/checkout:v2.8.0",
								"resources": map[string]any{
									"requests": map[string]any{
										"cpu":    "250m",
										"memory": "1024Mi", // Equivalent quantity to 1Gi — must normalize as equal!
									},
								},
							},
						},
					},
				},
			},
			"status": map[string]any{
				"availableReplicas": int64(3),
			},
		},
	}
	live.SetManagedFields([]metav1.ManagedFieldsEntry{
		{
			Manager:  "paprika-controller",
			Time:     &metav1.Time{Time: observedAt.Add(-10 * time.Minute)},
			FieldsV1: &metav1.FieldsV1{Raw: []byte(`{"f:spec":{"f:template":{"f:spec":{"f:containers":{"k:{\"name\":\"app\"}":{"f:resources":{"f:requests":{"f:cpu":{}}}}}}}}}`)},
		},
		{
			Manager:  "kube-controller-manager",
			Time:     &observedAt,
			FieldsV1: &metav1.FieldsV1{Raw: []byte(`{"f:spec":{"f:replicas":{}}}`)},
		},
	})

	ignoreRules := []pipelinesv1alpha1.IgnoreDiff{
		{
			Group:        "apps",
			Kind:         "Deployment",
			Name:         "checkout-service",
			Namespace:    "payments",
			JSONPointers: []string{"/spec/replicas"},
			Reason:       "HPA owns replicas",
		},
	}

	summary := ComputeObjectFieldDrift(desired, live, ignoreRules)
	require.Equal(t, 2, summary.ChangedFieldCount)
	require.Equal(t, 1, summary.ActionableFieldCount)
	require.Equal(t, 1, summary.IgnoredFieldCount)
	require.False(t, summary.FieldsTruncated)
	require.Equal(t, "kube-controller-manager", summary.LastAppliedBy)
	require.Equal(t, observedAt.Time, summary.LastAppliedAt)
	require.Len(t, summary.Fields, 2)

	require.Equal(t, "/spec/replicas", summary.Fields[0].Path)
	require.Equal(t, "4", summary.Fields[0].Desired)
	require.Equal(t, "3", summary.Fields[0].Live)
	require.True(t, summary.Fields[0].Ignored)
	require.Equal(t, "kube-controller-manager", summary.Fields[0].FieldManager)

	require.Equal(t, "/spec/template/spec/containers/0/resources/requests/cpu", summary.Fields[1].Path)
	require.Equal(t, "200m", summary.Fields[1].Desired)
	require.Equal(t, "250m", summary.Fields[1].Live)
	require.False(t, summary.Fields[1].Ignored)
	require.Equal(t, "paprika-controller", summary.Fields[1].FieldManager)
}

func TestComputeObjectFieldDrift_RedactsSecretDataAndCapsFields(t *testing.T) {
	t.Parallel()

	t.Run("secret values are redacted in field diffs", func(t *testing.T) {
		t.Parallel()
		desired := &unstructured.Unstructured{
			Object: map[string]any{
				"apiVersion": "v1",
				"kind":       "Secret",
				"metadata":   map[string]any{"name": "db-creds", "namespace": "payments"},
				"stringData": map[string]any{"sampleKey": "new-sample-value"},
			},
		}
		live := &unstructured.Unstructured{
			Object: map[string]any{
				"apiVersion": "v1",
				"kind":       "Secret",
				"metadata":   map[string]any{"name": "db-creds", "namespace": "payments"},
				"data":       map[string]any{"sampleKey": "b2xkLXZhbHVl"}, // test fixture value, not a credential
			},
		}

		summary := ComputeObjectFieldDrift(desired, live, nil)
		require.Equal(t, 1, summary.ChangedFieldCount)
		require.Len(t, summary.Fields, 1)
		require.Equal(t, "/data/sampleKey", summary.Fields[0].Path)
		require.Equal(t, "[REDACTED]", summary.Fields[0].Desired)
		require.Equal(t, "[REDACTED]", summary.Fields[0].Live)
	})

	t.Run("caps field list at MaxDriftedFieldsPerResource while preserving authoritative count", func(t *testing.T) {
		t.Parallel()
		desiredData := map[string]any{}
		liveData := map[string]any{}
		for i := range 25 {
			key := fmt.Sprintf("k%02d", i)
			desiredData[key] = fmt.Sprintf("desired-%d", i)
			liveData[key] = fmt.Sprintf("live-%d", i)
		}
		desired := &unstructured.Unstructured{
			Object: map[string]any{
				"apiVersion": "v1",
				"kind":       "ConfigMap",
				"metadata":   map[string]any{"name": "big-cfg", "namespace": "payments"},
				"data":       desiredData,
			},
		}
		live := &unstructured.Unstructured{
			Object: map[string]any{
				"apiVersion": "v1",
				"kind":       "ConfigMap",
				"metadata":   map[string]any{"name": "big-cfg", "namespace": "payments"},
				"data":       liveData,
			},
		}

		summary := ComputeObjectFieldDrift(desired, live, nil)
		require.Equal(t, 25, summary.ChangedFieldCount)
		require.Equal(t, 25, summary.ActionableFieldCount)
		require.Len(t, summary.Fields, MaxDriftedFieldsPerResource)
		require.True(t, summary.FieldsTruncated)
	})
}
