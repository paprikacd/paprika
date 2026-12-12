package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/analysis"
	"github.com/benebsworth/paprika/internal/rollout/hash"
)

const (
	// RolloutDecisionGovernanceNotice is the explicit non-authorization contract
	// attached to every rollout decision evidence view.
	RolloutDecisionGovernanceNotice = "Recorded decision for this release, stage, and policy. This is a stable, read-only record, not an authorization for a new action."

	// RolloutPolicyAnnotationKey optionally pins a human-readable policy ID on a Rollout.
	RolloutPolicyAnnotationKey = "paprika.io/rollout-policy"
	// RolloutReleaseAnnotationKey optionally binds a Release name on a Rollout.
	RolloutReleaseAnnotationKey = "paprika.io/release"
	// RolloutPromoteActorAnnotationKey records the authenticated principal that promoted a Rollout.
	RolloutPromoteActorAnnotationKey = "paprika.io/promote-by"
	// RolloutAbortActorAnnotationKey records the authenticated principal that aborted a Rollout.
	RolloutAbortActorAnnotationKey = "paprika.io/abort-by"
)

// RolloutPolicyIdentity computes a deterministic policy ID and SHA-256 hash
// covering the rollout's strategy, analysis, rollback policy, replicas, and target.
func RolloutPolicyIdentity(ro *rolloutsv1alpha1.Rollout) (policyID, policyHash string) {
	if ro == nil {
		return "rollout-policy-unknown", ""
	}
	payload := struct {
		Target         rolloutsv1alpha1.RolloutTarget   `json:"target"`
		Strategy       rolloutsv1alpha1.RolloutStrategy `json:"strategy"`
		RollbackPolicy *rolloutsv1alpha1.RollbackPolicy `json:"rollbackPolicy,omitempty"`
		Replicas       *int32                           `json:"replicas,omitempty"`
	}{
		Target:         ro.Spec.Target,
		Strategy:       ro.Spec.Strategy,
		RollbackPolicy: ro.Spec.RollbackPolicy,
		Replicas:       ro.Spec.Replicas,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		raw = []byte(ro.Spec.Strategy.Type)
	}
	sum := sha256.Sum256(raw)
	policyHash = hex.EncodeToString(sum[:])

	if v := strings.TrimSpace(ro.Labels[RolloutPolicyAnnotationKey]); v != "" {
		return v, policyHash
	}
	if v := strings.TrimSpace(ro.Annotations[RolloutPolicyAnnotationKey]); v != "" {
		return v, policyHash
	}
	return "rollout-policy-" + policyHash[:8], policyHash
}

// RolloutReleaseIdentity extracts stable release and pod-template revision
// identifiers for a Rollout.
func RolloutReleaseIdentity(ro *rolloutsv1alpha1.Rollout) (releaseName, releaseRevision string) {
	if ro == nil {
		return "", ""
	}
	releaseRevision = strings.TrimSpace(ro.Status.CurrentPodHash)
	if releaseRevision == "" {
		releaseRevision = hash.Template(ro.Spec.Template.PodTemplateSpec())
	}
	if v := strings.TrimSpace(ro.Labels["app.paprika.io/release"]); v != "" {
		return v, releaseRevision
	}
	if v := strings.TrimSpace(ro.Annotations[RolloutReleaseAnnotationKey]); v != "" {
		return v, releaseRevision
	}
	if releaseRevision != "" {
		short := releaseRevision
		if len(short) > 8 {
			short = short[:8]
		}
		return ro.Name + "-" + short, releaseRevision
	}
	return ro.Name, releaseRevision
}

// RolloutCanaryTrafficPercent returns the active canary traffic percentage for
// Canary rollouts (or 0 for non-canary strategies).
func RolloutCanaryTrafficPercent(ro *rolloutsv1alpha1.Rollout) int32 {
	if ro == nil || ro.Spec.Strategy.Type != "Canary" {
		return 0
	}
	if ro.Status.Phase == rolloutsv1alpha1.RolloutPhaseHealthy {
		return 100
	}
	if ro.Status.CurrentStepWeight > 0 {
		return ro.Status.CurrentStepWeight
	}
	if ro.Spec.Strategy.Canary != nil {
		idx := int(ro.Status.CurrentStepIndex)
		if idx >= 0 && idx < len(ro.Spec.Strategy.Canary.Steps) {
			return ro.Spec.Strategy.Canary.Steps[idx].SetWeight
		}
	}
	return 0
}

