package pipelines

import (
	"context"
	"fmt"
	"strings"
	"time"

	logf "sigs.k8s.io/controller-runtime/pkg/log"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/journal"
)

const (
	pipelineAppLabelKey     = "app.paprika.io/name"
	pipelineProjectLabelKey = "app.paprika.io/project"
	pipelineTriggerAnnotKey = "paprika.io/triggered-by"
)

// recordPipelineRunHistory appends one durable CategoryPipelineRun record to
// the configured execution journal when a Pipeline reaches a terminal phase.
// EventID includes execution identity and phase so repeated reconciles remain
// strictly idempotent while step retries record distinct historical runs.
func (r *PipelineReconciler) recordPipelineRunHistory(ctx context.Context, pipeline *pipelinesv1alpha1.Pipeline) {
	if r.ExecutionJournal == nil || pipeline == nil || !isTerminalPipelinePhase(pipeline.Status.Phase) {
		return
	}

	execID := resolvePipelineExecutionID(pipeline)
	outcome := strings.ToLower(string(pipeline.Status.Phase))
	eventID := fmt.Sprintf("pipeline-run/%s/%s/%s/%s", pipeline.Namespace, pipeline.Name, execID, outcome)

	runNumber, alreadyRecorded := r.nextPipelineRunNumber(pipeline.Namespace, pipeline.Name, eventID)
	if alreadyRecorded {
		return
	}

	now := r.nowUTC()
	rec := buildPipelineRunJournalRecord(pipeline, execID, outcome, eventID, runNumber, now)
	if _, err := r.ExecutionJournal.Record(&rec); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to record pipeline run history",
			"pipeline", pipeline.Name,
			"namespace", pipeline.Namespace,
			"executionID", execID,
		)
	}
}

func (r *PipelineReconciler) nowUTC() time.Time {
	if r.Clock != nil {
		return r.Clock.Now().UTC()
	}
	return time.Now().UTC()
}

func (r *PipelineReconciler) nextPipelineRunNumber(namespace, pipelineName, eventID string) (runNumber uint64, exists bool) {
	qr := r.ExecutionJournal.Query(&journal.QueryOptions{
		Namespace:  namespace,
		Categories: []journal.EventCategory{journal.CategoryPipelineRun},
		PageSize:   journal.DefaultRetentionLimit,
		Allow: func(ev *journal.EventRecord) bool {
			return ev.PipelineRun != nil && ev.PipelineRun.PipelineName == pipelineName
		},
	})
	var maxRun uint64
	for i := range qr.Events {
		ev := &qr.Events[i]
		if ev.EventID == eventID {
			return ev.PipelineRun.RunNumber, true
		}
		if ev.PipelineRun.RunNumber > maxRun {
			maxRun = ev.PipelineRun.RunNumber
		}
	}
	return maxRun + 1, false
}

func resolvePipelineExecutionID(pipeline *pipelinesv1alpha1.Pipeline) string {
	if id := strings.TrimSpace(pipeline.Status.LastExecutionID); id != "" {
		return id
	}
	if pipeline.Generation > 0 {
		return fmt.Sprintf("run-%s-g%d", pipeline.Name, pipeline.Generation)
	}
	return "run-" + pipeline.Name
}

func buildPipelineRunJournalRecord(
	pipeline *pipelinesv1alpha1.Pipeline,
	execID, outcome, eventID string,
	runNumber uint64,
	now time.Time,
) journal.EventRecord {
	stepFacts, stepsSucceeded, startedMs, finishedMs := buildPipelineRunStepFacts(pipeline, now)
	durationMs := int64(0)
	if startedMs > 0 && finishedMs >= startedMs {
		durationMs = finishedMs - startedMs
	}
	stepsTotal := clampUint32(len(pipeline.Spec.Steps))
	if stepsTotal == 0 {
		stepsTotal = clampUint32(len(stepFacts))
	}

	appName := labelOrDefault(pipeline.Labels, pipelineAppLabelKey, pipeline.Name)
	project := labelOrDefault(pipeline.Labels, pipelineProjectLabelKey, "default")
	triggeredBy := labelOrDefault(pipeline.Annotations, pipelineTriggerAnnotKey, "controller")

	return journal.EventRecord{
		EventID:       eventID,
		OccurredAt:    time.UnixMilli(finishedMs).UTC(),
		Namespace:     pipeline.Namespace,
		Project:       project,
		Application:   appName,
		Category:      journal.CategoryPipelineRun,
		Operation:     "pipeline.run",
		Title:         fmt.Sprintf("Pipeline %s %s", pipeline.Name, outcome),
		Status:        pipelinePhaseToJournalStatus(pipeline.Status.Phase),
		ResultSummary: fmt.Sprintf("%d/%d steps succeeded", stepsSucceeded, stepsTotal),
		Actor:         triggeredBy,
		ResourceRef: &journal.ExecutionResourceRef{
			Kind:      "Pipeline",
			Namespace: pipeline.Namespace,
			Name:      pipeline.Name,
			UID:       string(pipeline.UID),
		},
		PipelineRun: &journal.PipelineRunFacts{
			PipelineNamespace: pipeline.Namespace,
			PipelineName:      pipeline.Name,
			RunName:           execID,
			RunNumber:         runNumber,
			Outcome:           outcome,
			StartedAtUnixMs:   startedMs,
			FinishedAtUnixMs:  finishedMs,
			DurationMs:        durationMs,
			StepsTotal:        stepsTotal,
			StepsSucceeded:    stepsSucceeded,
			Steps:             stepFacts,
			TriggeredBy:       triggeredBy,
		},
	}
}

