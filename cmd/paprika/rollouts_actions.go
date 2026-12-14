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
	"strings"
	"text/tabwriter"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func listRolloutsCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List progressive rollouts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.ListRollouts(ctx, connect.NewRequest(&paprikav1.ListRolloutsRequest{
				Namespace: stringPtr(nsFn()),
				Project:   strings.TrimSpace(project),
			}))
			if err != nil {
				return fmt.Errorf("list rollouts: %w", friendlyError(err))
			}
			return writeRolloutsList(cmd.OutOrStdout(), *output, res.Msg)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Filter rollouts by Paprika project")
	return cmd
}

func promoteRolloutCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "promote NAME",
		Short: "Preview or promote a Canary or Blue-Green rollout",
		Long: "Inspect the live Rollout state and promote it to the next Canary step or cut " +
			"ActiveService over to the Blue-Green Preview revision. Without --yes, prints the preview only.",
		Example: `  paprika rollouts promote checkout-api -n payments
  paprika rollouts promote checkout-api -n payments --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			ns := emptyOrValue(nsFn(), "default")
			return runRolloutPromote(ctx, client, cmd.OutOrStdout(), *output, ns, args[0], yes)
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "Execute promotion (without --yes, previews only)")
	return cmd
}

func switchbackRolloutCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "switchback NAME",
		Short: "Preview or execute a fast Blue-Green switchback to the warm previous ReplicaSet",
		Long: "Verify that a Blue-Green Rollout still retains a warm PreviousActiveRS within " +
			"scaleDownDelaySeconds and flip ActiveService back to it immediately. " +
			"Without --yes, prints the switchback preview without mutating the cluster.",
		Example: `  paprika rollouts switchback checkout-api -n payments
  paprika rollouts switchback checkout-api -n payments --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			ns := emptyOrValue(nsFn(), "default")
			return runRolloutSwitchback(ctx, client, cmd.OutOrStdout(), *output, ns, args[0], yes)
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "Execute fast switchback (without --yes, previews only)")
	return cmd
}

func abortRolloutCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "abort NAME",
		Short: "Preview or abort an in-progress rollout",
		Long: "Inspect the live Rollout state and abort it, reverting traffic to the stable " +
			"revision. Without --yes, prints the preview only.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			ns := emptyOrValue(nsFn(), "default")
			return runRolloutAbort(ctx, client, cmd.OutOrStdout(), *output, ns, args[0], yes)
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "Execute rollout abort (without --yes, previews only)")
	return cmd
}

func runRolloutPromote(
	ctx context.Context,
	client v1connect.PaprikaServiceClient,
	w io.Writer,
	output, namespace, name string,
	execute bool,
) error {
	getRes, err := client.GetRollout(ctx, connect.NewRequest(&paprikav1.GetRolloutRequest{
		Namespace: namespace,
		Name:      name,
	}))
	if err != nil {
		return fmt.Errorf("get rollout %s/%s: %w", namespace, name, friendlyError(err))
	}
	ro := getRes.Msg.Rollout
	if !execute {
		return writeRolloutActionPreview(w, output, "promote", ro, "Preview only — re-run with --yes to promote.")
	}
	res, err := client.PromoteRollout(ctx, connect.NewRequest(&paprikav1.PromoteRolloutRequest{
		Namespace: namespace,
		Name:      name,
	}))
	if err != nil {
		return fmt.Errorf("promote rollout %s/%s: %w", namespace, name, friendlyError(err))
	}
	return writeRolloutOutcome(w, output, "Promoted", res.Msg.Rollout)
}

