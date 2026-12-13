package intelligence

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// IncidentMemoryNonPredictionNotice separates historical outcomes from predictions about open incidents.
	IncidentMemoryNonPredictionNotice = "Recorded outcomes belong strictly to past incidents. A past recovery does not predict that the current open incident will recover under the same intervention."

	// IncidentMemoryAuthFilterNotice confirms unauthorized, restricted, or expired captures are excluded.
	IncidentMemoryAuthFilterNotice = "Restricted, expired, and unauthorized #221 captures are excluded before similarity ranking; incomplete retained evidence stays explicit."
)

// Sentinel errors for Incident Memory (#273).
var (
	ErrPrecedentNotFound = errors.New("precedent incident case not found or not authorized")
)

// PrecedentAnalogyStrength classifies whether a past case truly parallels the open incident.
type PrecedentAnalogyStrength string

const (
	AnalogyStrong      PrecedentAnalogyStrength = "strong"
	AnalogyWeakened    PrecedentAnalogyStrength = "weakened"
	AnalogyInvalidated PrecedentAnalogyStrength = "invalidated"
)

// PrecedentCaseRecord holds one retained historical incident capture evaluated for retrieval.
type PrecedentCaseRecord struct {
	CaseID               string                   `json:"caseId"`
	ClusterName          string                   `json:"clusterName"` // e.g. "Connection contention"
	Application          string                   `json:"application"`
	Status               string                   `json:"status"` // open | resolved
	ChangeSummary        string                   `json:"changeSummary"`
	ApplicationWait      string                   `json:"applicationWait"`
	DatabaseSummary      string                   `json:"databaseSummary"`
	AffectedCohort       string                   `json:"affectedCohort"`
	RecordedOutcome      string                   `json:"recordedOutcome"`
	SourceCaptureID      string                   `json:"sourceCaptureId"`
	EvidenceCompleteness string                   `json:"evidenceCompleteness"` // complete | partial | expired
	Restricted           bool                     `json:"restricted"`
	Expired              bool                     `json:"expired"`
	Authorized           bool                     `json:"authorized"`
	AnalogyStrength      PrecedentAnalogyStrength `json:"analogyStrength"`
	SimilarityScore      float64                  `json:"similarityScore"`
	MatchReasons         []string                 `json:"matchReasons"`
	MaterialDifferences  []string                 `json:"materialDifferences"`
	RecheckToday         []string                 `json:"recheckToday"`
	InterventionReceipt  string                   `json:"interventionReceipt"`
	ConfigDiffSummary    string                   `json:"configDiffSummary"`
	UsedPostHocOutcome   bool                     `json:"usedPostHocOutcome"` // Must remain false (no hindsight leakage)
}

// InvestigationTemplateDraft is an editable, unpublished #234/#266 template promoted from precedent.
type InvestigationTemplateDraft struct {
	TemplateID           string    `json:"templateId"`
	SourcePrecedentID    string    `json:"sourcePrecedentId"`
	Title                string    `json:"title"`
	Published            bool      `json:"published"`   // Always false on draft creation
	AutoEnabled          bool      `json:"autoEnabled"` // Always false on draft creation
	RequiredObservations []string  `json:"requiredObservations"`
	DecisionPoints       []string  `json:"decisionPoints"`
	EvidenceReferences   []string  `json:"evidenceReferences"`
	ChecklistOwnerRef    string    `json:"checklistOwnerRef"`
	WorkflowDraftOwner   string    `json:"workflowDraftOwner"`
	CreatedAt            time.Time `json:"createdAt"`
}

// IncidentMemoryQualityMetrics evaluates retrieval precision, missed differences, and hindsight hygiene.
type IncidentMemoryQualityMetrics struct {
	EvaluatedCandidates       int32 `json:"evaluatedCandidates"`
	ExcludedUnauthorizedCount int32 `json:"excludedUnauthorizedCount"`
	MissedDifferencesCount    int32 `json:"missedDifferencesCount"`
	HindsightLeakageCount     int32 `json:"hindsightLeakageCount"`
	ContrastINC219vsINC187OK  bool  `json:"contrastInc219VsInc187Ok"`
}

// IncidentMemoryWorkspace is the full #273 retrieval, comparison, and template promotion view.
type IncidentMemoryWorkspace struct {
	CurrentCaseID           string                       `json:"currentCaseId"`
	Scope                   IncidentScope                `json:"scope"`
	Headline                string                       `json:"headline"`
	ClusterCounts           map[string]int32             `json:"clusterCounts"`
	CurrentFingerprint      PrecedentCaseRecord          `json:"currentFingerprint"`
	RetrievedPrecedents     []PrecedentCaseRecord        `json:"retrievedPrecedents"`
	SelectedPrecedentID     string                       `json:"selectedPrecedentId"`
	ExcludedCount           int32                        `json:"excludedCount"`
	Quality                 IncidentMemoryQualityMetrics `json:"quality"`
	NonPredictionNotice     string                       `json:"nonPredictionNotice"`
	AuthorizationFilterNote string                       `json:"authorizationFilterNote"`
}

