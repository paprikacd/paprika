package observabilitygateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"connectrpc.com/connect"

	"github.com/benebsworth/paprika/internal/api/mcp"
	insightsv1 "github.com/benebsworth/paprika/internal/api/paprika/insights/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/insights"
	"github.com/benebsworth/paprika/internal/insights/ascode"
	"github.com/benebsworth/paprika/internal/insights/checkwire"
)

const (
	asCodeMaxSources       = 20
	asCodeMaxSourceBytes   = 2 << 20
	asCodeMaxConvertBytes  = 288 << 10
	asCodeMaxSourceName    = 200
	asCodeMaxRemote        = 200
	asCodeManager          = "mcp"
	asCodeKindDashboard    = "dashboard"
	asCodeKindSavedQuery   = "savedQuery"
	asCodeCollectionDashes = "dashboards"
	asCodeCollectionQuery  = "saved-queries"
)

const insightsConvertSchema = `{"type":"object","properties":{"source":{"type":"string","maxLength":294912,"description":"The source text, a dashboard or a bundle. Requires from."},"id":` + insightsIDSchema + `,"from":{"enum":["json","yaml"],"description":"Form of source. Required with source."},"to":{"enum":["json","yaml","typescript","terraform"],"description":"typescript writes a program for paprika-insights synth; terraform writes resources for the Paprika Terraform provider. This tool never runs either."}},"required":["to"],"oneOf":[{"required":["source","from"],"not":{"required":["id"]}},{"required":["id"],"not":{"required":["source"]}}],"additionalProperties":false}`

const insightsAsCodeSourceSchema = `{"type":"object","properties":{"name":{"type":"string","minLength":1,"maxLength":200,"description":"Names the source in messages."},"text":{"type":"string","maxLength":2097152},"format":{"enum":["json","yaml"]}},"required":["name","text","format"],"additionalProperties":false}`

const insightsAsCodePruneSchema = `{"type":"object","properties":{"source":{"type":"string","minLength":1,"maxLength":200,"description":"Only documents managed by mcp from exactly this source may be deleted."}},"required":["source"],"additionalProperties":false}`

const insightsPlanSchema = `{"type":"object","properties":{"sources":{"type":"array","minItems":1,"maxItems":20,"items":` + insightsAsCodeSourceSchema + `},"prune":` + insightsAsCodePruneSchema + `},"required":["sources"],"additionalProperties":false}`

const insightsApplySchema = `{"type":"object","properties":{"sources":{"type":"array","minItems":1,"maxItems":20,"items":` + insightsAsCodeSourceSchema + `},"prune":` + insightsAsCodePruneSchema + `,"etags":{"type":"object","description":"The ETag each change was planned against, keyed by kind and id, for example dashboard/checkout-health. Required for every update and delete; a create has none.","additionalProperties":{"type":"string","maxLength":128}},"source":{"type":"string","minLength":1,"maxLength":200,"description":"Marks the documents this apply writes as managed by mcp from this source."},"adopt":{"type":"boolean","description":"Takes over documents managed from another source. Needs source."}},"required":["sources"],"additionalProperties":false}`

const insightsReleaseSchema = `{"type":"object","properties":{"id":` + insightsIDSchema + `,"kind":{"enum":["dashboard","savedQuery"],"description":"Default dashboard."}},"required":["id"],"additionalProperties":false}`

const insightsConvertDescription = "Convert a dashboard between JSON, YAML, TypeScript and Terraform. Give source with from (json or yaml), or the id of a saved dashboard; to is json, yaml, typescript or terraform. A source may place widgets in rows, which compile to explicit layouts. A typescript or terraform output is never run or read here. Returns the output and the counts of dashboards and saved queries. Runs no queries and saves nothing. Read-only."

const insightsPlanDescription = "Compare dashboard and saved-query sources with the server without saving. Each source is a name, its text and its format (json or yaml); at most 20 sources and 2 MiB in all. Returns each change (create, update, unchanged, or delete when prune.source is given, for documents managed by mcp from that source) with the ETag the plan read and the differences, a summary, and check findings for each document. Read-only; needs paprika:observe."

