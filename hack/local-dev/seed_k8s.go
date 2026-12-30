package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clustersv1alpha1 "github.com/benebsworth/paprika/api/clusters/v1alpha1"
	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
	observabilityv1alpha1 "github.com/benebsworth/paprika/api/observability/v1alpha1"
	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/investigator"
	"github.com/benebsworth/paprika/internal/journal"
	"github.com/benebsworth/paprika/internal/workflows"
)

func seedLocalKubernetesCluster(
	ctx context.Context,
	c client.Client,
	jStore *journal.Store,
	telemetryURL string,
	sim *SimState,
) error {
	now := time.Now().UTC()
	if err := seedNamespacesAndNodes(ctx, c, now); err != nil {
		return err
	}
	if err := seedPlatformGovernanceAndClusters(ctx, c, telemetryURL, now); err != nil {
		return err
	}
	if err := seedApplicationsAndWorkloads(ctx, c, now, sim); err != nil {
		return err
	}
	if err := seedPipelinesAndAppSets(ctx, c, now); err != nil {
		return err
	}
	if err := seedCasebooksAndWorkflows(ctx, c, now); err != nil {
		return err
	}
	seedExecutionJournal(jStore, now)
	return seedPipelineRuns(ctx, c, jStore, now)
}

func createAndUpdateStatus(ctx context.Context, c client.Client, obj client.Object) error {
	clone, ok := obj.DeepCopyObject().(client.Object)
	if !ok {
		return fmt.Errorf("deep copy %T does not implement client.Object", obj)
	}
	if err := c.Create(ctx, obj); err != nil {
		return fmt.Errorf("create %T %s/%s: %w", obj, obj.GetNamespace(), obj.GetName(), err)
	}
	clone.SetResourceVersion(obj.GetResourceVersion())
	clone.SetUID(obj.GetUID())
	if err := c.Status().Update(ctx, clone); err != nil {
		return fmt.Errorf("update status %T %s/%s: %w", obj, obj.GetNamespace(), obj.GetName(), err)
	}
	return nil
}

func seedNamespacesAndNodes(ctx context.Context, c client.Client, now time.Time) error {
	for _, ns := range []string{"paprika-system", "commerce", "payments", "platform", "search", "observability"} {
		obj := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: ns,
				Labels: map[string]string{
					"app.paprika.io/managed-by": "paprika",
					"paprika.io/environment":    "local-sim",
				},
			},
		}
		if err := c.Create(ctx, obj); err != nil {
			return fmt.Errorf("create namespace %s: %w", ns, err)
		}
	}

	nodes := []struct {
		name, zone, pool, inst, cpu, mem string
	}{
		{"gke-prod-core-a1", "us-central1-a", "core-pool", "n2-standard-8", "8", "32Gi"},
		{"gke-prod-core-b2", "us-central1-b", "core-pool", "n2-standard-8", "8", "32Gi"},
		{"gke-prod-core-c3", "us-central1-c", "core-pool", "n2-standard-8", "8", "32Gi"},
		{"gke-prod-edge-a1", "us-central1-a", "edge-pool", "c2-standard-4", "4", "16Gi"},
		{"gke-prod-search-b1", "us-central1-b", "search-pool", "n2-highmem-8", "8", "64Gi"},
		{"gke-prod-payments-c1", "us-central1-c", "payments-pool", "n2-standard-4", "4", "16Gi"},
	}
	for _, n := range nodes {
		node := &corev1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name: n.name,
				Labels: map[string]string{
					"kubernetes.io/hostname":           n.name,
					"topology.kubernetes.io/region":    "us-central1",
					"topology.kubernetes.io/zone":      n.zone,
					"node.kubernetes.io/instance-type": n.inst,
					"cloud.google.com/gke-nodepool":    n.pool,
				},
			},
			Spec: corev1.NodeSpec{
				ProviderID: "gce://acme-prod/" + n.zone + "/" + n.name,
			},
			Status: corev1.NodeStatus{
				Capacity: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse(n.cpu),
					corev1.ResourceMemory: resource.MustParse(n.mem),
					corev1.ResourcePods:   resource.MustParse("110"),
				},
				Allocatable: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse(n.cpu),
					corev1.ResourceMemory: resource.MustParse(n.mem),
					corev1.ResourcePods:   resource.MustParse("110"),
				},
				NodeInfo: corev1.NodeSystemInfo{
					KubeletVersion:          "v1.32.4-gke.1100",
					ContainerRuntimeVersion: "containerd://1.7.24",
					OSImage:                 "Container-Optimized OS from Google",
					Architecture:            "amd64",
					OperatingSystem:         "linux",
				},
				Conditions: []corev1.NodeCondition{
					{
						Type:               corev1.NodeReady,
						Status:             corev1.ConditionTrue,
						Reason:             "KubeletReady",
						Message:            "kubelet is posting ready status",
						LastHeartbeatTime:  metav1.NewTime(now),
						LastTransitionTime: metav1.NewTime(now.Add(-72 * time.Hour)),
					},
				},
			},
		}
		if err := createAndUpdateStatus(ctx, c, node); err != nil {
			return err
		}
	}
	return nil
}

