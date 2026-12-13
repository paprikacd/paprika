package investigator

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	// CasebookSchemaVersion is the current persisted JSON schema version for investigation casebooks.
	CasebookSchemaVersion uint32 = 1

	// CasebookMaxEvidenceItems caps captured evidence rows per immutable snapshot.
	CasebookMaxEvidenceItems = 64
	// CasebookMaxObservationsPerItem caps recorded time-series points per evidence item.
	CasebookMaxObservationsPerItem = 256
	// CasebookMaxNotes caps editable notes per casebook.
	CasebookMaxNotes = 100
	// CasebookMaxNoteBodyBytes bounds one editable note body.
	CasebookMaxNoteBodyBytes = 4096
	// CasebookDefaultRetentionLabel describes the bounded ConfigMap retention scope.
	CasebookDefaultRetentionLabel = "Retained in project-scoped Kubernetes ConfigMap until explicitly deleted; immutable capture never auto-refreshes."

	// CasebookImmutabilityNotice states the strict F09 boundary.
	CasebookImmutabilityNotice = "Part of saved evidence: metric observations, traces, and capture metadata. This is not a live result, and it will not be refreshed."
	// CasebookComparisonNotice clarifies Compare with current creates a separate observation.
	CasebookComparisonNotice = "Separate current observation — read-only live comparison does not overwrite or refresh the saved immutable capture."
	// CasebookSharingBoundaryNotice clarifies authorization isolation.
	CasebookSharingBoundaryNotice = "Sharing or viewing this casebook does not broaden live telemetry or provider authorization; current comparisons run strictly under the caller's own permissions."
)

// Sentinel errors for casebook immutability, concurrency, and schema boundaries.
var (
	ErrCasebookImmutableCapture = errors.New("captured evidence is immutable and cannot be modified")
	ErrCasebookInvalidNote      = errors.New("invalid casebook note")
	ErrCasebookInvalidCapture   = errors.New("invalid casebook capture")
)

// CasebookCaptureState summarizes completeness of the immutable evidence capture.
type CasebookCaptureState string

const (
	CasebookCaptureComplete     CasebookCaptureState = "complete"
	CasebookCapturePartial      CasebookCaptureState = "partial"
	CasebookCaptureDegraded     CasebookCaptureState = "degraded"
	CasebookCaptureIncompatible CasebookCaptureState = "incompatible"
)

// CasebookSignalState represents capture state for a telemetry class (metrics, traces, logs).
type CasebookSignalState string

const (
	CasebookSignalCaptured    CasebookSignalState = "captured"
	CasebookSignalNotCaptured CasebookSignalState = "not_captured"
	CasebookSignalUnavailable CasebookSignalState = "unavailable"
	CasebookSignalTruncated   CasebookSignalState = "truncated"
)

// CasebookEvidenceKind distinguishes captured evidence classes.
type CasebookEvidenceKind string

const (
	CasebookEvidenceMetric  CasebookEvidenceKind = "metric_observation"
	CasebookEvidenceTrace   CasebookEvidenceKind = "trace"
	CasebookEvidenceLog     CasebookEvidenceKind = "log"
	CasebookEvidenceFinding CasebookEvidenceKind = "finding"
	CasebookEvidenceEvent   CasebookEvidenceKind = "event"
)

// CasebookNoteKind enforces strictly separate editable note types (F09).
type CasebookNoteKind string

const (
	CasebookNoteObservation          CasebookNoteKind = "observation"
	CasebookNoteCandidateExplanation CasebookNoteKind = "candidate_explanation"
	CasebookNoteNextAction           CasebookNoteKind = "next_action"
)

// CasebookObservationPoint records one bounded timestamped observation inside captured evidence.
// Occurrence, collector observation, and Paprika receipt timestamps stay distinct to support
// historical replay (#222) without relabeling collector observation as Paprika availability.
type CasebookObservationPoint struct {
	OccurredAt          time.Time `json:"occurredAt"`
	CollectorObservedAt time.Time `json:"collectorObservedAt,omitempty"`
	PaprikaReceivedAt   time.Time `json:"paprikaReceivedAt,omitempty"`
	Series              string    `json:"series,omitempty"`
	Cohort              string    `json:"cohort,omitempty"`
	Value               float64   `json:"value,omitempty"`
	HasValue            bool      `json:"hasValue,omitempty"`
	Label               string    `json:"label,omitempty"`
}

