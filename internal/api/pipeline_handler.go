package apiserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"connectrpc.com/connect"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/events"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/engine"
)

const (
	pipelineLabelKey = "paprika.io/pipeline"
	stepLabelKey     = "paprika.io/step"
	jobNameLabelKey  = "job-name"
)

func (s *PaprikaServer) getPipeline(ctx context.Context, namespace, name string) (*pipelinesv1alpha1.Pipeline, error) {
	var pipeline pipelinesv1alpha1.Pipeline
	if err := s.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &pipeline); err != nil {
		return nil, fmt.Errorf("getting pipeline: %w", err)
	}
	if !s.authorizeProjectFromLabels(ctx, &pipeline, auth.ResourcePipelines) {
		return nil, connect.NewError(connect.CodePermissionDenied, auth.ErrUnauthorized)
	}
	return &pipeline, nil
}

func checkTerminalPipelinePhase(phase pipelinesv1alpha1.PipelinePhase) bool {
	return phase == pipelinesv1alpha1.PipelineSucceeded ||
		phase == pipelinesv1alpha1.PipelineFailed ||
		phase == pipelinesv1alpha1.PipelineCancelled
}

// getPipelineForWrite reads a pipeline and authorizes procedure in the
// pipeline's own project.
func (s *PaprikaServer) getPipelineForWrite(ctx context.Context, procedure, namespace, name string) (*pipelinesv1alpha1.Pipeline, error) {
	pipeline, err := s.getPipeline(ctx, namespace, name)
	if err != nil {
		return nil, err
	}
	action, resource := auth.ActionFor(procedure)
	if err := s.authorizeLabeledProject(ctx, action, resource, pipeline); err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}
	return pipeline, nil
}

// GetPipeline returns a single pipeline by name and namespace.
func (s *PaprikaServer) GetPipeline(
	ctx context.Context,
	req *connect.Request[paprikav1.GetPipelineRequest],
) (*connect.Response[paprikav1.GetPipelineResponse], error) {
	pipeline, err := s.getPipeline(ctx, req.Msg.Namespace, req.Msg.Name)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&paprikav1.GetPipelineResponse{
		Pipeline: convertPipeline(pipeline),
	}), nil
}

// RetryStep resets a failed or skipped step to Pending so the pipeline
// controller will execute it again.
func (s *PaprikaServer) RetryStep(
	ctx context.Context,
	req *connect.Request[paprikav1.RetryStepRequest],
) (*connect.Response[paprikav1.RetryStepResponse], error) {
	pipeline, err := s.getPipelineForWrite(ctx, v1connect.PaprikaServiceRetryStepProcedure, req.Msg.PipelineNamespace, req.Msg.PipelineName)
	if err != nil {
		return nil, err
	}

	if err := validateRetryStepBinding(pipeline, req.Msg); err != nil {
		return nil, err
	}
	if err := validatePipelineRetry(pipeline); err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	if err := validatePipelineRetryStep(pipeline, req.Msg.StepName); err != nil {
		return nil, err
	}
	if err := s.validatePipelineRetryJobs(ctx, pipeline.Name); err != nil {
		return nil, err
	}
	if err := resetPipelineRetry(pipeline, req.Msg.StepName); err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}

	if err := s.client.Status().Update(ctx, pipeline); err != nil {
		if apierrors.IsConflict(err) {
			return nil, connect.NewError(connect.CodeFailedPrecondition,
				errors.New("pipeline status changed concurrently during retry; refresh preview before retrying"))
		}
		return nil, fmt.Errorf("updating pipeline status: %w", err)
	}
	s.publishPipelineEvent(ctx, pipeline, req.Msg.StepName)
	return connect.NewResponse(&paprikav1.RetryStepResponse{
		ExecutionId:     pipeline.Status.LastExecutionID,
		ResourceVersion: pipeline.ResourceVersion,
	}), nil
}