func seedPlatformGovernanceAndClusters(
	ctx context.Context,
	c client.Client,
	telemetryURL string,
	now time.Time,
) error {
	if err := seedProjectsAndRepos(ctx, c); err != nil {
		return err
	}
	if err := seedFleetClusters(ctx, c, now); err != nil {
		return err
	}
	return seedObservabilityProviders(ctx, c, telemetryURL, now)
}

func seedProjectsAndRepos(ctx context.Context, c client.Client) error {
	projects := []struct {
		name, desc string
		namespaces []string
	}{
		{"commerce", "Storefront checkout, cart, and inventory fulfillment services", []string{"commerce"}},
		{"payments", "PCI-isolated payment ledger and settlement services", []string{"payments"}},
		{"platform", "Edge ingress gateway and Paprika delivery control plane", []string{"platform", "paprika-system", "observability"}},
		{"search", "Catalog indexing and low-latency product search tier", []string{"search"}},
	}
	for _, p := range projects {
		proj := &corev1alpha1.AppProject{
			ObjectMeta: metav1.ObjectMeta{Name: p.name, Namespace: "paprika-system"},
			Spec: corev1alpha1.AppProjectSpec{
				Description: p.desc,
				SourceRepos: []string{"*"},
				Destinations: []corev1alpha1.AppProjectDestination{
					{Namespace: "*", Server: "*"},
				},
			},
		}
		if err := c.Create(ctx, proj); err != nil {
			return fmt.Errorf("create project %s: %w", p.name, err)
		}
	}

	repos := []struct {
		ns, name, typ, url string
	}{
		{"commerce", "git-commerce-platform", "git", "https://github.com/acme-commerce/commerce-platform.git"},
		{"payments", "git-payments-core", "git", "https://github.com/acme-commerce/payments-core.git"},
		{"platform", "git-edge-infra", "git", "https://github.com/acme-commerce/edge-infra.git"},
		{"search", "oci-search-charts", "oci", "oci://ghcr.io/acme-commerce/charts"},
	}
	for _, r := range repos {
		repo := &corev1alpha1.Repository{
			ObjectMeta: metav1.ObjectMeta{Name: r.name, Namespace: r.ns},
			Spec: corev1alpha1.RepositorySpec{
				Type: corev1alpha1.RepositoryType(r.typ),
				URL:  r.url,
			},
			Status: corev1alpha1.RepositoryStatus{
				ConnectionState: &corev1alpha1.ConnectionState{
					Status:  corev1alpha1.ConnectionStatusSuccessful,
					Message: "Repository reachable and verified",
				},
			},
		}
		if err := createAndUpdateStatus(ctx, c, repo); err != nil {
			return err
		}
	}
	return nil
}

func seedFleetClusters(ctx context.Context, c client.Client, now time.Time) error {
	clusters := []*clustersv1alpha1.Cluster{
		buildLocalPrimaryCluster(now),
		buildSatelliteCluster("eu-west-edge", "eu-west-1-edge (EKS)", "edge", "eu-west-1", "v1.32.2-eks", "eks", "eks-eu-west-1-edge", 4, 34, 5, []string{"eu-west-1a", "eu-west-1b"}, now),
		buildSatelliteCluster("ap-southeast-prod", "sydney-prod (VKE)", "production", "ap-southeast-2", "v1.32.1", "vultr", "vke-syd-prod-01", 3, 28, 4, []string{"syd-a", "syd-b"}, now),
	}
	for _, cl := range clusters {
		if err := createAndUpdateStatus(ctx, c, cl); err != nil {
			return err
		}
	}
	return nil
}

func buildLocalPrimaryCluster(now time.Time) *clustersv1alpha1.Cluster {
	return &clustersv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "local-primary",
			Namespace: "paprika-system",
			Labels:    map[string]string{"env": "production", "region": "us-central1"},
		},
		Spec: clustersv1alpha1.ClusterSpec{
			DisplayName: "us-central1-prod (Local Mock K8s)",
			Mode:        clustersv1alpha1.ClusterModeInCluster,
			Labels:      map[string]string{"tier": "production", "region": "us-central1"},
		},
		Status: clustersv1alpha1.ClusterStatus{
			Phase:               clustersv1alpha1.ClusterPhaseHealthy,
			Version:             "v1.32.4-gke.1100",
			LastHealthCheckTime: ptr.To(metav1.NewTime(now)),
			Inventory: &clustersv1alpha1.ClusterInventory{
				NodeCount:       6,
				ReadyNodeCount:  6,
				PodCount:        21,
				RunningPodCount: 20,
				NamespaceCount:  6,
				Regions:         []string{"us-central1"},
				Zones:           []string{"us-central1-a", "us-central1-b", "us-central1-c"},
				KubeletVersions: []string{"v1.32.4-gke.1100"},
			},
			Provider: &clustersv1alpha1.ClusterProviderStatus{
				Type:       "gke",
				State:      "OK",
				ClusterID:  "gke-us-central1-prod-01",
				Region:     "us-central1",
				ObservedAt: ptr.To(metav1.NewTime(now)),
				NodePools: []clustersv1alpha1.ClusterNodePool{
					{Name: "core-pool", NodeCount: 3, MachineType: "n2-standard-8", MinNodes: 3, MaxNodes: 9, AutoScaled: true, AllocatableCPUMillis: 24000, AllocatableMemoryBytes: 96 << 30},
					{Name: "edge-pool", NodeCount: 1, MachineType: "c2-standard-4", MinNodes: 1, MaxNodes: 6, AutoScaled: true, AllocatableCPUMillis: 4000, AllocatableMemoryBytes: 16 << 30},
					{Name: "search-pool", NodeCount: 1, MachineType: "n2-highmem-8", MinNodes: 1, MaxNodes: 4, AutoScaled: true, AllocatableCPUMillis: 8000, AllocatableMemoryBytes: 64 << 30},
					{Name: "payments-pool", NodeCount: 1, MachineType: "n2-standard-4", MinNodes: 1, MaxNodes: 3, AutoScaled: false, AllocatableCPUMillis: 4000, AllocatableMemoryBytes: 16 << 30},
				},
			},
		},
	}
}

