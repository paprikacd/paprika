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
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func validatePipelineCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var filePath string
	var fromName string
	var printYAML bool

	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Validate a Pipeline-as-Code YAML manifest and preview DAG waves",
		Long: "Validate a Pipeline YAML file (or load an existing Pipeline CR via --from) " +
			"against the Paprika API server, printing schema diagnostics and topological DAG execution waves.",
		Example: `  paprika pipelines validate -f pipeline.yaml
  cat pipeline.yaml | paprika pipelines validate -f -
  paprika pipelines validate --from nightly-build -n ci --print-yaml`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rawYAML, err := readPipelineValidateInput(cmd.InOrStdin(), filePath, fromName)
			if err != nil {
				return err
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.ValidatePipelineYAML(ctx, connect.NewRequest(&paprikav1.ValidatePipelineYAMLRequest{
				Namespace:        nsFn(),
				Yaml:             rawYAML,
				LoadPipelineName: strings.TrimSpace(fromName),
			}))
			if err != nil {
				return fmt.Errorf("validate pipeline yaml: %w", friendlyError(err))
			}
			if err := writePipelineValidation(cmd.OutOrStdout(), *output, res.Msg, printYAML); err != nil {
				return err
			}
			if !res.Msg.Valid {
				return exitCodeError{code: 1}
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&filePath, "file", "f", "", "Pipeline YAML file to validate (use '-' for stdin)")
	cmd.Flags().StringVar(&fromName, "from", "", "Load and validate an existing Pipeline CR by name")
	cmd.Flags().BoolVar(&printYAML, "print-yaml", false, "Include canonical normalized YAML in table output")
	return cmd
}

func applyPipelineCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var filePath string
	var project string
	var yes bool
	var dryRun bool

	cmd := &cobra.Command{
		Use:   "apply",
		Short: "Preview diff or apply a Pipeline-as-Code YAML manifest",
		Long: "Validate a Pipeline YAML file and preview the unified diff against any existing " +
			"Pipeline CR. Without --yes (or with --dry-run), prints the dry-run plan without mutating Kubernetes.",
		Example: `  paprika pipelines apply -f pipeline.yaml
  paprika pipelines apply -f pipeline.yaml --project platform --yes`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(filePath) == "" {
				return errors.New("--file is required")
			}
			rawYAML, err := readYAMLSource(cmd.InOrStdin(), filePath)
			if err != nil {
				return err
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.ApplyPipelineYAML(ctx, connect.NewRequest(&paprikav1.ApplyPipelineYAMLRequest{
				Namespace: nsFn(),
				Project:   strings.TrimSpace(project),
				Yaml:      rawYAML,
				Confirm:   yes && !dryRun,
			}))
			if err != nil {
				return fmt.Errorf("apply pipeline yaml: %w", friendlyError(err))
			}
			if err := writePipelineApply(cmd.OutOrStdout(), *output, res.Msg); err != nil {
				return err
			}
			if res.Msg.Validation != nil && !res.Msg.Validation.Valid {
				return exitCodeError{code: 1}
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&filePath, "file", "f", "", "Pipeline YAML file to apply (use '-' for stdin)")
	cmd.Flags().StringVar(&project, "project", "", "Paprika project label to apply (defaults to YAML label or 'default')")
	cmd.Flags().BoolVar(&yes, "yes", false, "Apply the validated Pipeline CR to the cluster (without --yes, previews diff only)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview validation and diff without mutating Kubernetes")
	return cmd
}

func pipelineRunsCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var appName string
	var limit uint32

	cmd := &cobra.Command{
		Use:   "runs [NAME]",
		Short: "List durable historical pipeline runs",
		Long: "Inspect retained Pipeline execution runs from the Paprika execution journal, " +
			"optionally scoped to a single Pipeline name or Application.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			req := buildListPipelineRunsRequest(nsFn(), args, appName, limit)
			res, err := client.ListPipelineRuns(ctx, connect.NewRequest(req))
			if err != nil {
				return fmt.Errorf("list pipeline runs: %w", friendlyError(err))
			}
			return writePipelineRuns(cmd.OutOrStdout(), *output, res.Msg)
		},
	}

	cmd.Flags().StringVar(&appName, "app", "", "Filter pipeline runs by Application name")
	cmd.Flags().Uint32Var(&limit, "limit", 20, "Maximum number of pipeline runs to return")
	return cmd
}

