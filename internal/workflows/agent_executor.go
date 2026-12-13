package workflows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/benebsworth/paprika/internal/investigator"
)

// ToolAuthorizeFunc enforces caller authorization server-side on every bounded agent dispatch.
type ToolAuthorizeFunc func(ctx context.Context, namespace, actionID string, version int32) error

// ToolExecuteFunc executes a permitted read/compute tool inside the bounded agent loop.
type ToolExecuteFunc func(ctx context.Context, req *AgentToolDispatchRequest) (resultJSON string, provenance string, err error)

// NewAgentTask initializes a bounded agent task pinning objective, allowed actions, scope,
// output schema, model config, and time/query/model/iteration budgets.
func NewAgentTask(spec *AgentTaskSpec, now time.Time) (*AgentTaskRecord, error) {
	if err := validateAgentTaskSpec(spec); err != nil {
		return nil, err
	}
	specCopy := *spec
	specCopy.AllowedActions = append([]PinnedActionRef(nil), spec.AllowedActions...)
	specCopy.OutputSchemaFields = append([]ActionFieldSpec(nil), spec.OutputSchemaFields...)
	if specCopy.OutputSchemaVersion <= 0 {
		specCopy.OutputSchemaVersion = 1
	}
	return &AgentTaskRecord{
		SchemaVersion: AgentTaskSchemaVersion,
		TaskID:        specCopy.TaskID,
		Revision:      1,
		Status:        AgentStatusRunning,
		Conclusion:    "In progress — awaiting bounded evidence collection.",
		Spec:          specCopy,
		Accounting: AgentBudgetAccounting{
			TotalDurationSeconds: specCopy.Budgets.MaxDurationSeconds,
			TotalToolQueries:     specCopy.Budgets.MaxToolQueries,
			TotalModelCalls:      specCopy.Budgets.MaxModelCalls,
			TotalIterations:      specCopy.Budgets.MaxIterations,
		},
		CreatedAt: now.UTC(),
		UpdatedAt: now.UTC(),
	}, nil
}

func validateAgentTaskSpec(spec *AgentTaskSpec) error {
	if spec == nil {
		return errors.New("agent task spec is required")
	}
	if strings.TrimSpace(spec.TaskID) == "" || strings.TrimSpace(spec.Objective) == "" {
		return errors.New("agent task requires taskId and objective")
	}
	if strings.TrimSpace(spec.EvidenceScope.Namespace) == "" || len(spec.AllowedActions) == 0 {
		return errors.New("agent task requires pinned evidenceScope.namespace and at least one allowed action version")
	}
	return validateAgentModelAndBudgets(&spec.ModelConfig, &spec.Budgets)
}

func validateAgentModelAndBudgets(mc *PinnedAgentConfig, b *AgentTaskBudgets) error {
	if strings.TrimSpace(mc.ModelID) == "" || strings.TrimSpace(mc.PromptDigest) == "" {
		return errors.New("agent task requires pinned modelConfig.modelId and promptDigest")
	}
	if b.MaxToolQueries <= 0 || b.MaxModelCalls <= 0 || b.MaxIterations <= 0 || b.MaxDurationSeconds <= 0 {
		return errors.New("agent task budgets (time, queries, model calls, iterations) must all be > 0")
	}
	return nil
}

// DispatchAgentTool enforces allowlist, scope, authorization, and budget limits server-side
// before running any tool. Untrusted documents or tool outputs cannot expand AllowedActions.
func DispatchAgentTool(
	ctx context.Context,
	rec *AgentTaskRecord,
	req *AgentToolDispatchRequest,
	authFn ToolAuthorizeFunc,
	execFn ToolExecuteFunc,
	now time.Time,
) (*AgentToolCallRecord, error) {
	if rec == nil || req == nil {
		return nil, errors.New("agent task and dispatch request are required")
	}
	if rec.Status == AgentStatusCancelled {
		return nil, ErrAgentTaskCancelled
	}
	call := newToolCallRecord(rec, req, now)

	if err := checkDispatchGates(ctx, rec, req, authFn, &call, now); err != nil {
		rec.ToolCalls = append(rec.ToolCalls, call)
		rec.UpdatedAt = now.UTC()
		return &call, err
	}

	rec.Accounting.SpentToolQueries++
	rec.Accounting.SpentIterations++
	start := now.UTC()
	resultJSON, provenance, execErr := execFn(ctx, req)
	call.DurationMs = max(time.Since(start).Milliseconds(), 1)
	call.Provenance = provenance
	if execErr != nil {
		call.Status = "failed"
		call.BlockedReason = execErr.Error()
		rec.ToolCalls = append(rec.ToolCalls, call)
		rec.UpdatedAt = now.UTC()
		return &call, execErr
	}
	call.Status = "succeeded"
	call.ResultJSON = resultJSON
	rec.ToolCalls = append(rec.ToolCalls, call)
	rec.UpdatedAt = now.UTC()
	return &call, nil
}

