package engine

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/benebsworth/paprika/internal/testutil"
)

func benchmarkDeploymentPair() (desired, live unstructured.Unstructured) {
	base := func() unstructured.Unstructured {
		return unstructured.Unstructured{
			Object: map[string]interface{}{
				"apiVersion": "apps/v1",
				"kind":       "Deployment",
				"metadata": map[string]interface{}{
					"name":      "api-server",
					"namespace": "production",
					"labels": map[string]interface{}{
						"app.kubernetes.io/name": "api-server",
						ManagedByLabelKey:        ManagedByLabelValue,
						ApplicationNameLabelKey:  "api-server",
						"app.paprika.io/project": "platform",
					},
					"annotations": map[string]interface{}{
						"paprika.io/checksum":                "abc123",
						"deployment.kubernetes.io/revision":  "12",
						"kubectl.kubernetes.io/last-applied": "{}",
						"meta.helm.sh/release-name":          "api-server",
					},
				},
				"spec": map[string]interface{}{
					"replicas": int64(3),
					"selector": map[string]interface{}{
						"matchLabels": map[string]interface{}{
							"app": "api-server",
						},
					},
					"template": map[string]interface{}{
						"metadata": map[string]interface{}{
							"labels": map[string]interface{}{"app": "api-server"},
						},
						"spec": map[string]interface{}{
							"containers": []interface{}{
								map[string]interface{}{
									"name":  "server",
									"image": "ghcr.io/paprikacd/api:v1.2.3",
									"env": []interface{}{
										map[string]interface{}{"name": "ENV", "value": "prod"},
										map[string]interface{}{"name": "LOG_LEVEL", "value": "info"},
										map[string]interface{}{"name": "EMPTY_VAR", "value": ""},
									},
									"resources": map[string]interface{}{
										"requests": map[string]interface{}{"cpu": "250m", "memory": "256Mi"},
										"limits":   map[string]interface{}{"cpu": "1000m", "memory": "1Gi"},
									},
									"readinessProbe": map[string]interface{}{
										"initialDelaySeconds": int64(5),
										"periodSeconds":       int64(10),
									},
								},
							},
						},
					},
				},
			},
		}
	}
	desired = base()
	live = *desired.DeepCopy()
	// Live has canonicalized CPU limit "1" vs desired "1000m" plus extra defaulted fields.
	if liveSpec, ok := live.Object["spec"].(map[string]interface{}); ok {
		liveSpec["progressDeadlineSeconds"] = int64(600)
	}
	return desired, live
}

func benchmarkNetworkPolicyPair() (desired, live unstructured.Unstructured) {
	makeNP := func() unstructured.Unstructured {
		return unstructured.Unstructured{
			Object: map[string]interface{}{
				"apiVersion": "networking.k8s.io/v1",
				"kind":       "NetworkPolicy",
				"metadata": map[string]interface{}{
					"name":      "allow-ingress",
					"namespace": "production",
					"labels": map[string]interface{}{
						ManagedByLabelKey:       ManagedByLabelValue,
						ApplicationNameLabelKey: "api-server",
					},
				},
				"spec": map[string]interface{}{
					"podSelector": map[string]interface{}{
						"matchLabels": map[string]interface{}{"app": "api-server"},
					},
					"policyTypes": []interface{}{"Ingress", "Egress"},
					"ingress": []interface{}{
						map[string]interface{}{
							"from": []interface{}{
								map[string]interface{}{
									"namespaceSelector": map[string]interface{}{
										"matchLabels": map[string]interface{}{"kubernetes.io/metadata.name": "ingress"},
									},
								},
							},
							"ports": []interface{}{
								map[string]interface{}{"protocol": "TCP", "port": int64(8080)},
							},
						},
					},
					"egress": []interface{}{
						map[string]interface{}{
							"ports": []interface{}{
								map[string]interface{}{"protocol": "TCP", "port": int64(443)},
							},
						},
					},
				},
			},
		}
	}
	return makeNP(), makeNP()
}

func BenchmarkResourceEqual_Deployment(b *testing.B) {
	desired, live := benchmarkDeploymentPair()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if !resourceEqual(desired, live) {
			b.Fatal("expected equal")
		}
	}
}

func BenchmarkResourceEqual_NetworkPolicy(b *testing.B) {
	desired, live := benchmarkNetworkPolicyPair()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if !resourceEqual(desired, live) {
			b.Fatal("expected equal")
		}
	}
}

func BenchmarkLiveResourceCache_CoversSelector(b *testing.B) {
	cache := NewLiveResourceCacheWithLabelSelector(nil, ManagedByLabelKey+"="+ManagedByLabelValue)
	selector := ManagedByAppSelector("api-server")
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if !cache.coversSelector(selector) {
			b.Fatal("expected selector covered")
		}
	}
}

func BenchmarkShouldIgnoreLiveResource(b *testing.B) {
	_, live := benchmarkDeploymentPair()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if shouldIgnoreLiveResource(&live) {
			b.Fatal("expected non-ignored")
		}
	}
}

// TestDiffEngine_ZeroAllocRegression locks in the zero-allocation hot paths
// verified across the diff engine's resource comparison, cache coverage, and
// ignore-annotation checks.
func TestDiffEngine_ZeroAllocRegression(t *testing.T) {
	testutil.SkipIfRace(t, "allocation counts are not stable under -race instrumentation")

	desiredDeploy, liveDeploy := benchmarkDeploymentPair()
	desiredNP, liveNP := benchmarkNetworkPolicyPair()
	cache := NewLiveResourceCacheWithLabelSelector(nil, ManagedByLabelKey+"="+ManagedByLabelValue)
	selector := ManagedByAppSelector("api-server")

	// Warm up one call per path before counting allocations.
	if !resourceEqual(desiredDeploy, liveDeploy) {
		t.Fatal("expected equal Deployment pair")
	}
	if !resourceEqual(desiredNP, liveNP) {
		t.Fatal("expected equal NetworkPolicy pair")
	}
	if !cache.coversSelector(selector) {
		t.Fatal("expected selector covered")
	}
	if shouldIgnoreLiveResource(&liveDeploy) {
		t.Fatal("expected non-ignored Deployment")
	}

	testutil.AssertMaxAllocs(t, 50, 0, "resourceEqual/Deployment", func() { _ = resourceEqual(desiredDeploy, liveDeploy) })
	testutil.AssertMaxAllocs(t, 50, 0, "resourceEqual/NetworkPolicy", func() { _ = resourceEqual(desiredNP, liveNP) })
	testutil.AssertMaxAllocs(t, 50, 0, "coversSelector", func() { _ = cache.coversSelector(selector) })
	testutil.AssertMaxAllocs(t, 50, 0, "shouldIgnoreLiveResource", func() { _ = shouldIgnoreLiveResource(&liveDeploy) })
}