// CasebookEvidenceItem is one immutable captured evidence artifact inside a casebook snapshot.
type CasebookEvidenceItem struct {
	EvidenceID          string                     `json:"evidenceId"`
	Kind                CasebookEvidenceKind       `json:"kind"`
	SourceQueryIdentity string                     `json:"sourceQueryIdentity"`
	Provider            string                     `json:"provider,omitempty"`
	DocumentRef         string                     `json:"documentRef,omitempty"`
	WindowStart         time.Time                  `json:"windowStart"`
	WindowEndExclusive  time.Time                  `json:"windowEndExclusive"`
	CapturedAt          time.Time                  `json:"capturedAt"`
	ArrivedAt           time.Time                  `json:"arrivedAt,omitempty"`
	SelectedTime        time.Time                  `json:"selectedTime,omitempty"`
	Units               string                     `json:"units,omitempty"`
	Revision            string                     `json:"revision,omitempty"`
	Summary             string                     `json:"summary"`
	Detail              string                     `json:"detail,omitempty"`
	ObservationCount    int32                      `json:"observationCount,omitempty"`
	TimestampCount      int32                      `json:"timestampCount,omitempty"`
	SeriesCount         int32                      `json:"seriesCount,omitempty"`
	CohortCount         int32                      `json:"cohortCount,omitempty"`
	Truncated           bool                       `json:"truncated,omitempty"`
	UnavailableReason   string                     `json:"unavailableReason,omitempty"`
	Points              []CasebookObservationPoint `json:"points,omitempty"`
}

// CasebookSignalManifest captures exact per-signal counts and explicit unavailability.
type CasebookSignalManifest struct {
	MetricObservations int32               `json:"metricObservations"`
	MetricTimestamps   int32               `json:"metricTimestamps"`
	MetricSeries       int32               `json:"metricSeries"`
	MetricCohorts      int32               `json:"metricCohorts"`
	MetricsState       CasebookSignalState `json:"metricsState"`
	MetricsReason      string              `json:"metricsReason,omitempty"`
	TraceCount         int32               `json:"traceCount"`
	TracesState        CasebookSignalState `json:"tracesState"`
	TracesReason       string              `json:"tracesReason,omitempty"`
	LogCount           int32               `json:"logCount"`
	LogsState          CasebookSignalState `json:"logsState"`
	LogsReason         string              `json:"logsReason,omitempty"`
	FindingCount       int32               `json:"findingCount"`
}

// CasebookCaptureSnapshot holds the immutable evidence bundle recorded when a case is captured.
type CasebookCaptureSnapshot struct {
	CaptureID          string                 `json:"captureId"`
	SchemaVersion      uint32                 `json:"schemaVersion"`
	CapturedAt         time.Time              `json:"capturedAt"`
	CapturedBy         string                 `json:"capturedBy,omitempty"`
	WindowStart        time.Time              `json:"windowStart"`
	WindowEndExclusive time.Time              `json:"windowEndExclusive"`
	CaptureState       CasebookCaptureState   `json:"captureState"`
	StatusLabel        string                 `json:"statusLabel"`
	Manifest           CasebookSignalManifest `json:"manifest"`
	Truncated          bool                   `json:"truncated,omitempty"`
	TruncationNotice   string                 `json:"truncationNotice,omitempty"`
	RedactionNotice    string                 `json:"redactionNotice,omitempty"`
	RetentionPolicy    string                 `json:"retentionPolicy,omitempty"`
	SchematicNodes     []string               `json:"schematicNodes,omitempty"`
	Items              []CasebookEvidenceItem `json:"items"`
	ContentDigest      string                 `json:"contentDigest"`
}

// CasebookNote is one mutable investigation note strictly separated from captured evidence.
type CasebookNote struct {
	NoteID           string           `json:"noteId"`
	Kind             CasebookNoteKind `json:"kind"`
	Body             string           `json:"body"`
	Author           string           `json:"author,omitempty"`
	LinkedEvidenceID string           `json:"linkedEvidenceId,omitempty"`
	CreatedAt        time.Time        `json:"createdAt"`
	UpdatedAt        time.Time        `json:"updatedAt"`
}

