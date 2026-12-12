package apiserver

import (
	"context"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/engine"
)

const (
	retryNextExecutionIDNote = "Assigned after acceptance"
	retryScopeNotice         = "Ordinary pipeline step retry resets only the selected step and its transitive descendants on this Pipeline. It is distinct from application candidate verification retry, which starts a new verification Pipeline under the 32-attempt promotion limit."
)

// GetPipelineRetryPreview projects the exact selected-step retry impact and
// Kubernetes execution stop-check evidence without mutating the Pipeline.
func (s *PaprikaServer) GetPipelineRetryPreview(
	ctx context.Context,
	req *connect.Request[paprikav1.GetPipelineRetryPreviewRequest],
) (*connect.Response[paprikav1.GetPipelineRetryPreviewResponse], error) {
	if req.Msg.StepName == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("step_name is required"))
	}
	pipeline, err := s.getPipeline(ctx, req.Msg.PipelineNamespace, req.Msg.PipelineName)
	if err != nil {
		return nil, err
	}

	preview, err := s.buildPipelineRetryPreview(ctx, pipeline, req.Msg.StepName)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(preview), nil
}

func (s *PaprikaServer) buildPipelineRetryPreview(
	ctx context.Context,
	pipeline *pipelinesv1alpha1.Pipeline,
	stepName string,
) (*paprikav1.GetPipelineRetryPreviewResponse, error) {
	specStep, inSpec := findPipelineSpecStep(pipeline.Spec.Steps, stepName)
	statusStep, inStatus := findPipelineStepStatus(pipeline.Status.StepStatuses, stepName)
	if !inSpec && !inStatus {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("step %q not found", stepName))
	}

	stopStatus := engine.InspectPipelineJobsStopStatus(ctx, s.k8sClient, s.controlPlaneNamespace, pipeline.Name)
	phaseByStep := pipelineStepPhaseMap(pipeline.Status.StepStatuses)

	blockers := collectPipelineRetryBlockers(pipeline, stepName, specStep, inSpec, statusStep, inStatus, phaseByStep, &stopStatus)
	affected := pipelineRetryAffectedSteps(pipeline.Spec.Steps, stepName)
	directDeps, allPrereqs := pipelineStepPrerequisites(pipeline.Spec.Steps, stepName)
	jobSteps := observedJobStepSet(stopStatus.Jobs)

	steps, preservedCount, rerunCount, resetCount := buildRetryStepImpacts(
		pipeline.Spec.Steps,
		stepName,
		phaseByStep,
		affected,
		directDeps,
		allPrereqs,
		jobSteps,
	)

	now := time.Now().UTC()
	if s.Clock != nil {
		now = s.Clock.Now().UTC()
	}

	selectedPhase := ""
	if inStatus {
		selectedPhase = string(statusStep.Phase)
	}

	return &paprikav1.GetPipelineRetryPreviewResponse{
		PipelineNamespace:   pipeline.Namespace,
		PipelineName:        pipeline.Name,
		PipelineUid:         string(pipeline.UID),
		Generation:          pipeline.Generation,
		ObservedGeneration:  pipeline.Status.ObservedGeneration,
		ResourceVersion:     pipeline.ResourceVersion,
		CurrentExecutionId:  pipeline.Status.LastExecutionID,
		PipelinePhase:       string(pipeline.Status.Phase),
		SelectedStep:        stepName,
		SelectedStepPhase:   selectedPhase,
		ObservedAtUnixMs:    now.UnixMilli(),
		Eligible:            len(blockers) == 0,
		IsCancelledPipeline: pipeline.Status.Phase == pipelinesv1alpha1.PipelineCancelled,
		Blockers:            blockers,
		Steps:               steps,
		PreservedCount:      preservedCount,
		AffectedCount:       rerunCount + resetCount,
		RerunCount:          rerunCount,
		ResetCount:          resetCount,
		StopCheck:           convertPipelineRetryStopCheck(&stopStatus),
		NextExecutionIdNote: retryNextExecutionIDNote,
		ScopeNotice:         retryScopeNotice,
	}, nil
}

