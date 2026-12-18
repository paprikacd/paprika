package main

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apiextfake "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset/fake"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	metadatafake "k8s.io/client-go/metadata/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/benebsworth/paprika/internal/stream"
)

type localMockCluster struct {
	name     string
	typed    *k8sfake.Clientset
	meta     *metadatafake.FakeMetadataClient
	dynamic  *dynamicfake.FakeDynamicClient
	watchers map[string]*watch.FakeWatcher
	watchMu  sync.Mutex
}

func newLocalMockCluster(name string, dynObjects ...runtime.Object) *localMockCluster {
	typed := k8sfake.NewClientset()
	metaScheme := metadatafake.NewTestScheme()
	if err := metav1.AddMetaToScheme(metaScheme); err != nil {
		slog.Warn("mock cluster metadata scheme init failed", "cluster", name, "error", err)
	}
	metaClient := metadatafake.NewSimpleMetadataClient(metaScheme)

	dynScheme := runtime.NewScheme()
	listKinds := map[schema.GroupVersionResource]string{
		{Group: "pipelines.paprika.io", Version: "v1", Resource: "applications"}:               "ApplicationList",
		{Group: "pipelines.paprika.io", Version: "v1", Resource: "releases"}:                   "ReleaseList",
		{Group: "rollouts.paprika.io", Version: "v1", Resource: "rollouts"}:                    "RolloutList",
		{Group: "pipelines.paprika.io", Version: "v1", Resource: "pipelines"}:                  "PipelineList",
		{Group: "clusters.paprika.io", Version: "v1", Resource: "clusters"}:                    "ClusterList",
		{Group: "observability.paprika.io", Version: "v1", Resource: "observabilityproviders"}: "ObservabilityProviderList",
		{Group: "cert-manager.io", Version: "v1", Resource: "certificates"}:                    "CertificateList",
		{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}:            "HTTPRouteList",
		{Group: "keda.sh", Version: "v1alpha1", Resource: "scaledobjects"}:                     "ScaledObjectList",
		{Group: "external-secrets.io", Version: "v1beta1", Resource: "externalsecrets"}:        "ExternalSecretList",
	}
	dynClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(dynScheme, listKinds, dynObjects...)

	c := &localMockCluster{
		name:     name,
		typed:    typed,
		meta:     metaClient,
		dynamic:  dynClient,
		watchers: make(map[string]*watch.FakeWatcher),
	}
	metaClient.PrependWatchReactor("*", func(action k8stesting.Action) (bool, watch.Interface, error) {
		return true, c.watcherFor(action.GetResource().Resource), nil
	})
	return c
}

func (c *localMockCluster) watcherFor(resource string) *watch.FakeWatcher {
	c.watchMu.Lock()
	defer c.watchMu.Unlock()
	if w, ok := c.watchers[resource]; ok {
		return w
	}
	w := watch.NewFakeWithChanSize(64, false)
	c.watchers[resource] = w
	return w
}

