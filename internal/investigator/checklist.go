package investigator

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
)

const (
	// DefaultEvidenceStalenessAge marks attached proof stale after one hour without
	// silently refreshing or overwriting the recorded capture.
	DefaultEvidenceStalenessAge = time.Hour

	// RunbookChecklistScopeNotice states the strict operational boundary for F19.
	RunbookChecklistScopeNotice = "Evidence-linked runbook checklist only: checklist progress, observed proof, operator attestation, and executed operational actions remain distinct. No arbitrary command runner, approval bypass, or automatic remediation is permitted."
)

// StepVerificationState captures the observed verification status of one step.
type StepVerificationState string

const (
	StepVerificationPending    StepVerificationState = "pending"
	StepVerificationInProgress StepVerificationState = "in_progress"
	StepVerificationVerified   StepVerificationState = "verified"
	StepVerificationBlocked    StepVerificationState = "blocked"
	StepVerificationFailed     StepVerificationState = "failed"
)

// StepAttestationState captures human operator attestation strictly separate from observed proof.
type StepAttestationState string

const (
	StepAttestationNotAttested StepAttestationState = "not_attested"
	StepAttestationAttested    StepAttestationState = "attested"
	StepAttestationRejected    StepAttestationState = "rejected"
)

// StepActionState tracks whether a separate maintained operational workflow was linked or run.
type StepActionState string

const (
	StepActionNone              StepActionState = "none"
	StepActionLinkedWorkflow    StepActionState = "linked_workflow"
	StepActionExternalCompleted StepActionState = "external_completed"
)

// CohortEvidenceMetric captures structured numerator/denominator cohort rates (e.g. 400 / 100,000 = 0.4%).
type CohortEvidenceMetric struct {
	Label        string  `json:"label"`
	Failures     int64   `json:"failures"`
	Requests     int64   `json:"requests"`
	ErrorPercent float64 `json:"errorPercent"`
}

// AttachedStepEvidence is an immutable proof snapshot attached to a checklist step.
// Its source, window, revision, and capture time are preserved verbatim even after becoming stale.
type AttachedStepEvidence struct {
	EvidenceID    string                 `json:"evidenceId"`
	Source        string                 `json:"source"`
	Window        string                 `json:"window,omitempty"`
	Revision      string                 `json:"revision,omitempty"`
	CapturedAt    time.Time              `json:"capturedAt"`
	AttachedBy    string                 `json:"attachedBy,omitempty"`
	AttachedAt    time.Time              `json:"attachedAt"`
	Summary       string                 `json:"summary"`
	Detail        string                 `json:"detail,omitempty"`
	ResourceURL   string                 `json:"resourceUrl,omitempty"`
	CohortMetrics []CohortEvidenceMetric `json:"cohortMetrics,omitempty"`
}

// EvaluatedStepEvidence pairs immutable attached proof with live staleness evaluation.
type EvaluatedStepEvidence struct {
	Attached    AttachedStepEvidence `json:"attached"`
	Stale       bool                 `json:"stale"`
	StaleReason string               `json:"staleReason,omitempty"`
}

// ChecklistStep represents one ordered, versioned procedure step.
type ChecklistStep struct {
	StepID             string                 `json:"stepId"`
	Order              int32                  `json:"order"`
	Title              string                 `json:"title"`
	Instruction        string                 `json:"instruction,omitempty"`
	Owner              string                 `json:"owner,omitempty"`
	RequiresApproval   bool                   `json:"requiresApproval,omitempty"`
	ApprovalResolved   bool                   `json:"approvalResolved,omitempty"`
	ApprovalResolvedBy string                 `json:"approvalResolvedBy,omitempty"`
	ApprovalResolvedAt time.Time              `json:"approvalResolvedAt,omitempty"`
	VerificationState  StepVerificationState  `json:"verificationState"`
	VerificationTime   time.Time              `json:"verificationTime,omitempty"`
	VerificationActor  string                 `json:"verificationActor,omitempty"`
	BlockedReason      string                 `json:"blockedReason,omitempty"`
	ObservedCondition  string                 `json:"observedCondition,omitempty"`
	AttestationState   StepAttestationState   `json:"attestationState"`
	AttestedBy         string                 `json:"attestedBy,omitempty"`
	AttestedAt         time.Time              `json:"attestedAt,omitempty"`
	AttestationNote    string                 `json:"attestationNote,omitempty"`
	ActionState        StepActionState        `json:"actionState"`
	ActionResourceURL  string                 `json:"actionResourceUrl,omitempty"`
	ActionSummary      string                 `json:"actionSummary,omitempty"`
	ResourceKind       string                 `json:"resourceKind,omitempty"`
	ResourceName       string                 `json:"resourceName,omitempty"`
	ResourceNamespace  string                 `json:"resourceNamespace,omitempty"`
	Evidence           []AttachedStepEvidence `json:"evidence,omitempty"`
}