func validateRetryStepBinding(pipeline *pipelinesv1alpha1.Pipeline, req *paprikav1.RetryStepRequest) error {
	if req.ExpectedPipelineUid != nil && string(pipeline.UID) != *req.ExpectedPipelineUid {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(
			"pipeline identity changed since retry preview (expected UID %q, current UID %q); refresh preview before retrying",
			*req.ExpectedPipelineUid, string(pipeline.UID),
		))
	}
	if req.ExpectedObservedGeneration != nil && pipeline.Status.ObservedGeneration != *req.ExpectedObservedGeneration {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(
			"pipeline observed generation changed since retry preview (expected %d, current %d); refresh preview before retrying",
			*req.ExpectedObservedGeneration, pipeline.Status.ObservedGeneration,
		))
	}
	if req.ExpectedResourceVersion != nil && pipeline.ResourceVersion != *req.ExpectedResourceVersion {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New(
			"pipeline status changed since retry preview (resource version mismatch); refresh preview before retrying",
		))
	}
	if req.ExpectedExecutionId != nil && pipeline.Status.LastExecutionID != *req.ExpectedExecutionId {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(
			"pipeline execution attempt changed since retry preview (expected %q, current %q); refresh preview before retrying",
			*req.ExpectedExecutionId, pipeline.Status.LastExecutionID,
		))
	}
	return nil
}

func collectPipelineRetryBlockers(
	pipeline *pipelinesv1alpha1.Pipeline,
	stepName string,
	specStep *pipelinesv1alpha1.PipelineStep,
	inSpec bool,
	statusStep *pipelinesv1alpha1.StepStatus,
	inStatus bool,
	phaseByStep map[string]pipelinesv1alpha1.StepPhase,
	stopStatus *engine.PipelineRetryStopStatus,
) []*paprikav1.PipelineRetryBlocker {
	var blockers []*paprikav1.PipelineRetryBlocker
	blockers = append(blockers, collectPipelineStateBlockers(pipeline)...)
	blockers = append(blockers, collectStepEligibilityBlockers(stepName, specStep, inSpec, statusStep, inStatus, phaseByStep)...)
	if !stopStatus.Passed {
		code := "STOP_CHECK_FAILED"
		if stopStatus.EvidenceUncertain {
			code = "STOP_CHECK_UNCERTAIN"
		}
		blockers = append(blockers, &paprikav1.PipelineRetryBlocker{
			Code:    code,
			Message: stopStatus.BlockingReason,
		})
	}
	return blockers
}

func collectPipelineStateBlockers(pipeline *pipelinesv1alpha1.Pipeline) []*paprikav1.PipelineRetryBlocker {
	var blockers []*paprikav1.PipelineRetryBlocker
	switch {
	case pipeline.Status.Phase == pipelinesv1alpha1.PipelineCancelled:
		blockers = append(blockers, &paprikav1.PipelineRetryBlocker{
			Code:    "PIPELINE_CANCELLED",
			Message: "Cancelled executions cannot be retried in place; start a new Pipeline instead.",
		})
	case pipeline.Status.Phase != pipelinesv1alpha1.PipelineFailed:
		blockers = append(blockers, &paprikav1.PipelineRetryBlocker{
			Code:    "PIPELINE_NOT_FAILED",
			Message: fmt.Sprintf("Retry requires an observed Failed pipeline (current phase is %q).", pipeline.Status.Phase),
		})
	}
	if pipeline.Status.ObservedGeneration != pipeline.Generation {
		blockers = append(blockers, &paprikav1.PipelineRetryBlocker{
			Code: "GENERATION_UNOBSERVED",
			Message: fmt.Sprintf(
				"Pipeline spec generation %d has not been observed by the controller yet (observed generation %d).",
				pipeline.Generation, pipeline.Status.ObservedGeneration,
			),
		})
	}
	if _, err := engine.ResolveDAG(pipeline.Spec.Steps); err != nil {
		blockers = append(blockers, &paprikav1.PipelineRetryBlocker{
			Code:    "INVALID_DAG",
			Message: fmt.Sprintf("Invalid pipeline specification: %v", err),
		})
	}
	return blockers
}