const insightsApplyDescription = "Apply sources to the server: write planned creates and updates in plan order, then prune deletes. Refuses the whole apply on any error finding, or when an etags entry (dashboard/<id> or savedQuery/<id>, from plan_dashboards) is not the server's current ETag, and writes nothing then. Stops at the first refused write and reports what was written, the refusal and what was not. With source, the documents written are marked managed by mcp from that source; adopt takes over documents managed elsewhere. Without source the saves are ordinary. Needs paprika:insights:write."

const insightsReleaseDescription = "Remove the ownership record of a dashboard or saved query, so it is an ordinary document again and ordinary saves, including the console's, are allowed. The document itself is unchanged. Needs paprika:insights:write and Insights write permission."

// insightsAsCodeTools are the four tools that move dashboards between sources and the server. Convert and plan
// only read; apply and release write, through the same client calls as every other authoring tool.
func insightsAsCodeTools(c *InsightsAuthoringClient) []mcp.Tool {
	return []mcp.Tool{
		{Name: "convert_dashboard", Description: insightsConvertDescription, Scope: mcp.ScopeObserve, InputSchema: json.RawMessage(insightsConvertSchema), Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, raw json.RawMessage) (any, error) {
			args, err := decodeInsightsToolArgs[insightsConvertArgs](raw)
			if err != nil {
				return nil, err
			}
			return c.convertAsCode(ctx, args)
		}},
		{Name: "plan_dashboards", Description: insightsPlanDescription, Scope: mcp.ScopeObserve, InputSchema: json.RawMessage(insightsPlanSchema), Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, raw json.RawMessage) (any, error) {
			args, err := decodeInsightsToolArgs[insightsPlanArgs](raw)
			if err != nil {
				return nil, err
			}
			return c.planAsCodeResult(ctx, args)
		}},
		{Name: "apply_dashboards", Description: insightsApplyDescription, Scope: mcp.ScopeInsightsWrite, InputSchema: json.RawMessage(insightsApplySchema), Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, raw json.RawMessage) (any, error) {
			args, err := decodeInsightsToolArgs[insightsApplyArgs](raw)
			if err != nil {
				return nil, err
			}
			return c.applyAsCode(ctx, args)
		}},
		{Name: "release_dashboard", Description: insightsReleaseDescription, Scope: mcp.ScopeInsightsWrite, InputSchema: json.RawMessage(insightsReleaseSchema), Invoke: func(ctx context.Context, _ v1connect.PaprikaServiceClient, raw json.RawMessage) (any, error) {
			args, err := decodeInsightsToolArgs[insightsReleaseArgs](raw)
			if err != nil {
				return nil, err
			}
			return c.releaseAsCode(ctx, args)
		}},
	}
}

type insightsConvertArgs struct {
	Source *string `json:"source,omitempty"`
	ID     string  `json:"id,omitempty"`
	From   string  `json:"from,omitempty"`
	To     string  `json:"to"`
}

type asCodeSourceArg struct {
	Name   string `json:"name"`
	Text   string `json:"text"`
	Format string `json:"format"`
}

type asCodePruneArg struct {
	Source string `json:"source"`
}

type insightsPlanArgs struct {
	Sources []asCodeSourceArg `json:"sources"`
	Prune   *asCodePruneArg   `json:"prune,omitempty"`
}

type insightsApplyArgs struct {
	insightsPlanArgs
	ETags  map[string]string `json:"etags,omitempty"`
	Source *string           `json:"source,omitempty"`
	Adopt  bool              `json:"adopt,omitempty"`
}

type insightsReleaseArgs struct {
	ID   string `json:"id"`
	Kind string `json:"kind,omitempty"`
}

// insightsOwnershipRecord is the server's record of a managed document, as its listings carry it.
type insightsOwnershipRecord struct {
	Manager string `json:"manager"`
	Source  string `json:"source"`
}

// asCodeListing is a list answer. Dashboards and Queries are the summaries of the two collections; Managed holds
// the records of both.
type asCodeListing struct {
	Dashboards []struct {
		ID string `json:"id"`
	} `json:"dashboards"`
	Queries []struct {
		ID string `json:"id"`
	} `json:"queries"`
	Managed map[string]insightsOwnershipRecord `json:"managed"`
}

