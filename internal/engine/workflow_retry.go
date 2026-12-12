package engine

import (
	"context"
	"errors"
	"fmt"
	"sort"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// PipelineRetryJobStatus captures the observed stop-check evidence for a single
// Kubernetes Job belonging to a pipeline.
type PipelineRetryJobStatus struct {
	Namespace  string
	Name       string
	StepName   string
	Terminal   bool
	Condition  string
	ActivePods int32
	Deleting   bool
}

// PipelineRetryStopStatus aggregates Kubernetes Job and Pod stop-check evidence
// shared between retry preview and retry execution validation.
type PipelineRetryStopStatus struct {
	ExecutionNamespace string
	Passed             bool
	AllJobsTerminal    bool
	ActivePodCount     int32
	AnyDeleting        bool
	EvidenceUncertain  bool
	OldJobSummary      string
	DeletionSummary    string
	BlockingReason     string
	Jobs               []PipelineRetryJobStatus
}

// ValidatePipelineJobsStopped prevents a retry from overlapping a Job whose
// watcher failed before the Kubernetes execution actually stopped.
func ValidatePipelineJobsStopped(ctx context.Context, kube kubernetes.Interface, namespace, pipelineName string) error {
	status := InspectPipelineJobsStopStatus(ctx, kube, namespace, pipelineName)
	if !status.Passed {
		return errors.New(status.BlockingReason)
	}
	return nil
}

// InspectPipelineJobsStopStatus inspects Kubernetes Jobs and Pods in the
// operator execution namespace for a pipeline and reports structured stop-check
// evidence. Missing clients, namespaces, or API read errors fail closed with
// EvidenceUncertain=true.
func InspectPipelineJobsStopStatus(
	ctx context.Context,
	kube kubernetes.Interface,
	namespace, pipelineName string,
) PipelineRetryStopStatus {
	status := PipelineRetryStopStatus{
		ExecutionNamespace: namespace,
	}
	if kube == nil || namespace == "" {
		status.EvidenceUncertain = true
		status.OldJobSummary = "Evidence unavailable"
		status.DeletionSummary = "Uncertain"
		status.BlockingReason = "retry requires a configured Kubernetes client and operator execution namespace to establish prior Job completion"
		return status
	}

	selector := StepPipelineLabelKey + "=" + pipelineName
	jobs, err := kube.BatchV1().Jobs(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: selector,
	})
	if err != nil {
		status.EvidenceUncertain = true
		status.OldJobSummary = "Evidence unavailable"
		status.DeletionSummary = "Uncertain"
		status.BlockingReason = fmt.Sprintf("cannot establish prior Job completion: %v", err)
		return status
	}

	pods, err := kube.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: selector,
	})
	if err != nil {
		status.EvidenceUncertain = true
		status.OldJobSummary = "Evidence unavailable"
		status.DeletionSummary = "Uncertain"
		status.BlockingReason = fmt.Sprintf("cannot establish prior Pod termination: %v", err)
		return status
	}

	podCountsByJob, orphanActive, orphanDeleting := summarizePipelinePods(pods.Items)
	items := sortedPipelineJobs(jobs.Items)

	status.AllJobsTerminal = true
	status.Jobs = make([]PipelineRetryJobStatus, 0, len(items))
	firstBlockingJob := aggregatePipelineJobs(&status, items, podCountsByJob)

	for _, remaining := range podCountsByJob {
		orphanActive += remaining.active
		orphanDeleting = orphanDeleting || remaining.deleting
	}
	status.ActivePodCount += orphanActive
	if orphanDeleting {
		status.AnyDeleting = true
	}

	populateStopSummaries(&status, firstBlockingJob, orphanActive, orphanDeleting)
	return status
}

func sortedPipelineJobs(src []batchv1.Job) []batchv1.Job {
	items := make([]batchv1.Job, len(src))
	copy(items, src)
	sort.Slice(items, func(i, j int) bool {
		if items[i].CreationTimestamp.Equal(&items[j].CreationTimestamp) {
			return items[i].Name < items[j].Name
		}
		return items[i].CreationTimestamp.Before(&items[j].CreationTimestamp)
	})
	return items
}

func aggregatePipelineJobs(
	status *PipelineRetryStopStatus,
	items []batchv1.Job,
	podCountsByJob map[string]jobPodCounts,
) *PipelineRetryJobStatus {
	var firstBlockingJob *PipelineRetryJobStatus
	for i := range items {
		job := &items[i]
		jobSummary := inspectSingleJob(job, podCountsByJob[job.Name])
		delete(podCountsByJob, job.Name)
		status.ActivePodCount += jobSummary.ActivePods
		if jobSummary.Deleting {
			status.AnyDeleting = true
		}
		if !jobSummary.Terminal {
			status.AllJobsTerminal = false
			if firstBlockingJob == nil {
				copied := jobSummary
				firstBlockingJob = &copied
			}
		}
		status.Jobs = append(status.Jobs, jobSummary)
	}
	return firstBlockingJob
}

