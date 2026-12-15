package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

func appsLogsCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var kind, resourceName, resourceNS, container string
	var tail int32
	var follow bool

	cmd := &cobra.Command{
		Use:   "logs NAME",
		Short: "Fetch or stream logs for a resource owned by an application",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			appNS := nsFn()
			if resourceNS == "" {
				resourceNS = appNS
			}
			if resourceName == "" {
				resourceName = args[0]
			}
			if follow {
				return streamAppLogs(ctx, client, cmd.OutOrStdout(), &paprikav1.StreamResourceLogsRequest{
					ApplicationNamespace: appNS,
					ApplicationName:      args[0],
					ResourceKind:         kind,
					ResourceName:         resourceName,
					ResourceNamespace:    resourceNS,
					ContainerName:        container,
					Follow:               true,
				})
			}
			resp, err := client.GetResourceLogs(ctx, connect.NewRequest(&paprikav1.GetResourceLogsRequest{
				ApplicationNamespace: appNS,
				ApplicationName:      args[0],
				ResourceKind:         kind,
				ResourceName:         resourceName,
				ResourceNamespace:    resourceNS,
				TailLines:            tail,
			}))
			if err != nil {
				return fmt.Errorf("get resource logs: %w", friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, resp.Msg)
			}
			if _, err := io.WriteString(cmd.OutOrStdout(), resp.Msg.GetLogs()); err != nil {
				return fmt.Errorf("write logs: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "Deployment", "Target resource kind (Pod, Deployment, StatefulSet, etc.)")
	cmd.Flags().StringVar(&resourceName, "resource", "", "Target resource name (defaults to application name)")
	cmd.Flags().StringVar(&resourceNS, "resource-namespace", "", "Target resource namespace (defaults to application namespace)")
	cmd.Flags().StringVarP(&container, "container", "c", "", "Container name (for --follow)")
	cmd.Flags().Int32Var(&tail, "tail", 200, "Number of trailing log lines to fetch")
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "Stream live logs continuously")
	return cmd
}

func streamAppLogs(
	ctx context.Context,
	client v1connect.PaprikaServiceClient,
	out io.Writer,
	req *paprikav1.StreamResourceLogsRequest,
) (retErr error) {
	stream, err := client.StreamResourceLogs(ctx, connect.NewRequest(req))
	if err != nil {
		return fmt.Errorf("stream resource logs: %w", friendlyError(err))
	}
	defer func() {
		if closeErr := stream.Close(); closeErr != nil && retErr == nil {
			retErr = fmt.Errorf("close log stream: %w", closeErr)
		}
	}()
	for stream.Receive() {
		chunk := stream.Msg()
		if _, err := fmt.Fprintln(out, chunk.GetLine()); err != nil {
			return fmt.Errorf("write log line: %w", err)
		}
	}
	if err := stream.Err(); err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("log stream ended: %w", friendlyError(err))
	}
	return nil
}

func appsTreeCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	return &cobra.Command{
		Use:   "tree NAME",
		Short: "Show the live Kubernetes resource tree for an application",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			resp, err := client.GetResourceTreeDetailed(ctx, connect.NewRequest(&paprikav1.GetResourceTreeDetailedRequest{
				ApplicationNamespace: nsFn(),
				ApplicationName:      args[0],
			}))
			if err != nil {
				return fmt.Errorf("get resource tree: %w", friendlyError(err))
			}
			return writeResourceTree(cmd.OutOrStdout(), *output, resp.Msg)
		},
	}
}

func writeResourceTree(w io.Writer, output string, resp *paprikav1.GetResourceTreeDetailedResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, resp)
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "KIND\tNAMESPACE\tNAME\tSYNC\tHEALTH\tREADY\tPARENT"); err != nil {
		return fmt.Errorf("write tree header: %w", err)
	}
	for _, n := range resp.GetNodes() {
		parent := "-"
		if n.GetParentKind() != "" {
			parent = n.GetParentKind() + "/" + n.GetParentName()
		}
		ready := "-"
		if n.GetTotal() > 0 {
			ready = fmt.Sprintf("%d/%d", n.GetReady(), n.GetTotal())
		}
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			n.GetKind(), n.GetNamespace(), n.GetName(), n.GetSyncStatus(), n.GetHealth(), ready, parent); err != nil {
			return fmt.Errorf("write tree row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush tree table: %w", err)
	}
	return nil
}

func appsResourceCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var kind, resourceName, resourceNS string
	var showDiff, showManifest bool
	cmd := &cobra.Command{
		Use:   "resource NAME",
		Short: "Inspect a managed Kubernetes resource, its live manifest, and drift diff",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if kind == "" || resourceName == "" {
				return errors.New("--kind and --resource are required")
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			appNS := nsFn()
			if resourceNS == "" {
				resourceNS = appNS
			}
			resp, err := client.GetResource(ctx, connect.NewRequest(&paprikav1.GetResourceRequest{
				ApplicationNamespace: appNS,
				ApplicationName:      args[0],
				ResourceKind:         kind,
				ResourceName:         resourceName,
				ResourceNamespace:    resourceNS,
			}))
			if err != nil {
				return fmt.Errorf("get resource: %w", friendlyError(err))
			}
			return writeAppResourceOutput(cmd.OutOrStdout(), *output, resp.Msg, showManifest, showDiff)
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "", "Kubernetes resource kind (required)")
	cmd.Flags().StringVar(&resourceName, "resource", "", "Kubernetes resource name (required)")
	cmd.Flags().StringVar(&resourceNS, "resource-namespace", "", "Kubernetes resource namespace (defaults to application namespace)")
	cmd.Flags().BoolVar(&showManifest, "manifest", false, "Print the live manifest YAML/JSON")
	cmd.Flags().BoolVar(&showDiff, "diff", false, "Print the desired vs live diff")
	return cmd
}

func writeAppResourceOutput(w io.Writer, output string, res *paprikav1.GetResourceResponse, showManifest, showDiff bool) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, res)
	}
	if showManifest {
		if _, err := fmt.Fprintln(w, res.GetLiveManifest()); err != nil {
			return fmt.Errorf("write manifest: %w", err)
		}
		return nil
	}
	if showDiff {
		if _, err := fmt.Fprintln(w, res.GetDiff()); err != nil {
			return fmt.Errorf("write diff: %w", err)
		}
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	for _, row := range [][2]string{
		{"Kind", res.GetKind()},
		{"API Version", res.GetApiVersion()},
		{"Namespace", res.GetNamespace()},
		{"Name", res.GetName()},
		{"Sync", res.GetSyncStatus()},
		{"Health", res.GetHealthStatus()},
		{"Message", res.GetHealthMessage()},
		{"Events", strconv.Itoa(len(res.GetEvents()))},
	} {
		if _, err := fmt.Fprintf(tw, "%s:\t%s\n", row[0], row[1]); err != nil {
			return fmt.Errorf("write resource field: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush resource detail: %w", err)
	}
	return nil
}

func appsScaleCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var kind, resourceName, resourceNS, group, version, reason string
	var replicas int32
	var yes bool

	cmd := &cobra.Command{
		Use:   "scale NAME",
		Short: "Preview or apply a replica scale patch to a workload owned by an application",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if replicas < 0 {
				return errors.New("--replicas must be >= 0")
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			appNS := nsFn()
			if resourceNS == "" {
				resourceNS = appNS
			}
			if resourceName == "" {
				resourceName = args[0]
			}
			patchBytes, err := json.Marshal(map[string]any{"spec": map[string]any{"replicas": replicas}})
			if err != nil {
				return fmt.Errorf("encode scale patch: %w", err)
			}
			resp, err := client.ApplyResourcePatch(ctx, connect.NewRequest(&paprikav1.ApplyResourcePatchRequest{
				Namespace:         appNS,
				Name:              args[0],
				Group:             group,
				Version:           version,
				Kind:              kind,
				ResourceName:      resourceName,
				ResourceNamespace: resourceNS,
				PatchType:         paprikav1.PatchType_PATCH_TYPE_STRATEGIC_MERGE,
				Patch:             string(patchBytes),
				Confirm:           yes,
				Reason:            reason,
			}))
			if err != nil {
				return fmt.Errorf("scale application resource: %w", friendlyError(err))
			}
			return writeScaleResult(cmd.OutOrStdout(), *output, kind, resourceName, replicas, resp.Msg)
		},
	}
	cmd.Flags().Int32Var(&replicas, "replicas", 1, "Target replica count")
	cmd.Flags().StringVar(&kind, "kind", "Deployment", "Target scalable kind (Deployment, StatefulSet)")
	cmd.Flags().StringVar(&group, "group", "apps", "Target API group")
	cmd.Flags().StringVar(&version, "api-version", "v1", "Target API version")
	cmd.Flags().StringVar(&resourceName, "resource", "", "Target resource name (defaults to application name)")
	cmd.Flags().StringVar(&resourceNS, "resource-namespace", "", "Target resource namespace (defaults to application namespace)")
	cmd.Flags().BoolVar(&yes, "yes", false, "Apply the patch (omit to run server-side dry-run)")
	cmd.Flags().StringVar(&reason, "reason", "", "Operator reason recorded in the audit log")
	return cmd
}