var localExtraMockCRDGVRs = []schema.GroupVersionResource{
	{Group: "cert-manager.io", Version: "v1", Resource: "certificates"},
	{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"},
	{Group: "keda.sh", Version: "v1alpha1", Resource: "scaledobjects"},
	{Group: "external-secrets.io", Version: "v1beta1", Resource: "externalsecrets"},
}

func (c *localMockCluster) source() *stream.ClusterSource {
	return &stream.ClusterSource{
		Name:      c.name,
		Typed:     c.typed,
		Metadata:  c.meta,
		Dynamic:   c.dynamic,
		ExtraCRDs: localExtraMockCRDGVRs,
	}
}

func localMockThirdPartyCRDs() []runtime.Object {
	makeCRD := func(group, version, plural, singular, kind string) *apiextensionsv1.CustomResourceDefinition {
		return &apiextensionsv1.CustomResourceDefinition{
			ObjectMeta: metav1.ObjectMeta{Name: plural + "." + group},
			Spec: apiextensionsv1.CustomResourceDefinitionSpec{
				Group: group,
				Scope: apiextensionsv1.NamespaceScoped,
				Names: apiextensionsv1.CustomResourceDefinitionNames{
					Plural:   plural,
					Singular: singular,
					Kind:     kind,
				},
				Versions: []apiextensionsv1.CustomResourceDefinitionVersion{{
					Name:    version,
					Served:  true,
					Storage: true,
					Schema: &apiextensionsv1.CustomResourceValidation{
						OpenAPIV3Schema: &apiextensionsv1.JSONSchemaProps{
							Type: "object",
							Properties: map[string]apiextensionsv1.JSONSchemaProps{
								"spec": {Type: "object", Properties: map[string]apiextensionsv1.JSONSchemaProps{
									"secretName":      {Type: "string"},
									"minReplicaCount": {Type: "integer"},
									"maxReplicaCount": {Type: "integer"},
									"refreshInterval": {Type: "string"},
								}},
								"status": {Type: "object", Properties: map[string]apiextensionsv1.JSONSchemaProps{
									"phase":   {Type: "string"},
									"health":  {Type: "string"},
									"message": {Type: "string"},
								}},
							},
						},
					},
				}},
			},
		}
	}
	return []runtime.Object{
		makeCRD("cert-manager.io", "v1", "certificates", "certificate", "Certificate"),
		makeCRD("gateway.networking.k8s.io", "v1", "httproutes", "httproute", "HTTPRoute"),
		makeCRD("keda.sh", "v1alpha1", "scaledobjects", "scaledobject", "ScaledObject"),
		makeCRD("external-secrets.io", "v1beta1", "externalsecrets", "externalsecret", "ExternalSecret"),
	}
}

func (c *localMockCluster) createEvent(ctx context.Context, ns, name, evType, reason, kind, objName, msg string) {
	now := metav1.NewTime(time.Now().UTC())
	if _, err := c.typed.CoreV1().Events(ns).Create(ctx, &corev1.Event{
		ObjectMeta: metav1.ObjectMeta{
			Name:            name,
			Namespace:       ns,
			ResourceVersion: strconv.FormatInt(now.UnixNano()%100000, 10),
		},
		InvolvedObject: corev1.ObjectReference{
			Kind:      kind,
			Name:      objName,
			Namespace: ns,
		},
		Type:          evType,
		Reason:        reason,
		Message:       msg,
		LastTimestamp: now,
	}, metav1.CreateOptions{}); err != nil {
		slog.Debug("mock cluster createEvent failed", "cluster", c.name, "error", err)
	}
}

// attachMockFleetClusters mounts two realistic mocked Kubernetes clusters
// (`prod-eu-west` and `staging-apac`) onto K8sStreamer alongside the local
// envtest cluster so operators can test multi-cluster, multi-namespace, CRD
// two-tier promotion, and Query Horizon ingress filtering live.
func attachMockFleetClusters(ctx context.Context, eng *stream.Engine, streamer *stream.K8sStreamer) {
	euApp := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "pipelines.paprika.io/v1",
			"kind":       "Application",
			"metadata": map[string]any{
				"name":       "payments-ledger",
				"namespace":  "payments",
				"generation": int64(9),
			},
			"status": map[string]any{
				"phase":        "Degraded",
				"healthStatus": "Degraded",
				"message":      "EU SEPA settlement pool memory pressure & restarts elevated",
			},
		},
	}
	euCert := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "cert-manager.io/v1",
			"kind":       "Certificate",
			"metadata": map[string]any{
				"name":       "checkout-edge-tls",
				"namespace":  "commerce",
				"generation": int64(4),
				"labels":     map[string]any{"app.paprika.io/name": "checkout-api"},
			},
			"spec": map[string]any{"secretName": "checkout-edge-tls"}, //nolint:gosec // mock Certificate spec field name, not a credential
			"status": map[string]any{
				"phase":   "Degraded",
				"health":  "Degraded",
				"message": "ACME HTTP-01 challenge retry pending for checkout.paprika.demo",
			},
		},
	}
	euScaler := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "keda.sh/v1alpha1",
			"kind":       "ScaledObject",
			"metadata": map[string]any{
				"name":       "inventory-worker-scaler",
				"namespace":  "commerce",
				"generation": int64(6),
				"labels":     map[string]any{"app.paprika.io/name": "inventory-worker"},
			},
			"spec": map[string]any{"minReplicaCount": int64(2), "maxReplicaCount": int64(24)},
			"status": map[string]any{
				"phase":   "Active",
				"health":  "Healthy",
				"message": "Scaled replicas 4 -> 8 on Kafka consumer lag > 500",
			},
		},
	}
	stagingRoute := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "gateway.networking.k8s.io/v1",
			"kind":       "HTTPRoute",
			"metadata": map[string]any{
				"name":       "search-public-route",
				"namespace":  "search",
				"generation": int64(3),
				"labels":     map[string]any{"app.paprika.io/name": "search-indexer"},
			},
			"status": map[string]any{
				"phase":   "Accepted",
				"health":  "Healthy",
				"message": "Gateway route bound with 100% traffic to search-indexer",
			},
		},
	}

	eu := newLocalMockCluster("prod-eu-west", euApp, euCert, euScaler)
	staging := newLocalMockCluster("staging-apac", stagingRoute)

	if err := streamer.AttachCluster(ctx, eu.source()); err != nil {
		slog.Warn("failed to attach mock cluster prod-eu-west", "error", err)
		return
	}
	if err := streamer.AttachCluster(ctx, staging.source()); err != nil {
		slog.Warn("failed to attach mock cluster staging-apac", "error", err)
		return
	}
	if eng != nil {
		crdClientset := apiextfake.NewClientset(localMockThirdPartyCRDs()...)
		eng.SchemaCatalog().RegisterCluster("prod-eu-west", crdClientset)
		eng.SchemaCatalog().RegisterCluster("staging-apac", crdClientset)
	}

	go runMockFleetActivity(ctx, eu, staging)
}