// RolloutStageLabel returns the concise human stage label bound into a receipt.
func RolloutStageLabel(ro *rolloutsv1alpha1.Rollout) string {
	if ro == nil {
		return ""
	}
	switch ro.Spec.Strategy.Type {
	case "Canary":
		return fmt.Sprintf("Canary — %d%% of traffic", RolloutCanaryTrafficPercent(ro))
	case "BlueGreen":
		return blueGreenStageLabel(ro)
	case "ABTest":
		return "A/B Test"
	case "Mirror":
		return mirrorStageLabel(ro.Spec.Strategy.Mirror)
	case "Rolling":
		return "Rolling"
	default:
		return ro.Spec.Strategy.Type
	}
}

func blueGreenStageLabel(ro *rolloutsv1alpha1.Rollout) string {
	if ro.Status.PromotedAt != nil || ro.Status.Phase == rolloutsv1alpha1.RolloutPhaseHealthy {
		return "BlueGreen — active"
	}
	return "BlueGreen — preview"
}

func mirrorStageLabel(m *rolloutsv1alpha1.MirrorStrategy) string {
	if m != nil {
		return fmt.Sprintf("Mirror — %d%% traffic", m.MirrorPercent)
	}
	return "Mirror"
}

// CheckEvidenceFromAnalysisResult converts an analysis check execution into
// typed RolloutCheckEvidence. Missing, stale, partial, errored, and inconclusive
// results always stay ineligible and never silently become Pass.
func CheckEvidenceFromAnalysisResult(
	check *rolloutsv1alpha1.AnalysisCheck,
	res *analysis.Result,
	now time.Time,
) rolloutsv1alpha1.RolloutCheckEvidence {
	name := strings.TrimSpace(check.Name)
	if name == "" {
		name = strings.TrimSpace(res.Name)
	}
	if name == "" {
		name = defaultRolloutCheckName(check)
	}

	authority := rolloutsv1alpha1.RolloutAuthorityAutomatedCheck
	if check.DryRun {
		authority = rolloutsv1alpha1.RolloutAuthorityDryRun
	}

	observedAt := metav1.NewTime(now.UTC())
	out := rolloutsv1alpha1.RolloutCheckEvidence{
		Name:       name,
		CheckType:  check.Type,
		Metric:     check.Metric,
		Unit:       check.Unit,
		Authority:  authority,
		DryRun:     check.DryRun,
		ObservedAt: &observedAt,
		Summary:    res.Message,
	}

	if res.Evidence == nil {
		if res.Passed {
			out.Outcome = rolloutsv1alpha1.RolloutCheckPass
		} else {
			out.Outcome = rolloutsv1alpha1.RolloutCheckFail
		}
		out.Eligible = true
		return normalizeCheckEvidence(&out)
	}

	applyTypedAnalysisEvidence(&out, res.Evidence, res.Passed)
	return normalizeCheckEvidence(&out)
}

func applyTypedAnalysisEvidence(out *rolloutsv1alpha1.RolloutCheckEvidence, ev *analysis.TypedEvidence, passed bool) {
	if ev.Metric != "" {
		out.Metric = ev.Metric
	}
	if ev.Unit != "" {
		out.Unit = ev.Unit
	}
	out.ThresholdOperator = ev.ThresholdOperator
	out.ThresholdValue = cloneFloat64Ptr(ev.ThresholdValue)
	out.ThresholdDisplay = ev.ThresholdDisplay
	out.ObservedValue = cloneFloat64Ptr(ev.ObservedValue)
	out.BaselineValue = cloneFloat64Ptr(ev.BaselineValue)
	out.Samples = ev.Samples
	out.Failures = ev.Failures
	out.MinSamples = ev.MinSamples
	out.CoveragePercent = cloneFloat64Ptr(ev.CoveragePercent)
	out.MinCoveragePercent = cloneFloat64Ptr(ev.MinCoveragePercent)
	out.WindowSeconds = ev.WindowSeconds
	out.MaxStalenessSeconds = ev.MaxStalenessSeconds
	out.FreshnessSeconds = cloneInt64Ptr(ev.FreshnessSeconds)
	out.Source = ev.Source
	out.Outcome = parseCheckOutcome(ev.Outcome, passed)
	out.Eligible = ev.Eligible
	out.IneligibleReason = ev.IneligibleReason
	if !ev.ObservedAt.IsZero() {
		ts := metav1.NewTime(ev.ObservedAt.UTC())
		out.ObservedAt = &ts
	}
}

