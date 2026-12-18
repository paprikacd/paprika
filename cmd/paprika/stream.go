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
	"google.golang.org/protobuf/encoding/protojson"

	streamv1 "github.com/benebsworth/paprika/internal/api/paprika/stream/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/stream/v1/streamv1connect"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
)

const outputNDJSON = "ndjson"

type streamFilterFlags struct {
	clusters    []string
	namespaces  []string
	apps        []string
	kinds       []string
	apiVersions []string
	apiGroups   []string
	signals     []string
	minSeverity string
	search      string
}

func (f *streamFilterFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringSliceVar(&f.clusters, "cluster", nil, "Filter by cluster name (repeatable or comma-separated)")
	cmd.Flags().StringSliceVar(&f.namespaces, "ns", nil, "Filter by Kubernetes namespace (repeatable or comma-separated)")
	cmd.Flags().StringSliceVar(&f.apps, "app", nil, "Filter by application name (repeatable or comma-separated)")
	cmd.Flags().StringSliceVar(&f.kinds, "kind", nil, "Filter by Kubernetes Kind or Kind@apiVersion (e.g. Certificate@cert-manager.io/v1)")
	cmd.Flags().StringSliceVar(&f.apiVersions, "api-version", nil, "Filter by Kubernetes apiVersion (e.g. cert-manager.io/v1)")
	cmd.Flags().StringSliceVar(&f.apiGroups, "api-group", nil, "Filter by Kubernetes API group (e.g. cert-manager.io)")
	cmd.Flags().StringSliceVar(&f.signals, "signal", nil, "Filter by signal kind: k8s_event, k8s_resource, log, metric, trace, alert, anomaly, rollout")
	cmd.Flags().StringVar(&f.minSeverity, "severity", "", "Minimum severity: info, warning, error, critical")
	cmd.Flags().StringVar(&f.search, "search", "", "Free-text search or field DSL (e.g. 'kind:Certificate status:Degraded')")
}

func (f *streamFilterFlags) toProto() (*streamv1.StreamFilter, error) {
	kinds, apiVersions := splitKindAtAPIVersions(f.kinds, f.apiVersions)
	signals, err := parseStreamSignalFlags(f.signals)
	if err != nil {
		return nil, err
	}
	sev, err := parseStreamSeverityFlag(f.minSeverity)
	if err != nil {
		return nil, err
	}
	filter := &streamv1.StreamFilter{
		Clusters:     cleanCLIStringSlice(f.clusters),
		Namespaces:   cleanCLIStringSlice(f.namespaces),
		Applications: cleanCLIStringSlice(f.apps),
		Kinds:        kinds,
		ApiVersions:  apiVersions,
		ApiGroups:    cleanCLIStringSlice(f.apiGroups),
		Signals:      signals,
		MinSeverity:  sev,
		Search:       strings.TrimSpace(f.search),
	}
	if isStreamFilterEmpty(filter) {
		return nil, nil
	}
	return filter, nil
}

func splitKindAtAPIVersions(rawKinds, rawAPIVersions []string) (kinds, apiVersions []string) {
	kinds = make([]string, 0, len(rawKinds))
	apiVersions = cleanCLIStringSlice(rawAPIVersions)
	for _, entry := range cleanCLIStringSlice(rawKinds) {
		kind, av, hasAt := strings.Cut(entry, "@")
		kind = strings.TrimSpace(kind)
		av = strings.TrimSpace(av)
		if kind != "" {
			kinds = append(kinds, kind)
		}
		if hasAt && av != "" {
			apiVersions = append(apiVersions, av)
		}
	}
	return kinds, dedupeCLISlice(apiVersions)
}

func cleanCLIStringSlice(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return dedupeCLISlice(out)
}

