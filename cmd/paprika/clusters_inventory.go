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

func clustersListCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var includeCapacity, includeUnreferenced bool
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List registered fleet clusters",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.ListClusters(ctx, connect.NewRequest(&paprikav1.ListClustersRequest{
				Namespace:           stringPtr(nsFn()),
				IncludeCapacity:     includeCapacity,
				IncludeUnreferenced: includeUnreferenced,
			}))
			if err != nil {
				return fmt.Errorf("list clusters: %w", friendlyError(err))
			}
			return writeClustersList(cmd.OutOrStdout(), *output, resp.Msg)
		},
	}
	cmd.Flags().BoolVar(&includeCapacity, "capacity", false, "Include bound cluster capacity metrics")
	cmd.Flags().BoolVar(&includeUnreferenced, "include-unreferenced", false, "Include clusters with zero applications (admin)")
	return cmd
}

func clustersGetCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	return &cobra.Command{
		Use:   "get NAME",
		Short: "Inspect a single cluster",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.GetCluster(ctx, connect.NewRequest(&paprikav1.GetClusterRequest{
				Namespace: nsFn(),
				Name:      args[0],
			}))
			if err != nil {
				return fmt.Errorf("get cluster: %w", friendlyError(err))
			}
			return writeClusterDetail(cmd.OutOrStdout(), *output, resp.Msg)
		},
	}
}

func writeClustersList(w io.Writer, output string, resp *paprikav1.ListClustersResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, resp)
	}
	if output != outputTable {
		return fmt.Errorf("unknown output format %q", output)
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "NAMESPACE\tNAME\tMODE\tPHASE\tVERSION\tAPPS\tNODES"); err != nil {
		return fmt.Errorf("write clusters header: %w", err)
	}
	for _, cl := range resp.GetClusters() {
		nodes := "-"
		if inv := cl.GetInventory(); inv != nil {
			nodes = fmt.Sprintf("%d/%d", inv.GetReadyNodeCount(), inv.GetNodeCount())
		}
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%s\n",
			cl.GetIdentity().GetNamespace(),
			cl.GetIdentity().GetName(),
			cl.GetMode().String(),
			cl.GetPhase().String(),
			cl.GetKubernetesVersion(),
			cl.GetApplicationCount(),
			nodes,
		); err != nil {
			return fmt.Errorf("write cluster row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush clusters table: %w", err)
	}
	return nil
}

func writeClusterDetail(w io.Writer, output string, resp *paprikav1.GetClusterResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, resp)
	}
	if output != outputTable {
		return fmt.Errorf("unknown output format %q", output)
	}
	cl := resp.GetCluster()
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	rows := [][2]string{
		{"Name", cl.GetIdentity().GetName()},
		{"Namespace", cl.GetIdentity().GetNamespace()},
		{"Mode", cl.GetMode().String()},
		{"Phase", cl.GetPhase().String()},
		{"Version", cl.GetKubernetesVersion()},
		{"Server", cl.GetServer()},
		{"Applications", strconv.FormatUint(cl.GetApplicationCount(), 10)},
	}
	if inv := cl.GetInventory(); inv != nil {
		rows = append(rows,
			[2]string{"Nodes", fmt.Sprintf("%d/%d ready", inv.GetReadyNodeCount(), inv.GetNodeCount())},
			[2]string{"Pods", fmt.Sprintf("%d/%d running", inv.GetRunningPodCount(), inv.GetPodCount())},
		)
	}
	for _, row := range rows {
		if _, err := fmt.Fprintf(tw, "%s:\t%s\n", row[0], row[1]); err != nil {
			return fmt.Errorf("write cluster detail: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush cluster detail: %w", err)
	}
	return nil
}