// BuildReadyReplicasCheck emits typed ReplicaSet readiness evidence from
// Rollout status observations.
func BuildReadyReplicasCheck(ro *rolloutsv1alpha1.Rollout, now time.Time) rolloutsv1alpha1.RolloutCheckEvidence {
	desired := desiredReplicasForRollout(ro)
	observedAt := metav1.NewTime(now.UTC())
	freshZero := int64(0)
	source := readyReplicasSource(ro)

	if ro == nil || (ro.Status.StableRS == "" && ro.Status.CanaryRS == "") {
		threshold := float64(desired)
		cov := 0.0
		return rolloutsv1alpha1.RolloutCheckEvidence{
			Name:              "Ready replicas",
			CheckType:         "readiness",
			Metric:            "ready_replicas",
			Unit:              "replicas",
			ThresholdOperator: ">=",
			ThresholdValue:    &threshold,
			CoveragePercent:   &cov,
			FreshnessSeconds:  &freshZero,
			Source:            source,
			Outcome:           rolloutsv1alpha1.RolloutCheckMissing,
			Authority:         rolloutsv1alpha1.RolloutAuthorityAutomatedCheck,
			Eligible:          false,
			IneligibleReason:  "no ReplicaSet readiness has been observed yet",
			ObservedAt:        &observedAt,
			Summary:           "ReplicaSet readiness is not yet observed.",
		}
	}

	ready, targetDesired := observedReadyReplicas(ro, desired)
	threshold := float64(targetDesired)
	observed := float64(ready)
	cov := 100.0
	outcome := rolloutsv1alpha1.RolloutCheckFail
	summary := fmt.Sprintf("Observed %d of %d ready replicas (threshold >= %d).", ready, targetDesired, targetDesired)
	if ready >= targetDesired {
		outcome = rolloutsv1alpha1.RolloutCheckPass
		summary = fmt.Sprintf("Observed %d of %d ready replicas.", ready, targetDesired)
	}
	return rolloutsv1alpha1.RolloutCheckEvidence{
		Name:              "Ready replicas",
		CheckType:         "readiness",
		Metric:            "ready_replicas",
		Unit:              "replicas",
		ThresholdOperator: ">=",
		ThresholdValue:    &threshold,
		ObservedValue:     &observed,
		Samples:           int64(targetDesired),
		Failures:          int64(maxInt32(targetDesired-ready, 0)),
		CoveragePercent:   &cov,
		FreshnessSeconds:  &freshZero,
		Source:            source,
		Outcome:           outcome,
		Authority:         rolloutsv1alpha1.RolloutAuthorityAutomatedCheck,
		Eligible:          true,
		ObservedAt:        &observedAt,
		Summary:           summary,
	}
}

func desiredReplicasForRollout(ro *rolloutsv1alpha1.Rollout) int32 {
	if ro != nil && ro.Spec.Replicas != nil && *ro.Spec.Replicas > 0 {
		return *ro.Spec.Replicas
	}
	return 1
}

func readyReplicasSource(ro *rolloutsv1alpha1.Rollout) string {
	if ro == nil {
		return "replicaset"
	}
	if ro.Status.CanaryRS != "" {
		return ro.Status.CanaryRS
	}
	if ro.Status.StableRS != "" {
		return ro.Status.StableRS
	}
	return "replicaset"
}