func runMockFleetActivity(ctx context.Context, eu, staging *localMockCluster) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(300 * time.Millisecond):
	}

	seedMockClusterObjects(ctx, eu, staging)

	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()

	appGVR := schema.GroupVersionResource{Group: "pipelines.paprika.io", Version: "v1", Resource: "applications"}
	step := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			step++
			emitMockFleetStep(ctx, eu, staging, appGVR, step)
		}
	}
}

func seedMockClusterObjects(ctx context.Context, eu, staging *localMockCluster) {
	desired := int32(3)
	if _, err := eu.typed.CoreV1().Pods("payments").Create(ctx, &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "payments-ledger-7b4d9c-eu1",
			Namespace: "payments",
			Labels:    map[string]string{"app.paprika.io/name": "payments-ledger"},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:         "ledger",
				RestartCount: 3,
				LastTerminationState: corev1.ContainerState{
					Terminated: &corev1.ContainerStateTerminated{Reason: "OOMKilled", ExitCode: 137},
				},
			}},
		},
	}, metav1.CreateOptions{}); err != nil {
		slog.Debug("mock eu pod create failed", "error", err)
	}

	euDep, err := eu.typed.AppsV1().Deployments("payments").Create(ctx, &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "payments-ledger", Namespace: "payments"},
		Spec:       appsv1.DeploymentSpec{Replicas: &desired},
		Status:     appsv1.DeploymentStatus{Replicas: 3, ReadyReplicas: 3},
	}, metav1.CreateOptions{})
	if err == nil {
		euDep.Status.ReadyReplicas = 2
		euDep.Status.UnavailableReplicas = 1
		if _, upErr := eu.typed.AppsV1().Deployments("payments").UpdateStatus(ctx, euDep, metav1.UpdateOptions{}); upErr != nil {
			slog.Debug("mock eu deployment status update failed", "error", upErr)
		}
	}

	eu.createEvent(ctx, "payments", "eu-backoff-init", corev1.EventTypeWarning, "BackOff", "Pod", "payments-ledger-7b4d9c-eu1", "Back-off restarting failed container ledger in pod payments-ledger-7b4d9c-eu1")
	eu.createEvent(ctx, "kube-system", "eu-sched-noise-init", corev1.EventTypeNormal, "Scheduled", "Pod", "coredns-eu-0", "Successfully assigned kube-system/coredns-eu-0 to eu-node-02")

	if _, err := staging.typed.CoreV1().Nodes().Create(ctx, &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "apac-search-node-01"},
		Status: corev1.NodeStatus{
			Conditions: []corev1.NodeCondition{
				{Type: corev1.NodeReady, Status: corev1.ConditionTrue},
				{Type: corev1.NodeMemoryPressure, Status: corev1.ConditionTrue, Message: "kubelet has memory pressure on search-indexer shard worker"},
			},
		},
	}, metav1.CreateOptions{}); err != nil {
		slog.Debug("mock staging node create failed", "error", err)
	}
	staging.createEvent(ctx, "search", "staging-sched-warn", corev1.EventTypeWarning, "FailedScheduling", "Pod", "search-indexer-2", "0/3 highmem nodes available for search-indexer-2 replica expansion")
	staging.createEvent(ctx, "batch", "staging-noise-init", corev1.EventTypeNormal, "Pulled", "Pod", "nightly-etl-0", "Container image already present on machine")

	appGVR := schema.GroupVersionResource{Group: "pipelines.paprika.io", Version: "v1", Resource: "applications"}
	staging.watcherFor(appGVR.Resource).Add(&metav1.PartialObjectMetadata{
		TypeMeta:   metav1.TypeMeta{APIVersion: "pipelines.paprika.io/v1", Kind: "Application"},
		ObjectMeta: metav1.ObjectMeta{Name: "search-indexer", Namespace: "search", Generation: 3, ResourceVersion: "100"},
	})
	eu.watcherFor(appGVR.Resource).Add(&metav1.PartialObjectMetadata{
		TypeMeta:   metav1.TypeMeta{APIVersion: "pipelines.paprika.io/v1", Kind: "Application"},
		ObjectMeta: metav1.ObjectMeta{Name: "payments-ledger", Namespace: "payments", Generation: 9, ResourceVersion: "200"},
	})
	eu.watcherFor("certificates").Add(&metav1.PartialObjectMetadata{
		TypeMeta:   metav1.TypeMeta{APIVersion: "meta.k8s.io/v1", Kind: "PartialObjectMetadata"},
		ObjectMeta: metav1.ObjectMeta{Name: "checkout-edge-tls", Namespace: "commerce", Generation: 4, ResourceVersion: "300", Labels: map[string]string{"app.paprika.io/name": "checkout-api"}},
	})
	eu.watcherFor("scaledobjects").Add(&metav1.PartialObjectMetadata{
		TypeMeta:   metav1.TypeMeta{APIVersion: "meta.k8s.io/v1", Kind: "PartialObjectMetadata"},
		ObjectMeta: metav1.ObjectMeta{Name: "inventory-worker-scaler", Namespace: "commerce", Generation: 6, ResourceVersion: "400", Labels: map[string]string{"app.paprika.io/name": "inventory-worker"}},
	})
	staging.watcherFor("httproutes").Add(&metav1.PartialObjectMetadata{
		TypeMeta:   metav1.TypeMeta{APIVersion: "meta.k8s.io/v1", Kind: "PartialObjectMetadata"},
		ObjectMeta: metav1.ObjectMeta{Name: "search-public-route", Namespace: "search", Generation: 3, ResourceVersion: "500", Labels: map[string]string{"app.paprika.io/name": "search-indexer"}},
	})
}

