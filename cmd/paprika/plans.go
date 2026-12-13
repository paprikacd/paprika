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

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func newPlansCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "plans",
		Aliases: []string{"plan", "train", "trains"},
		Short:   "Review and manage pinned multi-application release-train version sets (planning only)",
	}
	cmd.AddCommand(
		listPlansCmd(ctx, clientFn, nsFn, output),
		getPlanCmd(ctx, clientFn, nsFn, output),
		reviewPlanCmd(ctx, clientFn, nsFn, output),
		savePlanCmd(ctx, clientFn, nsFn, output),
	)
	return cmd
}

func listPlansCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List saved multi-application version-set plans",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.ListReleaseTrainPlans(ctx, connect.NewRequest(&paprikav1.ListReleaseTrainPlansRequest{
				Namespace: nsFn(),
				Project:   project,
			}))
			if err != nil {
				return fmt.Errorf("list release train plans: %w", friendlyError(err))
			}
			return writeReleaseTrainPlanList(cmd.OutOrStdout(), *output, res.Msg)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Filter plans to one Paprika project")
	return cmd
}

func getPlanCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "get NAME",
		Short: "Inspect a saved release-train plan with live pin drift and constituent blockers",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.GetReleaseTrainPlan(ctx, connect.NewRequest(&paprikav1.GetReleaseTrainPlanRequest{
				Namespace: nsFn(),
				Name:      args[0],
				Project:   project,
			}))
			if err != nil {
				return fmt.Errorf("get release train plan %s: %w", args[0], friendlyError(err))
			}
			return writeReleaseTrainPlanDetail(cmd.OutOrStdout(), *output, res.Msg.Plan, "")
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Paprika project owning the plan")
	return cmd
}

func reviewPlanCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project, description string
	var apps, compat []string
	cmd := &cobra.Command{
		Use:   "review NAME",
		Short: "Preview a draft multi-application version set without saving",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ns := nsFn()
			members, err := parsePlanMemberArgs(apps, ns)
			if err != nil {
				return err
			}
			assumptions, err := parsePlanCompatArgs(compat, ns)
			if err != nil {
				return err
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.ReviewReleaseTrainPlan(ctx, connect.NewRequest(&paprikav1.ReviewReleaseTrainPlanRequest{
				Namespace:                ns,
				Name:                     args[0],
				Project:                  project,
				Description:              description,
				Members:                  members,
				CompatibilityAssumptions: assumptions,
			}))
			if err != nil {
				return fmt.Errorf("review release train plan %s: %w", args[0], friendlyError(err))
			}
			return writeReleaseTrainPlanDetail(cmd.OutOrStdout(), *output, res.Msg.Plan, "Draft review (not saved)")
		},
	}
	cmd.Flags().StringVar(&project, "project", "default", "Paprika project scope for the version set")
	cmd.Flags().StringVar(&description, "description", "", "Optional review summary")
	cmd.Flags().StringSliceVar(&apps, "apps", nil, "Member applications (name or namespace/name, comma-separated or repeatable)")
	cmd.Flags().StringSliceVar(&compat, "compat", nil, "Declared compatibility assumptions in form from:to=compatible|incompatible|unknown[:note]")
	return cmd
}

func savePlanCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project, description string
	var apps, compat []string
	var expectedRevision uint32
	cmd := &cobra.Command{
		Use:   "save NAME",
		Short: "Save or refresh a pinned project-scoped release-train plan revision (planning only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ns := nsFn()
			members, err := parsePlanMemberArgs(apps, ns)
			if err != nil {
				return err
			}
			assumptions, err := parsePlanCompatArgs(compat, ns)
			if err != nil {
				return err
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.SaveReleaseTrainPlan(ctx, connect.NewRequest(&paprikav1.SaveReleaseTrainPlanRequest{
				Namespace:                ns,
				Name:                     args[0],
				Project:                  project,
				Description:              description,
				Members:                  members,
				CompatibilityAssumptions: assumptions,
				ExpectedRevision:         expectedRevision,
			}))
			if err != nil {
				return fmt.Errorf("save release train plan %s: %w", args[0], friendlyError(err))
			}
			note := fmt.Sprintf("Saved revision %02d", res.Msg.Plan.GetRevision())
			if res.Msg.UnchangedNoop {
				note = fmt.Sprintf("Unchanged — still at revision %02d", res.Msg.Plan.GetRevision())
			}
			return writeReleaseTrainPlanDetail(cmd.OutOrStdout(), *output, res.Msg.Plan, note)
		},
	}
	cmd.Flags().StringVar(&project, "project", "default", "Paprika project scope for the version set")
	cmd.Flags().StringVar(&description, "description", "", "Optional review summary")
	cmd.Flags().StringSliceVar(&apps, "apps", nil, "Member applications (name or namespace/name, comma-separated or repeatable)")
	cmd.Flags().StringSliceVar(&compat, "compat", nil, "Declared compatibility assumptions in form from:to=compatible|incompatible|unknown[:note]")
	cmd.Flags().Uint32Var(&expectedRevision, "expected-revision", 0, "Expected current revision (0 to create, current revision to refresh)")
	return cmd
}

