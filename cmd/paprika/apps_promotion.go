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
	"text/tabwriter"
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func promotionAppCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "promotion",
		Short: "Inspect and act on application promotion candidates",
	}
	cmd.AddCommand(promotionInspectCmd(ctx, clientFn, nsFn, output))
	cmd.AddCommand(promotionApproveCmd(ctx, clientFn, nsFn, output))
	cmd.AddCommand(promotionRetryVerificationCmd(ctx, clientFn, nsFn, output))
	return cmd
}

func promotionInspectCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	return &cobra.Command{
		Use:   "inspect NAME",
		Short: "Inspect accepted deployment versus pending promotion candidate",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.GetApplicationPromotion(ctx, connect.NewRequest(&paprikav1.GetApplicationPromotionRequest{
				Namespace: nsFn(),
				Name:      args[0],
			}))
			if err != nil {
				return fmt.Errorf("inspect promotion for %s: %w", args[0], friendlyError(err))
			}
			return writePromotionReview(cmd.OutOrStdout(), *output, res.Msg)
		},
	}
}

func promotionApproveCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "approve NAME",
		Short: "Approve the reviewed promotion candidate bound to its UID and desired config",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			return runPromotionApprove(ctx, client, cmd.OutOrStdout(), *output, nsFn(), args[0], yes)
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "Record candidate approval bound to the reviewed UID and target config (without --yes, previews only)")
	return cmd
}

func promotionRetryVerificationCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "retry-verification NAME",
		Short: "Request a fresh candidate verification attempt (max 32 attempts per source release)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			return runPromotionRetryVerification(ctx, client, cmd.OutOrStdout(), *output, nsFn(), args[0], yes)
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "Request verification retry bound to the reviewed candidate (without --yes, previews only)")
	return cmd
}

func runPromotionApprove(
	ctx context.Context,
	client v1connect.PaprikaServiceClient,
	w io.Writer,
	output, namespace, appName string,
	yes bool,
) error {
	previewRes, err := client.GetApplicationPromotion(ctx, connect.NewRequest(&paprikav1.GetApplicationPromotionRequest{
		Namespace: namespace,
		Name:      appName,
	}))
	if err != nil {
		return fmt.Errorf("inspect promotion for %s: %w", appName, friendlyError(err))
	}
	p := previewRes.Msg
	if !yes {
		return writePromotionReview(w, output, p)
	}
	if !p.CanApprove || p.Candidate == nil {
		return fmt.Errorf("candidate approval blocked: %s", emptyOrValue(p.ApproveDisabledReason, "candidate is not awaiting approval"))
	}
	res, err := client.ApproveApplicationPromotion(ctx, connect.NewRequest(&paprikav1.ApproveApplicationPromotionRequest{
		Namespace:                p.Namespace,
		Name:                     p.Name,
		ExpectedApplicationUid:   p.ApplicationUid,
		ExpectedGeneration:       p.Generation,
		ExpectedSourceReleaseUid: p.Candidate.SourceReleaseUid,
		ExpectedTargetConfigHash: p.DesiredTargetConfigHash,
	}))
	if err != nil {
		return fmt.Errorf("approve promotion candidate for %s: %w", appName, friendlyError(err))
	}
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, res.Msg)
	}
	if _, writeErr := fmt.Fprintf(w, "Approved candidate %s (uid %s, config %s) for %s/%s\n",
		res.Msg.SourceReleaseName, res.Msg.SourceReleaseUid, abbreviateDigest(res.Msg.TargetConfigHash),
		res.Msg.ApplicationNamespace, res.Msg.ApplicationName); writeErr != nil {
		return fmt.Errorf("writing promotion approval output: %w", writeErr)
	}
	return nil
}

func runPromotionRetryVerification(
	ctx context.Context,
	client v1connect.PaprikaServiceClient,
	w io.Writer,
	output, namespace, appName string,
	yes bool,
) error {
	previewRes, err := client.GetApplicationPromotion(ctx, connect.NewRequest(&paprikav1.GetApplicationPromotionRequest{
		Namespace: namespace,
		Name:      appName,
	}))
	if err != nil {
		return fmt.Errorf("inspect promotion for %s: %w", appName, friendlyError(err))
	}
	p := previewRes.Msg
	if !yes {
		return writePromotionReview(w, output, p)
	}
	if !p.CanRetryVerification || p.Candidate == nil {
		return fmt.Errorf("verification retry blocked: %s", emptyOrValue(p.RetryDisabledReason, "candidate verification is not retryable"))
	}
	res, err := client.RetryApplicationPromotionVerification(ctx, connect.NewRequest(&paprikav1.RetryApplicationPromotionVerificationRequest{
		Namespace:                p.Namespace,
		Name:                     p.Name,
		ExpectedApplicationUid:   p.ApplicationUid,
		ExpectedGeneration:       p.Generation,
		ExpectedSourceReleaseUid: p.Candidate.SourceReleaseUid,
		ExpectedTargetConfigHash: p.DesiredTargetConfigHash,
	}))
	if err != nil {
		return fmt.Errorf("retry promotion verification for %s: %w", appName, friendlyError(err))
	}
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, res.Msg)
	}
	if _, writeErr := fmt.Fprintf(w, "Requested verification retry %s (%d/%d) for candidate %s (uid %s)\n",
		res.Msg.VerificationAttemptToken, res.Msg.AttemptsUsed, res.Msg.AttemptsLimit,
		res.Msg.SourceReleaseName, res.Msg.SourceReleaseUid); writeErr != nil {
		return fmt.Errorf("writing promotion retry output: %w", writeErr)
	}
	return nil
}