type asCodeSummary struct {
	Create    int `json:"create"`
	Update    int `json:"update"`
	Unchanged int `json:"unchanged"`
	Delete    int `json:"delete"`
}

type asCodePlanResult struct {
	Changes []ascode.Change `json:"changes"`
	Summary asCodeSummary   `json:"summary"`
}

type asCodeConverted struct {
	Output       string `json:"output"`
	Dashboards   int    `json:"dashboards"`
	SavedQueries int    `json:"savedQueries"`
}

type asCodeEntry struct {
	Kind   string        `json:"kind"`
	ID     string        `json:"id"`
	Action ascode.Action `json:"action"`
}

type asCodeRefusal struct {
	Kind    string        `json:"kind"`
	ID      string        `json:"id"`
	Action  ascode.Action `json:"action"`
	Message string        `json:"message"`
}

type asCodeApplied struct {
	Summary    asCodeSummary  `json:"summary"`
	Written    []asCodeEntry  `json:"written"`
	Refused    *asCodeRefusal `json:"refused"`
	NotWritten []asCodeEntry  `json:"notWritten"`
}

type asCodeReleased struct {
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Released bool   `json:"released"`
}

// asCodePlanned is one plan: the local sources read into a set, what each document would do, and the findings.
type asCodePlanned struct {
	local   ascode.Set
	changes []ascode.Change
	report  *insightsv1.CheckReport
}

func (c *InsightsAuthoringClient) convertAsCode(ctx context.Context, args insightsConvertArgs) (any, error) {
	to, err := ascode.ParseFormat(args.To)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("to must be json, yaml, typescript or terraform"))
	}
	set, err := c.convertSet(ctx, args)
	if err != nil {
		return nil, err
	}
	output, err := asCodeOutput(set, to)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("dashboard conversion failed"))
	}
	return checkResult(asCodeConverted{Output: string(output), Dashboards: len(set.Dashboards), SavedQueries: len(set.SavedQueries)}, nil)
}

// convertSet reads the one thing a conversion names: a source in its form, or a saved dashboard, whose stored
// document is converted and whose from is ignored.
func (c *InsightsAuthoringClient) convertSet(ctx context.Context, args insightsConvertArgs) (ascode.Set, error) {
	hasSource, hasID := args.Source != nil, args.ID != ""
	if hasSource == hasID {
		return ascode.Set{}, connect.NewError(connect.CodeInvalidArgument, errors.New("convert_dashboard takes exactly one of source or id"))
	}
	if hasID {
		if !insightsDocumentID.MatchString(args.ID) {
			return ascode.Set{}, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid document ID"))
		}
		stored, err := c.get(ctx, asCodeCollectionDashes, args.ID)
		if err != nil {
			return ascode.Set{}, err
		}
		return ascode.Set{Dashboards: []ascode.Item{{ID: args.ID, Origin: args.ID, Document: stored.Document}}}, nil
	}
	if len(*args.Source) > asCodeMaxConvertBytes {
		return ascode.Set{}, connect.NewError(connect.CodeInvalidArgument, errors.New("source exceeds 288 KiB"))
	}
	from, err := ascode.ParseFormat(args.From)
	if err != nil {
		return ascode.Set{}, connect.NewError(connect.CodeInvalidArgument, errors.New("from must be json or yaml"))
	}
	set, err := ascode.ParseSource("source", []byte(*args.Source), from)
	if err != nil {
		return ascode.Set{}, connect.NewError(connect.CodeInvalidArgument, err)
	}
	return set, nil
}

// asCodeOutput writes one dashboard as itself and anything else as the bundle envelope, as the convert endpoint does.
func asCodeOutput(set ascode.Set, to ascode.Format) ([]byte, error) {
	document := set.Envelope()
	if len(set.Dashboards) == 1 && len(set.SavedQueries) == 0 {
		document = set.Dashboards[0].Document
	}
	out, err := ascode.Print(document, to)
	if err != nil {
		return nil, fmt.Errorf("print: %w", err)
	}
	return out, nil
}