func runRolloutSwitchback(
	ctx context.Context,
	client v1connect.PaprikaServiceClient,
	w io.Writer,
	output, namespace, name string,
	execute bool,
) error {
	getRes, err := client.GetRollout(ctx, connect.NewRequest(&paprikav1.GetRolloutRequest{
		Namespace: namespace,
		Name:      name,
	}))
	if err != nil {
		return fmt.Errorf("get rollout %s/%s: %w", namespace, name, friendlyError(err))
	}
	ro := getRes.Msg.Rollout
	if guardErr := validateBlueGreenSwitchback(namespace, name, ro); guardErr != nil {
		return guardErr
	}
	if !execute {
		return writeRolloutSwitchbackPreview(w, output, ro)
	}
	res, err := client.AbortRollout(ctx, connect.NewRequest(&paprikav1.AbortRolloutRequest{
		Namespace: namespace,
		Name:      name,
	}))
	if err != nil {
		return fmt.Errorf("switchback rollout %s/%s: %w", namespace, name, friendlyError(err))
	}
	return writeRolloutOutcome(w, output, "Switchback triggered for", res.Msg.Rollout)
}

func runRolloutAbort(
	ctx context.Context,
	client v1connect.PaprikaServiceClient,
	w io.Writer,
	output, namespace, name string,
	execute bool,
) error {
	getRes, err := client.GetRollout(ctx, connect.NewRequest(&paprikav1.GetRolloutRequest{
		Namespace: namespace,
		Name:      name,
	}))
	if err != nil {
		return fmt.Errorf("get rollout %s/%s: %w", namespace, name, friendlyError(err))
	}
	ro := getRes.Msg.Rollout
	if !execute {
		return writeRolloutActionPreview(w, output, "abort", ro, "Preview only — re-run with --yes to abort.")
	}
	res, err := client.AbortRollout(ctx, connect.NewRequest(&paprikav1.AbortRolloutRequest{
		Namespace: namespace,
		Name:      name,
	}))
	if err != nil {
		return fmt.Errorf("abort rollout %s/%s: %w", namespace, name, friendlyError(err))
	}
	return writeRolloutOutcome(w, output, "Aborted", res.Msg.Rollout)
}

func validateBlueGreenSwitchback(namespace, name string, ro *paprikav1.Rollout) error {
	if ro == nil {
		return fmt.Errorf("rollout %s/%s not found", namespace, name)
	}
	if !strings.EqualFold(ro.StrategyType, "BlueGreen") {
		return fmt.Errorf(
			"rollout %s/%s uses strategy %q, not BlueGreen; use 'paprika rollouts abort' instead",
			namespace, name, emptyOrValue(ro.StrategyType, "Unknown"),
		)
	}
	if strings.TrimSpace(ro.PreviousActiveRs) == "" {
		return fmt.Errorf(
			"rollout %s/%s has no warm previous active ReplicaSet available for fast switchback (scaleDownDelaySeconds window may have elapsed)",
			namespace, name,
		)
	}
	return nil
}

func writeRolloutsList(w io.Writer, output string, res *paprikav1.ListRolloutsResponse) error {
	switch output {
	case outputJSON, outputYAML:
		return writeProtoOutput(w, output, res)
	case outputTable:
		tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
		if _, err := fmt.Fprintln(tw, "NAMESPACE\tNAME\tSTRATEGY\tPHASE\tTRAFFIC\tREADY\tWARM SWITCHBACK"); err != nil {
			return fmt.Errorf("write header: %w", err)
		}
		for _, ro := range res.Rollouts {
			if _, err := fmt.Fprintf(
				tw, "%s\t%s\t%s\t%s\t%s\t%d/%d\t%s\n",
				ro.Namespace,
				ro.Name,
				emptyOrValue(ro.StrategyType, "-"),
				emptyOrValue(ro.Phase, "-"),
				formatRolloutTraffic(ro),
				ro.StableReadyReplicas,
				ro.Replicas,
				emptyOrValue(ro.PreviousActiveRs, "-"),
			); err != nil {
				return fmt.Errorf("write row: %w", err)
			}
		}
		if err := tw.Flush(); err != nil {
			return fmt.Errorf("flush table: %w", err)
		}
		return nil
	default:
		return fmt.Errorf("unknown output format %q", output)
	}
}