// BuildINC284IncidentMemory builds Study 13's precedent comparison for INC-284, contrasting
// strong analogy INC-219 against invalidated analogy INC-187 while filtering restricted/expired captures.
func BuildINC284IncidentMemory(selectedPrecedentID string) IncidentMemoryWorkspace {
	scope := IncidentScope{Namespace: "production", Project: "commerce", Application: "checkout-api", Environment: "production", Cluster: "omega"}
	current := PrecedentCaseRecord{
		CaseID: "INC-284", ClusterName: "Connection contention", Application: "checkout-api", Status: "open",
		ChangeSummary: "Pool 50 → 5", ApplicationWait: "730 ms", DatabaseSummary: "CPU 38% · query 24 ms",
		AffectedCohort: "Canary only", RecordedOutcome: "Open", SourceCaptureID: "cb-inc-284-1030",
		EvidenceCompleteness: "partial", Authorized: true,
	}
	authorized, excluded := FilterAuthorizedPrecedents(buildINC284RawPrecedentCandidates())
	if strings.TrimSpace(selectedPrecedentID) == "" && len(authorized) > 0 {
		selectedPrecedentID = authorized[0].CaseID
	}
	return IncidentMemoryWorkspace{
		CurrentCaseID: "INC-284",
		Scope:         scope,
		Headline:      "This pattern has appeared before.",
		ClusterCounts: map[string]int32{
			"Connection contention": 3,
			"Admission failures":    4,
			"Node pressure":         5,
			"Cache churn":           3,
		},
		CurrentFingerprint:      current,
		RetrievedPrecedents:     authorized,
		SelectedPrecedentID:     selectedPrecedentID,
		ExcludedCount:           excluded,
		Quality:                 EvaluateIncidentMemoryQuality(authorized, excluded),
		NonPredictionNotice:     IncidentMemoryNonPredictionNotice,
		AuthorizationFilterNote: IncidentMemoryAuthFilterNotice,
	}
}

func buildINC284RawPrecedentCandidates() []PrecedentCaseRecord {
	return []PrecedentCaseRecord{
		{
			CaseID: "INC-219", ClusterName: "Connection contention", Application: "checkout-api", Status: "resolved",
			ChangeSummary: "Pool 60 → 6", ApplicationWait: "690 ms", DatabaseSummary: "CPU 35% · query 22 ms",
			AffectedCohort: "Canary only", RecordedOutcome: "Pool restored · baseline in 9 min (historical record only)",
			SourceCaptureID: "cb-inc-219-retained", EvidenceCompleteness: "complete", Authorized: true,
			AnalogyStrength: AnalogyStrong, SimilarityScore: 0.93,
			MatchReasons: []string{
				"Pool reduced (DB_POOL_MAX 60 → 6 vs 50 → 5)",
				"Connection wait isolated to canary cohort (690 ms vs 730 ms)",
				"Database CPU and query p95 remained steady (35% / 22 ms vs 38% / 24 ms)",
			},
			MaterialDifferences: []string{
				"INC-219 ran on prior database instance size; verify current Postgres connection headroom before acting.",
				"INC-284 stable wait trace comparison is still partial.",
			},
			RecheckToday:        []string{"Connection headroom and runtime limits", "Confirm stable v2.8.0 wait remains < 15 ms"},
			InterventionReceipt: "Restore pool size (6 → 60) via #267 effect receipt rcpt-inc219-01",
			ConfigDiffSummary:   "DB_POOL_MAX: 60 → 6",
		},
		{
			CaseID: "INC-187", ClusterName: "Connection contention", Application: "checkout-api", Status: "resolved",
			ChangeSummary: "Pool unchanged", ApplicationWait: "680 ms", DatabaseSummary: "CPU 92% · query 1.8 s",
			AffectedCohort: "Both revisions", RecordedOutcome: "Query fixed · baseline in 16 min (historical record only)",
			SourceCaptureID: "cb-inc-187-retained", EvidenceCompleteness: "complete", Authorized: true,
			AnalogyStrength: AnalogyInvalidated, SimilarityScore: 0.41,
			MatchReasons: []string{"Similar surface symptom: checkout connection wait near 680 ms"},
			MaterialDifferences: []string{
				"DB_POOL_MAX was unchanged in INC-187 (invalidates config-regression analogy)",
				"Database CPU saturated at 92% with 1.8 s query p95 (INC-284 DB stays 38% / 24 ms)",
				"Both revisions were affected in INC-187, whereas INC-284 is isolated to canary only",
			},
			RecheckToday:        []string{"Do not reuse query-plan hotfix unless DB saturation appears"},
			InterventionReceipt: "Index hotfix applied via rcpt-inc187-04",
			ConfigDiffSummary:   "No pool config change",
		},
		{
			CaseID: "INC-144-RESTRICTED", ClusterName: "Connection contention", Application: "checkout-api", Status: "resolved",
			ChangeSummary: "Restricted capture", SourceCaptureID: "cb-inc-144-restricted", EvidenceCompleteness: "complete",
			Restricted: true, Authorized: false,
		},
		{
			CaseID: "INC-112-EXPIRED", ClusterName: "Connection contention", Application: "checkout-api", Status: "resolved",
			ChangeSummary: "Expired capture", SourceCaptureID: "cb-inc-112-expired", EvidenceCompleteness: "expired",
			Expired: true, Authorized: true,
		},
	}
}