func (c *InsightsAuthoringClient) planAsCodeResult(ctx context.Context, args insightsPlanArgs) (any, error) {
	planned, err := c.planAsCode(ctx, args)
	if err != nil {
		return nil, err
	}
	return checkResult(asCodePlanResult{Changes: nonNilChanges(planned.changes), Summary: summarizeChanges(planned.changes)}, planned.report)
}

// planAsCode reads the sources and the server, then plans. It writes nothing.
func (c *InsightsAuthoringClient) planAsCode(ctx context.Context, args insightsPlanArgs) (asCodePlanned, error) {
	local, err := readAsCodeSources(args.Sources)
	if err != nil {
		return asCodePlanned{}, err
	}
	var prune *ascode.Prune
	if args.Prune != nil {
		if checkAsCodeSource(args.Prune.Source) != nil {
			return asCodePlanned{}, connect.NewError(connect.CodeInvalidArgument, errors.New("prune.source must be 1 to 200 printable ASCII characters"))
		}
		prune = &ascode.Prune{Manager: asCodeManager, Source: args.Prune.Source}
	}
	remote, err := c.asCodeRemote(ctx)
	if err != nil {
		return asCodePlanned{}, err
	}
	return asCodePlanned{local: local, changes: ascode.Plan(local, remote, prune), report: asCodeFindingsReport(asCodeFindings(local))}, nil
}

// readAsCodeSources parses each source and merges them into one set. The same id in two sources is refused,
// naming both, because a server document can only come from one of them.
func readAsCodeSources(sources []asCodeSourceArg) (ascode.Set, error) {
	if len(sources) == 0 || len(sources) > asCodeMaxSources {
		return ascode.Set{}, connect.NewError(connect.CodeInvalidArgument, errors.New("sources must hold 1 to 20 sources"))
	}
	var set ascode.Set
	total := 0
	for _, source := range sources {
		total += len(source.Text)
		if total > asCodeMaxSourceBytes {
			return ascode.Set{}, connect.NewError(connect.CodeInvalidArgument, errors.New("sources exceed 2 MiB in all"))
		}
		if source.Name == "" || len(source.Name) > asCodeMaxSourceName {
			return ascode.Set{}, connect.NewError(connect.CodeInvalidArgument, errors.New("each source needs a name of 1 to 200 characters"))
		}
		format, err := ascode.ParseFormat(source.Format)
		if err != nil {
			return ascode.Set{}, connect.NewError(connect.CodeInvalidArgument, errors.New("format must be json or yaml"))
		}
		parsed, err := ascode.ParseSource(source.Name, []byte(source.Text), format)
		if err != nil {
			return ascode.Set{}, connect.NewError(connect.CodeInvalidArgument, err)
		}
		if err := mergeAsCodeSet(&set, parsed); err != nil {
			return ascode.Set{}, err
		}
	}
	return set, nil
}

func mergeAsCodeSet(into *ascode.Set, from ascode.Set) error {
	for _, item := range from.Dashboards {
		if other, found := findAsCodeItem(into.Dashboards, item.ID); found {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("dashboard %q is defined by %s and %s", item.ID, other, item.Origin))
		}
		into.Dashboards = append(into.Dashboards, item)
	}
	for _, item := range from.SavedQueries {
		if other, found := findAsCodeItem(into.SavedQueries, item.ID); found {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("saved query %q is defined by %s and %s", item.ID, other, item.Origin))
		}
		into.SavedQueries = append(into.SavedQueries, item)
	}
	return nil
}

// findAsCodeItem returns the origin of the item with id, if one is listed.
func findAsCodeItem(items []ascode.Item, id string) (string, bool) {
	for _, item := range items {
		if item.ID == id {
			return item.Origin, true
		}
	}
	return "", false
}