func buildSatelliteCluster(
	name, displayName, tier, region, version, providerType, clusterID string,
	nodes, pods, namespaces int32,
	zones []string,
	now time.Time,
) *clustersv1alpha1.Cluster {
	return &clustersv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: "paprika-system",
			Labels:    map[string]string{"env": "production", "region": region},
		},
		Spec: clustersv1alpha1.ClusterSpec{
			DisplayName: displayName,
			Mode:        clustersv1alpha1.ClusterModeAgent,
			Labels:      map[string]string{"tier": tier, "region": region},
		},
		Status: clustersv1alpha1.ClusterStatus{
			Phase:               clustersv1alpha1.ClusterPhaseHealthy,
			Version:             version,
			LastHealthCheckTime: ptr.To(metav1.NewTime(now)),
			Inventory: &clustersv1alpha1.ClusterInventory{
				NodeCount:       nodes,
				ReadyNodeCount:  nodes,
				PodCount:        pods,
				RunningPodCount: pods,
				NamespaceCount:  namespaces,
				Regions:         []string{region},
				Zones:           zones,
				KubeletVersions: []string{version},
			},
			Provider: &clustersv1alpha1.ClusterProviderStatus{
				Type:       providerType,
				State:      "OK",
				ClusterID:  clusterID,
				Region:     region,
				ObservedAt: ptr.To(metav1.NewTime(now)),
			},
		},
	}
}

func seedObservabilityProviders(ctx context.Context, c client.Client, telemetryURL string, now time.Time) error {
	providers := []struct {
		name, typ string
	}{
		{"prometheus-prod", "prometheus"},
		{"loki-prod", "loki"},
		{"tempo-prod", "tempo"},
		{"pyroscope-prod", "pyroscope"},
	}
	for _, pr := range providers {
		cfgBytes, err := json.Marshal(map[string]string{"endpoint": telemetryURL})
		if err != nil {
			return fmt.Errorf("marshal provider config %s: %w", pr.name, err)
		}
		obj := &observabilityv1alpha1.ObservabilityProvider{
			ObjectMeta: metav1.ObjectMeta{
				Name:      pr.name,
				Namespace: "observability",
				Labels:    map[string]string{"app.paprika.io/managed-by": "paprika"},
			},
			Spec: observabilityv1alpha1.ObservabilityProviderSpec{
				Type:   pr.typ,
				Config: runtime.RawExtension{Raw: cfgBytes},
			},
			Status: observabilityv1alpha1.ObservabilityProviderStatus{
				State:              "OK",
				Reason:             "Connected to local mock observability backend",
				ObservedGeneration: 1,
				Conditions: []metav1.Condition{
					{
						Type:               "Ready",
						Status:             metav1.ConditionTrue,
						Reason:             "Reachable",
						Message:            "Provider health probe succeeded",
						LastTransitionTime: metav1.NewTime(now),
					},
				},
			},
		}
		if err := createAndUpdateStatus(ctx, c, obj); err != nil {
			return err
		}
	}
	return nil
}