// CasebookRecord is the durable, versioned casebook combining an immutable capture with editable notes.
type CasebookRecord struct {
	SchemaVersion      uint32                  `json:"schemaVersion"`
	Namespace          string                  `json:"namespace"`
	Application        string                  `json:"application"`
	Project            string                  `json:"project"`
	CaseID             string                  `json:"caseId"`
	Title              string                  `json:"title"`
	Narrative          string                  `json:"narrative"`
	SelectedEvidenceID string                  `json:"selectedEvidenceId,omitempty"`
	Revision           uint32                  `json:"revision"`
	Capture            CasebookCaptureSnapshot `json:"capture"`
	Notes              []CasebookNote          `json:"notes,omitempty"`
	CreatedAt          time.Time               `json:"createdAt"`
	UpdatedAt          time.Time               `json:"updatedAt"`
	UpdatedBy          string                  `json:"updatedBy,omitempty"`
	SchemaIncompatible bool                    `json:"schemaIncompatible,omitempty"`
	SchemaNotice       string                  `json:"schemaNotice,omitempty"`
}

// CasebookBuildInput describes the evidence and metadata captured when creating an immutable casebook.
type CasebookBuildInput struct {
	Namespace          string
	Application        string
	Project            string
	Title              string
	Narrative          string
	Actor              string
	CapturedAt         time.Time
	WindowStart        time.Time
	WindowEndExclusive time.Time
	Manifest           CasebookSignalManifest
	Items              []CasebookEvidenceItem
	Notes              []CasebookNote
	SchematicNodes     []string
	SelectedEvidenceID string
}

// CasebookNotesUpdate carries editable-only changes; captured evidence cannot be passed here.
type CasebookNotesUpdate struct {
	Title              string
	Narrative          string
	SelectedEvidenceID string
	Notes              []CasebookNote
	Actor              string
	Now                time.Time
}

// BuildCasebookRecord constructs a bounded, redacted, immutable-digest CasebookRecord.
func BuildCasebookRecord(in *CasebookBuildInput) (*CasebookRecord, error) {
	if in == nil || strings.TrimSpace(in.Namespace) == "" || strings.TrimSpace(in.Application) == "" {
		return nil, fmt.Errorf("%w: namespace and application are required", ErrCasebookInvalidCapture)
	}
	now, winStart, winEnd := resolveCasebookBuildWindow(in.CapturedAt, in.WindowStart, in.WindowEndExclusive)

	items, truncated, truncNotice, redacted := normalizeCasebookItems(in.Items, winStart, winEnd, now)
	manifest := normalizeCasebookManifest(&in.Manifest, items, truncated)
	captureState, statusLabel := classifyCasebookCaptureState(&manifest, truncated)
	digest := computeCaptureDigest(winStart, winEnd, &manifest, items)

	caseID := deriveCasebookID(in.Namespace, in.Application, digest, now)
	selectedID := resolveSelectedEvidenceID(in.SelectedEvidenceID, items)

	notes, err := normalizeCasebookNotes(in.Notes, in.Actor, now)
	if err != nil {
		return nil, err
	}

	title := firstNonEmptyCasebook(strings.TrimSpace(in.Title), in.Application+" investigation")
	project := firstNonEmptyCasebook(strings.TrimSpace(in.Project), "default")
	redactionNotice := ""
	if redacted {
		redactionNotice = "Sensitive credentials or bearer tokens were redacted before saving this capture."
	}

	return &CasebookRecord{
		SchemaVersion:      CasebookSchemaVersion,
		Namespace:          strings.TrimSpace(in.Namespace),
		Application:        strings.TrimSpace(in.Application),
		Project:            project,
		CaseID:             caseID,
		Title:              scrubCasebookSecrets(title),
		Narrative:          scrubCasebookSecrets(strings.TrimSpace(in.Narrative)),
		SelectedEvidenceID: selectedID,
		Revision:           1,
		Capture: CasebookCaptureSnapshot{
			CaptureID:          "cap-" + digest[:12],
			SchemaVersion:      CasebookSchemaVersion,
			CapturedAt:         now,
			CapturedBy:         strings.TrimSpace(in.Actor),
			WindowStart:        winStart,
			WindowEndExclusive: winEnd,
			CaptureState:       captureState,
			StatusLabel:        statusLabel,
			Manifest:           manifest,
			Truncated:          truncated,
			TruncationNotice:   truncNotice,
			RedactionNotice:    redactionNotice,
			RetentionPolicy:    CasebookDefaultRetentionLabel,
			SchematicNodes:     slices.Clone(in.SchematicNodes),
			Items:              items,
			ContentDigest:      digest,
		},
		Notes:     notes,
		CreatedAt: now,
		UpdatedAt: now,
		UpdatedBy: strings.TrimSpace(in.Actor),
	}, nil
}

