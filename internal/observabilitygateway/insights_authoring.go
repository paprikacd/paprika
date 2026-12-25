package observabilitygateway

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/api/mcp"
	insightsv1 "github.com/benebsworth/paprika/internal/api/paprika/insights/v1"
	"github.com/benebsworth/paprika/internal/audit"
	"github.com/benebsworth/paprika/internal/insights/checkwire"
	"github.com/benebsworth/paprika/internal/insights/revisionsource"
)

var insightsDocumentID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,79}$`)
var insightsDocumentETag = regexp.MustCompile(`^"[a-f0-9]{64}"$`)

// InsightsAuthoringClient uses the same authenticated HTTP proxy as the UI.
// It never talks to the storage service with an unguarded service credential.
// Every call retains the human identity, exact groups, and Insights RBAC checks.
type InsightsAuthoringClient struct {
	client    *http.Client
	secret    []byte
	publicURL string
	auditor   audit.Auditor
	renderer  *dashboardPreviewRenderer
}

func NewInsightsAuthoringClient(handler http.Handler, secret []byte, publicURL string, auditor audit.Auditor) (*InsightsAuthoringClient, error) {
	if handler == nil || len(secret) == 0 {
		return nil, errors.New("insights authoring requires an authenticated proxy and signing secret")
	}
	u, err := url.Parse(publicURL)
	if err != nil || strings.Contains(publicURL, "#") || !validInsightsPublicURL(u) {
		return nil, errors.New("insights authoring requires an HTTP(S) public origin")
	}
	if auditor == nil {
		auditor = audit.NoopAuditor{}
	}
	return &InsightsAuthoringClient{client: &http.Client{Transport: mcp.NewInProcessTransport(handler), Timeout: 28 * time.Second}, secret: append([]byte{}, secret...), publicURL: strings.TrimSuffix(publicURL, "/"), auditor: auditor}, nil
}

func validInsightsPublicURL(u *url.URL) bool {
	return u.Hostname() != "" && (u.Scheme == "http" || u.Scheme == "https") && u.User == nil && !u.ForceQuery && u.RawQuery == "" && u.Fragment == "" && (u.Path == "" || u.Path == "/")
}

type insightsDocumentResult struct {
	Document json.RawMessage `json:"document"`
	ETag     string          `json:"etag"`
	UIURL    string          `json:"uiUrl"`
	// Checks is the warnings report of a successful save. It is returned beside
	// the document, never inside it, so an agent cannot re-PUT it.
	Checks *insightsv1.CheckReport `json:"-"`
	// Placements reports where each widget_edits add landed on the saved grid. Only a patch sets it.
	Placements []insightsPlacement `json:"placements,omitempty"`
}

type insightsAuthoringArgs struct {
	ID         string          `json:"id,omitempty"`
	ProviderID string          `json:"provider_id,omitempty"` //nolint:tagliatelle // MCP arguments use snake_case.
	Document   json.RawMessage `json:"document,omitempty"`
	ETag       string          `json:"etag,omitempty"`
}

// insightsWriteArgs are the arguments of a create or update. Only a write takes a message, so the other authoring
// tools keep rejecting it as an unknown field.
type insightsWriteArgs struct {
	insightsAuthoringArgs
	// Message is the optional note a dashboard save records with its revision. Saved queries have no revisions.
	Message string `json:"message,omitempty"`
}

func decodeInsightsAuthoringArgs(raw json.RawMessage) (insightsAuthoringArgs, error) {
	var args insightsAuthoringArgs
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&args); err != nil {
		return args, insightsDecodeArgsError(err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("expected one argument object"))
	}
	return args, nil
}

// insightsDecodeArgsError turns a JSON decode failure into an actionable, safe
// CodeInvalidArgument naming the bad field or syntax problem without echoing
// arbitrary caller values.
func insightsDecodeArgsError(err error) error {
	if err == nil {
		return nil
	}
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		if typeErr.Field != "" {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid Insights tool arguments: field %q has wrong type (%s)", typeErr.Field, typeErr.Value))
		}
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid Insights tool arguments: expected JSON object, got %s", typeErr.Value))
	}
	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid Insights tool arguments: malformed JSON at byte %d", syntaxErr.Offset))
	}
	msg := err.Error()
	if strings.HasPrefix(msg, "json: unknown field ") && len(msg) <= 120 {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid Insights tool arguments: %s", strings.TrimPrefix(msg, "json: ")))
	}
	return connect.NewError(connect.CodeInvalidArgument, errors.New("invalid Insights tool arguments"))
}

func (c *InsightsAuthoringClient) credential(ctx context.Context, write bool) (string, error) {
	p := auth.PrincipalFromContext(ctx)
	if p == nil || p.Subject == "" {
		return "", connect.NewError(connect.CodeUnauthenticated, errors.New("authenticated authoring principal required"))
	}
	if !principalObserves(p) {
		return "", connect.NewError(connect.CodePermissionDenied, errors.New("paprika:observe is required for Insights authoring"))
	}
	if write && !hasInsightsWriteScope(p) {
		return "", connect.NewError(connect.CodePermissionDenied, errors.New("paprika:insights:write is required"))
	}
	credential, err := auth.IssueTokenWithOptions(auth.TokenOptions{Subject: p.Subject, Email: p.Email, EmailVerified: p.EmailVerified, Name: p.Name, Groups: append([]string{}, p.Groups...), Agent: cmp.Or(p.Agent, "agent"), Audience: auth.ConsoleAPIAudience, Issuer: c.publicURL, TTL: 30 * time.Second, Secret: c.secret})
	if err != nil {
		return "", connect.NewError(connect.CodeInternal, errors.New("could not authorize Insights request"))
	}
	return credential, nil
}

func hasInsightsWriteScope(p *auth.Principal) bool {
	for _, scope := range p.Scopes {
		if scope == string(mcp.ScopeInsightsWrite) {
			return true
		}
	}
	return false
}

func (c *InsightsAuthoringClient) request(ctx context.Context, method, path string, document json.RawMessage, headers http.Header) (body json.RawMessage, tag string, err error) {
	return c.requestAuthorized(ctx, method, path, document, headers, method != http.MethodGet, 2<<20)
}

// requestAuthorized keeps the action explicit for read-only POST operations.
// Its callers use fixed routes; arbitrary authoring routes cannot opt into read access.
func (c *InsightsAuthoringClient) requestAuthorized(ctx context.Context, method, path string, document json.RawMessage, headers http.Header, write bool, limit int64) (body json.RawMessage, tag string, err error) {
	body, responseHeader, err := c.send(ctx, method, path, document, headers, write, limit)
	if err != nil {
		return nil, "", err
	}
	return body, responseHeader.Get("ETag"), nil
}

// send performs one authorized call and returns the response headers beside the body, for the calls whose
// response names a revision. Every write is marked as an MCP write, so the revision it records names this source.
func (c *InsightsAuthoringClient) send(ctx context.Context, method, path string, document json.RawMessage, headers http.Header, write bool, limit int64) (json.RawMessage, http.Header, error) {
	credential, err := c.credential(ctx, write)
	if err != nil {
		return nil, nil, err
	}
	if write {
		ctx = revisionsource.With(ctx, revisionsource.MCP)
	}
	// The origin is deliberately synthetic: this transport calls only the injected proxy.
	req, err := http.NewRequestWithContext(ctx, method, "http://insights.in-process/api/insights/"+path, bytes.NewReader(document))
	if err != nil {
		return nil, nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid Insights request"))
	}
	req.Header = headers.Clone()
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	req.Header.Set("Authorization", "Bearer "+credential)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req) // #nosec G704 -- Fixed in-process origin and injected transport; no caller-selected network destination.
	if err != nil {
		return nil, nil, insightsTransportError(ctx)
	}
	return readInsightsResponseLimit(ctx, resp, limit)
}

func readInsightsResponseLimit(ctx context.Context, resp *http.Response, limit int64) (payload json.RawMessage, header http.Header, err error) {
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	closeErr := resp.Body.Close()
	if readErr != nil || closeErr != nil {
		return nil, nil, insightsOrTransportError(ctx, connect.NewError(connect.CodeUnavailable, errors.New("insights response could not be read")))
	}
	if int64(len(body)) > limit {
		return nil, nil, connect.NewError(connect.CodeResourceExhausted, errors.New("insights response exceeds its size limit"))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, insightsHTTPStatusError(ctx, resp.StatusCode, body, resp.Header)
	}
	// A release answers 204 with no body, which is not JSON and has nothing to pass on.
	if resp.StatusCode == http.StatusNoContent && len(body) == 0 {
		return nil, resp.Header, nil
	}
	if !json.Valid(body) {
		return nil, nil, insightsOrTransportError(ctx, connect.NewError(connect.CodeInternal, errors.New("insights returned invalid JSON")))
	}
	return body, resp.Header, nil
}

func insightsOrTransportError(ctx context.Context, fallback error) error {
	if ctx.Err() != nil {
		return insightsTransportError(ctx)
	}
	return fallback
}

func insightsHTTPStatusError(ctx context.Context, status int, body []byte, headers http.Header) error {
	if status >= http.StatusInternalServerError && ctx.Err() != nil {
		return insightsTransportError(ctx)
	}
	return insightsStatusError(status, body, headers)
}

func insightsTransportError(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return connect.NewError(connect.CodeCanceled, errors.New("insights request canceled"))
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return connect.NewError(connect.CodeDeadlineExceeded, errors.New("insights request timed out"))
	}
	return connect.NewError(connect.CodeUnavailable, errors.New("insights service is unavailable"))
}

type insightsHTTPFailure struct {
	code    connect.Code
	message string
}

var insightsHTTPFailures = map[int]insightsHTTPFailure{
	http.StatusBadRequest:            {connect.CodeInvalidArgument, "invalid Insights document"},
	http.StatusUnauthorized:          {connect.CodeUnauthenticated, "insights authentication required"},
	http.StatusForbidden:             {connect.CodePermissionDenied, "insights permission denied"},
	http.StatusNotFound:              {connect.CodeNotFound, "insights document not found"},
	http.StatusConflict:              {connect.CodeFailedPrecondition, "saved query identity or parameter changes conflict with existing dashboard references"},
	http.StatusPreconditionFailed:    {connect.CodeAborted, "document already exists or has changed; get the latest document and ETag before retrying"},
	http.StatusPreconditionRequired:  {connect.CodeFailedPrecondition, "a current document ETag is required"},
	http.StatusRequestEntityTooLarge: {connect.CodeResourceExhausted, "insights request capacity exceeded"},
	http.StatusTooManyRequests:       {connect.CodeResourceExhausted, "insights request capacity exceeded"},
	http.StatusInsufficientStorage:   {connect.CodeResourceExhausted, "insights storage capacity exceeded"},
	http.StatusBadGateway:            {connect.CodeUnavailable, "insights service is unavailable"},
	http.StatusServiceUnavailable:    {connect.CodeUnavailable, "insights service is unavailable"},
	http.StatusGatewayTimeout:        {connect.CodeUnavailable, "insights service is unavailable"},
}

// insightsStatusError maps a failed Insights response to a Connect error. The
// message is fixed text, or the service's own short validation message. A 400
// also carries the bounded finding list as a CheckReport detail, and a capacity
// response that names a Retry-After carries a RetryInfo detail. Upstream bodies
// are never copied beyond those two fields.
func insightsStatusError(status int, body []byte, header http.Header) *connect.Error {
	failure, ok := insightsHTTPFailures[status]
	if !ok {
		failure = insightsHTTPFailure{connect.CodeInternal, "insights request failed"}
	}
	var report *insightsv1.CheckReport
	if status == http.StatusBadRequest {
		if message := insightsServiceMessage(body); message != "" {
			failure.message = message
		}
		report = insightsCheckReport(body)
	}
	if status == http.StatusConflict {
		// An ownership refusal names its manager and source, which the agent must act on.
		if message := insightsServiceMessage(body); message != "" {
			failure.message = message
		}
	}
	err := connect.NewError(failure.code, errors.New(failure.message))
	if report != nil {
		if detail, detailErr := connect.NewErrorDetail(report); detailErr == nil {
			err.AddDetail(detail)
		}
	}
	if delay, ok := insightsRetryDelay(status, header); ok {
		if detail, detailErr := connect.NewErrorDetail(&errdetails.RetryInfo{RetryDelay: durationpb.New(delay)}); detailErr == nil {
			err.AddDetail(detail)
		}
	}
	return err
}

// insightsServiceMessage is the service's own short error text, or empty when the
// body has none or it is too long to pass on.
func insightsServiceMessage(body []byte) string {
	var response struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &response) != nil || response.Error == "" || len(response.Error) > 512 {
		return ""
	}
	return response.Error
}

// insightsValidationBody is the 400 body of a rejected save: Error keeps the
// single historical message, and the rest is the CheckReport list shape.
type insightsValidationBody struct {
	Error     string            `json:"error"`
	Issues    []json.RawMessage `json:"issues"`
	Total     uint32            `json:"total"`
	Truncated bool              `json:"truncated"`
	// Severity counts cover every finding the service found, not only the
	// issues it returned. Older services omit them.
	ErrorCount   *uint32 `json:"errorCount"`
	WarningCount *uint32 `json:"warningCount"`
	InfoCount    *uint32 `json:"infoCount"`
}

// insightsCheckReport decodes the issue list of a 400 and bounds every finding,
// so a changed or misbehaving service cannot widen what an agent receives.
func insightsCheckReport(body []byte) *insightsv1.CheckReport {
	var response insightsValidationBody
	if json.Unmarshal(body, &response) != nil || len(response.Issues) == 0 {
		return nil
	}
	return boundCheckReport(response)
}

// insightsChecksReport decodes a CheckReport that a successful response or the
// dry run carries. Unlike insightsCheckReport it keeps an empty report, so a
// clean document still gets its "Checks passed" verdict.
func insightsChecksReport(raw []byte) (*insightsv1.CheckReport, error) {
	var response insightsValidationBody
	if json.Unmarshal(raw, &response) != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("insights returned an invalid check report"))
	}
	return boundCheckReport(response), nil
}

func boundCheckReport(response insightsValidationBody) *insightsv1.CheckReport {
	report := &insightsv1.CheckReport{}
	for _, raw := range response.Issues {
		if len(report.GetIssues()) == checkwire.MaxIssues {
			break
		}
		var finding insightsv1.CheckFinding
		if checkwire.Unmarshal(raw, &finding) != nil {
			continue
		}
		report.Issues = append(report.Issues, checkwire.Bound(&finding))
	}
	decoded := checkwire.CountSeverities(report.GetIssues())
	report.ErrorCount = serviceCount(response.ErrorCount, decoded.Errors)
	report.WarningCount = serviceCount(response.WarningCount, decoded.Warnings)
	report.InfoCount = serviceCount(response.InfoCount, decoded.Infos)
	report.Total = max(response.Total, checkwire.Count(len(response.Issues)), report.GetErrorCount()+report.GetWarningCount()+report.GetInfoCount())
	report.Truncated = response.Truncated || report.GetTotal() > checkwire.Count(len(report.GetIssues()))
	return report
}

// serviceCount prefers the service's own severity count, which covers findings
// past the issue cap, and never reports fewer than the issues decoded here.
func serviceCount(reported *uint32, decoded uint32) uint32 {
	if reported == nil {
		return decoded
	}
	return max(min(*reported, 1<<16), decoded)
}

// maxInsightsRetryAfterSecs bounds the delay a Retry-After may ask an agent to wait.
const maxInsightsRetryAfterSecs = 300

// insightsRetryDelay reads a Retry-After in seconds from a throttling response.
// Only 429 carries it: it maps to ResourceExhausted, the code agents receive
// with their retry delay. Unavailable is reported without one, as every other
// unavailable upstream is. A date-form or out-of-range value is ignored.
func insightsRetryDelay(status int, header http.Header) (time.Duration, bool) {
	if status != http.StatusTooManyRequests {
		return 0, false
	}
	seconds, err := strconv.Atoi(strings.TrimSpace(header.Get("Retry-After")))
	if err != nil || seconds < 1 || seconds > maxInsightsRetryAfterSecs {
		return 0, false
	}
	return time.Duration(seconds) * time.Second, true
}

func (c *InsightsAuthoringClient) get(ctx context.Context, collection, id string) (*insightsDocumentResult, error) {
	if !insightsDocumentID.MatchString(id) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid document ID"))
	}
	body, etag, err := c.request(ctx, http.MethodGet, collection+"/"+id, nil, nil)
	if err != nil {
		return nil, err
	}
	return c.documentResult(collection, id, body, etag)
}

// checksMemberPrefix introduces the checks member that a checks=true dashboard
// save appends. The service writes that member last, compact, after the saved
// document. A quote inside a JSON string is always escaped, so the last
// occurrence of this prefix is the service's own member.
var checksMemberPrefix = []byte(`,"checks":`)

// splitInsightsChecks removes the checks member a checks=true save appends and
// decodes it. Only the trailing member is cut: the document bytes keep their
// saved order and spelling. A body without the member (an older service) is
// returned unchanged.
func splitInsightsChecks(body json.RawMessage) (json.RawMessage, *insightsv1.CheckReport, error) {
	trimmed := bytes.TrimRight(body, " \t\r\n")
	at := bytes.LastIndex(trimmed, checksMemberPrefix)
	if at < 0 {
		return body, nil, nil
	}
	// The member is "<report>}" where the final brace closes the document.
	members := trimmed[at+len(checksMemberPrefix):]
	if len(members) == 0 || members[len(members)-1] != '}' {
		return nil, nil, connect.NewError(connect.CodeInternal, errors.New("insights returned an invalid document"))
	}
	report, err := insightsChecksReport(members[:len(members)-1])
	if err != nil {
		return nil, nil, err
	}
	document := make([]byte, 0, at+1)
	document = append(document, trimmed[:at]...)
	document = append(document, '}')
	if !json.Valid(document) {
		return nil, nil, connect.NewError(connect.CodeInternal, errors.New("insights returned an invalid document"))
	}
	return document, report, nil
}

// insightsWriteIdentity reads the id a write names in its own document, which must be a valid document ID.
func insightsWriteIdentity(document json.RawMessage) (string, error) {
	var identity struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(document, &identity) != nil || !insightsDocumentID.MatchString(identity.ID) {
		return "", connect.NewError(connect.CodeInvalidArgument, errors.New("document must contain a valid id"))
	}
	return identity.ID, nil
}

// validateInsightsWriteMessage refuses a revision message on any collection but dashboards, which are the only ones with
// revisions.
func validateInsightsWriteMessage(collection, message string) error {
	if message != "" && collection != "dashboards" {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("only dashboards take a revision message"))
	}
	return nil
}

// insightsWriteHeaders are the preconditions and the revision message of a create or update.
func insightsWriteHeaders(args *insightsWriteArgs, create bool) (http.Header, error) {
	headers := make(http.Header)
	if create {
		headers.Set("If-None-Match", "*")
	} else {
		if !insightsDocumentETag.MatchString(args.ETag) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("update requires the exact ETag returned by get; wildcard and weak ETags are not allowed"))
		}
		headers.Set("If-Match", args.ETag)
	}
	if args.Message != "" {
		headers.Set(insightsRevisionMessageHeader, url.PathEscape(args.Message))
	}
	return headers, nil
}

func (c *InsightsAuthoringClient) put(ctx context.Context, collection string, args *insightsWriteArgs, create bool) (result *insightsDocumentResult, err error) {
	return c.putWith(ctx, collection, args, create, nil)
}

// putWith is put with extra request headers, the ownership headers an apply sends. The headers are added to the
// preconditions and are never checked here: the server decides what they allow.
func (c *InsightsAuthoringClient) putWith(ctx context.Context, collection string, args *insightsWriteArgs, create bool, extra http.Header) (result *insightsDocumentResult, err error) {
	id, err := insightsWriteIdentity(args.Document)
	if err != nil {
		return nil, err
	}
	defer func() { c.auditMutation(ctx, collection, id, create, err) }()
	if err = validateInsightsWriteMessage(collection, args.Message); err != nil {
		return nil, err
	}
	headers, err := insightsWriteHeaders(args, create)
	if err != nil {
		return nil, err
	}
	for name, values := range extra {
		headers[name] = values
	}
	// Dashboard saves ask for their warnings beside the saved document. The
	// document itself is returned without them. Saved queries have no checks.
	path := collection + "/" + id
	if collection == "dashboards" {
		path += "?checks=true"
	}
	body, etag, err := c.request(ctx, http.MethodPut, path, args.Document, headers)
	if err != nil {
		return nil, err
	}
	var report *insightsv1.CheckReport
	if collection == "dashboards" {
		if body, report, err = splitInsightsChecks(body); err != nil {
			return nil, err
		}
	}
	result, err = c.documentResult(collection, id, body, etag)
	if err != nil {
		return nil, err
	}
	result.Checks = report
	return result, nil
}

func (c *InsightsAuthoringClient) documentResult(collection, id string, body json.RawMessage, etag string) (*insightsDocumentResult, error) {
	if !insightsDocumentETag.MatchString(etag) {
		return nil, connect.NewError(connect.CodeInternal, errors.New("insights did not return a valid document ETag"))
	}
	target := c.publicURL + "/dashboard/insights/"
	if collection == "dashboards" {
		target += "?dashboard=" + url.QueryEscape(id)
	}
	return &insightsDocumentResult{Document: body, ETag: etag, UIURL: target}, nil
}

func (c *InsightsAuthoringClient) auditMutation(ctx context.Context, collection, id string, create bool, err error) {
	action := "update"
	if create {
		action = "create"
	}
	c.auditAction(ctx, collection, id, action, err)
}

// auditAction records one Insights write made through MCP. A restore is recorded as its own action.
func (c *InsightsAuthoringClient) auditAction(ctx context.Context, collection, id, action string, err error) {
	p := auth.PrincipalFromContext(ctx)
	subject := ""
	if p != nil {
		subject = p.Subject
	}
	outcome := ""
	if err != nil {
		outcome = connect.CodeOf(err).String()
	}
	c.auditor.Record(ctx, audit.Event{Principal: subject, Action: action, Resource: collection, Name: id, Success: err == nil, Error: outcome, Extra: map[string]string{"surface": "observe_mcp"}})
}

// insightsListArgs are the arguments of a list tool. Q filters saved queries only.
type insightsListArgs struct {
	ProviderID string `json:"provider_id,omitempty"` //nolint:tagliatelle // MCP arguments use snake_case.
	Q          string `json:"q,omitempty"`
}

func decodeInsightsListArgs(raw json.RawMessage) (insightsListArgs, error) {
	var args insightsListArgs
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&args); err != nil {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid Insights tool arguments"))
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return args, connect.NewError(connect.CodeInvalidArgument, errors.New("expected one argument object"))
	}
	return args, nil
}

func (c *InsightsAuthoringClient) list(ctx context.Context, collection, providerID, q string) (json.RawMessage, error) {
	path := collection
	if collection != "providers" {
		path += "?summary=true"
	}
	if providerID != "" {
		if collection != "saved-queries" || !insightsDocumentID.MatchString(providerID) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid provider ID"))
		}
		path += "&providerId=" + url.QueryEscape(providerID)
	}
	if q != "" {
		if collection != "saved-queries" {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("q filters saved queries only"))
		}
		if utf8.RuneCountInString(q) > 256 {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("q must be at most 256 characters"))
		}
		path += "&q=" + url.QueryEscape(q)
	}
	body, _, err := c.request(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("list Insights documents: %w", err)
	}
	return body, nil
}

// sharedCatalogListing is the part of an Insights providers listing that
// reports a degraded shared catalog. Insights answers 200 for that case so the
// UI keeps its local tiles; an agent needs the failure as a tool error, or as a
// note beside the providers it can still use.
type sharedCatalogListing struct {
	Providers     []json.RawMessage `json:"providers"`
	SharedCatalog *struct {
		Status     string `json:"status"`
		RetryAfter int    `json:"retryAfter"`
	} `json:"sharedCatalog"`
}

// listProviders serves list_insights_providers. A healthy listing passes
// through unchanged. A degraded shared catalog with no providers at all becomes
// the error the gateway returned before the catalog was reported in the body,
// so an agent never reads an empty list as "no data sources". With providers
// alongside it, the listing succeeds and a one-line note names the degradation.
// The listing takes no provider filter, so a provider ID is rejected the way
// the other list calls reject a malformed one.
func (c *InsightsAuthoringClient) listProviders(ctx context.Context, providerID string) (any, error) {
	if providerID != "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid provider ID"))
	}
	body, err := c.list(ctx, "providers", "", "")
	if err != nil {
		return nil, err
	}
	if !hasSharedCatalogMember(body) {
		return body, nil
	}
	var listing sharedCatalogListing
	if json.Unmarshal(body, &listing) != nil || listing.SharedCatalog == nil {
		// A catalog member that is present but does not decode is never a healthy
		// listing: treat the catalog as unavailable rather than pass the body on.
		return unavailableProvidersResult(), nil
	}
	return degradedProvidersResult(body, listing)
}

// hasSharedCatalogMember reports whether a providers body carries a sharedCatalog
// member, other than an explicit null.
func hasSharedCatalogMember(body json.RawMessage) bool {
	var probe struct {
		SharedCatalog json.RawMessage `json:"sharedCatalog"`
	}
	if json.Unmarshal(body, &probe) != nil {
		return false
	}
	return len(probe.SharedCatalog) > 0 && string(probe.SharedCatalog) != "null"
}

// degradedProvidersResult turns a listing with a degraded shared catalog into
// its tool result: an error when nothing is listed, otherwise the listing with
// a note.
func degradedProvidersResult(body json.RawMessage, listing sharedCatalogListing) (any, error) {
	status := listing.SharedCatalog.Status
	retry := retryAfterSeconds(listing.SharedCatalog.RetryAfter)
	if len(listing.Providers) > 0 {
		return &sdkmcp.CallToolResult{
			StructuredContent: body,
			Content: []sdkmcp.Content{
				&sdkmcp.TextContent{Text: string(body)},
				&sdkmcp.TextContent{Text: sharedCatalogNote(status, retry)},
			},
		}, nil
	}
	switch status {
	case "busy":
		err := connect.NewError(connect.CodeResourceExhausted, errors.New("observability provider catalog is busy"))
		if detail, detailErr := connect.NewErrorDetail(&errdetails.RetryInfo{RetryDelay: durationpb.New(time.Duration(retry) * time.Second)}); detailErr == nil {
			err.AddDetail(detail)
		}
		return nil, err
	case "forbidden":
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("shared observability provider access denied"))
	default:
		return unavailableProvidersResult(), nil
	}
}

// unavailableProvidersResult is the tool error for an unavailable or failed
// shared catalog. It is an MCP tool error rather than a protocol error, so the
// agent receives the text and the client can pass it to the model.
func unavailableProvidersResult() *sdkmcp.CallToolResult {
	return insightsUnavailableResult("The shared observability provider catalog is unavailable; retry later.")
}

// insightsUnavailableResult is the tool error for an unavailable Insights
// service. The text is fixed by the caller, so no upstream detail reaches the
// agent.
func insightsUnavailableResult(text string) *sdkmcp.CallToolResult {
	return &sdkmcp.CallToolResult{
		IsError:           true,
		StructuredContent: map[string]any{"error": map[string]any{"code": connect.CodeUnavailable.String()}},
		Content:           []sdkmcp.Content{&sdkmcp.TextContent{Text: text}},
	}
}

// retryAfterSeconds keeps a catalog's retry delay in the range an agent is told
// to wait: at least one second, and at most the 60 second bound Insights applies
// to the gateway's Retry-After.
func retryAfterSeconds(seconds int) int {
	return min(max(seconds, 1), 60)
}

func sharedCatalogNote(status string, retryAfter int) string {
	switch status {
	case "busy":
		return fmt.Sprintf("Note: the shared observability catalog is busy, so shared providers are missing from this list. Retry after %d seconds.", retryAfterSeconds(retryAfter))
	case "forbidden":
		return "Note: shared observability providers are not available to this caller, so they are missing from this list."
	default:
		return "Note: the shared observability catalog is unavailable, so shared providers are missing from this list."
	}
}