func dedupeCLISlice(in []string) []string {
	if len(in) <= 1 {
		return in
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func isStreamFilterEmpty(f *streamv1.StreamFilter) bool {
	return len(f.GetClusters()) == 0 &&
		len(f.GetNamespaces()) == 0 &&
		len(f.GetApplications()) == 0 &&
		len(f.GetKinds()) == 0 &&
		len(f.GetApiVersions()) == 0 &&
		len(f.GetApiGroups()) == 0 &&
		len(f.GetSignals()) == 0 &&
		f.GetMinSeverity() == streamv1.StreamSeverity_STREAM_SEVERITY_UNSPECIFIED &&
		f.GetSearch() == ""
}

var streamSignalAliases = map[string][]streamv1.StreamSignalKind{
	"k8s_event":    {streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_EVENT},
	"event":        {streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_EVENT},
	"k8s_resource": {streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_RESOURCE},
	"resource":     {streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_RESOURCE},
	"crd":          {streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_RESOURCE},
	"k8s": {
		streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_EVENT,
		streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_RESOURCE,
	},
	"log":       {streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_LOG},
	"logs":      {streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_LOG},
	"metric":    {streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_METRIC},
	"metrics":   {streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_METRIC},
	"trace":     {streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_TRACE},
	"traces":    {streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_TRACE},
	"alert":     {streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ALERT},
	"alerts":    {streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ALERT},
	"anomaly":   {streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ANOMALY},
	"anomalies": {streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ANOMALY},
	"rollout":   {streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ROLLOUT},
	"rollouts":  {streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ROLLOUT},
}

func parseStreamSignalFlags(values []string) ([]streamv1.StreamSignalKind, error) {
	if len(values) == 0 {
		return nil, nil
	}
	out := make([]streamv1.StreamSignalKind, 0, len(values))
	for _, raw := range values {
		key := strings.ToLower(strings.TrimSpace(raw))
		if key == "" {
			continue
		}
		mapped, ok := streamSignalAliases[key]
		if !ok {
			return nil, fmt.Errorf("unknown --signal value %q (valid: k8s_event, k8s_resource, k8s, log, metric, trace, alert, anomaly, rollout)", raw)
		}
		out = append(out, mapped...)
	}
	return out, nil
}

func parseStreamSeverityFlag(raw string) (streamv1.StreamSeverity, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return streamv1.StreamSeverity_STREAM_SEVERITY_UNSPECIFIED, nil
	case "info":
		return streamv1.StreamSeverity_STREAM_SEVERITY_INFO, nil
	case "warn", "warning":
		return streamv1.StreamSeverity_STREAM_SEVERITY_WARNING, nil
	case "error", "err":
		return streamv1.StreamSeverity_STREAM_SEVERITY_ERROR, nil
	case "critical", "crit":
		return streamv1.StreamSeverity_STREAM_SEVERITY_CRITICAL, nil
	default:
		return streamv1.StreamSeverity_STREAM_SEVERITY_UNSPECIFIED, fmt.Errorf("unknown --severity value %q (valid: info, warning, error, critical)", raw)
	}
}

func newStreamCmd(
	ctx context.Context,
	paprikaClientFn func() (v1connect.PaprikaServiceClient, error),
	clientFn func() (streamv1connect.StreamServiceClient, error),
	watchClientFn func() (streamv1connect.StreamServiceClient, error),
	serverURLFn func() string,
	output *string,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "stream",
		Aliases: []string{"streams"},
		Short:   "Tail live fleet telemetry, open the interactive Stream TUI, and manage saved views",
	}
	cmd.AddCommand(
		streamUICmd(ctx, paprikaClientFn, clientFn, watchClientFn, serverURLFn),
		streamTailCmd(ctx, clientFn, output),
		streamQueryCmd(ctx, clientFn, output),
		streamViewsCmd(ctx, clientFn, output),
		streamTriggersCmd(ctx, clientFn, output),
	)
	return cmd
}

type streamTailOptions struct {
	savedQueryID    string
	afterSequence   uint64
	waitSeconds     int32
	limit           int32
	includeSnapshot bool
	follow          bool
	maxBatches      int
	filters         streamFilterFlags
}

