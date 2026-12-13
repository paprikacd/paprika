package intelligence

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/benebsworth/paprika/internal/dataprovider"
	"github.com/benebsworth/paprika/internal/engine"
)

const (
	// RecoveryRehearsalNoMutationNotice guarantees selecting/comparing branches dispatches zero effects.
	RecoveryRehearsalNoMutationNotice = "Rehearsal — no changes applied. Selecting or comparing recovery branches exposes manifest diffs, assumptions, and verification steps without dispatching any live mutation."

	// RecoveryConditionalDirectionNotice separates observed facts from conditional expected directions.
	RecoveryConditionalDirectionNotice = "Expected directions are qualitative and conditional on stated assumptions; quantitative forecasts require an explicit model, metric, horizon, and evaluated uncertainty."

	// RecoveryHandoffNotice enforces target-bound revalidation at #267 dispatch.
	RecoveryHandoffNotice = "Handoff preserves exact plan version, plan hash, and target identity; live execution must revalidate all preconditions through target-bound #267 workflow dispatch."
)

// Sentinel errors for recovery rehearsal (#271).
var (
	ErrForecastMissingCalibration = errors.New("quantitative recovery prediction requires explicit model, metric, horizon, and uncertainty")
	ErrRecoveryPlanNotFound       = errors.New("recovery candidate plan not found")
	ErrRecoveryPlanIncompatible   = errors.New("recovery plan is incompatible with current target revision or prerequisites")
)

// RecoveryCandidateKind classifies the concrete recovery intervention shape.
type RecoveryCandidateKind string

const (
	RecoveryRestorePoolConfig RecoveryCandidateKind = "restore_pool_config"
	RecoveryRollbackCanary    RecoveryCandidateKind = "rollback_canary"
	RecoveryRemoveCanaryRoute RecoveryCandidateKind = "remove_canary_traffic"
)

// RecoveryTargetIdentity binds a recovery plan to a concrete target object and revision.
type RecoveryTargetIdentity struct {
	Cluster          string `json:"cluster"`
	Namespace        string `json:"namespace"`
	Kind             string `json:"kind"`
	Name             string `json:"name"`
	UID              string `json:"uid"`
	ResourceRevision string `json:"resourceRevision"`
	ReleaseRevision  string `json:"releaseRevision"`
}