// RunbookChecklistRecord is the durable, versioned persisted form of an investigation checklist.
type RunbookChecklistRecord struct {
	Namespace         string          `json:"namespace"`
	Application       string          `json:"application"`
	Project           string          `json:"project"`
	ChecklistID       string          `json:"checklistId"`
	Title             string          `json:"title"`
	FindingID         string          `json:"findingId,omitempty"`
	FindingTitle      string          `json:"findingTitle,omitempty"`
	Owner             string          `json:"owner,omitempty"`
	DefinitionVersion uint32          `json:"definitionVersion"`
	Revision          uint32          `json:"revision"`
	Steps             []ChecklistStep `json:"steps"`
	CreatedAt         time.Time       `json:"createdAt"`
	UpdatedAt         time.Time       `json:"updatedAt"`
	UpdatedBy         string          `json:"updatedBy,omitempty"`
}

// ChecklistCounts summarizes step verification, attestation, and stale-evidence totals.
type ChecklistCounts struct {
	Verified      int32 `json:"verified"`
	InProgress    int32 `json:"inProgress"`
	Blocked       int32 `json:"blocked"`
	Pending       int32 `json:"pending"`
	Failed        int32 `json:"failed"`
	Attested      int32 `json:"attested"`
	StaleEvidence int32 `json:"staleEvidence"`
}

// EvaluatedChecklistStep pairs a stored step with live staleness evaluation on its evidence.
type EvaluatedChecklistStep struct {
	Step                ChecklistStep           `json:"step"`
	EvaluatedEvidence   []EvaluatedStepEvidence `json:"evaluatedEvidence,omitempty"`
	HasStaleEvidence    bool                    `json:"hasStaleEvidence"`
	VerificationBlocked bool                    `json:"verificationBlocked"`
}

// EvaluatedRunbookChecklist is the complete read-only view served to console and CLI callers.
type EvaluatedRunbookChecklist struct {
	Record       RunbookChecklistRecord   `json:"record"`
	LiveRevision string                   `json:"liveRevision,omitempty"`
	Steps        []EvaluatedChecklistStep `json:"steps"`
	Counts       ChecklistCounts          `json:"counts"`
	ObservedAt   time.Time                `json:"observedAt"`
	ScopeNotice  string                   `json:"scopeNotice"`
}

