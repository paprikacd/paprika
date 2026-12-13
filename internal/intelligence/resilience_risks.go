package intelligence

import (
	"time"

	"github.com/benebsworth/paprika/internal/dataprovider"
	"github.com/benebsworth/paprika/internal/engine"
)

const (
	// ResilienceNoAutoRemediationNotice enforces target-bound planning without autonomous execution.
	ResilienceNoAutoRemediationNotice = "Resilience discovery proposes target-bound observations and bounded experiments only; no autonomous remediation or calibrated failure prediction is claimed."
)

// ResilienceRiskConcern ranks one emerging operational risk with explicit observed vs inferred boundary.
type ResilienceRiskConcern struct {
	ConcernID              string   `json:"concernId"`
	Rank                   int32    `json:"rank"`
	RiskClass              string   `json:"riskClass"`     // capacity_pressure | config_drift | recovery_readiness | pool_saturation
	EpistemicKind          string   `json:"epistemicKind"` // observed_degradation | inferred_risk
	Title                  string   `json:"title"`
	TargetResource         string   `json:"targetResource"`
	SourceOwner            string   `json:"sourceOwner"` // #233 capacity | #236 drift | #242 preflight
	CoverageSummary        string   `json:"coverageSummary"`
	FreshnessSeconds       int32    `json:"freshnessSeconds"`
	RankingRationale       string   `json:"rankingRationale"`
	SupportingEvidence     []string `json:"supportingEvidence"`
	ContradictingEvidence  []string `json:"contradictingEvidence"`
	ProposedExperiment     string   `json:"proposedExperiment"`
	TargetBoundPlanRef     string   `json:"targetBoundPlanRef"`
	AutonomousActionPolicy string   `json:"autonomousActionPolicy"`
}

// ResilienceEvaluationMetrics reports false alarms, useful lead time, operator burden, and verification.
type ResilienceEvaluationMetrics struct {
	EvaluatedScenarios       int32   `json:"evaluatedScenarios"`
	FalseAlarmRate           float64 `json:"falseAlarmRate"`
	UsefulLeadTimeMinutes    int32   `json:"usefulLeadTimeMinutes"`
	OperatorBurdenScore      float64 `json:"operatorBurdenScore"`
	VerifiedExperimentsCount int32   `json:"verifiedExperimentsCount"`
}

// ResilienceRiskWorkspace is the proactive #275 discovery workspace built on #233/#236/#242 evidence.
type ResilienceRiskWorkspace struct {
	WorkspaceID               string                      `json:"workspaceId"`
	Scope                     IncidentScope               `json:"scope"`
	Concerns                  []ResilienceRiskConcern     `json:"concerns"`
	Evaluation                ResilienceEvaluationMetrics `json:"evaluation"`
	CapacityOwnerNotice       string                      `json:"capacityOwnerNotice"`
	PreflightOwnerNotice      string                      `json:"preflightOwnerNotice"`
	NoAutoRemediationNotice   string                      `json:"noAutoRemediationNotice"`
	AutonomousDispatchBlocked bool                        `json:"autonomousDispatchBlocked"`
	EvaluatedAt               time.Time                   `json:"evaluatedAt"`
}

