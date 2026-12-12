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
	"strings"
	"text/tabwriter"
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func rollbackAppCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var restoreRelease string
	var yes bool
	var dryRun bool

	cmd := &cobra.Command{
		Use:   "rollback RELEASE_NAME",
		Short: "Preview or execute a snapshot-bound release rollback",
		Long: "Inspect the current release, controller-selected (or explicitly selected) " +
			"retained restore snapshot, Stage/Cluster target, and resource delta before rolling back. " +
			"Without --yes (or with --dry-run), prints the non-mutating rollback plan only.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			return runReleaseRollback(ctx, client, cmd.OutOrStdout(), *output, nsFn(), args[0], restoreRelease, yes && !dryRun)
		},
	}

	cmd.Flags().StringVar(&restoreRelease, "to-release", "", "Optional alternate eligible retained release to restore (defaults to controller selection)")
	cmd.Flags().BoolVar(&yes, "yes", false, "Execute the rollback bound to the previewed snapshot and target (without --yes, prints plan only)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Print the rollback plan without executing")
	return cmd
}

func runReleaseRollback(
	ctx context.Context,
	client v1connect.PaprikaServiceClient,
	w io.Writer,
	output, namespace, releaseName, restoreRelease string,
	execute bool,
) error {
	planRes, err := client.GetReleaseRollbackPlan(ctx, connect.NewRequest(&paprikav1.GetReleaseRollbackPlanRequest{
		Namespace:          namespace,
		Name:               releaseName,
		RestoreReleaseName: restoreRelease,
	}))
	if err != nil {
		return fmt.Errorf("preview rollback plan for %s: %w", releaseName, friendlyError(err))
	}
	plan := planRes.Msg

	if !execute {
		return writeRollbackPlan(w, output, plan, true)
	}
	if eligErr := ensureRollbackPlanEligible(w, output, plan); eligErr != nil {
		return eligErr
	}

	req := buildBoundRollbackRequest(plan)
	res, err := client.RollbackRelease(ctx, connect.NewRequest(req))
	if err != nil {
		return fmt.Errorf("rollback %s: %w", releaseName, friendlyError(err))
	}
	return writeRollbackAccepted(w, output, plan, res.Msg)
}

func ensureRollbackPlanEligible(w io.Writer, output string, plan *paprikav1.GetReleaseRollbackPlanResponse) error {
	if plan.Eligible && plan.CurrentRelease != nil && plan.RestoreSnapshot != nil && plan.Target != nil {
		return nil
	}
	if output == outputTable {
		if writeErr := writeRollbackPlan(w, output, plan, false); writeErr != nil {
			return writeErr
		}
	}
	if len(plan.Blockers) > 0 {
		return fmt.Errorf("rollback blocked: %s", plan.Blockers[0].Message)
	}
	return errors.New("rollback blocked by plan preconditions")
}

func buildBoundRollbackRequest(plan *paprikav1.GetReleaseRollbackPlanResponse) *paprikav1.RollbackReleaseRequest {
	curUID := plan.CurrentRelease.Uid
	restoreName := plan.RestoreSnapshot.Name
	restoreUID := plan.RestoreSnapshot.Uid
	snapName := plan.RestoreSnapshot.SnapshotName
	snapUID := plan.RestoreSnapshot.SnapshotUid
	snapHash := plan.RestoreSnapshot.SnapshotHash
	targetHash := plan.Target.TargetConfigHash
	planVersion := plan.PlanVersion

	return &paprikav1.RollbackReleaseRequest{
		Namespace:                 plan.CurrentRelease.Namespace,
		Name:                      plan.CurrentRelease.Name,
		ExpectedCurrentReleaseUid: &curUID,
		RestoreReleaseName:        &restoreName,
		ExpectedRestoreReleaseUid: &restoreUID,
		ExpectedSnapshotName:      &snapName,
		ExpectedSnapshotUid:       &snapUID,
		ExpectedSnapshotHash:      &snapHash,
		ExpectedTargetConfigHash:  &targetHash,
		ExpectedPlanVersion:       &planVersion,
	}
}

func writeRollbackPlan(w io.Writer, output string, plan *paprikav1.GetReleaseRollbackPlanResponse, previewOnly bool) error {
	switch output {
	case outputJSON, outputYAML:
		return writeProtoOutput(w, output, plan)
	case outputTable:
		pr := &rollbackPlanPrinter{w: w}
		pr.printPlan(plan, previewOnly)
		return pr.err
	default:
		return fmt.Errorf("unknown output format %q", output)
	}
}

func writeRollbackAccepted(
	w io.Writer,
	output string,
	plan *paprikav1.GetReleaseRollbackPlanResponse,
	res *paprikav1.RollbackReleaseResponse,
) error {
	switch output {
	case outputJSON, outputYAML:
		return writeProtoOutput(w, output, res)
	case outputTable:
		pr := &rollbackPlanPrinter{w: w}
		pr.printf("Rollback requested (plan %s)\n", emptyOrValue(res.PlanVersion, plan.PlanVersion))
		pr.printf("  Current release:   %s (uid %s)\n", emptyOrValue(res.CurrentReleaseName, plan.CurrentRelease.Name), emptyOrValue(res.CurrentReleaseUid, plan.CurrentRelease.Uid))
		pr.printf("  Restore snapshot:  %s / %s (uid %s, %s)\n",
			emptyOrValue(res.RestoreReleaseName, plan.RestoreSnapshot.Name),
			emptyOrValue(res.SnapshotName, plan.RestoreSnapshot.SnapshotName),
			emptyOrValue(res.RestoreReleaseUid, plan.RestoreSnapshot.Uid),
			abbreviateDigest(emptyOrValue(res.SnapshotHash, plan.RestoreSnapshot.SnapshotHash)),
		)
		return pr.err
	default:
		return fmt.Errorf("unknown output format %q", output)
	}
}

