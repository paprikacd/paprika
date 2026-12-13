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
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func runbookAppCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "runbook",
		Short: "Inspect and update evidence-linked investigation runbook checklists",
	}
	cmd.AddCommand(
		listRunbookCmd(ctx, clientFn, nsFn, output),
		getRunbookCmd(ctx, clientFn, nsFn, output),
		createRunbookCmd(ctx, clientFn, nsFn, output),
		attachRunbookEvidenceCmd(ctx, clientFn, nsFn, output),
		attestRunbookStepCmd(ctx, clientFn, nsFn, output),
		diagnoseRunbookStepCmd(ctx, clientFn, nsFn, output),
	)
	return cmd
}

func listRunbookCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "list APP",
		Short: "List durable runbook checklists for an Application",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.ListRunbookChecklists(ctx, connect.NewRequest(&paprikav1.ListRunbookChecklistsRequest{
				Namespace:   nsFn(),
				Application: args[0],
				Project:     project,
			}))
			if err != nil {
				return fmt.Errorf("list runbook checklists for %s: %w", args[0], friendlyError(err))
			}
			return writeRunbookChecklistList(cmd.OutOrStdout(), *output, res.Msg)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Filter checklists to a project")
	return cmd
}

func getRunbookCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "get APP CHECKLIST_ID",
		Short: "Inspect one evidence-linked runbook checklist and staleness state",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.GetRunbookChecklist(ctx, connect.NewRequest(&paprikav1.GetRunbookChecklistRequest{
				Namespace:   nsFn(),
				Application: args[0],
				ChecklistId: args[1],
				Project:     project,
			}))
			if err != nil {
				return fmt.Errorf("get runbook checklist %s: %w", args[1], friendlyError(err))
			}
			return writeRunbookChecklistDetail(cmd.OutOrStdout(), *output, res.Msg.Checklist)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Owning project")
	return cmd
}

func createRunbookCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var title, findingID, owner, project string
	var steps []string
	cmd := &cobra.Command{
		Use:   "create APP",
		Short: "Create a versioned evidence-linked runbook checklist",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(title) == "" {
				return errors.New("--title is required")
			}
			if len(steps) == 0 {
				return errors.New("at least one --step is required")
			}
			pbSteps := make([]*paprikav1.RunbookChecklistStep, 0, len(steps))
			for i, st := range steps {
				pbSteps = append(pbSteps, &paprikav1.RunbookChecklistStep{
					StepId:            fmt.Sprintf("step-%02d", i+1),
					Order:             int32(i + 1),
					Title:             strings.TrimSpace(st),
					VerificationState: paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_PENDING,
					AttestationState:  paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_NOT_ATTESTED,
				})
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.SaveRunbookChecklist(ctx, connect.NewRequest(&paprikav1.SaveRunbookChecklistRequest{
				Namespace:        nsFn(),
				Application:      args[0],
				Project:          project,
				Title:            title,
				FindingId:        findingID,
				Owner:            owner,
				Steps:            pbSteps,
				ExpectedRevision: 0,
			}))
			if err != nil {
				return fmt.Errorf("create runbook checklist: %w", friendlyError(err))
			}
			return writeRunbookChecklistDetail(cmd.OutOrStdout(), *output, res.Msg.Checklist)
		},
	}
	cmd.Flags().StringVar(&title, "title", "", "Checklist title")
	cmd.Flags().StringVar(&findingID, "finding", "", "Optional investigator finding ID")
	cmd.Flags().StringVar(&owner, "owner", "", "Checklist owner")
	cmd.Flags().StringVar(&project, "project", "", "Project scope")
	cmd.Flags().StringArrayVar(&steps, "step", nil, "Ordered step title (repeatable)")
	return cmd
}

func attachRunbookEvidenceCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var stepID, source, window, revision, summary, detail string
	cmd := &cobra.Command{
		Use:   "attach APP CHECKLIST_ID",
		Short: "Attach immutable observed evidence to a checklist step",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(stepID) == "" || strings.TrimSpace(summary) == "" {
				return errors.New("--step-id and --summary are required")
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			got, err := client.GetRunbookChecklist(ctx, connect.NewRequest(&paprikav1.GetRunbookChecklistRequest{
				Namespace: nsFn(), Application: args[0], ChecklistId: args[1],
			}))
			if err != nil {
				return fmt.Errorf("load runbook checklist %s: %w", args[1], friendlyError(err))
			}
			chk := got.Msg.Checklist
			step := findProtoStepByID(chk.Steps, stepID)
			if step == nil {
				return fmt.Errorf("step %q not found in checklist %s", stepID, args[1])
			}
			step.Evidence = append(step.Evidence, &paprikav1.RunbookStepEvidence{
				Source:           emptyOrValue(source, args[0]),
				Window:           emptyOrValue(window, "current"),
				Revision:         emptyOrValue(revision, chk.LiveRevision),
				CapturedAtUnixMs: time.Now().UTC().UnixMilli(),
				Summary:          summary,
				Detail:           detail,
			})
			res, err := client.SaveRunbookChecklist(ctx, connect.NewRequest(&paprikav1.SaveRunbookChecklistRequest{
				Namespace:        chk.Namespace,
				Application:      chk.Application,
				Project:          chk.Project,
				ChecklistId:      chk.ChecklistId,
				Title:            chk.Title,
				FindingId:        chk.FindingId,
				FindingTitle:     chk.FindingTitle,
				Owner:            chk.Owner,
				Steps:            chk.Steps,
				ExpectedRevision: chk.Revision,
			}))
			if err != nil {
				return fmt.Errorf("attach evidence to %s: %w", args[1], friendlyError(err))
			}
			return writeRunbookChecklistDetail(cmd.OutOrStdout(), *output, res.Msg.Checklist)
		},
	}
	cmd.Flags().StringVar(&stepID, "step-id", "", "Target step ID (e.g. step-03)")
	cmd.Flags().StringVar(&source, "source", "", "Evidence source identifier")
	cmd.Flags().StringVar(&window, "window", "current", "Observed time window label")
	cmd.Flags().StringVar(&revision, "revision", "", "Observed revision (defaults to live Application revision)")
	cmd.Flags().StringVar(&summary, "summary", "", "Evidence summary")
	cmd.Flags().StringVar(&detail, "detail", "", "Optional evidence detail")
	return cmd
}

func attestRunbookStepCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var stepID, note string
	cmd := &cobra.Command{
		Use:   "attest APP CHECKLIST_ID",
		Short: "Record operator attestation for a step (distinct from observed proof)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(stepID) == "" {
				return errors.New("--step-id is required")
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			got, err := client.GetRunbookChecklist(ctx, connect.NewRequest(&paprikav1.GetRunbookChecklistRequest{
				Namespace: nsFn(), Application: args[0], ChecklistId: args[1],
			}))
			if err != nil {
				return fmt.Errorf("load runbook checklist %s: %w", args[1], friendlyError(err))
			}
			chk := got.Msg.Checklist
			step := findProtoStepByID(chk.Steps, stepID)
			if step == nil {
				return fmt.Errorf("step %q not found in checklist %s", stepID, args[1])
			}
			step.AttestationState = paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_ATTESTED
			step.AttestationNote = note
			res, err := client.SaveRunbookChecklist(ctx, connect.NewRequest(&paprikav1.SaveRunbookChecklistRequest{
				Namespace:        chk.Namespace,
				Application:      chk.Application,
				Project:          chk.Project,
				ChecklistId:      chk.ChecklistId,
				Title:            chk.Title,
				FindingId:        chk.FindingId,
				FindingTitle:     chk.FindingTitle,
				Owner:            chk.Owner,
				Steps:            chk.Steps,
				ExpectedRevision: chk.Revision,
			}))
			if err != nil {
				return fmt.Errorf("attest step %s: %w", stepID, friendlyError(err))
			}
			return writeRunbookChecklistDetail(cmd.OutOrStdout(), *output, res.Msg.Checklist)
		},
	}
	cmd.Flags().StringVar(&stepID, "step-id", "", "Target step ID")
	cmd.Flags().StringVar(&note, "note", "", "Operator attestation note")
	return cmd
}

func diagnoseRunbookStepCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var stepID, kind, resource string
	cmd := &cobra.Command{
		Use:   "diagnose APP CHECKLIST_ID",
		Short: "Run a bounded, read-only diagnostic read for a checklist step",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(stepID) == "" {
				return errors.New("--step-id is required")
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.RunChecklistDiagnosticRead(ctx, connect.NewRequest(&paprikav1.RunChecklistDiagnosticReadRequest{
				Namespace:         nsFn(),
				Application:       args[0],
				ChecklistId:       args[1],
				StepId:            stepID,
				ResourceKind:      kind,
				ResourceName:      resource,
				ResourceNamespace: nsFn(),
			}))
			if err != nil {
				return fmt.Errorf("diagnostic read for %s: %w", args[0], friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, res.Msg)
			}
			if err := planPrintf(cmd.OutOrStdout(), "Diagnostic read (%s / rev %s): %s\n",
				stepID, emptyOrValue(res.Msg.ObservedRevision, "-"), res.Msg.Summary); err != nil {
				return err
			}
			for _, ev := range res.Msg.CandidateEvidence {
				if err := planPrintf(cmd.OutOrStdout(), "  - [%s] %s\n", ev.Source, ev.Summary); err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&stepID, "step-id", "", "Step ID context")
	cmd.Flags().StringVar(&kind, "kind", "", "Optional target Kubernetes resource kind")
	cmd.Flags().StringVar(&resource, "resource", "", "Optional target Kubernetes resource name")
	return cmd
}

func findProtoStepByID(steps []*paprikav1.RunbookChecklistStep, id string) *paprikav1.RunbookChecklistStep {
	for _, s := range steps {
		if s != nil && s.StepId == id {
			return s
		}
	}
	return nil
}

func writeRunbookChecklistList(w io.Writer, format string, resp *paprikav1.ListRunbookChecklistsResponse) error {
	if format == outputJSON || format == outputYAML {
		return writeProtoOutput(w, format, resp)
	}
	if len(resp.Checklists) == 0 {
		return planPrintln(w, "No runbook checklists found.")
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if err := planPrintln(tw, "ID\tTITLE\tVER/REV\tVERIFIED\tBLOCKED\tATTESTED\tSTALE"); err != nil {
		return err
	}
	for _, c := range resp.Checklists {
		if err := planPrintf(tw, "%s\t%s\tv%d/r%d\t%d\t%d\t%d\t%d\n",
			c.ChecklistId, c.Title, c.DefinitionVersion, c.Revision,
			c.Counts.GetVerified(), c.Counts.GetBlocked(), c.Counts.GetAttested(), c.Counts.GetStaleEvidence()); err != nil {
			return err
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush runbook checklist list: %w", err)
	}
	return nil
}

func writeRunbookChecklistDetail(w io.Writer, format string, chk *paprikav1.RunbookChecklistDetail) error {
	if format == outputJSON || format == outputYAML {
		return writeProtoOutput(w, format, chk)
	}
	if chk == nil {
		return planPrintln(w, "Checklist not found.")
	}
	if err := planPrintf(w, "Runbook checklist: %s (%s · def v%d · rev %d)\n",
		chk.Title, chk.ChecklistId, chk.DefinitionVersion, chk.Revision); err != nil {
		return err
	}
	if chk.Counts != nil {
		if err := planPrintf(w, "Counts: %d verified · %d in progress · %d blocked · %d pending · %d attested · %d stale\n\n",
			chk.Counts.Verified, chk.Counts.InProgress, chk.Counts.Blocked, chk.Counts.Pending,
			chk.Counts.Attested, chk.Counts.StaleEvidence); err != nil {
			return err
		}
	}
	return writeRunbookStepsTable(w, chk.Steps)
}

func writeRunbookStepsTable(w io.Writer, steps []*paprikav1.RunbookChecklistStep) error {
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if err := planPrintln(tw, "#\tID\tSTEP\tVERIFICATION\tATTESTATION\tEVIDENCE"); err != nil {
		return err
	}
	for _, s := range steps {
		evLabel := strconv.Itoa(len(s.Evidence))
		if s.HasStaleEvidence {
			evLabel += " (stale)"
		}
		if err := planPrintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\n",
			s.Order, s.StepId, s.Title,
			formatRunbookVerificationCLI(s),
			formatRunbookAttestationCLI(s),
			evLabel); err != nil {
			return err
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush runbook steps table: %w", err)
	}
	return nil
}

func formatRunbookVerificationCLI(s *paprikav1.RunbookChecklistStep) string {
	switch s.VerificationState {
	case paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_VERIFIED:
		if s.VerificationTimeUnixMs > 0 {
			return "Verified at " + time.UnixMilli(s.VerificationTimeUnixMs).UTC().Format("15:04 UTC")
		}
		return "Verified"
	case paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_IN_PROGRESS:
		return "In progress"
	case paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_BLOCKED:
		if s.BlockedReason != "" {
			return "Blocked (" + s.BlockedReason + ")"
		}
		return "Blocked"
	case paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_FAILED:
		return "Failed"
	case paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_PENDING,
		paprikav1.RunbookStepVerificationState_RUNBOOK_STEP_VERIFICATION_STATE_UNSPECIFIED:
		return "Pending"
	default:
		return "Pending"
	}
}

func formatRunbookAttestationCLI(s *paprikav1.RunbookChecklistStep) string {
	switch s.AttestationState {
	case paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_ATTESTED:
		if s.AttestedBy != "" {
			return "Attested (" + s.AttestedBy + ")"
		}
		return "Attested"
	case paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_REJECTED:
		return "Rejected"
	case paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_NOT_ATTESTED,
		paprikav1.RunbookStepAttestationState_RUNBOOK_STEP_ATTESTATION_STATE_UNSPECIFIED:
		return "Not attested"
	default:
		return "Not attested"
	}
}
