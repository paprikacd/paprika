/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func retryPipelineCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var stepName string
	var yes bool
	var dryRun bool

	cmd := &cobra.Command{
		Use:   "retry NAME",
		Short: "Preview or execute a scoped pipeline step retry",
		Long: "Inspect which steps rerun, reset, or stay preserved and verify Kubernetes " +
			"Job/Pod stop checks before retrying a failed or skipped pipeline step. " +
			"Without --yes (or with --dry-run), prints the non-mutating preview only.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(stepName) == "" {
				return errors.New("--step is required")
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			return runPipelineRetry(ctx, client, cmd.OutOrStdout(), *output, nsFn(), args[0], stepName, yes && !dryRun)
		},
	}

	cmd.Flags().StringVar(&stepName, "step", "", "Name of the Failed or Skipped step to retry (required)")
	cmd.Flags().BoolVar(&yes, "yes", false, "Execute the retry bound to the previewed snapshot (without --yes, previews only)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Print the retry-impact preview without executing")
	return cmd
}

func runPipelineRetry(
	ctx context.Context,
	client v1connect.PaprikaServiceClient,
	w io.Writer,
	output, namespace, pipelineName, stepName string,
	execute bool,
) error {
	previewRes, err := client.GetPipelineRetryPreview(ctx, connect.NewRequest(&paprikav1.GetPipelineRetryPreviewRequest{
		PipelineNamespace: namespace,
		PipelineName:      pipelineName,
		StepName:          stepName,
	}))
	if err != nil {
		return fmt.Errorf("preview pipeline retry: %w", friendlyError(err))
	}
	preview := previewRes.Msg

	if !execute {
		return writePipelineRetryPreview(w, output, preview, true)
	}

	if !preview.Eligible {
		if output == outputTable {
			if writeErr := writePipelineRetryPreview(w, output, preview, false); writeErr != nil {
				return writeErr
			}
		}
		if len(preview.Blockers) > 0 {
			return fmt.Errorf("retry blocked: %s", preview.Blockers[0].Message)
		}
		return errors.New("retry blocked by pipeline preconditions")
	}

	uid := preview.PipelineUid
	obsGen := preview.ObservedGeneration
	rv := preview.ResourceVersion
	execID := preview.CurrentExecutionId

	res, err := client.RetryStep(ctx, connect.NewRequest(&paprikav1.RetryStepRequest{
		PipelineNamespace:          preview.PipelineNamespace,
		PipelineName:               preview.PipelineName,
		StepName:                   preview.SelectedStep,
		ExpectedPipelineUid:        &uid,
		ExpectedObservedGeneration: &obsGen,
		ExpectedResourceVersion:    &rv,
		ExpectedExecutionId:        &execID,
	}))
	if err != nil {
		return fmt.Errorf("retry step %q: %w", stepName, friendlyError(err))
	}
	return writePipelineRetryAccepted(w, output, preview, res.Msg)
}

func writePipelineRetryPreview(w io.Writer, output string, p *paprikav1.GetPipelineRetryPreviewResponse, previewOnly bool) error {
	switch output {
	case outputJSON, outputYAML:
		return writeProtoOutput(w, output, p)
	case outputTable:
		pr := &retryPreviewPrinter{w: w}
		pr.printPreview(p, previewOnly)
		return pr.err
	default:
		return fmt.Errorf("unknown output format %q", output)
	}
}

func writePipelineRetryAccepted(
	w io.Writer,
	output string,
	preview *paprikav1.GetPipelineRetryPreviewResponse,
	res *paprikav1.RetryStepResponse,
) error {
	switch output {
	case outputJSON, outputYAML:
		return writeProtoOutput(w, output, res)
	case outputTable:
		if _, err := fmt.Fprintf(w,
			"Retry accepted for %s/%s step %q (%d preserved · %d affected)\n",
			preview.PipelineNamespace, preview.PipelineName, preview.SelectedStep,
			preview.PreservedCount, preview.AffectedCount,
		); err != nil {
			return fmt.Errorf("write retry summary: %w", err)
		}
		if _, err := fmt.Fprintf(w, "New execution ID: %s\n", res.ExecutionId); err != nil {
			return fmt.Errorf("write execution id: %w", err)
		}
		return nil
	default:
		return fmt.Errorf("unknown output format %q", output)
	}
}

type retryPreviewPrinter struct {
	w   io.Writer
	err error
}

func (pr *retryPreviewPrinter) printf(format string, args ...any) {
	if pr.err != nil {
		return
	}
	_, pr.err = fmt.Fprintf(pr.w, format, args...)
}

