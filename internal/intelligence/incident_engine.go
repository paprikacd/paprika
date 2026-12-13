package intelligence

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/benebsworth/paprika/internal/workflows"
)

// ValidateIncidentCase enforces structural, epistemic, and revision invariants for #269.
func ValidateIncidentCase(c *IncidentCase) error {
	if err := validateIncidentCore(c); err != nil {
		return err
	}
	evIndex, err := indexAndValidateEvidence(c.Evidence)
	if err != nil {
		return err
	}
	hypIndex, err := validateHypotheses(c.Hypotheses, evIndex)
	if err != nil {
		return err
	}
	if c.LeadingHypothesisID != "" {
		if _, ok := hypIndex[c.LeadingHypothesisID]; !ok {
			return fmt.Errorf("%w: leading_hypothesis_id %q not found", ErrInvalidIncidentCase, c.LeadingHypothesisID)
		}
	}
	return validateRevisions(c.Revisions)
}

func validateIncidentCore(c *IncidentCase) error {
	if c == nil {
		return fmt.Errorf("%w: case is required", ErrInvalidIncidentCase)
	}
	if strings.TrimSpace(c.CaseID) == "" {
		return fmt.Errorf("%w: case_id is required", ErrInvalidIncidentCase)
	}
	if strings.TrimSpace(c.Scope.Namespace) == "" || strings.TrimSpace(c.Scope.Application) == "" {
		return fmt.Errorf("%w: scope.namespace and scope.application are required", ErrInvalidIncidentCase)
	}
	if c.WindowStart.IsZero() || c.WindowEndExclusive.IsZero() || !c.WindowEndExclusive.After(c.WindowStart) {
		return fmt.Errorf("%w: valid time bounds (window_end > window_start) are required", ErrInvalidIncidentCase)
	}
	return nil
}

func indexAndValidateEvidence(items []IncidentEvidenceRef) (map[string]*IncidentEvidenceRef, error) {
	evIndex := make(map[string]*IncidentEvidenceRef, len(items))
	for i := range items {
		ev := &items[i]
		if strings.TrimSpace(ev.EvidenceID) == "" {
			return nil, fmt.Errorf("%w: evidence item missing evidence_id", ErrInvalidIncidentCase)
		}
		if _, dup := evIndex[ev.EvidenceID]; dup {
			return nil, fmt.Errorf("%w: duplicate evidence_id %q", ErrInvalidIncidentCase, ev.EvidenceID)
		}
		evIndex[ev.EvidenceID] = ev
	}
	return evIndex, nil
}

func validateHypotheses(hyps []Hypothesis, evIndex map[string]*IncidentEvidenceRef) (map[string]*Hypothesis, error) {
	hypIndex := make(map[string]*Hypothesis, len(hyps))
	for i := range hyps {
		h := &hyps[i]
		if err := validateOneHypothesis(h, evIndex); err != nil {
			return nil, err
		}
		hypIndex[h.HypothesisID] = h
	}
	return hypIndex, nil
}

func validateOneHypothesis(h *Hypothesis, evIndex map[string]*IncidentEvidenceRef) error {
	if strings.TrimSpace(h.HypothesisID) == "" {
		return fmt.Errorf("%w: hypothesis missing hypothesis_id", ErrInvalidIncidentCase)
	}
	if !isValidHypothesisState(h.State) {
		return fmt.Errorf("%w: invalid hypothesis state %q on %q", ErrInvalidIncidentCase, h.State, h.HypothesisID)
	}
	if err := validateHypothesisExecutions(h); err != nil {
		return err
	}
	return validateHypothesisEvidenceLinks(h, evIndex)
}

func validateHypothesisExecutions(h *Hypothesis) error {
	for i := range h.TestExecutions {
		exec := &h.TestExecutions[i]
		if (exec.Status == TestStatusPending || exec.Status == TestStatusRunning) && exec.CountsAsSupport {
			return fmt.Errorf("%w: execution %q on %q", ErrPendingTestPromotedAsSupport, exec.ExecutionID, h.HypothesisID)
		}
	}
	return nil
}