func seedPipelinesAndAppSets(ctx context.Context, c client.Client, now time.Time) error {
	p1 := &pipelinesv1alpha1.Pipeline{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "checkout-release-pipeline",
			Namespace: "commerce",
			Labels:    map[string]string{"paprika.io/project": "commerce", "app.paprika.io/name": "checkout-api"},
		},
		Spec: pipelinesv1alpha1.PipelineSpec{
			MaxParallel: 2,
			Sources:     []pipelinesv1alpha1.Source{{Type: "git", URL: "https://github.com/acme-commerce/commerce-platform.git"}},
			Steps: []pipelinesv1alpha1.PipelineStep{
				{Name: "build", Image: "golang:1.24", Script: "go build -o bin/checkout ./cmd/checkout"},
				{Name: "unit-tests", Depends: []string{"build"}, Image: "golang:1.24", Script: "go test -race ./..."},
				{Name: "security-scan", Depends: []string{"build"}, Image: "aquasec/trivy:0.58", Script: "trivy fs --exit-code 1 ."},
				{Name: "deploy-canary", Depends: []string{"unit-tests", "security-scan"}, Image: "ghcr.io/paprikacd/paprika:v1.0.0", Script: "paprika rollouts promote checkout-api-rollout -n commerce"},
			},
		},
		Status: pipelinesv1alpha1.PipelineStatus{
			ObservedGeneration: 1,
			Phase:              pipelinesv1alpha1.PipelineSucceeded,
			LastExecutionID:    "run-20261216-01",
			LastExecutionTime:  ptr.To(metav1.NewTime(now.Add(-18 * time.Minute))),
			StepStatuses: []pipelinesv1alpha1.StepStatus{
				{Name: "build", Phase: pipelinesv1alpha1.StepSucceeded, StartedAt: ptr.To(metav1.NewTime(now.Add(-22 * time.Minute))), CompletedAt: ptr.To(metav1.NewTime(now.Add(-20 * time.Minute)))},
				{Name: "unit-tests", Phase: pipelinesv1alpha1.StepSucceeded, StartedAt: ptr.To(metav1.NewTime(now.Add(-20 * time.Minute))), CompletedAt: ptr.To(metav1.NewTime(now.Add(-19 * time.Minute)))},
				{Name: "security-scan", Phase: pipelinesv1alpha1.StepSucceeded, StartedAt: ptr.To(metav1.NewTime(now.Add(-20 * time.Minute))), CompletedAt: ptr.To(metav1.NewTime(now.Add(-19 * time.Minute)))},
				{Name: "deploy-canary", Phase: pipelinesv1alpha1.StepSucceeded, StartedAt: ptr.To(metav1.NewTime(now.Add(-19 * time.Minute))), CompletedAt: ptr.To(metav1.NewTime(now.Add(-18 * time.Minute)))},
			},
			ArtifactRefs: []pipelinesv1alpha1.PipelineArtifactRef{
				{
					Name:              "checkout-api-image",
					Kind:              "oci",
					Reference:         "ghcr.io/acme/checkout-api:v2.15.0-rc2",
					ResolvedReference: "ghcr.io/acme/checkout-api@sha256:9f84c2a1b4d8e7f1234567890abcdef1234567890abcdef1234567890abcdef1",
					Digest:            "sha256:9f84c2a1b4d8e7f1234567890abcdef1234567890abcdef1234567890abcdef1",
					Phase:             pipelinesv1alpha1.PipelineArtifactPhaseReady,
					ProducingStep:     "build",
					CreatedAt:         now.Add(-20 * time.Minute).Unix(),
				},
			},
		},
	}
	if err := createAndUpdateStatus(ctx, c, p1); err != nil {
		return err
	}

	p2 := &pipelinesv1alpha1.Pipeline{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "ledger-verify-pipeline",
			Namespace: "payments",
			Labels:    map[string]string{"paprika.io/project": "payments", "app.paprika.io/name": "payments-ledger"},
		},
		Spec: pipelinesv1alpha1.PipelineSpec{
			MaxParallel: 2,
			Sources:     []pipelinesv1alpha1.Source{{Type: "git", URL: "https://github.com/acme-commerce/payments-core.git"}},
			Steps: []pipelinesv1alpha1.PipelineStep{
				{Name: "schema-check", Image: "golang:1.24", Script: "sqlc verify"},
				{Name: "reconciliation-suite", Depends: []string{"schema-check"}, Image: "golang:1.24", Script: "go test ./internal/ledger/..."},
				{Name: "bluegreen-preview", Depends: []string{"reconciliation-suite"}, Image: "ghcr.io/paprikacd/paprika:v1.0.0", Script: "paprika rollouts get payments-ledger-rollout -n payments"},
			},
		},
		Status: pipelinesv1alpha1.PipelineStatus{
			ObservedGeneration: 1,
			Phase:              pipelinesv1alpha1.PipelineSucceeded,
			LastExecutionID:    "run-20261216-02",
			LastExecutionTime:  ptr.To(metav1.NewTime(now.Add(-9 * time.Minute))),
			StepStatuses: []pipelinesv1alpha1.StepStatus{
				{Name: "schema-check", Phase: pipelinesv1alpha1.StepSucceeded, StartedAt: ptr.To(metav1.NewTime(now.Add(-12 * time.Minute))), CompletedAt: ptr.To(metav1.NewTime(now.Add(-11 * time.Minute)))},
				{Name: "reconciliation-suite", Phase: pipelinesv1alpha1.StepSucceeded, StartedAt: ptr.To(metav1.NewTime(now.Add(-11 * time.Minute))), CompletedAt: ptr.To(metav1.NewTime(now.Add(-10 * time.Minute)))},
				{Name: "bluegreen-preview", Phase: pipelinesv1alpha1.StepSucceeded, StartedAt: ptr.To(metav1.NewTime(now.Add(-10 * time.Minute))), CompletedAt: ptr.To(metav1.NewTime(now.Add(-9 * time.Minute)))},
			},
		},
	}
	if err := createAndUpdateStatus(ctx, c, p2); err != nil {
		return err
	}

	return seedNamespaceNotifications(ctx, c, now)
}

