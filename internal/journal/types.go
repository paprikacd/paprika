package journal

import (
	"regexp"
	"strings"
	"time"
)

const (
	// DefaultRetentionLimit caps how many journal records remain retained on disk
	// before oldest records compact forward and advance the retention horizon.
	DefaultRetentionLimit = 5000

	// DefaultRetentionAge bounds the maximum retention window for durable events.
	DefaultRetentionAge = 30 * 24 * time.Hour

	// DefaultDelayThreshold marks events whose recorded time lags occurrence time
	// significantly as explicitly delayed.
	DefaultDelayThreshold = 2 * time.Minute

	// ChronologyHonestyNotice states that arrival/recorded order never proves causality.
	ChronologyHonestyNotice = "Recorded history is read-only and carries no action authority. Chronology and ingestion order do not prove causality unless a causal event link is explicitly recorded; Apply completed is an operation outcome, not proof of workload health."
)

// EventCategory classifies a durable deployment execution lifecycle fact.
type EventCategory string

const (
	CategorySource          EventCategory = "source"
	CategoryCandidate       EventCategory = "candidate"
	CategoryVerification    EventCategory = "verification"
	CategoryApproval        EventCategory = "approval"
	CategoryWindow          EventCategory = "window"
	CategoryApply           EventCategory = "apply"
	CategoryHealth          EventCategory = "health"
	CategoryRollbackPreview EventCategory = "rollback_preview"
	CategoryRollback        EventCategory = "rollback"
	CategoryRolloutGate     EventCategory = "rollout_gate"
	CategoryPipelineRun     EventCategory = "pipeline_run"
	CategoryWorkflowRun     EventCategory = "workflow_run"
)

// EventStatus captures the recorded outcome of one discrete event.
type EventStatus string

const (
	StatusStarted  EventStatus = "started"
	StatusPassed   EventStatus = "passed"
	StatusEligible EventStatus = "eligible"
	StatusFailed   EventStatus = "failed"
	StatusPending  EventStatus = "pending"
	StatusAborted  EventStatus = "aborted"
	StatusUnknown  EventStatus = "unknown"
)

// ComponentDigestRef identifies one component image digest present in a release.
type ComponentDigestRef struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
}

// ExecutionResourceRef links an event to an execution object (Job, Pipeline, Release, etc.).
type ExecutionResourceRef struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	UID       string `json:"uid,omitempty"`
	LogRef    string `json:"logRef,omitempty"`
}

// LinkedDecisionReceiptRef references a #235 typed rollout decision receipt without duplicating it.
type LinkedDecisionReceiptRef struct {
	RolloutNamespace string `json:"rolloutNamespace"`
	RolloutName      string `json:"rolloutName"`
	ReceiptID        string `json:"receiptId"`
}

// SourceEventFacts carries structured source-trigger fields for ListSourceEvents.
type SourceEventFacts struct {
	Kind          string   `json:"kind"` // git_push | git_tag | oci_push | s3_object | poll_detected | manual_sync
	SourceType    string   `json:"sourceType,omitempty"`
	RepositoryURL string   `json:"repositoryUrl,omitempty"`
	Reference     string   `json:"reference,omitempty"`
	Provider      string   `json:"provider,omitempty"`
	DeliveryID    string   `json:"deliveryId,omitempty"`
	Outcome       string   `json:"outcome,omitempty"` // accepted | no_match | rejected | failed
	CommitSHA     string   `json:"commitSha,omitempty"`
	CommitAuthor  string   `json:"commitAuthor,omitempty"`
	CommitMessage string   `json:"commitMessage,omitempty"`
	TriggeredApps []string `json:"triggeredApps,omitempty"`
}