func observedReadyReplicas(ro *rolloutsv1alpha1.Rollout, desired int32) (ready, targetDesired int32) {
	if ro.Spec.Strategy.Type == "BlueGreen" && ro.Status.CanaryRS != "" && ro.Status.PromotedAt == nil {
		targetDesired = desired
		if bg := ro.Spec.Strategy.BlueGreen; bg != nil && bg.PreviewReplicaCount != nil && *bg.PreviewReplicaCount > 0 {
			targetDesired = *bg.PreviewReplicaCount
		}
		return ro.Status.CanaryReadyReplicas, targetDesired
	}
	total := ro.Status.StableReadyReplicas + ro.Status.CanaryReadyReplicas
	if total > desired {
		total = desired
	}
	return total, desired
}

type checkTally struct {
	passed, failed, ineligible, dryRun int32
	failedNames, ineligibleNames       []string
}

func tallyRolloutChecks(checks []rolloutsv1alpha1.RolloutCheckEvidence) ([]rolloutsv1alpha1.RolloutCheckEvidence, checkTally) {
	normalized := make([]rolloutsv1alpha1.RolloutCheckEvidence, 0, len(checks))
	var t checkTally
	for i := range checks {
		c := normalizeCheckEvidence(&checks[i])
		normalized = append(normalized, c)
		if c.DryRun || c.Authority == rolloutsv1alpha1.RolloutAuthorityDryRun {
			t.dryRun++
			continue
		}
		switch c.Outcome {
		case rolloutsv1alpha1.RolloutCheckPass:
			t.passed++
		case rolloutsv1alpha1.RolloutCheckFail:
			t.failed++
			t.failedNames = append(t.failedNames, c.Name)
		case rolloutsv1alpha1.RolloutCheckMissing,
			rolloutsv1alpha1.RolloutCheckStale,
			rolloutsv1alpha1.RolloutCheckPartial,
			rolloutsv1alpha1.RolloutCheckError,
			rolloutsv1alpha1.RolloutCheckInconclusive:
			t.ineligible++
			t.ineligibleNames = append(t.ineligibleNames, fmt.Sprintf("%s (%s)", c.Name, c.Outcome))
		}
	}
	return normalized, t
}

// EvaluateRolloutDecision evaluates typed check evidence into a durable
// RolloutDecisionReceipt, enforcing fail-closed semantics on ineligible
// evidence and keeping automated, human, and dry-run authorities distinct.
func EvaluateRolloutDecision(
	ro *rolloutsv1alpha1.Rollout,
	checks []rolloutsv1alpha1.RolloutCheckEvidence,
	actor string,
	now time.Time,
) rolloutsv1alpha1.RolloutDecisionReceipt {
	normalized, tally := tallyRolloutChecks(checks)

	authority := rolloutsv1alpha1.RolloutAuthorityAutomatedCheck
	if tally.passed+tally.failed+tally.ineligible == 0 && tally.dryRun > 0 {
		authority = rolloutsv1alpha1.RolloutAuthorityDryRun
	}

	outcome, reason, message := classifyDecisionTally(tally, authority)
	if strings.TrimSpace(actor) == "" {
		actor = "rollout-controller"
	}
	return buildDecisionReceipt(
		ro, normalized, outcome, authority, actor, reason, message,
		tally.passed, tally.failed, tally.ineligible, tally.dryRun, now,
	)
}

func classifyDecisionTally(
	tally checkTally,
	authority rolloutsv1alpha1.RolloutDecisionAuthority,
) (outcome rolloutsv1alpha1.RolloutDecisionOutcome, reason, message string) {
	switch {
	case tally.failed > 0:
		return rolloutsv1alpha1.RolloutDecisionBlocked, "CheckFailed",
			fmt.Sprintf("Blocked by failing check(s): %s.", strings.Join(tally.failedNames, ", "))
	case tally.ineligible > 0:
		return rolloutsv1alpha1.RolloutDecisionInconclusive, "IneligibleEvidence",
			fmt.Sprintf("Cannot pass with ineligible evidence: %s.", strings.Join(tally.ineligibleNames, ", "))
	case authority == rolloutsv1alpha1.RolloutAuthorityDryRun:
		return rolloutsv1alpha1.RolloutDecisionAllowed, "DryRunOnly",
			fmt.Sprintf("Recorded %d advisory dry-run check(s); no authoritative check blocked.", tally.dryRun)
	case tally.passed == 0:
		return rolloutsv1alpha1.RolloutDecisionInconclusive, "NoChecksEvaluated",
			"No checks were evaluated; cannot record an authoritative pass."
	default:
		return rolloutsv1alpha1.RolloutDecisionAllowed, "AllChecksPassed",
			fmt.Sprintf("All %d authoritative checks passed.", tally.passed)
	}
}

