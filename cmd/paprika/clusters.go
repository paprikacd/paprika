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
	"math"
	"strings"
	"text/tabwriter"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func newClustersCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "clusters",
		Aliases: []string{"cluster"},
		Short:   "Inspect fleet clusters and bounded capacity scenarios (read-only)",
	}
	cmd.AddCommand(
		clustersListCmd(ctx, clientFn, nsFn, output),
		clustersGetCmd(ctx, clientFn, nsFn, output),
		clustersCapacityCmd(ctx, clientFn, nsFn, output),
	)
	return cmd
}

type capacityFlags struct {
	resource    string
	statistic   string
	windowHours int64
	reserve     float64
	growth      float64
	horizon     float64
	adds        []float64
}

func clustersCapacityCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var flags capacityFlags
	cmd := &cobra.Command{
		Use:     "capacity [CLUSTER]",
		Aliases: []string{"cap", "scenarios"},
		Short:   "Compare historical aggregate saturation against bounded capacity scenarios (read-only)",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := buildCapacityScenariosRequest(cmd, args, nsFn(), &flags)
			if err != nil {
				return err
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.GetClusterCapacityScenarios(ctx, connect.NewRequest(req))
			if err != nil {
				return fmt.Errorf("get cluster capacity scenarios: %w", friendlyError(err))
			}
			return writeCapacityScenariosOutput(cmd.OutOrStdout(), *output, resp.Msg)
		},
	}

	cmd.Flags().StringVar(&flags.resource, "resource", "cpu", "Capacity dimension: cpu or memory")
	cmd.Flags().StringVar(&flags.statistic, "statistic", "p95", "Aggregate historical statistic: p95, p99, or p50")
	cmd.Flags().Int64Var(&flags.windowHours, "window-hours", 168, "Historical aggregate demand window in hours (default 168 = 7d)")
	cmd.Flags().Float64Var(&flags.reserve, "reserve", 20, "Reserve policy percentage subtracted from allocatable capacity")
	cmd.Flags().Float64Var(&flags.growth, "growth", 5, "Assumed linear weekly demand growth (vCPU/week or GiB/week)")
	cmd.Flags().Float64Var(&flags.horizon, "horizon", 8, "Comparison horizon in weeks")
	cmd.Flags().Float64SliceVar(&flags.adds, "add", nil, "Additional capacity scenario delta(s) in vCPU or GiB (repeatable)")
	return cmd
}

func buildCapacityScenariosRequest(
	cmd *cobra.Command,
	args []string,
	namespace string,
	flags *capacityFlags,
) (*paprikav1.GetClusterCapacityScenariosRequest, error) {
	resKind, err := parseCapacityResourceFlag(flags.resource)
	if err != nil {
		return nil, err
	}
	statKind, err := parseCapacityStatisticFlag(flags.statistic)
	if err != nil {
		return nil, err
	}
	req := &paprikav1.GetClusterCapacityScenariosRequest{
		Namespace:            namespace,
		Resource:             resKind,
		Statistic:            statKind,
		HistoryWindowSeconds: flags.windowHours * 3600,
	}
	if len(args) == 1 {
		req.Name = args[0]
	}
	if cmd.Flags().Changed("reserve") {
		r := flags.reserve
		req.ReservePercent = &r
	}
	if cmd.Flags().Changed("growth") {
		g := flags.growth
		req.AssumedGrowthPerWeek = &g
	}
	if cmd.Flags().Changed("horizon") {
		h := flags.horizon
		req.HorizonWeeks = &h
	}
	for _, delta := range flags.adds {
		if delta > 0 {
			req.Scenarios = append(req.Scenarios, &paprikav1.CapacityScenarioDeltaInput{
				AddedCapacity: delta,
			})
		}
	}
	return req, nil
}