func buildPipelineRunStepFacts(
	pipeline *pipelinesv1alpha1.Pipeline,
	now time.Time,
) (facts []journal.PipelineRunStepFacts, succeeded uint32, startedMs, finishedMs int64) {
	images := make(map[string]string, len(pipeline.Spec.Steps))
	for _, st := range pipeline.Spec.Steps {
		images[st.Name] = st.Image
	}

	facts = make([]journal.PipelineRunStepFacts, 0, len(pipeline.Status.StepStatuses))
	for _, st := range pipeline.Status.StepStatuses {
		fact := buildOnePipelineStepFact(st, images[st.Name])
		if fact.StartedAt > 0 && (startedMs == 0 || fact.StartedAt < startedMs) {
			startedMs = fact.StartedAt
		}
		if fact.FinishedAt > finishedMs {
			finishedMs = fact.FinishedAt
		}
		if st.Phase == pipelinesv1alpha1.StepSucceeded {
			succeeded++
		}
		facts = append(facts, fact)
	}

	if startedMs == 0 {
		startedMs = fallbackPipelineStartMs(pipeline, now)
	}
	if finishedMs == 0 {
		finishedMs = now.UnixMilli()
	}
	return facts, succeeded, startedMs, finishedMs
}

func buildOnePipelineStepFact(st pipelinesv1alpha1.StepStatus, image string) journal.PipelineRunStepFacts {
	var sMs, fMs, dMs int64
	if st.StartedAt != nil && !st.StartedAt.IsZero() {
		sMs = st.StartedAt.UnixMilli()
	}
	if st.CompletedAt != nil && !st.CompletedAt.IsZero() {
		fMs = st.CompletedAt.UnixMilli()
	}
	if sMs > 0 && fMs >= sMs {
		dMs = fMs - sMs
	}
	attempts := uint32(0)
	if st.Phase != pipelinesv1alpha1.StepPending && st.Phase != pipelinesv1alpha1.StepSkipped {
		attempts = 1
	}
	return journal.PipelineRunStepFacts{
		Name:       st.Name,
		Phase:      string(st.Phase),
		StartedAt:  sMs,
		FinishedAt: fMs,
		DurationMs: dMs,
		Attempts:   attempts,
		Image:      image,
	}
}

func clampUint32(n int) uint32 {
	if n <= 0 {
		return 0
	}
	const maxU32 = int(^uint32(0))
	if n > maxU32 {
		return ^uint32(0)
	}
	return uint32(n)
}

func fallbackPipelineStartMs(pipeline *pipelinesv1alpha1.Pipeline, now time.Time) int64 {
	if pipeline.Status.LastExecutionTime != nil && !pipeline.Status.LastExecutionTime.IsZero() {
		return pipeline.Status.LastExecutionTime.UnixMilli()
	}
	if !pipeline.CreationTimestamp.IsZero() {
		return pipeline.CreationTimestamp.UnixMilli()
	}
	return now.UnixMilli()
}

func pipelinePhaseToJournalStatus(phase pipelinesv1alpha1.PipelinePhase) journal.EventStatus {
	switch phase {
	case pipelinesv1alpha1.PipelineRunning:
		return journal.StatusStarted
	case pipelinesv1alpha1.PipelineSucceeded:
		return journal.StatusPassed
	case pipelinesv1alpha1.PipelineFailed:
		return journal.StatusFailed
	case pipelinesv1alpha1.PipelineCancelled:
		return journal.StatusAborted
	default:
		return journal.StatusUnknown
	}
}

func labelOrDefault(m map[string]string, key, fallback string) string {
	if m != nil {
		if v := strings.TrimSpace(m[key]); v != "" {
			return v
		}
	}
	return fallback
}