// BuildHumanRolloutDecisionReceipt creates a durable human-authority receipt
// (for PromoteRollout or AbortRollout) bound to the live release and policy.
func BuildHumanRolloutDecisionReceipt(
	ro *rolloutsv1alpha1.Rollout,
	outcome rolloutsv1alpha1.RolloutDecisionOutcome,
	actor, reason, message string,
	checks []rolloutsv1alpha1.RolloutCheckEvidence,
	now time.Time,
) rolloutsv1alpha1.RolloutDecisionReceipt {
	normalized, tally := tallyRolloutChecks(checks)
	passed, failed, ineligible, dryRun := tally.passed, tally.failed, tally.ineligible, tally.dryRun

	if strings.TrimSpace(actor) == "" {
		actor = "authenticated-operator"
	}
	observedAt := metav1.NewTime(now.UTC())
	freshZero := int64(0)
	approvalOutcome := rolloutsv1alpha1.RolloutCheckPass
	checkName := "Human promotion approval"
	if outcome == rolloutsv1alpha1.RolloutDecisionAborted {
		approvalOutcome = rolloutsv1alpha1.RolloutCheckFail
		checkName = "Human rollout abort"
	}
	normalized = append(normalized, rolloutsv1alpha1.RolloutCheckEvidence{
		Name:             checkName,
		CheckType:        "approval",
		Metric:           "operator_decision",
		FreshnessSeconds: &freshZero,
		Source:           "actor:" + actor,
		Outcome:          approvalOutcome,
		Authority:        rolloutsv1alpha1.RolloutAuthorityHumanApproval,
		Eligible:         true,
		ObservedAt:       &observedAt,
		Summary:          message,
	})
	if approvalOutcome == rolloutsv1alpha1.RolloutCheckPass {
		passed++
	} else {
		failed++
	}

	return buildDecisionReceipt(
		ro,
		normalized,
		outcome,
		rolloutsv1alpha1.RolloutAuthorityHumanApproval,
		actor,
		reason,
		message,
		passed,
		failed,
		ineligible,
		dryRun,
		now,
	)
}

func buildDecisionReceipt(
	ro *rolloutsv1alpha1.Rollout,
	checks []rolloutsv1alpha1.RolloutCheckEvidence,
	outcome rolloutsv1alpha1.RolloutDecisionOutcome,
	authority rolloutsv1alpha1.RolloutDecisionAuthority,
	actor, reason, message string,
	passed, failed, ineligible, dryRun int32,
	now time.Time,
) rolloutsv1alpha1.RolloutDecisionReceipt {
	releaseName, releaseRevision := RolloutReleaseIdentity(ro)
	policyID, policyHash := RolloutPolicyIdentity(ro)
	stage := RolloutStageLabel(ro)
	var stepIdx, weight int32
	if ro != nil {
		stepIdx = ro.Status.CurrentStepIndex
		weight = RolloutCanaryTrafficPercent(ro)
	}
	ts := now.UTC()
	idSeed := fmt.Sprintf("%s|%s|%d|%s|%s|%d", releaseRevision, policyHash, stepIdx, outcome, authority, ts.UnixNano())
	idSum := sha256.Sum256([]byte(idSeed))
	receiptID := fmt.Sprintf("rcpt-%d-%s", stepIdx, hex.EncodeToString(idSum[:4]))

	return rolloutsv1alpha1.RolloutDecisionReceipt{
		ID:               receiptID,
		ReleaseName:      releaseName,
		ReleaseRevision:  releaseRevision,
		Stage:            stage,
		StepIndex:        stepIdx,
		TrafficWeight:    weight,
		PolicyID:         policyID,
		PolicyHash:       policyHash,
		Outcome:          outcome,
		Authority:        authority,
		Actor:            actor,
		Reason:           reason,
		Message:          message,
		PassedChecks:     passed,
		FailedChecks:     failed,
		IneligibleChecks: ineligible,
		DryRunChecks:     dryRun,
		DecidedAt:        metav1.NewTime(ts),
		Checks:           checks,
	}
}