func parsePlanMemberArgs(raw []string, defaultNS string) ([]*paprikav1.FleetObjectKey, error) {
	if len(raw) == 0 {
		return nil, errors.New("--apps is required with at least one member application")
	}
	out := make([]*paprikav1.FleetObjectKey, 0, len(raw))
	for _, entry := range raw {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		ns, name := defaultNS, trimmed
		if lhs, rhs, ok := strings.Cut(trimmed, "/"); ok {
			ns, name = strings.TrimSpace(lhs), strings.TrimSpace(rhs)
		}
		if name == "" {
			return nil, fmt.Errorf("invalid member application %q", entry)
		}
		out = append(out, &paprikav1.FleetObjectKey{Namespace: ns, Name: name})
	}
	if len(out) == 0 {
		return nil, errors.New("--apps must include at least one non-empty application name")
	}
	return out, nil
}

func parsePlanCompatArgs(raw []string, defaultNS string) ([]*paprikav1.ReleaseTrainCompatibilityInput, error) {
	out := make([]*paprikav1.ReleaseTrainCompatibilityInput, 0, len(raw))
	for _, entry := range raw {
		pair, rhs, ok := strings.Cut(strings.TrimSpace(entry), "=")
		if !ok {
			return nil, fmt.Errorf("invalid --compat %q: expected from:to=status[:note]", entry)
		}
		fromRaw, toRaw, pairOK := strings.Cut(pair, ":")
		if !pairOK {
			return nil, fmt.Errorf("invalid --compat %q: expected from:to=status[:note]", entry)
		}
		statusRaw, note, _ := strings.Cut(rhs, ":")
		status, valid := parseCompatStatusFlag(statusRaw)
		if !valid {
			return nil, fmt.Errorf("invalid compatibility status %q in %q (use compatible, incompatible, or unknown)", statusRaw, entry)
		}
		fromNS, fromName := splitNSName(fromRaw, defaultNS)
		toNS, toName := splitNSName(toRaw, defaultNS)
		out = append(out, &paprikav1.ReleaseTrainCompatibilityInput{
			FromNamespace: fromNS,
			FromName:      fromName,
			ToNamespace:   toNS,
			ToName:        toName,
			Status:        status,
			Note:          strings.TrimSpace(note),
		})
	}
	return out, nil
}

func splitNSName(raw, defaultNS string) (ns, name string) {
	trimmed := strings.TrimSpace(raw)
	if lhs, rhs, ok := strings.Cut(trimmed, "/"); ok {
		return strings.TrimSpace(lhs), strings.TrimSpace(rhs)
	}
	return defaultNS, trimmed
}

func parseCompatStatusFlag(raw string) (paprikav1.ReleaseTrainCompatibilityStatus, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "compatible":
		return paprikav1.ReleaseTrainCompatibilityStatus_RELEASE_TRAIN_COMPATIBILITY_STATUS_COMPATIBLE, true
	case "incompatible":
		return paprikav1.ReleaseTrainCompatibilityStatus_RELEASE_TRAIN_COMPATIBILITY_STATUS_INCOMPATIBLE, true
	case "unknown":
		return paprikav1.ReleaseTrainCompatibilityStatus_RELEASE_TRAIN_COMPATIBILITY_STATUS_UNKNOWN, true
	default:
		return paprikav1.ReleaseTrainCompatibilityStatus_RELEASE_TRAIN_COMPATIBILITY_STATUS_UNSPECIFIED, false
	}
}

