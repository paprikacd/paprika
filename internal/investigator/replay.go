package investigator

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	// ReplayScopeNotice states that replay inspects immutable captures and never alters production state.
	ReplayScopeNotice = "Replay is paused initially and moves the playhead across captured evidence only; no live production state is modified."
	// ReplayNoSmoothingNotice clarifies that gaps and discrete observations are never interpolated.
	ReplayNoSmoothingNotice = "Missing intervals stay explicit per affected signal; replay never smooths across gaps or fabricates intermediate numeric readings."
	// ReplayKnownThenMissingReceiptReason explains why Known then is disabled without Paprika receipt timestamps.
	ReplayKnownThenMissingReceiptReason = "Paprika receipt timestamps (paprika_received_at) are absent on this capture; Known then mode is disabled rather than inventing availability times or relabeling collector ObservedTimestamp."
)

// ReplayMode distinguishes retrospective Event history from time-bounded Known then.
type ReplayMode string

const (
	ReplayModeKnownThen    ReplayMode = "known_then"
	ReplayModeEventHistory ReplayMode = "event_history"
)

// ReplayTrackKind identifies the four aligned F01 replay tracks.
type ReplayTrackKind string

const (
	ReplayTrackMetric     ReplayTrackKind = "metric"
	ReplayTrackService    ReplayTrackKind = "service"
	ReplayTrackDeployment ReplayTrackKind = "deployment"
	ReplayTrackEvidence   ReplayTrackKind = "evidence"
)

// ReplayEventStatus classifies discrete markers on the replay timeline.
type ReplayEventStatus string

const (
	ReplayEventFailure  ReplayEventStatus = "failure"
	ReplayEventDegraded ReplayEventStatus = "degraded"
	ReplayEventHealthy  ReplayEventStatus = "healthy"
	ReplayEventChange   ReplayEventStatus = "change"
	ReplayEventUnknown  ReplayEventStatus = "unknown"
)

// ReplayScope identifies the service/environment/region/route being replayed.
type ReplayScope struct {
	Service     string `json:"service"`
	Environment string `json:"environment"`
	Region      string `json:"region,omitempty"`
	Route       string `json:"route,omitempty"`
}