func seedNamespaceNotifications(ctx context.Context, c client.Client, now time.Time) error {
	configs := []*pipelinesv1alpha1.NotificationConfig{
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "commerce-oncall-alerts",
				Namespace: "commerce",
				Labels:    map[string]string{"paprika.io/project": "commerce", "app.paprika.io/name": "checkout-api"},
			},
			Spec: pipelinesv1alpha1.NotificationConfigSpec{
				Triggers: []pipelinesv1alpha1.NotificationTrigger{
					{ResourceType: "application", Phase: "Degraded"},
					{ResourceType: "release", Phase: "Failed"},
				},
				Destinations: []pipelinesv1alpha1.NotificationDestination{
					{Name: "slack-commerce-oncall", SlackWebhookURL: "http://127.0.0.1:0/mock-slack"},
					{Name: "pagerduty-checkout-sev1", WebhookURL: "http://127.0.0.1:0/mock-pagerduty"},
					{Name: "commerce-sre-email", Email: "commerce-oncall@acme.internal"},
				},
			},
			Status: pipelinesv1alpha1.NotificationConfigStatus{
				Deliveries: []pipelinesv1alpha1.NotificationDelivery{
					{DestinationName: "pagerduty-checkout-sev1", Phase: "Degraded", SentAt: ptr.To(metav1.NewTime(now.Add(-4 * time.Minute))), Success: true},
					{DestinationName: "slack-commerce-oncall", Phase: "Degraded", SentAt: ptr.To(metav1.NewTime(now.Add(-4 * time.Minute))), Success: true},
					{DestinationName: "commerce-sre-email", Phase: "Degraded", SentAt: ptr.To(metav1.NewTime(now.Add(-8 * time.Minute))), Success: true},
				},
			},
		},
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "payments-ledger-alerts",
				Namespace: "payments",
				Labels:    map[string]string{"paprika.io/project": "payments", "app.paprika.io/name": "payments-ledger"},
			},
			Spec: pipelinesv1alpha1.NotificationConfigSpec{
				Triggers: []pipelinesv1alpha1.NotificationTrigger{
					{ResourceType: "application", Phase: "Degraded"},
					{ResourceType: "release", Phase: "Complete"},
				},
				Destinations: []pipelinesv1alpha1.NotificationDestination{
					{Name: "slack-payments-core", SlackWebhookURL: "http://127.0.0.1:0/mock-slack"},
					{Name: "payments-audit-webhook", WebhookURL: "http://127.0.0.1:0/mock-audit"},
				},
			},
			Status: pipelinesv1alpha1.NotificationConfigStatus{
				Deliveries: []pipelinesv1alpha1.NotificationDelivery{
					{DestinationName: "slack-payments-core", Phase: "Complete", SentAt: ptr.To(metav1.NewTime(now.Add(-9 * time.Minute))), Success: true},
				},
			},
		},
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "search-tier-alerts",
				Namespace: "search",
				Labels:    map[string]string{"paprika.io/project": "search", "app.paprika.io/name": "search-indexer"},
			},
			Spec: pipelinesv1alpha1.NotificationConfigSpec{
				Triggers: []pipelinesv1alpha1.NotificationTrigger{
					{ResourceType: "application", Phase: "Canarying"},
					{ResourceType: "application", Phase: "Degraded"},
				},
				Destinations: []pipelinesv1alpha1.NotificationDestination{
					{Name: "slack-search-ops", SlackWebhookURL: "http://127.0.0.1:0/mock-slack"},
				},
			},
			Status: pipelinesv1alpha1.NotificationConfigStatus{
				Deliveries: []pipelinesv1alpha1.NotificationDelivery{
					{DestinationName: "slack-search-ops", Phase: "Canarying", SentAt: ptr.To(metav1.NewTime(now.Add(-6 * time.Minute))), Success: true},
				},
			},
		},
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "platform-edge-alerts",
				Namespace: "platform",
				Labels:    map[string]string{"paprika.io/project": "platform", "app.paprika.io/name": "edge-gateway"},
			},
			Spec: pipelinesv1alpha1.NotificationConfigSpec{
				Triggers: []pipelinesv1alpha1.NotificationTrigger{
					{ResourceType: "application", Phase: "Degraded"},
				},
				Destinations: []pipelinesv1alpha1.NotificationDestination{
					{Name: "slack-platform-edge", SlackWebhookURL: "http://127.0.0.1:0/mock-slack"},
				},
			},
			Status: pipelinesv1alpha1.NotificationConfigStatus{
				Deliveries: []pipelinesv1alpha1.NotificationDelivery{
					{DestinationName: "slack-platform-edge", Phase: "Complete", SentAt: ptr.To(metav1.NewTime(now.Add(-42 * time.Minute))), Success: true},
				},
			},
		},
	}
	for _, cfg := range configs {
		if err := createAndUpdateStatus(ctx, c, cfg); err != nil {
			return err
		}
	}
	return nil
}

func seedCasebooksAndWorkflows(ctx context.Context, c client.Client, now time.Time) error {
	if err := seedInvestigationCasebook(ctx, c, now); err != nil {
		return err
	}
	if err := seedSearchInvestigationCasebook(ctx, c, now); err != nil {
		return err
	}
	return seedWorkflowRun(ctx, c, now)
}

// casebookConfigMapName is the name the API server reads a casebook back by.
func casebookConfigMapName(appName, caseID string) string {
	sum := sha256.Sum256([]byte(appName + "/" + caseID))
	return "paprika-casebook-" + hex.EncodeToString(sum[:8])
}