// asCodeFindings runs the same checks the saves run, on each local document. Each message names its document, as
// the findings carry no id of their own.
func asCodeFindings(set ascode.Set) []*insightsv1.CheckFinding {
	var findings []*insightsv1.CheckFinding
	for _, item := range set.Dashboards {
		for _, finding := range insights.CheckDocument(item.Document) {
			finding.Message = fmt.Sprintf("%s %s: %s", asCodeKindDashboard, item.ID, finding.Message)
			findings = append(findings, finding)
		}
	}
	for _, item := range set.SavedQueries {
		if err := insights.CheckSavedQuery(item.Document); err != nil {
			findings = append(findings, &insightsv1.CheckFinding{RuleId: "saved-query-schema", Severity: insightsv1.Severity_SEVERITY_ERROR, Source: insightsv1.Source_SOURCE_SCHEMA, Message: fmt.Sprintf("saved query %s: %s", item.ID, err.Error())})
		}
	}
	return findings
}

// asCodeFindingsReport renders findings as one check report, bounded as every report is.
func asCodeFindingsReport(findings []*insightsv1.CheckFinding) *insightsv1.CheckReport {
	bounded := make([]*insightsv1.CheckFinding, 0, len(findings))
	for _, finding := range findings {
		bounded = append(bounded, checkwire.Bound(finding))
	}
	report := &insightsv1.CheckReport{Total: checkwire.Count(len(bounded))}
	for _, finding := range bounded {
		if len(report.Issues) < checkwire.MaxIssues {
			report.Issues = append(report.Issues, finding)
		}
	}
	counts := checkwire.CountSeverities(bounded)
	report.ErrorCount, report.WarningCount, report.InfoCount = counts.Errors, counts.Warnings, counts.Infos
	report.Truncated = report.GetTotal() > checkwire.Count(len(report.Issues))
	return report
}

// asCodeRemote reads the server's dashboards and saved queries: the two lists for the records, then one read for
// each document's body and ETag. A server holding more documents than a plan can compare is refused.
func (c *InsightsAuthoringClient) asCodeRemote(ctx context.Context) (ascode.Remote, error) {
	dashboards, err := c.asCodeList(ctx, asCodeCollectionDashes)
	if err != nil {
		return ascode.Remote{}, err
	}
	queries, err := c.asCodeList(ctx, asCodeCollectionQuery)
	if err != nil {
		return ascode.Remote{}, err
	}
	if len(dashboards.Dashboards)+len(queries.Queries) > asCodeMaxRemote {
		return ascode.Remote{}, connect.NewError(connect.CodeFailedPrecondition, errors.New("the server holds more than 200 dashboards and saved queries, more than a plan here compares"))
	}
	dashboardItems, err := c.asCodeRead(ctx, asCodeCollectionDashes, dashboards)
	if err != nil {
		return ascode.Remote{}, err
	}
	queryItems, err := c.asCodeRead(ctx, asCodeCollectionQuery, queries)
	if err != nil {
		return ascode.Remote{}, err
	}
	return ascode.Remote{Dashboards: dashboardItems, SavedQueries: queryItems}, nil
}

func (c *InsightsAuthoringClient) asCodeList(ctx context.Context, collection string) (asCodeListing, error) {
	body, err := c.list(ctx, collection, "", "")
	if err != nil {
		return asCodeListing{}, err
	}
	var listing asCodeListing
	if err := json.Unmarshal(body, &listing); err != nil {
		return asCodeListing{}, connect.NewError(connect.CodeInternal, errors.New("insights returned an invalid list"))
	}
	return listing, nil
}

// asCodeRead reads each listed document of one collection with its ETag and its record.
func (c *InsightsAuthoringClient) asCodeRead(ctx context.Context, collection string, listing asCodeListing) (map[string]ascode.RemoteItem, error) {
	ids := make([]string, 0, len(listing.Dashboards)+len(listing.Queries))
	for _, item := range listing.Dashboards {
		ids = append(ids, item.ID)
	}
	for _, item := range listing.Queries {
		ids = append(ids, item.ID)
	}
	items := make(map[string]ascode.RemoteItem, len(ids))
	for _, id := range ids {
		stored, err := c.get(ctx, collection, id)
		if err != nil {
			return nil, err
		}
		record := listing.Managed[id]
		items[id] = ascode.RemoteItem{Document: stored.Document, ETag: stored.ETag, Manager: record.Manager, Source: record.Source}
	}
	return items, nil
}