func parseCapacityResourceFlag(raw string) (paprikav1.CapacityResourceKind, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "cpu", "vcpu":
		return paprikav1.CapacityResourceKind_CAPACITY_RESOURCE_KIND_CPU, nil
	case "memory", "mem", "ram", "gib":
		return paprikav1.CapacityResourceKind_CAPACITY_RESOURCE_KIND_MEMORY, nil
	default:
		return paprikav1.CapacityResourceKind_CAPACITY_RESOURCE_KIND_UNSPECIFIED,
			fmt.Errorf("invalid --resource %q: expected cpu or memory", raw)
	}
}

func parseCapacityStatisticFlag(raw string) (paprikav1.CapacityDemandStatistic, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "p95", "aggregate_p95":
		return paprikav1.CapacityDemandStatistic_CAPACITY_DEMAND_STATISTIC_AGGREGATE_P95, nil
	case "p99", "aggregate_p99":
		return paprikav1.CapacityDemandStatistic_CAPACITY_DEMAND_STATISTIC_AGGREGATE_P99, nil
	case "p50", "aggregate_p50":
		return paprikav1.CapacityDemandStatistic_CAPACITY_DEMAND_STATISTIC_AGGREGATE_P50, nil
	default:
		return paprikav1.CapacityDemandStatistic_CAPACITY_DEMAND_STATISTIC_UNSPECIFIED,
			fmt.Errorf("invalid --statistic %q: expected p95, p99, or p50", raw)
	}
}

func writeCapacityScenariosOutput(w io.Writer, output string, msg *paprikav1.GetClusterCapacityScenariosResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, msg)
	}
	unit := sanitizeTerminalDisplay(msg.GetUnitLabel(), 16)
	if unit == "" {
		unit = "vCPU"
	}
	if err := writeCapacityHeader(w, msg, unit); err != nil {
		return err
	}
	if err := writeCapacityScenarioTable(w, msg, unit); err != nil {
		return err
	}
	return writeCapacityNotices(w, msg)
}

func writeCapacityHeader(w io.Writer, msg *paprikav1.GetClusterCapacityScenariosResponse, unit string) error {
	live := msg.GetLive()
	hist := msg.GetHistory()
	lines := []string{
		fmt.Sprintf("Scope:       %s (%s)", sanitizeTerminalDisplay(msg.GetScopeLabel(), 120), unit),
		"Population:  " + sanitizeTerminalDisplay(hist.GetPopulation(), 120),
		fmt.Sprintf("Live:        allocatable=%s  requested=%s  used=%s",
			formatOptionalCapacity(live.GetAllocatable(), live.GetAllocatableAvailable(), unit),
			formatOptionalCapacity(live.GetRequested(), live.GetRequestedAvailable(), unit),
			formatOptionalCapacity(live.GetCurrentUsed(), live.GetCurrentUsedAvailable(), unit)),
		fmt.Sprintf("History:     %s · interval=%s · cadence=%ds · coverage=%.1f%% (%d/%d) · state=%s",
			capacityStatDisplay(hist.GetStatistic()),
			sanitizeTerminalDisplay(hist.GetHistoryIntervalLabel(), 32),
			hist.GetCadenceSeconds(),
			hist.GetCoveragePercent(),
			hist.GetValidSampleCount(),
			hist.GetExpectedSampleCount(),
			capacityHistoryStateDisplay(hist.GetState())),
		fmt.Sprintf("Assumptions: reserve=%.0f%% · growth=%s/week (linear) · horizon=%.0f weeks",
			msg.GetReservePercent(),
			formatCompactCapacity(msg.GetAssumedGrowthPerWeek(), unit),
			msg.GetHorizonWeeks()),
	}
	for _, line := range lines {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return fmt.Errorf("write capacity header: %w", err)
		}
	}
	if reason := hist.GetUnavailableReason(); reason != "" {
		if _, err := fmt.Fprintf(w, "History note: %s\n", sanitizeTerminalDisplay(reason, 240)); err != nil {
			return fmt.Errorf("write history note: %w", err)
		}
	}
	return nil
}