func streamTailCmd(
	ctx context.Context,
	clientFn func() (streamv1connect.StreamServiceClient, error),
	output *string,
) *cobra.Command {
	opts := streamTailOptions{
		waitSeconds:     10,
		limit:           50,
		includeSnapshot: true,
	}
	cmd := &cobra.Command{
		Use:   "tail",
		Short: "Tail live stream events using a resumable cursor and optional saved view",
		Long: `Stream live events from the Paprika Stream horizon using a saved view (--saved)
and/or inline filter overrides.

Pass --follow (-f) to continuously advance the server-side monotonic cursor until interrupted.
Use -o ndjson to emit one compact JSON record per line for piping into jq.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			filter, err := opts.filters.toProto()
			if err != nil {
				return err
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create stream client: %w", err)
			}
			return runStreamTail(ctx, cmd.OutOrStdout(), cmd.ErrOrStderr(), client, *output, &opts, filter)
		},
	}

	cmd.Flags().StringVar(&opts.savedQueryID, "saved", "", "Saved stream view ID to load (composable with inline filter overrides)")
	cmd.Flags().Uint64Var(&opts.afterSequence, "after", 0, "Resume strictly after this monotonic stream sequence cursor")
	cmd.Flags().Int32Var(&opts.waitSeconds, "wait", 10, "Max seconds per live-wait batch (0-25)")
	cmd.Flags().Int32Var(&opts.limit, "limit", 50, "Max records per batch (1-200)")
	cmd.Flags().BoolVar(&opts.includeSnapshot, "snapshot", true, "Include recent hot-horizon matches when --after is 0")
	cmd.Flags().BoolVarP(&opts.follow, "follow", "f", false, "Continuously follow new events by advancing the cursor until cancelled")
	cmd.Flags().IntVar(&opts.maxBatches, "max-batches", 0, "Stop after N batches when --follow is set (0 = unlimited)")
	opts.filters.register(cmd)
	return cmd
}

func runStreamTail(
	ctx context.Context,
	stdout, stderr io.Writer,
	client streamv1connect.StreamServiceClient,
	output string,
	opts *streamTailOptions,
	filter *streamv1.StreamFilter,
) error {
	cursor := opts.afterSequence
	includeSnap := opts.includeSnapshot && cursor == 0
	for batches := 0; !shouldStopTail(ctx, opts, batches); {
		req := &streamv1.TailStreamRequest{
			Filter:          filter,
			SavedQueryId:    strings.TrimSpace(opts.savedQueryID),
			AfterSequence:   cursor,
			WaitSeconds:     opts.waitSeconds,
			MaxRecords:      opts.limit,
			IncludeSnapshot: includeSnap,
		}
		res, err := client.TailStream(ctx, connect.NewRequest(req))
		if err != nil {
			if isTailCancelled(ctx, opts.follow, err) {
				return nil
			}
			return fmt.Errorf("tail stream: %w", friendlyError(err))
		}
		if err := renderTailBatch(stdout, stderr, output, opts.follow, res.Msg); err != nil {
			return err
		}
		cursor = max(cursor, res.Msg.GetNextSequence())
		includeSnap = false
		batches++
	}
	return nil
}

func shouldStopTail(ctx context.Context, opts *streamTailOptions, completedBatches int) bool {
	if completedBatches == 0 {
		return false
	}
	if !opts.follow || ctx.Err() != nil {
		return true
	}
	return opts.maxBatches > 0 && completedBatches >= opts.maxBatches
}

func isTailCancelled(ctx context.Context, follow bool, err error) bool {
	return follow && (errors.Is(err, context.Canceled) || ctx.Err() != nil)
}

func renderTailBatch(stdout, stderr io.Writer, output string, follow bool, msg *streamv1.TailStreamResponse) error {
	switch output {
	case outputNDJSON:
		return writeRecordsNDJSON(stdout, msg.GetRecords())
	case outputJSON, outputYAML:
		if follow {
			return writeRecordsNDJSON(stdout, msg.GetRecords())
		}
		return writeProtoOutput(stdout, output, msg)
	case outputTable, "":
		return writeTailTableBatch(stdout, stderr, follow, msg)
	default:
		return fmt.Errorf("unknown output format %q (valid: table, json, ndjson, yaml)", output)
	}
}

func writeTailTableBatch(stdout, stderr io.Writer, follow bool, msg *streamv1.TailStreamResponse) error {
	useColor := streamColorEnabled(stdout)
	var th streamTUITheme
	if useColor {
		th = newStreamTUITheme()
	}
	for _, rec := range msg.GetRecords() {
		line := formatStreamRecordLine(rec)
		if useColor {
			line = formatColoredStreamRecordLine(&th, rec)
		}
		if _, err := fmt.Fprintln(stdout, line); err != nil {
			return fmt.Errorf("write stream record: %w", err)
		}
	}
	if !follow {
		footer := fmt.Sprintf("# cursor next_sequence=%d records=%d waited_ms=%d resync_required=%t",
			msg.GetNextSequence(), len(msg.GetRecords()), msg.GetWaitedMs(), msg.GetResyncRequired())
		if useColor {
			footer = th.subtle.Render(footer)
		}
		if _, err := fmt.Fprintln(stderr, footer); err != nil {
			return fmt.Errorf("write cursor footer: %w", err)
		}
	}
	return nil
}

func formatColoredStreamRecordLine(th *streamTUITheme, rec *streamv1.StreamRecord) string {
	return fmt.Sprintf("%s %s  %s  %s  %s  %s",
		th.subtle.Render(fmt.Sprintf("#%-6d", rec.GetSequence())),
		th.subtle.Render(formatStreamTimestampMs(rec.GetTimestampMs())),
		th.severityBadge(rec.GetSeverity()),
		th.signalBadge(rec.GetSignal(), rec.GetWireEncoding()),
		th.colorizeEntity(rec.GetEntity(), rec.GetWireEncoding(), 42),
		th.colorizeSummary(rec.GetSummary(), rec.GetSeverity(), 140),
	)
}

func writeRecordsNDJSON(w io.Writer, records []*streamv1.StreamRecord) error {
	opts := protojson.MarshalOptions{Multiline: false}
	for _, rec := range records {
		raw, err := opts.Marshal(rec)
		if err != nil {
			return fmt.Errorf("marshal stream record json: %w", err)
		}
		if _, err := w.Write(raw); err != nil {
			return fmt.Errorf("write stream record: %w", err)
		}
		if _, err := w.Write([]byte("\n")); err != nil {
			return fmt.Errorf("write newline: %w", err)
		}
	}
	return nil
}

func streamQueryCmd(
	ctx context.Context,
	clientFn func() (streamv1connect.StreamServiceClient, error),
	output *string,
) *cobra.Command {
	var (
		savedQueryID string
		limit        int32
		filters      streamFilterFlags
	)
	cmd := &cobra.Command{
		Use:   "query",
		Short: "Query a point-in-time snapshot of matching stream records",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			filter, err := filters.toProto()
			if err != nil {
				return err
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create stream client: %w", err)
			}
			res, err := client.GetStreamSnapshot(ctx, connect.NewRequest(&streamv1.GetStreamSnapshotRequest{
				Filter:       filter,
				Limit:        limit,
				SavedQueryId: strings.TrimSpace(savedQueryID),
			}))
			if err != nil {
				return fmt.Errorf("query stream: %w", friendlyError(err))
			}
			return writeStreamSnapshotOutput(cmd.OutOrStdout(), *output, res.Msg)
		},
	}
	cmd.Flags().StringVar(&savedQueryID, "saved", "", "Saved stream view ID to execute")
	cmd.Flags().Int32Var(&limit, "limit", 50, "Maximum number of matching records to return")
	filters.register(cmd)
	return cmd
}

func writeStreamSnapshotOutput(w io.Writer, output string, msg *streamv1.GetStreamSnapshotResponse) error {
	switch output {
	case outputNDJSON:
		return writeRecordsNDJSON(w, msg.GetRecords())
	case outputJSON, outputYAML:
		return writeProtoOutput(w, output, msg)
	case outputTable, "":
		tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
		if _, err := fmt.Fprintln(tw, "SEQ\tTIME\tSEVERITY\tSIGNAL\tENTITY\tSUMMARY"); err != nil {
			return fmt.Errorf("write header: %w", err)
		}
		for _, rec := range msg.GetRecords() {
			ts := formatStreamTimestampMs(rec.GetTimestampMs())
			if _, err := fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\n",
				rec.GetSequence(),
				ts,
				formatStreamSeverity(rec.GetSeverity()),
				formatStreamSignal(rec.GetSignal()),
				sanitizeTerminalDisplay(formatStreamEntity(rec.GetEntity()), 80),
				sanitizeTerminalDisplay(rec.GetSummary(), 140),
			); err != nil {
				return fmt.Errorf("write row: %w", err)
			}
		}
		if err := tw.Flush(); err != nil {
			return fmt.Errorf("flush snapshot table: %w", err)
		}
		return nil
	default:
		return fmt.Errorf("unknown output format %q (valid: table, json, ndjson, yaml)", output)
	}
}

func streamViewsCmd(
	ctx context.Context,
	clientFn func() (streamv1connect.StreamServiceClient, error),
	output *string,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "views",
		Aliases: []string{"view", "saved"},
		Short:   "List, save, and delete reusable stream views (shared across CLI, console, and MCP)",
	}
	cmd.AddCommand(
		streamViewsListCmd(ctx, clientFn, output),
		streamViewsSaveCmd(ctx, clientFn, output),
		streamViewsDeleteCmd(ctx, clientFn, output),
	)
	return cmd
}

func streamViewsListCmd(
	ctx context.Context,
	clientFn func() (streamv1connect.StreamServiceClient, error),
	output *string,
) *cobra.Command {
	var (
		tag        string
		pinnedOnly bool
		search     string
	)
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List saved stream views",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create stream client: %w", err)
			}
			res, err := client.ListSavedQueries(ctx, connect.NewRequest(&streamv1.ListSavedQueriesRequest{
				Tag:        strings.TrimSpace(tag),
				PinnedOnly: pinnedOnly,
				Search:     strings.TrimSpace(search),
			}))
			if err != nil {
				return fmt.Errorf("list saved stream views: %w", friendlyError(err))
			}
			return writeSavedViewsOutput(cmd.OutOrStdout(), *output, res.Msg)
		},
	}
	cmd.Flags().StringVar(&tag, "tag", "", "Filter saved views by tag")
	cmd.Flags().BoolVar(&pinnedOnly, "pinned", false, "Only show pinned views")
	cmd.Flags().StringVar(&search, "search", "", "Search saved views by name, ID, description, or tag")
	return cmd
}

func writeSavedViewsOutput(w io.Writer, output string, msg *streamv1.ListSavedQueriesResponse) error {
	if output == outputJSON || output == outputYAML {
		return writeProtoOutput(w, output, msg)
	}
	if streamColorEnabled(w) {
		return writeColoredSavedViews(w, msg.GetQueries())
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "ID\tNAME\tPINNED\tBG-CRD\tRUNS\tFILTER"); err != nil {
		return fmt.Errorf("write header: %w", err)
	}
	for _, q := range msg.GetQueries() {
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%t\t%t\t%d\t%s\n",
			sanitizeTerminalDisplay(q.GetId(), 48),
			sanitizeTerminalDisplay(q.GetName(), 48),
			q.GetPinned(),
			q.GetWatchBackground(),
			q.GetUseCount(),
			sanitizeTerminalDisplay(summarizeProtoStreamFilter(q.GetFilter()), 96),
		); err != nil {
			return fmt.Errorf("write row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush saved views table: %w", err)
	}
	return nil
}

func writeColoredSavedViews(w io.Writer, queries []*streamv1.SavedStreamQuery) error {
	th := newStreamTUITheme()
	if _, err := fmt.Fprintln(w, th.tableHeader.Render(fmt.Sprintf("%-26s %-26s %-7s %-7s %-5s %s", "ID", "NAME", "PINNED", "BG-CRD", "RUNS", "FILTER"))); err != nil {
		return fmt.Errorf("write header: %w", err)
	}
	for _, q := range queries {
		pin := th.subtle.Render(tuiPadRight("no", 7))
		if q.GetPinned() {
			pin = th.liveBadge.Render(tuiPadRight("★ yes", 7))
		}
		crd := th.subtle.Render(tuiPadRight("no", 7))
		if q.GetWatchBackground() {
			crd = th.sigCRD.Render(tuiPadRight("◈ crd", 7))
		}
		if _, err := fmt.Fprintf(w, "%s %s %s %s %s %s\n",
			th.paneSub.Render(tuiPadRight(q.GetId(), 26)),
			th.strong.Render(tuiPadRight(q.GetName(), 26)),
			pin,
			crd,
			th.metricNum.Render(fmt.Sprintf("%-5d", q.GetUseCount())),
			th.sumWarn.Render(tuiClipText(summarizeProtoStreamFilter(q.GetFilter()), 88)),
		); err != nil {
			return fmt.Errorf("write saved view row: %w", err)
		}
	}
	return nil
}

func streamViewsSaveCmd(
	ctx context.Context,
	clientFn func() (streamv1connect.StreamServiceClient, error),
	output *string,
) *cobra.Command {
	var (
		id              string
		name            string
		description     string
		tags            []string
		pinned          bool
		watchBackground bool
		hotWindow       int32
		filters         streamFilterFlags
	)
	cmd := &cobra.Command{
		Use:   "save",
		Short: "Create or update a persistent saved stream view",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(name) == "" {
				return errors.New("--name is required")
			}
			filter, err := filters.toProto()
			if err != nil {
				return err
			}
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create stream client: %w", err)
			}
			res, err := client.UpsertSavedQuery(ctx, connect.NewRequest(&streamv1.UpsertSavedQueryRequest{
				Query: &streamv1.SavedStreamQuery{
					Id:               strings.TrimSpace(id),
					Name:             strings.TrimSpace(name),
					Description:      strings.TrimSpace(description),
					Tags:             cleanCLIStringSlice(tags),
					Pinned:           pinned,
					WatchBackground:  watchBackground,
					HotWindowSeconds: hotWindow,
					Filter:           filter,
				},
			}))
			if err != nil {
				return fmt.Errorf("save stream view: %w", friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, res.Msg)
			}
			q := res.Msg.GetQuery()
			if _, werr := fmt.Fprintf(cmd.OutOrStdout(), "Saved view %q (%s)  filter=%s  watch_background=%t\n",
				q.GetId(), q.GetName(), summarizeProtoStreamFilter(q.GetFilter()), q.GetWatchBackground()); werr != nil {
				return fmt.Errorf("write saved view confirmation: %w", werr)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&id, "id", "", "Optional stable slug ID (auto-generated from --name when omitted)")
	cmd.Flags().StringVar(&name, "name", "", "Display name for the saved view (required)")
	cmd.Flags().StringVar(&description, "description", "", "Human description of what this view tracks")
	cmd.Flags().StringSliceVar(&tags, "tag", nil, "Tag(s) for organizing saved views (repeatable or comma-separated)")
	cmd.Flags().BoolVar(&pinned, "pinned", true, "Pin this view in the console quick-access bar")
	cmd.Flags().BoolVar(&watchBackground, "watch-background", false, "Keep lightweight PartialObjectMetadata CRD informers warm in the background")
	cmd.Flags().Int32Var(&hotWindow, "hot-window", 300, "Preferred hot-horizon window in seconds")
	filters.register(cmd)
	return cmd
}

func streamViewsDeleteCmd(
	ctx context.Context,
	clientFn func() (streamv1connect.StreamServiceClient, error),
	output *string,
) *cobra.Command {
	return &cobra.Command{
		Use:     "delete <VIEW_ID>",
		Aliases: []string{"rm"},
		Short:   "Delete a saved stream view by ID",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create stream client: %w", err)
			}
			res, err := client.DeleteSavedQuery(ctx, connect.NewRequest(&streamv1.DeleteSavedQueryRequest{
				QueryId: strings.TrimSpace(args[0]),
			}))
			if err != nil {
				return fmt.Errorf("delete saved stream view: %w", friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, res.Msg)
			}
			if _, werr := fmt.Fprintf(cmd.OutOrStdout(), "Deleted saved view %q (deleted=%t)\n", args[0], res.Msg.GetDeleted()); werr != nil {
				return fmt.Errorf("write delete confirmation: %w", werr)
			}
			return nil
		},
	}
}

func streamTriggersCmd(
	ctx context.Context,
	clientFn func() (streamv1connect.StreamServiceClient, error),
	output *string,
) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "triggers",
		Aliases: []string{"trigger"},
		Short:   "Inspect automated CEL Flight Recorder triggers",
	}
	cmd.AddCommand(&cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List CEL Flight Recorder trigger rules",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := clientFn()
			if err != nil {
				return fmt.Errorf("create stream client: %w", err)
			}
			res, err := client.ListRecordingTriggers(ctx, connect.NewRequest(&streamv1.ListRecordingTriggersRequest{}))
			if err != nil {
				return fmt.Errorf("list recording triggers: %w", friendlyError(err))
			}
			if *output == outputJSON || *output == outputYAML {
				return writeProtoOutput(cmd.OutOrStdout(), *output, res.Msg)
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			if _, err := fmt.Fprintln(tw, "ID\tNAME\tENABLED\tHITS\tEXPRESSION"); err != nil {
				return fmt.Errorf("write header: %w", err)
			}
			for _, trig := range res.Msg.GetTriggers() {
				if _, err := fmt.Fprintf(tw, "%s\t%s\t%t\t%d\t%s\n",
					sanitizeTerminalDisplay(trig.GetId(), 40),
					sanitizeTerminalDisplay(trig.GetName(), 40),
					trig.GetEnabled(),
					trig.GetHitCount(),
					sanitizeTerminalDisplay(trig.GetExpression(), 96),
				); err != nil {
					return fmt.Errorf("write row: %w", err)
				}
			}
			if err := tw.Flush(); err != nil {
				return fmt.Errorf("flush triggers table: %w", err)
			}
			return nil
		},
	})
	return cmd
}

func formatStreamRecordLine(rec *streamv1.StreamRecord) string {
	ts := formatStreamTimestampMs(rec.GetTimestampMs())
	return fmt.Sprintf("#%-6d %s  %-8s  %-12s  %-42s  %s",
		rec.GetSequence(),
		ts,
		formatStreamSeverity(rec.GetSeverity()),
		formatStreamSignal(rec.GetSignal()),
		sanitizeTerminalDisplay(formatStreamEntity(rec.GetEntity()), 42),
		sanitizeTerminalDisplay(rec.GetSummary(), 160),
	)
}

func formatStreamTimestampMs(ms int64) string {
	if ms <= 0 {
		return "--:--:--"
	}
	return time.UnixMilli(ms).UTC().Format("15:04:05.000Z")
}

func formatStreamSeverity(sev streamv1.StreamSeverity) string {
	switch sev {
	case streamv1.StreamSeverity_STREAM_SEVERITY_CRITICAL:
		return "CRITICAL"
	case streamv1.StreamSeverity_STREAM_SEVERITY_ERROR:
		return "ERROR"
	case streamv1.StreamSeverity_STREAM_SEVERITY_WARNING:
		return "WARNING"
	case streamv1.StreamSeverity_STREAM_SEVERITY_INFO:
		return "INFO"
	case streamv1.StreamSeverity_STREAM_SEVERITY_UNSPECIFIED:
		return "UNSPEC"
	default:
		return "UNSPEC"
	}
}

var streamSignalNames = map[streamv1.StreamSignalKind]string{
	streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_EVENT:    "k8s_event",
	streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_RESOURCE: "k8s_resource",
	streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_LOG:          "log",
	streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_METRIC:       "metric",
	streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_TRACE:        "trace",
	streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ALERT:        "alert",
	streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ANOMALY:      "anomaly",
	streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ROLLOUT:      "rollout",
}

func formatStreamSignal(sig streamv1.StreamSignalKind) string {
	if name, ok := streamSignalNames[sig]; ok {
		return name
	}
	return "unknown"
}

func formatStreamEntity(ent *streamv1.StreamEntity) string {
	if ent == nil {
		return "-"
	}
	parts := make([]string, 0, 4)
	if ent.GetCluster() != "" {
		parts = append(parts, ent.GetCluster())
	}
	if ent.GetNamespace() != "" {
		parts = append(parts, ent.GetNamespace())
	}
	if ent.GetKind() != "" {
		parts = append(parts, ent.GetKind())
	}
	if ent.GetName() != "" {
		parts = append(parts, ent.GetName())
	} else if ent.GetApplication() != "" {
		parts = append(parts, ent.GetApplication())
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, "/")
}

func summarizeProtoStreamFilter(f *streamv1.StreamFilter) string {
	if f == nil {
		return "all signals"
	}
	parts := make([]string, 0, 6)
	if len(f.GetClusters()) > 0 {
		parts = append(parts, "cluster:"+strings.Join(f.GetClusters(), ","))
	}
	if len(f.GetNamespaces()) > 0 {
		parts = append(parts, "ns:"+strings.Join(f.GetNamespaces(), ","))
	}
	if len(f.GetKinds()) > 0 {
		if len(f.GetApiVersions()) > 0 {
			parts = append(parts, strings.Join(f.GetKinds(), ",")+"@"+f.GetApiVersions()[0])
		} else {
			parts = append(parts, "kind:"+strings.Join(f.GetKinds(), ","))
		}
	} else if len(f.GetApiGroups()) > 0 {
		parts = append(parts, "group:"+strings.Join(f.GetApiGroups(), ","))
	}
	if f.GetMinSeverity() != streamv1.StreamSeverity_STREAM_SEVERITY_UNSPECIFIED {
		parts = append(parts, "sev>="+strings.ToLower(formatStreamSeverity(f.GetMinSeverity())))
	}
	if f.GetSearch() != "" {
		parts = append(parts, f.GetSearch())
	}
	if len(parts) == 0 {
		return "all signals"
	}
	return strings.Join(parts, " ")
}