// applyAsCode plans, refuses on any error finding or any ETag the server no longer holds, then writes in plan
// order. Nothing is written before both checks pass.
func (c *InsightsAuthoringClient) applyAsCode(ctx context.Context, args insightsApplyArgs) (any, error) {
	if args.Source != nil && checkAsCodeSource(*args.Source) != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("source must be 1 to 200 printable ASCII characters"))
	}
	if args.Source == nil && args.Adopt {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("adopt needs a source"))
	}
	planned, err := c.planAsCode(ctx, args.insightsPlanArgs)
	if err != nil {
		return nil, err
	}
	if count := planned.report.GetErrorCount(); count > 0 {
		refusal := connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("apply refused: %d error findings; fix them and plan again", count))
		if detail, detailErr := connect.NewErrorDetail(planned.report); detailErr == nil {
			refusal.AddDetail(detail)
		}
		return nil, refusal
	}
	if moved := movedAsCodeDocuments(planned.changes, args.ETags); len(moved) > 0 {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("documents changed since the plan, so nothing was written: %s; plan again", strings.Join(moved, ", ")))
	}
	return checkResult(c.writeAsCode(ctx, args, &planned), planned.report)
}

// movedAsCodeDocuments names the documents whose server version is not the one the caller planned against. A
// create must have no ETag; an update or delete must carry the ETag the server holds now.
func movedAsCodeDocuments(changes []ascode.Change, etags map[string]string) []string {
	var moved []string
	for _, change := range changes {
		key := change.Kind + "/" + change.ID
		switch change.Action {
		case ascode.ActionCreate:
			if etags[key] != "" {
				moved = append(moved, key)
			}
		case ascode.ActionUpdate, ascode.ActionDelete:
			if etags[key] != change.ETag {
				moved = append(moved, key)
			}
		case ascode.ActionUnchanged:
		}
	}
	return moved
}

// writeAsCode writes each planned change in order and stops at the first refusal. Its ownership headers are the
// source's, and prune deletes carry the prune source as their record.
func (c *InsightsAuthoringClient) writeAsCode(ctx context.Context, args insightsApplyArgs, planned *asCodePlanned) asCodeApplied {
	documents := asCodeDocuments(planned.local)
	writes := managedAsCodeHeaders(args.Source, args.Adopt)
	var deletes http.Header
	if args.Prune != nil {
		deletes = managedAsCodeHeaders(&args.Prune.Source, false)
	}
	pending := make([]ascode.Change, 0, len(planned.changes))
	for _, change := range planned.changes {
		if change.Action != ascode.ActionUnchanged {
			pending = append(pending, change)
		}
	}
	applied := asCodeApplied{Summary: summarizeChanges(planned.changes), Written: []asCodeEntry{}, NotWritten: []asCodeEntry{}}
	for i, change := range pending {
		if err := c.applyAsCodeChange(ctx, &pending[i], documents, writes, deletes); err != nil {
			applied.Refused = &asCodeRefusal{Kind: change.Kind, ID: change.ID, Action: change.Action, Message: asCodeMessage(err)}
			for _, later := range pending[i+1:] {
				applied.NotWritten = append(applied.NotWritten, asCodeEntry{Kind: later.Kind, ID: later.ID, Action: later.Action})
			}
			return applied
		}
		applied.Written = append(applied.Written, asCodeEntry{Kind: change.Kind, ID: change.ID, Action: change.Action})
	}
	return applied
}

func (c *InsightsAuthoringClient) applyAsCodeChange(ctx context.Context, change *ascode.Change, documents map[string]json.RawMessage, writes, deletes http.Header) error {
	collection := asCodeCollection(change.Kind)
	switch change.Action {
	case ascode.ActionCreate, ascode.ActionUpdate:
		args := &insightsWriteArgs{insightsAuthoringArgs: insightsAuthoringArgs{Document: documents[change.Kind+"/"+change.ID], ETag: change.ETag}}
		_, err := c.putWith(ctx, collection, args, change.Action == ascode.ActionCreate, writes)
		return err
	case ascode.ActionDelete:
		return c.deleteDocument(ctx, collection, change.ID, change.ETag, deletes)
	case ascode.ActionUnchanged:
	}
	return nil
}