func seedSearchInvestigationCasebook(ctx context.Context, c client.Client, now time.Time) error {
	cb, err := investigator.BuildCasebookRecord(&investigator.CasebookBuildInput{
		Namespace:          "search",
		Application:        "search-indexer",
		Project:            "search",
		Title:              "Search Indexer Shard-2 Rebalance Latency Elevation",
		Narrative:          "Canary rollout v1.12.0 triggered shard-2 index compaction lock contention, raising p99 latency to 142ms (>120ms warning alert) while error rate stayed healthy at 0.35%.",
		Actor:              "local-operator",
		CapturedAt:         now.Add(-6 * time.Minute),
		WindowStart:        now.Add(-25 * time.Minute),
		WindowEndExclusive: now.Add(-4 * time.Minute),
		SchematicNodes:     []string{"edge-gateway", "search-indexer", "shard-2"},
		SelectedEvidenceID: "ev-search-alert",
		Manifest: investigator.CasebookSignalManifest{
			MetricObservations: 12, MetricTimestamps: 12, MetricSeries: 1, MetricCohorts: 1,
			MetricsState: investigator.CasebookSignalCaptured, TraceCount: 2, TracesState: investigator.CasebookSignalCaptured,
			LogCount: 6, LogsState: investigator.CasebookSignalCaptured, FindingCount: 1,
		},
		Items: []investigator.CasebookEvidenceItem{
			{
				EvidenceID: "ev-search-alert", Kind: investigator.CasebookEvidenceFinding,
				SourceQueryIdentity: "insights-alert-evaluator/search-shard-latency", Provider: "insights-alert-evaluator", DocumentRef: "search-indexer-overview",
				Summary:     "Warning alert 'Search Indexer Shard Latency Elevated' firing (142ms > 120ms threshold)",
				WindowStart: now.Add(-18 * time.Minute), WindowEndExclusive: now.Add(-4 * time.Minute), CapturedAt: now.Add(-6 * time.Minute),
				Points: []investigator.CasebookObservationPoint{{
					OccurredAt: now.Add(-6 * time.Minute), CollectorObservedAt: now.Add(-6 * time.Minute), PaprikaReceivedAt: now.Add(-6 * time.Minute),
					Value: 142, HasValue: true, Label: "firing",
				}},
			},
		},
		Notes: []investigator.CasebookNote{{
			NoteID: "note-search-1", Kind: investigator.CasebookNoteNextAction, Author: "local-operator", LinkedEvidenceID: "ev-search-alert",
			Body:      "Monitor search-indexer-2 shard readiness; promote rollout to 100% once compaction finishes and latency returns under 100ms.",
			CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now.Add(-5 * time.Minute),
		}},
	})
	if err != nil {
		return fmt.Errorf("build search casebook record: %w", err)
	}
	cbRaw, err := json.Marshal(cb)
	if err != nil {
		return fmt.Errorf("marshal search casebook: %w", err)
	}
	cbCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:        casebookConfigMapName("search-indexer", cb.CaseID),
			Namespace:   "search",
			Labels:      map[string]string{"paprika.io/kind": "investigation-casebook", "app.paprika.io/name": "search-indexer", "paprika.io/project": "search"},
			Annotations: map[string]string{"paprika.io/casebook-id": cb.CaseID},
		},
		Data: map[string]string{"casebook.json": string(cbRaw)},
	}
	if createErr := c.Create(ctx, cbCM); createErr != nil {
		return fmt.Errorf("create search casebook ConfigMap: %w", createErr)
	}
	return nil
}

func seedInvestigationCasebook(ctx context.Context, c client.Client, now time.Time) error {
	cb, err := investigator.BuildCasebookRecord(&investigator.CasebookBuildInput{
		Namespace:          "commerce",
		Application:        "checkout-api",
		Project:            "commerce",
		Title:              "Checkout API Canary v2.15.0-rc2 5xx & DB Pool Exhaustion",
		Narrative:          "Canary rollout checkout-api-rollout shifted 25% traffic to v2.15.0-rc2, causing pgxpool exhaustion (12.4% 5xx, 640ms p99) and firing Checkout API High 5xx Error Rate.",
		Actor:              "local-operator",
		CapturedAt:         now.Add(-4 * time.Minute),
		WindowStart:        now.Add(-20 * time.Minute),
		WindowEndExclusive: now.Add(-3 * time.Minute),
		SchematicNodes:     []string{"edge-gateway", "checkout-api", "postgres-primary"},
		SelectedEvidenceID: "ev-alert-firing",
		Manifest: investigator.CasebookSignalManifest{
			MetricObservations: 18, MetricTimestamps: 18, MetricSeries: 2, MetricCohorts: 2,
			MetricsState: investigator.CasebookSignalCaptured, TraceCount: 3, TracesState: investigator.CasebookSignalCaptured,
			LogCount: 12, LogsState: investigator.CasebookSignalCaptured, FindingCount: 2,
		},
		Items: seededCasebookEvidence(now),
		Notes: []investigator.CasebookNote{
			{
				NoteID: "note-1", Kind: investigator.CasebookNoteCandidateExplanation, Author: "local-operator", LinkedEvidenceID: "ev-log-pool",
				Body:      "v2.15.0-rc2 opened an unclosed transaction in ValidateCart() under retry bursts, exhausting the 20-connection Postgres pool on canary replicas.",
				CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now.Add(-5 * time.Minute),
			},
			{
				NoteID: "note-2", Kind: investigator.CasebookNoteNextAction, Author: "local-operator", LinkedEvidenceID: "ev-alert-firing",
				Body:      "Abort rollout checkout-api-rollout to drain 25% canary weight back to v2.14.3, verify 5xx drops below 0.5% on Checkout API Overview dashboard.",
				CreatedAt: now.Add(-4 * time.Minute), UpdatedAt: now.Add(-4 * time.Minute),
			},
		},
	})
	if err != nil {
		return fmt.Errorf("build casebook record: %w", err)
	}
	cbRaw, err := json.Marshal(cb)
	if err != nil {
		return fmt.Errorf("marshal casebook: %w", err)
	}
	cbCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      casebookConfigMapName("checkout-api", cb.CaseID),
			Namespace: "commerce",
			Labels: map[string]string{
				"paprika.io/kind":     "investigation-casebook",
				"app.paprika.io/name": "checkout-api",
				"paprika.io/project":  "commerce",
			},
			Annotations: map[string]string{"paprika.io/casebook-id": cb.CaseID},
		},
		Data: map[string]string{"casebook.json": string(cbRaw)},
	}
	if createErr := c.Create(ctx, cbCM); createErr != nil {
		return fmt.Errorf("create casebook ConfigMap: %w", createErr)
	}
	return nil
}