// SeedChecklistFromFinding turns an Investigator Finding and its Playbook strings
// into a versioned durable checklist without conflating observed evidence with operator attestation.
func SeedChecklistFromFinding(
	app *pipelinesv1alpha1.Application,
	finding *Finding,
	actor string,
	now time.Time,
) RunbookChecklistRecord {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	appRev := resolveAppLiveRevision(app)
	steps := make([]ChecklistStep, 0, max(1, len(finding.Playbook)))
	if len(finding.Playbook) == 0 {
		steps = append(steps, ChecklistStep{
			StepID:            "step-01",
			Order:             1,
			Title:             "Confirm impact and inspect finding evidence",
			Instruction:       finding.Description,
			VerificationState: StepVerificationPending,
			AttestationState:  StepAttestationNotAttested,
			ActionState:       StepActionNone,
		})
	} else {
		for _, line := range finding.Playbook {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			order := safeInt32Checklist(len(steps) + 1)
			requiresApproval := strings.Contains(strings.ToLower(trimmed), "rollback") ||
				strings.Contains(strings.ToLower(trimmed), "approve")
			vState := StepVerificationPending
			blockedReason := ""
			if requiresApproval {
				vState = StepVerificationBlocked
				blockedReason = "Owner approval required"
			}
			steps = append(steps, ChecklistStep{
				StepID:            fmt.Sprintf("step-%02d", order),
				Order:             order,
				Title:             trimmed,
				Instruction:       trimmed,
				RequiresApproval:  requiresApproval,
				VerificationState: vState,
				BlockedReason:     blockedReason,
				AttestationState:  StepAttestationNotAttested,
				ActionState:       StepActionNone,
			})
		}
	}

	// Attach the finding's existing observed evidence to step 1 while leaving attestation unattested.
	if len(steps) > 0 && len(finding.Evidence) > 0 {
		attached := make([]AttachedStepEvidence, 0, len(finding.Evidence))
		for idx, ev := range finding.Evidence {
			attached = append(attached, AttachedStepEvidence{
				EvidenceID: deriveEvidenceID(finding.ID, ev.Source, ev.Summary, idx),
				Source:     ev.Source,
				Window:     "at investigation capture",
				Revision:   appRev,
				CapturedAt: now,
				AttachedBy: actor,
				AttachedAt: now,
				Summary:    ev.Summary,
			})
		}
		steps[0].Evidence = attached
		steps[0].ObservedCondition = finding.Evidence[0].Summary
	}

	return RunbookChecklistRecord{
		Namespace:         app.Namespace,
		Application:       app.Name,
		Project:           app.Spec.Project,
		ChecklistID:       deriveChecklistID(app.Namespace, app.Name, finding.ID, now),
		Title:             firstNonEmptyChecklist(finding.Title, "Investigation runbook checklist"),
		FindingID:         finding.ID,
		FindingTitle:      finding.Title,
		DefinitionVersion: 1,
		Revision:          1,
		Steps:             steps,
		CreatedAt:         now,
		UpdatedAt:         now,
		UpdatedBy:         actor,
	}
}

// ValidateChecklistStepMutation enforces separation of states and refuses approval bypasses.
func ValidateChecklistStepMutation(step *ChecklistStep) error {
	if step == nil {
		return errors.New("checklist step is required")
	}
	if strings.TrimSpace(step.StepID) == "" || strings.TrimSpace(step.Title) == "" {
		return errors.New("checklist step requires stepId and title")
	}
	if step.RequiresApproval && !step.ApprovalResolved {
		if step.VerificationState == StepVerificationVerified {
			return fmt.Errorf("step %q requires owner approval before it can be marked verified (approval bypass is not permitted)", step.Title)
		}
		if step.VerificationState == "" || step.VerificationState == StepVerificationPending {
			step.VerificationState = StepVerificationBlocked
			step.BlockedReason = firstNonEmptyChecklist(step.BlockedReason, "Owner approval required")
		}
	}
	normalizeChecklistStepStates(step)
	return nil
}

func normalizeChecklistStepStates(step *ChecklistStep) {
	if step.VerificationState == "" {
		step.VerificationState = StepVerificationPending
	}
	if step.AttestationState == "" {
		step.AttestationState = StepAttestationNotAttested
	}
	if step.ActionState == "" {
		step.ActionState = StepActionNone
	}
}

// ComputeChecklistDefinitionFingerprint hashes step IDs/titles/instructions/approval rules so
// editing step definitions increments DefinitionVersion while status/evidence updates do not.
func ComputeChecklistDefinitionFingerprint(steps []ChecklistStep) string {
	var b strings.Builder
	for i := range steps {
		s := &steps[i]
		fmt.Fprintf(&b, "%d|%s|%s|%s|%t\n", s.Order, s.StepID, strings.TrimSpace(s.Title), strings.TrimSpace(s.Instruction), s.RequiresApproval)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:12])
}