func writeReleaseTrainPlanList(w io.Writer, format string, resp *paprikav1.ListReleaseTrainPlansResponse) error {
	if format == outputJSON || format == outputYAML {
		return writeProtoOutput(w, format, resp)
	}
	if len(resp.Plans) == 0 {
		return planPrintln(w, "No release-train plans found.")
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if err := planPrintln(tw, "PLAN\tNAMESPACE\tPROJECT\tREV\tREADY\tSTATE\tOWNER"); err != nil {
		return err
	}
	for _, p := range resp.Plans {
		if err := planPrintf(tw, "%s\t%s\t%s\t%02d\t%d/%d\t%s\t%s\n",
			p.Name, p.Namespace, p.Project, p.Revision, p.ReadyCount, p.MemberCount,
			p.PlanStateLabel, emptyOrValue(p.PrimaryOwnerLabel, "-")); err != nil {
			return err
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush release train plan list: %w", err)
	}
	return nil
}

func writeReleaseTrainPlanDetail(w io.Writer, format string, plan *paprikav1.ReleaseTrainPlanDetail, banner string) error {
	if format == outputJSON || format == outputYAML {
		return writeProtoOutput(w, format, plan)
	}
	if plan == nil {
		return planPrintln(w, "Plan not found.")
	}
	if err := writePlanHeader(w, plan, banner); err != nil {
		return err
	}
	if err := writePlanMembersTable(w, plan.Members); err != nil {
		return err
	}
	if err := writePlanBlockersSection(w, plan); err != nil {
		return err
	}
	if plan.PlanningOnlyNotice != "" {
		return planPrintf(w, "\nNote: %s\n", plan.PlanningOnlyNotice)
	}
	return nil
}

func writePlanMembersTable(w io.Writer, members []*paprikav1.ReleaseTrainEvaluatedMember) error {
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if err := planPrintln(tw, "MEMBER\tVERSION\tRELEASE\tREADINESS\tOWNER\tDRIFT"); err != nil {
		return err
	}
	for _, m := range members {
		driftStr := "pinned"
		if m.Stale {
			driftStr = fmt.Sprintf("stale (%d)", len(m.Drift))
		}
		if err := planPrintf(tw, "%s/%s\t%s\t%s\t%s\t%s\t%s\n",
			m.Pinned.GetNamespace(), m.Pinned.GetName(),
			emptyOrValue(m.Pinned.GetVersion(), "-"),
			emptyOrValue(m.Pinned.GetReleaseName(), "-"),
			emptyOrValue(m.ReadinessLabel, "-"),
			emptyOrValue(formatPlanMemberOwner(m.Pinned), "-"),
			driftStr); err != nil {
			return err
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush release train plan table: %w", err)
	}
	return nil
}

func writePlanHeader(w io.Writer, plan *paprikav1.ReleaseTrainPlanDetail, banner string) error {
	if banner != "" {
		if err := planPrintf(w, "%s\n", banner); err != nil {
			return err
		}
	}
	if err := planPrintf(w, "Release train plan: %s/%s (project: %s · rev %02d · %s)\n",
		plan.Namespace, plan.Name, plan.Project, plan.Revision, plan.PlanStateLabel); err != nil {
		return err
	}
	if plan.PrimaryOwnerLabel != "" || plan.TargetLabel != "" {
		return planPrintf(w, "Owner: %s  Target: %s\n\n",
			emptyOrValue(plan.PrimaryOwnerLabel, "-"), emptyOrValue(plan.TargetLabel, "-"))
	}
	return nil
}

func writePlanBlockersSection(w io.Writer, plan *paprikav1.ReleaseTrainPlanDetail) error {
	if len(plan.PlanBlockers) == 0 && len(plan.MembershipDrift) == 0 {
		return nil
	}
	if err := planPrintln(w, "\nBlockers & drift:"); err != nil {
		return err
	}
	for _, b := range plan.PlanBlockers {
		if err := planPrintf(w, "  - [%s] %s: %s\n", b.Code, b.Summary, b.Detail); err != nil {
			return err
		}
	}
	for _, d := range plan.MembershipDrift {
		if err := planPrintf(w, "  - [drift:%s] %s\n", d.Field, d.Detail); err != nil {
			return err
		}
	}
	return nil
}

func planPrintf(w io.Writer, format string, args ...any) error {
	if _, err := fmt.Fprintf(w, format, args...); err != nil {
		return fmt.Errorf("write plan output: %w", err)
	}
	return nil
}

func planPrintln(w io.Writer, line string) error {
	if _, err := fmt.Fprintln(w, line); err != nil {
		return fmt.Errorf("write plan output: %w", err)
	}
	return nil
}

func formatPlanMemberOwner(p *paprikav1.ReleaseTrainPinnedMember) string {
	if p == nil || p.OwnerName == "" {
		return "Standalone"
	}
	if p.OwnerController == "" {
		return p.OwnerName
	}
	return p.OwnerName + " · " + p.OwnerController
}
