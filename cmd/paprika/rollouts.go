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

func newRolloutsCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rollouts",
		Short: "Inspect and control progressive rollouts and typed decision evidence",
	}
	cmd.AddCommand(
		listRolloutsCmd(ctx, clientFn, nsFn, output),
		getRolloutCmd(ctx, clientFn, nsFn, output),
		promoteRolloutCmd(ctx, clientFn, nsFn, output),
		holdRolloutCmd(ctx, clientFn, nsFn, output),
		resumeRolloutCmd(ctx, clientFn, nsFn, output),
		historyRolloutCmd(ctx, clientFn, nsFn, output),
		switchbackRolloutCmd(ctx, clientFn, nsFn, output),
		abortRolloutCmd(ctx, clientFn, nsFn, output),
		rolloutEvidenceCmd(ctx, clientFn, nsFn, output),
	)
	return cmd
}

func rolloutEvidenceCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var receiptID string

	cmd := &cobra.Command{
		Use:   "evidence NAME",
		Short: "Inspect typed rollout gate evidence and durable decision receipts (read-only)",
		Long: "Display typed rollout gate thresholds, observed values, sample/coverage\n" +
			"eligibility, freshness, decision authority, and retained decision receipts.\n\n" +
			"Recorded receipts are read-only explanations and never authorize a new action.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			ns := nsFn()
			if ns == "" {
				ns = "default"
			}
			resp, err := client.GetRolloutDecisionEvidence(ctx, connect.NewRequest(&paprikav1.GetRolloutDecisionEvidenceRequest{
				Namespace: ns,
				Name:      args[0],
				ReceiptId: receiptID,
			}))
			if err != nil {
				return fmt.Errorf("get rollout decision evidence: %w", friendlyError(err))
			}
			return renderRolloutEvidence(cmd.OutOrStdout(), *output, resp.Msg)
		},
	}

	cmd.Flags().StringVar(&receiptID, "receipt", "", "Inspect a specific retained decision receipt ID")
	return cmd
}

type rolloutEvidencePrinter struct {
	w   io.Writer
	err error
}

func (p *rolloutEvidencePrinter) linef(format string, args ...any) {
	if p.err != nil {
		return
	}
	if _, err := fmt.Fprintf(p.w, format, args...); err != nil {
		p.err = fmt.Errorf("write rollout evidence output: %w", err)
	}
}

func (p *rolloutEvidencePrinter) printReceiptHeader(rec *paprikav1.RolloutDecisionReceiptView) {
	if rec == nil {
		return
	}
	mode := "live evaluation (not yet persisted)"
	if rec.Persisted {
		mode = "recorded durable receipt " + rec.Id
	}
	p.linef("Receipt:\t%s\n", mode)
	p.linef("Release:\t%s (revision %s)\n", rec.ReleaseName, rec.ReleaseRevision)
	p.linef("Stage:\t%s\n", rec.Stage)
	p.linef("Policy:\t%s (%s)\n", rec.PolicyId, shortPolicyHash(rec.PolicyHash))
	p.linef("Decision:\t%s (%d passed, %d failed, %d ineligible, %d dry-run)\n",
		formatRolloutDecisionOutcome(rec.Outcome),
		rec.PassedChecks,
		rec.FailedChecks,
		rec.IneligibleChecks,
		rec.DryRunChecks,
	)
	p.linef("Authority:\t%s (actor=%s)\n", formatRolloutAuthority(rec.Authority), rec.Actor)
	if rec.DecidedAtUnixMs > 0 {
		p.linef("Decided:\t%s\n", time.UnixMilli(rec.DecidedAtUnixMs).UTC().Format(time.RFC3339))
	}
}

func (p *rolloutEvidencePrinter) printChecks(checks []*paprikav1.RolloutCheckEvidenceView) {
	if len(checks) == 0 || p.err != nil {
		return
	}
	tw := tabwriter.NewWriter(p.w, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "CHECK\tTHRESHOLD\tOBSERVED\tSAMPLES\tFRESHNESS\tAUTHORITY\tOUTCOME"); err != nil {
		p.err = fmt.Errorf("write check header: %w", err)
		return
	}
	for _, c := range checks {
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			c.Name,
			formatCheckThreshold(c),
			formatCheckObserved(c),
			formatCheckSamples(c),
			formatCheckFreshness(c),
			formatRolloutAuthority(c.Authority),
			formatRolloutCheckOutcome(c.Outcome),
		); err != nil {
			p.err = fmt.Errorf("write check row: %w", err)
			return
		}
	}
	if err := tw.Flush(); err != nil {
		p.err = fmt.Errorf("flush check table: %w", err)
	}
}