func buildListPipelineRunsRequest(ns string, args []string, appName string, limit uint32) *paprikav1.ListPipelineRunsRequest {
	req := &paprikav1.ListPipelineRunsRequest{
		Namespace: stringPtr(ns),
		PageSize:  limit,
	}
	resolvedNS := emptyOrValue(ns, "default")
	if len(args) == 1 {
		req.Pipeline = &paprikav1.FleetObjectKey{Namespace: resolvedNS, Name: args[0]}
	}
	if strings.TrimSpace(appName) != "" {
		req.Application = &paprikav1.FleetObjectKey{Namespace: resolvedNS, Name: strings.TrimSpace(appName)}
	}
	return req
}

func readPipelineValidateInput(stdin io.Reader, filePath, fromName string) (string, error) {
	hasFile := strings.TrimSpace(filePath) != ""
	hasFrom := strings.TrimSpace(fromName) != ""
	if hasFile && hasFrom {
		return "", errors.New("specify either --file or --from, not both")
	}
	if !hasFile && !hasFrom {
		return "", errors.New("either --file or --from is required")
	}
	if hasFrom {
		return "", nil
	}
	return readYAMLSource(stdin, filePath)
}

func readYAMLSource(stdin io.Reader, path string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "-" {
		data, err := io.ReadAll(stdin)
		if err != nil {
			return "", fmt.Errorf("read stdin: %w", err)
		}
		return string(data), nil
	}
	//nolint:gosec // user-supplied CLI input file path
	data, err := os.ReadFile(trimmed)
	if err != nil {
		return "", fmt.Errorf("read file %q: %w", trimmed, err)
	}
	return string(data), nil
}

func writePipelineValidation(w io.Writer, output string, res *paprikav1.ValidatePipelineYAMLResponse, printYAML bool) error {
	switch output {
	case outputJSON, outputYAML:
		return writeProtoOutput(w, output, res)
	case outputTable:
		return renderPipelineValidationTable(w, res, printYAML)
	default:
		return fmt.Errorf("unknown output format %q", output)
	}
}

func renderPipelineValidationTable(w io.Writer, res *paprikav1.ValidatePipelineYAMLResponse, printYAML bool) error {
	p := &pipelineYAMLPrinter{w: w}
	status := "INVALID"
	if res.Valid {
		status = "VALID"
	}
	p.printf("Status:       %s\n", status)
	if res.PipelineName != "" || res.PipelineNamespace != "" {
		p.printf("Pipeline:     %s/%s\n", emptyOrValue(res.PipelineNamespace, "-"), emptyOrValue(res.PipelineName, "-"))
	}
	if res.MaxParallel > 0 {
		p.printf("Max parallel: %d\n", res.MaxParallel)
	}
	p.printIssues(res.Issues)
	p.printWaves(res.Waves)
	if printYAML && strings.TrimSpace(res.NormalizedYaml) != "" {
		p.printf("\nCanonical YAML:\n%s", res.NormalizedYaml)
		if !strings.HasSuffix(res.NormalizedYaml, "\n") {
			p.printf("\n")
		}
	}
	return p.err
}

func writePipelineApply(w io.Writer, output string, res *paprikav1.ApplyPipelineYAMLResponse) error {
	switch output {
	case outputJSON, outputYAML:
		return writeProtoOutput(w, output, res)
	case outputTable:
		return renderPipelineApplyTable(w, res)
	default:
		return fmt.Errorf("unknown output format %q", output)
	}
}

func renderPipelineApplyTable(w io.Writer, res *paprikav1.ApplyPipelineYAMLResponse) error {
	p := &pipelineYAMLPrinter{w: w}
	mode := "APPLIED"
	if res.DryRun {
		mode = "DRY-RUN"
	}
	p.printf("Mode:     %s\n", mode)
	p.printf("Action:   %s\n", emptyOrValue(res.Action, "unknown"))
	if res.Pipeline != nil {
		p.printf("Pipeline: %s/%s\n", res.Pipeline.Namespace, res.Pipeline.Name)
	}
	if res.Validation != nil {
		p.printIssues(res.Validation.Issues)
		p.printWaves(res.Validation.Waves)
	}
	if strings.TrimSpace(res.Diff) != "" {
		p.printf("\nDiff:\n%s\n", res.Diff)
	}
	if res.DryRun && res.Action != "invalid" && res.Action != "unchanged" {
		p.printf("\nDry-run only — re-run with --yes to apply.\n")
	}
	return p.err
}