func seededCasebookEvidence(now time.Time) []investigator.CasebookEvidenceItem {
	return []investigator.CasebookEvidenceItem{
		{
			EvidenceID: "ev-deploy-canary", Kind: investigator.CasebookEvidenceEvent,
			SourceQueryIdentity: "rollout-controller/checkout-api-rollout", Provider: "paprika-rollout-controller", Revision: "v2.15.0-rc2",
			Summary:     "Canary rollout checkout-api-rollout shifted 25% traffic to v2.15.0-rc2 (RS checkout-api-canary-6d9a2e1f8)",
			WindowStart: now.Add(-15 * time.Minute), WindowEndExclusive: now.Add(-11 * time.Minute), CapturedAt: now.Add(-12 * time.Minute),
			Points: []investigator.CasebookObservationPoint{{
				OccurredAt: now.Add(-12 * time.Minute), CollectorObservedAt: now.Add(-12 * time.Minute), PaprikaReceivedAt: now.Add(-12 * time.Minute),
				Label: "canary_weight=25%", Value: 25, HasValue: true,
			}},
		},
		{
			EvidenceID: "ev-metric-5xx", Kind: investigator.CasebookEvidenceMetric,
			SourceQueryIdentity: "prometheus-local/http_5xx_ratio", Provider: "prometheus-local", Units: "%",
			Summary:     "checkout-api HTTP 5xx ratio spiked from 0.18% baseline to 12.4% on canary pods",
			WindowStart: now.Add(-15 * time.Minute), WindowEndExclusive: now.Add(-5 * time.Minute), CapturedAt: now.Add(-9 * time.Minute),
			ObservationCount: 2, TimestampCount: 2, SeriesCount: 1,
			Points: []investigator.CasebookObservationPoint{
				{OccurredAt: now.Add(-14 * time.Minute), CollectorObservedAt: now.Add(-14 * time.Minute), PaprikaReceivedAt: now.Add(-14 * time.Minute), Series: "checkout-api", Cohort: "stable", Value: 0.18, HasValue: true},
				{OccurredAt: now.Add(-9 * time.Minute), CollectorObservedAt: now.Add(-9 * time.Minute), PaprikaReceivedAt: now.Add(-9 * time.Minute), Series: "checkout-api", Cohort: "canary", Value: 12.4, HasValue: true},
			},
		},
		{
			EvidenceID: "ev-log-pool", Kind: investigator.CasebookEvidenceLog,
			SourceQueryIdentity: "loki-prod/{service=\"checkout-api\"}", Provider: "loki-prod",
			Summary:     `ERROR checkout-api-canary-6d9a2e1f8-z8q1: pgxpool acquire timeout after 500ms (max_conns=20, active=20, waiting=48)`,
			WindowStart: now.Add(-10 * time.Minute), WindowEndExclusive: now.Add(-6 * time.Minute), CapturedAt: now.Add(-8 * time.Minute),
			Points: []investigator.CasebookObservationPoint{{
				OccurredAt: now.Add(-8 * time.Minute), CollectorObservedAt: now.Add(-8 * time.Minute), PaprikaReceivedAt: now.Add(-8 * time.Minute), Label: "pgxpool_timeout",
			}},
		},
		{
			EvidenceID: "ev-alert-firing", Kind: investigator.CasebookEvidenceFinding,
			SourceQueryIdentity: "insights-alert-evaluator/checkout-high-5xx", Provider: "insights-alert-evaluator", DocumentRef: "checkout-api-overview",
			Summary:     "Alert rule 'Checkout API High 5xx Error Rate' transitioned normal -> firing (12.4% > 2.0%) and emitted dashboard chart event",
			WindowStart: now.Add(-10 * time.Minute), WindowEndExclusive: now.Add(-5 * time.Minute), CapturedAt: now.Add(-7 * time.Minute),
			Points: []investigator.CasebookObservationPoint{{
				OccurredAt: now.Add(-7 * time.Minute), CollectorObservedAt: now.Add(-7 * time.Minute), PaprikaReceivedAt: now.Add(-7 * time.Minute),
				Value: 12.4, HasValue: true, Label: "firing",
			}},
		},
	}
}