func writeCapacityScenarioTable(w io.Writer, msg *paprikav1.GetClusterCapacityScenariosResponse, unit string) error {
	if _, err := fmt.Fprintln(w); err != nil {
		return fmt.Errorf("write blank line: %w", err)
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "SCENARIO\tALLOCATABLE\tRESERVE\tUSABLE\tAGG DEMAND\tSCENARIO INTERSECTION"); err != nil {
		return fmt.Errorf("write scenario table header: %w", err)
	}
	for _, row := range msg.GetScenarios() {
		aggCell := "unavailable"
		if row.GetAggregateDemandValid() {
			aggCell = formatCompactCapacity(row.GetAggregateDemand(), unit)
		}
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%.0f%%\t%s\t%s\t%s\n",
			sanitizeTerminalDisplay(row.GetLabel(), 64),
			formatCompactCapacity(row.GetAllocatable(), unit),
			row.GetReservePercent(),
			formatCompactCapacity(row.GetUsableCapacity(), unit),
			aggCell,
			sanitizeTerminalDisplay(row.GetIntersectionLabel(), 96),
		); err != nil {
			return fmt.Errorf("write scenario row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush scenario table: %w", err)
	}
	return nil
}

func writeCapacityNotices(w io.Writer, msg *paprikav1.GetClusterCapacityScenariosResponse) error {
	notices := []string{
		msg.GetAssumptionNotice(),
		msg.GetSchedulabilityNotice(),
		msg.GetHpaNotice(),
	}
	for _, note := range notices {
		if strings.TrimSpace(note) == "" {
			continue
		}
		if _, err := fmt.Fprintf(w, "\nNote: %s", sanitizeTerminalDisplay(note, 260)); err != nil {
			return fmt.Errorf("write capacity notice: %w", err)
		}
	}
	if _, err := fmt.Fprintln(w); err != nil {
		return fmt.Errorf("write trailing newline: %w", err)
	}
	return nil
}

func formatOptionalCapacity(v float64, ok bool, unit string) string {
	if !ok {
		return "unavailable"
	}
	return formatCompactCapacity(v, unit)
}

func formatCompactCapacity(v float64, unit string) string {
	if math.Abs(v-math.Round(v)) < 0.005 {
		return fmt.Sprintf("%.0f %s", math.Round(v), unit)
	}
	return fmt.Sprintf("%.1f %s", v, unit)
}

func capacityStatDisplay(s paprikav1.CapacityDemandStatistic) string {
	switch s {
	case paprikav1.CapacityDemandStatistic_CAPACITY_DEMAND_STATISTIC_AGGREGATE_P99:
		return "aggregate p99"
	case paprikav1.CapacityDemandStatistic_CAPACITY_DEMAND_STATISTIC_AGGREGATE_P50:
		return "aggregate p50"
	case paprikav1.CapacityDemandStatistic_CAPACITY_DEMAND_STATISTIC_UNSPECIFIED,
		paprikav1.CapacityDemandStatistic_CAPACITY_DEMAND_STATISTIC_AGGREGATE_P95:
		return "aggregate p95"
	default:
		return "aggregate p95"
	}
}

func capacityHistoryStateDisplay(st paprikav1.CapacityHistoryState) string {
	switch st {
	case paprikav1.CapacityHistoryState_CAPACITY_HISTORY_STATE_SUFFICIENT:
		return "sufficient"
	case paprikav1.CapacityHistoryState_CAPACITY_HISTORY_STATE_INSUFFICIENT:
		return "insufficient"
	case paprikav1.CapacityHistoryState_CAPACITY_HISTORY_STATE_MISSING:
		return "missing"
	case paprikav1.CapacityHistoryState_CAPACITY_HISTORY_STATE_INCOMPATIBLE:
		return "incompatible"
	case paprikav1.CapacityHistoryState_CAPACITY_HISTORY_STATE_UNSPECIFIED:
		return "unknown"
	default:
		return "unknown"
	}
}