type jobPodCounts struct {
	active   int32
	deleting bool
}

func summarizePipelinePods(pods []corev1.Pod) (byJob map[string]jobPodCounts, orphanActive int32, orphanDeleting bool) {
	byJob = make(map[string]jobPodCounts)

	for i := range pods {
		pod := &pods[i]
		deleting := !pod.DeletionTimestamp.IsZero()
		active := deleting || (pod.Status.Phase != corev1.PodSucceeded && pod.Status.Phase != corev1.PodFailed)
		if !active {
			continue
		}
		jobName := pod.Labels["job-name"]
		if jobName == "" {
			orphanActive++
			if deleting {
				orphanDeleting = true
			}
			continue
		}
		counts := byJob[jobName]
		counts.active++
		counts.deleting = counts.deleting || deleting
		byJob[jobName] = counts
	}
	return byJob, orphanActive, orphanDeleting
}

func inspectSingleJob(job *batchv1.Job, podCounts jobPodCounts) PipelineRetryJobStatus {
	var terminating int32
	if job.Status.Terminating != nil && *job.Status.Terminating > 0 {
		terminating = *job.Status.Terminating
	}
	jobReportedActive := job.Status.Active + terminating
	effectiveActive := max(jobReportedActive, podCounts.active)
	deleting := !job.DeletionTimestamp.IsZero() || terminating > 0 || podCounts.deleting
	terminal := pipelineRetryJobTerminal(job) && podCounts.active == 0 && !podCounts.deleting

	return PipelineRetryJobStatus{
		Namespace:  job.Namespace,
		Name:       job.Name,
		StepName:   job.Labels[StepNameLabelKey],
		Terminal:   terminal,
		Condition:  describeJobCondition(job, effectiveActive, deleting, terminal),
		ActivePods: effectiveActive,
		Deleting:   deleting,
	}
}

func describeJobCondition(job *batchv1.Job, activePods int32, deleting, terminal bool) string {
	if deleting {
		return "Terminating"
	}
	if activePods > 0 {
		return "Active"
	}
	if terminal {
		for _, condition := range job.Status.Conditions {
			if condition.Status != corev1.ConditionTrue {
				continue
			}
			if condition.Type == batchv1.JobComplete {
				return "Complete"
			}
			if condition.Type == batchv1.JobFailed {
				return "Failed"
			}
		}
	}
	return "Nonterminal"
}

func populateStopSummaries(
	status *PipelineRetryStopStatus,
	firstBlockingJob *PipelineRetryJobStatus,
	orphanActive int32,
	orphanDeleting bool,
) {
	if status.AnyDeleting {
		status.DeletionSummary = "In progress"
	} else {
		status.DeletionSummary = "Complete"
	}

	if firstBlockingJob != nil {
		status.OldJobSummary = blockingJobSummary(firstBlockingJob)
		status.BlockingReason = fmt.Sprintf(
			"prior Job %s/%s is active, nonterminal or terminating; retry requires all prior Jobs to have stopped",
			firstBlockingJob.Namespace,
			firstBlockingJob.Name,
		)
		return
	}

	if orphanActive > 0 || orphanDeleting {
		status.OldJobSummary = "Active Pod detected"
		status.BlockingReason = fmt.Sprintf(
			"prior execution still has %d active or terminating Pod(s) in namespace %s; retry requires all prior executions to have stopped",
			orphanActive,
			status.ExecutionNamespace,
		)
		return
	}

	status.Passed = true
	if len(status.Jobs) == 0 {
		status.OldJobSummary = "No prior Jobs"
	} else {
		status.OldJobSummary = "Terminal confirmed"
	}
}

func blockingJobSummary(job *PipelineRetryJobStatus) string {
	switch job.Condition {
	case "Terminating":
		return "Terminating"
	case "Active":
		return "Active Job detected"
	default:
		return "Nonterminal Job"
	}
}

func pipelineRetryJobTerminal(job *batchv1.Job) bool {
	if job.Status.Active != 0 || !job.DeletionTimestamp.IsZero() {
		return false
	}
	if job.Status.Terminating != nil && *job.Status.Terminating != 0 {
		return false
	}
	for _, condition := range job.Status.Conditions {
		if (condition.Type == batchv1.JobComplete || condition.Type == batchv1.JobFailed) && condition.Status == corev1.ConditionTrue {
			return true
		}
	}
	return false
}
