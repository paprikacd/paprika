package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	pipelinesv1alpha1 "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	"github.com/benebsworth/paprika/internal/journal"
)

const (
	pipelineLabel     = "paprika.io/pipeline"
	pipelineStepLabel = "paprika.io/step"
	// stepPodMarker names a step's pod, so its log can be told from an application's.
	stepPodMarker = "-step-"
	earlierRuns   = 5
)

// seedPipelineRuns leaves what a control plane leaves behind after running the
// seeded pipelines: a Job and a finished pod for every step of the last run, and
// the recorded history of that run and the ones before it.
func seedPipelineRuns(ctx context.Context, c client.Client, jStore *journal.Store, now time.Time) error {
	var pipelines pipelinesv1alpha1.PipelineList
	if err := c.List(ctx, &pipelines); err != nil {
		return fmt.Errorf("list seeded pipelines: %w", err)
	}
	for i := range pipelines.Items {
		p := &pipelines.Items[i]
		if p.Status.LastExecutionID == "" {
			continue
		}
		for j := range p.Status.StepStatuses {
			if err := seedStepJob(ctx, c, p, &p.Status.StepStatuses[j]); err != nil {
				return err
			}
		}
		if err := recordPipelineRuns(ctx, jStore, p, now); err != nil {
			return err
		}
	}
	return nil
}

func seedStepJob(ctx context.Context, c client.Client, p *pipelinesv1alpha1.Pipeline, status *pipelinesv1alpha1.StepStatus) error {
	image := stepImage(p, status.Name)
	labels := map[string]string{pipelineLabel: p.Name, pipelineStepLabel: status.Name}
	spec := corev1.PodSpec{
		RestartPolicy: corev1.RestartPolicyNever,
		Containers:    []corev1.Container{{Name: "step", Image: image}},
	}
	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{Name: p.Name + stepPodMarker + status.Name, Namespace: p.Namespace, Labels: labels},
		Spec:       batchv1.JobSpec{Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels}, Spec: spec}},
	}
	if err := c.Create(ctx, job); err != nil {
		return fmt.Errorf("create job for step %s of %s/%s: %w", status.Name, p.Namespace, p.Name, err)
	}
	podLabels := copyStringMap(labels)
	podLabels["job-name"] = job.Name
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: job.Name + "-r7k2d", Namespace: p.Namespace, Labels: podLabels,
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(job, batchv1.SchemeGroupVersion.WithKind("Job"))},
		},
		Spec: spec,
		Status: corev1.PodStatus{
			Phase: corev1.PodSucceeded,
			ContainerStatuses: []corev1.ContainerStatus{{
				Name: "step", Image: image,
				State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
					Reason: "Completed", StartedAt: *status.StartedAt, FinishedAt: *status.CompletedAt,
				}},
			}},
		},
	}
	return createAndUpdateStatus(ctx, c, pod)
}

func stepImage(p *pipelinesv1alpha1.Pipeline, step string) string {
	for i := range p.Spec.Steps {
		if p.Spec.Steps[i].Name == step {
			return p.Spec.Steps[i].Image
		}
	}
	return "unknown"
}

// recordPipelineRuns records the last run as the pipeline's status tells it, and
// the same steps once every few hours before that. The third run back failed.
func recordPipelineRuns(ctx context.Context, jStore *journal.Store, p *pipelinesv1alpha1.Pipeline, now time.Time) error {
	if jStore == nil {
		return nil
	}
	for back := earlierRuns; back >= 0; back-- {
		shift := time.Duration(back) * 5 * time.Hour
		failed := back == 3
		run := pipelineRunFacts(p, shift, failed)
		status, summary := journal.StatusPassed, "Every step finished"
		if failed {
			status, summary = journal.StatusFailed, run.Steps[len(run.Steps)-1].Name+" failed"
		}
		finished := time.UnixMilli(run.FinishedAtUnixMs).UTC()
		if finished.After(now) {
			finished = now
		}
		if _, err := jStore.RecordPipelineRun(ctx, &journal.EventRecord{
			EventID: "run-" + p.Name + "-" + run.RunName, Namespace: p.Namespace, Project: p.Labels["paprika.io/project"],
			Application: p.Labels["app.paprika.io/name"], Category: journal.CategoryPipelineRun,
			Operation: "pipeline_run", Title: p.Name + " finished", Status: status, ResultSummary: summary,
			Actor: "paprika-pipeline-controller", OccurredAt: finished, RecordedAt: finished, PipelineRun: run,
		}); err != nil {
			return fmt.Errorf("record run %s of %s/%s: %w", run.RunName, p.Namespace, p.Name, err)
		}
	}
	return nil
}

func pipelineRunFacts(p *pipelinesv1alpha1.Pipeline, shift time.Duration, failed bool) *journal.PipelineRunFacts {
	run := &journal.PipelineRunFacts{
		PipelineNamespace: p.Namespace, PipelineName: p.Name, RunName: p.Status.LastExecutionID,
		Outcome: "succeeded", StepsTotal: uint32(len(p.Spec.Steps)), TriggeredBy: "push to main", //nolint:gosec // A handful of seeded steps.
	}
	if shift > 0 {
		run.RunName = fmt.Sprintf("%s-%dh", p.Status.LastExecutionID, int(shift.Hours()))
	}
	for i := range p.Status.StepStatuses {
		step := &p.Status.StepStatuses[i]
		started, finished := step.StartedAt.Add(-shift).UnixMilli(), step.CompletedAt.Add(-shift).UnixMilli()
		facts := journal.PipelineRunStepFacts{
			Name: step.Name, Phase: "Succeeded", StartedAt: started, FinishedAt: finished, DurationMs: finished - started,
			Attempts: 1, Image: stepImage(p, step.Name),
		}
		last := i == len(p.Status.StepStatuses)-1
		if failed && last {
			facts.Phase, facts.Message, run.Outcome = "Failed", "exit code 1", "failed"
		} else {
			run.StepsSucceeded++
		}
		run.Steps = append(run.Steps, facts)
		if run.StartedAtUnixMs == 0 || started < run.StartedAtUnixMs {
			run.StartedAtUnixMs = started
		}
		run.FinishedAtUnixMs = max(run.FinishedAtUnixMs, finished)
	}
	run.DurationMs = run.FinishedAtUnixMs - run.StartedAtUnixMs
	return run
}

// writeStepLog answers for a pipeline step's pod with the log of a finished step.
func writeStepLog(w io.Writer, podName string) error {
	_, rest, _ := strings.Cut(podName, stepPodMarker)
	step := rest[:max(strings.LastIndex(rest, "-"), 0)]
	lines := []string{"Starting step " + step, "Source checked out"}
	switch {
	case strings.Contains(step, "test"), strings.Contains(step, "suite"):
		lines = append(lines, "ok  	./internal/orders	3.114s", "ok  	./internal/payments	5.902s", "148 tests passed")
	case strings.Contains(step, "scan"), strings.Contains(step, "check"):
		lines = append(lines, "412 packages checked", "Nothing to report")
	case strings.Contains(step, "build"):
		lines = append(lines, "Compiled 214 packages", "Pushed the image")
	default:
		lines = append(lines, "Applied")
	}
	_, err := io.WriteString(w, strings.Join(append(lines, "Step "+step+" finished"), "\n")+"\n")
	if err != nil {
		return fmt.Errorf("write step log: %w", err)
	}
	return nil
}