type rollbackPlanPrinter struct {
	w   io.Writer
	err error
}

func (pr *rollbackPlanPrinter) printf(format string, args ...any) {
	if pr.err != nil {
		return
	}
	_, pr.err = fmt.Fprintf(pr.w, format, args...)
}

func (pr *rollbackPlanPrinter) printPlan(p *paprikav1.GetReleaseRollbackPlanResponse, previewOnly bool) {
	statusLabel := "ELIGIBLE"
	if !p.Eligible {
		statusLabel = "BLOCKED"
	}
	pr.printf("Application:       %s\n", emptyOrValue(p.ApplicationName, "-"))
	pr.printf("Rollback plan:     %s (%s)\n", emptyOrValue(p.PlanVersion, "-"), statusLabel)
	if p.ObservedAtUnixMs > 0 {
		pr.printf("Observed at:       %s\n", time.UnixMilli(p.ObservedAtUnixMs).UTC().Format(time.RFC3339))
	}
	if p.Target != nil {
		pr.printf("Target:            %s / %s (ring %d, config %s)\n",
			emptyOrValue(p.Target.ClusterName, "in-cluster"),
			emptyOrValue(p.Target.StageName, "-"),
			p.Target.Ring,
			abbreviateDigest(p.Target.TargetConfigHash),
		)
	}
	if p.CurrentRelease != nil {
		pr.printf("Current release:   %s (%s, rev %s, uid %s)\n",
			p.CurrentRelease.Name,
			emptyOrValue(p.CurrentRelease.Phase, "Unknown"),
			emptyOrValue(p.CurrentRelease.Revision, "-"),
			emptyOrValue(p.CurrentRelease.Uid, "-"),
		)
	}
	pr.printRestoreIdentity(p)
	pr.printBlockers(p.Blockers)
	pr.printDelta(p.Changes)

	if p.ScopeNotice != "" {
		pr.printf("\nScope: %s\n", p.ScopeNotice)
	}
	if p.SyncBehaviorNotice != "" {
		pr.printf("Sync:  %s\n", p.SyncBehaviorNotice)
	}
	if previewOnly && p.Eligible {
		pr.printf("\nPreview only — re-run with --yes to execute bound to plan %s.\n", p.PlanVersion)
	}
}

func (pr *rollbackPlanPrinter) printRestoreIdentity(p *paprikav1.GetReleaseRollbackPlanResponse) {
	if p.RestoreSnapshot == nil {
		pr.printf("Restore snapshot:  (none available)\n")
		return
	}
	retained := "missing"
	if p.RestoreSnapshot.SnapshotRetained {
		retained = "retained"
	}
	pr.printf("Restore snapshot:  %s / %s (%s, %s, rev %s, uid %s, %s)\n",
		p.RestoreSnapshot.Name,
		emptyOrValue(p.RestoreSnapshot.SnapshotName, "-"),
		emptyOrValue(p.SelectionMode, "controller-selected"),
		retained,
		emptyOrValue(p.RestoreSnapshot.Revision, "-"),
		emptyOrValue(p.RestoreSnapshot.Uid, "-"),
		abbreviateDigest(p.RestoreSnapshot.SnapshotHash),
	)
}

func (pr *rollbackPlanPrinter) printBlockers(blockers []*paprikav1.RollbackPlanBlocker) {
	if len(blockers) == 0 {
		return
	}
	pr.printf("\nBlockers:\n")
	for _, b := range blockers {
		pr.printf("  - [%s] %s\n", b.Code, b.Message)
	}
}

func (pr *rollbackPlanPrinter) printDelta(changes []*paprikav1.RollbackResourceDelta) {
	if pr.err != nil || len(changes) == 0 {
		return
	}
	pr.printf("\nResource Change Ledger (%d):\n", len(changes))
	tw := tabwriter.NewWriter(pr.w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "KIND\tRESOURCE\tCHANGE\tCURRENT\tRESTORE\tSUMMARY"); err != nil {
		pr.err = err
		return
	}
	for _, ch := range changes {
		resName := ch.Name
		if ch.Namespace != "" {
			resName = ch.Namespace + "/" + ch.Name
		}
		if _, err := fmt.Fprintf(
			tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
			ch.Kind, resName, ch.ChangeKind,
			emptyOrValue(ch.BeforeSummary, "-"),
			emptyOrValue(ch.AfterSummary, "-"),
			ch.Summary,
		); err != nil {
			pr.err = err
			return
		}
	}
	if err := tw.Flush(); err != nil {
		pr.err = err
	}
}

func abbreviateDigest(digest string) string {
	trimmed := strings.TrimPrefix(digest, "sha256:")
	if len(trimmed) <= 12 {
		return emptyOrValue(digest, "-")
	}
	return "sha256:" + trimmed[:12]
}