func writeScaleResult(w io.Writer, output, kind, resourceName string, replicas int32, resp *paprikav1.ApplyResourcePatchResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, resp)
	}
	mode := "dry-run"
	if resp.GetApplied() {
		mode = "applied"
	}
	if _, err := fmt.Fprintf(w, "%s/%s replicas=%d (%s)\n", kind, resourceName, replicas, mode); err != nil {
		return fmt.Errorf("write scale result: %w", err)
	}
	if warn := resp.GetWarning(); warn != "" {
		if _, err := fmt.Fprintf(w, "Warning: %s\n", warn); err != nil {
			return fmt.Errorf("write scale warning: %w", err)
		}
	}
	return nil
}

func appsInvestigateCmd(
	ctx context.Context,
	clientFn func() (v1connect.PaprikaServiceClient, error),
	nsFn func() string,
	output *string,
) *cobra.Command {
	var kind, resourceName, resourceNS string
	cmd := &cobra.Command{
		Use:   "investigate NAME",
		Short: "Run read-only diagnostic investigation against an application",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create client: %w", err)
			}
			appNS := nsFn()
			if resourceNS == "" {
				resourceNS = appNS
			}
			resp, err := client.Investigate(ctx, connect.NewRequest(&paprikav1.InvestigateRequest{
				ApplicationNamespace: appNS,
				ApplicationName:      args[0],
				ResourceKind:         kind,
				ResourceName:         resourceName,
				ResourceNamespace:    resourceNS,
			}))
			if err != nil {
				return fmt.Errorf("investigate application: %w", friendlyError(err))
			}
			return writeInvestigationResult(cmd.OutOrStdout(), *output, resp.Msg)
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "", "Optional resource kind to narrow investigation")
	cmd.Flags().StringVar(&resourceName, "resource", "", "Optional resource name to narrow investigation")
	cmd.Flags().StringVar(&resourceNS, "resource-namespace", "", "Optional resource namespace")
	return cmd
}

func writeInvestigationResult(w io.Writer, output string, resp *paprikav1.InvestigateResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, resp)
	}
	if summary := resp.GetSummary(); summary != "" {
		if _, err := fmt.Fprintln(w, summary); err != nil {
			return fmt.Errorf("write summary: %w", err)
		}
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "SEVERITY\tID\tTITLE"); err != nil {
		return fmt.Errorf("write findings header: %w", err)
	}
	for _, f := range resp.GetFindings() {
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\n", f.GetSeverity(), f.GetId(), f.GetTitle()); err != nil {
			return fmt.Errorf("write finding row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush findings table: %w", err)
	}
	return nil
}