func validateHypothesisEvidenceLinks(h *Hypothesis, evIndex map[string]*IncidentEvidenceRef) error {
	for _, evID := range h.SupportingEvidenceIDs {
		ev, ok := evIndex[evID]
		if !ok {
			return fmt.Errorf("%w: hypothesis %q references unknown supporting evidence %q", ErrInvalidIncidentCase, h.HypothesisID, evID)
		}
		if ev.State == EvidencePending || ev.State == EvidenceMissing {
			return fmt.Errorf("%w: evidence %q is %q and cannot appear as completed supporting evidence on %q", ErrPendingTestPromotedAsSupport, evID, ev.State, h.HypothesisID)
		}
	}
	for _, evID := range h.ContradictingEvidenceIDs {
		if _, ok := evIndex[evID]; !ok {
			return fmt.Errorf("%w: hypothesis %q references unknown contradicting evidence %q", ErrInvalidIncidentCase, h.HypothesisID, evID)
		}
	}
	return nil
}

func validateRevisions(revs []HypothesisRevision) error {
	for i := range revs {
		rev := &revs[i]
		if rev.Revision <= 0 {
			return fmt.Errorf("%w: revision index %d must be positive", ErrInvalidIncidentCase, i)
		}
		if i > 0 && rev.Revision <= revs[i-1].Revision {
			return fmt.Errorf("%w: revisions must strictly increase", ErrInvalidIncidentCase)
		}
		if rev.LeadingChanged && strings.TrimSpace(rev.MaterialChangeReason) == "" {
			return fmt.Errorf("%w: revision %d changed leading hypothesis without explanation", ErrMissingMaterialChangeReason, rev.Revision)
		}
	}
	return nil
}

func isValidHypothesisState(st HypothesisState) bool {
	switch st {
	case StateObserved, StateInferred, StatePending, StateDisproved:
		return true
	default:
		return false
	}
}