func newToolCallRecord(rec *AgentTaskRecord, req *AgentToolDispatchRequest, now time.Time) AgentToolCallRecord {
	sanitized := SanitizeReceipt(nil, req.Arguments, nil)
	argsBytes, err := json.Marshal(sanitized["arguments"])
	argsJSON := "{}"
	if err == nil {
		argsJSON = string(argsBytes)
	}
	return AgentToolCallRecord{
		CallID:        fmt.Sprintf("call-%s-%d", rec.TaskID, len(rec.ToolCalls)+1),
		Iteration:     rec.Accounting.SpentIterations + 1,
		ActionID:      req.ActionID,
		ActionVersion: req.ActionVersion,
		TargetRef:     req.TargetRef,
		ArgumentsJSON: argsJSON,
		RecordedAt:    now.UTC(),
	}
}

func checkDispatchGates(
	ctx context.Context,
	rec *AgentTaskRecord,
	req *AgentToolDispatchRequest,
	authFn ToolAuthorizeFunc,
	call *AgentToolCallRecord,
	now time.Time,
) error {
	if !isActionPinnedInAllowlist(rec.Spec.AllowedActions, req.ActionID, req.ActionVersion) {
		call.Status = "blocked_policy"
		call.BlockedReason = fmt.Sprintf("action %s@v%d is not in pinned allowlist (tool outputs cannot expand action set)", req.ActionID, req.ActionVersion)
		return fmt.Errorf("%w: %s@v%d", ErrActionNotAllowed, req.ActionID, req.ActionVersion)
	}
	if !isTargetInEvidenceScope(&rec.Spec.EvidenceScope, req.TargetNamespace, req.TargetCluster) {
		call.Status = "blocked_scope"
		call.BlockedReason = fmt.Sprintf("target (%s / %s) falls outside pinned evidence scope", req.TargetNamespace, req.TargetCluster)
		return fmt.Errorf("%w: namespace=%q cluster=%q", ErrScopeViolation, req.TargetNamespace, req.TargetCluster)
	}
	if authFn != nil {
		if err := authFn(ctx, req.TargetNamespace, req.ActionID, req.ActionVersion); err != nil {
			call.Status = "blocked_auth"
			call.BlockedReason = err.Error()
			return fmt.Errorf("%w: %w", ErrUnauthorizedDispatch, err)
		}
	}
	return checkRemainingBudgets(rec, call, now)
}

func checkRemainingBudgets(rec *AgentTaskRecord, call *AgentToolCallRecord, now time.Time) error {
	elapsed := int(now.UTC().Sub(rec.CreatedAt).Seconds())
	if elapsed > rec.Accounting.SpentDurationSeconds {
		rec.Accounting.SpentDurationSeconds = elapsed
	}
	if rec.Accounting.SpentToolQueries >= rec.Accounting.TotalToolQueries {
		markBudgetExhausted(rec, call, "query budget exhausted")
		return fmt.Errorf("%w: tool queries (%d/%d)", ErrBudgetExhausted, rec.Accounting.SpentToolQueries, rec.Accounting.TotalToolQueries)
	}
	if rec.Accounting.SpentIterations >= rec.Accounting.TotalIterations {
		markBudgetExhausted(rec, call, "iteration budget exhausted")
		return fmt.Errorf("%w: iterations (%d/%d)", ErrBudgetExhausted, rec.Accounting.SpentIterations, rec.Accounting.TotalIterations)
	}
	if rec.Accounting.SpentDurationSeconds >= rec.Accounting.TotalDurationSeconds {
		markBudgetExhausted(rec, call, "time budget exhausted")
		return fmt.Errorf("%w: time (%ds/%ds)", ErrBudgetExhausted, rec.Accounting.SpentDurationSeconds, rec.Accounting.TotalDurationSeconds)
	}
	return nil
}

// RecordAgentModelCall accounts one model inference call and stops cleanly on exhaustion
// while preserving all partial findings collected so far.
func RecordAgentModelCall(rec *AgentTaskRecord, now time.Time) error {
	if rec == nil {
		return errors.New("agent task is required")
	}
	if rec.Status == AgentStatusCancelled {
		return ErrAgentTaskCancelled
	}
	if rec.Accounting.SpentModelCalls >= rec.Accounting.TotalModelCalls {
		rec.Status = AgentStatusBudgetExhausted
		rec.PartialPreserved = true
		rec.Conclusion = fmt.Sprintf("Budget exhausted (%d/%d model calls); partial findings preserved.", rec.Accounting.SpentModelCalls, rec.Accounting.TotalModelCalls)
		rec.UpdatedAt = now.UTC()
		return fmt.Errorf("%w: model calls (%d/%d)", ErrBudgetExhausted, rec.Accounting.SpentModelCalls, rec.Accounting.TotalModelCalls)
	}
	rec.Accounting.SpentModelCalls++
	rec.UpdatedAt = now.UTC()
	return nil
}

