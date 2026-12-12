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

func driftAppCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var (
		cluster       string
		project       string
		search        string
		allNamespaces bool
		includeFields bool
		pageSize      uint32
	)

	cmd := &cobra.Command{
		Use:   "drift [NAME]",
		Short: "Inspect scoped or fleet-wide resource drift details (read-only)",
		Long: "Inspect normalized desired-vs-live field drift details.\n\n" +
			"Pass an application NAME to inspect per-resource field drift for one Application,\n" +
			"or omit NAME to review fleet-wide cluster drift, existing ignore-rule context, and\n" +
			"cross-fleet recurring differences.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			if len(args) == 1 {
				return runAppDriftInspect(ctx, client, cmd.OutOrStdout(), *output, nsFn(), args[0], includeFields, pageSize)
			}
			ns := nsFn()
			if allNamespaces {
				ns = ""
			}
			return runFleetDriftReview(ctx, client, cmd.OutOrStdout(), *output, &paprikav1.GetFleetDriftReviewRequest{
				Namespace:     ns,
				Cluster:       cluster,
				Project:       project,
				Search:        search,
				IncludeFields: includeFields,
				PageSize:      pageSize,
			})
		},
	}

	cmd.Flags().StringVar(&cluster, "cluster", "", "Filter fleet drift review by cluster name or namespace/name")
	cmd.Flags().StringVar(&project, "project", "", "Filter fleet drift review by project")
	cmd.Flags().StringVar(&search, "search", "", "Filter fleet drift review by application, resource, kind, or cluster")
	cmd.Flags().BoolVarP(&allNamespaces, "all-namespaces", "A", false, "Review drift across all authorized namespaces (fleet mode)")
	cmd.Flags().BoolVar(&includeFields, "include-fields", true, "Include normalized per-field desired vs live diffs")
	cmd.Flags().Uint32Var(&pageSize, "page-size", 100, "Maximum resources to return")
	return cmd
}

func runAppDriftInspect(
	ctx context.Context,
	client v1connect.PaprikaServiceClient,
	w io.Writer,
	output, namespace, appName string,
	includeFields bool,
	pageSize uint32,
) error {
	res, err := client.ListDriftDetails(ctx, connect.NewRequest(&paprikav1.ListDriftDetailsRequest{
		Namespace:     namespace,
		Application:   appName,
		IncludeFields: includeFields,
		PageSize:      pageSize,
	}))
	if err != nil {
		return fmt.Errorf("list drift details for %s: %w", appName, friendlyError(err))
	}
	return writeAppDriftDetails(w, output, namespace, appName, res.Msg)
}

func runFleetDriftReview(
	ctx context.Context,
	client v1connect.PaprikaServiceClient,
	w io.Writer,
	output string,
	req *paprikav1.GetFleetDriftReviewRequest,
) error {
	res, err := client.GetFleetDriftReview(ctx, connect.NewRequest(req))
	if err != nil {
		return fmt.Errorf("get fleet drift review: %w", friendlyError(err))
	}
	return writeFleetDriftReview(w, output, res.Msg)
}

func writeAppDriftDetails(w io.Writer, output, namespace, appName string, resp *paprikav1.ListDriftDetailsResponse) error {
	switch output {
	case outputJSON, outputYAML:
		return writeProtoOutput(w, output, resp)
	case outputTable:
		dp := &driftPrinter{w: w}
		dp.printApp(namespace, appName, resp)
		return dp.err
	default:
		return errors.New("unknown output format")
	}
}

func writeFleetDriftReview(w io.Writer, output string, resp *paprikav1.GetFleetDriftReviewResponse) error {
	switch output {
	case outputJSON, outputYAML:
		return writeProtoOutput(w, output, resp)
	case outputTable:
		dp := &driftPrinter{w: w}
		dp.printFleet(resp)
		return dp.err
	default:
		return errors.New("unknown output format")
	}
}

type driftPrinter struct {
	w   io.Writer
	err error
}

func (dp *driftPrinter) printf(format string, args ...any) {
	if dp.err != nil {
		return
	}
	if _, err := fmt.Fprintf(dp.w, format, args...); err != nil {
		dp.err = fmt.Errorf("writing drift output: %w", err)
	}
}

func (dp *driftPrinter) twPrintf(tw *tabwriter.Writer, format string, args ...any) {
	if dp.err != nil {
		return
	}
	if _, err := fmt.Fprintf(tw, format, args...); err != nil {
		dp.err = fmt.Errorf("writing drift table: %w", err)
	}
}

func (dp *driftPrinter) flushTabwriter(tw *tabwriter.Writer) {
	if dp.err != nil {
		return
	}
	if err := tw.Flush(); err != nil {
		dp.err = fmt.Errorf("flushing drift table: %w", err)
	}
}

