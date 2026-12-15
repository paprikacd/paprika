package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	insightsv1 "github.com/benebsworth/paprika/internal/api/paprika/insights/v1"
	"github.com/benebsworth/paprika/internal/insights"
	"github.com/benebsworth/paprika/internal/insights/ascode"
	"github.com/benebsworth/paprika/internal/insights/checkwire"
)

const (
	// insightsManager is the manager a CLI apply records on the documents it writes.
	insightsManager = "cli"
	// maxSourceLength is the longest source name the ownership record holds.
	maxSourceLength = 200
	// exitPlanChanges is the exit code of plan when it found changes.
	exitPlanChanges = 2
	originTimeout   = 5 * time.Second
	savedQueriesDir = "saved-queries"
)

// originURL reads the origin remote of the working directory. A test replaces it.
var originURL = func(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, originTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "remote", "get-url", "origin").Output()
	if err != nil {
		return "", fmt.Errorf("git remote get-url origin: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

func newInsightsCmd(ctx context.Context, restFn func() (*insightsREST, error)) *cobra.Command {
	return newInsightsCmdWithOutput(ctx, restFn, &globalOutput)
}

func newInsightsCmdWithOutput(ctx context.Context, restFn func() (*insightsREST, error), output *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "insights",
		Short: "Query, inspect, validate, export, plan, apply and release Insights dashboards",
	}
	cmd.AddCommand(listInsightsDashboardsCmd(ctx, restFn, output))
	cmd.AddCommand(insightsProvidersCmd(ctx, restFn, output))
	cmd.AddCommand(insightsQueryCmd(ctx, restFn))
	cmd.AddCommand(insightsRevisionsCmd(ctx, restFn, output))
	cmd.AddCommand(insightsRestoreCmd(ctx, restFn, output))
	cmd.AddCommand(insightsValidateCmd(ctx, restFn))
	cmd.AddCommand(exportInsightsCmd(ctx, restFn))
	cmd.AddCommand(planInsightsCmd(ctx, restFn))
	cmd.AddCommand(applyInsightsCmd(ctx, restFn))
	cmd.AddCommand(releaseInsightsCmd(ctx, restFn))
	return cmd
}

func exportInsightsCmd(ctx context.Context, restFn func() (*insightsREST, error)) *cobra.Command {
	var as, out string
	cmd := &cobra.Command{
		Use:   "export [ID...]",
		Short: "Write dashboards and saved queries from the server as JSON or YAML",
		Long: `Write the server's dashboards and saved queries. Without IDs, every one is written.
With --out, each document is written to its own file: dashboards to DIR/<id>.<ext>,
saved queries to DIR/saved-queries/<id>.<ext>. Without --out, one bundle is written
to standard output.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := ascode.ParseFormat(as)
			if err != nil {
				return fmt.Errorf("export: %w", err)
			}
			rest, err := restFn()
			if err != nil {
				return err
			}
			set, err := exportSet(ctx, rest, args)
			if err != nil {
				return err
			}
			if out != "" {
				return writeExportFiles(out, format, set)
			}
			data, err := ascode.Print(set.Envelope(), format)
			if err != nil {
				return fmt.Errorf("print bundle: %w", err)
			}
			if _, err := cmd.OutOrStdout().Write(data); err != nil {
				return fmt.Errorf("write bundle: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&as, "as", "json", "Form to write: json, yaml, typescript or terraform (typescript files end .ts, terraform files .tf)")
	cmd.Flags().StringVar(&out, "out", "", "Directory to write one file per document into")
	return cmd
}

// exportSet selects the server's documents: the named ones, or all of them. A name
// that is neither a dashboard nor a saved query is an error.
func exportSet(ctx context.Context, rest *insightsREST, ids []string) (ascode.Set, error) {
	remote, err := rest.remote(ctx)
	if err != nil {
		return ascode.Set{}, err
	}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	found := make(map[string]bool, len(ids))
	set := ascode.Set{
		Dashboards:   selectItems(remote.Dashboards, wanted, found),
		SavedQueries: selectItems(remote.SavedQueries, wanted, found),
	}
	for _, id := range ids {
		if !found[id] {
			return ascode.Set{}, fmt.Errorf("export: no dashboard or saved query named %q", id)
		}
	}
	return set, nil
}

func selectItems(items map[string]ascode.RemoteItem, wanted, found map[string]bool) []ascode.Item {
	var out []ascode.Item
	for _, id := range sortedIDs(items) {
		if len(wanted) > 0 && !wanted[id] {
			continue
		}
		found[id] = true
		out = append(out, ascode.Item{ID: id, Origin: id, Document: items[id].Document})
	}
	return out
}

func sortedIDs[T any](items map[string]T) []string {
	ids := make([]string, 0, len(items))
	for id := range items {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// writeExportFiles writes one file per document: dashboards into dir, saved queries into dir/saved-queries.
func writeExportFiles(dir string, format ascode.Format, set ascode.Set) error {
	// The saved-queries directory is made only when there is one to write, so an export of dashboards alone leaves none.
	target := dir
	if len(set.SavedQueries) > 0 {
		target = filepath.Join(dir, savedQueriesDir)
	}
	if err := os.MkdirAll(target, 0o750); err != nil {
		return fmt.Errorf("create export directory: %w", err)
	}
	ext := exportExtension(format)
	for _, item := range set.Dashboards {
		if err := writeExportFile(filepath.Join(dir, item.ID+ext), format, item.Document); err != nil {
			return err
		}
	}
	for _, item := range set.SavedQueries {
		if err := writeExportFile(filepath.Join(dir, savedQueriesDir, item.ID+ext), format, item.Document); err != nil {
			return err
		}
	}
	return nil
}

// exportExtension is the file extension a form is written with.
func exportExtension(format ascode.Format) string {
	switch format {
	case ascode.FormatTypeScript:
		return ".ts"
	case ascode.FormatTerraform:
		return ".tf"
	case ascode.FormatJSON, ascode.FormatYAML:
	}
	return "." + string(format)
}

func writeExportFile(path string, format ascode.Format, document json.RawMessage) error {
	data, err := ascode.Print(document, format)
	if err != nil {
		return fmt.Errorf("print %s: %w", path, err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func planInsightsCmd(ctx context.Context, restFn func() (*insightsREST, error)) *cobra.Command {
	var prune bool
	var source string
	cmd := &cobra.Command{
		Use:   "plan PATH...",
		Short: "Compare sources with the server and print what apply would change",
		Long: `Print one line for each document that would be created, updated or deleted, with the
differences an update would make, then a summary. Unchanged documents are counted only.
Exit code 0 means no changes, 2 means changes, 1 means an error. --prune also plans the
deletion of managed documents from this source that the sources no longer hold.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			set, err := ascode.ReadPaths(args)
			if err != nil {
				return fmt.Errorf("read sources: %w", err)
			}
			prunes, err := pruneFor(ctx, cmd, prune, source)
			if err != nil {
				return err
			}
			rest, err := restFn()
			if err != nil {
				return err
			}
			remote, err := rest.remote(ctx)
			if err != nil {
				return err
			}
			counts, err := writePlan(cmd.OutOrStdout(), ascode.Plan(set, remote, prunes))
			if err != nil {
				return fmt.Errorf("write plan: %w", err)
			}
			if counts.changed() > 0 {
				return exitCodeError{code: exitPlanChanges}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&prune, "prune", false, "Also plan deleting managed documents from this source that the sources no longer hold")
	cmd.Flags().StringVar(&source, "source", "", "Where these documents come from, recorded on each write (default: the git remote origin)")
	return cmd
}

// pruneFor is the prune a command plans with: nil unless pruning was asked for, else the
// CLI's manager and the resolved source.
func pruneFor(ctx context.Context, cmd *cobra.Command, prune bool, source string) (*ascode.Prune, error) {
	if !prune {
		return nil, nil
	}
	resolved, err := resolveSource(ctx, cmd.Flags().Changed("source"), source)
	if err != nil {
		return nil, err
	}
	return &ascode.Prune{Manager: insightsManager, Source: resolved}, nil
}

func applyInsightsCmd(ctx context.Context, restFn func() (*insightsREST, error)) *cobra.Command {
	var prune, adopt, dryRun bool
	var source string
	cmd := &cobra.Command{
		Use:   "apply PATH...",
		Short: "Check sources, then write what differs from the server",
		Long: `Check every document as a save does, print the plan, then write the creates and updates
in plan order, each naming the version the plan read. Writing stops at the first refusal,
and the output says what was written and what was not. --adopt takes over a document that
exists and is not managed, or one managed from another source. --prune then deletes managed
documents from this source that the sources no longer hold. --dry-run stops after the plan.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			resolved, err := resolveSource(ctx, cmd.Flags().Changed("source"), source)
			if err != nil {
				return err
			}
			set, err := readChecked(args, out)
			if err != nil {
				return err
			}
			rest, err := restFn()
			if err != nil {
				return err
			}
			remote, err := rest.remote(ctx)
			if err != nil {
				return err
			}
			var prunes *ascode.Prune
			if prune {
				prunes = &ascode.Prune{Manager: insightsManager, Source: resolved}
			}
			changes := ascode.Plan(set, remote, prunes)
			if _, err := writePlan(out, changes); err != nil {
				return fmt.Errorf("write plan: %w", err)
			}
			if dryRun {
				return nil
			}
			return applyChanges(ctx, rest, out, set, changes, managedHeaders(resolved, adopt))
		},
	}
	cmd.Flags().BoolVar(&prune, "prune", false, "Also delete managed documents from this source that the sources no longer hold")
	cmd.Flags().BoolVar(&adopt, "adopt", false, "Take over documents that exist and are not managed, or are managed from another source")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Print the plan and stop")
	cmd.Flags().StringVar(&source, "source", "", "Where these documents come from, recorded on each write (default: the git remote origin)")
	return cmd
}

// resolveSource is the source a command names: the flag when it was given, else the git
// remote origin of the working directory. Either must be 1 to 200 printable ASCII characters.
func resolveSource(ctx context.Context, flagged bool, source string) (string, error) {
	if !flagged {
		origin, err := originURL(ctx)
		if err != nil || origin == "" {
			return "", errors.New("no source: pass --source naming where these documents come from; the git remote origin could not be read")
		}
		source = origin
	}
	if err := checkSource(source); err != nil {
		return "", err
	}
	return source, nil
}

func checkSource(source string) error {
	if source == "" || len(source) > maxSourceLength {
		return fmt.Errorf("source must be 1 to %d characters", maxSourceLength)
	}
	for i := range len(source) {
		if c := source[i]; c < 0x20 || c > 0x7E {
			return fmt.Errorf("source must be printable ASCII; byte %d is not", i+1)
		}
	}
	return nil
}

// managedHeaders are the ownership headers a CLI write carries.
func managedHeaders(source string, adopt bool) http.Header {
	header := http.Header{}
	header.Set("Paprika-Managed-By", insightsManager)
	header.Set("Paprika-Managed-Source", source)
	if adopt {
		header.Set("Paprika-Managed-Adopt", "true")
	}
	return header
}

// readChecked reads the sources and checks every document as a save does. Any error
// finding stops it before anything is sent.
func readChecked(paths []string, out io.Writer) (ascode.Set, error) {
	set, err := ascode.ReadPaths(paths)
	if err != nil {
		return ascode.Set{}, fmt.Errorf("read sources: %w", err)
	}
	errorCount, err := writeFindings(out, set)
	if err != nil {
		return ascode.Set{}, fmt.Errorf("write findings: %w", err)
	}
	if errorCount > 0 {
		return ascode.Set{}, fmt.Errorf("%d errors found; nothing was sent", errorCount)
	}
	return set, nil
}

// writeFindings prints every finding in the format paprika-insights lint uses, and returns
// how many are errors.
func writeFindings(out io.Writer, set ascode.Set) (int, error) {
	pw := &linePrinter{w: out}
	errorCount := 0
	report := func(name string, findings []*insightsv1.CheckFinding) {
		for _, finding := range findings {
			if finding.GetSeverity() == insightsv1.Severity_SEVERITY_ERROR {
				errorCount++
			}
			pw.linef("%s", formatInsightsFinding(name, finding))
		}
	}
	for _, item := range set.Dashboards {
		report(item.Origin, insights.CheckDocument(item.Document))
	}
	for _, item := range set.SavedQueries {
		report(item.Origin, savedQueryFindings(item.Document))
	}
	return errorCount, pw.err
}

func savedQueryFindings(document json.RawMessage) []*insightsv1.CheckFinding {
	if err := insights.CheckSavedQuery(document); err != nil {
		return []*insightsv1.CheckFinding{{RuleId: "saved-query.invalid", Severity: insightsv1.Severity_SEVERITY_ERROR, Message: err.Error()}}
	}
	return nil
}

// formatInsightsFinding renders one finding on one line, as paprika-insights lint does.
func formatInsightsFinding(name string, finding *insightsv1.CheckFinding) string {
	pointer := finding.GetPointer()
	if pointer == "" {
		pointer = "(document)"
	}
	severity := strings.TrimPrefix(strings.ToLower(finding.GetSeverity().String()), "severity_")
	return fmt.Sprintf("%s: %s %s at %s: %s", checkwire.Printable(name), severity, checkwire.Printable(finding.GetRuleId()), checkwire.Printable(pointer), checkwire.Printable(finding.GetMessage()))
}

// planCounts tallies a plan by action.
type planCounts struct {
	create, update, remove, unchanged int
}

func (c planCounts) changed() int { return c.create + c.update + c.remove }

// writePlan prints each change that is not unchanged, its differences indented under it,
// and the summary line.
func writePlan(out io.Writer, changes []ascode.Change) (planCounts, error) {
	pw := &linePrinter{w: out}
	var counts planCounts
	for _, change := range changes {
		switch change.Action {
		case ascode.ActionCreate:
			counts.create++
		case ascode.ActionUpdate:
			counts.update++
		case ascode.ActionDelete:
			counts.remove++
		case ascode.ActionUnchanged:
			counts.unchanged++
			continue
		}
		pw.linef("%s %s", change.Action, changeLabel(change.Kind, change.ID))
		for _, difference := range change.Differences {
			pw.linef("  %s", difference)
		}
	}
	pw.linef("%d to create, %d to update, %d to delete, %d unchanged", counts.create, counts.update, counts.remove, counts.unchanged)
	return counts, pw.err
}

// changeLabel names a change's document as the plan prints it: "dashboard <id>" or "saved query <id>".
func changeLabel(kind, id string) string {
	return kindName(kind) + " " + id
}

// kindName is a kind as the output words it.
func kindName(kind string) string {
	if kind == kindSavedQuery {
		return "saved query"
	}
	return "dashboard"
}

// applyChanges writes the planned creates, updates and deletes in plan order. It stops at the
// first refusal and says what was written and what was not.
func applyChanges(ctx context.Context, rest *insightsREST, out io.Writer, set ascode.Set, changes []ascode.Change, managed http.Header) error {
	documents := make(map[string]json.RawMessage, len(set.Dashboards)+len(set.SavedQueries))
	for _, item := range set.Dashboards {
		documents[kindDashboard+"/"+item.ID] = item.Document
	}
	for _, item := range set.SavedQueries {
		documents[kindSavedQuery+"/"+item.ID] = item.Document
	}
	pending := writesIn(changes)
	pw := &linePrinter{w: out}
	written := 0
	for i := range pending {
		change := &pending[i]
		document := documents[change.Kind+"/"+change.ID]
		if err := applyChange(ctx, rest, change, document, managed); err != nil {
			pw.linef("refused %s: %s", changeLabel(change.Kind, change.ID), refusalText(err))
			for j := i + 1; j < len(pending); j++ {
				later := pending[j]
				pw.linef("not written: %s", changeLabel(later.Kind, later.ID))
			}
			pw.linef("%d written, %d not written", written, len(pending)-written)
			if pw.err != nil {
				return fmt.Errorf("write apply report: %w", pw.err)
			}
			return fmt.Errorf("apply stopped at the first refusal: %w", err)
		}
		verb := "wrote"
		if change.Action == ascode.ActionDelete {
			verb = "deleted"
		}
		pw.linef("%s %s", verb, changeLabel(change.Kind, change.ID))
		written++
	}
	pw.linef("%d written", written)
	return pw.err
}

func writesIn(changes []ascode.Change) []ascode.Change {
	var out []ascode.Change
	for _, change := range changes {
		if change.Action != ascode.ActionUnchanged {
			out = append(out, change)
		}
	}
	return out
}

func applyChange(ctx context.Context, rest *insightsREST, change *ascode.Change, document json.RawMessage, managed http.Header) error {
	if change.Action == ascode.ActionDelete {
		return rest.delete(ctx, change.Kind, change.ID, change.ETag, managed)
	}
	return rest.put(ctx, change.Kind, change.ID, document, change.ETag, managed)
}

// refusalText is the server's message for an answer of 400 or above, else the error text.
func refusalText(err error) string {
	var status *insightsStatusError
	if errors.As(err, &status) {
		return status.message
	}
	return err.Error()
}

func releaseInsightsCmd(ctx context.Context, restFn func() (*insightsREST, error)) *cobra.Command {
	var savedQuery bool
	cmd := &cobra.Command{
		Use:   "release ID...",
		Short: "Remove the managed record from dashboards or saved queries, leaving them as they are",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			kind := kindDashboard
			if savedQuery {
				kind = kindSavedQuery
			}
			rest, err := restFn()
			if err != nil {
				return err
			}
			pw := &linePrinter{w: cmd.OutOrStdout()}
			for _, id := range args {
				if err := rest.release(ctx, kind, id); err != nil {
					return err
				}
				pw.linef("released %s %s", kindName(kind), id)
			}
			return pw.err
		},
	}
	cmd.Flags().BoolVar(&savedQuery, "saved-query", false, "Release saved queries instead of dashboards")
	return cmd
}

// linePrinter writes lines and keeps the first write error, so a report is checked once.
type linePrinter struct {
	w   io.Writer
	err error
}

func (p *linePrinter) linef(format string, args ...any) {
	if p.err != nil {
		return
	}
	_, p.err = fmt.Fprintf(p.w, format+"\n", args...)
}
