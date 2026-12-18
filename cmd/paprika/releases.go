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
	"text/tabwriter"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func newReleasesCmd(ctx context.Context, clientFn func() (v1connect.PaprikaServiceClient, error), nsFn func() string, output *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "releases",
		Short: "Manage releases",
	}

	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List releases",
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.ListReleases(ctx, connect.NewRequest(&paprikav1.ListReleasesRequest{
				Namespace: stringPtr(nsFn()),
			}))
			if err != nil {
				return fmt.Errorf("list releases: %w", friendlyError(err))
			}
			return writeReleases(cmd.OutOrStdout(), *output, res.Msg.Releases)
		},
	})

	cmd.AddCommand(getReleaseCmd(ctx, clientFn, nsFn, output))
	cmd.AddCommand(rollbackReleaseCmd(ctx, clientFn, nsFn, output))

	return cmd
}

func getReleaseCmd(ctx context.Context, clientFn func() (v1connect.PaprikaServiceClient, error), nsFn func() string, output *string) *cobra.Command {
	return &cobra.Command{
		Use:   "get NAME",
		Short: "Inspect a single release",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.ListReleases(ctx, connect.NewRequest(&paprikav1.ListReleasesRequest{
				Namespace: stringPtr(nsFn()),
			}))
			if err != nil {
				return fmt.Errorf("get release: %w", friendlyError(err))
			}
			for _, rel := range res.Msg.GetReleases() {
				if rel.GetName() == args[0] {
					if *output == outputJSON || *output == outputYAML {
						return writeProtoOutput(cmd.OutOrStdout(), *output, rel)
					}
					return writeReleases(cmd.OutOrStdout(), *output, []*paprikav1.Release{rel})
				}
			}
			return fmt.Errorf("release %q not found", args[0])
		},
	}
}

func rollbackReleaseCmd(ctx context.Context, clientFn func() (v1connect.PaprikaServiceClient, error), nsFn func() string, output *string) *cobra.Command {
	var restoreName string
	cmd := &cobra.Command{
		Use:   "rollback NAME",
		Short: "Roll back a release to a previous snapshot",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			req := &paprikav1.RollbackReleaseRequest{
				Namespace: nsFn(),
				Name:      args[0],
			}
			if restoreName != "" {
				req.RestoreReleaseName = &restoreName
			}
			res, err := client.RollbackRelease(ctx, connect.NewRequest(req))
			if err != nil {
				return fmt.Errorf("rollback release: %w", friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, res.Msg)
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Rolled back release %s (restore=%s snapshot=%s)\n",
				args[0], res.Msg.GetRestoreReleaseName(), res.Msg.GetSnapshotName()); err != nil {
				return fmt.Errorf("write rollback result: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&restoreName, "restore", "", "Optional target prior release name to restore")
	return cmd
}

func writeReleases(w io.Writer, output string, releases []*paprikav1.Release) error {
	switch output {
	case outputJSON, outputYAML:
		return writeProtoOutput(w, output, &paprikav1.ListReleasesResponse{Releases: releases})
	case outputTable:
		tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
		if _, err := fmt.Fprintln(tw, "NAMESPACE\tNAME\tPHASE\tTARGET\tPIPELINE\tCURRENT STAGE"); err != nil {
			return fmt.Errorf("write header: %w", err)
		}
		for _, r := range releases {
			if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", r.Namespace, r.Name, r.Phase, r.Target, r.Pipeline, r.CurrentStage); err != nil {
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
