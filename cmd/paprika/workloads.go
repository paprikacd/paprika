package main

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func newWorkloadsCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "workloads",
		Aliases: []string{"workload", "wl"},
		Short:   "Inspect and manage sandboxed compute workloads and dedicated workers",
	}
	cmd.AddCommand(
		listWorkloadsCmd(ctx, clientFn, nsFn, output),
		getWorkloadCmd(ctx, clientFn, nsFn, output),
		terminateWorkloadCmd(ctx, clientFn, nsFn, output),
		listComputeCmd(ctx, clientFn, nsFn, output),
	)
	return cmd
}

func listWorkloadsCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List sandboxed compute workloads",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.ListWorkloads(ctx, connect.NewRequest(&paprikav1.ListWorkloadsRequest{
				Namespace: nsFn(),
			}))
			if err != nil {
				return fmt.Errorf("list workloads: %w", friendlyError(err))
			}
			return writeWorkloadsList(cmd.OutOrStdout(), *output, resp.Msg)
		},
	}
}

func writeWorkloadsList(w io.Writer, output string, resp *paprikav1.ListWorkloadsResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, resp)
	}
	if output != outputTable {
		return fmt.Errorf("unknown output format %q", output)
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "NAMESPACE\tNAME\tPHASE\tADAPTER\tIMAGE\tCPU\tMEMORY"); err != nil {
		return fmt.Errorf("write workloads header: %w", err)
	}
	for _, wl := range resp.GetWorkloads() {
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			wl.GetNamespace(), wl.GetName(), wl.GetPhase(), wl.GetAdapter(),
			wl.GetImage(), wl.GetRequestedCpu(), wl.GetRequestedMemory()); err != nil {
			return fmt.Errorf("write workload row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush workloads table: %w", err)
	}
	return nil
}

func getWorkloadCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var uid string
	cmd := &cobra.Command{
		Use:   "get NAME",
		Short: "Inspect a compute workload and its recent runs",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.GetWorkload(ctx, connect.NewRequest(&paprikav1.GetWorkloadRequest{
				Namespace: nsFn(),
				Name:      args[0],
				Uid:       uid,
			}))
			if err != nil {
				return fmt.Errorf("get workload: %w", friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, resp.Msg)
			}
			wl := resp.Msg.GetWorkload()
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			for _, row := range [][2]string{
				{"Name", wl.GetName()},
				{"Namespace", wl.GetNamespace()},
				{"Phase", wl.GetPhase()},
				{"Adapter", wl.GetAdapter()},
				{"Image", wl.GetImage()},
				{"Region", wl.GetRegion()},
				{"Runs", strconv.Itoa(int(resp.Msg.GetTotalRuns()))},
			} {
				if _, err := fmt.Fprintf(tw, "%s:\t%s\n", row[0], row[1]); err != nil {
					return fmt.Errorf("write workload detail: %w", err)
				}
			}
			if err := tw.Flush(); err != nil {
				return fmt.Errorf("flush workload detail: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&uid, "uid", "", "Optional workload UID")
	return cmd
}

func terminateWorkloadCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var uid string
	cmd := &cobra.Command{
		Use:   "terminate NAME",
		Short: "Terminate a running compute workload",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.TerminateWorkload(ctx, connect.NewRequest(&paprikav1.TerminateWorkloadRequest{
				Namespace: nsFn(),
				Name:      args[0],
				Uid:       uid,
			}))
			if err != nil {
				return fmt.Errorf("terminate workload: %w", friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, resp.Msg)
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Terminated workload %s\n", args[0]); err != nil {
				return fmt.Errorf("write terminate result: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&uid, "uid", "", "Optional workload UID")
	return cmd
}

func listComputeCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	return &cobra.Command{
		Use:   "compute",
		Short: "List dedicated compute workers and active compute pods",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.ListCompute(ctx, connect.NewRequest(&paprikav1.ListComputeRequest{
				Namespace: nsFn(),
			}))
			if err != nil {
				return fmt.Errorf("list compute: %w", friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, resp.Msg)
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			if _, err := fmt.Fprintln(tw, "WORKER\tPROVIDER\tRUNTIME\tHEALTH\tPODS"); err != nil {
				return fmt.Errorf("write compute header: %w", err)
			}
			for _, wk := range resp.Msg.GetWorkers() {
				if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\n",
					wk.GetName(), wk.GetProvider(), wk.GetRuntime(), wk.GetHealth(), wk.GetAssignedPods()); err != nil {
					return fmt.Errorf("write compute row: %w", err)
				}
			}
			if err := tw.Flush(); err != nil {
				return fmt.Errorf("flush compute table: %w", err)
			}
			return nil
		},
	}
}
