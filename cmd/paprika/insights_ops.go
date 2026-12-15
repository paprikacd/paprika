package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/benebsworth/paprika/internal/insights"
)

func listInsightsDashboardsCmd(ctx context.Context, restFn func() (*insightsREST, error), output *string) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List Insights dashboards on the server",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rest, err := restFn()
			if err != nil {
				return err
			}
			resp, err := rest.call(ctx, http.MethodGet, "/dashboards", nil, nil)
			if err != nil {
				return fmt.Errorf("list insights dashboards: %w", err)
			}
			if *output == outputJSON {
				return writeRawBytes(cmd.OutOrStdout(), resp.body)
			}
			var listing struct {
				Dashboards []struct {
					ID     string `json:"id"`
					Title  string `json:"title"`
					Folder string `json:"folder"`
				} `json:"dashboards"`
			}
			if err := json.Unmarshal(resp.body, &listing); err != nil {
				return fmt.Errorf("decode dashboards list: %w", err)
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			if _, err := fmt.Fprintln(tw, "ID\tTITLE\tFOLDER"); err != nil {
				return fmt.Errorf("write dashboards header: %w", err)
			}
			for _, d := range listing.Dashboards {
				if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\n", d.ID, d.Title, d.Folder); err != nil {
					return fmt.Errorf("write dashboard row: %w", err)
				}
			}
			if err := tw.Flush(); err != nil {
				return fmt.Errorf("flush dashboards table: %w", err)
			}
			return nil
		},
	}
}

func insightsProvidersCmd(ctx context.Context, restFn func() (*insightsREST, error), output *string) *cobra.Command {
	return &cobra.Command{
		Use:   "providers",
		Short: "List Insights data providers visible to the caller",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rest, err := restFn()
			if err != nil {
				return err
			}
			resp, err := rest.call(ctx, http.MethodGet, "/providers", nil, nil)
			if err != nil {
				return fmt.Errorf("list insights providers: %w", err)
			}
			if *output == outputJSON {
				return writeRawBytes(cmd.OutOrStdout(), resp.body)
			}
			var listing struct {
				Providers []insights.Provider `json:"providers"`
			}
			if err := json.Unmarshal(resp.body, &listing); err != nil {
				return fmt.Errorf("decode providers list: %w", err)
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			if _, err := fmt.Fprintln(tw, "ID\tNAME\tTYPE\tCAPABILITIES\tSTATE"); err != nil {
				return fmt.Errorf("write providers header: %w", err)
			}
			for i := range listing.Providers {
				p := &listing.Providers[i]
				if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
					p.ID, p.Name, p.Type, strings.Join(p.Capabilities, ","), p.State); err != nil {
					return fmt.Errorf("write provider row: %w", err)
				}
			}
			if err := tw.Flush(); err != nil {
				return fmt.Errorf("flush providers table: %w", err)
			}
			return nil
		},
	}
}

func insightsQueryCmd(ctx context.Context, restFn func() (*insightsREST, error)) *cobra.Command {
	var providerID, queryExpr, kind string
	var window time.Duration
	var step float64
	cmd := &cobra.Command{
		Use:   "query",
		Short: "Run a read-only telemetry query through Insights",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if providerID == "" || queryExpr == "" {
				return errors.New("--provider and --query are required")
			}
			rest, err := restFn()
			if err != nil {
				return err
			}
			end := time.Now().UTC()
			start := end.Add(-window)
			payload, err := json.Marshal(insights.Query{
				ProviderID: providerID,
				Query:      queryExpr,
				Kind:       kind,
				Start:      float64(start.Unix()),
				End:        float64(end.Unix()),
				Step:       step,
			})
			if err != nil {
				return fmt.Errorf("encode query: %w", err)
			}
			resp, err := rest.call(ctx, http.MethodPost, "/query", payload, nil)
			if err != nil {
				return fmt.Errorf("query insights: %w", err)
			}
			return writePrettyJSON(cmd.OutOrStdout(), resp.body)
		},
	}
	cmd.Flags().StringVar(&providerID, "provider", "", "Insights provider ID (required)")
	cmd.Flags().StringVar(&queryExpr, "query", "", "Query expression (PromQL, TraceQL, SQL, etc.) (required)")
	cmd.Flags().StringVar(&kind, "kind", "metrics", "Query kind: metrics, traces, or records")
	cmd.Flags().DurationVar(&window, "window", time.Hour, "Trailing time window (e.g. 15m, 1h, 24h)")
	cmd.Flags().Float64Var(&step, "step", 60, "Metrics query step in seconds")
	return cmd
}

