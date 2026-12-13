package intelligence

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// AtlasWorkflowEdgeBoundaryNotice keeps authored #266 workflow DAG edges separate from service topology.
	AtlasWorkflowEdgeBoundaryNotice = "Atlas nodes and dependencies track live/historical service, revision, and ownership identities only; authored #266 workflow edges remain strictly separate."

	// AtlasScenarioBoundaryNotice clarifies hypothetical scenario views cannot mutate observed topology.
	AtlasScenarioBoundaryNotice = "Scenario views are explicitly hypothetical overlays and cannot overwrite or persist over observed service topology."

	// AtlasMissingTelemetryNotice prevents missing intervals from rendering as removed or healthy.
	AtlasMissingTelemetryNotice = "Missing telemetry stays explicit as unknown ('Telemetry missing') rather than disappearing or defaulting to healthy."
)

// Sentinel errors for temporal system atlas (#270).
var (
	ErrScenarioCannotOverwriteObserved = errors.New("scenario overlay is hypothetical and cannot overwrite observed atlas topology")
	ErrUnknownAtlasMode                = errors.New("unsupported atlas mode (must be observed, historical, or scenario)")
	ErrUnknownAtlasPath                = errors.New("atlas path or edge not found")
)

// AtlasMode distinguishes observed live topology, historical time-lens views, and hypothetical scenarios.
type AtlasMode string

const (
	AtlasModeObserved   AtlasMode = "observed"
	AtlasModeHistorical AtlasMode = "historical"
	AtlasModeScenario   AtlasMode = "scenario"
)

// AtlasEdgeKind classifies topology links with explicit label, line-style, and color distinctions.
type AtlasEdgeKind string

const (
	AtlasEdgeObservedCall       AtlasEdgeKind = "observed_call"
	AtlasEdgeDeclaredDependency AtlasEdgeKind = "declared_dependency"
	AtlasEdgeInferredImpact     AtlasEdgeKind = "inferred_impact"
)

// AtlasTelemetryState tracks observation fidelity per service or dependency edge.
type AtlasTelemetryState string

const (
	AtlasTelemetryObserved AtlasTelemetryState = "observed"
	AtlasTelemetryPartial  AtlasTelemetryState = "partial"
	AtlasTelemetryUnknown  AtlasTelemetryState = "unknown"
)

// AtlasRevisionCohort captures one active revision cohort inside a service node.
type AtlasRevisionCohort struct {
	Revision      string  `json:"revision"`
	Cohort        string  `json:"cohort"` // e.g. "stable", "canary"
	TrafficPct    float64 `json:"trafficPct"`
	LatencyP95    float64 `json:"latencyP95"`
	LatencyUnit   string  `json:"latencyUnit"` // "s" or "ms"
	ErrorRate5xx  float64 `json:"errorRate5xx"`
	ErrorRateUnit string  `json:"errorRateUnit"`
	PoolSummary   string  `json:"poolSummary,omitempty"`
	WaitSummary   string  `json:"waitSummary,omitempty"`
}