func renderRolloutEvidence(w io.Writer, format string, resp *paprikav1.GetRolloutDecisionEvidenceResponse) error {
	if format == outputJSON || format == outputYAML {
		return writeProtoOutput(w, format, resp)
	}
	if resp == nil {
		return nil
	}

	p := &rolloutEvidencePrinter{w: w}
	name := ""
	if resp.Rollout != nil {
		name = resp.Rollout.Namespace + "/" + resp.Rollout.Name
	}
	p.linef("Rollout:\t%s (%s, phase=%s)\n", name, resp.StrategyType, resp.RolloutPhase)
	p.printReceiptHeader(resp.CurrentReceipt)

	if resp.AdvanceAvailable {
		p.linef("Advance:\tAvailable (matches live release and policy)\n")
	} else if resp.AdvanceUnavailableReason != "" {
		p.linef("Advance:\t%s\n", resp.AdvanceUnavailableReason)
	}
	if resp.GovernanceNotice != "" {
		p.linef("Notice:\t%s\n", resp.GovernanceNotice)
	}
	p.linef("\n")

	if resp.CurrentReceipt != nil {
		p.printChecks(resp.CurrentReceipt.Checks)
	}
	if len(resp.Receipts) > 0 {
		p.linef("\nRetained receipts: %d (cap %d, evicted %d)\n", len(resp.Receipts), resp.RetentionLimit, resp.EvictedCount)
	}
	return p.err
}

func formatRolloutDecisionOutcome(v paprikav1.RolloutDecisionOutcome) string {
	switch v {
	case paprikav1.RolloutDecisionOutcome_ROLLOUT_DECISION_OUTCOME_ALLOWED:
		return "Allowed"
	case paprikav1.RolloutDecisionOutcome_ROLLOUT_DECISION_OUTCOME_BLOCKED:
		return "Blocked"
	case paprikav1.RolloutDecisionOutcome_ROLLOUT_DECISION_OUTCOME_ABORTED:
		return "Aborted"
	case paprikav1.RolloutDecisionOutcome_ROLLOUT_DECISION_OUTCOME_INCONCLUSIVE:
		return "Inconclusive"
	case paprikav1.RolloutDecisionOutcome_ROLLOUT_DECISION_OUTCOME_UNSPECIFIED:
		return "Unknown"
	default:
		return "Unknown"
	}
}

func formatRolloutCheckOutcome(v paprikav1.RolloutCheckOutcome) string {
	switch v {
	case paprikav1.RolloutCheckOutcome_ROLLOUT_CHECK_OUTCOME_PASS:
		return "Pass"
	case paprikav1.RolloutCheckOutcome_ROLLOUT_CHECK_OUTCOME_FAIL:
		return "Fail"
	case paprikav1.RolloutCheckOutcome_ROLLOUT_CHECK_OUTCOME_MISSING:
		return "Missing"
	case paprikav1.RolloutCheckOutcome_ROLLOUT_CHECK_OUTCOME_STALE:
		return "Stale"
	case paprikav1.RolloutCheckOutcome_ROLLOUT_CHECK_OUTCOME_PARTIAL:
		return "Partial"
	case paprikav1.RolloutCheckOutcome_ROLLOUT_CHECK_OUTCOME_ERROR:
		return "Error"
	case paprikav1.RolloutCheckOutcome_ROLLOUT_CHECK_OUTCOME_INCONCLUSIVE:
		return "Inconclusive"
	case paprikav1.RolloutCheckOutcome_ROLLOUT_CHECK_OUTCOME_UNSPECIFIED:
		return "Unknown"
	default:
		return "Unknown"
	}
}

func formatRolloutAuthority(v paprikav1.RolloutDecisionAuthority) string {
	switch v {
	case paprikav1.RolloutDecisionAuthority_ROLLOUT_DECISION_AUTHORITY_AUTOMATED_CHECK:
		return "automated_check"
	case paprikav1.RolloutDecisionAuthority_ROLLOUT_DECISION_AUTHORITY_HUMAN_APPROVAL:
		return "human_approval"
	case paprikav1.RolloutDecisionAuthority_ROLLOUT_DECISION_AUTHORITY_DRY_RUN:
		return "dry_run"
	case paprikav1.RolloutDecisionAuthority_ROLLOUT_DECISION_AUTHORITY_UNSPECIFIED:
		return "unknown"
	default:
		return "unknown"
	}
}

func formatCheckThreshold(c *paprikav1.RolloutCheckEvidenceView) string {
	if c.ThresholdValue != nil {
		op := c.ThresholdOperator
		if op == "" {
			op = "<="
		}
		return strings.TrimSpace(fmt.Sprintf("%s %s %s", op, formatFloatCompact(*c.ThresholdValue), c.Unit))
	}
	if c.ThresholdDisplay != "" {
		return c.ThresholdDisplay
	}
	return "-"
}

func formatCheckObserved(c *paprikav1.RolloutCheckEvidenceView) string {
	if c.ObservedValue == nil {
		return "-"
	}
	if c.Unit == "replicas" && c.ThresholdValue != nil {
		return fmt.Sprintf("%s / %s", formatFloatCompact(*c.ObservedValue), formatFloatCompact(*c.ThresholdValue))
	}
	return strings.TrimSpace(fmt.Sprintf("%s %s", formatFloatCompact(*c.ObservedValue), c.Unit))
}

func formatCheckSamples(c *paprikav1.RolloutCheckEvidenceView) string {
	if c.Samples <= 0 {
		return "-"
	}
	if c.Failures > 0 {
		return fmt.Sprintf("%d fail / %d", c.Failures, c.Samples)
	}
	return strconv.FormatInt(c.Samples, 10)
}

func formatCheckFreshness(c *paprikav1.RolloutCheckEvidenceView) string {
	if c.FreshnessSeconds == nil {
		return "-"
	}
	return fmt.Sprintf("%ds", *c.FreshnessSeconds)
}

func formatFloatCompact(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func shortPolicyHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}