func (dp *driftPrinter) printApp(namespace, appName string, resp *paprikav1.ListDriftDetailsResponse) {
	dp.printf("Application: %s/%s\n", namespace, appName)
	dp.printf("State:       %s\n", formatDriftDataState(resp.State))
	if resp.EvaluatedAtUnixMs > 0 {
		dp.printf("Evaluated:   %s\n", time.UnixMilli(resp.EvaluatedAtUnixMs).UTC().Format(time.RFC3339))
	}
	dp.printf("Summary:     %d drifted · %d missing · %d pruned\n", resp.DriftedCount, resp.MissingCount, resp.PrunedCount)
	if len(resp.Resources) == 0 {
		dp.printf("\nNo resource drift details available.\n")
		return
	}
	dp.printf("\nResources (%d):\n", len(resp.Resources))
	tw := tabwriter.NewWriter(dp.w, 0, 4, 2, ' ', 0)
	dp.twPrintf(tw, "KIND\tNAME\tNAMESPACE\tSYNC\tREASON\tFIELDS\tWRITER\n")
	for _, r := range resp.Resources {
		dp.twPrintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%s\n",
			r.Kind, r.Name, emptyOrValue(r.Namespace, "-"),
			formatFleetSyncLabel(r.Sync), formatDriftReasonLabel(r.Reason),
			r.ChangedFieldCount, emptyOrValue(r.LastAppliedBy, "-"))
	}
	dp.flushTabwriter(tw)
	for _, r := range resp.Resources {
		if len(r.Fields) == 0 {
			continue
		}
		dp.printf("\n  %s/%s (%s):\n", r.Kind, r.Name, formatGVK(r.Group, r.Version, r.Kind))
		for _, f := range r.Fields {
			tag := "actionable"
			if f.Ignored {
				tag = "ignored"
			}
			dp.printf("    [%s] %s: desired=%s live=%s\n", tag, f.Path, emptyOrValue(f.Desired, "<unset>"), emptyOrValue(f.Live, "<unset>"))
		}
	}
}

func (dp *driftPrinter) printFleet(resp *paprikav1.GetFleetDriftReviewResponse) {
	dp.printf("Fleet Drift Review (%s)\n", formatDriftDataState(resp.State))
	if resp.UnavailableReason != "" {
		dp.printf("Reason:      %s\n", resp.UnavailableReason)
	}
	if resp.EvaluatedAtUnixMs > 0 {
		dp.printf("Evaluated:   %s\n", time.UnixMilli(resp.EvaluatedAtUnixMs).UTC().Format(time.RFC3339))
	}
	dp.printf("Clusters:    %d total (%d aligned · %d drifted · %d unreachable)\n",
		resp.TotalClusters, resp.AlignedClusters, resp.DriftedClusters, resp.UnreachableClusters)
	dp.printf("Scanned:     %d applications", resp.TotalApplicationsScanned)
	if resp.Truncated {
		dp.printf(" (truncated)")
	}
	dp.printf("\n")

	dp.printFleetClusters(resp.Clusters)
	dp.printFleetResources(resp.Resources)
	dp.printFleetRecurrence(resp.RecurringDifferences, resp.RecurrenceNotice)
}

func (dp *driftPrinter) printFleetClusters(clusters []*paprikav1.FleetDriftClusterCell) {
	if len(clusters) == 0 {
		return
	}
	dp.printf("\nCluster Matrix:\n")
	tw := tabwriter.NewWriter(dp.w, 0, 4, 2, ' ', 0)
	dp.twPrintf(tw, "CLUSTER\tSTATUS\tAPPS\tDRIFTED\tUNREACHABLE\tNOTE\n")
	for _, c := range clusters {
		dp.twPrintf(tw, "%s\t%s\t%d\t%d\t%d\t%s\n",
			c.ClusterLabel, formatClusterDriftStatus(c.Status),
			c.TotalApplications, c.DriftedApplications, c.UnreachableApplications,
			emptyOrValue(c.StatusReason, "-"))
	}
	dp.flushTabwriter(tw)
}