func resolveCasebookBuildWindow(capturedAt, start, end time.Time) (now, winStart, winEnd time.Time) {
	now = capturedAt.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	winEnd = end.UTC()
	if winEnd.IsZero() {
		winEnd = now
	}
	winStart = start.UTC()
	if winStart.IsZero() || !winStart.Before(winEnd) {
		winStart = winEnd.Add(-12 * time.Minute)
	}
	return now, winStart, winEnd
}

func resolveSelectedEvidenceID(requested string, items []CasebookEvidenceItem) string {
	if sel := strings.TrimSpace(requested); sel != "" {
		return sel
	}
	if len(items) > 0 {
		return items[0].EvidenceID
	}
	return ""
}

// ApplyCasebookNotesUpdate creates the next revision of a casebook while preserving
// the immutable Capture snapshot verbatim. Returns an error on incompatible schema or invalid notes.
func ApplyCasebookNotesUpdate(existing *CasebookRecord, update *CasebookNotesUpdate) (*CasebookRecord, error) {
	if existing == nil || update == nil {
		return nil, fmt.Errorf("%w: existing record and update are required", ErrCasebookInvalidNote)
	}
	if existing.SchemaIncompatible || existing.SchemaVersion > CasebookSchemaVersion {
		return nil, fmt.Errorf("%w: cannot edit incompatible schema version %d", ErrCasebookImmutableCapture, existing.SchemaVersion)
	}
	now := update.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	notes, err := normalizeCasebookNotes(update.Notes, update.Actor, now)
	if err != nil {
		return nil, err
	}

	next := cloneCasebookRecord(existing)
	if t := strings.TrimSpace(update.Title); t != "" {
		next.Title = scrubCasebookSecrets(t)
	}
	next.Narrative = scrubCasebookSecrets(strings.TrimSpace(update.Narrative))
	if sel := strings.TrimSpace(update.SelectedEvidenceID); sel != "" {
		if hasCasebookEvidenceID(existing.Capture.Items, sel) {
			next.SelectedEvidenceID = sel
		}
	}
	next.Notes = notes
	next.Revision = existing.Revision + 1
	next.UpdatedAt = now
	next.UpdatedBy = strings.TrimSpace(update.Actor)
	return next, nil
}

// VerifyCaptureImmutability checks that two casebook records hold identical immutable captures.
func VerifyCaptureImmutability(saved, candidate *CasebookRecord) error {
	if saved == nil || candidate == nil {
		return ErrCasebookImmutableCapture
	}
	if saved.Capture.CaptureID != candidate.Capture.CaptureID ||
		saved.Capture.ContentDigest != candidate.Capture.ContentDigest ||
		!saved.Capture.CapturedAt.Equal(candidate.Capture.CapturedAt) ||
		len(saved.Capture.Items) != len(candidate.Capture.Items) {
		return ErrCasebookImmutableCapture
	}
	return nil
}

