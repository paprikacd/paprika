package main

import (
	"context"
	"fmt"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/health"
)

type seededAppSpec struct {
	namespace      string
	name           string
	project        string
	repoName       string
	revision       string
	image          string
	canaryImage    string
	containerName  string
	sidecarName    string
	port           int32
	replicas       int32
	canaryReplicas int32
	stateful       bool
	outOfSync      bool
	hasIngress     bool
	nodeName       string
	phase          pipelinesv1alpha1.ApplicationPhase
	health         pipelinesv1alpha1.HealthStatus
	rolloutKind    string // "", "Canary", "BlueGreen"
}

func defaultSeededAppSpecs() []seededAppSpec {
	return []seededAppSpec{
		{
			namespace: "commerce", name: "checkout-api", project: "commerce",
			repoName: "git-commerce-platform", revision: "v2.15.0-rc2",
			image: "ghcr.io/acme/checkout-api:v2.14.3", canaryImage: "ghcr.io/acme/checkout-api:v2.15.0-rc2",
			containerName: "checkout", sidecarName: "envoy-proxy", port: 8080,
			replicas: 3, canaryReplicas: 2, hasIngress: true, nodeName: "gke-prod-core-a1",
			phase: pipelinesv1alpha1.ApplicationDegraded, health: pipelinesv1alpha1.HealthDegraded,
			rolloutKind: "Canary",
		},
		{
			namespace: "payments", name: "payments-ledger", project: "payments",
			repoName: "git-payments-core", revision: "v4.9.0",
			image: "ghcr.io/acme/payments-ledger:v4.8.1", canaryImage: "ghcr.io/acme/payments-ledger:v4.9.0",
			containerName: "ledger", sidecarName: "pgbouncer", port: 8443,
			replicas: 3, canaryReplicas: 2, hasIngress: false, nodeName: "gke-prod-payments-c1",
			phase: pipelinesv1alpha1.ApplicationHealthy, health: pipelinesv1alpha1.HealthHealthy,
			rolloutKind: "BlueGreen",
		},
		{
			namespace: "platform", name: "edge-gateway", project: "platform",
			repoName: "git-edge-infra", revision: "v3.4.0",
			image:         "ghcr.io/acme/edge-gateway:v3.4.0",
			containerName: "gateway", sidecarName: "otel-collector", port: 8080,
			replicas: 4, hasIngress: true, nodeName: "gke-prod-edge-a1",
			phase: pipelinesv1alpha1.ApplicationHealthy, health: pipelinesv1alpha1.HealthHealthy,
			rolloutKind: "Canary",
		},
		{
			namespace: "search", name: "search-indexer", project: "search",
			repoName: "oci-search-charts", revision: "v1.12.0",
			image:         "ghcr.io/acme/search-indexer:v1.12.0",
			containerName: "indexer", port: 9200,
			replicas: 3, stateful: true, nodeName: "gke-prod-search-b1",
			phase: pipelinesv1alpha1.ApplicationCanarying, health: pipelinesv1alpha1.HealthProgressing,
			rolloutKind: "Canary",
		},
		{
			namespace: "commerce", name: "cart-service", project: "commerce",
			repoName: "git-commerce-platform", revision: "v2.6.0",
			image:         "ghcr.io/acme/cart-service:v2.6.0",
			containerName: "cart", port: 8080,
			replicas: 2, outOfSync: true, nodeName: "gke-prod-core-b2",
			phase: pipelinesv1alpha1.ApplicationHealthy, health: pipelinesv1alpha1.HealthHealthy,
		},
		{
			namespace: "commerce", name: "inventory-worker", project: "commerce",
			repoName: "git-commerce-platform", revision: "v1.9.4",
			image:         "ghcr.io/acme/inventory-worker:v1.9.4",
			containerName: "worker", port: 8080,
			replicas: 2, nodeName: "gke-prod-core-c3",
			phase: pipelinesv1alpha1.ApplicationHealthy, health: pipelinesv1alpha1.HealthHealthy,
		},
		{
			namespace: "platform", name: "paprika-control-plane", project: "platform",
			repoName: "git-edge-infra", revision: "v1.0.0-rc1",
			image:         "ghcr.io/paprikacd/paprika:v1.0.0-rc1",
			containerName: "api-server", port: 3000,
			replicas: 2, hasIngress: true, nodeName: "gke-prod-core-a1",
			phase: pipelinesv1alpha1.ApplicationHealthy, health: pipelinesv1alpha1.HealthHealthy,
		},
	}
}

func seedApplicationsAndWorkloads(ctx context.Context, c client.Client, now time.Time, sim *SimState) error {
	specs := defaultSeededAppSpecs()
	for i := range specs {
		if err := seedOneApplicationStack(ctx, c, &specs[i], now, sim); err != nil {
			return err
		}
	}
	return nil
}

func seedOneApplicationStack(
	ctx context.Context,
	c client.Client,
	spec *seededAppSpec,
	now time.Time,
	sim *SimState,
) error {
	// 1. Seed actual K8s workloads (Deployment/StatefulSet -> ReplicaSet -> Pods),
	//    Service, ConfigMap, HPA, Ingress so GetResourceTreeDetailed, GetResource,
	//    GetResourceLogs, and StreamResourceLogs all walk real Kubernetes objects.
	resSyncs, resHealth, err := seedWorkloadTree(ctx, c, spec, now)
	if err != nil {
		return err
	}

	// 2. Seed desired manifest snapshot ConfigMap so GetResource computes a real diff
	//    (clean for synced apps, real replicas/config diff for cart-service).
	snapshotCMName, err := seedManifestSnapshotConfigMap(ctx, c, spec)
	if err != nil {
		return err
	}

	// 3. Seed Application CR FIRST so real K8s UID is assigned for Stage and Release OwnerReferences.
	stageName := spec.name + "-production"
	releaseName := spec.name + "-rel-current"
	app := buildSeededApplication(spec, stageName, releaseName, resSyncs, resHealth, now, sim)
	if appErr := createAndUpdateStatus(ctx, c, app); appErr != nil {
		return appErr
	}

	// 4. Seed Stage & Release CRs owned by Application so Fleet Index projects targets/releases with 0 errors.
	if stgErr := seedAppStage(ctx, c, spec, app, stageName, now); stgErr != nil {
		return stgErr
	}
	release, err := seedAppRelease(ctx, c, spec, app, stageName, releaseName, snapshotCMName, now)
	if err != nil {
		return err
	}
	if spec.name == "checkout-api" {
		if histErr := seedHistoricalReleases(ctx, c, spec, app, stageName, snapshotCMName, now); histErr != nil {
			return histErr
		}
	}

	// 5. Seed Rollout (owned by Release) + AnalysisRun where applicable.
	if spec.rolloutKind != "" {
		if err := seedAppRolloutAndAnalysis(ctx, c, spec, release, now); err != nil {
			return err
		}
	}

	// 6. Seed realistic Kubernetes corev1.Events attached to Pods, Deployments, Rollouts, and Apps.
	return seedAppEvents(ctx, c, spec, now)
}