func collectStepEligibilityBlockers(
	stepName string,
	specStep *pipelinesv1alpha1.PipelineStep,
	inSpec bool,
	statusStep *pipelinesv1alpha1.StepStatus,
	inStatus bool,
	phaseByStep map[string]pipelinesv1alpha1.StepPhase,
) []*paprikav1.PipelineRetryBlocker {
	var blockers []*paprikav1.PipelineRetryBlocker
	if !inSpec {
		blockers = append(blockers, &paprikav1.PipelineRetryBlocker{
			Code:     "STEP_NOT_IN_SPEC",
			StepName: stepName,
			Message:  fmt.Sprintf("Step %q is absent from the current pipeline specification.", stepName),
		})
	}
	if !inStatus {
		blockers = append(blockers, &paprikav1.PipelineRetryBlocker{
			Code:     "STEP_NOT_IN_STATUS",
			StepName: stepName,
			Message:  fmt.Sprintf("Step %q has no recorded execution status yet.", stepName),
		})
	} else if statusStep.Phase != pipelinesv1alpha1.StepFailed && statusStep.Phase != pipelinesv1alpha1.StepSkipped {
		blockers = append(blockers, &paprikav1.PipelineRetryBlocker{
			Code:     "STEP_PHASE_INELIGIBLE",
			StepName: stepName,
			Message:  fmt.Sprintf("Cannot retry step %q in phase %s; only Failed or Skipped steps are eligible.", stepName, statusStep.Phase),
		})
	}
	if inSpec {
		for _, dep := range specStep.Depends {
			depPhase := phaseByStep[dep]
			if depPhase != pipelinesv1alpha1.StepSucceeded {
				blockers = append(blockers, &paprikav1.PipelineRetryBlocker{
					Code:     "PREREQUISITE_UNSATISFIED",
					StepName: dep,
					Message:  fmt.Sprintf("Retry prerequisite %q (currently %s) before step %q.", dep, fallbackStepPhase(depPhase), stepName),
				})
			}
		}
	}
	return blockers
}

func buildRetryStepImpacts(
	specSteps []pipelinesv1alpha1.PipelineStep,
	selectedStep string,
	phaseByStep map[string]pipelinesv1alpha1.StepPhase,
	affected map[string]bool,
	directDeps map[string]bool,
	allPrereqs map[string]bool,
	jobSteps map[string]bool,
) (impacts []*paprikav1.PipelineRetryStepImpact, preservedCount, rerunCount, resetCount uint32) {
	impacts = make([]*paprikav1.PipelineRetryStepImpact, 0, len(specSteps))
	for i := range specSteps {
		step := &specSteps[i]
		phase := phaseByStep[step.Name]
		selected := step.Name == selectedStep
		isPrereq := allPrereqs[step.Name]
		unsatisfied := directDeps[step.Name] && phase != pipelinesv1alpha1.StepSucceeded

		var disposition paprikav1.PipelineRetryDisposition
		var reason string
		resetsBudget := false

		switch {
		case selected:
			disposition = paprikav1.PipelineRetryDisposition_PIPELINE_RETRY_DISPOSITION_RERUN
			reason = "Selected step reruns in the new attempt."
			resetsBudget = true
			rerunCount++
		case affected[step.Name]:
			disposition = paprikav1.PipelineRetryDisposition_PIPELINE_RETRY_DISPOSITION_RESET
			reason = fmt.Sprintf("Transitive descendant of %s; resets to Pending.", selectedStep)
			resetsBudget = true
			resetCount++
		default:
			disposition = paprikav1.PipelineRetryDisposition_PIPELINE_RETRY_DISPOSITION_PRESERVED
			preservedCount++
			switch {
			case unsatisfied:
				reason = fmt.Sprintf("Unsatisfied prerequisite for %s; must succeed before retrying.", selectedStep)
			case isPrereq:
				reason = "Completed prerequisite preserved from the prior attempt."
			default:
				reason = "Unrelated branch preserved from the prior attempt."
			}
		}

		configuredRetries := safeInt32(step.Retry)
		impacts = append(impacts, &paprikav1.PipelineRetryStepImpact{
			Name:                    step.Name,
			CurrentPhase:            string(phase),
			Disposition:             disposition,
			Reason:                  reason,
			Selected:                selected,
			IsPrerequisite:          isPrereq,
			PrerequisiteUnsatisfied: unsatisfied,
			ConfiguredRetries:       configuredRetries,
			ResetsRetryBudget:       resetsBudget,
			RetryBudgetNote:         formatRetryBudgetNote(configuredRetries, resetsBudget),
			HasPriorJob:             jobSteps[step.Name],
		})
	}
	return impacts, preservedCount, rerunCount, resetCount
}