func validatePipelineRetry(pipeline *pipelinesv1alpha1.Pipeline) error {
	if pipeline.Status.Phase != pipelinesv1alpha1.PipelineFailed || pipeline.Status.ObservedGeneration != pipeline.Generation {
		return fmt.Errorf("retry requires an observed Failed pipeline; cancelled executions require a new Pipeline (current phase is %q)", pipeline.Status.Phase)
	}
	if _, err := engine.ResolveDAG(pipeline.Spec.Steps); err != nil {
		return fmt.Errorf("invalid pipeline specification: %w", err)
	}
	return nil
}

func validatePipelineRetryStep(pipeline *pipelinesv1alpha1.Pipeline, name string) error {
	for _, st := range pipeline.Status.StepStatuses {
		if st.Name != name {
			continue
		}
		if st.Phase != pipelinesv1alpha1.StepFailed && st.Phase != pipelinesv1alpha1.StepSkipped {
			return connect.NewError(connect.CodeFailedPrecondition,
				fmt.Errorf("cannot retry step %q in phase %s", name, st.Phase))
		}
		return nil
	}
	return connect.NewError(connect.CodeNotFound, fmt.Errorf("step %q not found", name))
}

func (s *PaprikaServer) validatePipelineRetryJobs(ctx context.Context, pipelineName string) error {
	if err := engine.ValidatePipelineJobsStopped(ctx, s.k8sClient, s.controlPlaneNamespace, pipelineName); err != nil {
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return nil
}

// Reset the requested step and its descendants, preserving unrelated successful
// work. The workflow engine gives every pending step its full configured retry
// budget and creates new Jobs; timestamps and logs cannot describe the old run.
func resetPipelineRetry(pipeline *pipelinesv1alpha1.Pipeline, name string) error {
	if err := validatePipelineRetryDependencies(pipeline, name); err != nil {
		return err
	}
	affected := pipelineRetryAffectedSteps(pipeline.Spec.Steps, name)
	for i, status := range pipeline.Status.StepStatuses {
		if affected[status.Name] {
			pipeline.Status.StepStatuses[i] = pipelinesv1alpha1.StepStatus{Name: status.Name, Phase: pipelinesv1alpha1.StepPending}
		}
	}
	now := metav1.Now()
	pipeline.Status.Phase = pipelinesv1alpha1.PipelineRunning
	pipeline.Status.LastExecutionTime = &now
	pipeline.Status.LastExecutionID = fmt.Sprintf("retry-%d", now.UnixNano())
	return nil
}

func validatePipelineRetryDependencies(pipeline *pipelinesv1alpha1.Pipeline, name string) error {
	phases := make(map[string]pipelinesv1alpha1.StepPhase, len(pipeline.Status.StepStatuses))
	for _, status := range pipeline.Status.StepStatuses {
		phases[status.Name] = status.Phase
	}
	for _, step := range pipeline.Spec.Steps {
		if step.Name != name {
			continue
		}
		for _, dependency := range step.Depends {
			if phases[dependency] != pipelinesv1alpha1.StepSucceeded {
				return fmt.Errorf("retry prerequisite %q before step %q", dependency, name)
			}
		}
		return nil
	}
	return fmt.Errorf("step %q is absent from the current pipeline specification", name)
}

func pipelineRetryAffectedSteps(steps []pipelinesv1alpha1.PipelineStep, name string) map[string]bool {
	affected := map[string]bool{name: true}
	for changed := true; changed; {
		changed = false
		for _, step := range steps {
			for _, dependency := range step.Depends {
				if affected[dependency] && !affected[step.Name] {
					affected[step.Name], changed = true, true
				}
			}
		}
	}
	return affected
}

// SkipStep marks a pending step as skipped.
func (s *PaprikaServer) SkipStep(
	ctx context.Context,
	req *connect.Request[paprikav1.SkipStepRequest],
) (*connect.Response[paprikav1.SkipStepResponse], error) {
	pipeline, err := s.getPipelineForWrite(ctx, v1connect.PaprikaServiceSkipStepProcedure, req.Msg.PipelineNamespace, req.Msg.PipelineName)
	if err != nil {
		return nil, err
	}

	found := false
	now := metav1.Now()
	for i, st := range pipeline.Status.StepStatuses {
		if st.Name != req.Msg.StepName {
			continue
		}
		if st.Phase != pipelinesv1alpha1.StepPending {
			return nil, connect.NewError(connect.CodeFailedPrecondition,
				fmt.Errorf("cannot skip step %q in phase %s", req.Msg.StepName, st.Phase))
		}
		pipeline.Status.StepStatuses[i].Phase = pipelinesv1alpha1.StepSkipped
		pipeline.Status.StepStatuses[i].CompletedAt = &now
		found = true
		break
	}
	if !found {
		return nil, connect.NewError(connect.CodeNotFound,
			fmt.Errorf("step %q not found", req.Msg.StepName))
	}

	if err := s.client.Status().Update(ctx, pipeline); err != nil {
		return nil, fmt.Errorf("updating pipeline status: %w", err)
	}
	s.publishPipelineEvent(ctx, pipeline, req.Msg.StepName)
	return connect.NewResponse(&paprikav1.SkipStepResponse{}), nil
}

// CancelPipeline cancels a running pipeline and deletes its active Jobs.
func (s *PaprikaServer) CancelPipeline(
	ctx context.Context,
	req *connect.Request[paprikav1.CancelPipelineRequest],
) (*connect.Response[paprikav1.CancelPipelineResponse], error) {
	pipeline, err := s.getPipelineForWrite(ctx, v1connect.PaprikaServiceCancelPipelineProcedure, req.Msg.Namespace, req.Msg.Name)
	if err != nil {
		return nil, err
	}

	if checkTerminalPipelinePhase(pipeline.Status.Phase) {
		return nil, connect.NewError(connect.CodeFailedPrecondition,
			fmt.Errorf("pipeline already in terminal phase %s", pipeline.Status.Phase))
	}

	cancelPipelineStatus(pipeline)
	if err := s.client.Status().Update(ctx, pipeline); err != nil {
		return nil, fmt.Errorf("updating pipeline status: %w", err)
	}

	if err := s.deletePipelineJobs(ctx, pipeline); err != nil {
		return nil, err
	}

	s.publishPipelineEvent(ctx, pipeline, "")
	return connect.NewResponse(&paprikav1.CancelPipelineResponse{}), nil
}

func cancelPipelineStatus(pipeline *pipelinesv1alpha1.Pipeline) {
	pipeline.Status.Phase = pipelinesv1alpha1.PipelineCancelled
	now := metav1.Now()
	for i, st := range pipeline.Status.StepStatuses {
		if st.Phase == pipelinesv1alpha1.StepRunning {
			pipeline.Status.StepStatuses[i].Phase = pipelinesv1alpha1.StepCancelled
			pipeline.Status.StepStatuses[i].CompletedAt = &now
		}
	}
}

func (s *PaprikaServer) deletePipelineJobs(ctx context.Context, pipeline *pipelinesv1alpha1.Pipeline) error {
	if s.k8sClient == nil {
		return nil
	}
	if err := s.k8sClient.BatchV1().Jobs(pipeline.Namespace).DeleteCollection(ctx,
		metav1.DeleteOptions{},
		metav1.ListOptions{LabelSelector: fmt.Sprintf("%s=%s", pipelineLabelKey, pipeline.Name)},
	); err != nil {
		return fmt.Errorf("deleting pipeline jobs: %w", err)
	}
	return nil
}

// GetStepLogs returns the logs for a single pipeline step, preferring the most
// recent Job when a step has been retried.
func (s *PaprikaServer) GetStepLogs(
	ctx context.Context,
	req *connect.Request[paprikav1.GetStepLogsRequest],
) (*connect.Response[paprikav1.GetStepLogsResponse], error) {
	pipeline, err := s.getPipeline(ctx, req.Msg.PipelineNamespace, req.Msg.PipelineName)
	if err != nil {
		return nil, err
	}
	_ = pipeline
	if s.k8sClient == nil {
		return nil, connect.NewError(connect.CodeUnimplemented,
			errors.New("step logs are not available on this server"))
	}

	job, err := s.findLatestStepJob(ctx, req.Msg.PipelineNamespace, req.Msg.PipelineName, req.Msg.StepName)
	if err != nil {
		return nil, err
	}

	pod, err := s.findJobPod(ctx, req.Msg.PipelineNamespace, job.Name)
	if err != nil {
		return nil, err
	}

	logs, err := s.streamPodLogs(ctx, s.k8sClient, req.Msg.PipelineNamespace, pod.Name, req.Msg.TailLines)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&paprikav1.GetStepLogsResponse{Logs: logs}), nil
}