func (dp *driftPrinter) printFleetResources(resources []*paprikav1.FleetDriftResourceEntry) {
	if len(resources) == 0 {
		return
	}
	dp.printf("\nResources (%d):\n", len(resources))
	tw := tabwriter.NewWriter(dp.w, 0, 4, 2, ' ', 0)
	dp.twPrintf(tw, "CLUSTER\tAPPLICATION\tRESOURCE\tSYNC\tACTIONABLE\tIGNORED\tEXCEPTIONS\tOWNER\n")
	for _, r := range resources {
		dp.twPrintf(tw, "%s\t%s/%s\t%s/%s\t%s\t%d\t%d\t%d\t%s\n",
			emptyOrValue(r.ClusterLabel, "-"),
			r.ApplicationNamespace, r.ApplicationName,
			r.Kind, r.ResourceName,
			formatFleetSyncLabel(r.SyncState),
			r.ActionableFieldCount, r.IgnoredFieldCount,
			len(r.ExistingIgnoreRules),
			emptyOrValue(r.OwnerLabel, emptyOrValue(r.Owner, "-")))
	}
	dp.flushTabwriter(tw)
}

func (dp *driftPrinter) printFleetRecurrence(groups []*paprikav1.FleetDriftRecurrenceGroup, notice string) {
	if len(groups) > 0 {
		dp.printf("\nRecurring Differences (current snapshot):\n")
		for _, g := range groups {
			dp.printf("  %dx %s %s: desired=%s live=%s (clusters: %s)\n",
				g.OccurrenceCount, g.Kind, g.FieldPath,
				emptyOrValue(g.Desired, "<unset>"), emptyOrValue(g.Live, "<unset>"),
				strings.Join(g.Clusters, ", "))
		}
	}
	if notice != "" {
		dp.printf("\nNote: %s\n", notice)
	}
}

func formatDriftDataState(s paprikav1.DataState) string {
	switch s {
	case paprikav1.DataState_DATA_STATE_OK:
		return "OK"
	case paprikav1.DataState_DATA_STATE_NOT_CONFIGURED:
		return "NotConfigured"
	case paprikav1.DataState_DATA_STATE_NOT_AVAILABLE:
		return "NotAvailable"
	case paprikav1.DataState_DATA_STATE_STALE:
		return "Stale"
	case paprikav1.DataState_DATA_STATE_ERROR:
		return "Error"
	case paprikav1.DataState_DATA_STATE_FORBIDDEN:
		return "Forbidden"
	case paprikav1.DataState_DATA_STATE_UNSPECIFIED:
		return "Unspecified"
	default:
		return "Unknown"
	}
}

func formatFleetSyncLabel(s paprikav1.FleetSyncState) string {
	switch s {
	case paprikav1.FleetSyncState_FLEET_SYNC_STATE_SYNCED:
		return "Synced"
	case paprikav1.FleetSyncState_FLEET_SYNC_STATE_OUT_OF_SYNC:
		return "OutOfSync"
	case paprikav1.FleetSyncState_FLEET_SYNC_STATE_UNKNOWN:
		return "Unknown"
	case paprikav1.FleetSyncState_FLEET_SYNC_STATE_UNSPECIFIED:
		return "Unspecified"
	default:
		return "Unknown"
	}
}

func formatDriftReasonLabel(r paprikav1.DriftReason) string {
	switch r {
	case paprikav1.DriftReason_DRIFT_REASON_FIELD_CHANGED:
		return "FieldChanged"
	case paprikav1.DriftReason_DRIFT_REASON_RESOURCE_MISSING:
		return "Missing"
	case paprikav1.DriftReason_DRIFT_REASON_RESOURCE_UNMANAGED:
		return "Unmanaged"
	case paprikav1.DriftReason_DRIFT_REASON_PRUNE_PENDING:
		return "PrunePending"
	case paprikav1.DriftReason_DRIFT_REASON_IGNORED:
		return "Ignored"
	case paprikav1.DriftReason_DRIFT_REASON_UNSPECIFIED:
		return "-"
	default:
		return "-"
	}
}

func formatClusterDriftStatus(s paprikav1.FleetDriftClusterStatus) string {
	switch s {
	case paprikav1.FleetDriftClusterStatus_FLEET_DRIFT_CLUSTER_STATUS_ALIGNED:
		return "Aligned"
	case paprikav1.FleetDriftClusterStatus_FLEET_DRIFT_CLUSTER_STATUS_DRIFTED:
		return "Drifted"
	case paprikav1.FleetDriftClusterStatus_FLEET_DRIFT_CLUSTER_STATUS_UNREACHABLE:
		return "Unreachable"
	case paprikav1.FleetDriftClusterStatus_FLEET_DRIFT_CLUSTER_STATUS_UNKNOWN:
		return "Unknown"
	case paprikav1.FleetDriftClusterStatus_FLEET_DRIFT_CLUSTER_STATUS_UNSPECIFIED:
		return "Unspecified"
	default:
		return "Unknown"
	}
}

func formatGVK(group, version, kind string) string {
	if group == "" {
		if version == "" {
			return kind
		}
		return version + "/" + kind
	}
	return group + "/" + version + "/" + kind
}
