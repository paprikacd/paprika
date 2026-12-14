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
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func watchPipelineCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var timeout time.Duration
	var failOnError bool

	cmd := &cobra.Command{
		Use:   "watch NAME",
		Short: "Stream live DAG execution events for a Pipeline",
		Long: "Subscribe to the Paprika API StreamPipelineEvents server stream and print live " +
			"pipeline and step phase transitions until the pipeline reaches a terminal phase.",
		Example: `  paprika pipelines watch build-api -n ci
  paprika pipelines watch build-api -n ci -o json
  paprika pipelines watch build-api --fail-on-error`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			ns := emptyOrValue(nsFn(), "default")
			return runPipelineWatch(ctx, client, cmd.OutOrStdout(), *output, ns, args[0], timeout, failOnError)
		},
	}

	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Minute, "Maximum time to stream events (0 disables timeout)")
	cmd.Flags().BoolVar(&failOnError, "fail-on-error", false, "Exit non-zero if the pipeline finishes in Failed or Cancelled phase")
	return cmd
}

func runPipelineWatch(
	ctx context.Context,
	client v1connect.PaprikaServiceClient,
	w io.Writer,
	output, namespace, name string,
	timeout time.Duration,
	failOnError bool,
) (retErr error) {
	if err := validateWatchOutputFormat(output); err != nil {
		return err
	}
	streamCtx, cancel := withOptionalTimeout(ctx, timeout)
	defer cancel()

	stream, err := client.StreamPipelineEvents(streamCtx, connect.NewRequest(&paprikav1.StreamPipelineEventsRequest{
		Namespace: namespace,
		Name:      name,
	}))
	if err != nil {
		return fmt.Errorf("stream pipeline events: %w", friendlyError(err))
	}
	defer func() {
		if closeErr := stream.Close(); closeErr != nil && retErr == nil {
			retErr = fmt.Errorf("close pipeline event stream: %w", closeErr)
		}
	}()

	lastPhase, err := consumePipelineEventStream(stream, w, output)
	if err != nil {
		return err
	}
	return pipelineWatchOutcomeError(namespace, name, lastPhase, failOnError)
}

func validateWatchOutputFormat(output string) error {
	switch output {
	case outputTable, outputJSON, outputYAML:
		return nil
	default:
		return fmt.Errorf("unknown output format %q", output)
	}
}

func withOptionalTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout > 0 {
		return context.WithTimeout(ctx, timeout)
	}
	return ctx, func() {}
}

func pipelineWatchOutcomeError(namespace, name, lastPhase string, failOnError bool) error {
	if failOnError && (lastPhase == "Failed" || lastPhase == "Cancelled") {
		return fmt.Errorf("pipeline %s/%s finished in phase %s", namespace, name, lastPhase)
	}
	return nil
}

func consumePipelineEventStream(
	stream *connect.ServerStreamForClient[paprikav1.PipelineEvent],
	w io.Writer,
	output string,
) (string, error) {
	lastPhase := ""
	for stream.Receive() {
		ev := stream.Msg()
		if ev.PipelinePhase != "" {
			lastPhase = ev.PipelinePhase
		}
		if err := writePipelineEvent(w, output, ev); err != nil {
			return lastPhase, err
		}
	}
	if err := stream.Err(); err != nil {
		return lastPhase, fmt.Errorf("pipeline event stream closed with error: %w", friendlyError(err))
	}
	return lastPhase, nil
}

func writePipelineEvent(w io.Writer, output string, ev *paprikav1.PipelineEvent) error {
	switch output {
	case outputJSON:
		data, err := protojson.Marshal(ev)
		if err != nil {
			return fmt.Errorf("marshal pipeline event: %w", err)
		}
		if _, err := fmt.Fprintf(w, "%s\n", data); err != nil {
			return fmt.Errorf("write pipeline event: %w", err)
		}
		return nil
	case outputYAML:
		if err := writeProtoOutput(w, outputYAML, ev); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(w, "---"); err != nil {
			return fmt.Errorf("write yaml separator: %w", err)
		}
		return nil
	default:
		return writePipelineEventLine(w, ev)
	}
}

func writePipelineEventLine(w io.Writer, ev *paprikav1.PipelineEvent) error {
	ts := formatEventTimestamp(ev.TimestampUnixMs)
	if ev.StepName == "" {
		_, err := fmt.Fprintf(w, "[%s] pipeline %s/%s phase=%s\n",
			ts, ev.PipelineNamespace, ev.PipelineName, emptyOrValue(ev.PipelinePhase, "Pending"))
		if err != nil {
			return fmt.Errorf("write pipeline event line: %w", err)
		}
		return nil
	}
	durSuffix := formatStepDurationSuffix(ev.StartedAt, ev.CompletedAt)
	_, err := fmt.Fprintf(w, "[%s]   step %-20s phase=%s%s\n",
		ts, ev.StepName, emptyOrValue(ev.StepPhase, "Pending"), durSuffix)
	if err != nil {
		return fmt.Errorf("write step event line: %w", err)
	}
	return nil
}

func formatEventTimestamp(tsUnixMs int64) string {
	if tsUnixMs <= 0 {
		return time.Now().UTC().Format(time.TimeOnly)
	}
	return time.UnixMilli(tsUnixMs).UTC().Format(time.TimeOnly)
}

func formatStepDurationSuffix(startedAt, completedAt *int64) string {
	if startedAt == nil || completedAt == nil || *completedAt < *startedAt {
		return ""
	}
	return fmt.Sprintf(" (%s)", time.Duration(*completedAt-*startedAt)*time.Second)
}