// FilterAuthorizedPrecedents removes restricted, expired, and unauthorized #221 captures prior to ranking.
func FilterAuthorizedPrecedents(candidates []PrecedentCaseRecord) (authorized []PrecedentCaseRecord, excluded int32) {
	authorized = make([]PrecedentCaseRecord, 0, len(candidates))
	for i := range candidates {
		c := &candidates[i]
		if c.Restricted || c.Expired || !c.Authorized {
			excluded++
			continue
		}
		authorized = append(authorized, *c)
	}
	return authorized, excluded
}

// EvaluateIncidentMemoryQuality validates that material differences are surfaced, no hindsight
// outcome leaked into ranking, and INC-219 vs INC-187 contrast is preserved accurately.
func EvaluateIncidentMemoryQuality(precedents []PrecedentCaseRecord, excluded int32) IncidentMemoryQualityMetrics {
	metrics := IncidentMemoryQualityMetrics{
		EvaluatedCandidates:       clampIntToInt32(len(precedents)),
		ExcludedUnauthorizedCount: excluded,
	}
	var inc219Strong, inc187Invalidated bool
	for i := range precedents {
		p := &precedents[i]
		if p.UsedPostHocOutcome {
			metrics.HindsightLeakageCount++
		}
		if lacksRequiredMaterialDifferences(p) {
			metrics.MissedDifferencesCount++
		}
		inc219Strong = inc219Strong || (p.CaseID == "INC-219" && p.AnalogyStrength == AnalogyStrong)
		inc187Invalidated = inc187Invalidated || (p.CaseID == "INC-187" && p.AnalogyStrength == AnalogyInvalidated && len(p.MaterialDifferences) >= 3)
	}
	metrics.ContrastINC219vsINC187OK = inc219Strong && inc187Invalidated
	return metrics
}

func lacksRequiredMaterialDifferences(p *PrecedentCaseRecord) bool {
	weakened := p.AnalogyStrength == AnalogyWeakened || p.AnalogyStrength == AnalogyInvalidated
	return weakened && len(p.MaterialDifferences) == 0
}

// PromotePrecedentToTemplateDraft creates an unpublished, disabled investigation template draft
// reusing #234 checklist and #266 workflow draft owners.
func PromotePrecedentToTemplateDraft(ws *IncidentMemoryWorkspace, precedentID, draftID string, now time.Time) (InvestigationTemplateDraft, error) {
	if ws == nil {
		return InvestigationTemplateDraft{}, ErrPrecedentNotFound
	}
	var found *PrecedentCaseRecord
	for i := range ws.RetrievedPrecedents {
		if ws.RetrievedPrecedents[i].CaseID == precedentID {
			found = &ws.RetrievedPrecedents[i]
			break
		}
	}
	if found == nil {
		return InvestigationTemplateDraft{}, fmt.Errorf("%w: %q", ErrPrecedentNotFound, precedentID)
	}
	id := fallbackString(draftID, fmt.Sprintf("tmpl-%s-investigation-draft", strings.ToLower(found.CaseID)))
	return InvestigationTemplateDraft{
		TemplateID:        id,
		SourcePrecedentID: found.CaseID,
		Title:             fmt.Sprintf("Connection contention investigation template (from %s)", found.CaseID),
		Published:         false,
		AutoEnabled:       false,
		RequiredObservations: []string{
			"1. Compare cohorts (canary vs stable p95 & 5xx with preserved units)",
			"2. Inspect pool wait trace segment and DB_POOL_MAX diff",
			"3. Check database CPU, query p95, and max_connections headroom",
		},
		DecisionPoints: []string{
			"If DB CPU > 80% or both revisions degrade (cf. INC-187), branch to query saturation checklist instead of pool restore.",
			"If pool dropped in canary only and DB headroom verified (cf. INC-219), prepare target-bound #267 recovery handoff.",
		},
		EvidenceReferences: []string{found.SourceCaptureID, ws.CurrentFingerprint.SourceCaptureID},
		ChecklistOwnerRef:  "runbook-checklist:#234/" + id,
		WorkflowDraftOwner: "workflow-studio:#266/" + id,
		CreatedAt:          now.UTC(),
	}, nil
}