// FormatScopeLabel returns a concise human-readable scope string.
func (s *ReplayScope) FormatScopeLabel() string {
	parts := make([]string, 0, 4)
	for _, p := range []string{s.Service, s.Environment, s.Region, s.Route} {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	return strings.Join(parts, " / ")
}

// ReplayRecord is one discrete captured observation carrying three strictly separate clocks:
// OccurredAt (source event time), CollectorObservedAt (OTel ObservedTimestamp), and
// PaprikaReceivedAt (when Paprika made the observation available).
type ReplayRecord struct {
	RecordID            string            `json:"recordId"`
	Track               ReplayTrackKind   `json:"track"`
	TrackLabel          string            `json:"trackLabel"`
	Title               string            `json:"title"`
	Summary             string            `json:"summary"`
	Status              ReplayEventStatus `json:"status"`
	OccurredAt          time.Time         `json:"occurredAt"`
	CollectorObservedAt time.Time         `json:"collectorObservedAt,omitempty"`
	PaprikaReceivedAt   time.Time         `json:"paprikaReceivedAt,omitempty"`
	Value               float64           `json:"value,omitempty"`
	HasValue            bool              `json:"hasValue,omitempty"`
	Units               string            `json:"units,omitempty"`
	Revision            string            `json:"revision,omitempty"`
	SourceEvidenceID    string            `json:"sourceEvidenceId,omitempty"`
}

// ReplayTrackGap bounds a missing interval strictly to one affected signal/track.
type ReplayTrackGap struct {
	GapID             string          `json:"gapId"`
	Track             ReplayTrackKind `json:"track"`
	SignalName        string          `json:"signalName"`
	Start             time.Time       `json:"start"`
	EndExclusive      time.Time       `json:"endExclusive"`
	Reason            string          `json:"reason"`
	RetrospectiveOnly bool            `json:"retrospectiveOnly"`
}

// EvaluatedReplayRecord pairs a captured record with mode-aware visibility and arrival lag.
type EvaluatedReplayRecord struct {
	Record            ReplayRecord `json:"record"`
	Visible           bool         `json:"visible"`
	ExcludedReason    string       `json:"excludedReason,omitempty"`
	LateArrival       bool         `json:"lateArrival"`
	ArrivalLagSeconds int64        `json:"arrivalLagSeconds,omitempty"`
	LateArrivalLabel  string       `json:"lateArrivalLabel,omitempty"`
	PlacedAt          time.Time    `json:"placedAt"`
}

// ReplayEvaluationInput specifies the immutable capture records, gaps, mode, and playhead.
type ReplayEvaluationInput struct {
	CaseID             string
	CaptureID          string
	Scope              ReplayScope
	WindowStart        time.Time
	WindowEndExclusive time.Time
	Mode               ReplayMode
	Playhead           time.Time
	Records            []ReplayRecord
	Gaps               []ReplayTrackGap
	SchematicNodes     []string
}

// ReplayEvaluation is the deterministic, read-only F01 replay projection at one playhead.
type ReplayEvaluation struct {
	CaseID                  string                  `json:"caseId"`
	CaptureID               string                  `json:"captureId"`
	Scope                   ReplayScope             `json:"scope"`
	ScopeLabel              string                  `json:"scopeLabel"`
	WindowStart             time.Time               `json:"windowStart"`
	WindowEndExclusive      time.Time               `json:"windowEndExclusive"`
	RequestedMode           ReplayMode              `json:"requestedMode"`
	EffectiveMode           ReplayMode              `json:"effectiveMode"`
	InitiallyPaused         bool                    `json:"initiallyPaused"`
	Playhead                time.Time               `json:"playhead"`
	KnownThenAvailable      bool                    `json:"knownThenAvailable"`
	KnownThenDisabledReason string                  `json:"knownThenDisabledReason,omitempty"`
	VisibleRecords          []EvaluatedReplayRecord `json:"visibleRecords"`
	HiddenFutureCount       int32                   `json:"hiddenFutureCount"`
	Gaps                    []ReplayTrackGap        `json:"gaps"`
	RetrospectiveNotes      []string                `json:"retrospectiveNotes,omitempty"`
	SeekTimestamps          []time.Time             `json:"seekTimestamps"`
	SelectedRecordID        string                  `json:"selectedRecordId,omitempty"`
	SchematicNodes          []string                `json:"schematicNodes,omitempty"`
	ScopeNotice             string                  `json:"scopeNotice"`
	NoSmoothingNotice       string                  `json:"noSmoothingNotice"`
}

// EvaluateIncidentReplay evaluates an immutable incident capture under either Known then
// or Event history semantics. Future evidence never leaks into Known then, and collector
// ObservedTimestamp is never relabeled as Paprika receipt.
func EvaluateIncidentReplay(in *ReplayEvaluationInput) ReplayEvaluation {
	winStart, winEnd, playhead := resolveReplayBounds(in.WindowStart, in.WindowEndExclusive, in.Playhead)
	reqMode := in.Mode
	if reqMode == "" {
		reqMode = ReplayModeKnownThen
	}

	knownThenOK, disabledReason := checkKnownThenAvailability(in.Records)
	effMode := reqMode
	if reqMode == ReplayModeKnownThen && !knownThenOK {
		effMode = ReplayModeEventHistory
	}

	visible, hiddenCount := evaluateReplayRecords(in.Records, effMode, playhead)
	gaps, retroNotes := evaluateReplayGaps(in.Gaps, effMode, playhead)
	seeks := collectSeekTimestamps(in.Records, winStart, winEnd, effMode)
	selectedID := pickDefaultSelectedReplayRecord(visible)

	return ReplayEvaluation{
		CaseID:                  in.CaseID,
		CaptureID:               in.CaptureID,
		Scope:                   in.Scope,
		ScopeLabel:              in.Scope.FormatScopeLabel(),
		WindowStart:             winStart,
		WindowEndExclusive:      winEnd,
		RequestedMode:           reqMode,
		EffectiveMode:           effMode,
		InitiallyPaused:         true,
		Playhead:                playhead,
		KnownThenAvailable:      knownThenOK,
		KnownThenDisabledReason: disabledReason,
		VisibleRecords:          visible,
		HiddenFutureCount:       hiddenCount,
		Gaps:                    gaps,
		RetrospectiveNotes:      retroNotes,
		SeekTimestamps:          seeks,
		SelectedRecordID:        selectedID,
		SchematicNodes:          slices.Clone(in.SchematicNodes),
		ScopeNotice:             ReplayScopeNotice,
		NoSmoothingNotice:       ReplayNoSmoothingNotice,
	}
}

// BuildReplayInputFromCasebook projects an immutable CasebookRecord (F09 / #221) into
// replay records and per-signal gaps without inventing missing Paprika receipt timestamps.
func BuildReplayInputFromCasebook(
	rec *CasebookRecord,
	mode ReplayMode,
	playhead time.Time,
) ReplayEvaluationInput {
	in := ReplayEvaluationInput{
		CaseID:             rec.CaseID,
		CaptureID:          rec.Capture.CaptureID,
		WindowStart:        rec.Capture.WindowStart,
		WindowEndExclusive: rec.Capture.WindowEndExclusive,
		Mode:               mode,
		Playhead:           playhead,
		Scope: ReplayScope{
			Service:     rec.Application,
			Environment: rec.Namespace,
		},
		SchematicNodes: defaultReplaySchematic(rec.Application, rec.Capture.SchematicNodes),
	}

	for i := range rec.Capture.Items {
		item := &rec.Capture.Items[i]
		appendReplayRecordsForItem(&in, item)
	}

	if rec.Capture.Manifest.LogsState == CasebookSignalNotCaptured ||
		rec.Capture.Manifest.LogsState == CasebookSignalUnavailable {
		in.Gaps = append(in.Gaps, ReplayTrackGap{
			GapID:             "gap-logs-unavailable",
			Track:             ReplayTrackEvidence,
			SignalName:        "logs",
			Start:             rec.Capture.WindowStart,
			EndExclusive:      rec.Capture.WindowEndExclusive,
			Reason:            firstNonEmptyCasebook(rec.Capture.Manifest.LogsReason, "Source unavailable"),
			RetrospectiveOnly: true,
		})
	}
	return in
}

func appendReplayRecordsForItem(in *ReplayEvaluationInput, item *CasebookEvidenceItem) {
	track := trackForEvidenceKind(item.Kind)
	if len(item.Points) > 0 {
		for idx := range item.Points {
			pt := &item.Points[idx]
			in.Records = append(in.Records, ReplayRecord{
				RecordID:            fmt.Sprintf("%s-pt-%d", item.EvidenceID, idx+1),
				Track:               track,
				TrackLabel:          firstNonEmptyCasebook(item.SourceQueryIdentity, string(track)),
				Title:               firstNonEmptyCasebook(pt.Label, item.Summary, item.SourceQueryIdentity),
				Summary:             firstNonEmptyCasebook(pt.Label, item.Summary),
				Status:              statusForReplayPoint(item.Kind, pt.Label),
				OccurredAt:          pt.OccurredAt.UTC(),
				CollectorObservedAt: utcIfNonZero(pt.CollectorObservedAt),
				PaprikaReceivedAt:   utcIfNonZero(pt.PaprikaReceivedAt),
				Value:               pt.Value,
				HasValue:            pt.HasValue,
				Units:               item.Units,
				Revision:            item.Revision,
				SourceEvidenceID:    item.EvidenceID,
			})
		}
		return
	}

	occurred := utcOrFallback(item.SelectedTime, item.WindowStart)
	in.Records = append(in.Records, ReplayRecord{
		RecordID:          item.EvidenceID,
		Track:             track,
		TrackLabel:        firstNonEmptyCasebook(item.SourceQueryIdentity, string(track)),
		Title:             firstNonEmptyCasebook(item.Summary, item.SourceQueryIdentity),
		Summary:           firstNonEmptyCasebook(item.Detail, item.Summary),
		Status:            statusForReplayPoint(item.Kind, item.Summary),
		OccurredAt:        occurred,
		PaprikaReceivedAt: utcIfNonZero(item.ArrivedAt),
		Units:             item.Units,
		Revision:          item.Revision,
		SourceEvidenceID:  item.EvidenceID,
	})
}

func resolveReplayBounds(start, end, playhead time.Time) (winStart, winEnd, clampedPlayhead time.Time) {
	winEnd = end.UTC()
	if winEnd.IsZero() {
		winEnd = time.Now().UTC()
	}
	winStart = start.UTC()
	if winStart.IsZero() || !winStart.Before(winEnd) {
		winStart = winEnd.Add(-12 * time.Minute)
	}
	clampedPlayhead = playhead.UTC()
	if clampedPlayhead.IsZero() {
		clampedPlayhead = winEnd
	}
	if clampedPlayhead.Before(winStart) {
		clampedPlayhead = winStart
	}
	if clampedPlayhead.After(winEnd) {
		clampedPlayhead = winEnd
	}
	return winStart, winEnd, clampedPlayhead
}

func checkKnownThenAvailability(records []ReplayRecord) (available bool, reason string) {
	if len(records) == 0 {
		return false, ReplayKnownThenMissingReceiptReason
	}
	for i := range records {
		if !records[i].PaprikaReceivedAt.IsZero() {
			return true, ""
		}
	}
	return false, ReplayKnownThenMissingReceiptReason
}

func evaluateReplayRecords(
	records []ReplayRecord,
	mode ReplayMode,
	playhead time.Time,
) (visible []EvaluatedReplayRecord, hiddenCount int32) {
	visible = make([]EvaluatedReplayRecord, 0, len(records))
	for i := range records {
		r := records[i]
		lagSec, late, lateLabel := computeArrivalLag(&r)
		if mode == ReplayModeKnownThen {
			// Strict Known then guard: requires real Paprika receipt time <= playhead.
			// Never falls back to CollectorObservedAt or OccurredAt.
			if r.PaprikaReceivedAt.IsZero() || r.PaprikaReceivedAt.After(playhead) {
				hiddenCount++
				continue
			}
			visible = append(visible, EvaluatedReplayRecord{
				Record:            r,
				Visible:           true,
				LateArrival:       late,
				ArrivalLagSeconds: lagSec,
				LateArrivalLabel:  lateLabel,
				PlacedAt:          r.PaprikaReceivedAt,
			})
			continue
		}
		// Event history places records by source occurrence time with explicit late-arrival annotation.
		visible = append(visible, EvaluatedReplayRecord{
			Record:            r,
			Visible:           true,
			LateArrival:       late,
			ArrivalLagSeconds: lagSec,
			LateArrivalLabel:  lateLabel,
			PlacedAt:          r.OccurredAt,
		})
	}
	sort.Slice(visible, func(i, j int) bool {
		if !visible[i].PlacedAt.Equal(visible[j].PlacedAt) {
			return visible[i].PlacedAt.Before(visible[j].PlacedAt)
		}
		return visible[i].Record.RecordID < visible[j].Record.RecordID
	})
	return visible, hiddenCount
}

func computeArrivalLag(r *ReplayRecord) (lagSec int64, late bool, label string) {
	if r.PaprikaReceivedAt.IsZero() || r.OccurredAt.IsZero() {
		return 0, false, ""
	}
	diff := r.PaprikaReceivedAt.Sub(r.OccurredAt)
	if diff <= 0 {
		return 0, false, ""
	}
	lagSec = int64(diff.Seconds())
	return lagSec, true, fmt.Sprintf(
		"Arrived %s later at %s UTC",
		diff.Truncate(time.Second).String(),
		r.PaprikaReceivedAt.UTC().Format("15:04:05"),
	)
}

func evaluateReplayGaps(
	raw []ReplayTrackGap,
	mode ReplayMode,
	playhead time.Time,
) (visibleGaps []ReplayTrackGap, retroNotes []string) {
	visibleGaps = make([]ReplayTrackGap, 0, len(raw))
	for i := range raw {
		g := raw[i]
		// In Known then mode, gaps that begin strictly after playhead belong to retrospective capture notes only.
		if mode == ReplayModeKnownThen && g.Start.After(playhead) {
			retroNotes = append(retroNotes, fmt.Sprintf(
				"Retrospective capture note — excluded from Known then: %s gap [%s, %s) UTC (%s).",
				g.SignalName,
				g.Start.UTC().Format("15:04"),
				g.EndExclusive.UTC().Format("15:04"),
				g.Reason,
			))
			continue
		}
		visibleGaps = append(visibleGaps, g)
	}
	return visibleGaps, retroNotes
}

func collectSeekTimestamps(records []ReplayRecord, winStart, winEnd time.Time, mode ReplayMode) []time.Time {
	seen := map[int64]bool{
		winStart.UnixMilli(): true,
		winEnd.UnixMilli():   true,
	}
	out := []time.Time{winStart, winEnd}
	for i := range records {
		ts := records[i].OccurredAt
		if mode == ReplayModeKnownThen && !records[i].PaprikaReceivedAt.IsZero() {
			ts = records[i].PaprikaReceivedAt
		}
		if ts.IsZero() || ts.Before(winStart) || ts.After(winEnd) {
			continue
		}
		ms := ts.UnixMilli()
		if !seen[ms] {
			seen[ms] = true
			out = append(out, ts.UTC())
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out
}

func pickDefaultSelectedReplayRecord(visible []EvaluatedReplayRecord) string {
	for i := len(visible) - 1; i >= 0; i-- {
		if visible[i].Record.Status == ReplayEventFailure || visible[i].Record.Track == ReplayTrackEvidence {
			return visible[i].Record.RecordID
		}
	}
	if len(visible) > 0 {
		return visible[len(visible)-1].Record.RecordID
	}
	return ""
}

func trackForEvidenceKind(kind CasebookEvidenceKind) ReplayTrackKind {
	switch kind {
	case CasebookEvidenceMetric:
		return ReplayTrackMetric
	case CasebookEvidenceEvent:
		return ReplayTrackDeployment
	case CasebookEvidenceTrace, CasebookEvidenceLog, CasebookEvidenceFinding:
		return ReplayTrackEvidence
	default:
		return ReplayTrackEvidence
	}
}

func statusForReplayPoint(kind CasebookEvidenceKind, text string) ReplayEventStatus {
	lower := strings.ToLower(text)
	switch {
	case containsAnySubstring(lower, "timeout", "fail", "error", "crash"):
		return ReplayEventFailure
	case containsAnySubstring(lower, "degrad", "elevat", "warn"):
		return ReplayEventDegraded
	case containsAnySubstring(lower, "deploy", "rollout", "release"):
		return ReplayEventChange
	case kind == CasebookEvidenceMetric:
		return ReplayEventHealthy
	default:
		return ReplayEventUnknown
	}
}

func containsAnySubstring(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

func defaultReplaySchematic(app string, nodes []string) []string {
	if len(nodes) >= 2 {
		return slices.Clone(nodes)
	}
	svc := firstNonEmptyCasebook(app, "service")
	return []string{"Client", svc, "Downstream"}
}