// PipelineRunStepFacts records one durable pipeline step execution summary.
type PipelineRunStepFacts struct {
	Name       string `json:"name"`
	Phase      string `json:"phase"`
	StartedAt  int64  `json:"startedAtUnixMs,omitempty"`
	FinishedAt int64  `json:"finishedAtUnixMs,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
	Attempts   uint32 `json:"attempts,omitempty"`
	Image      string `json:"image,omitempty"`
	Message    string `json:"message,omitempty"`
}

// PipelineRunFacts carries structured pipeline run fields for ListPipelineRuns / GetPipelineRun.
type PipelineRunFacts struct {
	PipelineNamespace string                 `json:"pipelineNamespace"`
	PipelineName      string                 `json:"pipelineName"`
	RunName           string                 `json:"runName"`
	RunNumber         uint64                 `json:"runNumber"`
	Outcome           string                 `json:"outcome"` // succeeded | failed | cancelled
	StartedAtUnixMs   int64                  `json:"startedAtUnixMs,omitempty"`
	FinishedAtUnixMs  int64                  `json:"finishedAtUnixMs,omitempty"`
	DurationMs        int64                  `json:"durationMs,omitempty"`
	StepsTotal        uint32                 `json:"stepsTotal,omitempty"`
	StepsSucceeded    uint32                 `json:"stepsSucceeded,omitempty"`
	Steps             []PipelineRunStepFacts `json:"steps,omitempty"`
	TriggeredBy       string                 `json:"triggeredBy,omitempty"`
}

// EventRecord is one immutable append-only durable execution fact.
type EventRecord struct {
	EventID         string                    `json:"eventId"`
	IngestionSeq    uint64                    `json:"ingestionSeq"`
	OccurredAt      time.Time                 `json:"occurredAt"`
	RecordedAt      time.Time                 `json:"recordedAt"`
	OutOfOrder      bool                      `json:"outOfOrder,omitempty"`
	Delayed         bool                      `json:"delayed,omitempty"`
	Namespace       string                    `json:"namespace"`
	Project         string                    `json:"project"`
	Application     string                    `json:"application"`
	ReleaseName     string                    `json:"releaseName,omitempty"`
	ReleaseUID      string                    `json:"releaseUid,omitempty"`
	AttemptID       string                    `json:"attemptId,omitempty"`
	ConfigID        string                    `json:"configId,omitempty"`
	ConfigHash      string                    `json:"configHash,omitempty"`
	ManifestRef     string                    `json:"manifestRef,omitempty"`
	Revision        string                    `json:"revision,omitempty"`
	ClusterLabel    string                    `json:"clusterLabel,omitempty"`
	TargetNamespace string                    `json:"targetNamespace,omitempty"`
	Category        EventCategory             `json:"category"`
	Operation       string                    `json:"operation"`
	Title           string                    `json:"title"`
	Status          EventStatus               `json:"status"`
	ResultSummary   string                    `json:"resultSummary,omitempty"`
	Detail          string                    `json:"detail,omitempty"`
	Actor           string                    `json:"actor,omitempty"`
	CausalParentID  string                    `json:"causalParentId,omitempty"`
	Components      []ComponentDigestRef      `json:"components,omitempty"`
	ResourceRef     *ExecutionResourceRef     `json:"resourceRef,omitempty"`
	LinkedReceipt   *LinkedDecisionReceiptRef `json:"linkedReceipt,omitempty"`
	SourceEvent     *SourceEventFacts         `json:"sourceEvent,omitempty"`
	PipelineRun     *PipelineRunFacts         `json:"pipelineRun,omitempty"`
}

// RecorderGap records an explicit completeness gap (partial-write quarantine,
// restart interruption, write error, or retention compaction) without guessing.
type RecorderGap struct {
	GapID   string    `json:"gapId"`
	StartAt time.Time `json:"startAt"`
	EndAt   time.Time `json:"endAt"`
	Reason  string    `json:"reason"`
	Detail  string    `json:"detail"`
}

// QueryOptions filters durable journal queries.
type QueryOptions struct {
	Namespace   string
	Application string
	ReleaseName string
	Categories  []EventCategory
	Since       time.Time
	PageSize    int
	CursorSeq   uint64
	Descending  bool
	Allow       func(rec *EventRecord) bool
}

// QueryResult returns paged records plus explicit completeness metadata.
type QueryResult struct {
	Events           []EventRecord
	NextCursorSeq    uint64
	Gaps             []RecorderGap
	RetentionHorizon time.Time
	RetentionLimit   int
	EvictedCount     uint64
	WindowStart      time.Time
	WindowEnd        time.Time
}

var (
	bearerSecretRe   = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]{8,}`)
	basicAuthURLRe   = regexp.MustCompile(`(https?://)([^/\s:@]+):([^/\s@]+)@`)
	kvSecretRe       = regexp.MustCompile(`(?i)\b(password|token|secret|api[_-]?key|kubeconfig|authorization)\s*[:=]\s*([^\s,;]+)`)
	pemBlockHeaderRe = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
)

// SanitizeText scrubs raw credentials, bearer tokens, URL userinfo, and PEM keys
// before durable persistence so secrets never enter journal files.
func SanitizeText(raw string) string {
	if raw == "" {
		return ""
	}
	s := pemBlockHeaderRe.ReplaceAllString(raw, "[REDACTED-PRIVATE-KEY]")
	s = basicAuthURLRe.ReplaceAllString(s, "${1}[REDACTED]@")
	s = bearerSecretRe.ReplaceAllString(s, "${1}[REDACTED]")
	s = kvSecretRe.ReplaceAllString(s, "${1}=[REDACTED]")
	return strings.TrimSpace(s)
}

func sanitizeRecord(rec *EventRecord) {
	rec.Title = SanitizeText(rec.Title)
	rec.ResultSummary = SanitizeText(rec.ResultSummary)
	rec.Detail = SanitizeText(rec.Detail)
	rec.Operation = SanitizeText(rec.Operation)
	rec.Actor = SanitizeText(rec.Actor)
	if rec.ResourceRef != nil {
		rec.ResourceRef.LogRef = SanitizeText(rec.ResourceRef.LogRef)
	}
	if rec.SourceEvent != nil {
		rec.SourceEvent.RepositoryURL = SanitizeText(rec.SourceEvent.RepositoryURL)
		rec.SourceEvent.CommitMessage = SanitizeText(rec.SourceEvent.CommitMessage)
	}
	if rec.PipelineRun != nil {
		for i := range rec.PipelineRun.Steps {
			rec.PipelineRun.Steps[i].Message = SanitizeText(rec.PipelineRun.Steps[i].Message)
		}
	}
}