func (s *PaprikaServer) findLatestStepJob(ctx context.Context, namespace, pipelineName, stepName string) (*batchv1.Job, error) {
	jobs, err := s.k8sClient.BatchV1().Jobs(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("%s=%s,%s=%s", pipelineLabelKey, pipelineName, stepLabelKey, stepName),
	})
	if err != nil {
		return nil, fmt.Errorf("listing step jobs: %w", err)
	}
	if len(jobs.Items) == 0 {
		return nil, connect.NewError(connect.CodeNotFound,
			fmt.Errorf("step %q has not been executed", stepName))
	}

	sort.Slice(jobs.Items, func(i, j int) bool {
		return jobs.Items[i].CreationTimestamp.After(jobs.Items[j].CreationTimestamp.Time)
	})
	return &jobs.Items[0], nil
}

func (s *PaprikaServer) findJobPod(ctx context.Context, namespace, jobName string) (*corev1.Pod, error) {
	pods, err := s.k8sClient.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("%s=%s", jobNameLabelKey, jobName),
	})
	if err != nil {
		return nil, fmt.Errorf("listing job pods: %w", err)
	}
	if len(pods.Items) == 0 {
		return nil, connect.NewError(connect.CodeNotFound,
			errors.New("logs for step are no longer available"))
	}
	return &pods.Items[0], nil
}