func formatRetryBudgetNote(configuredRetries int32, resetsBudget bool) string {
	if !resetsBudget {
		return "Prior result preserved; no new attempt scheduled."
	}
	if configuredRetries <= 0 {
		return "Resets to 1 initial attempt (0 automatic retries configured)."
	}
	if configuredRetries == 1 {
		return "Full retry budget resets (1 initial attempt + 1 automatic retry)."
	}
	return fmt.Sprintf("Full retry budget resets (1 initial attempt + %d automatic retries).", configuredRetries)
}

func convertPipelineRetryStopCheck(status *engine.PipelineRetryStopStatus) *paprikav1.PipelineRetryStopCheck {
	jobs := make([]*paprikav1.PipelineRetryJobEvidence, 0, len(status.Jobs))
	for i := range status.Jobs {
		job := &status.Jobs[i]
		jobs = append(jobs, &paprikav1.PipelineRetryJobEvidence{
			Namespace:  job.Namespace,
			Name:       job.Name,
			StepName:   job.StepName,
			Terminal:   job.Terminal,
			Condition:  job.Condition,
			ActivePods: job.ActivePods,
			Deleting:   job.Deleting,
		})
	}
	return &paprikav1.PipelineRetryStopCheck{
		ExecutionNamespace: status.ExecutionNamespace,
		Passed:             status.Passed,
		AllJobsTerminal:    status.AllJobsTerminal,
		ActivePodCount:     status.ActivePodCount,
		AnyDeleting:        status.AnyDeleting,
		EvidenceUncertain:  status.EvidenceUncertain,
		OldJobSummary:      status.OldJobSummary,
		DeletionSummary:    status.DeletionSummary,
		BlockingReason:     status.BlockingReason,
		Jobs:               jobs,
	}
}

func findPipelineSpecStep(steps []pipelinesv1alpha1.PipelineStep, name string) (*pipelinesv1alpha1.PipelineStep, bool) {
	for i := range steps {
		if steps[i].Name == name {
			return &steps[i], true
		}
	}
	return nil, false
}

func findPipelineStepStatus(statuses []pipelinesv1alpha1.StepStatus, name string) (*pipelinesv1alpha1.StepStatus, bool) {
	for i := range statuses {
		if statuses[i].Name == name {
			return &statuses[i], true
		}
	}
	return nil, false
}

func pipelineStepPhaseMap(statuses []pipelinesv1alpha1.StepStatus) map[string]pipelinesv1alpha1.StepPhase {
	phases := make(map[string]pipelinesv1alpha1.StepPhase, len(statuses))
	for i := range statuses {
		phases[statuses[i].Name] = statuses[i].Phase
	}
	return phases
}

func pipelineStepPrerequisites(steps []pipelinesv1alpha1.PipelineStep, target string) (direct, all map[string]bool) {
	depsByStep := make(map[string][]string, len(steps))
	for i := range steps {
		depsByStep[steps[i].Name] = steps[i].Depends
	}

	direct = make(map[string]bool, len(depsByStep[target]))
	all = make(map[string]bool)
	queue := make([]string, 0, len(depsByStep[target]))
	for _, dep := range depsByStep[target] {
		direct[dep] = true
		if !all[dep] {
			all[dep] = true
			queue = append(queue, dep)
		}
	}
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		for _, dep := range depsByStep[curr] {
			if !all[dep] {
				all[dep] = true
				queue = append(queue, dep)
			}
		}
	}
	return direct, all
}

func observedJobStepSet(jobs []engine.PipelineRetryJobStatus) map[string]bool {
	set := make(map[string]bool, len(jobs))
	for i := range jobs {
		if jobs[i].StepName != "" {
			set[jobs[i].StepName] = true
		}
	}
	return set
}

func fallbackStepPhase(phase pipelinesv1alpha1.StepPhase) string {
	if phase == "" {
		return "Pending"
	}
	return string(phase)
}