func emitMockFleetStep(
	ctx context.Context,
	eu, staging *localMockCluster,
	appGVR schema.GroupVersionResource,
	step int,
) {
	switch step % 6 {
	case 0:
		// Routine Normal K8s noise: intelligently suppressed at ingress unless a
		// subscriber explicitly watches kube-system/batch or pins the entity.
		eu.createEvent(ctx, "kube-system", fmt.Sprintf("eu-sched-%d", step), corev1.EventTypeNormal, "Scheduled", "Pod", fmt.Sprintf("metrics-agent-%d", step), "Successfully assigned kube-system/metrics-agent to eu-node-03")
		staging.createEvent(ctx, "batch", fmt.Sprintf("st-pulled-%d", step), corev1.EventTypeNormal, "Pulled", "Pod", fmt.Sprintf("etl-job-%d", step), "Container image already present on machine")
	case 1:
		// Hot EU CRD metadata update -> promotes to Tier-2 full JSON inspection!
		eu.watcherFor(appGVR.Resource).Modify(&metav1.PartialObjectMetadata{
			TypeMeta:   metav1.TypeMeta{APIVersion: "pipelines.paprika.io/v1", Kind: "Application"},
			ObjectMeta: metav1.ObjectMeta{Name: "payments-ledger", Namespace: "payments", Generation: 9, ResourceVersion: strconv.Itoa(200 + step)},
		})
	case 2:
		// Cool staging CRD metadata heartbeat -> stays on lightweight Tier-1 protobuf PartialObjectMetadata!
		staging.watcherFor(appGVR.Resource).Modify(&metav1.PartialObjectMetadata{
			TypeMeta:   metav1.TypeMeta{APIVersion: "pipelines.paprika.io/v1", Kind: "Application"},
			ObjectMeta: metav1.ObjectMeta{Name: "search-indexer", Namespace: "search", Generation: 3, ResourceVersion: strconv.Itoa(100 + step)},
		})
	case 3:
		// Third-party Certificate CRD status/generation update -> exercises CRD filtering & CEL CRD triggers!
		eu.watcherFor("certificates").Modify(&metav1.PartialObjectMetadata{
			TypeMeta:   metav1.TypeMeta{APIVersion: "meta.k8s.io/v1", Kind: "PartialObjectMetadata"},
			ObjectMeta: metav1.ObjectMeta{Name: "checkout-edge-tls", Namespace: "commerce", Generation: int64(4 + step/6), ResourceVersion: strconv.Itoa(300 + step), Labels: map[string]string{"app.paprika.io/name": "checkout-api"}},
		})
	case 4:
		// Third-party KEDA ScaledObject & Gateway HTTPRoute CRD metadata updates!
		eu.watcherFor("scaledobjects").Modify(&metav1.PartialObjectMetadata{
			TypeMeta:   metav1.TypeMeta{APIVersion: "meta.k8s.io/v1", Kind: "PartialObjectMetadata"},
			ObjectMeta: metav1.ObjectMeta{Name: "inventory-worker-scaler", Namespace: "commerce", Generation: 6, ResourceVersion: strconv.Itoa(400 + step), Labels: map[string]string{"app.paprika.io/name": "inventory-worker"}},
		})
		staging.watcherFor("httproutes").Modify(&metav1.PartialObjectMetadata{
			TypeMeta:   metav1.TypeMeta{APIVersion: "meta.k8s.io/v1", Kind: "PartialObjectMetadata"},
			ObjectMeta: metav1.ObjectMeta{Name: "search-public-route", Namespace: "search", Generation: 3, ResourceVersion: strconv.Itoa(500 + step), Labels: map[string]string{"app.paprika.io/name": "search-indexer"}},
		})
	case 5:
		eu.createEvent(ctx, "payments", fmt.Sprintf("eu-probe-%d", step), corev1.EventTypeWarning, "Unhealthy", "Pod", "payments-ledger-7b4d9c-eu1", "Readiness probe failed: HTTP 503 SEPA settlement pool saturated")
	}
}