func writePipelineRuns(w io.Writer, output string, res *paprikav1.ListPipelineRunsResponse) error {
	switch output {
	case outputJSON, outputYAML:
		return writeProtoOutput(w, output, res)
	case outputTable:
		if len(res.Runs) == 0 {
			if _, err := fmt.Fprintln(w, "No durable pipeline runs found."); err != nil {
				return fmt.Errorf("write output: %w", err)
			}
			return nil
		}
		return renderPipelineRunsTable(w, res.Runs)
	default:
		return fmt.Errorf("unknown output format %q", output)
	}
}

func renderPipelineRunsTable(w io.Writer, runs []*paprikav1.PipelineRunSummary) error {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "RUN #\tPIPELINE\tOUTCOME\tSTEPS\tDURATION\tTRIGGERED BY\tSTARTED"); err != nil {
		return fmt.Errorf("write header: %w", err)
	}
	for _, r := range runs {
		pipeLabel := "-"
		if r.Pipeline != nil {
			pipeLabel = r.Pipeline.Namespace + "/" + r.Pipeline.Name
		}
		started := "-"
		if r.StartedAtUnixMs > 0 {
			started = time.UnixMilli(r.StartedAtUnixMs).UTC().Format(time.RFC3339)
		}
		dur := "-"
		if r.DurationMs > 0 {
			dur = (time.Duration(r.DurationMs) * time.Millisecond).Round(time.Millisecond).String()
		}
		if _, err := fmt.Fprintf(
			tw, "#%d\t%s\t%s\t%d/%d\t%s\t%s\t%s\n",
			r.RunNumber,
			pipeLabel,
			formatPipelineRunOutcome(r.Outcome),
			r.StepsSucceeded,
			r.StepsTotal,
			dur,
			emptyOrValue(r.TriggeredBy, "-"),
			started,
		); err != nil {
			return fmt.Errorf("write row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush table: %w", err)
	}
	return nil
}

func formatPipelineRunOutcome(o paprikav1.PipelineRunOutcome) string {
	switch o {
	case paprikav1.PipelineRunOutcome_PIPELINE_RUN_OUTCOME_SUCCEEDED:
		return "Succeeded"
	case paprikav1.PipelineRunOutcome_PIPELINE_RUN_OUTCOME_FAILED:
		return "Failed"
	case paprikav1.PipelineRunOutcome_PIPELINE_RUN_OUTCOME_CANCELLED:
		return "Cancelled"
	case paprikav1.PipelineRunOutcome_PIPELINE_RUN_OUTCOME_UNSPECIFIED:
		return "Unknown"
	default:
		return "Unknown"
	}
}

type pipelineYAMLPrinter struct {
	w   io.Writer
	err error
}

func (p *pipelineYAMLPrinter) printf(format string, args ...any) {
	if p.err != nil {
		return
	}
	if _, err := fmt.Fprintf(p.w, format, args...); err != nil {
		p.err = fmt.Errorf("write pipeline output: %w", err)
	}
}

func (p *pipelineYAMLPrinter) printIssues(issues []*paprikav1.PipelineValidationIssue) {
	if p.err != nil || len(issues) == 0 {
		return
	}
	p.printf("\nDiagnostics (%d):\n", len(issues))
	tw := tabwriter.NewWriter(p.w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "SEVERITY\tFIELD\tMESSAGE"); err != nil {
		p.err = fmt.Errorf("write issues header: %w", err)
		return
	}
	for _, issue := range issues {
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\n", strings.ToUpper(issue.Severity), issue.Field, issue.Message); err != nil {
			p.err = fmt.Errorf("write issue row: %w", err)
			return
		}
	}
	if err := tw.Flush(); err != nil {
		p.err = fmt.Errorf("flush issues table: %w", err)
	}
}

func (p *pipelineYAMLPrinter) printWaves(waves []*paprikav1.PipelineExecutionWave) {
	if p.err != nil || len(waves) == 0 {
		return
	}
	p.printf("\nDAG Execution Waves (%d):\n", len(waves))
	for _, wave := range waves {
		p.printf("  Wave %d: %s\n", wave.WaveIndex, strings.Join(wave.StepNames, ", "))
	}
}
