package main

import (
	"fmt"
	"sync"
	"time"
)

// AppTelemetryProfile controls the live simulated metrics, logs, traces, and
// health probe responses for one application. Mutations from scenarios or
// rollout transitions update this profile atomically so every signal layer
// (K8s Health/Events, Pod Logs, Prometheus, Loki, Tempo, Pyroscope, Alerts)
// stays tightly correlated.
type AppTelemetryProfile struct {
	Namespace      string  `json:"namespace"`
	Name           string  `json:"name"`
	Project        string  `json:"project"`
	DashboardID    string  `json:"dashboardId"`
	BaseRPS        float64 `json:"baseRps"`
	ErrorRatePct   float64 `json:"errorRatePct"`
	P99LatencyMs   float64 `json:"p99LatencyMs"`
	CPUCores       float64 `json:"cpuCores"`
	MemoryMiB      float64 `json:"memoryMiB"`
	PodRestarts    int     `json:"podRestarts"`
	CanaryWeight   int     `json:"canaryWeight"`
	CanaryImage    string  `json:"canaryImage,omitempty"`
	StableImage    string  `json:"stableImage"`
	Healthy        bool    `json:"healthy"`
	DegradedReason string  `json:"degradedReason,omitempty"`
	IncidentCode   string  `json:"incidentCode,omitempty"`
	AutoAdvance    bool    `json:"autoAdvance"`
	CanaryFailing  bool    `json:"canaryFailing"`
	LastUpdatedAt  string  `json:"lastUpdatedAt"`
}

// WebhookDelivery records one HMAC-signed alert webhook received by our local
// webhook sink from the real Insights alert evaluator.
type WebhookDelivery struct {
	ReceivedAt string `json:"receivedAt"`
	DeliveryID string `json:"deliveryId"`
	Event      string `json:"event"`
	RuleName   string `json:"ruleName"`
	State      string `json:"state"`
	Severity   string `json:"severity"`
	Value      string `json:"value,omitempty"`
	Signature  string `json:"signaturePresent"`
}

// SimState holds the live shared state across the K8s simulator, Pod-Log
// streaming proxy, mock Prometheus/Loki/Tempo/Pyroscope backend, and Local Lab
// control drawer.
type SimState struct {
	mu             sync.RWMutex
	activeScenario string
	kubeconfigPath string
	listenURL      string
	apps           map[string]*AppTelemetryProfile
	webhooks       []WebhookDelivery
	bootedAt       time.Time
}

func appKey(namespace, name string) string {
	return namespace + "/" + name
}

func newInitialSimState(listenURL, kubeconfigPath string) *SimState {
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)
	return &SimState{
		activeScenario: "canary-bad-release",
		kubeconfigPath: kubeconfigPath,
		listenURL:      listenURL,
		bootedAt:       now,
		apps:           initialAppTelemetryProfiles(ts),
	}
}