// DecodeCasebookRecord parses a persisted casebook JSON payload, handling legacy
// schema migration (v0 -> v1) and returning a safe read-only fallback for incompatible
// future schema versions instead of failing or discarding preserved metadata.
func DecodeCasebookRecord(raw []byte) (*CasebookRecord, error) {
	var envelope struct {
		SchemaVersion uint32 `json:"schemaVersion"`
		Namespace     string `json:"namespace"`
		Application   string `json:"application"`
		Project       string `json:"project"`
		CaseID        string `json:"caseId"`
		Title         string `json:"title"`
		Narrative     string `json:"narrative"`
		Revision      uint32 `json:"revision"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("decode casebook envelope: %w", err)
	}
	if envelope.SchemaVersion > CasebookSchemaVersion {
		return &CasebookRecord{
			SchemaVersion:      envelope.SchemaVersion,
			Namespace:          envelope.Namespace,
			Application:        envelope.Application,
			Project:            envelope.Project,
			CaseID:             envelope.CaseID,
			Title:              firstNonEmptyCasebook(envelope.Title, "Incompatible casebook capture"),
			Narrative:          envelope.Narrative,
			Revision:           envelope.Revision,
			SchemaIncompatible: true,
			SchemaNotice: fmt.Sprintf(
				"Stored capture uses unsupported schema version %d (this server supports up to v%d); opened in read-only fallback mode without overwriting captured evidence.",
				envelope.SchemaVersion, CasebookSchemaVersion,
			),
			Capture: CasebookCaptureSnapshot{
				SchemaVersion: envelope.SchemaVersion,
				CaptureState:  CasebookCaptureIncompatible,
				StatusLabel:   fmt.Sprintf("Incompatible schema (v%d)", envelope.SchemaVersion),
			},
		}, nil
	}

	var rec CasebookRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, fmt.Errorf("decode casebook record: %w", err)
	}
	if rec.SchemaVersion == 0 {
		rec.SchemaVersion = CasebookSchemaVersion
		rec.Capture.SchemaVersion = CasebookSchemaVersion
	}
	if rec.Capture.RetentionPolicy == "" {
		rec.Capture.RetentionPolicy = CasebookDefaultRetentionLabel
	}
	if rec.Capture.ContentDigest == "" {
		rec.Capture.ContentDigest = computeCaptureDigest(
			rec.Capture.WindowStart, rec.Capture.WindowEndExclusive,
			&rec.Capture.Manifest, rec.Capture.Items,
		)
	}
	return &rec, nil
}

func normalizeCasebookItems(
	raw []CasebookEvidenceItem,
	winStart, winEnd, now time.Time,
) (items []CasebookEvidenceItem, truncated bool, truncNotice string, redacted bool) {
	limit := len(raw)
	if limit > CasebookMaxEvidenceItems {
		limit = CasebookMaxEvidenceItems
		truncated = true
		truncNotice = fmt.Sprintf("Capture capped at %d evidence items (%d omitted to stay within snapshot budget).", CasebookMaxEvidenceItems, len(raw)-limit)
	}
	items = make([]CasebookEvidenceItem, 0, limit)
	for i := range limit {
		item, itemTrunc, itemRedacted := normalizeSingleCasebookItem(&raw[i], winStart, winEnd, now, i)
		redacted = redacted || itemRedacted
		if itemTrunc {
			truncated = true
			if truncNotice == "" {
				truncNotice = fmt.Sprintf("Series observations capped at %d points per evidence item.", CasebookMaxObservationsPerItem)
			}
		}
		items = append(items, item)
	}
	return items, truncated, truncNotice, redacted
}

func normalizeSingleCasebookItem(
	raw *CasebookEvidenceItem,
	winStart, winEnd, now time.Time,
	idx int,
) (item CasebookEvidenceItem, truncated, redacted bool) {
	item = *raw
	if item.Kind == "" {
		item.Kind = CasebookEvidenceFinding
	}
	item.WindowStart = utcOrFallback(item.WindowStart, winStart)
	item.WindowEndExclusive = utcOrFallback(item.WindowEndExclusive, winEnd)
	item.CapturedAt = utcOrFallback(item.CapturedAt, now)
	item.ArrivedAt = utcIfNonZero(item.ArrivedAt)
	item.SelectedTime = utcIfNonZero(item.SelectedTime)
	item.Summary, redacted = scrubWithFlag(strings.TrimSpace(item.Summary), false)
	item.Detail, redacted = scrubWithFlag(strings.TrimSpace(item.Detail), redacted)
	if len(item.Points) > CasebookMaxObservationsPerItem {
		item.Points = slices.Clone(item.Points[:CasebookMaxObservationsPerItem])
		item.Truncated = true
		truncated = true
	} else if len(item.Points) > 0 {
		item.Points = slices.Clone(item.Points)
	}
	if strings.TrimSpace(item.EvidenceID) == "" {
		item.EvidenceID = deriveCasebookEvidenceID(item.Kind, item.SourceQueryIdentity, item.Revision, idx)
	}
	return item, truncated, redacted
}

func utcOrFallback(t, fallback time.Time) time.Time {
	if t.IsZero() {
		return fallback
	}
	return t.UTC()
}

func utcIfNonZero(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	return t.UTC()
}

func normalizeCasebookManifest(
	in *CasebookSignalManifest,
	items []CasebookEvidenceItem,
	truncated bool,
) CasebookSignalManifest {
	m := *in
	metricObs, traceCount, logCount, findingCount := countCasebookItemsByKind(items)
	if m.MetricObservations == 0 {
		m.MetricObservations = metricObs
	}
	if m.TraceCount == 0 {
		m.TraceCount = traceCount
	}
	if m.LogCount == 0 {
		m.LogCount = logCount
	}
	if m.FindingCount == 0 {
		m.FindingCount = findingCount
	}
	if m.MetricsState == "" {
		m.MetricsState = defaultSignalState(m.MetricObservations > 0, m.MetricsReason, truncated)
	}
	if m.TracesState == "" {
		m.TracesState = defaultSignalState(m.TraceCount > 0, m.TracesReason, false)
	}
	if m.LogsState == "" {
		m.LogsState = defaultSignalState(m.LogCount > 0, m.LogsReason, false)
	}
	return m
}

func countCasebookItemsByKind(items []CasebookEvidenceItem) (metricObs, traceCount, logCount, findingCount int32) {
	for i := range items {
		switch items[i].Kind {
		case CasebookEvidenceMetric:
			obs := items[i].ObservationCount
			if obs == 0 {
				obs = safeInt32Casebook(len(items[i].Points))
			}
			metricObs += obs
		case CasebookEvidenceTrace:
			traceCount += max(int32(1), items[i].ObservationCount)
		case CasebookEvidenceLog:
			logCount += max(int32(1), items[i].ObservationCount)
		case CasebookEvidenceFinding, CasebookEvidenceEvent:
			findingCount++
		}
	}
	return metricObs, traceCount, logCount, findingCount
}

func defaultSignalState(hasData bool, _ string, truncated bool) CasebookSignalState {
	if !hasData {
		return CasebookSignalNotCaptured
	}
	if truncated {
		return CasebookSignalTruncated
	}
	return CasebookSignalCaptured
}

func signalStateCaptured(s CasebookSignalState) bool {
	return s == CasebookSignalCaptured || s == CasebookSignalTruncated
}

func signalStateMissing(s CasebookSignalState) bool {
	return s == CasebookSignalNotCaptured || s == CasebookSignalUnavailable
}

func classifyCasebookCaptureState(m *CasebookSignalManifest, truncated bool) (state CasebookCaptureState, label string) {
	anyCaptured := signalStateCaptured(m.MetricsState) ||
		signalStateCaptured(m.TracesState) ||
		signalStateCaptured(m.LogsState) ||
		m.FindingCount > 0
	anyMissing := signalStateMissing(m.MetricsState) ||
		signalStateMissing(m.TracesState) ||
		signalStateMissing(m.LogsState)
	if !anyCaptured {
		return CasebookCaptureDegraded, "Degraded capture (no telemetry captured)"
	}
	if anyMissing || truncated {
		return CasebookCapturePartial, "Saved partial snapshot"
	}
	return CasebookCaptureComplete, "Saved complete snapshot"
}

func normalizeCasebookNotes(raw []CasebookNote, actor string, now time.Time) ([]CasebookNote, error) {
	if len(raw) > CasebookMaxNotes {
		return nil, fmt.Errorf("%w: cannot exceed %d notes", ErrCasebookInvalidNote, CasebookMaxNotes)
	}
	out := make([]CasebookNote, 0, len(raw))
	for i := range raw {
		n := raw[i]
		body := strings.TrimSpace(n.Body)
		if body == "" {
			return nil, fmt.Errorf("%w: note %d has empty body", ErrCasebookInvalidNote, i+1)
		}
		if len(body) > CasebookMaxNoteBodyBytes {
			return nil, fmt.Errorf("%w: note %d exceeds %d bytes", ErrCasebookInvalidNote, i+1, CasebookMaxNoteBodyBytes)
		}
		switch n.Kind {
		case CasebookNoteObservation, CasebookNoteCandidateExplanation, CasebookNoteNextAction:
		default:
			return nil, fmt.Errorf("%w: unsupported note kind %q", ErrCasebookInvalidNote, n.Kind)
		}
		createdAt := n.CreatedAt.UTC()
		if createdAt.IsZero() {
			createdAt = now
		}
		updatedAt := n.UpdatedAt.UTC()
		if updatedAt.IsZero() {
			updatedAt = now
		}
		noteID := strings.TrimSpace(n.NoteID)
		if noteID == "" {
			noteID = deriveCasebookNoteID(n.Kind, body, i, createdAt)
		}
		out = append(out, CasebookNote{
			NoteID:           noteID,
			Kind:             n.Kind,
			Body:             scrubCasebookSecrets(body),
			Author:           firstNonEmptyCasebook(strings.TrimSpace(n.Author), strings.TrimSpace(actor)),
			LinkedEvidenceID: strings.TrimSpace(n.LinkedEvidenceID),
			CreatedAt:        createdAt,
			UpdatedAt:        updatedAt,
		})
	}
	return out, nil
}

func cloneCasebookRecord(in *CasebookRecord) *CasebookRecord {
	cp := *in
	cp.Capture.SchematicNodes = slices.Clone(in.Capture.SchematicNodes)
	cp.Capture.Items = make([]CasebookEvidenceItem, len(in.Capture.Items))
	for i := range in.Capture.Items {
		cp.Capture.Items[i] = in.Capture.Items[i]
		cp.Capture.Items[i].Points = slices.Clone(in.Capture.Items[i].Points)
	}
	cp.Notes = slices.Clone(in.Notes)
	return &cp
}

func hasCasebookEvidenceID(items []CasebookEvidenceItem, id string) bool {
	for i := range items {
		if items[i].EvidenceID == id {
			return true
		}
	}
	return false
}

func computeCaptureDigest(
	winStart, winEnd time.Time,
	manifest *CasebookSignalManifest,
	items []CasebookEvidenceItem,
) string {
	payload := struct {
		WindowStart        int64                  `json:"ws"`
		WindowEndExclusive int64                  `json:"we"`
		Manifest           CasebookSignalManifest `json:"m"`
		Items              []CasebookEvidenceItem `json:"items"`
	}{
		WindowStart:        winStart.UnixMilli(),
		WindowEndExclusive: winEnd.UnixMilli(),
		Manifest:           *manifest,
		Items:              items,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		raw = []byte(fmt.Sprintf("%d|%d|%d", winStart.UnixMilli(), winEnd.UnixMilli(), len(items)))
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func deriveCasebookID(namespace, app, digest string, now time.Time) string {
	h := sha256.Sum256([]byte(namespace + "/" + app + "/" + digest + "/" + now.Format(time.RFC3339Nano)))
	return "case-" + hex.EncodeToString(h[:6])
}

func deriveCasebookEvidenceID(kind CasebookEvidenceKind, query, rev string, idx int) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%d", kind, query, rev, idx)))
	return "ev-" + hex.EncodeToString(h[:6])
}

func deriveCasebookNoteID(kind CasebookNoteKind, body string, idx int, created time.Time) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%d|%d", kind, body, idx, created.UnixNano())))
	return "note-" + hex.EncodeToString(h[:6])
}

var casebookSecretPattern = regexp.MustCompile(`(?i)(bearer\s+[a-z0-9._\-+/=]{8,}|(?:token|secret|password|apikey|api_key)\s*[:=]\s*[^\s,;]{6,})`)

func scrubCasebookSecrets(s string) string {
	return casebookSecretPattern.ReplaceAllString(s, "[REDACTED]")
}

func scrubWithFlag(s string, already bool) (cleaned string, redacted bool) {
	cleaned = scrubCasebookSecrets(s)
	return cleaned, already || cleaned != s
}

func firstNonEmptyCasebook(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func safeInt32Casebook(n int) int32 {
	if n < 0 {
		return 0
	}
	if n > 1<<30 {
		return 1 << 30
	}
	return int32(n)
}