// EvaluateRunbookChecklist computes live evidence staleness and step counts without
// silently refreshing or altering any recorded proof snapshot.
func EvaluateRunbookChecklist(
	rec *RunbookChecklistRecord,
	liveApp *pipelinesv1alpha1.Application,
	now time.Time,
	maxEvidenceAge time.Duration,
) EvaluatedRunbookChecklist {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	if maxEvidenceAge <= 0 {
		maxEvidenceAge = DefaultEvidenceStalenessAge
	}

	liveRev := resolveAppLiveRevision(liveApp)
	evalSteps := make([]EvaluatedChecklistStep, 0, len(rec.Steps))
	var counts ChecklistCounts

	for i := range rec.Steps {
		step := rec.Steps[i]
		evalEv, stepStale := evaluateStepEvidenceList(step.Evidence, liveRev, now, maxEvidenceAge)
		if stepStale {
			counts.StaleEvidence++
		}
		tallyStepCounts(&step, &counts)

		evalSteps = append(evalSteps, EvaluatedChecklistStep{
			Step:                step,
			EvaluatedEvidence:   evalEv,
			HasStaleEvidence:    stepStale,
			VerificationBlocked: step.RequiresApproval && !step.ApprovalResolved,
		})
	}

	return EvaluatedRunbookChecklist{
		Record:       *rec,
		LiveRevision: liveRev,
		Steps:        evalSteps,
		Counts:       counts,
		ObservedAt:   now,
		ScopeNotice:  RunbookChecklistScopeNotice,
	}
}

func evaluateStepEvidenceList(
	evidence []AttachedStepEvidence,
	liveRev string,
	now time.Time,
	maxAge time.Duration,
) (out []EvaluatedStepEvidence, anyStale bool) {
	out = make([]EvaluatedStepEvidence, 0, len(evidence))
	for i := range evidence {
		ev := evidence[i]
		stale, reason := checkEvidenceStaleness(&ev, liveRev, now, maxAge)
		if stale {
			anyStale = true
		}
		evCopy := ev
		evCopy.CohortMetrics = slices.Clone(ev.CohortMetrics)
		out = append(out, EvaluatedStepEvidence{
			Attached:    evCopy,
			Stale:       stale,
			StaleReason: reason,
		})
	}
	return out, anyStale
}

func checkEvidenceStaleness(
	ev *AttachedStepEvidence,
	liveRev string,
	now time.Time,
	maxAge time.Duration,
) (stale bool, reason string) {
	if ev.Revision != "" && liveRev != "" && ev.Revision != liveRev {
		return true, fmt.Sprintf("Application revision changed from %s to %s; recorded proof is preserved verbatim without silent refresh.", ev.Revision, liveRev)
	}
	if !ev.CapturedAt.IsZero() && now.Sub(ev.CapturedAt) > maxAge {
		ageMins := int(now.Sub(ev.CapturedAt).Minutes())
		return true, fmt.Sprintf("Captured %d minutes ago (exceeds %d-minute freshness threshold); recorded proof is preserved verbatim.", ageMins, int(maxAge.Minutes()))
	}
	return false, ""
}

func tallyStepCounts(step *ChecklistStep, counts *ChecklistCounts) {
	switch step.VerificationState {
	case StepVerificationVerified:
		counts.Verified++
	case StepVerificationInProgress:
		counts.InProgress++
	case StepVerificationBlocked:
		counts.Blocked++
	case StepVerificationFailed:
		counts.Failed++
	case StepVerificationPending:
		counts.Pending++
	default:
		counts.Pending++
	}
	if step.AttestationState == StepAttestationAttested {
		counts.Attested++
	}
}

func resolveAppLiveRevision(app *pipelinesv1alpha1.Application) string {
	if app == nil {
		return ""
	}
	return firstNonEmptyChecklist(app.Status.SourceRevision, app.Status.Revision, app.Spec.Source.Revision)
}

func deriveChecklistID(ns, app, findingID string, now time.Time) string {
	seed := fmt.Sprintf("%s|%s|%s|%d", ns, app, findingID, now.UnixNano())
	sum := sha256.Sum256([]byte(seed))
	return "chk-" + hex.EncodeToString(sum[:6])
}

func deriveEvidenceID(scope, source, summary string, idx int) string {
	seed := fmt.Sprintf("%s|%s|%s|%d", scope, source, summary, idx)
	sum := sha256.Sum256([]byte(seed))
	return "ev-" + hex.EncodeToString(sum[:6])
}

func firstNonEmptyChecklist(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func safeInt32Checklist(n int) int32 {
	if n < 0 {
		return 0
	}
	if n > 1<<30 {
		return 1 << 30
	}
	return int32(n)
}