func formatRolloutTraffic(ro *paprikav1.Rollout) string {
	if strings.EqualFold(ro.StrategyType, "BlueGreen") {
		return fmt.Sprintf("active=%s preview=%s", emptyOrValue(ro.ActiveService, "-"), emptyOrValue(ro.PreviewService, "-"))
	}
	return fmt.Sprintf("weight=%d%% step=%d", ro.CurrentWeight, ro.CurrentStep)
}

func writeRolloutSwitchbackPreview(w io.Writer, output string, ro *paprikav1.Rollout) error {
	switch output {
	case outputJSON, outputYAML:
		return writeProtoOutput(w, output, ro)
	case outputTable:
		p := &rolloutActionPrinter{w: w}
		p.printf("Rollout:            %s/%s (%s, phase=%s)\n", ro.Namespace, ro.Name, ro.StrategyType, ro.Phase)
		p.printf("Active Service:     %s\n", emptyOrValue(ro.ActiveService, "-"))
		p.printf("Current Stable RS:  %s\n", emptyOrValue(ro.StableRs, "-"))
		p.printf("Switchback Target:  %s (warm PreviousActiveRS)\n", ro.PreviousActiveRs)
		if ro.ScaleDownDelaySeconds > 0 {
			p.printf("Scale-Down Delay:   %ds\n", ro.ScaleDownDelaySeconds)
		}
		p.printf("\nPreview only — re-run with --yes to execute fast switchback.\n")
		return p.err
	default:
		return fmt.Errorf("unknown output format %q", output)
	}
}

func writeRolloutActionPreview(w io.Writer, output, action string, ro *paprikav1.Rollout, hint string) error {
	switch output {
	case outputJSON, outputYAML:
		return writeProtoOutput(w, output, ro)
	case outputTable:
		p := &rolloutActionPrinter{w: w}
		p.printf("Action:    %s\n", action)
		p.printf("Rollout:   %s/%s (%s, phase=%s)\n", ro.Namespace, ro.Name, ro.StrategyType, ro.Phase)
		p.printf("Traffic:   %s\n", formatRolloutTraffic(ro))
		p.printf("Replicas:  stable=%d/%d canary/preview=%d\n", ro.StableReadyReplicas, ro.Replicas, ro.CanaryReadyReplicas)
		if ro.StableRs != "" || ro.CanaryRs != "" {
			p.printf("Revisions: stable=%s candidate=%s\n", emptyOrValue(ro.StableRs, "-"), emptyOrValue(ro.CanaryRs, "-"))
		}
		p.printf("\n%s\n", hint)
		return p.err
	default:
		return fmt.Errorf("unknown output format %q", output)
	}
}

func writeRolloutOutcome(w io.Writer, output, verb string, ro *paprikav1.Rollout) error {
	switch output {
	case outputJSON, outputYAML:
		return writeProtoOutput(w, output, ro)
	case outputTable:
		if ro == nil {
			if _, err := fmt.Fprintf(w, "%s rollout.\n", verb); err != nil {
				return fmt.Errorf("write output: %w", err)
			}
			return nil
		}
		if _, err := fmt.Fprintf(
			w, "%s %s/%s (%s, phase=%s, %s)\n",
			verb, ro.Namespace, ro.Name, ro.StrategyType, ro.Phase, formatRolloutTraffic(ro),
		); err != nil {
			return fmt.Errorf("write output: %w", err)
		}
		return nil
	default:
		return fmt.Errorf("unknown output format %q", output)
	}
}

type rolloutActionPrinter struct {
	w   io.Writer
	err error
}

func (p *rolloutActionPrinter) printf(format string, args ...any) {
	if p.err != nil {
		return
	}
	if _, err := fmt.Fprintf(p.w, format, args...); err != nil {
		p.err = fmt.Errorf("write rollout output: %w", err)
	}
}