func seedManifestSnapshotConfigMap(ctx context.Context, c client.Client, spec *seededAppSpec) (string, error) {
	snapshotCMName := spec.name + "-manifest-snapshot"
	desiredReplicas := spec.replicas
	desiredEnvVal := "strict"
	if spec.outOfSync {
		desiredReplicas = spec.replicas + 1
		desiredEnvVal = "adaptive-cache-v2"
	}
	desiredYAML := fmt.Sprintf(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: %s
  namespace: %s
  labels:
    app.kubernetes.io/name: %s
    app.paprika.io/name: %s
    app.paprika.io/managed-by: paprika
spec:
  replicas: %d
  selector:
    matchLabels:
      app.kubernetes.io/name: %s
  template:
    metadata:
      labels:
        app.kubernetes.io/name: %s
    spec:
      containers:
        - name: %s
          image: %s
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: %s-config
  namespace: %s
data:
  LOG_LEVEL: info
  ROUTING_MODE: %s
  OTEL_EXPORTER_OTLP_ENDPOINT: http://otel-collector.observability.svc:4317
`, spec.name, spec.namespace, spec.name, spec.name, desiredReplicas, spec.name, spec.name, spec.containerName, spec.image, spec.name, spec.namespace, desiredEnvVal)

	snapCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      snapshotCMName,
			Namespace: spec.namespace,
			Labels:    map[string]string{"app.paprika.io/name": spec.name, "paprika.io/project": spec.project},
		},
		Data: map[string]string{"manifests.yaml": desiredYAML},
	}
	if err := c.Create(ctx, snapCM); err != nil {
		return "", fmt.Errorf("create snapshot ConfigMap for %s: %w", spec.name, err)
	}
	return snapshotCMName, nil
}

func seedAppStage(
	ctx context.Context,
	c client.Client,
	spec *seededAppSpec,
	app *pipelinesv1alpha1.Application,
	stageName string,
	now time.Time,
) error {
	stage := &pipelinesv1alpha1.Stage{
		ObjectMeta: metav1.ObjectMeta{
			Name:      stageName,
			Namespace: spec.namespace,
			Labels:    map[string]string{"app.paprika.io/name": spec.name, "paprika.io/project": spec.project},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: pipelinesv1alpha1.GroupVersion.String(),
				Kind:       "Application",
				Name:       app.Name,
				UID:        app.UID,
				Controller: ptr.To(true),
			}},
		},
		Spec: pipelinesv1alpha1.StageSpec{
			Name:      "production",
			Ring:      1,
			Templates: []string{spec.name + "-tmpl"},
		},
		Status: pipelinesv1alpha1.StageStatus{
			ObservedGeneration: 1,
			LastPromotion:      ptr.To(metav1.NewTime(now.Add(-15 * time.Minute))),
		},
	}
	return createAndUpdateStatus(ctx, c, stage)
}

func seedAppRelease(
	ctx context.Context,
	c client.Client,
	spec *seededAppSpec,
	app *pipelinesv1alpha1.Application,
	stageName, releaseName, snapshotCMName string,
	now time.Time,
) (*pipelinesv1alpha1.Release, error) {
	relPhase := pipelinesv1alpha1.ReleaseComplete
	canaryWeight := 0
	rolloutRef := ""
	if spec.rolloutKind != "" {
		rolloutRef = spec.name + "-rollout"
	}
	switch spec.name {
	case "checkout-api":
		relPhase = pipelinesv1alpha1.ReleaseCanarying
		canaryWeight = 25
	case "search-indexer":
		relPhase = pipelinesv1alpha1.ReleaseCanarying
		canaryWeight = 50
	}
	release := &pipelinesv1alpha1.Release{
		ObjectMeta: metav1.ObjectMeta{
			Name:      releaseName,
			Namespace: spec.namespace,
			Labels:    map[string]string{"app.paprika.io/name": spec.name, "paprika.io/project": spec.project},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: pipelinesv1alpha1.GroupVersion.String(),
				Kind:       "Application",
				Name:       app.Name,
				UID:        app.UID,
				Controller: ptr.To(true),
			}},
		},
		Spec: pipelinesv1alpha1.ReleaseSpec{
			Pipeline: spec.name,
			Target:   stageName,
			ManifestSource: &pipelinesv1alpha1.ManifestSource{
				ConfigMapRef: snapshotCMName,
			},
			Verify: []pipelinesv1alpha1.GateConfig{
				{Type: "smoke-test", Endpoint: fmt.Sprintf("http://%s.%s.svc:%d/healthz", spec.name, spec.namespace, spec.port), Timeout: 10},
			},
		},
		Status: pipelinesv1alpha1.ReleaseStatus{
			ObservedGeneration:       1,
			Phase:                    relPhase,
			CurrentStage:             stageName,
			RenderedManifestSnapshot: snapshotCMName,
			CanaryWeight:             canaryWeight,
			RolloutRef:               rolloutRef,
			HookStatuses: []pipelinesv1alpha1.HookStatus{
				{
					Kind: "Job", Name: spec.name + "-db-migrate", Namespace: spec.namespace,
					Phase: "PreSync", Status: "Succeeded", SyncWave: -1,
					StartedAt: ptr.To(metav1.NewTime(now.Add(-16 * time.Minute))), CompletedAt: ptr.To(metav1.NewTime(now.Add(-15 * time.Minute))),
					Message: "Schema migration checksum verified (0 pending migrations)",
				},
				{
					Kind: "Job", Name: spec.name + "-smoke-probe", Namespace: spec.namespace,
					Phase: "PostSync", Status: hookPostSyncStatus(spec.health), SyncWave: 1,
					StartedAt: ptr.To(metav1.NewTime(now.Add(-13 * time.Minute))), CompletedAt: ptr.To(metav1.NewTime(now.Add(-12 * time.Minute))),
					Message: hookPostSyncMessage(spec.health),
				},
			},
		},
	}
	if err := createAndUpdateStatus(ctx, c, release); err != nil {
		return nil, err
	}
	return release, nil
}

func seedHistoricalReleases(
	ctx context.Context,
	c client.Client,
	spec *seededAppSpec,
	app *pipelinesv1alpha1.Application,
	stageName, snapshotCMName string,
	now time.Time,
) error {
	prior := []struct {
		name, rev string
		age       time.Duration
	}{
		{spec.name + "-rel-v2-14-3", "v2.14.3", 4 * time.Hour},
		{spec.name + "-rel-v2-14-2", "v2.14.2", 26 * time.Hour},
	}
	for _, r := range prior {
		rel := &pipelinesv1alpha1.Release{
			ObjectMeta: metav1.ObjectMeta{
				Name:      r.name,
				Namespace: spec.namespace,
				Labels:    map[string]string{"app.paprika.io/name": spec.name, "paprika.io/project": spec.project},
				OwnerReferences: []metav1.OwnerReference{{
					APIVersion: pipelinesv1alpha1.GroupVersion.String(),
					Kind:       "Application",
					Name:       app.Name,
					UID:        app.UID,
					Controller: ptr.To(true),
				}},
			},
			Spec: pipelinesv1alpha1.ReleaseSpec{
				Pipeline:       spec.name,
				Target:         stageName,
				ManifestSource: &pipelinesv1alpha1.ManifestSource{ConfigMapRef: snapshotCMName},
			},
			Status: pipelinesv1alpha1.ReleaseStatus{
				ObservedGeneration:       1,
				Phase:                    pipelinesv1alpha1.ReleaseSuperseded,
				CurrentStage:             stageName,
				RenderedManifestSnapshot: snapshotCMName,
				PromotionHistory: []pipelinesv1alpha1.PromotionEntry{{
					Stage:            stageName,
					Result:           "Succeeded",
					ManifestSnapshot: snapshotCMName,
					Timestamp:        metav1.NewTime(now.Add(-r.age)),
				}},
				Conditions: []metav1.Condition{{
					Type:               "Complete",
					Status:             metav1.ConditionTrue,
					Reason:             "ReleaseSuperseded",
					Message:            "Superseded by newer release (rollback target " + r.rev + ")",
					LastTransitionTime: metav1.NewTime(now.Add(-r.age)),
				}},
			},
		}
		if err := createAndUpdateStatus(ctx, c, rel); err != nil {
			return err
		}
	}
	return nil
}

func hookPostSyncStatus(h pipelinesv1alpha1.HealthStatus) string {
	if h == pipelinesv1alpha1.HealthDegraded {
		return "Failed"
	}
	return "Succeeded"
}

func hookPostSyncMessage(h pipelinesv1alpha1.HealthStatus) string {
	if h == pipelinesv1alpha1.HealthDegraded {
		return "Post-sync deepcheck reported HTTP 503 on canary endpoint (error_rate=12.4%)"
	}
	return "Post-sync smoke probe passed (HTTP 200 across all endpoints)"
}

func seedWorkloadTree(
	ctx context.Context,
	c client.Client,
	spec *seededAppSpec,
	now time.Time,
) ([]pipelinesv1alpha1.ResourceSync, []pipelinesv1alpha1.ResourceHealth, error) {
	labels := map[string]string{
		"app.kubernetes.io/name":    spec.name,
		"app.paprika.io/name":       spec.name,
		"app.paprika.io/managed-by": "paprika",
		"paprika.io/project":        spec.project,
	}

	var resSyncs []pipelinesv1alpha1.ResourceSync
	var resHealth []pipelinesv1alpha1.ResourceHealth

	if err := seedCoreConfigAndService(ctx, c, spec, labels, &resSyncs, &resHealth); err != nil {
		return nil, nil, err
	}
	if err := seedPrimaryWorkload(ctx, c, spec, labels, now, &resSyncs, &resHealth); err != nil {
		return nil, nil, err
	}
	if err := seedCanaryOrPreviewWorkload(ctx, c, spec, labels, now, &resSyncs, &resHealth); err != nil {
		return nil, nil, err
	}
	if err := seedHPAAndIngress(ctx, c, spec, labels, &resSyncs, &resHealth); err != nil {
		return nil, nil, err
	}
	return resSyncs, resHealth, nil
}

func seedCoreConfigAndService(
	ctx context.Context,
	c client.Client,
	spec *seededAppSpec,
	labels map[string]string,
	resSyncs *[]pipelinesv1alpha1.ResourceSync,
	resHealth *[]pipelinesv1alpha1.ResourceHealth,
) error {
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: spec.name + "-config", Namespace: spec.namespace, Labels: labels},
		Data: map[string]string{
			"LOG_LEVEL":                   "info",
			"ROUTING_MODE":                "strict",
			"OTEL_EXPORTER_OTLP_ENDPOINT": "http://otel-collector.observability.svc:4317",
		},
	}
	if err := c.Create(ctx, cm); err != nil {
		return fmt.Errorf("create configmap %s: %w", cm.Name, err)
	}
	cmSync := "Synced"
	if spec.outOfSync {
		cmSync = "OutOfSync"
	}
	*resSyncs = append(*resSyncs, pipelinesv1alpha1.ResourceSync{Kind: "ConfigMap", Name: cm.Name, Namespace: spec.namespace, Status: cmSync})
	*resHealth = append(*resHealth, pipelinesv1alpha1.ResourceHealth{Kind: "ConfigMap", Name: cm.Name, Namespace: spec.namespace, Health: "Healthy", Message: "ConfigMap present"})

	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: spec.name, Namespace: spec.namespace, Labels: labels},
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{"app.kubernetes.io/name": spec.name},
			Ports:    []corev1.ServicePort{{Name: "http", Port: spec.port, TargetPort: intstr.FromInt32(spec.port)}},
		},
	}
	if err := c.Create(ctx, svc); err != nil {
		return fmt.Errorf("create service %s: %w", svc.Name, err)
	}
	*resSyncs = append(*resSyncs, pipelinesv1alpha1.ResourceSync{Kind: "Service", Name: svc.Name, Namespace: spec.namespace, Status: "Synced"})
	*resHealth = append(*resHealth, pipelinesv1alpha1.ResourceHealth{Kind: "Service", Name: svc.Name, Namespace: spec.namespace, Health: "Healthy", Message: fmt.Sprintf("ClusterIP ready on :%d", spec.port)})
	return nil
}

func seedPrimaryWorkload(
	ctx context.Context,
	c client.Client,
	spec *seededAppSpec,
	labels map[string]string,
	now time.Time,
	resSyncs *[]pipelinesv1alpha1.ResourceSync,
	resHealth *[]pipelinesv1alpha1.ResourceHealth,
) error {
	if spec.stateful {
		sts, err := seedStatefulSetAndPods(ctx, c, spec, labels, now)
		if err != nil {
			return err
		}
		*resSyncs = append(*resSyncs, pipelinesv1alpha1.ResourceSync{Kind: "StatefulSet", Name: sts.Name, Namespace: spec.namespace, Status: "Synced"})
		*resHealth = append(*resHealth, pipelinesv1alpha1.ResourceHealth{Kind: "StatefulSet", Name: sts.Name, Namespace: spec.namespace, Health: string(spec.health), Message: "2/3 shards ready; rolling update in progress on search-indexer-2"})
		return nil
	}
	dep, err := seedDeploymentReplicaSetAndPods(ctx, c, spec, labels, spec.name, spec.image, spec.replicas, false, now)
	if err != nil {
		return err
	}
	depSync := "Synced"
	if spec.outOfSync {
		depSync = "OutOfSync"
	}
	*resSyncs = append(*resSyncs, pipelinesv1alpha1.ResourceSync{Kind: "Deployment", Name: dep.Name, Namespace: spec.namespace, Status: depSync})
	*resHealth = append(*resHealth, pipelinesv1alpha1.ResourceHealth{Kind: "Deployment", Name: dep.Name, Namespace: spec.namespace, Health: "Healthy", Message: fmt.Sprintf("%d/%d stable replicas available", spec.replicas, spec.replicas)})
	return nil
}

func seedCanaryOrPreviewWorkload(
	ctx context.Context,
	c client.Client,
	spec *seededAppSpec,
	labels map[string]string,
	now time.Time,
	resSyncs *[]pipelinesv1alpha1.ResourceSync,
	resHealth *[]pipelinesv1alpha1.ResourceHealth,
) error {
	if spec.canaryReplicas == 0 || spec.canaryImage == "" {
		return nil
	}
	suffix := "-canary"
	if spec.rolloutKind == "BlueGreen" {
		suffix = "-preview"
	}
	canarySvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: spec.name + suffix, Namespace: spec.namespace, Labels: labels},
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{"app.kubernetes.io/name": spec.name + suffix},
			Ports:    []corev1.ServicePort{{Name: "http", Port: spec.port, TargetPort: intstr.FromInt32(spec.port)}},
		},
	}
	if err := c.Create(ctx, canarySvc); err != nil {
		return fmt.Errorf("create canary service %s: %w", canarySvc.Name, err)
	}
	*resSyncs = append(*resSyncs, pipelinesv1alpha1.ResourceSync{Kind: "Service", Name: canarySvc.Name, Namespace: spec.namespace, Status: "Synced"})
	*resHealth = append(*resHealth, pipelinesv1alpha1.ResourceHealth{Kind: "Service", Name: canarySvc.Name, Namespace: spec.namespace, Health: "Healthy", Message: "Canary/preview service routing ready"})

	degradedCanary := spec.health == pipelinesv1alpha1.HealthDegraded
	cDep, err := seedDeploymentReplicaSetAndPods(ctx, c, spec, labels, spec.name+suffix, spec.canaryImage, spec.canaryReplicas, degradedCanary, now)
	if err != nil {
		return err
	}
	cHealth := "Healthy"
	cMsg := fmt.Sprintf("%d/%d preview replicas ready", spec.canaryReplicas, spec.canaryReplicas)
	if degradedCanary {
		cHealth = "Degraded"
		cMsg = "1/2 canary replicas ready; pod checkout-api-canary-6d9a2e1f8-z8q1 failing readiness probe (HTTP 503)"
	}
	*resSyncs = append(*resSyncs, pipelinesv1alpha1.ResourceSync{Kind: "Deployment", Name: cDep.Name, Namespace: spec.namespace, Status: "Synced"})
	*resHealth = append(*resHealth, pipelinesv1alpha1.ResourceHealth{Kind: "Deployment", Name: cDep.Name, Namespace: spec.namespace, Health: cHealth, Message: cMsg})
	return nil
}

func seedHPAAndIngress(
	ctx context.Context,
	c client.Client,
	spec *seededAppSpec,
	labels map[string]string,
	resSyncs *[]pipelinesv1alpha1.ResourceSync,
	resHealth *[]pipelinesv1alpha1.ResourceHealth,
) error {
	hpa := &autoscalingv2.HorizontalPodAutoscaler{
		ObjectMeta: metav1.ObjectMeta{Name: spec.name, Namespace: spec.namespace, Labels: labels},
		Spec: autoscalingv2.HorizontalPodAutoscalerSpec{
			ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{APIVersion: "apps/v1", Kind: "Deployment", Name: spec.name},
			MinReplicas:    ptr.To(spec.replicas),
			MaxReplicas:    spec.replicas * 3,
		},
		Status: autoscalingv2.HorizontalPodAutoscalerStatus{
			CurrentReplicas: spec.replicas,
			DesiredReplicas: spec.replicas,
		},
	}
	if err := createAndUpdateStatus(ctx, c, hpa); err != nil {
		return err
	}
	*resSyncs = append(*resSyncs, pipelinesv1alpha1.ResourceSync{Kind: "HorizontalPodAutoscaler", Name: hpa.Name, Namespace: spec.namespace, Status: "Synced"})
	*resHealth = append(*resHealth, pipelinesv1alpha1.ResourceHealth{Kind: "HorizontalPodAutoscaler", Name: hpa.Name, Namespace: spec.namespace, Health: "Healthy", Message: fmt.Sprintf("Scaling %d..%d replicas", spec.replicas, spec.replicas*3)})

	if !spec.hasIngress {
		return nil
	}
	pathType := networkingv1.PathTypePrefix
	ing := &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{Name: spec.name, Namespace: spec.namespace, Labels: labels},
		Spec: networkingv1.IngressSpec{
			Rules: []networkingv1.IngressRule{{
				Host: spec.name + ".acme.local",
				IngressRuleValue: networkingv1.IngressRuleValue{
					HTTP: &networkingv1.HTTPIngressRuleValue{
						Paths: []networkingv1.HTTPIngressPath{{
							Path: "/", PathType: &pathType,
							Backend: networkingv1.IngressBackend{
								Service: &networkingv1.IngressServiceBackend{
									Name: spec.name,
									Port: networkingv1.ServiceBackendPort{Number: spec.port},
								},
							},
						}},
					},
				},
			}},
		},
	}
	if err := c.Create(ctx, ing); err != nil {
		return fmt.Errorf("create ingress %s: %w", ing.Name, err)
	}
	*resSyncs = append(*resSyncs, pipelinesv1alpha1.ResourceSync{Kind: "Ingress", Name: ing.Name, Namespace: spec.namespace, Status: "Synced"})
	*resHealth = append(*resHealth, pipelinesv1alpha1.ResourceHealth{Kind: "Ingress", Name: ing.Name, Namespace: spec.namespace, Health: "Healthy", Message: "Route " + spec.name + ".acme.local active"})
	return nil
}

func seedDeploymentReplicaSetAndPods(
	ctx context.Context,
	c client.Client,
	spec *seededAppSpec,
	baseLabels map[string]string,
	depName, image string,
	replicas int32,
	degraded bool,
	now time.Time,
) (*appsv1.Deployment, error) {
	depLabels := copyStringMap(baseLabels)
	depLabels["app.kubernetes.io/name"] = depName
	podLabels := copyStringMap(depLabels)
	podLabels["pod-template-hash"] = "7f8c9b4d5"
	if degraded {
		podLabels["pod-template-hash"] = "6d9a2e1f8"
		podLabels["role"] = "canary"
	}

	containers := buildAppContainers(spec, image)
	readyReplicas := replicas
	if degraded && replicas > 1 {
		readyReplicas = replicas - 1
	}

	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: depName, Namespace: spec.namespace, Labels: depLabels},
		Spec: appsv1.DeploymentSpec{
			Replicas: ptr.To(replicas),
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": depName}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: podLabels},
				Spec:       corev1.PodSpec{Containers: containers},
			},
		},
		Status: appsv1.DeploymentStatus{
			ObservedGeneration: 1,
			Replicas:           replicas,
			UpdatedReplicas:    replicas,
			ReadyReplicas:      readyReplicas,
			AvailableReplicas:  readyReplicas,
			Conditions: []appsv1.DeploymentCondition{{
				Type:               appsv1.DeploymentAvailable,
				Status:             corev1.ConditionTrue,
				Reason:             "MinimumReplicasAvailable",
				Message:            fmt.Sprintf("%d of %d replicas ready", readyReplicas, replicas),
				LastTransitionTime: metav1.NewTime(now.Add(-20 * time.Minute)),
				LastUpdateTime:     metav1.NewTime(now),
			}},
		},
	}
	if err := createAndUpdateStatus(ctx, c, dep); err != nil {
		return nil, err
	}

	rsName := depName + "-" + podLabels["pod-template-hash"]
	rs := &appsv1.ReplicaSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      rsName,
			Namespace: spec.namespace,
			Labels:    podLabels,
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: "apps/v1",
				Kind:       "Deployment",
				Name:       dep.Name,
				UID:        dep.UID,
				Controller: ptr.To(true),
			}},
		},
		Spec: appsv1.ReplicaSetSpec{
			Replicas: ptr.To(replicas),
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": depName, "pod-template-hash": podLabels["pod-template-hash"]}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: podLabels},
				Spec:       corev1.PodSpec{Containers: containers},
			},
		},
		Status: appsv1.ReplicaSetStatus{
			ObservedGeneration: 1,
			Replicas:           replicas,
			ReadyReplicas:      readyReplicas,
			AvailableReplicas:  readyReplicas,
		},
	}
	if err := createAndUpdateStatus(ctx, c, rs); err != nil {
		return nil, err
	}

	suffixes := []string{"a1x2", "b9k4", "c3m7", "d5p8"}
	if degraded {
		suffixes = []string{"p4n2", "z8q1"}
	}
	for i := int32(0); i < replicas; i++ {
		podSuffix := suffixes[int(i)%len(suffixes)]
		podDegraded := degraded && i == replicas-1
		pod := buildPodForRS(spec, rs, rsName+"-"+podSuffix, podLabels, containers, podDegraded, int(i), now)
		if err := createAndUpdateStatus(ctx, c, pod); err != nil {
			return nil, err
		}
	}
	return dep, nil
}

func seedStatefulSetAndPods(
	ctx context.Context,
	c client.Client,
	spec *seededAppSpec,
	baseLabels map[string]string,
	now time.Time,
) (*appsv1.StatefulSet, error) {
	containers := buildAppContainers(spec, spec.image)
	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: spec.name, Namespace: spec.namespace, Labels: baseLabels},
		Spec: appsv1.StatefulSetSpec{
			ServiceName: spec.name,
			Replicas:    ptr.To(spec.replicas),
			Selector:    &metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": spec.name}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: baseLabels},
				Spec:       corev1.PodSpec{Containers: containers},
			},
		},
		Status: appsv1.StatefulSetStatus{
			ObservedGeneration: 1,
			Replicas:           spec.replicas,
			ReadyReplicas:      spec.replicas - 1,
			CurrentReplicas:    spec.replicas - 1,
			UpdatedReplicas:    1,
		},
	}
	if err := createAndUpdateStatus(ctx, c, sts); err != nil {
		return nil, err
	}
	for i := int32(0); i < spec.replicas; i++ {
		ready := i < spec.replicas-1
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      fmt.Sprintf("%s-%d", spec.name, i),
				Namespace: spec.namespace,
				Labels:    baseLabels,
				OwnerReferences: []metav1.OwnerReference{{
					APIVersion: "apps/v1", Kind: "StatefulSet", Name: sts.Name, UID: sts.UID, Controller: ptr.To(true),
				}},
			},
			Spec: corev1.PodSpec{NodeName: spec.nodeName, Containers: containers},
			Status: corev1.PodStatus{
				Phase: corev1.PodRunning,
				PodIP: fmt.Sprintf("10.244.4.%d", 20+i),
				Conditions: []corev1.PodCondition{{
					Type: corev1.PodReady, Status: boolCond(ready), LastTransitionTime: metav1.NewTime(now.Add(-5 * time.Minute)),
				}},
				ContainerStatuses: []corev1.ContainerStatus{{
					Name: spec.containerName, Image: spec.image, Ready: ready, Started: ptr.To(true),
					State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(now.Add(-6 * time.Minute))}},
				}},
			},
		}
		if err := createAndUpdateStatus(ctx, c, pod); err != nil {
			return nil, err
		}
	}
	return sts, nil
}

func buildAppContainers(spec *seededAppSpec, image string) []corev1.Container {
	list := []corev1.Container{{
		Name:  spec.containerName,
		Image: image,
		Ports: []corev1.ContainerPort{{Name: "http", ContainerPort: spec.port}},
		Resources: corev1.ResourceRequirements{
			Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("250m"), corev1.ResourceMemory: resource.MustParse("512Mi")},
			Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1000m"), corev1.ResourceMemory: resource.MustParse("1Gi")},
		},
		ReadinessProbe: &corev1.Probe{
			ProbeHandler:  corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/healthz", Port: intstr.FromInt32(spec.port)}},
			PeriodSeconds: 10,
		},
	}}
	if spec.sidecarName != "" {
		list = append(list, corev1.Container{
			Name:  spec.sidecarName,
			Image: "ghcr.io/acme/" + spec.sidecarName + ":v1.29.0",
			Resources: corev1.ResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("50m"), corev1.ResourceMemory: resource.MustParse("128Mi")},
				Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("200m"), corev1.ResourceMemory: resource.MustParse("256Mi")},
			},
		})
	}
	return list
}

func buildPodForRS(
	spec *seededAppSpec,
	rs *appsv1.ReplicaSet,
	podName string,
	labels map[string]string,
	containers []corev1.Container,
	degraded bool,
	idx int,
	now time.Time,
) *corev1.Pod {
	statuses := make([]corev1.ContainerStatus, 0, len(containers))
	for ci := range containers {
		ctr := &containers[ci]
		ready := !degraded || ci != 0
		restarts := int32(0)
		state := corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(now.Add(-25 * time.Minute))}}
		if degraded && ci == 0 {
			restarts = 4
			state = corev1.ContainerState{
				Waiting: &corev1.ContainerStateWaiting{
					Reason:  "CrashLoopBackOff",
					Message: "back-off 40s restarting failed container checkout: pgxpool acquire timeout",
				},
			}
		}
		statuses = append(statuses, corev1.ContainerStatus{
			Name:         ctr.Name,
			Image:        ctr.Image,
			Ready:        ready,
			Started:      ptr.To(ready),
			RestartCount: restarts,
			State:        state,
		})
	}
	podMsg := ""
	if degraded {
		podMsg = "Readiness probe failed: HTTP 503 on /deepcheck (pgxpool exhausted)"
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      podName,
			Namespace: spec.namespace,
			Labels:    copyStringMap(labels),
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: "apps/v1",
				Kind:       "ReplicaSet",
				Name:       rs.Name,
				UID:        rs.UID,
				Controller: ptr.To(true),
			}},
		},
		Spec: corev1.PodSpec{NodeName: spec.nodeName, Containers: containers},
		Status: corev1.PodStatus{
			Phase:   corev1.PodRunning,
			PodIP:   fmt.Sprintf("10.244.%d.%d", (idx%3)+1, 10+idx*7),
			Message: podMsg,
			Conditions: []corev1.PodCondition{{
				Type:               corev1.PodReady,
				Status:             boolCond(!degraded),
				Reason:             podReadyReason(degraded),
				Message:            podMsg,
				LastTransitionTime: metav1.NewTime(now.Add(-6 * time.Minute)),
			}},
			ContainerStatuses: statuses,
		},
	}
}

func buildSeededApplication(
	spec *seededAppSpec,
	stageName, releaseName string,
	resSyncs []pipelinesv1alpha1.ResourceSync,
	resHealth []pipelinesv1alpha1.ResourceHealth,
	now time.Time,
	sim *SimState,
) *pipelinesv1alpha1.Application {
	outOfSync := 0
	for i := range resSyncs {
		if resSyncs[i].Status == "OutOfSync" {
			outOfSync++
		}
	}
	profile, _ := sim.GetApp(spec.namespace, spec.name)
	checkDefs := buildAppHealthCheckDefs(spec)
	checks := buildHealthCheckResults(spec.name, &profile, checkDefs, nil, now)
	analysisResults := buildAppAnalysisResults(spec, &profile, now)

	return &pipelinesv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:      spec.name,
			Namespace: spec.namespace,
			Labels: map[string]string{
				"paprika.io/project":        spec.project,
				"app.paprika.io/managed-by": "paprika",
				"app.kubernetes.io/part-of": spec.project,
			},
		},
		Spec: pipelinesv1alpha1.ApplicationSpec{
			Project: spec.project,
			Source: pipelinesv1alpha1.ApplicationSource{
				Type:     pipelinesv1alpha1.SourceTypeGit,
				RepoURL:  "https://github.com/acme-commerce/" + spec.repoName + ".git",
				Revision: spec.revision,
				Path:     "deploy/" + spec.name,
			},
			Stages: []pipelinesv1alpha1.ApplicationPromotionStage{
				{Name: "production", Ring: 1, Cluster: pipelinesv1alpha1.ClusterRef{}},
			},
			HealthChecks: checkDefs,
			Operations:   buildAppOperations(spec, &profile, sim.listenURL),
		},
		Status: pipelinesv1alpha1.ApplicationStatus{
			ObservedGeneration: 1,
			Phase:              spec.phase,
			Health:             spec.health,
			CurrentStage:       "production",
			Synced:             outOfSync == 0,
			OutOfSync:          outOfSync,
			Revision:           spec.revision,
			AppliedRevision:    spec.revision,
			SourceRevision:     spec.revision,
			ReleaseRef:         releaseName,
			StageRefs:          []string{stageName},
			CanaryWeight:       profile.CanaryWeight,
			Resources:          resSyncs,
			ResourceHealth:     resHealth,
			HealthChecks:       checks,
			AnalysisResults:    analysisResults,
			Stages: []pipelinesv1alpha1.ApplicationStageStatus{{
				Name: "production", Ring: 1, Phase: string(spec.phase), Release: releaseName, Revision: spec.revision, UpdatedAt: ptr.To(metav1.NewTime(now)),
			}},
			Conditions: []metav1.Condition{{
				Type:               string(spec.phase),
				Status:             metav1.ConditionTrue,
				Reason:             conditionReason(spec.health),
				Message:            conditionMessage(&profile),
				LastTransitionTime: metav1.NewTime(now.Add(-8 * time.Minute)),
			}},
		},
	}
}

func buildAppHealthCheckDefs(spec *seededAppSpec) []pipelinesv1alpha1.HealthCheck {
	return []pipelinesv1alpha1.HealthCheck{
		{
			Name:       spec.name + "-deepcheck",
			Expression: `http.statusCode == 200 && http.json.status == "ok"`,
			Interval:   "30s",
			HTTPProbe: &pipelinesv1alpha1.HTTPProbe{
				URL:            fmt.Sprintf("http://%s.%s.svc:%d/deepcheck", spec.name, spec.namespace, spec.port),
				Method:         "GET",
				ExpectedStatus: 200,
				Timeout:        5,
			},
			SLO: &pipelinesv1alpha1.AvailabilitySLO{TargetPercentage: 99.9, Window: "24h"},
		},
		{
			Name:       spec.name + "-readiness",
			Expression: `http.statusCode == 200`,
			Interval:   "30s",
			HTTPProbe: &pipelinesv1alpha1.HTTPProbe{
				URL:            fmt.Sprintf("http://%s.%s.svc:%d/healthz", spec.name, spec.namespace, spec.port),
				Method:         "GET",
				ExpectedStatus: 200,
				Timeout:        3,
			},
		},
	}
}

func buildAppAnalysisResults(spec *seededAppSpec, profile *AppTelemetryProfile, now time.Time) []pipelinesv1alpha1.AnalysisResult {
	if spec.rolloutKind == "" {
		return nil
	}
	passed := !profile.CanaryFailing
	phase := pipelinesv1alpha1.AnalysisRunSuccessful
	msg := fmt.Sprintf("error_rate=%.2f%% (<2.0%%), p99_latency=%.0fms (<250ms)", profile.ErrorRatePct, profile.P99LatencyMs)
	if !passed {
		phase = pipelinesv1alpha1.AnalysisRunFailed
		msg = fmt.Sprintf("error_rate=%.2f%% breached 2.0%% threshold; p99_latency=%.0fms breached 250ms", profile.ErrorRatePct, profile.P99LatencyMs)
	}
	return []pipelinesv1alpha1.AnalysisResult{{
		Name: spec.name + "-canary-check", Phase: phase, Passed: passed, Message: msg, CheckedAt: ptr.To(metav1.NewTime(now)),
	}}
}

func buildAppOperations(spec *seededAppSpec, profile *AppTelemetryProfile, listenURL string) *pipelinesv1alpha1.ApplicationOperations {
	dashID := profile.DashboardID
	if dashID == "" {
		dashID = "fleet-golden-signals"
	}
	base := listenURL
	if base == "" {
		base = "http://127.0.0.1:3100"
	}
	tier := int32(1)
	if spec.name == "inventory-worker" || spec.name == "cart-service" {
		tier = 2
	}
	return &pipelinesv1alpha1.ApplicationOperations{
		Owner:      spec.project + "-sre",
		OwnerLabel: spec.project + " SRE",
		OnCall:     "#oncall-" + spec.project,
		Tier:       tier,
		Links: []pipelinesv1alpha1.OperationalLink{
			{Kind: "dashboard", Label: "Service Dashboard", URL: base + "/dashboard/insights/?dashboard=" + dashID},
			{Kind: "custom", Label: "Correlated Alerts", URL: fmt.Sprintf("%s/dashboard/insights/?panel=alerts&app=%s/%s", base, spec.namespace, spec.name)},
			{Kind: "logs", Label: "Loki Logs", URL: base + "/dashboard/insights/?panel=logs"},
			{Kind: "traces", Label: "Tempo Traces", URL: base + "/dashboard/insights/?dashboard=" + dashID},
			{Kind: "runbook", Label: "Incident Runbook", URL: "https://runbooks.acme.internal/services/" + spec.name},
			{Kind: "repository", Label: "Source Repository", URL: "https://github.com/acme-commerce/" + spec.repoName},
		},
		Metadata: map[string]pipelinesv1alpha1.OperationalValue{
			"pagerduty-service": pipelinesv1alpha1.OperationalValue("pd-" + spec.name),
			"slo-target":        pipelinesv1alpha1.OperationalValue("99.9% / 24h"),
			"primary-region":    pipelinesv1alpha1.OperationalValue("us-central1"),
		},
	}
}

func buildHealthCheckResults(
	appName string,
	profile *AppTelemetryProfile,
	defs []pipelinesv1alpha1.HealthCheck,
	existing []pipelinesv1alpha1.HealthCheckResult,
	now time.Time,
) []pipelinesv1alpha1.HealthCheckResult {
	snap := evaluateDeepcheckSnapshot(appName, profile)

	var deepDef pipelinesv1alpha1.HealthCheck
	for i := range defs {
		if defs[i].Name == appName+"-deepcheck" {
			deepDef = defs[i]
			break
		}
	}
	var prevSLO *pipelinesv1alpha1.SLOHistory
	var prevFailures []pipelinesv1alpha1.HealthCheckFailure
	for i := range existing {
		if existing[i].Name == appName+"-deepcheck" {
			prevSLO = existing[i].SLOHistory
			prevFailures = existing[i].RecentFailures
			break
		}
	}

	sloHist := updateOrSeedSLOHistory(deepDef, prevSLO, appName, snap.status, now)
	recentFailures := buildRecentFailures(appName, profile, prevFailures, snap.msg, snap.body, snap.dur, now)

	return []pipelinesv1alpha1.HealthCheckResult{
		{
			Name:                appName + "-deepcheck",
			Status:              snap.status,
			Message:             snap.msg,
			CheckedAt:           ptr.To(metav1.NewTime(now)),
			HTTPStatusCode:      snap.code,
			HTTPBody:            snap.body,
			ConfigurationHash:   health.MeasurementHash(deepDef),
			DurationMillis:      snap.dur,
			SLOHistory:          sloHist,
			Reason:              snap.reason,
			ConsecutiveFailures: snap.consecutive,
			RecentFailures:      recentFailures,
		},
		{
			Name:           appName + "-readiness",
			Status:         pipelinesv1alpha1.HealthHealthy,
			Message:        "Readiness endpoint responded HTTP 200",
			CheckedAt:      ptr.To(metav1.NewTime(now)),
			HTTPStatusCode: 200,
			HTTPBody:       `{"ready":true,"checks":[{"name":"http-listener","ok":true,"latency":"2ms"}]}`,
			DurationMillis: 14,
		},
	}
}

type deepcheckSnapshot struct {
	status      pipelinesv1alpha1.HealthStatus
	code        int
	dur         int64
	body        string
	msg         string
	reason      string
	consecutive int32
}

func evaluateDeepcheckSnapshot(appName string, profile *AppTelemetryProfile) deepcheckSnapshot {
	if !profile.Healthy {
		body := fmt.Sprintf(
			`{"status":"degraded","service":"%s","error_rate_pct":%.1f,"p99_ms":%.0f,"checks":[{"name":"postgres-primary","ok":false,"latency":"502ms","error":"%s"},{"name":"redis-cart-cache","ok":true,"latency":"3ms"},{"name":"payments-ledger-grpc","ok":true,"latency":"18ms"}]}`,
			appName, profile.ErrorRatePct, profile.P99LatencyMs, profile.DegradedReason,
		)
		return deepcheckSnapshot{
			status:      pipelinesv1alpha1.HealthDegraded,
			code:        503,
			dur:         int64(profile.P99LatencyMs),
			body:        body,
			msg:         profile.DegradedReason,
			reason:      "UnexpectedStatus",
			consecutive: 5,
		}
	}
	body := fmt.Sprintf(
		`{"status":"ok","service":"%s","error_rate_pct":%.2f,"checks":[{"name":"postgres-primary","ok":true,"latency":"6ms"},{"name":"redis-cart-cache","ok":true,"latency":"2ms"},{"name":"downstream-rpc","ok":true,"latency":"14ms"}]}`,
		appName, profile.ErrorRatePct,
	)
	return deepcheckSnapshot{
		status: pipelinesv1alpha1.HealthHealthy,
		code:   200,
		dur:    24,
		body:   body,
		msg:    "Deep dependency check passed (Postgres, Redis, downstream RPC healthy)",
	}
}

func updateOrSeedSLOHistory(
	def pipelinesv1alpha1.HealthCheck,
	prev *pipelinesv1alpha1.SLOHistory,
	appName string,
	currentStatus pipelinesv1alpha1.HealthStatus,
	now time.Time,
) *pipelinesv1alpha1.SLOHistory {
	if def.SLO == nil {
		return prev
	}
	if prev != nil {
		return health.RecordSLO(def, prev, currentStatus, now)
	}
	// Seed 120 realistic 30-second slots (trailing 60 minutes) so UptimeHistory bars
	// and error budget calculations render with rich live precision on first load.
	var hist *pipelinesv1alpha1.SLOHistory
	unhealthyTail := 0
	if currentStatus == pipelinesv1alpha1.HealthDegraded {
		unhealthyTail = 28
	} else if appName == "search-indexer" {
		unhealthyTail = 4
	}
	const totalSlots = 120
	for i := totalSlots - 1; i >= 0; i-- {
		slotTime := now.Add(-time.Duration(i*30) * time.Second)
		st := pipelinesv1alpha1.HealthHealthy
		if i < unhealthyTail {
			st = pipelinesv1alpha1.HealthDegraded
		}
		hist = health.RecordSLO(def, hist, st, slotTime)
	}
	return hist
}

func buildRecentFailures(
	appName string,
	profile *AppTelemetryProfile,
	prev []pipelinesv1alpha1.HealthCheckFailure,
	msg, body string,
	dur int64,
	now time.Time,
) []pipelinesv1alpha1.HealthCheckFailure {
	if !profile.Healthy {
		return []pipelinesv1alpha1.HealthCheckFailure{
			{CheckedAt: metav1.NewTime(now.Add(-30 * time.Second)), Status: pipelinesv1alpha1.HealthDegraded, Reason: "UnexpectedStatus", Message: msg, HTTPStatusCode: 503, DurationMillis: dur, HTTPBody: body},
			{CheckedAt: metav1.NewTime(now.Add(-2 * time.Minute)), Status: pipelinesv1alpha1.HealthDegraded, Reason: "UnexpectedStatus", Message: msg, HTTPStatusCode: 503, DurationMillis: max(int64(120), dur-35), HTTPBody: body},
			{CheckedAt: metav1.NewTime(now.Add(-4 * time.Minute)), Status: pipelinesv1alpha1.HealthDegraded, Reason: "Timeout", Message: "HTTP /deepcheck exceeded 500ms pool acquisition budget on canary pod", HTTPStatusCode: 503, DurationMillis: dur + 60, HTTPBody: body},
			{CheckedAt: metav1.NewTime(now.Add(-7 * time.Minute)), Status: pipelinesv1alpha1.HealthDegraded, Reason: "ExpressionFailed", Message: `CEL assertion http.json.status == "ok" evaluated false (got "degraded")`, HTTPStatusCode: 503, DurationMillis: max(int64(120), dur-50), HTTPBody: body},
			{CheckedAt: metav1.NewTime(now.Add(-10 * time.Minute)), Status: pipelinesv1alpha1.HealthDegraded, Reason: "UnexpectedStatus", Message: "Initial canary traffic shift to 25% triggered pgxpool exhaustion", HTTPStatusCode: 503, DurationMillis: max(int64(120), dur-90), HTTPBody: body},
		}
	}
	if len(prev) > 0 {
		return prev
	}
	if appName == "search-indexer" {
		warnBody := `{"status":"degraded","service":"search-indexer","checks":[{"name":"shard-2-compaction","ok":false,"latency":"410ms","error":"segment lock held during v1.12.0 shard rebalance"},{"name":"shard-0","ok":true,"latency":"12ms"},{"name":"shard-1","ok":true,"latency":"14ms"}]}`
		return []pipelinesv1alpha1.HealthCheckFailure{
			{CheckedAt: metav1.NewTime(now.Add(-6 * time.Minute)), Status: pipelinesv1alpha1.HealthDegraded, Reason: "Timeout", Message: "Shard-2 rebalance compaction lock delayed /deepcheck to 410ms", HTTPStatusCode: 503, DurationMillis: 410, HTTPBody: warnBody},
			{CheckedAt: metav1.NewTime(now.Add(-11 * time.Minute)), Status: pipelinesv1alpha1.HealthDegraded, Reason: "ExpressionFailed", Message: "Shard-2 warm-up probe reported partial shard readiness (2/3)", HTTPStatusCode: 503, DurationMillis: 380, HTTPBody: warnBody},
		}
	}
	return nil
}

func seedAppRolloutAndAnalysis(
	ctx context.Context,
	c client.Client,
	spec *seededAppSpec,
	release *pipelinesv1alpha1.Release,
	now time.Time,
) error {
	roName := spec.name + "-rollout"
	labels := map[string]string{
		"app.paprika.io/name": spec.name,
		"paprika.io/project":  spec.project,
	}
	releaseOwner := []metav1.OwnerReference{{
		APIVersion: pipelinesv1alpha1.GroupVersion.String(),
		Kind:       "Release",
		Name:       release.Name,
		UID:        release.UID,
		Controller: ptr.To(true),
	}}

	var ro *rolloutsv1alpha1.Rollout
	switch {
	case spec.rolloutKind == "BlueGreen":
		ro = buildBlueGreenRollout(spec, roName, release.Name, labels, releaseOwner, now)
	case spec.name == "checkout-api":
		ro = buildCanaryRollout(spec, roName, release.Name, releaseOwner, rolloutsv1alpha1.RolloutPhaseDegraded, 1, 25, true, now)
	case spec.name == "search-indexer":
		ro = buildCanaryRollout(spec, roName, release.Name, releaseOwner, rolloutsv1alpha1.RolloutPhaseProgressing, 2, 50, false, now)
	default:
		ro = buildCanaryRollout(spec, roName, release.Name, releaseOwner, rolloutsv1alpha1.RolloutPhaseHealthy, 3, 100, false, now)
	}

	if err := createAndUpdateStatus(ctx, c, ro); err != nil {
		return err
	}
	return seedAppAnalysisRun(ctx, c, spec, labels, now)
}

func buildBlueGreenRollout(
	spec *seededAppSpec,
	roName, releaseName string,
	labels map[string]string,
	owners []metav1.OwnerReference,
	now time.Time,
) *rolloutsv1alpha1.Rollout {
	return &rolloutsv1alpha1.Rollout{
		ObjectMeta: metav1.ObjectMeta{Name: roName, Namespace: spec.namespace, Labels: labels, OwnerReferences: owners},
		Spec: rolloutsv1alpha1.RolloutSpec{
			Target:         rolloutsv1alpha1.RolloutTarget{Kind: "Deployment", Name: spec.name},
			Replicas:       ptr.To(spec.replicas),
			Template:       buildRolloutTemplate(spec),
			RollbackPolicy: &rolloutsv1alpha1.RollbackPolicy{Auto: ptr.To(true), MaxRetries: ptr.To(int32(2))},
			Strategy: rolloutsv1alpha1.RolloutStrategy{
				Type: "BlueGreen",
				BlueGreen: &rolloutsv1alpha1.BlueGreenStrategy{
					ActiveService:         spec.name,
					PreviewService:        spec.name + "-preview",
					ScaleDownDelaySeconds: ptr.To(int32(300)),
					PreviewReplicaCount:   ptr.To(int32(2)),
					Analysis:              buildRolloutAnalysis(spec.name),
				},
			},
		},
		Status: rolloutsv1alpha1.RolloutStatus{
			ObservedGeneration:   1,
			Phase:                rolloutsv1alpha1.RolloutPhasePaused,
			ActiveService:        spec.name,
			PreviewService:       spec.name + "-preview",
			StableRS:             spec.name + "-7f8c9b4d5",
			CanaryRS:             spec.name + "-preview-7f8c9b4d5",
			PreviousActiveRS:     spec.name + "-5c2a1b9e0",
			StableReadyReplicas:  spec.replicas,
			CanaryReadyReplicas:  spec.canaryReplicas,
			PreviewHealthyAt:     ptr.To(metav1.NewTime(now.Add(-9 * time.Minute))),
			Message:              "Preview v4.9.0 verified healthy behind payments-ledger-preview; awaiting operator promote or switchback",
			DecisionReceiptLimit: rolloutsv1alpha1.DefaultRolloutDecisionReceiptLimit,
			DecisionReceipts: []rolloutsv1alpha1.RolloutDecisionReceipt{{
				ID:              "rcpt-payments-bg-01",
				ReleaseName:     releaseName,
				ReleaseRevision: spec.revision,
				Stage:           "production",
				Outcome:         rolloutsv1alpha1.RolloutDecisionAllowed,
				Authority:       rolloutsv1alpha1.RolloutAuthorityAutomatedCheck,
				Reason:          "PreviewAnalysisPassed",
				Message:         "Pre-promotion reconciliation checks passed on payments-ledger-preview",
				PassedChecks:    2,
				DecidedAt:       metav1.NewTime(now.Add(-9 * time.Minute)),
				Checks: []rolloutsv1alpha1.RolloutCheckEvidence{
					{
						Name: "ledger-error-rate", CheckType: "prometheus", Metric: "error_rate", Unit: "%",
						ThresholdOperator: "<=", ThresholdValue: ptr.To(1.0), ThresholdDisplay: "<= 1.0%",
						ObservedValue: ptr.To(0.14), BaselineValue: ptr.To(0.12), Samples: 24, Eligible: true,
						Outcome: rolloutsv1alpha1.RolloutCheckPass, Authority: rolloutsv1alpha1.RolloutAuthorityAutomatedCheck,
						ObservedAt: ptr.To(metav1.NewTime(now.Add(-9 * time.Minute))),
						Summary:    "0.14% 5xx rate well below 1.0% ceiling",
					},
					{
						Name: "ledger-p99-latency", CheckType: "prometheus", Metric: "p99_latency", Unit: "ms",
						ThresholdOperator: "<=", ThresholdValue: ptr.To(150.0), ThresholdDisplay: "<= 150ms",
						ObservedValue: ptr.To(54.0), BaselineValue: ptr.To(51.0), Samples: 24, Eligible: true,
						Outcome: rolloutsv1alpha1.RolloutCheckPass, Authority: rolloutsv1alpha1.RolloutAuthorityAutomatedCheck,
						ObservedAt: ptr.To(metav1.NewTime(now.Add(-9 * time.Minute))),
						Summary:    "54ms p99 within 150ms SLO budget",
					},
				},
			}},
		},
	}
}

func seedAppAnalysisRun(
	ctx context.Context,
	c client.Client,
	spec *seededAppSpec,
	labels map[string]string,
	now time.Time,
) error {
	arPhase := pipelinesv1alpha1.AnalysisRunSuccessful
	arPassed := true
	arMsg := "Canary error rate and p99 latency within SLO bounds"
	if spec.health == pipelinesv1alpha1.HealthDegraded {
		arPhase = pipelinesv1alpha1.AnalysisRunFailed
		arPassed = false
		arMsg = "5xx error rate 12.4% exceeded 2.0% ceiling; p99 latency 640ms exceeded 250ms ceiling"
	}
	ar := &pipelinesv1alpha1.AnalysisRun{
		ObjectMeta: metav1.ObjectMeta{Name: spec.name + "-canary-check", Namespace: spec.namespace, Labels: labels},
		Spec: pipelinesv1alpha1.AnalysisRunSpec{
			TemplateRef:        "red-slo-canary-gate",
			ApplicationRef:     spec.name,
			IntervalSeconds:    30,
			Count:              5,
			TerminateOnFailure: true,
		},
		Status: pipelinesv1alpha1.AnalysisRunStatus{
			ObservedGeneration: 1,
			Phase:              arPhase,
			CyclesExecuted:     3,
			StartedAt:          ptr.To(metav1.NewTime(now.Add(-12 * time.Minute))),
			Results: []pipelinesv1alpha1.AnalysisRunResult{
				{Name: "http-5xx-ratio", Passed: arPassed, Message: arMsg, CheckedAt: ptr.To(metav1.NewTime(now.Add(-2 * time.Minute)))},
				{Name: "http-p99-latency", Passed: arPassed, Message: arMsg, CheckedAt: ptr.To(metav1.NewTime(now.Add(-2 * time.Minute)))},
			},
		},
	}
	return createAndUpdateStatus(ctx, c, ar)
}

func buildRolloutTemplate(spec *seededAppSpec) rolloutsv1alpha1.RolloutTemplate {
	img := spec.canaryImage
	if img == "" {
		img = spec.image
	}
	return rolloutsv1alpha1.RolloutTemplate{
		Metadata: rolloutsv1alpha1.RolloutTemplateMetadata{
			Labels: map[string]string{
				"app.kubernetes.io/name": spec.name,
				"app.paprika.io/name":    spec.name,
			},
		},
		Spec: corev1.PodSpec{
			Containers: buildAppContainers(spec, img),
		},
	}
}

func buildRolloutAnalysis(service string) *rolloutsv1alpha1.RolloutAnalysis {
	return &rolloutsv1alpha1.RolloutAnalysis{
		FailedThreshold:  ptr.To(int32(2)),
		SuccessThreshold: ptr.To(int32(3)),
		Interval:         &metav1.Duration{Duration: 30 * time.Second},
		Checks: []rolloutsv1alpha1.AnalysisCheck{
			{
				Name:             "http-5xx-ratio",
				Type:             "prometheus",
				Query:            fmt.Sprintf(`sum(rate(http_requests_total{service="%s",status=~"5.."}[5m])) / sum(rate(http_requests_total{service="%s"}[5m])) * 100`, service, service),
				Threshold:        "2.0",
				SuccessCondition: "result[0].value <= 2.0",
				FailureCondition: "result[0].value > 2.0",
				Unit:             "%",
				MinSamples:       ptr.To(int32(10)),
			},
			{
				Name:             "http-p99-latency",
				Type:             "prometheus",
				Query:            fmt.Sprintf(`histogram_quantile(0.99, sum(rate(http_request_duration_seconds_bucket{service="%s"}[5m])) by (le)) * 1000`, service),
				Threshold:        "250",
				SuccessCondition: "result[0].value <= 250",
				FailureCondition: "result[0].value > 250",
				Unit:             "ms",
				MinSamples:       ptr.To(int32(10)),
			},
		},
	}
}

func buildCanaryRollout(
	spec *seededAppSpec,
	roName, releaseName string,
	owners []metav1.OwnerReference,
	phase rolloutsv1alpha1.RolloutPhase,
	stepIndex, weight int32,
	failing bool,
	now time.Time,
) *rolloutsv1alpha1.Rollout {
	outcome := rolloutsv1alpha1.RolloutDecisionAllowed
	checkOutcome := rolloutsv1alpha1.RolloutCheckPass
	obsErr := 0.22
	obsLat := 34.0
	passedChecks := int32(2)
	failedChecks := int32(0)
	reason := "CanaryAnalysisPassed"
	msg := fmt.Sprintf("Canary step %d (%d%%) healthy", stepIndex+1, weight)
	if failing {
		outcome = rolloutsv1alpha1.RolloutDecisionBlocked
		checkOutcome = rolloutsv1alpha1.RolloutCheckFail
		obsErr = 12.4
		obsLat = 640.0
		passedChecks = 0
		failedChecks = 2
		reason = "CanaryAnalysisBreached"
		msg = "Canary v2.15.0-rc2 blocked at 25%: 5xx error ratio 12.4% (> 2.0%) and p99 latency 640ms (> 250ms)"
	}

	return &rolloutsv1alpha1.Rollout{
		ObjectMeta: metav1.ObjectMeta{
			Name:            roName,
			Namespace:       spec.namespace,
			Labels:          map[string]string{"app.paprika.io/name": spec.name, "paprika.io/project": spec.project},
			OwnerReferences: owners,
		},
		Spec: rolloutsv1alpha1.RolloutSpec{
			Target:         rolloutsv1alpha1.RolloutTarget{Kind: "Deployment", Name: spec.name},
			Replicas:       ptr.To(spec.replicas),
			Template:       buildRolloutTemplate(spec),
			RollbackPolicy: &rolloutsv1alpha1.RollbackPolicy{Auto: ptr.To(true), MaxRetries: ptr.To(int32(2))},
			Strategy: rolloutsv1alpha1.RolloutStrategy{
				Type: "Canary",
				Canary: &rolloutsv1alpha1.CanaryStrategy{
					StableService: spec.name,
					CanaryService: spec.name + "-canary",
					Analysis:      buildRolloutAnalysis(spec.name),
					Steps: []rolloutsv1alpha1.CanaryStep{
						{SetWeight: 10, Duration: &metav1.Duration{Duration: 2 * time.Minute}},
						{SetWeight: 25, Duration: &metav1.Duration{Duration: 5 * time.Minute}},
						{SetWeight: 50, Duration: &metav1.Duration{Duration: 5 * time.Minute}},
						{SetWeight: 100},
					},
				},
			},
		},
		Status: rolloutsv1alpha1.RolloutStatus{
			ObservedGeneration:   1,
			Phase:                phase,
			CurrentStepIndex:     stepIndex,
			CurrentStepWeight:    weight,
			CurrentStepStartedAt: ptr.To(metav1.NewTime(now.Add(-12 * time.Minute))),
			StableRS:             spec.name + "-7f8c9b4d5",
			CanaryRS:             spec.name + "-canary-6d9a2e1f8",
			StableReadyReplicas:  spec.replicas,
			CanaryReadyReplicas:  max(int32(1), spec.canaryReplicas-1),
			Message:              msg,
			DecisionReceiptLimit: rolloutsv1alpha1.DefaultRolloutDecisionReceiptLimit,
			DecisionReceipts: []rolloutsv1alpha1.RolloutDecisionReceipt{
				buildCanaryDecisionReceipt(spec, releaseName, stepIndex, weight, outcome, checkOutcome, reason, msg, obsErr, obsLat, passedChecks, failedChecks, now),
			},
		},
	}
}

func buildCanaryDecisionReceipt(
	spec *seededAppSpec,
	releaseName string,
	stepIndex, weight int32,
	outcome rolloutsv1alpha1.RolloutDecisionOutcome,
	checkOutcome rolloutsv1alpha1.RolloutCheckOutcome,
	reason, msg string,
	obsErr, obsLat float64,
	passedChecks, failedChecks int32,
	now time.Time,
) rolloutsv1alpha1.RolloutDecisionReceipt {
	return rolloutsv1alpha1.RolloutDecisionReceipt{
		ID:              "rcpt-" + spec.name + "-01",
		ReleaseName:     releaseName,
		ReleaseRevision: spec.revision,
		Stage:           "production",
		StepIndex:       stepIndex,
		TrafficWeight:   weight,
		Outcome:         outcome,
		Authority:       rolloutsv1alpha1.RolloutAuthorityAutomatedCheck,
		Reason:          reason,
		Message:         msg,
		PassedChecks:    passedChecks,
		FailedChecks:    failedChecks,
		DecidedAt:       metav1.NewTime(now.Add(-6 * time.Minute)),
		Checks: []rolloutsv1alpha1.RolloutCheckEvidence{
			{
				Name: "http-5xx-error-rate", CheckType: "prometheus", Metric: "error_rate", Unit: "%",
				ThresholdOperator: "<=", ThresholdValue: ptr.To(2.0), ThresholdDisplay: "<= 2.0%",
				ObservedValue: ptr.To(obsErr), BaselineValue: ptr.To(0.18), Samples: 30, Eligible: true,
				Outcome: checkOutcome, Authority: rolloutsv1alpha1.RolloutAuthorityAutomatedCheck,
				ObservedAt: ptr.To(metav1.NewTime(now.Add(-6 * time.Minute))),
				Summary:    fmt.Sprintf("Observed %.2f%% vs <= 2.0%% ceiling", obsErr),
			},
			{
				Name: "http-p99-latency", CheckType: "prometheus", Metric: "p99_latency", Unit: "ms",
				ThresholdOperator: "<=", ThresholdValue: ptr.To(250.0), ThresholdDisplay: "<= 250ms",
				ObservedValue: ptr.To(obsLat), BaselineValue: ptr.To(42.0), Samples: 30, Eligible: true,
				Outcome: checkOutcome, Authority: rolloutsv1alpha1.RolloutAuthorityAutomatedCheck,
				ObservedAt: ptr.To(metav1.NewTime(now.Add(-6 * time.Minute))),
				Summary:    fmt.Sprintf("Observed %.0fms vs <= 250ms ceiling", obsLat),
			},
		},
	}
}

func seedAppEvents(ctx context.Context, c client.Client, spec *seededAppSpec, now time.Time) error {
	events := []corev1.Event{
		{
			ObjectMeta: metav1.ObjectMeta{Name: spec.name + "-evt-sync", Namespace: spec.namespace},
			InvolvedObject: corev1.ObjectReference{
				APIVersion: "apps/v1", Kind: "Deployment", Name: spec.name, Namespace: spec.namespace,
			},
			Type:           corev1.EventTypeNormal,
			Reason:         "ScalingReplicaSet",
			Message:        fmt.Sprintf("Scaled replica set %s-7f8c9b4d5 to %d", spec.name, spec.replicas),
			FirstTimestamp: metav1.NewTime(now.Add(-25 * time.Minute)),
			LastTimestamp:  metav1.NewTime(now.Add(-20 * time.Minute)),
			Count:          1,
			Source:         corev1.EventSource{Component: "deployment-controller"},
		},
	}
	if spec.name == "checkout-api" {
		events = append(events,
			corev1.Event{
				ObjectMeta: metav1.ObjectMeta{Name: "checkout-canary-unhealthy", Namespace: "commerce"},
				InvolvedObject: corev1.ObjectReference{
					APIVersion: "v1", Kind: "Pod", Name: "checkout-api-canary-6d9a2e1f8-z8q1", Namespace: "commerce",
				},
				Type:           corev1.EventTypeWarning,
				Reason:         "Unhealthy",
				Message:        "Readiness probe failed: HTTP probe failed with statuscode: 503 (pgxpool acquire timeout)",
				FirstTimestamp: metav1.NewTime(now.Add(-11 * time.Minute)),
				LastTimestamp:  metav1.NewTime(now.Add(-1 * time.Minute)),
				Count:          9,
				Source:         corev1.EventSource{Component: "kubelet", Host: "gke-prod-core-a1"},
			},
			corev1.Event{
				ObjectMeta: metav1.ObjectMeta{Name: "checkout-canary-backoff", Namespace: "commerce"},
				InvolvedObject: corev1.ObjectReference{
					APIVersion: "v1", Kind: "Pod", Name: "checkout-api-canary-6d9a2e1f8-z8q1", Namespace: "commerce",
				},
				Type:           corev1.EventTypeWarning,
				Reason:         "BackOff",
				Message:        "Back-off restarting failed container checkout in pod checkout-api-canary-6d9a2e1f8-z8q1",
				FirstTimestamp: metav1.NewTime(now.Add(-9 * time.Minute)),
				LastTimestamp:  metav1.NewTime(now.Add(-2 * time.Minute)),
				Count:          4,
				Source:         corev1.EventSource{Component: "kubelet", Host: "gke-prod-core-a1"},
			},
			corev1.Event{
				ObjectMeta: metav1.ObjectMeta{Name: "checkout-rollout-blocked", Namespace: "commerce"},
				InvolvedObject: corev1.ObjectReference{
					APIVersion: "rollouts.paprika.io/v1alpha1", Kind: "Rollout", Name: "checkout-api-rollout", Namespace: "commerce",
				},
				Type:           corev1.EventTypeWarning,
				Reason:         "AnalysisFailed",
				Message:        "Canary step 2 (25%) blocked: 5xx error ratio 12.4% exceeded 2.0% threshold; correlated alert Checkout API High 5xx Error Rate firing",
				FirstTimestamp: metav1.NewTime(now.Add(-8 * time.Minute)),
				LastTimestamp:  metav1.NewTime(now.Add(-2 * time.Minute)),
				Count:          3,
				Source:         corev1.EventSource{Component: "paprika-rollout-controller"},
			},
		)
	}
	for i := range events {
		if err := c.Create(ctx, &events[i]); err != nil {
			return fmt.Errorf("create event %s: %w", events[i].Name, err)
		}
	}
	return nil
}

func boolCond(v bool) corev1.ConditionStatus {
	if v {
		return corev1.ConditionTrue
	}
	return corev1.ConditionFalse
}

func podReadyReason(degraded bool) string {
	if degraded {
		return "ContainersNotReady"
	}
	return "ContainersReady"
}

func conditionReason(h pipelinesv1alpha1.HealthStatus) string {
	switch h {
	case pipelinesv1alpha1.HealthDegraded:
		return "HealthCheckDegraded"
	case pipelinesv1alpha1.HealthProgressing:
		return "RolloutProgressing"
	case pipelinesv1alpha1.HealthHealthy, pipelinesv1alpha1.HealthUnknown:
		return "ReconciliationSucceeded"
	default:
		return "ReconciliationSucceeded"
	}
}

func conditionMessage(p *AppTelemetryProfile) string {
	if !p.Healthy && p.DegradedReason != "" {
		return p.DegradedReason
	}
	return fmt.Sprintf("Application %s/%s healthy (%.0f req/s, %.2f%% 5xx, %.0fms p99)", p.Namespace, p.Name, p.BaseRPS, p.ErrorRatePct, p.P99LatencyMs)
}

func copyStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in)+2)
	for k, v := range in {
		out[k] = v
	}
	return out
}