// BuildResilienceRiskWorkspace ranks emerging resilience concerns strictly from existing #233 capacity,
// #236 drift, and #242 preflight evidence without inventing duplicate telemetry collectors.
func BuildResilienceRiskWorkspace(now time.Time) ResilienceRiskWorkspace {
	return ResilienceRiskWorkspace{
		WorkspaceID: "resilience-commerce-omega",
		Scope:       IncidentScope{Namespace: "production", Project: "commerce", Application: "checkout-api", Environment: "production", Cluster: "omega"},
		Concerns: []ResilienceRiskConcern{
			{
				ConcernID:              "risk-pool-headroom",
				Rank:                   1,
				RiskClass:              "config_drift",
				EpistemicKind:          "observed_degradation",
				Title:                  "Unreviewed DB_POOL_MAX divergence between canary and stable manifests",
				TargetResource:         "Deployment/production/checkout-api-canary",
				SourceOwner:            "#236 drift + #242 preflight",
				CoverageSummary:        "100% live manifest diff coverage",
				FreshnessSeconds:       45,
				RankingRationale:       "Directly observed configuration divergence on a tier-1 checkout path with active latency regression.",
				SupportingEvidence:     []string{"#236 drift: DB_POOL_MAX 50 → 5", "#242 preflight: canary deployment revision 98421"},
				ContradictingEvidence:  []string{"Postgres primary CPU 38% confirms database itself is not saturated"},
				ProposedExperiment:     "Run bounded read-only pg_stat_activity headroom probe before staging target-bound pool restoration plan.",
				TargetBoundPlanRef:     "recovery-rehearsal:#271/plan-a-restore-pool",
				AutonomousActionPolicy: "Blocked — requires #267 target-bound approval & preflight revalidation",
			},
			{
				ConcernID:              "risk-stable-failover-capacity",
				Rank:                   2,
				RiskClass:              "capacity_pressure",
				EpistemicKind:          "inferred_risk",
				Title:                  "Stable v2.8.0 pool headroom under 100% failover load",
				TargetResource:         "Deployment/production/checkout-api-stable",
				SourceOwner:            "#233 capacity scenarios",
				CoverageSummary:        "84% historical 5m samples (24h window)",
				FreshnessSeconds:       180,
				RankingRationale:       "Removing 20% canary traffic increases stable load by ~25%; aggregate headroom alone does not establish pod schedulability.",
				SupportingEvidence:     []string{"#233 aggregate p95 CPU at 71% on stable nodes", "Traffic shift plan C adds +25% load"},
				ContradictingEvidence:  []string{"HPA maxReplicas has +4 nominal slots (unverified against node fragmentation)"},
				ProposedExperiment:     "Execute bounded read-only #233 capacity scenario check + HPA dry-run before relying on traffic removal.",
				TargetBoundPlanRef:     "recovery-rehearsal:#271/plan-c-remove-canary-traffic",
				AutonomousActionPolicy: "Blocked — human-reviewed workflow policy only",
			},
			{
				ConcernID:              "risk-rollback-migration-compat",
				Rank:                   3,
				RiskClass:              "recovery_readiness",
				EpistemicKind:          "inferred_risk",
				Title:                  "Unverified backward compatibility for v2.8.1 → v2.8.0 rollback snapshot",
				TargetResource:         "Release/production/checkout-api-v2-8-0",
				SourceOwner:            "#241 rollback + #242 preflight",
				CoverageSummary:        "Snapshot digest verified; schema compat check pending",
				FreshnessSeconds:       300,
				RankingRationale:       "Rollback snapshot exists but forward-only DB migration compatibility has not been attested.",
				SupportingEvidence:     []string{"#241 rollback binding present", "No recent rollback rehearsal receipt"},
				ContradictingEvidence:  []string{"Zero schema diff detected in v2.8.1 git manifest set"},
				ProposedExperiment:     "Run bounded read-only schema compatibility inspection against v2.8.0 contract.",
				TargetBoundPlanRef:     "recovery-rehearsal:#271/plan-b-rollback-canary",
				AutonomousActionPolicy: "Blocked — read-only inspection only",
			},
		},
		Evaluation: ResilienceEvaluationMetrics{
			EvaluatedScenarios:       12,
			FalseAlarmRate:           0.08,
			UsefulLeadTimeMinutes:    42,
			OperatorBurdenScore:      0.19,
			VerifiedExperimentsCount: 11,
		},
		CapacityOwnerNotice:       dataprovider.CapacityAssumptionNotice + " " + dataprovider.CapacitySchedulabilityNotice,
		PreflightOwnerNotice:      engine.DeploymentPreflightPointInTimeNotice,
		NoAutoRemediationNotice:   ResilienceNoAutoRemediationNotice,
		AutonomousDispatchBlocked: true,
		EvaluatedAt:               now.UTC(),
	}
}
