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

func newPipelinesCmd(ctx context.Context, clientFn func() (v1connect.PaprikaServiceClient, error), nsFn func() string, output *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pipelines",
		Short: "Manage pipelines",
	}

	cmd.AddCommand(
		listPipelinesCmd(ctx, clientFn, nsFn, output),
		getPipelineCmd(ctx, clientFn, nsFn, output),
		logsPipelineCmd(ctx, clientFn, nsFn, output),
		cancelPipelineCmd(ctx, clientFn, nsFn, output),
		skipPipelineStepCmd(ctx, clientFn, nsFn, output),
		validatePipelineCmd(ctx, clientFn, nsFn, output),
		applyPipelineCmd(ctx, clientFn, nsFn, output),
		watchPipelineCmd(ctx, clientFn, nsFn, output),
		pipelineRunsCmd(ctx, clientFn, nsFn, output),
		retryPipelineCmd(ctx, clientFn, nsFn, output),
	)

	return cmd
}

func listPipelinesCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List pipelines",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			res, err := client.ListPipelines(ctx, connect.NewRequest(&paprikav1.ListPipelinesRequest{
				Namespace: stringPtr(nsFn()),
				Project:   project,
			}))
			if err != nil {
				return fmt.Errorf("list pipelines: %w", friendlyError(err))
			}
			return writePipelines(cmd.OutOrStdout(), *output, res.Msg.Pipelines)
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "Filter pipelines by Paprika project")
	return cmd
}

func writePipelines(w io.Writer, output string, pipelines []*paprikav1.Pipeline) error {
	switch output {
	case outputJSON, outputYAML:
		return writeProtoOutput(w, output, &paprikav1.ListPipelinesResponse{Pipelines: pipelines})
	case outputTable:
		tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
		if _, err := fmt.Fprintln(tw, "NAMESPACE\tNAME\tPHASE\tSTEPS\tMAX PARALLEL"); err != nil {
			return fmt.Errorf("write header: %w", err)
		}
		for _, p := range pipelines {
			if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\n", p.Namespace, p.Name, p.Phase, len(p.Steps), p.MaxParallel); err != nil {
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