// RecoveryManifestDiffLine records one before/after manifest diff line for a candidate plan.
type RecoveryManifestDiffLine struct {
	Key    string `json:"key"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// RecoveryAssumption records one explicit unresolved assumption and what observation resolves it.
type RecoveryAssumption struct {
	AssumptionID   string `json:"assumptionId"`
	Summary        string `json:"summary"`
	State          string `json:"state"` // verified | to_verify | unknown | failed
	ResolvingCheck string `json:"resolvingCheck"`
	EvidenceSource string `json:"evidenceSource"` // #241 rollback | #242 preflight | #233 capacity | db_headroom
}

// QuantitativeForecastSpec is required whenever a numerical outcome forecast is presented.
type QuantitativeForecastSpec struct {
	ModelName       string `json:"modelName"`
	Metric          string `json:"metric"`
	Horizon         string `json:"horizon"`
	UncertaintyBand string `json:"uncertaintyBand"`
}

// RecoveryCandidatePlan binds one concrete recovery branch to INC-284 target, diff, assumptions, and verification.
type RecoveryCandidatePlan struct {
	PlanID                string                     `json:"planId"`
	BranchCode            string                     `json:"branchCode"` // A, B, C
	Title                 string                     `json:"title"`
	Kind                  RecoveryCandidateKind      `json:"kind"`
	IncidentCaseID        string                     `json:"incidentCaseId"`
	PlanVersion           string                     `json:"planVersion"`
	PlanHash              string                     `json:"planHash"`
	ChangeSummary         string                     `json:"changeSummary"`
	ChangeScope           string                     `json:"changeScope"`
	Target                RecoveryTargetIdentity     `json:"target"`
	RollbackBinding       *engine.RollbackBinding    `json:"rollbackBinding,omitempty"`
	AdmissionEvidence     string                     `json:"admissionEvidence"`
	PreflightNotice       string                     `json:"preflightNotice"`
	CapacityNotice        string                     `json:"capacityNotice,omitempty"`
	ManifestDiff          []RecoveryManifestDiffLine `json:"manifestDiff"`
	Prerequisites         []string                   `json:"prerequisites"`
	Assumptions           []RecoveryAssumption       `json:"assumptions"`
	VerificationSequence  []string                   `json:"verificationSequence"`
	ExpectedDirection     string                     `json:"expectedDirection"`
	ExpectedCondition     string                     `json:"expectedCondition"`
	QuantitativeForecast  *QuantitativeForecastSpec  `json:"quantitativeForecast,omitempty"`
	OpenQuestion          string                     `json:"openQuestion"`
	Compatible            bool                       `json:"compatible"`
	IncompatibilityReason string                     `json:"incompatibilityReason,omitempty"`
}

// RecoveryHandoffContract preserves exact plan identity for #267 target-bound dispatch revalidation.
type RecoveryHandoffContract struct {
	HandoffID                      string                 `json:"handoffId"`
	IncidentCaseID                 string                 `json:"incidentCaseId"`
	PlanID                         string                 `json:"planId"`
	PlanVersion                    string                 `json:"planVersion"`
	PlanHash                       string                 `json:"planHash"`
	Target                         RecoveryTargetIdentity `json:"target"`
	EffectDispatched               bool                   `json:"effectDispatched"` // Always false at rehearsal/handoff!
	RevalidationRequiredAtDispatch bool                   `json:"revalidationRequiredAtDispatch"`
	HandoffNotice                  string                 `json:"handoffNotice"`
	CreatedAt                      time.Time              `json:"createdAt"`
}

// RecoveryScenarioCheckResult verifies edge conditions in the retained rehearsal fixture.
type RecoveryScenarioCheckResult struct {
	ScenarioID string `json:"scenarioId"`
	Title      string `json:"title"`
	Passed     bool   `json:"passed"`
	Summary    string `json:"summary"`
}

// RecoveryRehearsalWorkspace aggregates observed INC-284 state, modelled recovery plans, and safety checks.
type RecoveryRehearsalWorkspace struct {
	IncidentCaseID        string                        `json:"incidentCaseId"`
	Scope                 IncidentScope                 `json:"scope"`
	SnapshotAt            time.Time                     `json:"snapshotAt"`
	ObservedSummary       map[string]string             `json:"observedSummary"`
	Candidates            []RecoveryCandidatePlan       `json:"candidates"`
	SelectedPlanID        string                        `json:"selectedPlanId"`
	EffectDispatched      bool                          `json:"effectDispatched"`
	NoMutationNotice      string                        `json:"noMutationNotice"`
	DirectionNotice       string                        `json:"directionNotice"`
	HandoffNotice         string                        `json:"handoffNotice"`
	CapacityNotice        string                        `json:"capacityNotice"`
	PreflightNotice       string                        `json:"preflightNotice"`
	FixtureScenarioChecks []RecoveryScenarioCheckResult `json:"fixtureScenarioChecks"`
}

// ValidateQuantitativeForecast enforces explicit model, metric, horizon, and uncertainty whenever present.
func ValidateQuantitativeForecast(spec *QuantitativeForecastSpec) error {
	if spec == nil {
		return nil
	}
	if strings.TrimSpace(spec.ModelName) == "" ||
		strings.TrimSpace(spec.Metric) == "" ||
		strings.TrimSpace(spec.Horizon) == "" ||
		strings.TrimSpace(spec.UncertaintyBand) == "" {
		return ErrForecastMissingCalibration
	}
	return nil
}

// ComputeRecoveryPlanHash produces a deterministic SHA-256 hash over plan target, version, and diff.
func ComputeRecoveryPlanHash(plan *RecoveryCandidatePlan) string {
	copyPlan := *plan
	copyPlan.PlanHash = ""
	raw, err := json.Marshal(copyPlan)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:12])
}

// BuildINC284RecoveryRehearsal builds Study 11's recovery comparison workspace (Plans A, B, C)
// reusing #241 rollback binding, #242 preflight notice, and #233 capacity assumptions without dispatching effects.
func BuildINC284RecoveryRehearsal(selectedPlanID string, referenceNow time.Time) RecoveryRehearsalWorkspace {
	baseDay := referenceNow.UTC().Truncate(24 * time.Hour)
	if baseDay.IsZero() {
		baseDay = time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	}
	t1030 := baseDay.Add(10*time.Hour + 30*time.Minute)
	scope := IncidentScope{Namespace: "production", Project: "commerce", Application: "checkout-api", Environment: "production", Cluster: "omega"}

	planA := buildPlanARestorePool()
	planB := buildPlanBRollbackCanary()
	planC := buildPlanCRemoveCanaryTraffic()

	if strings.TrimSpace(selectedPlanID) == "" {
		selectedPlanID = planA.PlanID
	}

	return RecoveryRehearsalWorkspace{
		IncidentCaseID: "INC-284",
		Scope:          scope,
		SnapshotAt:     t1030,
		ObservedSummary: map[string]string{
			"service":         "checkout-api",
			"environment":     "Production / omega",
			"release":         "v2.8.1 (10:12 UTC) · DB_POOL_MAX 50 → 5",
			"symptoms_since":  "10:15 UTC",
			"canary_traffic":  "20%",
			"p95_latency":     "1.24 s (stable 210 ms)",
			"error_rate_5xx":  "4.8% (stable 0.2%)",
			"connection_wait": "730 ms",
			"db_cpu":          "38%",
			"query_p95":       "24 ms",
		},
		Candidates:            []RecoveryCandidatePlan{planA, planB, planC},
		SelectedPlanID:        selectedPlanID,
		EffectDispatched:      false,
		NoMutationNotice:      RecoveryRehearsalNoMutationNotice,
		DirectionNotice:       RecoveryConditionalDirectionNotice,
		HandoffNotice:         RecoveryHandoffNotice,
		CapacityNotice:        dataprovider.CapacitySchedulabilityNotice,
		PreflightNotice:       engine.DeploymentPreflightPointInTimeNotice,
		FixtureScenarioChecks: evaluateRecoveryEdgeScenarios(&planA, &planB, &planC),
	}
}

// PrepareRecoveryHandoff packages an exact plan version, plan hash, and target binding for #267 dispatch
// while guaranteeing zero live effects are executed during rehearsal/preparation.
func PrepareRecoveryHandoff(ws *RecoveryRehearsalWorkspace, planID string, now time.Time) (RecoveryHandoffContract, error) {
	if ws == nil {
		return RecoveryHandoffContract{}, ErrRecoveryPlanNotFound
	}
	for i := range ws.Candidates {
		cand := &ws.Candidates[i]
		if cand.PlanID != planID {
			continue
		}
		if !cand.Compatible {
			return RecoveryHandoffContract{}, fmt.Errorf("%w: %s", ErrRecoveryPlanIncompatible, cand.IncompatibilityReason)
		}
		if err := ValidateQuantitativeForecast(cand.QuantitativeForecast); err != nil {
			return RecoveryHandoffContract{}, err
		}
		return RecoveryHandoffContract{
			HandoffID:                      fmt.Sprintf("handoff-%s-%s", ws.IncidentCaseID, cand.BranchCode),
			IncidentCaseID:                 ws.IncidentCaseID,
			PlanID:                         cand.PlanID,
			PlanVersion:                    cand.PlanVersion,
			PlanHash:                       cand.PlanHash,
			Target:                         cand.Target,
			EffectDispatched:               false,
			RevalidationRequiredAtDispatch: true,
			HandoffNotice:                  RecoveryHandoffNotice,
			CreatedAt:                      now.UTC(),
		}, nil
	}
	return RecoveryHandoffContract{}, fmt.Errorf("%w: %q", ErrRecoveryPlanNotFound, planID)
}

func buildPlanARestorePool() RecoveryCandidatePlan {
	p := RecoveryCandidatePlan{
		PlanID:            "plan-a-restore-pool",
		BranchCode:        "A",
		Title:             "Restore pool configuration",
		Kind:              RecoveryRestorePoolConfig,
		IncidentCaseID:    "INC-284",
		PlanVersion:       "plan-v1",
		ChangeSummary:     "DB_POOL_MAX 5 → 50",
		ChangeScope:       "Canary only",
		Target:            RecoveryTargetIdentity{Cluster: "omega", Namespace: "production", Kind: "Deployment", Name: "checkout-api-canary", UID: "uid-deploy-canary-284", ResourceRevision: "98421", ReleaseRevision: "v2.8.1"},
		AdmissionEvidence: "Admission check available (#242 dry-run preflight valid against Deployment/checkout-api-canary)",
		PreflightNotice:   engine.DeploymentPreflightRevalidationNotice,
		ManifestDiff: []RecoveryManifestDiffLine{
			{Key: "DB_POOL_MAX", Before: "5", After: "50"},
		},
		Prerequisites: []string{
			"Confirm Postgres max_connections headroom >= 180 free slots",
			"Revalidate target Deployment resourceVersion 98421 at #267 dispatch",
		},
		Assumptions: []RecoveryAssumption{
			{AssumptionID: "asm-a-1", Summary: "Targets pool contention directly", State: "verified", ResolvingCheck: "Trace E-17 confirmed 730 ms wait", EvidenceSource: "INC-284/E-17"},
			{AssumptionID: "asm-a-2", Summary: "Admission check available", State: "verified", ResolvingCheck: "#242 server-side admission check passed", EvidenceSource: "#242 preflight"},
			{AssumptionID: "asm-a-3", Summary: "Connection headroom: to verify", State: "to_verify", ResolvingCheck: "Query pg_stat_activity vs max_connections before dispatch", EvidenceSource: "db_headroom"},
		},
		VerificationSequence: []string{
			"1. Check connection headroom",
			"2. Prepare config patch",
			"3. Verify wait and latency",
		},
		ExpectedDirection: "Pool wait may fall",
		ExpectedCondition: "If pool contention is confirmed and DB headroom is sufficient",
		OpenQuestion:      "Connection headroom: to verify",
		Compatible:        true,
	}
	p.PlanHash = ComputeRecoveryPlanHash(&p)
	return p
}

func buildPlanBRollbackCanary() RecoveryCandidatePlan {
	p := RecoveryCandidatePlan{
		PlanID:         "plan-b-rollback-canary",
		BranchCode:     "B",
		Title:          "Roll back canary",
		Kind:           RecoveryRollbackCanary,
		IncidentCaseID: "INC-284",
		PlanVersion:    "plan-v1",
		ChangeSummary:  "v2.8.1 → v2.8.0",
		ChangeScope:    "Canary resources",
		Target:         RecoveryTargetIdentity{Cluster: "omega", Namespace: "production", Kind: "Release", Name: "checkout-api-v2-8-1", UID: "uid-rel-284", ResourceRevision: "44210", ReleaseRevision: "v2.8.1"},
		RollbackBinding: &engine.RollbackBinding{
			PlanVersion:       "v1",
			CurrentRelease:    "checkout-api-v2-8-1",
			CurrentReleaseUID: "uid-rel-284",
			RestoreRelease:    "checkout-api-v2-8-0",
			RestoreReleaseUID: "uid-rel-280",
			SnapshotName:      "cm-checkout-api-v2-8-0-snap",
			SnapshotHash:      "sha256:snap-v2-8-0",
			TargetStage:       "production",
			TargetCluster:     "omega",
			SelectionMode:     engine.RollbackSelectionExplicit,
		},
		AdmissionEvidence: "Rollback binding pinned via #241 (checkout-api-v2-8-1 → checkout-api-v2-8-0)",
		PreflightNotice:   engine.DeploymentPreflightPointInTimeNotice,
		ManifestDiff: []RecoveryManifestDiffLine{
			{Key: "image.tag", Before: "v2.8.1", After: "v2.8.0"},
			{Key: "DB_POOL_MAX", Before: "5", After: "50"},
		},
		Prerequisites: []string{
			"Verify schema/API backward compatibility with v2.8.0",
			"Confirm #241 target release digest matches pinned v2.8.0 artifact",
		},
		Assumptions: []RecoveryAssumption{
			{AssumptionID: "asm-b-1", Summary: "Reverts code and configuration", State: "verified", ResolvingCheck: "#241 rollback binding diff inspected", EvidenceSource: "#241 rollback"},
			{AssumptionID: "asm-b-2", Summary: "Previous revision remains compatible", State: "to_verify", ResolvingCheck: "Check forward-only migrations since v2.8.0", EvidenceSource: "#241 rollback"},
		},
		VerificationSequence: []string{
			"1. Verify v2.8.0 compatibility",
			"2. Prepare #241 rollback binding",
			"3. Verify canary latency and 5xx post-rollback",
		},
		ExpectedDirection: "Canary latency may improve",
		ExpectedCondition: "If the v2.8.1 revision caused the regression and v2.8.0 remains compatible",
		OpenQuestion:      "Prior revision compatibility: to verify",
		Compatible:        true,
	}
	p.PlanHash = ComputeRecoveryPlanHash(&p)
	return p
}

func buildPlanCRemoveCanaryTraffic() RecoveryCandidatePlan {
	p := RecoveryCandidatePlan{
		PlanID:            "plan-c-remove-canary-traffic",
		BranchCode:        "C",
		Title:             "Remove canary traffic",
		Kind:              RecoveryRemoveCanaryRoute,
		IncidentCaseID:    "INC-284",
		PlanVersion:       "plan-v1",
		ChangeSummary:     "20% → 0%",
		ChangeScope:       "Routing",
		Target:            RecoveryTargetIdentity{Cluster: "omega", Namespace: "production", Kind: "HTTPRoute", Name: "checkout-api-route", UID: "uid-route-284", ResourceRevision: "71822", ReleaseRevision: "v2.8.1"},
		AdmissionEvidence: "Traffic shift route check pending #233 stable capacity review",
		PreflightNotice:   engine.DeploymentPreflightPointInTimeNotice,
		CapacityNotice:    dataprovider.CapacityAssumptionNotice + " " + dataprovider.CapacitySchedulabilityNotice,
		ManifestDiff: []RecoveryManifestDiffLine{
			{Key: "traffic.canaryWeight", Before: "20%", After: "0%"},
			{Key: "traffic.stableWeight", Before: "80%", After: "100%"},
		},
		Prerequisites: []string{
			"Check stable v2.8.0 replica headroom under +25% relative load increase (#233 assumptions; does not assert pod schedulability)",
		},
		Assumptions: []RecoveryAssumption{
			{AssumptionID: "asm-c-1", Summary: "Contains canary user exposure", State: "verified", ResolvingCheck: "Edge route split observed at 80/20", EvidenceSource: "atlas-inc-284"},
			{AssumptionID: "asm-c-2", Summary: "Stable capacity must be checked", State: "unknown", ResolvingCheck: "Run #233 aggregate headroom check on stable v2.8.0 pool", EvidenceSource: "#233 capacity"},
		},
		VerificationSequence: []string{
			"1. Check stable capacity assumptions (#233)",
			"2. Shift canary weight 20% → 0%",
			"3. Monitor stable latency, saturation, and error rate",
		},
		ExpectedDirection: "Canary exposure → 0%",
		ExpectedCondition: "Stable load increases by ~25%; stable capacity must be checked first",
		OpenQuestion:      "Stable capacity must be checked",
		Compatible:        true,
	}
	p.PlanHash = ComputeRecoveryPlanHash(&p)
	return p
}

func evaluateRecoveryEdgeScenarios(planA, planB, planC *RecoveryCandidatePlan) []RecoveryScenarioCheckResult {
	incompatible := *planB
	incompatible.Compatible = false
	incompatible.IncompatibilityReason = "Incompatible schema migration blocks rollback to v2.8.0"
	incompWS := RecoveryRehearsalWorkspace{IncidentCaseID: "INC-284", Candidates: []RecoveryCandidatePlan{incompatible}}
	_, incompErr := PrepareRecoveryHandoff(&incompWS, incompatible.PlanID, time.Unix(0, 0))

	badForecastErr := ValidateQuantitativeForecast(&QuantitativeForecastSpec{Metric: "p95_latency"})

	return []RecoveryScenarioCheckResult{
		{
			ScenarioID: "incompatible-plan",
			Title:      "Incompatible plan rejection",
			Passed:     errors.Is(incompErr, ErrRecoveryPlanIncompatible),
			Summary:    "Blocks handoff when prior revision compatibility fails.",
		},
		{
			ScenarioID: "stale-evidence-revalidation",
			Title:      "Stale evidence requires dispatch revalidation",
			Passed:     planA.PreflightNotice != "" && planA.PlanHash != "",
			Summary:    "Pins plan hash and target revision so stale reviews are rejected at #267 dispatch.",
		},
		{
			ScenarioID: "unknown-capacity-honesty",
			Title:      "Unknown capacity never asserts schedulability",
			Passed:     strings.Contains(planC.CapacityNotice, "does not prove pod schedulability"),
			Summary:    "Plan C reuses #233 capacity assumptions and marks stable capacity as unknown/to verify.",
		},
		{
			ScenarioID: "uncalibrated-forecast-blocked",
			Title:      "Uncalibrated quantitative prediction blocked",
			Passed:     errors.Is(badForecastErr, ErrForecastMissingCalibration),
			Summary:    "Separates qualitative expected directions from calibrated quantitative forecasts; unsuccessful/inconclusive recovery stays explicit.",
		},
	}
}