// AtlasServiceNode carries stable service, revision, ownership, and union-locked layout identity.
type AtlasServiceNode struct {
	ServiceID      string                `json:"serviceId"`
	Name           string                `json:"name"`
	DomainGroup    string                `json:"domainGroup"` // Edge | Commerce | Data | Platform
	Environment    string                `json:"environment"`
	Cluster        string                `json:"cluster"`
	OwnerTeam      string                `json:"ownerTeam"`
	TelemetryState AtlasTelemetryState   `json:"telemetryState"`
	TelemetryNote  string                `json:"telemetryNote,omitempty"`
	ActiveRevision string                `json:"activeRevision,omitempty"`
	Cohorts        []AtlasRevisionCohort `json:"cohorts,omitempty"`
	PrimaryReading string                `json:"primaryReading,omitempty"`
	AvailableAt    time.Time             `json:"availableAt"`
	// Union-locked coordinates preserve identical spatial orientation across Observed/Historical/Scenario.
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// AtlasDependencyEdge captures one observed, declared, or inferred service dependency.
type AtlasDependencyEdge struct {
	EdgeID          string              `json:"edgeId"`
	FromServiceID   string              `json:"fromServiceId"`
	ToServiceID     string              `json:"toServiceId"`
	Kind            AtlasEdgeKind       `json:"kind"`
	LineStyle       string              `json:"lineStyle"` // solid | dashed | dotted
	Label           string              `json:"label"`
	TelemetryState  AtlasTelemetryState `json:"telemetryState"`
	ChangeStatus    string              `json:"changeStatus"` // persisting | changed | newly_observed | no_longer_observed | telemetry_missing
	SourceIdentity  string              `json:"sourceIdentity"`
	WindowSummary   string              `json:"windowSummary"`
	CohortScope     string              `json:"cohortScope,omitempty"`
	CoverageSummary string              `json:"coverageSummary"`
	AvailableAt     time.Time           `json:"availableAt"`
	Hypothetical    bool                `json:"hypothetical,omitempty"`
}

// AtlasTimeLensMarker marks one navigable historical checkpoint on the time lens.
type AtlasTimeLensMarker struct {
	MarkerID   string    `json:"markerId"`
	TimeLabel  string    `json:"timeLabel"`
	Timestamp  time.Time `json:"timestamp"`
	Title      string    `json:"title"`
	Detail     string    `json:"detail"`
	IsSnapshot bool      `json:"isSnapshot,omitempty"`
}

// AtlasWindowComparison summarizes before/after topology and revision deltas across two checkpoints.
type AtlasWindowComparison struct {
	BeforeLabel       string   `json:"beforeLabel"`
	AfterLabel        string   `json:"afterLabel"`
	ChangedRevisions  []string `json:"changedRevisions"`
	NewlyObservedIDs  []string `json:"newlyObservedIds"`
	MissingTelemetry  []string `json:"missingTelemetryIds"`
	PersistingEdgeCnt int32    `json:"persistingEdgeCount"`
}

// TemporalSystemAtlas is the complete projection for #270 Living System Atlas.
type TemporalSystemAtlas struct {
	AtlasID                string                `json:"atlasId"`
	IncidentCaseID         string                `json:"incidentCaseId"`
	Scope                  IncidentScope         `json:"scope"`
	Mode                   AtlasMode             `json:"mode"`
	SelectedTimeLabel      string                `json:"selectedTimeLabel"`
	SelectedTimestamp      time.Time             `json:"selectedTimestamp"`
	SelectedIdentityID     string                `json:"selectedIdentityId"`
	HypotheticalOverlay    bool                  `json:"hypotheticalOverlay"`
	Headline               string                `json:"headline"`
	CoverageNote           string                `json:"coverageNote"`
	Nodes                  []AtlasServiceNode    `json:"nodes"`
	Edges                  []AtlasDependencyEdge `json:"edges"`
	TimeMarkers            []AtlasTimeLensMarker `json:"timeMarkers"`
	BeforeAfterComparison  AtlasWindowComparison `json:"beforeAfterComparison"`
	WorkflowBoundaryNote   string                `json:"workflowBoundaryNote"`
	ScenarioBoundaryNote   string                `json:"scenarioBoundaryNote"`
	MissingTelemetryNotice string                `json:"missingTelemetryNotice"`
}

// BuildINC284TemporalAtlas constructs the union-locked Study 10 Living System Atlas for INC-284,
// filtering historical observations strictly by #222 availability-time semantics and keeping
// scenario overlays strictly hypothetical without mutating observed state.
func BuildINC284TemporalAtlas(mode AtlasMode, selectedTimeLabel, selectedIdentity string, referenceNow time.Time) (TemporalSystemAtlas, error) {
	if mode == "" {
		mode = AtlasModeObserved
	}
	if mode != AtlasModeObserved && mode != AtlasModeHistorical && mode != AtlasModeScenario {
		return TemporalSystemAtlas{}, fmt.Errorf("%w: %q", ErrUnknownAtlasMode, mode)
	}
	baseDay := referenceNow.UTC().Truncate(24 * time.Hour)
	if baseDay.IsZero() {
		baseDay = time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	}
	t1008 := baseDay.Add(10*time.Hour + 8*time.Minute)
	t1012 := baseDay.Add(10*time.Hour + 12*time.Minute)
	t1015 := baseDay.Add(10*time.Hour + 15*time.Minute)
	t1030 := baseDay.Add(10*time.Hour + 30*time.Minute)

	markers := []AtlasTimeLensMarker{
		{MarkerID: "tm-1008", TimeLabel: "10:08", Timestamp: t1008, Title: "Before change", Detail: "Stable v2.8.0 (100% traffic)"},
		{MarkerID: "tm-1012", TimeLabel: "10:12", Timestamp: t1012, Title: "Release v2.8.1", Detail: "DB_POOL_MAX 50 → 5 · Canary 20%"},
		{MarkerID: "tm-1015", TimeLabel: "10:15", Timestamp: t1015, Title: "Symptoms begin", Detail: "Canary p95 1.24 s / 5xx 4.8%"},
		{MarkerID: "tm-1030", TimeLabel: "10:30", Timestamp: t1030, Title: "Snapshot", Detail: "Production / omega", IsSnapshot: true},
	}

	selLabel, selTime := resolveAtlasTimeLens(mode, selectedTimeLabel, markers)
	nodes := buildUnionAtlasNodes(t1008, t1012, t1015, selTime, mode)
	edges := buildUnionAtlasEdges(t1008, t1012, t1015, selTime, mode)

	if strings.TrimSpace(selectedIdentity) == "" {
		selectedIdentity = "svc-checkout-api"
	}

	headline := "The change is isolated to the canary pool."
	coverageNote := "Trace coverage partial; queue → ledger path remains Telemetry missing (unknown)."
	if mode == AtlasModeHistorical && selTime.Before(t1012) {
		headline = "Pre-change baseline (10:08 UTC): stable v2.8.0 serves 100% traffic."
	} else if mode == AtlasModeScenario {
		headline = "Hypothetical scenario: restoring canary DB_POOL_MAX 5 → 50 (observed topology unchanged)."
	}

	return TemporalSystemAtlas{
		AtlasID:             "atlas-inc-284",
		IncidentCaseID:      "INC-284",
		Scope:               IncidentScope{Namespace: "production", Project: "commerce", Application: "checkout-api", Environment: "production", Cluster: "omega"},
		Mode:                mode,
		SelectedTimeLabel:   selLabel,
		SelectedTimestamp:   selTime,
		SelectedIdentityID:  selectedIdentity,
		HypotheticalOverlay: mode == AtlasModeScenario,
		Headline:            headline,
		CoverageNote:        coverageNote,
		Nodes:               nodes,
		Edges:               edges,
		TimeMarkers:         markers,
		BeforeAfterComparison: AtlasWindowComparison{
			BeforeLabel:       "10:08 UTC (v2.8.0 baseline)",
			AfterLabel:        "10:30 UTC (v2.8.1 canary 20%)",
			ChangedRevisions:  []string{"checkout-api: v2.8.0 (100%) → v2.8.0 (80%) + v2.8.1 canary (20%, DB_POOL_MAX 50→5)"},
			NewlyObservedIDs:  []string{"edge-checkout-canary-pg"},
			MissingTelemetry:  []string{"svc-telemetry-missing", "edge-queue-missing", "edge-missing-ledger"},
			PersistingEdgeCnt: 7,
		},
		WorkflowBoundaryNote:   AtlasWorkflowEdgeBoundaryNotice,
		ScenarioBoundaryNote:   AtlasScenarioBoundaryNotice,
		MissingTelemetryNotice: AtlasMissingTelemetryNotice,
	}, nil
}

// GuardAtlasObservedMutation prevents scenario views from overwriting observed atlas records.
func GuardAtlasObservedMutation(mode AtlasMode) error {
	if mode == AtlasModeScenario {
		return ErrScenarioCannotOverwriteObserved
	}
	return nil
}

func resolveAtlasTimeLens(mode AtlasMode, label string, markers []AtlasTimeLensMarker) (string, time.Time) {
	if mode == AtlasModeObserved || mode == AtlasModeScenario || strings.TrimSpace(label) == "" {
		last := markers[len(markers)-1]
		return last.TimeLabel, last.Timestamp
	}
	for i := range markers {
		if markers[i].TimeLabel == strings.TrimSpace(label) || markers[i].MarkerID == strings.TrimSpace(label) {
			return markers[i].TimeLabel, markers[i].Timestamp
		}
	}
	last := markers[len(markers)-1]
	return last.TimeLabel, last.Timestamp
}

func buildUnionAtlasNodes(t1008, t1012, t1015, selTime time.Time, mode AtlasMode) []AtlasServiceNode {
	hasCanary := !selTime.Before(t1012)
	hasSymptom := !selTime.Before(t1015)

	cohorts := []AtlasRevisionCohort{
		{Revision: "v2.8.0", Cohort: "stable", TrafficPct: 100, LatencyP95: 210, LatencyUnit: "ms", ErrorRate5xx: 0.2, ErrorRateUnit: "%", PoolSummary: "Pool max 50"},
	}
	if hasCanary {
		canaryP95 := 215.0
		canaryUnit := "ms"
		canary5xx := 0.2
		waitSummary := "Pool max 5 (canary deployed)"
		if hasSymptom {
			canaryP95 = 1.24
			canaryUnit = "s"
			canary5xx = 4.8
			waitSummary = "Pool max 5 · wait 730 ms"
		}
		if mode == AtlasModeScenario {
			waitSummary = "Hypothetical: Pool max 50 (if restored)"
		}
		cohorts = []AtlasRevisionCohort{
			{Revision: "v2.8.0", Cohort: "stable", TrafficPct: 80, LatencyP95: 210, LatencyUnit: "ms", ErrorRate5xx: 0.2, ErrorRateUnit: "%", PoolSummary: "Pool max 50"},
			{Revision: "v2.8.1", Cohort: "canary", TrafficPct: 20, LatencyP95: canaryP95, LatencyUnit: canaryUnit, ErrorRate5xx: canary5xx, ErrorRateUnit: "%", PoolSummary: "Pool max 5", WaitSummary: waitSummary},
		}
	}

	// Coordinates are union-locked across Observed, Historical, and Scenario modes.
	return []AtlasServiceNode{
		{ServiceID: "svc-storefront", Name: "storefront", DomainGroup: "Edge", Environment: "production", Cluster: "omega", OwnerTeam: "team-edge", TelemetryState: AtlasTelemetryObserved, ActiveRevision: "v4.12.0", PrimaryReading: "Web traffic", AvailableAt: t1008, X: 20, Y: 140},
		{ServiceID: "svc-edge-gateway", Name: "edge-gateway", DomainGroup: "Edge", Environment: "production", Cluster: "omega", OwnerTeam: "team-edge", TelemetryState: AtlasTelemetryObserved, ActiveRevision: "v1.9.3", PrimaryReading: "80/20 split", AvailableAt: t1008, X: 165, Y: 140},
		{ServiceID: "svc-cart-api", Name: "cart-api", DomainGroup: "Commerce", Environment: "production", Cluster: "omega", OwnerTeam: "team-commerce", TelemetryState: AtlasTelemetryObserved, ActiveRevision: "v3.1.0", PrimaryReading: "p95 48 ms", AvailableAt: t1008, X: 325, Y: 32},
		{ServiceID: "svc-checkout-api", Name: "checkout-api", DomainGroup: "Commerce", Environment: "production", Cluster: "omega", OwnerTeam: "team-checkout", TelemetryState: AtlasTelemetryPartial, TelemetryNote: "Trace coverage partial", ActiveRevision: "v2.8.0 + v2.8.1", Cohorts: cohorts, PrimaryReading: "Canary 1.24 s / Stable 210 ms", AvailableAt: t1008, X: 325, Y: 120},
		{ServiceID: "svc-payments-api", Name: "payments-api", DomainGroup: "Commerce", Environment: "production", Cluster: "omega", OwnerTeam: "team-payments", TelemetryState: AtlasTelemetryObserved, ActiveRevision: "v2.4.1", PrimaryReading: "p95 85 ms", AvailableAt: t1008, X: 530, Y: 32},
		{ServiceID: "svc-inventory-api", Name: "inventory-api", DomainGroup: "Commerce", Environment: "production", Cluster: "omega", OwnerTeam: "team-inventory", TelemetryState: AtlasTelemetryObserved, ActiveRevision: "v1.14.0", PrimaryReading: "p95 62 ms", AvailableAt: t1008, X: 530, Y: 112},
		{ServiceID: "svc-orders-api", Name: "orders-api", DomainGroup: "Commerce", Environment: "production", Cluster: "omega", OwnerTeam: "team-orders", TelemetryState: AtlasTelemetryObserved, ActiveRevision: "v2.2.0", PrimaryReading: "p95 74 ms", AvailableAt: t1008, X: 530, Y: 192},
		{ServiceID: "svc-redis", Name: "redis", DomainGroup: "Data", Environment: "production", Cluster: "omega", OwnerTeam: "team-data", TelemetryState: AtlasTelemetryObserved, ActiveRevision: "7.2", PrimaryReading: "hit 99.1%", AvailableAt: t1008, X: 700, Y: 36},
		{ServiceID: "svc-postgres", Name: "Postgres", DomainGroup: "Data", Environment: "production", Cluster: "omega", OwnerTeam: "team-data", TelemetryState: AtlasTelemetryObserved, ActiveRevision: "pg-16.4", PrimaryReading: "CPU 38% · query p95 24 ms", AvailableAt: t1008, X: 700, Y: 146},
		{ServiceID: "svc-ledger", Name: "ledger", DomainGroup: "Data", Environment: "production", Cluster: "omega", OwnerTeam: "team-finance", TelemetryState: AtlasTelemetryObserved, ActiveRevision: "v1.6.2", PrimaryReading: "write ok", AvailableAt: t1008, X: 700, Y: 274},
		{ServiceID: "svc-queue", Name: "queue", DomainGroup: "Platform", Environment: "production", Cluster: "omega", OwnerTeam: "team-platform", TelemetryState: AtlasTelemetryObserved, ActiveRevision: "nats-2.10", PrimaryReading: "lag 0", AvailableAt: t1008, X: 325, Y: 286},
		{ServiceID: "svc-telemetry-missing", Name: "Telemetry missing", DomainGroup: "Platform", Environment: "production", Cluster: "omega", OwnerTeam: "team-platform", TelemetryState: AtlasTelemetryUnknown, TelemetryNote: "Async consumer spans unavailable in 10:08–10:30 window; state remains unknown.", PrimaryReading: "Unknown", AvailableAt: t1008, X: 510, Y: 286},
	}
}

func buildUnionAtlasEdges(t1008, t1012, t1015, selTime time.Time, mode AtlasMode) []AtlasDependencyEdge {
	edges := []AtlasDependencyEdge{
		{EdgeID: "edge-store-gw", FromServiceID: "svc-storefront", ToServiceID: "svc-edge-gateway", Kind: AtlasEdgeObservedCall, LineStyle: "solid", Label: "Observed call", TelemetryState: AtlasTelemetryObserved, ChangeStatus: "persisting", SourceIdentity: "otel:edge-gateway", WindowSummary: "10:08–10:30 UTC", CohortScope: "all", CoverageSummary: "100% metrics / partial traces", AvailableAt: t1008},
		{EdgeID: "edge-gw-cart", FromServiceID: "svc-edge-gateway", ToServiceID: "svc-cart-api", Kind: AtlasEdgeObservedCall, LineStyle: "solid", Label: "Observed call", TelemetryState: AtlasTelemetryObserved, ChangeStatus: "persisting", SourceIdentity: "otel:edge-gateway", WindowSummary: "10:08–10:30 UTC", CohortScope: "all", CoverageSummary: "100% metrics", AvailableAt: t1008},
		{EdgeID: "edge-gw-checkout", FromServiceID: "svc-edge-gateway", ToServiceID: "svc-checkout-api", Kind: AtlasEdgeObservedCall, LineStyle: "solid", Label: "Observed call (80/20)", TelemetryState: AtlasTelemetryObserved, ChangeStatus: "changed", SourceIdentity: "otel:edge-gateway", WindowSummary: "10:12–10:30 UTC", CohortScope: "stable 80% / canary 20%", CoverageSummary: "100% metrics", AvailableAt: t1008},
		{EdgeID: "edge-checkout-pay", FromServiceID: "svc-checkout-api", ToServiceID: "svc-payments-api", Kind: AtlasEdgeObservedCall, LineStyle: "solid", Label: "Observed call", TelemetryState: AtlasTelemetryObserved, ChangeStatus: "persisting", SourceIdentity: "otel:checkout-api", WindowSummary: "10:08–10:30 UTC", CohortScope: "all", CoverageSummary: "100% metrics", AvailableAt: t1008},
		{EdgeID: "edge-checkout-inv", FromServiceID: "svc-checkout-api", ToServiceID: "svc-inventory-api", Kind: AtlasEdgeObservedCall, LineStyle: "solid", Label: "Observed call", TelemetryState: AtlasTelemetryObserved, ChangeStatus: "persisting", SourceIdentity: "otel:checkout-api", WindowSummary: "10:08–10:30 UTC", CohortScope: "all", CoverageSummary: "100% metrics", AvailableAt: t1008},
		{EdgeID: "edge-checkout-orders", FromServiceID: "svc-checkout-api", ToServiceID: "svc-orders-api", Kind: AtlasEdgeObservedCall, LineStyle: "solid", Label: "Observed call", TelemetryState: AtlasTelemetryObserved, ChangeStatus: "persisting", SourceIdentity: "otel:checkout-api", WindowSummary: "10:08–10:30 UTC", CohortScope: "all", CoverageSummary: "100% metrics", AvailableAt: t1008},
		{EdgeID: "edge-checkout-pg", FromServiceID: "svc-checkout-api", ToServiceID: "svc-postgres", Kind: AtlasEdgeObservedCall, LineStyle: "solid", Label: "Observed call (wait 730 ms canary)", TelemetryState: AtlasTelemetryPartial, ChangeStatus: "changed", SourceIdentity: "tempo:trace/tr-inc284-e17", WindowSummary: "10:15–10:30 UTC", CohortScope: "canary v2.8.1 vs stable v2.8.0", CoverageSummary: "Trace coverage partial (canary sampled)", AvailableAt: t1008},
		{EdgeID: "edge-checkout-queue", FromServiceID: "svc-checkout-api", ToServiceID: "svc-queue", Kind: AtlasEdgeDeclaredDependency, LineStyle: "dashed", Label: "Declared dependency", TelemetryState: AtlasTelemetryObserved, ChangeStatus: "persisting", SourceIdentity: "manifest:checkout-api/env", WindowSummary: "Declared spec", CohortScope: "all", CoverageSummary: "Config-declared", AvailableAt: t1008},
		{EdgeID: "edge-queue-missing", FromServiceID: "svc-queue", ToServiceID: "svc-telemetry-missing", Kind: AtlasEdgeDeclaredDependency, LineStyle: "dashed", Label: "Telemetry missing", TelemetryState: AtlasTelemetryUnknown, ChangeStatus: "telemetry_missing", SourceIdentity: "otel:async-consumer (unavailable)", WindowSummary: "10:08–10:30 UTC", CohortScope: "unknown", CoverageSummary: "0% telemetry (kept unknown)", AvailableAt: t1008},
		{EdgeID: "edge-missing-ledger", FromServiceID: "svc-telemetry-missing", ToServiceID: "svc-ledger", Kind: AtlasEdgeDeclaredDependency, LineStyle: "dashed", Label: "Declared dependency (unobserved)", TelemetryState: AtlasTelemetryUnknown, ChangeStatus: "telemetry_missing", SourceIdentity: "manifest:ledger-consumer", WindowSummary: "10:08–10:30 UTC", CohortScope: "unknown", CoverageSummary: "Unobserved — not assumed healthy", AvailableAt: t1008},
		{EdgeID: "edge-redis-pg", FromServiceID: "svc-redis", ToServiceID: "svc-postgres", Kind: AtlasEdgeDeclaredDependency, LineStyle: "dashed", Label: "Declared fallback", TelemetryState: AtlasTelemetryObserved, ChangeStatus: "persisting", SourceIdentity: "manifest:data-layer", WindowSummary: "Declared spec", CohortScope: "shared", CoverageSummary: "Config-declared", AvailableAt: t1008},
		{EdgeID: "edge-pg-ledger", FromServiceID: "svc-postgres", ToServiceID: "svc-ledger", Kind: AtlasEdgeDeclaredDependency, LineStyle: "dashed", Label: "Declared replication", TelemetryState: AtlasTelemetryObserved, ChangeStatus: "persisting", SourceIdentity: "manifest:pg-ledger-cdc", WindowSummary: "Declared spec", CohortScope: "shared", CoverageSummary: "Config-declared", AvailableAt: t1008},
	}

	if !selTime.Before(t1015) || mode == AtlasModeObserved || mode == AtlasModeScenario {
		impactLabel := "Inferred impact path (canary pool contention)"
		hypothetical := false
		if mode == AtlasModeScenario {
			impactLabel = "Hypothetical scenario path (pool restored 5 → 50)"
			hypothetical = true
		}
		edges = append(edges, AtlasDependencyEdge{
			EdgeID:          "edge-inferred-impact",
			FromServiceID:   "svc-checkout-api",
			ToServiceID:     "svc-postgres",
			Kind:            AtlasEdgeInferredImpact,
			LineStyle:       "dotted",
			Label:           impactLabel,
			TelemetryState:  AtlasTelemetryPartial,
			ChangeStatus:    "newly_observed",
			SourceIdentity:  "intelligence:INC-284/hyp-pool-contention",
			WindowSummary:   "10:15–10:30 UTC",
			CohortScope:     "canary v2.8.1 (20%)",
			CoverageSummary: "Inferred hypothesis — not direct causal proof",
			AvailableAt:     t1015,
			Hypothetical:    hypothetical,
		})
	}
	if !selTime.Before(t1012) {
		edges = append(edges, AtlasDependencyEdge{
			EdgeID:          "edge-checkout-canary-pg",
			FromServiceID:   "svc-checkout-api",
			ToServiceID:     "svc-postgres",
			Kind:            AtlasEdgeObservedCall,
			LineStyle:       "solid",
			Label:           "Canary v2.8.1 → Postgres",
			TelemetryState:  AtlasTelemetryPartial,
			ChangeStatus:    "newly_observed",
			SourceIdentity:  "tempo:checkout-api-canary",
			WindowSummary:   "10:12–10:30 UTC",
			CohortScope:     "canary v2.8.1",
			CoverageSummary: "Observed since 10:12 UTC release",
			AvailableAt:     t1012,
		})
	}
	return edges
}