func writePromotionReview(w io.Writer, output string, p *paprikav1.GetApplicationPromotionResponse) error {
	switch output {
	case outputJSON, outputYAML:
		return writeProtoOutput(w, output, p)
	case outputTable:
		pr := &promotionPrinter{w: w}
		pr.print(p)
		return pr.err
	default:
		return errors.New("unknown output format")
	}
}

type promotionPrinter struct {
	w   io.Writer
	err error
}

func (pr *promotionPrinter) printf(format string, args ...any) {
	if pr.err != nil {
		return
	}
	_, pr.err = fmt.Fprintf(pr.w, format, args...)
}

func (pr *promotionPrinter) print(p *paprikav1.GetApplicationPromotionResponse) {
	pr.printf("Application:         %s/%s (uid %s, gen %d)\n", p.Namespace, p.Name, emptyOrValue(p.ApplicationUid, "-"), p.Generation)
	pr.printf("Promotion state:     %s\n", emptyOrValue(p.StateLabel, "Unknown"))
	if p.RouteLabel != "" {
		pr.printf("Route:               %s (target %s / %s)\n", p.RouteLabel, emptyOrValue(p.TargetCluster, "in-cluster"), emptyOrValue(p.TargetStage, "-"))
	}
	if p.EvidenceObservedAtUnixMs > 0 {
		pr.printf("Evidence observed:   %s\n", time.UnixMilli(p.EvidenceObservedAtUnixMs).UTC().Format(time.RFC3339))
	}
	if p.BlockedMessage != "" {
		pr.printf("Blocked reason:      [%s] %s\n", emptyOrValue(p.BlockedReason, "Blocked"), p.BlockedMessage)
	}
	pr.printAcceptedAndCandidate(p)
	pr.printChecks(p.Checks)
	if p.ProductionStatusNotice != "" {
		pr.printf("\nProduction: %s\n", p.ProductionStatusNotice)
	}
	if p.GovernanceNotice != "" {
		pr.printf("Governance: %s\n", p.GovernanceNotice)
	}
}

func (pr *promotionPrinter) printAcceptedAndCandidate(p *paprikav1.GetApplicationPromotionResponse) {
	if p.AcceptedDeployment != nil && p.AcceptedDeployment.Deployed {
		pr.printf("Accepted deployed:   %s / %s (uid %s, config %s)\n",
			emptyOrValue(p.AcceptedDeployment.Revision, "-"),
			emptyOrValue(p.AcceptedDeployment.ReleaseName, "-"),
			emptyOrValue(p.AcceptedDeployment.ReleaseUid, "-"),
			abbreviateDigest(p.AcceptedDeployment.ConfigHash),
		)
	} else {
		pr.printf("Accepted deployed:   (none)\n")
	}
	if p.Candidate == nil {
		pr.printf("Candidate:           (none pending)\n")
		return
	}
	pr.printf("Candidate:           %s / %s (uid %s, phase %s, attempts %d/%d)\n",
		emptyOrValue(p.Candidate.Revision, "-"),
		emptyOrValue(p.Candidate.SourceReleaseName, "-"),
		emptyOrValue(p.Candidate.SourceReleaseUid, "-"),
		emptyOrValue(p.Candidate.Phase, "-"),
		p.Candidate.AttemptsUsed,
		p.Candidate.AttemptsLimit,
	)
	pr.printf("Target config hash:  desired=%s verified=%s\n",
		abbreviateDigest(p.DesiredTargetConfigHash),
		abbreviateDigest(p.Candidate.VerificationConfigHash),
	)
}

func (pr *promotionPrinter) printChecks(checks []*paprikav1.PromotionCheckItem) {
	if pr.err != nil || len(checks) == 0 {
		return
	}
	pr.printf("\nVerification Summary:\n")
	tw := tabwriter.NewWriter(pr.w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "CHECK\tSCOPE\tSTATUS\tDETAIL"); err != nil {
		pr.err = err
		return
	}
	for _, ch := range checks {
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", ch.Label, ch.Scope, ch.Status, ch.Detail); err != nil {
			pr.err = err
			return
		}
	}
	if err := tw.Flush(); err != nil {
		pr.err = err
	}
}
