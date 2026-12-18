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

func newAppSetsCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "appsets",
		Aliases: []string{"applicationsets", "appset"},
		Short:   "Inspect ApplicationSets",
	}
	cmd.AddCommand(
		listAppSetsCmd(ctx, clientFn, nsFn, output),
		getAppSetCmd(ctx, clientFn, nsFn, output),
	)
	return cmd
}

func listAppSetsCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List ApplicationSets",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.ListApplicationSets(ctx, connect.NewRequest(&paprikav1.ListApplicationSetsRequest{
				Namespace: stringPtr(nsFn()),
			}))
			if err != nil {
				return fmt.Errorf("list applicationsets: %w", friendlyError(err))
			}
			return writeAppSetsList(cmd.OutOrStdout(), *output, resp.Msg)
		},
	}
}

func getAppSetCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	return &cobra.Command{
		Use:   "get NAME",
		Short: "Inspect a single ApplicationSet",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.GetApplicationSet(ctx, connect.NewRequest(&paprikav1.GetApplicationSetRequest{
				Name:      args[0],
				Namespace: nsFn(),
			}))
			if err != nil {
				return fmt.Errorf("get applicationset: %w", friendlyError(err))
			}
			return writeAppSetDetail(cmd.OutOrStdout(), *output, resp.Msg)
		},
	}
}

func writeAppSetsList(w io.Writer, output string, resp *paprikav1.ListApplicationSetsResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, resp)
	}
	if output != outputTable {
		return fmt.Errorf("unknown output format %q", output)
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "NAMESPACE\tNAME\tPHASE\tAPPLICATIONS"); err != nil {
		return fmt.Errorf("write appsets header: %w", err)
	}
	for _, set := range resp.GetApplicationsets() {
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%d\n",
			set.GetNamespace(), set.GetName(), set.GetPhase(), set.GetApplications()); err != nil {
			return fmt.Errorf("write appset row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush appsets table: %w", err)
	}
	return nil
}

func writeAppSetDetail(w io.Writer, output string, resp *paprikav1.GetApplicationSetResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, resp)
	}
	if output != outputTable {
		return fmt.Errorf("unknown output format %q", output)
	}
	set := resp.GetApplicationset()
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	for _, row := range [][2]string{
		{"Name", set.GetName()},
		{"Namespace", set.GetNamespace()},
		{"Phase", set.GetPhase()},
		{"Applications", strconv.Itoa(int(set.GetApplications()))},
	} {
		if _, err := fmt.Fprintf(tw, "%s:\t%s\n", row[0], row[1]); err != nil {
			return fmt.Errorf("write appset detail: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush appset detail: %w", err)
	}
	return nil
}