func seedWorkflowRun(ctx context.Context, c client.Client, now time.Time) error {
	runStore, err := workflows.OpenRunStore(workflows.RunStoreOptions{Now: func() time.Time { return now.Add(-2 * time.Minute) }})
	if err != nil {
		return fmt.Errorf("open seed workflow store: %w", err)
	}
	res, err := runStore.SubmitTrigger(&workflows.SubmitTriggerRequest{
		Namespace:   "commerce",
		Project:     "commerce",
		Application: "checkout-api",
		PinnedWorkflow: workflows.PinnedWorkflowVersion{
			WorkflowID: "wf-checkout-canary-triage",
			Version:    1,
			Digest:     "sha256:local-sim-wf-v1",
		},
		Trigger: workflows.TriggerDelivery{
			SourceEventID: "alert-checkout-high-5xx-01",
			TriggerID:     "insights-alert-hook",
			Actor:         "insights-alert-evaluator",
			ReceivedAt:    now.Add(-2 * time.Minute),
		},
		Steps: []workflows.WorkflowStepDef{
			{Name: "inspect-checkout-health", Kind: "action", ActionID: "read.application.status"},
			{Name: "abort-degraded-canary", Kind: "action", ActionID: "rollout.abort", DependsOn: []string{"inspect-checkout-health"}, RequiresApproval: true, HasExternalSide: true},
		},
	})
	if err != nil {
		return fmt.Errorf("submit seed workflow run: %w", err)
	}
	runRaw, err := json.Marshal(res.Run)
	if err != nil {
		return fmt.Errorf("marshal workflow run: %w", err)
	}
	runCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:        workflows.RunConfigMapName(res.Run.RunID),
			Namespace:   "commerce",
			Labels:      map[string]string{"paprika.io/kind": "workflow-run", "paprika.io/project": "commerce"},
			Annotations: map[string]string{"paprika.io/run-id": res.Run.RunID},
		},
		Data: map[string]string{"run.json": string(runRaw)},
	}
	if createErr := c.Create(ctx, runCM); createErr != nil {
		return fmt.Errorf("create workflow run ConfigMap: %w", createErr)
	}
	return nil
}

func seedExecutionJournal(jStore *journal.Store, now time.Time) {
	if jStore == nil {
		return
	}
	records := []journal.EventRecord{
		{
			EventID: "jrn-checkout-01", Namespace: "commerce", Application: "checkout-api", Project: "commerce",
			ReleaseName: "checkout-api-rel-current", Category: journal.CategoryRolloutGate,
			Operation: "canary_step", Title: "Canary step 1: 10% weight applied",
			Status: journal.StatusPassed, Actor: "paprika-rollout-controller",
			Detail:     "Shifted 10% traffic to checkout-api-canary-6d9a2e1f8 (v2.15.0-rc2)",
			OccurredAt: now.Add(-15 * time.Minute), RecordedAt: now.Add(-15 * time.Minute),
		},
		{
			EventID: "jrn-checkout-02", Namespace: "commerce", Application: "checkout-api", Project: "commerce",
			ReleaseName: "checkout-api-rel-current", Category: journal.CategoryRolloutGate,
			Operation: "canary_step", Title: "Canary step 2: 25% weight applied",
			Status: journal.StatusStarted, Actor: "paprika-rollout-controller",
			Detail:     "Shifted 25% traffic to checkout-api-canary-6d9a2e1f8; waiting on AnalysisRun checkout-api-canary-check",
			OccurredAt: now.Add(-12 * time.Minute), RecordedAt: now.Add(-12 * time.Minute),
		},
		{
			EventID: "jrn-checkout-03", Namespace: "commerce", Application: "checkout-api", Project: "commerce",
			ReleaseName: "checkout-api-rel-current", Category: journal.CategoryVerification,
			Operation: "analysis_failed", Title: "Canary analysis gate blocked promotion",
			Status: journal.StatusFailed, Actor: "analysis-controller",
			Detail:     "error_rate=12.4% exceeded threshold 2.0%; p99_latency=640ms exceeded 250ms. Rollout paused pending operator abort or remediation.",
			OccurredAt: now.Add(-8 * time.Minute), RecordedAt: now.Add(-8 * time.Minute),
		},
		{
			EventID: "jrn-payments-01", Namespace: "payments", Application: "payments-ledger", Project: "payments",
			ReleaseName: "payments-ledger-rel-current", Category: journal.CategoryRolloutGate,
			Operation: "bluegreen_preview", Title: "Blue-Green preview v4.9.0 verified healthy",
			Status: journal.StatusPassed, Actor: "paprika-rollout-controller",
			Detail:     "Preview service payments-ledger-preview passed pre-promotion analysis (0.14% errors, 54ms p99). Ready to promote.",
			OccurredAt: now.Add(-10 * time.Minute), RecordedAt: now.Add(-10 * time.Minute),
		},
		{
			EventID: "jrn-edge-01", Namespace: "platform", Application: "edge-gateway", Project: "platform",
			ReleaseName: "edge-gateway-rel-current", Category: journal.CategoryRolloutGate,
			Operation: "rollout_complete", Title: "Canary rollout v3.4.0 completed at 100%",
			Status: journal.StatusPassed, Actor: "paprika-rollout-controller",
			Detail:     "All 4 canary steps passed with 0.22% error rate and 28ms p99 latency.",
			OccurredAt: now.Add(-42 * time.Minute), RecordedAt: now.Add(-42 * time.Minute),
		},
	}
	for i := range records {
		if _, err := jStore.Record(&records[i]); err != nil {
			slog.Warn("seed execution journal record failed", "eventId", records[i].EventID, "error", err)
		}
	}
}