func initialAppTelemetryProfiles(ts string) map[string]*AppTelemetryProfile {
	profiles := []*AppTelemetryProfile{
		{
			Namespace: "commerce", Name: "checkout-api", Project: "commerce", DashboardID: "checkout-api-overview",
			BaseRPS: 420, ErrorRatePct: 12.4, P99LatencyMs: 640, CPUCores: 1.85, MemoryMiB: 1480, PodRestarts: 4,
			CanaryWeight: 25, StableImage: "ghcr.io/acme/checkout-api:v2.14.3", CanaryImage: "ghcr.io/acme/checkout-api:v2.15.0-rc2",
			Healthy: false, DegradedReason: "Canary v2.15.0-rc2 returning HTTP 503 on /api/v2/checkout due to postgres connection pool exhaustion",
			IncidentCode: "CANARY_5XX_SPIKE", CanaryFailing: true, LastUpdatedAt: ts,
		},
		{
			Namespace: "payments", Name: "payments-ledger", Project: "payments", DashboardID: "payments-ledger-overview",
			BaseRPS: 210, ErrorRatePct: 0.14, P99LatencyMs: 54, CPUCores: 0.92, MemoryMiB: 920,
			StableImage: "ghcr.io/acme/payments-ledger:v4.8.1", CanaryImage: "ghcr.io/acme/payments-ledger:v4.9.0",
			Healthy: true, LastUpdatedAt: ts,
		},
		{
			Namespace: "platform", Name: "edge-gateway", Project: "platform", DashboardID: "platform-edge-gateway",
			BaseRPS: 1650, ErrorRatePct: 0.22, P99LatencyMs: 28, CPUCores: 2.10, MemoryMiB: 780, CanaryWeight: 100,
			StableImage: "ghcr.io/acme/edge-gateway:v3.4.0", Healthy: true, LastUpdatedAt: ts,
		},
		{
			Namespace: "search", Name: "search-indexer", Project: "search", DashboardID: "search-indexer-overview",
			BaseRPS: 135, ErrorRatePct: 0.35, P99LatencyMs: 142, CPUCores: 1.45, MemoryMiB: 2048, CanaryWeight: 50,
			StableImage: "ghcr.io/acme/search-indexer:v1.11.2", CanaryImage: "ghcr.io/acme/search-indexer:v1.12.0",
			Healthy: true, LastUpdatedAt: ts,
		},
		{
			Namespace: "commerce", Name: "cart-service", Project: "commerce", DashboardID: "cart-service-overview",
			BaseRPS: 310, ErrorRatePct: 0.18, P99LatencyMs: 38, CPUCores: 0.64, MemoryMiB: 512,
			StableImage: "ghcr.io/acme/cart-service:v2.6.0", Healthy: true, LastUpdatedAt: ts,
		},
		{
			Namespace: "commerce", Name: "inventory-worker", Project: "commerce", DashboardID: "inventory-worker-overview",
			BaseRPS: 95, ErrorRatePct: 0.08, P99LatencyMs: 62, CPUCores: 0.48, MemoryMiB: 420,
			StableImage: "ghcr.io/acme/inventory-worker:v1.9.4", Healthy: true, LastUpdatedAt: ts,
		},
		{
			Namespace: "platform", Name: "paprika-control-plane", Project: "platform", DashboardID: "fleet-golden-signals",
			BaseRPS: 48, ErrorRatePct: 0.02, P99LatencyMs: 22, CPUCores: 0.35, MemoryMiB: 310,
			StableImage: "ghcr.io/paprikacd/paprika:v1.0.0-rc1", Healthy: true, LastUpdatedAt: ts,
		},
	}
	out := make(map[string]*AppTelemetryProfile, len(profiles))
	for _, p := range profiles {
		out[appKey(p.Namespace, p.Name)] = p
	}
	return out
}

func (s *SimState) GetApp(namespace, name string) (AppTelemetryProfile, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.apps[appKey(namespace, name)]
	if !ok {
		return AppTelemetryProfile{}, false
	}
	return *p, true
}

func (s *SimState) FindAppByName(name string) (AppTelemetryProfile, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.apps {
		if p.Name == name {
			return *p, true
		}
	}
	return AppTelemetryProfile{}, false
}

func (s *SimState) AllApps() []AppTelemetryProfile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]AppTelemetryProfile, 0, len(s.apps))
	for _, p := range s.apps {
		out = append(out, *p)
	}
	return out
}

func (s *SimState) UpdateApp(namespace, name string, mutate func(p *AppTelemetryProfile)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.apps[appKey(namespace, name)]
	if !ok {
		return false
	}
	mutate(p)
	p.LastUpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return true
}

func (s *SimState) SetScenario(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.activeScenario = name
}

func (s *SimState) ActiveScenario() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.activeScenario
}

func (s *SimState) RecordWebhook(delivery *WebhookDelivery) {
	if delivery == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.webhooks = append([]WebhookDelivery{*delivery}, s.webhooks...)
	if len(s.webhooks) > 30 {
		s.webhooks = s.webhooks[:30]
	}
}

func (s *SimState) RecentWebhooks() []WebhookDelivery {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]WebhookDelivery, len(s.webhooks))
	copy(out, s.webhooks)
	return out
}

func (s *SimState) Snapshot() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	apps := make([]AppTelemetryProfile, 0, len(s.apps))
	for _, p := range s.apps {
		apps = append(apps, *p)
	}
	webhooks := make([]WebhookDelivery, len(s.webhooks))
	copy(webhooks, s.webhooks)
	return map[string]any{
		"activeScenario": s.activeScenario,
		"kubeconfigPath": s.kubeconfigPath,
		"listenUrl":      s.listenURL,
		"uptimeSeconds":  int64(time.Since(s.bootedAt).Seconds()),
		"apps":           apps,
		"webhooks":       webhooks,
		"kubectlExample": fmt.Sprintf("kubectl --kubeconfig %s get applications,rollouts,pods,events -A", s.kubeconfigPath),
	}
}