// AppendRolloutDecisionReceipt prepends receipt to status.DecisionReceipts with
// explicit bounded retention and consecutive-reconcile deduplication.
func AppendRolloutDecisionReceipt(
	status *rolloutsv1alpha1.RolloutStatus,
	receipt *rolloutsv1alpha1.RolloutDecisionReceipt,
	limit int32,
) bool {
	if status == nil || receipt == nil {
		return false
	}
	if limit <= 0 {
		limit = rolloutsv1alpha1.DefaultRolloutDecisionReceiptLimit
	}
	status.DecisionReceiptLimit = limit

	// Always retain human decisions; deduplicate consecutive identical automated
	// reconcile cycles so steady-state requeues do not evict meaningful history.
	if receipt.Authority != rolloutsv1alpha1.RolloutAuthorityHumanApproval && len(status.DecisionReceipts) > 0 {
		if receiptsEquivalent(&status.DecisionReceipts[0], receipt) {
			return false
		}
	}

	next := make([]rolloutsv1alpha1.RolloutDecisionReceipt, 0, len(status.DecisionReceipts)+1)
	next = append(next, *receipt)
	next = append(next, status.DecisionReceipts...)

	if int32(len(next)) > limit { //nolint:gosec // bounded small ring buffer
		evicted := int64(len(next)) - int64(limit)
		status.DecisionReceiptsEvicted += evicted
		next = next[:limit]
	}
	status.DecisionReceipts = next
	if len(next) > 0 {
		oldest := next[len(next)-1].DecidedAt
		status.OldestRetainedDecisionAt = &oldest
	}
	return true
}

// ValidateReceiptMatchesLiveRollout checks whether a recorded receipt still
// matches the live Rollout's release revision and policy hash.
func ValidateReceiptMatchesLiveRollout(
	ro *rolloutsv1alpha1.Rollout,
	receipt *rolloutsv1alpha1.RolloutDecisionReceipt,
) (matches bool, reason string) {
	if ro == nil || receipt == nil {
		return false, "no rollout or decision receipt is available to validate"
	}
	_, liveRev := RolloutReleaseIdentity(ro)
	_, livePolicyHash := RolloutPolicyIdentity(ro)
	if receipt.ReleaseRevision != "" && liveRev != "" && receipt.ReleaseRevision != liveRev {
		return false, fmt.Sprintf("receipt release revision %q does not match live revision %q", receipt.ReleaseRevision, liveRev)
	}
	if receipt.PolicyHash != "" && livePolicyHash != "" && receipt.PolicyHash != livePolicyHash {
		return false, fmt.Sprintf("receipt policy hash %q does not match live policy %q", shortHash(receipt.PolicyHash), shortHash(livePolicyHash))
	}
	return true, ""
}

func receiptsEquivalent(a, b *rolloutsv1alpha1.RolloutDecisionReceipt) bool {
	if !receiptHeadersEquivalent(a, b) || len(a.Checks) != len(b.Checks) {
		return false
	}
	for i := range a.Checks {
		if !checksEquivalent(&a.Checks[i], &b.Checks[i]) {
			return false
		}
	}
	return true
}

func receiptHeadersEquivalent(a, b *rolloutsv1alpha1.RolloutDecisionReceipt) bool {
	return a.ReleaseRevision == b.ReleaseRevision &&
		a.PolicyHash == b.PolicyHash &&
		a.StepIndex == b.StepIndex &&
		a.TrafficWeight == b.TrafficWeight &&
		a.Outcome == b.Outcome &&
		a.Authority == b.Authority &&
		a.Actor == b.Actor
}