// streamPodLogs reads a pod's tail from the cluster the client reaches. Callers
// pass the client deliberately: pipeline step logs live on the control plane's
// own cluster, while resource logs come from the application's.
func (s *PaprikaServer) streamPodLogs(ctx context.Context, typed kubernetes.Interface, namespace, podName string, tailLines int32) (string, error) {
	podLogOpts := &corev1.PodLogOptions{}
	if tailLines > 0 {
		tl := int64(min(tailLines, 10000))
		podLogOpts.TailLines = &tl
	}

	logStream, err := typed.CoreV1().Pods(namespace).GetLogs(podName, podLogOpts).Stream(ctx)
	if err != nil {
		return "", fmt.Errorf("streaming step logs: %w", err)
	}
	defer func() {
		if cerr := logStream.Close(); cerr != nil {
			// ignore close errors; logs were already read or stream failed
			_ = cerr
		}
	}()

	buf := new(strings.Builder)
	if _, err := io.Copy(buf, logStream); err != nil {
		return "", fmt.Errorf("reading step logs: %w", err)
	}
	return buf.String(), nil
}

func (s *PaprikaServer) publishPipelineEvent(ctx context.Context, pipeline *pipelinesv1alpha1.Pipeline, stepName string) {
	if s.broker == nil {
		return
	}
	phase := string(pipeline.Status.Phase)
	if stepName != "" {
		for _, st := range pipeline.Status.StepStatuses {
			if st.Name == stepName {
				phase = string(st.Phase)
				break
			}
		}
	}
	evt, err := events.NewEvent(events.TypePipeline, events.EventPayload{
		ResourceType: events.TypePipeline,
		Name:         stepName,
		Namespace:    pipeline.Namespace,
		Phase:        phase,
		Timestamp:    time.Now().UTC().Format(time.RFC3339),
	}, s.Clock)
	if err != nil {
		return
	}
	topic := fmt.Sprintf("pipeline/%s/%s", pipeline.Namespace, pipeline.Name)
	s.broker.Publish(ctx, topic, evt)
}