// ComputeRevisionDigest creates a deterministic SHA-256 digest over a hypothesis revision snapshot.
func ComputeRevisionDigest(rev *HypothesisRevision) string {
	if rev == nil {
		return ""
	}
	copyRev := *rev
	copyRev.Digest = ""
	raw, err := json.Marshal(copyRev)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// SnapshotKnownEvidenceIDs returns sorted IDs of all non-pending/non-missing evidence currently known on the case.
func SnapshotKnownEvidenceIDs(c *IncidentCase) []string {
	ids := make([]string, 0, len(c.Evidence))
	for i := range c.Evidence {
		ev := &c.Evidence[i]
		if ev.State == EvidencePending || ev.State == EvidenceMissing {
			continue
		}
		ids = append(ids, ev.EvidenceID)
	}
	sort.Strings(ids)
	return ids
}

// AppendCaseRevision records a new immutable revision preserving the evidence known at this point
// and explaining any material change in the leading hypothesis.
func AppendCaseRevision(c *IncidentCase, actor, reason string, now time.Time) (HypothesisRevision, error) {
	if c == nil {
		return HypothesisRevision{}, fmt.Errorf("%w: case is required", ErrInvalidIncidentCase)
	}
	var prevLeading string
	var nextRev int32 = 1
	if len(c.Revisions) > 0 {
		last := &c.Revisions[len(c.Revisions)-1]
		prevLeading = last.LeadingHypothesisID
		nextRev = last.Revision + 1
	}
	leadingChanged := prevLeading != "" && prevLeading != c.LeadingHypothesisID
	trimmedReason := strings.TrimSpace(reason)
	if leadingChanged && trimmedReason == "" {
		return HypothesisRevision{}, ErrMissingMaterialChangeReason
	}
	if trimmedReason == "" {
		trimmedReason = "Recorded investigation state"
	}

	snapshots := make([]HypothesisRevisionSnapshot, 0, len(c.Hypotheses))
	for i := range c.Hypotheses {
		h := &c.Hypotheses[i]
		snapshots = append(snapshots, HypothesisRevisionSnapshot{
			HypothesisID:             h.HypothesisID,
			Title:                    h.Title,
			State:                    h.State,
			SupportLevel:             h.SupportLevel,
			SupportingEvidenceIDs:    slices.Clone(h.SupportingEvidenceIDs),
			ContradictingEvidenceIDs: slices.Clone(h.ContradictingEvidenceIDs),
		})
	}

	rev := HypothesisRevision{
		Revision:                    nextRev,
		RecordedAt:                  now.UTC(),
		Actor:                       fallbackString(actor, "system"),
		LeadingHypothesisID:         c.LeadingHypothesisID,
		PreviousLeadingHypothesisID: prevLeading,
		LeadingChanged:              leadingChanged,
		MaterialChangeReason:        trimmedReason,
		KnownEvidenceIDs:            SnapshotKnownEvidenceIDs(c),
		HypothesisStates:            snapshots,
	}
	rev.Digest = ComputeRevisionDigest(&rev)
	c.Revisions = append(c.Revisions, rev)
	c.CurrentRevision = rev.Revision
	c.UpdatedAt = now.UTC()
	recomputeCaseCounters(c)
	return rev, nil
}

// DispatchHypothesisTest validates that the requested test action is registered in the #263 action
// catalog, is strictly non-mutating, and targets only the incident's scope. It records a pending
// execution that CANNOT appear as completed supporting evidence.
func DispatchHypothesisTest(
	c *IncidentCase,
	in *DispatchHypothesisTestInput,
	catalog map[string]workflows.ActionVersion,
	now time.Time,
) (HypothesisTestExecution, error) {
	if c == nil || in == nil {
		return HypothesisTestExecution{}, fmt.Errorf("%w: case and input are required", ErrInvalidIncidentCase)
	}
	hypIdx := findHypothesisIndex(c, in.HypothesisID)
	if hypIdx < 0 {
		return HypothesisTestExecution{}, fmt.Errorf("%w: %q", ErrUnknownHypothesis, in.HypothesisID)
	}
	params := resolveDispatchTestParams(&c.Hypotheses[hypIdx], in)

	act, err := verifyDiagnosticAction(catalog, params.actionID, params.actionVersion)
	if err != nil {
		return HypothesisTestExecution{}, err
	}
	if err := validateTargetWithinIncidentScope(&c.Scope, &params.targetScope); err != nil {
		return HypothesisTestExecution{}, err
	}

	execID := fmt.Sprintf("htest-%s-%d", c.CaseID, countAllTestExecutions(c)+1)
	agentTaskID := strings.TrimSpace(in.AgentTaskID)
	if agentTaskID == "" {
		agentTaskID = "agent-" + execID
	}
	resolvedVersion := "v" + strconv.Itoa(int(act.Version))
	exec := HypothesisTestExecution{
		ExecutionID:     execID,
		HypothesisID:    in.HypothesisID,
		TestID:          params.testID,
		ActionID:        act.Spec.ActionID,
		ActionVersion:   resolvedVersion,
		AgentTaskID:     agentTaskID,
		TargetScope:     params.targetScope,
		Status:          TestStatusPending,
		DispatchedBy:    fallbackString(in.Actor, "operator"),
		DispatchedAt:    now.UTC(),
		ResultSummary:   "Scoped read-only diagnostic test dispatched; pending completion (excluded from supporting evidence).",
		CountsAsSupport: false,
	}
	c.Hypotheses[hypIdx].TestExecutions = append(c.Hypotheses[hypIdx].TestExecutions, exec)
	reason := fmt.Sprintf("Dispatched scoped diagnostic test %s@%s for hypothesis %s (pending; excluded from supporting evidence)", act.Spec.ActionID, resolvedVersion, in.HypothesisID)
	if _, err := AppendCaseRevision(c, exec.DispatchedBy, reason, now); err != nil {
		return HypothesisTestExecution{}, err
	}
	return exec, nil
}

type resolvedDispatchParams struct {
	actionID      string
	actionVersion string
	testID        string
	targetScope   IncidentScope
}

func resolveDispatchTestParams(h *Hypothesis, in *DispatchHypothesisTestInput) resolvedDispatchParams {
	p := resolvedDispatchParams{
		actionID:      strings.TrimSpace(in.ActionID),
		actionVersion: strings.TrimSpace(in.ActionVersion),
		testID:        strings.TrimSpace(in.TestID),
		targetScope:   in.TargetScope,
	}
	if spec := h.NextDiscriminatingTest; spec != nil {
		p.actionID = fallbackString(p.actionID, spec.ActionID)
		p.actionVersion = fallbackString(p.actionVersion, spec.ActionVersion)
		p.testID = fallbackString(p.testID, spec.TestID)
		if p.targetScope.Namespace == "" && p.targetScope.Application == "" {
			p.targetScope = spec.TargetScope
		}
	}
	if p.testID == "" {
		p.testID = fmt.Sprintf("test-%s-%d", in.HypothesisID, len(h.TestExecutions)+1)
	}
	return p
}

func verifyDiagnosticAction(catalog map[string]workflows.ActionVersion, actionID, actionVersion string) (workflows.ActionVersion, error) {
	act, ok := lookupRegisteredAction(catalog, actionID, actionVersion)
	if !ok {
		return workflows.ActionVersion{}, fmt.Errorf("%w: %s@%s", ErrActionNotRegistered, actionID, actionVersion)
	}
	if act.Spec.EffectType != workflows.EffectRead && act.Spec.EffectType != workflows.EffectCompute && act.Spec.EffectType != workflows.EffectPlan {
		return workflows.ActionVersion{}, fmt.Errorf("%w: action %s@v%d has effect type %q", ErrMutatingActionForbidden, act.Spec.ActionID, act.Version, act.Spec.EffectType)
	}
	return act, nil
}

// RecordHypothesisTestOutcome transitions a dispatched hypothesis test to completed, failed, or
// inconclusive, optionally attaching observed evidence and updating the leading hypothesis with an
// explicit revision explanation.
func RecordHypothesisTestOutcome(
	c *IncidentCase,
	in *RecordHypothesisTestOutcomeInput,
	now time.Time,
) (HypothesisTestExecution, error) {
	if c == nil || in == nil {
		return HypothesisTestExecution{}, fmt.Errorf("%w: case and input are required", ErrInvalidIncidentCase)
	}
	hyp, exec, err := locateTestExecution(c, in.HypothesisID, in.ExecutionID)
	if err != nil {
		return HypothesisTestExecution{}, err
	}
	if isPendingStatus(in.Status) && in.SupportsHypothesis {
		return HypothesisTestExecution{}, ErrPendingTestPromotedAsSupport
	}

	exec.Status = in.Status
	exec.ResultSummary = strings.TrimSpace(in.ResultSummary)
	if isTerminalTestStatus(in.Status) {
		exec.CompletedAt = now.UTC()
	}

	if err := applyProducedTestEvidence(c, hyp, exec, in, now); err != nil {
		return HypothesisTestExecution{}, err
	}
	if err := applyLeadingHypothesisShift(c, in.NewLeadingID, in.MaterialChangeReason); err != nil {
		return HypothesisTestExecution{}, err
	}

	reason := fallbackString(in.MaterialChangeReason, fmt.Sprintf("Recorded %s outcome for test %s on hypothesis %s", in.Status, exec.ExecutionID, in.HypothesisID))
	if _, err := AppendCaseRevision(c, fallbackString(in.Actor, "operator"), reason, now); err != nil {
		return HypothesisTestExecution{}, err
	}
	return *exec, nil
}

func isPendingStatus(st TestExecutionStatus) bool {
	return st == TestStatusPending || st == TestStatusRunning
}

func isTerminalTestStatus(st TestExecutionStatus) bool {
	return st == TestStatusCompleted || st == TestStatusFailed || st == TestStatusInconclusive
}

func locateTestExecution(c *IncidentCase, hypothesisID, executionID string) (*Hypothesis, *HypothesisTestExecution, error) {
	hypIdx := findHypothesisIndex(c, hypothesisID)
	if hypIdx < 0 {
		return nil, nil, fmt.Errorf("%w: %q", ErrUnknownHypothesis, hypothesisID)
	}
	hyp := &c.Hypotheses[hypIdx]
	for i := range hyp.TestExecutions {
		if hyp.TestExecutions[i].ExecutionID == executionID {
			return hyp, &hyp.TestExecutions[i], nil
		}
	}
	return nil, nil, fmt.Errorf("%w: %q", ErrUnknownTestExecution, executionID)
}

func applyProducedTestEvidence(
	c *IncidentCase,
	hyp *Hypothesis,
	exec *HypothesisTestExecution,
	in *RecordHypothesisTestOutcomeInput,
	now time.Time,
) error {
	if in.ProducedEvidence == nil {
		exec.CountsAsSupport = false
		return nil
	}
	ev, err := normalizeProducedEvidence(in.ProducedEvidence, in.Status, in.SupportsHypothesis, now)
	if err != nil {
		return err
	}
	upsertEvidenceRef(c, &ev)
	exec.ProducedEvidenceID = ev.EvidenceID
	if in.Status != TestStatusCompleted {
		exec.CountsAsSupport = false
		return nil
	}
	linkCompletedTestEvidence(hyp, exec, ev.EvidenceID, in.SupportsHypothesis, in.ContradictsHypothesis)
	return nil
}

func normalizeProducedEvidence(raw *IncidentEvidenceRef, status TestExecutionStatus, supports bool, now time.Time) (IncidentEvidenceRef, error) {
	ev := *raw
	if ev.ObservedAt.IsZero() {
		ev.ObservedAt = now.UTC()
	}
	if ev.State == "" {
		ev.State = EvidenceMissing
		if status == TestStatusCompleted {
			ev.State = EvidenceObserved
		}
	}
	if supports && (ev.State == EvidencePending || ev.State == EvidenceMissing) {
		return IncidentEvidenceRef{}, ErrPendingTestPromotedAsSupport
	}
	return ev, nil
}

func linkCompletedTestEvidence(hyp *Hypothesis, exec *HypothesisTestExecution, evidenceID string, supports, contradicts bool) {
	if supports {
		exec.CountsAsSupport = true
		if !slices.Contains(hyp.SupportingEvidenceIDs, evidenceID) {
			hyp.SupportingEvidenceIDs = append(hyp.SupportingEvidenceIDs, evidenceID)
		}
	}
	if contradicts {
		if !slices.Contains(hyp.ContradictingEvidenceIDs, evidenceID) {
			hyp.ContradictingEvidenceIDs = append(hyp.ContradictingEvidenceIDs, evidenceID)
		}
		if len(hyp.SupportingEvidenceIDs) == 0 {
			hyp.State = StateDisproved
			hyp.SupportLevel = SupportDisproved
		}
	}
}

func applyLeadingHypothesisShift(c *IncidentCase, newLeadingID, reason string) error {
	trimmed := strings.TrimSpace(newLeadingID)
	if trimmed == "" || trimmed == c.LeadingHypothesisID {
		return nil
	}
	if findHypothesisIndex(c, trimmed) < 0 {
		return fmt.Errorf("%w: new leading %q", ErrUnknownHypothesis, trimmed)
	}
	if strings.TrimSpace(reason) == "" {
		return ErrMissingMaterialChangeReason
	}
	c.LeadingHypothesisID = trimmed
	for i := range c.Hypotheses {
		if c.Hypotheses[i].HypothesisID == trimmed {
			c.Hypotheses[i].SupportLevel = SupportLeading
		} else if c.Hypotheses[i].SupportLevel == SupportLeading {
			c.Hypotheses[i].SupportLevel = SupportWeak
		}
	}
	return nil
}

// DefaultDiagnosticActionCatalog returns the registered read-only diagnostic actions available for
// hypothesis tests, built atop #263's builtin action catalog plus #269 read-only comparators.
func DefaultDiagnosticActionCatalog(namespace, project string) map[string]workflows.ActionVersion {
	catalog := make(map[string]workflows.ActionVersion)
	builtins := workflows.BuiltinActions(namespace, project)
	for i := range builtins {
		rec := &builtins[i]
		for j := range rec.PublishedVersions {
			v := rec.PublishedVersions[j]
			verNum := strconv.Itoa(int(v.Version))
			catalog[actionCatalogKey(rec.ActionID, "v"+verNum)] = v
			catalog[actionCatalogKey(rec.ActionID, verNum)] = v
		}
	}
	diagnosticActions := []workflows.ActionVersion{
		{
			Version:   1,
			Immutable: true,
			Summary:   "Compares checkout connection-wait span duration between canary and stable revisions.",
			Spec: workflows.ActionContractSpec{
				ActionID:   "compare-connection-wait-by-revision",
				Title:      "Compare connection wait by revision",
				EffectType: workflows.EffectRead,
			},
		},
		{
			Version:   1,
			Immutable: true,
			Summary:   "Queries database CPU, active connections, lock waits, and query p95 across cohorts.",
			Spec: workflows.ActionContractSpec{
				ActionID:   "inspect-database-saturation",
				Title:      "Inspect database saturation and locks",
				EffectType: workflows.EffectRead,
			},
		},
		{
			Version:   1,
			Immutable: true,
			Summary:   "Measures pod-to-database RTT and packet retransmits separated by canary and stable cohorts.",
			Spec: workflows.ActionContractSpec{
				ActionID:   "compare-cross-az-network-rtt",
				Title:      "Compare pod-to-DB network RTT by revision",
				EffectType: workflows.EffectRead,
			},
		},
	}
	for i := range diagnosticActions {
		a := diagnosticActions[i]
		catalog[actionCatalogKey(a.Spec.ActionID, "v1")] = a
		catalog[actionCatalogKey(a.Spec.ActionID, "1")] = a
		catalog[actionCatalogKey(a.Spec.ActionID, "1.0.0")] = a
	}
	return catalog
}

// EvaluateIncidentCaseQuality measures unsupported claims, missed contradictions, unit integrity,
// population isolation, pending-test honesty, and revision integrity across one or more cases.
func EvaluateIncidentCaseQuality(cases []IncidentCase) IncidentQualityReport {
	metrics := IncidentQualityMetrics{
		EvaluatedCases:         clampIntToInt32(len(cases)),
		RevisionIntegrityValid: true,
	}
	var findings []IncidentQualityFinding

	for i := range cases {
		evaluateSingleCaseQuality(&cases[i], &metrics, &findings)
	}

	var primary IncidentCase
	if len(cases) > 0 {
		primary = cases[0]
	}
	passed := metrics.UnsupportedClaimsCount == 0 &&
		metrics.MissedContradictionsCount == 0 &&
		metrics.PendingPromotedAsSupportCount == 0 &&
		metrics.UnitPreservationViolations == 0 &&
		metrics.PopulationMixViolations == 0 &&
		metrics.RevisionIntegrityValid

	return IncidentQualityReport{
		FixtureCase: primary,
		Metrics:     metrics,
		Findings:    findings,
		Passed:      passed,
	}
}

func evaluateSingleCaseQuality(c *IncidentCase, metrics *IncidentQualityMetrics, findings *[]IncidentQualityFinding) {
	evIndex := make(map[string]*IncidentEvidenceRef, len(c.Evidence))
	for i := range c.Evidence {
		ev := &c.Evidence[i]
		evIndex[ev.EvidenceID] = ev
		evaluateEvidenceUnitAndPopulation(c.CaseID, ev, metrics, findings)
	}
	for i := range c.Hypotheses {
		evaluateHypothesisQuality(c.CaseID, &c.Hypotheses[i], evIndex, metrics, findings)
	}
	evaluateRevisionsQuality(c, metrics, findings)
}

func evaluateEvidenceUnitAndPopulation(caseID string, ev *IncidentEvidenceRef, metrics *IncidentQualityMetrics, findings *[]IncidentQualityFinding) {
	if ev.CohortComparison != nil {
		evaluateCohortReadings(caseID, ev.EvidenceID, ev.CohortComparison.Cohorts, metrics, findings)
	}
	if ev.Trace != nil && ev.Trace.HighlightUnit != "ms" && ev.Trace.HighlightUnit != "s" {
		metrics.UnitPreservationViolations++
		*findings = append(*findings, IncidentQualityFinding{
			CaseID:   caseID,
			Category: "unit_violation",
			Message:  fmt.Sprintf("trace evidence %s missing valid highlight unit", ev.EvidenceID),
		})
	}
}

func evaluateCohortReadings(caseID, evidenceID string, cohorts []CohortMetricReading, metrics *IncidentQualityMetrics, findings *[]IncidentQualityFinding) {
	seenPop := make(map[string]bool)
	for i := range cohorts {
		cohort := &cohorts[i]
		unit := strings.TrimSpace(cohort.LatencyUnit)
		if (unit != "s" && unit != "ms") || (unit == "s" && cohort.LatencyP95 >= 100) {
			metrics.UnitPreservationViolations++
			*findings = append(*findings, IncidentQualityFinding{
				CaseID:   caseID,
				Category: "unit_violation",
				Message:  fmt.Sprintf("evidence %s cohort %q invalid latency %.2f %q", evidenceID, cohort.Population, cohort.LatencyP95, unit),
			})
		}
		popKey := strings.ToLower(strings.TrimSpace(cohort.Population))
		if popKey == "" || seenPop[popKey] {
			metrics.PopulationMixViolations++
			*findings = append(*findings, IncidentQualityFinding{
				CaseID:   caseID,
				Category: "population_mix",
				Message:  fmt.Sprintf("evidence %s has missing or duplicate cohort population %q", evidenceID, cohort.Population),
			})
		}
		seenPop[popKey] = true
	}
}

func evaluateHypothesisQuality(
	caseID string,
	h *Hypothesis,
	evIndex map[string]*IncidentEvidenceRef,
	metrics *IncidentQualityMetrics,
	findings *[]IncidentQualityFinding,
) {
	metrics.TotalClaims++
	if h.SupportLevel == SupportLeading || h.State == StateObserved {
		evaluateLeadingSupport(caseID, h, evIndex, metrics, findings)
	}
	for i := range h.TestExecutions {
		exec := &h.TestExecutions[i]
		if (exec.Status == TestStatusPending || exec.Status == TestStatusRunning) && exec.CountsAsSupport {
			metrics.PendingPromotedAsSupportCount++
			*findings = append(*findings, IncidentQualityFinding{
				CaseID:       caseID,
				HypothesisID: h.HypothesisID,
				Category:     "pending_as_support",
				Message:      fmt.Sprintf("pending test %s counted as supporting evidence", exec.ExecutionID),
			})
		}
	}
	if (h.SupportLevel == SupportWeak || h.SupportLevel == SupportDisproved) && len(h.ContradictingEvidenceIDs) == 0 {
		metrics.MissedContradictionsCount++
		*findings = append(*findings, IncidentQualityFinding{
			CaseID:       caseID,
			HypothesisID: h.HypothesisID,
			Category:     "missed_contradiction",
			Message:      fmt.Sprintf("hypothesis %s is %s without linking its contradicting evidence", h.HypothesisID, h.SupportLevel),
		})
	}
}

func evaluateLeadingSupport(
	caseID string,
	h *Hypothesis,
	evIndex map[string]*IncidentEvidenceRef,
	metrics *IncidentQualityMetrics,
	findings *[]IncidentQualityFinding,
) {
	observedSupport := 0
	for _, evID := range h.SupportingEvidenceIDs {
		ev, ok := evIndex[evID]
		if !ok {
			metrics.UnsupportedClaimsCount++
			*findings = append(*findings, IncidentQualityFinding{
				CaseID:       caseID,
				HypothesisID: h.HypothesisID,
				Category:     "unsupported_claim",
				Message:      fmt.Sprintf("hypothesis %s cites non-existent evidence %q", h.HypothesisID, evID),
			})
			continue
		}
		if ev.State == EvidencePending || ev.State == EvidenceMissing {
			metrics.PendingPromotedAsSupportCount++
			*findings = append(*findings, IncidentQualityFinding{
				CaseID:       caseID,
				HypothesisID: h.HypothesisID,
				Category:     "pending_as_support",
				Message:      fmt.Sprintf("hypothesis %s cites %s evidence %q as completed support", h.HypothesisID, ev.State, evID),
			})
			continue
		}
		if ev.State == EvidenceObserved {
			observedSupport++
		}
	}
	if observedSupport == 0 {
		metrics.UnsupportedClaimsCount++
		*findings = append(*findings, IncidentQualityFinding{
			CaseID:       caseID,
			HypothesisID: h.HypothesisID,
			Category:     "unsupported_claim",
			Message:      fmt.Sprintf("leading/observed hypothesis %s has zero observed supporting evidence", h.HypothesisID),
		})
	}
}

func evaluateRevisionsQuality(c *IncidentCase, metrics *IncidentQualityMetrics, findings *[]IncidentQualityFinding) {
	if len(c.Revisions) == 0 {
		metrics.RevisionIntegrityValid = false
		*findings = append(*findings, IncidentQualityFinding{
			CaseID:   c.CaseID,
			Category: "revision_integrity",
			Message:  "case has no persisted hypothesis revisions",
		})
		return
	}
	for idx := range c.Revisions {
		rev := &c.Revisions[idx]
		if rev.LeadingChanged && strings.TrimSpace(rev.MaterialChangeReason) == "" {
			metrics.RevisionIntegrityValid = false
			*findings = append(*findings, IncidentQualityFinding{
				CaseID:   c.CaseID,
				Category: "revision_integrity",
				Message:  fmt.Sprintf("revision %d changed leading hypothesis without explanation", rev.Revision),
			})
		}
		if len(rev.KnownEvidenceIDs) == 0 {
			metrics.RevisionIntegrityValid = false
			*findings = append(*findings, IncidentQualityFinding{
				CaseID:   c.CaseID,
				Category: "revision_integrity",
				Message:  fmt.Sprintf("revision %d does not preserve known evidence IDs", rev.Revision),
			})
		}
		if idx > 0 && rev.Revision <= c.Revisions[idx-1].Revision {
			metrics.RevisionIntegrityValid = false
		}
	}
}

func actionCatalogKey(actionID, version string) string {
	return strings.TrimSpace(actionID) + "@" + strings.TrimSpace(version)
}

func lookupRegisteredAction(catalog map[string]workflows.ActionVersion, actionID, version string) (workflows.ActionVersion, bool) {
	if catalog == nil {
		return workflows.ActionVersion{}, false
	}
	v, ok := catalog[actionCatalogKey(actionID, version)]
	return v, ok
}

func validateTargetWithinIncidentScope(caseScope, targetScope *IncidentScope) error {
	if strings.TrimSpace(targetScope.Namespace) == "" || strings.TrimSpace(targetScope.Application) == "" {
		return fmt.Errorf("%w: target namespace and application are required", ErrHypothesisTestOutOfScope)
	}
	if targetScope.Namespace != caseScope.Namespace || targetScope.Application != caseScope.Application {
		return fmt.Errorf("%w: target %s/%s != incident %s/%s", ErrHypothesisTestOutOfScope, targetScope.Namespace, targetScope.Application, caseScope.Namespace, caseScope.Application)
	}
	if mismatchScopeField(caseScope.Project, targetScope.Project) {
		return fmt.Errorf("%w: target project %q != incident project %q", ErrHypothesisTestOutOfScope, targetScope.Project, caseScope.Project)
	}
	if mismatchScopeField(caseScope.Cluster, targetScope.Cluster) {
		return fmt.Errorf("%w: target cluster %q != incident cluster %q", ErrHypothesisTestOutOfScope, targetScope.Cluster, caseScope.Cluster)
	}
	return nil
}

func mismatchScopeField(expected, actual string) bool {
	return expected != "" && actual != "" && actual != expected
}

func findHypothesisIndex(c *IncidentCase, hypothesisID string) int {
	for i := range c.Hypotheses {
		if c.Hypotheses[i].HypothesisID == hypothesisID {
			return i
		}
	}
	return -1
}

func countAllTestExecutions(c *IncidentCase) int {
	total := 0
	for i := range c.Hypotheses {
		total += len(c.Hypotheses[i].TestExecutions)
	}
	return total
}

func upsertEvidenceRef(c *IncidentCase, ev *IncidentEvidenceRef) {
	for i := range c.Evidence {
		if c.Evidence[i].EvidenceID == ev.EvidenceID {
			c.Evidence[i] = *ev
			return
		}
	}
	c.Evidence = append(c.Evidence, *ev)
}

func recomputeCaseCounters(c *IncidentCase) {
	comparisons := 0
	for i := range c.Evidence {
		if c.Evidence[i].State == EvidenceObserved {
			comparisons++
		}
	}
	openQuestions := 0
	for i := range c.Hypotheses {
		h := &c.Hypotheses[i]
		if h.SupportLevel == SupportLeading && h.NextDiscriminatingTest != nil && !hasCompletedTest(h, h.NextDiscriminatingTest.TestID) {
			openQuestions++
		}
	}
	c.ComparisonsComplete = clampIntToInt32(comparisons)
	c.OpenQuestionsCount = clampIntToInt32(openQuestions)
}

func hasCompletedTest(h *Hypothesis, testID string) bool {
	for i := range h.TestExecutions {
		if h.TestExecutions[i].TestID == testID && h.TestExecutions[i].Status == TestStatusCompleted {
			return true
		}
	}
	return false
}

func fallbackString(val, fallback string) string {
	if trimmed := strings.TrimSpace(val); trimmed != "" {
		return trimmed
	}
	return fallback
}

func clampIntToInt32(n int) int32 {
	if n < 0 {
		return 0
	}
	if n > 1<<30 {
		return 1 << 30
	}
	return int32(n)
}