func insightsRevisionsCmd(ctx context.Context, restFn func() (*insightsREST, error), output *string) *cobra.Command {
	return &cobra.Command{
		Use:   "revisions DASHBOARD_ID",
		Short: "List saved revision history for a dashboard",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rest, err := restFn()
			if err != nil {
				return err
			}
			path := "/dashboards/" + url.PathEscape(args[0]) + "/revisions"
			resp, err := rest.call(ctx, http.MethodGet, path, nil, nil)
			if err != nil {
				return fmt.Errorf("list dashboard revisions: %w", err)
			}
			if *output == outputJSON {
				return writeRawBytes(cmd.OutOrStdout(), resp.body)
			}
			var listing struct {
				Revisions []struct {
					Revision  int    `json:"revision"`
					CreatedAt string `json:"createdAt"`
					Author    string `json:"author"`
					Message   string `json:"message"`
				} `json:"revisions"`
			}
			if err := json.Unmarshal(resp.body, &listing); err != nil {
				return fmt.Errorf("decode revisions list: %w", err)
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			if _, err := fmt.Fprintln(tw, "REVISION\tCREATED AT\tAUTHOR\tMESSAGE"); err != nil {
				return fmt.Errorf("write revisions header: %w", err)
			}
			for _, r := range listing.Revisions {
				if _, err := fmt.Fprintf(tw, "%d\t%s\t%s\t%s\n", r.Revision, r.CreatedAt, r.Author, r.Message); err != nil {
					return fmt.Errorf("write revision row: %w", err)
				}
			}
			if err := tw.Flush(); err != nil {
				return fmt.Errorf("flush revisions table: %w", err)
			}
			return nil
		},
	}
}

func insightsRestoreCmd(ctx context.Context, restFn func() (*insightsREST, error), output *string) *cobra.Command {
	var message string
	cmd := &cobra.Command{
		Use:   "restore DASHBOARD_ID REVISION",
		Short: "Restore a dashboard to an earlier saved revision",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			rest, err := restFn()
			if err != nil {
				return err
			}
			header := make(http.Header)
			if message != "" {
				header.Set("X-Insights-Revision-Message", message)
			}
			path := "/dashboards/" + url.PathEscape(args[0]) + "/revisions/" + url.PathEscape(args[1]) + "/restore"
			resp, err := rest.call(ctx, http.MethodPost, path, nil, header)
			if err != nil {
				return fmt.Errorf("restore dashboard revision: %w", err)
			}
			if *output == outputJSON {
				return writeRawBytes(cmd.OutOrStdout(), resp.body)
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Restored dashboard %s to revision %s\n", args[0], args[1]); err != nil {
				return fmt.Errorf("write restore result: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&message, "message", "", "Optional revision message recorded on restore")
	return cmd
}

func insightsValidateCmd(ctx context.Context, restFn func() (*insightsREST, error)) *cobra.Command {
	return &cobra.Command{
		Use:   "validate FILE",
		Short: "Validate a dashboard JSON file against the server without saving",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := os.ReadFile(args[0])
			if err != nil {
				return fmt.Errorf("read dashboard file: %w", err)
			}
			rest, err := restFn()
			if err != nil {
				return err
			}
			resp, err := rest.call(ctx, http.MethodPost, "/dashboards/validate", raw, nil)
			if err != nil {
				return fmt.Errorf("validate dashboard: %w", err)
			}
			return writePrettyJSON(cmd.OutOrStdout(), resp.body)
		},
	}
}

func writeRawBytes(w io.Writer, data []byte) error {
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("write response bytes: %w", err)
	}
	return nil
}

func writePrettyJSON(w io.Writer, raw []byte) error {
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return writeRawBytes(w, raw)
	}
	pretty, err := json.MarshalIndent(parsed, "", "  ")
	if err != nil {
		return fmt.Errorf("format json: %w", err)
	}
	if _, err := fmt.Fprintln(w, string(pretty)); err != nil {
		return fmt.Errorf("write json: %w", err)
	}
	return nil
}