// FinalizeAgentTask synthesizes honest status and conclusion from sources, hypotheses, evidence,
// and missing observations. Empty findings paired with failed/unavailable/partial/stale sources
// ALWAYS yield AgentStatusInconclusive and NEVER "All clear".
func FinalizeAgentTask(ctx context.Context, rec *AgentTaskRecord, now time.Time) {
	if rec == nil {
		return
	}
	rec.UpdatedAt = now.UTC()
	degradedSources := collectDegradedSources(rec.Sources)
	ensureMissingObservationsFromSources(rec, degradedSources)

	if rec.Status == AgentStatusCancelled || rec.Status == AgentStatusBudgetExhausted {
		rec.PartialPreserved = true
		if len(degradedSources) > 0 {
			rec.PlanRef = nil
		}
		return
	}
	if len(rec.Hypotheses) == 0 {
		finalizeEmptyHypothesisTask(ctx, rec, degradedSources)
		return
	}
	if hasOnlyStaleOrUnavailableSupport(rec) {
		rec.Status = AgentStatusInconclusive
		rec.PlanRef = nil
		rec.Conclusion = "Inconclusive: available evidence is stale or incomplete; collect fresh observations before acting."
		return
	}
	rec.Status = AgentStatusCompleted
	if strings.TrimSpace(rec.Conclusion) == "" || strings.HasPrefix(rec.Conclusion, "In progress") {
		rec.Conclusion = fmt.Sprintf("Recorded %d typed hypothesis(es) with %d supporting and %d conflicting evidence item(s).",
			len(rec.Hypotheses), len(rec.SupportingEvidence), len(rec.ConflictingEvidence))
	}
}

func finalizeEmptyHypothesisTask(ctx context.Context, rec *AgentTaskRecord, degradedSources []SourceCollectionStatus) {
	narrator := &investigator.DeterministicNarrator{}
	issues := make([]investigator.CollectionIssue, 0, len(degradedSources))
	for _, src := range degradedSources {
		issues = append(issues, investigator.CollectionIssue{Source: src.Source, State: string(src.State), Reason: src.ErrorMessage})
	}
	ev := make([]investigator.Evidence, 0, len(rec.SupportingEvidence))
	for i := range rec.SupportingEvidence {
		ev = append(ev, investigator.Evidence{Source: rec.SupportingEvidence[i].Source, Summary: rec.SupportingEvidence[i].Summary})
	}
	if report, err := narrator.NarrateWithCollectionHealth(ctx, nil, ev, issues); err == nil {
		rec.Conclusion = report.Summary
	}
	if len(degradedSources) > 0 || len(rec.SupportingEvidence) == 0 {
		rec.Status = AgentStatusInconclusive
		rec.PlanRef = nil
		return
	}
	rec.Status = AgentStatusCompleted
}

// RecordAcceptedDecision records an operator/workflow decision to be consumed on resume.
func RecordAcceptedDecision(rec *AgentTaskRecord, dec *AcceptedDecision, now time.Time) {
	if rec == nil || dec == nil {
		return
	}
	cp := *dec
	if cp.AcceptedAt.IsZero() {
		cp.AcceptedAt = now.UTC()
	}
	rec.AcceptedDecisions = append(rec.AcceptedDecisions, cp)
	rec.UpdatedAt = now.UTC()
}

// CancelAgentTask preserves partial findings on cancellation without clearing accounting.
func CancelAgentTask(rec *AgentTaskRecord, actor, reason string, now time.Time) {
	if rec == nil {
		return
	}
	rec.Status = AgentStatusCancelled
	rec.PartialPreserved = true
	rec.Conclusion = fmt.Sprintf("Cancelled by %s (%s); %d partial evidence item(s) and %d hypothesis(es) preserved.",
		defaultActor(actor), defaultString(reason, "operator cancel"), len(rec.SupportingEvidence)+len(rec.ConflictingEvidence), len(rec.Hypotheses))
	rec.UpdatedAt = now.UTC()
}