func (pr *retryPreviewPrinter) printPreview(p *paprikav1.GetPipelineRetryPreviewResponse, previewOnly bool) {
	attempt := p.CurrentExecutionId
	if attempt == "" {
		attempt = "(none)"
	}
	statusLabel := "ELIGIBLE"
	if !p.Eligible {
		statusLabel = "BLOCKED"
	}

	pr.printf("Pipeline:          %s/%s (%s)\n", p.PipelineNamespace, p.PipelineName, p.PipelinePhase)
	pr.printf("Selected step:     %s (%s)\n", p.SelectedStep, emptyOrValue(p.SelectedStepPhase, "Pending"))
	pr.printf("Retry status:      %s (%d preserved · %d affected)\n", statusLabel, p.PreservedCount, p.AffectedCount)
	pr.printf("Current attempt:   %s (gen %d/%d, uid %s)\n", attempt, p.ObservedGeneration, p.Generation, emptyOrValue(p.PipelineUid, "-"))
	pr.printf("New execution ID:  %s\n", p.NextExecutionIdNote)

	if len(p.Blockers) > 0 {
		pr.printf("\nBlockers:\n")
		for _, b := range p.Blockers {
			pr.printf("  - [%s] %s\n", b.Code, b.Message)
		}
	}

	pr.printLedger(p.Steps)
	pr.printStopCheck(p.StopCheck)

	if p.ScopeNotice != "" {
		pr.printf("\nScope: %s\n", p.ScopeNotice)
	}
	if previewOnly && p.Eligible {
		pr.printf("\nPreview only — re-run with --yes to execute bound to this snapshot.\n")
	}
}

func (pr *retryPreviewPrinter) printLedger(steps []*paprikav1.PipelineRetryStepImpact) {
	if pr.err != nil || len(steps) == 0 {
		return
	}
	pr.printf("\nExecution Ledger (%d):\n", len(steps))
	tw := tabwriter.NewWriter(pr.w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "#\tSTEP\tCURRENT\tDISPOSITION\tBUDGET\tREASON"); err != nil {
		pr.err = err
		return
	}
	for i, step := range steps {
		marker := strconv.Itoa(i + 1)
		if step.Selected {
			marker = "*" + marker
		}
		budget := "preserved"
		if step.ResetsRetryBudget {
			budget = fmt.Sprintf("reset (%d retries)", step.ConfiguredRetries)
		}
		if _, err := fmt.Fprintf(
			tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
			marker, step.Name, emptyOrValue(step.CurrentPhase, "Pending"),
			dispositionLabel(step.Disposition), budget, step.Reason,
		); err != nil {
			pr.err = err
			return
		}
	}
	if err := tw.Flush(); err != nil {
		pr.err = err
	}
}

func (pr *retryPreviewPrinter) printStopCheck(sc *paprikav1.PipelineRetryStopCheck) {
	if pr.err != nil || sc == nil {
		return
	}
	pr.printf("\nStop-check:\n")
	pr.printf("  Old Job:      %s\n", sc.OldJobSummary)
	if sc.EvidenceUncertain {
		pr.printf("  Active Pods:  unknown (evidence unavailable)\n")
	} else {
		pr.printf("  Active Pods:  %d\n", sc.ActivePodCount)
	}
	pr.printf("  Deletion:     %s\n", sc.DeletionSummary)
	if len(sc.Jobs) > 0 {
		tw := tabwriter.NewWriter(pr.w, 0, 4, 2, ' ', 0)
		if _, err := fmt.Fprintln(tw, "  JOB\tSTEP\tSTATE\tACTIVE PODS\tDELETING"); err != nil {
			pr.err = err
			return
		}
		for _, job := range sc.Jobs {
			if _, err := fmt.Fprintf(
				tw, "  %s/%s\t%s\t%s\t%d\t%t\n",
				job.Namespace, job.Name, emptyOrValue(job.StepName, "-"),
				job.Condition, job.ActivePods, job.Deleting,
			); err != nil {
				pr.err = err
				return
			}
		}
		if err := tw.Flush(); err != nil {
			pr.err = err
		}
	}
}

func dispositionLabel(d paprikav1.PipelineRetryDisposition) string {
	switch d {
	case paprikav1.PipelineRetryDisposition_PIPELINE_RETRY_DISPOSITION_RERUN:
		return "Rerun"
	case paprikav1.PipelineRetryDisposition_PIPELINE_RETRY_DISPOSITION_RESET:
		return "Reset"
	case paprikav1.PipelineRetryDisposition_PIPELINE_RETRY_DISPOSITION_PRESERVED:
		return "Preserved"
	case paprikav1.PipelineRetryDisposition_PIPELINE_RETRY_DISPOSITION_UNSPECIFIED:
		return "Unspecified"
	}
	return "Unspecified"
}

func emptyOrValue(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