// deleteDocument deletes one document at the ETag the plan read. The ownership headers are the prune's.
func (c *InsightsAuthoringClient) deleteDocument(ctx context.Context, collection, id, etag string, managed http.Header) error {
	if !insightsDocumentETag.MatchString(etag) {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("delete requires the planned ETag"))
	}
	headers := make(http.Header, len(managed)+1)
	for name, values := range managed {
		headers[name] = values
	}
	headers.Set("If-Match", etag)
	_, _, err := c.requestAuthorized(ctx, http.MethodDelete, collection+"/"+id, nil, headers, true, 2<<20)
	c.auditAction(ctx, collection, id, "delete", err)
	return err
}

func (c *InsightsAuthoringClient) releaseAsCode(ctx context.Context, args insightsReleaseArgs) (any, error) {
	kind := args.Kind
	if kind == "" {
		kind = asCodeKindDashboard
	}
	collection := asCodeCollection(kind)
	if collection == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("kind must be dashboard or savedQuery"))
	}
	if !insightsDocumentID.MatchString(args.ID) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid document ID"))
	}
	_, _, err := c.requestAuthorized(ctx, http.MethodDelete, collection+"/"+args.ID+"/ownership", nil, nil, true, 2<<20)
	c.auditAction(ctx, collection, args.ID, "release", err)
	if err != nil {
		return nil, err
	}
	return checkResult(asCodeReleased{Kind: kind, ID: args.ID, Released: true}, nil)
}

// managedAsCodeHeaders are the ownership headers of a write from a source. Nil means an ordinary save.
func managedAsCodeHeaders(source *string, adopt bool) http.Header {
	if source == nil {
		return nil
	}
	headers := make(http.Header, 3)
	headers.Set("Paprika-Managed-By", asCodeManager)
	headers.Set("Paprika-Managed-Source", *source)
	if adopt {
		headers.Set("Paprika-Managed-Adopt", "true")
	}
	return headers
}

func asCodeCollection(kind string) string {
	switch kind {
	case asCodeKindDashboard:
		return asCodeCollectionDashes
	case asCodeKindSavedQuery:
		return asCodeCollectionQuery
	}
	return ""
}

// asCodeDocuments indexes the local documents by kind and id, the keys the etags map uses.
func asCodeDocuments(set ascode.Set) map[string]json.RawMessage {
	documents := make(map[string]json.RawMessage, len(set.Dashboards)+len(set.SavedQueries))
	for _, item := range set.Dashboards {
		documents[asCodeKindDashboard+"/"+item.ID] = item.Document
	}
	for _, item := range set.SavedQueries {
		documents[asCodeKindSavedQuery+"/"+item.ID] = item.Document
	}
	return documents
}

// checkAsCodeSource accepts one to 200 printable ASCII characters, the same rule the server applies to the header.
func checkAsCodeSource(source string) error {
	if source == "" || len(source) > asCodeMaxSourceName {
		return errors.New("source length")
	}
	for i := range len(source) {
		if c := source[i]; c < 0x20 || c > 0x7E {
			return errors.New("source is not printable ASCII")
		}
	}
	return nil
}

func summarizeChanges(changes []ascode.Change) asCodeSummary {
	var summary asCodeSummary
	for _, change := range changes {
		switch change.Action {
		case ascode.ActionCreate:
			summary.Create++
		case ascode.ActionUpdate:
			summary.Update++
		case ascode.ActionUnchanged:
			summary.Unchanged++
		case ascode.ActionDelete:
			summary.Delete++
		}
	}
	return summary
}

func nonNilChanges(changes []ascode.Change) []ascode.Change {
	if changes == nil {
		return []ascode.Change{}
	}
	return changes
}

// asCodeMessage is the text a refused write gives an agent: the service's own message for a connect error.
func asCodeMessage(err error) string {
	var connectErr *connect.Error
	if errors.As(err, &connectErr) {
		return connectErr.Message()
	}
	return err.Error()
}