// ContinueAgentTask extends budgets without resetting prior spend, consumes accepted decisions,
// and creates an explicit new revision whenever objective, allowed actions, or evidence scope changes.
func ContinueAgentTask(existing *AgentTaskRecord, req *AgentContinuationRequest, now time.Time) (*AgentTaskRecord, error) {
	if existing == nil || req == nil {
		return nil, errors.New("existing agent task and continuation request are required")
	}
	next, err := cloneAgentTask(existing)
	if err != nil {
		return nil, err
	}

	changes := applyContinuationSpecChanges(&next.Spec, req)
	if len(changes) > 0 {
		next.ParentTaskID = existing.TaskID
		next.ParentRevision = existing.Revision
		next.Revision = existing.Revision + 1
		next.RevisionChangeNote = "Explicit continuation revision: " + strings.Join(changes, "; ")
	}

	// Add explicit continuation budget WITHOUT resetting prior Spent* counters!
	next.Accounting.TotalDurationSeconds += max(req.AdditionalBudgets.MaxDurationSeconds, 0)
	next.Accounting.TotalToolQueries += max(req.AdditionalBudgets.MaxToolQueries, 0)
	next.Accounting.TotalModelCalls += max(req.AdditionalBudgets.MaxModelCalls, 0)
	next.Accounting.TotalIterations += max(req.AdditionalBudgets.MaxIterations, 0)
	next.Accounting.ContinuationCount++

	for i := range next.AcceptedDecisions {
		next.AcceptedDecisions[i].ConsumedOnResume = true
	}
	next.Status = AgentStatusRunning
	next.UpdatedAt = now.UTC()
	return next, nil
}

func applyContinuationSpecChanges(spec *AgentTaskSpec, req *AgentContinuationRequest) []string {
	var changes []string
	if trimmed := strings.TrimSpace(req.NewObjective); trimmed != "" && trimmed != spec.Objective {
		spec.Objective = trimmed
		changes = append(changes, "objective changed")
	}
	if len(req.NewAllowedActions) > 0 {
		spec.AllowedActions = append([]PinnedActionRef(nil), req.NewAllowedActions...)
		changes = append(changes, "allowed action set changed")
	}
	if req.NewEvidenceScope != nil {
		spec.EvidenceScope = *req.NewEvidenceScope
		changes = append(changes, "evidence scope changed")
	}
	return changes
}

func markBudgetExhausted(rec *AgentTaskRecord, call *AgentToolCallRecord, reason string) {
	call.Status = "blocked_budget"
	call.BlockedReason = reason
	rec.Status = AgentStatusBudgetExhausted
	rec.PartialPreserved = true
	rec.Conclusion = fmt.Sprintf("Budget exhausted (%s); %d partial evidence item(s) preserved.", reason, len(rec.SupportingEvidence)+len(rec.ConflictingEvidence))
}

func isActionPinnedInAllowlist(allowlist []PinnedActionRef, actionID string, version int32) bool {
	for _, a := range allowlist {
		if a.ActionID == actionID && a.Version == version {
			return true
		}
	}
	return false
}

func isTargetInEvidenceScope(scope *AgentEvidenceScope, targetNS, targetCluster string) bool {
	if targetNS != "" {
		allowed := append([]string{scope.Namespace}, scope.AllowedNamespaces...)
		if !slices.Contains(allowed, targetNS) {
			return false
		}
	}
	if targetCluster != "" && len(scope.AllowedClusters) > 0 && !slices.Contains(scope.AllowedClusters, targetCluster) {
		return false
	}
	return true
}

func collectDegradedSources(sources []SourceCollectionStatus) []SourceCollectionStatus {
	out := make([]SourceCollectionStatus, 0)
	for _, s := range sources {
		if s.State != SourceStateOK {
			out = append(out, s)
		}
	}
	return out
}

func ensureMissingObservationsFromSources(rec *AgentTaskRecord, degraded []SourceCollectionStatus) {
	seen := make(map[string]bool, len(rec.MissingObservations))
	for _, m := range rec.MissingObservations {
		seen[m.Source] = true
	}
	for _, s := range degraded {
		if seen[s.Source] {
			continue
		}
		rec.MissingObservations = append(rec.MissingObservations, MissingObservation{
			Source: s.Source,
			State:  s.State,
			Reason: defaultString(s.ErrorMessage, "source reported "+string(s.State)),
			Impact: "Evidence from " + s.Source + " is unavailable or incomplete.",
		})
	}
}

func hasOnlyStaleOrUnavailableSupport(rec *AgentTaskRecord) bool {
	if len(rec.SupportingEvidence) == 0 {
		return false
	}
	for i := range rec.SupportingEvidence {
		if !rec.SupportingEvidence[i].Stale {
			return false
		}
	}
	return true
}

func cloneAgentTask(src *AgentTaskRecord) (*AgentTaskRecord, error) {
	raw, err := json.Marshal(src)
	if err != nil {
		return nil, fmt.Errorf("clone marshal agent task: %w", err)
	}
	var out AgentTaskRecord
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("clone unmarshal agent task: %w", err)
	}
	return &out, nil
}