func checksEquivalent(ac, bc *rolloutsv1alpha1.RolloutCheckEvidence) bool {
	return ac.Name == bc.Name &&
		ac.Outcome == bc.Outcome &&
		ac.Authority == bc.Authority &&
		ac.Eligible == bc.Eligible &&
		ac.Samples == bc.Samples &&
		ac.Failures == bc.Failures &&
		floatPtrEqual(ac.ObservedValue, bc.ObservedValue)
}

func floatPtrEqual(a, b *float64) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return math.Abs(*a-*b) < 1e-9
}

func normalizeCheckEvidence(in *rolloutsv1alpha1.RolloutCheckEvidence) rolloutsv1alpha1.RolloutCheckEvidence {
	c := *in
	if c.DryRun {
		c.Authority = rolloutsv1alpha1.RolloutAuthorityDryRun
	}
	if c.Authority == "" {
		c.Authority = rolloutsv1alpha1.RolloutAuthorityAutomatedCheck
	}
	switch c.Outcome {
	case rolloutsv1alpha1.RolloutCheckPass:
		if !c.Eligible {
			c.Outcome = rolloutsv1alpha1.RolloutCheckInconclusive
			if c.IneligibleReason == "" {
				c.IneligibleReason = "check marked ineligible; cannot record Pass"
			}
		}
	case rolloutsv1alpha1.RolloutCheckFail:
		// Fail is valid whether eligible or not.
	case rolloutsv1alpha1.RolloutCheckMissing,
		rolloutsv1alpha1.RolloutCheckStale,
		rolloutsv1alpha1.RolloutCheckPartial,
		rolloutsv1alpha1.RolloutCheckError,
		rolloutsv1alpha1.RolloutCheckInconclusive:
		c.Eligible = false
	default:
		c.Outcome = rolloutsv1alpha1.RolloutCheckInconclusive
		c.Eligible = false
		if c.IneligibleReason == "" {
			c.IneligibleReason = "unknown check outcome; failing closed as Inconclusive"
		}
	}
	return c
}

func parseCheckOutcome(raw string, passed bool) rolloutsv1alpha1.RolloutCheckOutcome {
	switch raw {
	case analysis.OutcomePass:
		return rolloutsv1alpha1.RolloutCheckPass
	case analysis.OutcomeFail:
		return rolloutsv1alpha1.RolloutCheckFail
	case analysis.OutcomeMissing:
		return rolloutsv1alpha1.RolloutCheckMissing
	case analysis.OutcomeStale:
		return rolloutsv1alpha1.RolloutCheckStale
	case analysis.OutcomePartial:
		return rolloutsv1alpha1.RolloutCheckPartial
	case analysis.OutcomeError:
		return rolloutsv1alpha1.RolloutCheckError
	case analysis.OutcomeInconclusive:
		return rolloutsv1alpha1.RolloutCheckInconclusive
	default:
		if passed {
			return rolloutsv1alpha1.RolloutCheckPass
		}
		return rolloutsv1alpha1.RolloutCheckInconclusive
	}
}

func defaultRolloutCheckName(c *rolloutsv1alpha1.AnalysisCheck) string {
	switch c.Type {
	case "http":
		return "HTTP success rate"
	case "podMetrics":
		return defaultPodMetricName(c.Metric)
	case "prometheus":
		if c.Metric != "" {
			return c.Metric
		}
		return "Prometheus check"
	default:
		if c.Type != "" {
			return c.Type
		}
		return "Analysis check"
	}
}

func defaultPodMetricName(metric string) string {
	switch metric {
	case "errorRate":
		return "Pod error rate"
	case "restartRate":
		return "Pod restart rate"
	case "latencyP99":
		return "Pod latency p99"
	default:
		if metric != "" {
			return metric
		}
		return "Pod metrics"
	}
}

func cloneFloat64Ptr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

func cloneInt64Ptr(v *int64) *int64 {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

func maxInt32(a, b int32) int32 {
	if a > b {
		return a
	}
	return b
}

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}
