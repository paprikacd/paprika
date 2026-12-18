package insights

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	insightsv1 "github.com/benebsworth/paprika/internal/api/paprika/insights/v1"
	"github.com/benebsworth/paprika/internal/insights/checkwire"
	"github.com/benebsworth/paprika/internal/insights/variablevalue"
)

// maxFindingMessageRunes bounds the message the service writes for a finding.
// A submitted key can appear in a message, so the bound keeps it short.
const maxFindingMessageRunes = 200

// MaxDashboardWidgets is the shared public dashboard document and query limit.
const MaxDashboardWidgets = 64

const maxDashboardWidgets = MaxDashboardWidgets

// Rule ids are fixed per check. A rule never depends on the submitted keys or
// on which widget failed, so agents and dashboards can match on it.
const (
	ruleDocument          = "schema.document"
	ruleDocumentTimeRange = "schema.document.timeRange"
	ruleDocumentRefresh   = "schema.document.refreshInterval"
	ruleWidgets           = "schema.widgets"
	ruleWidgetShape       = "schema.widget.shape"
	ruleWidgetID          = "schema.widget.id"
	ruleWidgetText        = "schema.widget.text"
	ruleWidgetType        = "schema.widget.type"
	ruleWidgetLayout      = "schema.widget.layout"
	ruleWidgetOptions     = "schema.widget.options"
)

var dashboardRequiredFields = []string{"schemaVersion", "id", "title", "timeRange", "refreshInterval", "widgets"}
var dashboardOptionalFields = []string{"description", "folder", "project", "customTimeRange", "timeZone", "variables", "covers", "annotationSource", "traceCapture"}

// checkFixes gives agents the allowed values for the most common rule
// violations. Rules without an entry have a message that already says enough.
var checkFixes = map[string]string{
	ruleWidgetLayout:      "Keep x and y at least 0, y at most 1000, w from 1 to 12 with x + w at most 12, and h from 2 to 12 (1 for stat widgets).",
	ruleWidgetID:          "Use a unique id of up to 80 letters, digits, underscores or hyphens, starting with a letter or digit.",
	ruleWidgetType:        "Use one of timeseries, bar, stat, table, traces, heatmap or plugin.",
	ruleWidgets:           fmt.Sprintf("Use an array of at most %d widgets.", maxDashboardWidgets),
	ruleDocumentTimeRange: "Use one of 15m, 30m, 1h, 6h, 24h, 7d or 30d.",
	ruleDocumentRefresh:   "Use 0, 15, 30 or 60 seconds.",
}

// dashboardHeader holds the top-level fields the identity check reads. Widgets
// are decoded one at a time, so one malformed widget cannot hide the others.
type dashboardHeader struct {
	SchemaVersion   int    `json:"schemaVersion"`
	ID              string `json:"id"`
	Title           string `json:"title"`
	Description     string `json:"description"`
	TimeRange       string `json:"timeRange"`
	RefreshInterval int    `json:"refreshInterval"`
}

// schemaFindings returns every save-time schema finding for a submitted
// document. The first finding carries the message a save has always reported,
// so the existing error field keeps its meaning. Document-structure failures
// stop the check, as they always have. Widget failures are collected for every
// widget: a widget whose shape is broken is reported as a shape finding, and
// the content checks still run on every widget whose shape passed. A document
// with more widgets than the limit is shape-checked only up to the limit.
//
// Each finding names its own JSON Pointer: the validator that failed reports
// the member it concerns, and its parents add their segments. See pointedError.
func schemaFindings(id string, document Dashboard) []*insightsv1.CheckFinding {
	set := newFindingSet(unboundedFindings)
	schemaInto(set, id, document)
	return set.findings()
}

// schemaInto adds the document's schema findings to set, each anchored to the
// pointer of a node the document holds. A save and a dry run report through a
// bounded set; schemaFindings keeps them all.
func schemaInto(set *findingSet, id string, document Dashboard) {
	unanchoredSchemaInto(set, id, document)
	anchorFindings(document, set.list)
}

// anchorFindings moves a finding whose pointer names a member the document does
// not have to the nearest ancestor it does have. A required member that is
// missing, or an element that is null, is reported at the object that should
// hold it, so every pointer resolves against the document it was checked from.
// Findings are anchored in place.
//
// The document is read once, token by token. Only the nodes the findings name are
// tracked, and every other value is skipped without being built, so the cost does
// not grow with the size of members no finding names.
func anchorFindings(document Dashboard, findings []*insightsv1.CheckFinding) []*insightsv1.CheckFinding {
	root := newAnchorNode()
	paths := make([][]*anchorNode, len(findings))
	for i, finding := range findings {
		paths[i] = root.path(finding.GetPointer())
	}
	if len(root.members) == 0 {
		// Every finding names the document itself, which is always held.
		return findings
	}
	decoder := json.NewDecoder(bytes.NewReader(document))
	var discard json.RawMessage
	if root.scan(decoder, &discard) != nil {
		// The document is not JSON. Its findings keep the pointers they were given.
		return findings
	}
	for i, finding := range findings {
		finding.Pointer = presentPrefix(finding.GetPointer(), paths[i])
	}
	return findings
}

// anchorNode is one node a finding can name. A scan of the document marks the
// nodes it holds. A node is shared by every pointer that names it, so a member
// name and an array index that spell the same segment find the same node.
type anchorNode struct {
	present bool
	members map[string]*anchorNode
	// items keys the nodes whose segment is a canonical array index, so an array
	// element is found without formatting its position.
	items map[int]*anchorNode
}

func newAnchorNode() *anchorNode { return &anchorNode{} }

// child returns the node for an unescaped pointer segment below n, creating it.
func (n *anchorNode) child(segment string) *anchorNode {
	if n.members == nil {
		n.members = map[string]*anchorNode{}
	}
	if node := n.members[segment]; node != nil {
		return node
	}
	node := newAnchorNode()
	n.members[segment] = node
	if index, err := strconv.Atoi(segment); err == nil && index >= 0 && strconv.Itoa(index) == segment {
		if n.items == nil {
			n.items = map[int]*anchorNode{}
		}
		n.items[index] = node
	}
	return node
}

// path returns the nodes a pointer names, from n down: the node for each
// prefix of its segments, so path[k] names the first k segments.
func (n *anchorNode) path(pointer string) []*anchorNode {
	nodes := []*anchorNode{n}
	if pointer == "" {
		return nodes
	}
	for _, segment := range strings.Split(pointer[1:], "/") {
		nodes = append(nodes, nodes[len(nodes)-1].child(unescapePointerSegment(segment)))
	}
	return nodes
}

// scan reads one JSON value from decoder and marks each tracked node it holds.
// A node's children are reset first, so when a member appears more than once the
// last occurrence decides, as it does when the document is decoded into a value.
func (n *anchorNode) scan(decoder *json.Decoder, discard *json.RawMessage) error {
	n.present = true
	if len(n.members) == 0 {
		return skipValue(decoder, discard)
	}
	for _, child := range n.members {
		child.clear()
	}
	token, err := decoder.Token()
	if err != nil {
		return fmt.Errorf("read document token: %w", err)
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	if err := n.scanContents(decoder, delim, discard); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != nil {
		return fmt.Errorf("read document close: %w", err)
	}
	return nil
}

// scanContents reads the members of an object or the elements of an array, leaving
// the closing delimiter to the caller.
func (n *anchorNode) scanContents(decoder *json.Decoder, opening json.Delim, discard *json.RawMessage) error {
	if opening == '{' {
		return n.scanMembers(decoder, discard)
	}
	return n.scanElements(decoder, discard)
}

func (n *anchorNode) scanMembers(decoder *json.Decoder, discard *json.RawMessage) error {
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return fmt.Errorf("read member name: %w", err)
		}
		key, ok := keyToken.(string)
		if !ok {
			return errors.New("member name is not a string")
		}
		if err := n.scanChild(decoder, n.members[key], discard); err != nil {
			return err
		}
	}
	return nil
}

func (n *anchorNode) scanElements(decoder *json.Decoder, discard *json.RawMessage) error {
	for index := 0; decoder.More(); index++ {
		if err := n.scanChild(decoder, n.items[index], discard); err != nil {
			return err
		}
	}
	return nil
}

// scanChild scans the value at the decoder's position under child, or skips it
// when no finding names it.
func (n *anchorNode) scanChild(decoder *json.Decoder, child *anchorNode, discard *json.RawMessage) error {
	if child == nil {
		return skipValue(decoder, discard)
	}
	return child.scan(decoder, discard)
}

// skipValue reads the next value without keeping it. discard is reused, so the
// skipped values share one buffer.
func skipValue(decoder *json.Decoder, discard *json.RawMessage) error {
	if err := decoder.Decode(discard); err != nil {
		return fmt.Errorf("skip document value: %w", err)
	}
	return nil
}

// clear marks n and everything below it as not held by the document.
func (n *anchorNode) clear() {
	n.present = false
	for _, child := range n.members {
		child.clear()
	}
}

// presentPrefix returns pointer, or its longest ancestor that the document holds.
// path is the pointer's node path from anchorNode.path.
func presentPrefix(pointer string, path []*anchorNode) string {
	depth := 0
	for depth+1 < len(path) && path[depth+1].present {
		depth++
	}
	if depth == 0 {
		return ""
	}
	return strings.Join(strings.Split(pointer, "/")[:depth+1], "/")
}

// unescapePointerSegment reverses RFC 6901 escaping of one pointer segment.
func unescapePointerSegment(segment string) string {
	return strings.ReplaceAll(strings.ReplaceAll(segment, "~1", "/"), "~0", "~")
}

// unanchoredSchemaInto runs the schema checks and adds each finding at the pointer
// its validator named. schemaInto anchors those pointers.
func unanchoredSchemaInto(set *findingSet, id string, document Dashboard) {
	if !validID.MatchString(id) || len(document) > maxDocumentBytes {
		set.add(findingAt("", errAt("", "dashboard id or size is invalid"), ""))
		return
	}
	root, err := requireObjectShape(document, dashboardRequiredFields, dashboardOptionalFields)
	if err != nil {
		set.add(findingAt("", err, ""))
		return
	}
	if finding := extensionFinding(root); finding != nil {
		set.add(finding)
		return
	}
	widgets, total, err := boundedArray(root["widgets"], maxDashboardWidgets)
	if err != nil {
		set.add(findingAt("", errAt("/widgets", "widgets must be an array"), ""))
		return
	}
	shapeOK := widgetShapeInto(set, widgets)
	var header dashboardHeader
	if err := json.Unmarshal(document, &header); err != nil {
		set.add(findingAt("", structDecodeError(err), ""))
		return
	}
	for _, finding := range identityFindings(id, &header) {
		set.add(finding)
	}
	if total > maxDashboardWidgets {
		set.add(findingAt("", errAt("/widgets", fmt.Sprintf("dashboard requires an array of at most %d widgets", maxDashboardWidgets)), ""))
		return
	}
	widgetContentInto(set, widgets, shapeOK)
}

// boundedArray decodes a JSON array. It keeps the first keep elements and counts
// every element, so an array of any length costs what keep costs: the elements
// past keep are validated as JSON and then dropped. A null value decodes to nil;
// an empty array decodes to an empty, non-nil slice.
func boundedArray(raw json.RawMessage, keep int) (elements []json.RawMessage, total int, err error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	token, err := decoder.Token()
	if err != nil {
		return nil, 0, fmt.Errorf("read array: %w", err)
	}
	if token == nil {
		return nil, 0, nil
	}
	if delim, ok := token.(json.Delim); !ok || delim != '[' {
		return nil, 0, errors.New("value must be an array")
	}
	elements = []json.RawMessage{}
	var discard json.RawMessage
	for decoder.More() {
		if total < keep {
			var element json.RawMessage
			if err := decoder.Decode(&element); err != nil {
				return nil, 0, fmt.Errorf("read element: %w", err)
			}
			elements = append(elements, element)
		} else if err := decoder.Decode(&discard); err != nil {
			// One buffer serves every discarded element: RawMessage reuses its backing array.
			return nil, 0, fmt.Errorf("read element: %w", err)
		}
		total++
	}
	if _, err := decoder.Token(); err != nil {
		return nil, 0, fmt.Errorf("read array end: %w", err)
	}
	return elements, total, nil
}

// extensionFinding runs the document-level extension checks, in their fixed
// order, and returns the first failure, or nil.
func extensionFinding(root map[string]json.RawMessage) *insightsv1.CheckFinding {
	if err := validateDashboardExtensions(root); err != nil {
		return findingAt("", err, "")
	}
	return nil
}

// identityFindings checks the top-level identity fields. It returns at most one
// finding, the first failure in the order validateDashboardIdentity reports.
func identityFindings(id string, header *dashboardHeader) []*insightsv1.CheckFinding {
	identity := &dashboardDocument{SchemaVersion: header.SchemaVersion, ID: header.ID, Title: header.Title, Description: header.Description, TimeRange: header.TimeRange, RefreshInterval: header.RefreshInterval}
	if err := validateDashboardIdentity(identity, id); err != nil {
		return []*insightsv1.CheckFinding{findingAt("", err, "")}
	}
	return nil
}

// widgetShapeInto checks each widget's structure and adds every failure to set.
// It returns which widgets passed, so content checks run only on those.
func widgetShapeInto(set *findingSet, widgets []json.RawMessage) (shapeOK []bool) {
	shapeOK = make([]bool, len(widgets))
	for i, widget := range widgets {
		if err := validateDashboardWidgetShape(widget); err != nil {
			set.add(findingAt(widgetBase(i), err, widgetIDOf(widget)))
			continue
		}
		shapeOK[i] = true
	}
	return shapeOK
}

// widgetContentInto runs the id, text, type and layout checks on every widget
// whose shape passed. Duplicate ids are judged across the widgets that were
// checked, in document order.
func widgetContentInto(set *findingSet, widgets []json.RawMessage, shapeOK []bool) {
	seen := make(map[string]bool, len(widgets))
	for i, raw := range widgets {
		if !shapeOK[i] {
			continue
		}
		var widget dashboardWidget
		if err := json.Unmarshal(raw, &widget); err != nil {
			set.add(findingAt(widgetBase(i), structDecodeError(err), widgetIDOf(raw)))
			continue
		}
		if err := validateDashboardWidget(&widget, seen); err != nil {
			set.add(findingAt(widgetBase(i), err, widget.ID))
		}
	}
}

// findingAt turns a validator error into an error-severity schema finding. base
// is the pointer of the value the validator checked; the error's own pointer,
// relative to that value, is appended to it. An error that names no pointer
// concerns the value itself. The rule id follows from the final pointer, so it
// never depends on a submitted key. The widget id is checked before it is used.
func findingAt(base string, err error, widgetID string) *insightsv1.CheckFinding {
	pointer, message := base, err.Error()
	var pointed *pointedError
	if errors.As(err, &pointed) {
		pointer += pointed.pointer
	}
	pointer = boundPointer(pointer)
	return schemaFinding(ruleFor(pointer), pointer, message, widgetID)
}

// ruleFor names the rule for a schema finding from where it points. The set of
// rule ids is closed: a submitted key only ever changes the pointer, and an
// unknown widget member is reported as the shape rule.
func ruleFor(pointer string) string {
	if pointer == "" {
		return ruleDocument
	}
	segments := strings.Split(strings.TrimPrefix(pointer, "/"), "/")
	switch segments[0] {
	case "timeRange":
		return ruleDocumentTimeRange
	case "refreshInterval":
		return ruleDocumentRefresh
	case "variables", "folder", "project", "customTimeRange", "timeZone", "covers", "annotationSource":
		return "schema.document." + segments[0]
	case "widgets":
		if len(segments) == 1 {
			return ruleWidgets
		}
		if len(segments) == 2 {
			return ruleWidgetShape
		}
		return widgetRule(segments[2])
	default:
		return ruleDocument
	}
}

// widgetRule names the rule for a widget member. Members that are not part of
// the widget contract report the shape rule.
func widgetRule(member string) string {
	switch member {
	case "id":
		return ruleWidgetID
	case "type":
		return ruleWidgetType
	case "layout":
		return ruleWidgetLayout
	case "title", "description", "unit", "providerId", "query":
		return ruleWidgetText
	case "options":
		return ruleWidgetOptions
	case "color", "pluginId", "dataKind", "config", "drilldowns", "queryRef", "selectionBindings", "annotationSource":
		return "schema.widget." + member
	default:
		return ruleWidgetShape
	}
}

// schemaFinding builds an error-severity schema finding. It bounds the message
// and checks the widget id, so no field grows with the submitted document.
func schemaFinding(rule, pointer, message, widgetID string) *insightsv1.CheckFinding {
	if !validID.MatchString(widgetID) {
		widgetID = ""
	}
	return &insightsv1.CheckFinding{
		RuleId:   rule,
		Severity: insightsv1.Severity_SEVERITY_ERROR,
		Source:   insightsv1.Source_SOURCE_SCHEMA,
		WidgetId: widgetID,
		Pointer:  pointer,
		Message:  truncateRunes(message, maxFindingMessageRunes),
		Fix:      checkFixes[rule],
	}
}

// widgetBase is the JSON Pointer of the widget at index.
func widgetBase(index int) string {
	return "/widgets/" + strconv.Itoa(index)
}

func widgetIDOf(raw json.RawMessage) string {
	var head struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &head) != nil {
		return ""
	}
	return head.ID
}

// pointedError is a validation failure that names the member it concerns.
// pointer is an RFC 6901 JSON Pointer relative to the value the validator
// checked; the empty string means that value itself. message is the text the
// service has always reported, so wrapping the error never changes it.
//
// A validator reports the pointer of the member that failed. A parent places
// the child's error under its own member or element with in, so the pointer
// grows as the error travels up and always names the exact node.
type pointedError struct {
	pointer string
	message string
}

func (e *pointedError) Error() string { return e.message }

// errAt reports message at a pointer relative to the value being checked.
func errAt(pointer, message string) error {
	return &pointedError{pointer: pointer, message: message}
}

// fieldErr reports message at a named member of the value being checked.
func fieldErr(field, message string) error {
	return errAt("/"+escapePointerSegment(field), message)
}

// in places an error from a child value under its member or element segment.
// An error that names no pointer concerns the child itself, so it lands on the
// child's own pointer.
func in(segment string, err error) error {
	if err == nil {
		return nil
	}
	var pointed *pointedError
	if errors.As(err, &pointed) {
		return &pointedError{pointer: "/" + escapePointerSegment(segment) + pointed.pointer, message: pointed.message}
	}
	return &pointedError{pointer: "/" + escapePointerSegment(segment), message: err.Error()}
}

// decodeMember decodes raw into v for a validator that reports message. encoding/json
// names the first member of the wrong JSON type in UnmarshalTypeError.Field, so a
// wrong member is reported at that member and not at a valid neighbour. Any other
// failure, such as a value that is not an object, names the element itself.
func decodeMember(raw []byte, v any, message string) error {
	err := json.Unmarshal(raw, v)
	if err == nil {
		return nil
	}
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) && typeErr.Field != "" {
		return errAt(fieldPointer(typeErr.Field), message)
	}
	return errors.New(message)
}

// structDecodeError is the finding for a document or widget that does not decode into its Go struct. Its integer
// members (schemaVersion, refreshInterval, layout) refuse an integral number spelled 2.0 or 2e0. JavaScript reads that
// spelling as 2, so the editor never sends it, but an API client can; the finding names the member and the spelling
// instead of calling a valid JSON object invalid. Stored documents keep their bytes and every Go reader decodes these
// members as integers, so accepting the spelling here would only move the failure to a later read.
func structDecodeError(err error) error {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) && typeErr.Field != "" && strings.HasPrefix(typeErr.Value, "number") {
		return errAt(fieldPointer(typeErr.Field), typeErr.Field+" must be a whole number written without a decimal point or exponent, such as 2")
	}
	return errAt("", "dashboard must be a valid JSON object")
}

// fieldPointer turns the dotted member path encoding/json reports into a JSON Pointer.
func fieldPointer(path string) string {
	var pointer strings.Builder
	for _, segment := range strings.Split(path, ".") {
		pointer.WriteString("/" + escapePointerSegment(segment))
	}
	return pointer.String()
}

// maxKeyPointerBytes is the longest member name a finding names exactly. A
// longer submitted key would only make the pointer long, so the finding names
// the object that holds it.
const maxKeyPointerBytes = 96

// keyPointer is the pointer error for a submitted member name, relative to its
// object. Long names fall back to the object itself, as described above.
func keyPointer(key string) string {
	escaped := escapePointerSegment(key)
	if len(escaped) > maxKeyPointerBytes {
		return ""
	}
	return "/" + escaped
}

// escapePointerSegment applies RFC 6901 escaping: "~" becomes "~0" and "/" becomes "~1".
func escapePointerSegment(segment string) string {
	return strings.ReplaceAll(strings.ReplaceAll(segment, "~", "~0"), "/", "~1")
}

// boundPointer keeps a pointer within the wire bound. A longer pointer is cut
// back to its nearest ancestor that fits, which still names a real node.
func boundPointer(pointer string) string {
	limit := checkwire.MaxPointerBytes
	if len(pointer) <= limit {
		return pointer
	}
	// Search one byte past the limit: a slash at the limit starts the next
	// segment, so the segments before it fit and the cut lands on it.
	return pointer[:strings.LastIndex(pointer[:limit+1], "/")]
}

func truncateRunes(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit])
}

// dryRunPlaceholderID stands in for the path id of a dry run when the document
// has no string id. The structure checks then report the document the way a save does.
const dryRunPlaceholderID = "dry-run"

// dryRunID is the path id a dry run checks a document at: its own string id, or
// the placeholder when it has none. The structure checks then report the document
// the way a save at that path does.
func dryRunID(document Dashboard) string {
	var head struct {
		ID *string `json:"id"`
	}
	if json.Unmarshal(document, &head) == nil && head.ID != nil {
		return *head.ID
	}
	return dryRunPlaceholderID
}

// documentFirst returns the findings with document-level ones ahead of widget
// ones. Each group keeps its validation order.
func documentFirst(findings []*insightsv1.CheckFinding) []*insightsv1.CheckFinding {
	ordered := make([]*insightsv1.CheckFinding, 0, len(findings))
	for _, finding := range findings {
		if !strings.HasPrefix(finding.GetPointer(), "/widgets/") {
			ordered = append(ordered, finding)
		}
	}
	for _, finding := range findings {
		if strings.HasPrefix(finding.GetPointer(), "/widgets/") {
			ordered = append(ordered, finding)
		}
	}
	return ordered
}

// dryRunSummaryOptions bounds what the dry run keeps of each query result. Eight
// series is the most a summary holds, so the unit rule sees every series the
// summary keeps. The caller never receives these summaries, only the findings
// and per-widget states derived from them.
var dryRunSummaryOptions = DashboardSummaryOptions{MaxSeries: 8, MaxTraces: 1, SkipComparisons: true}

// dryRunInputError is a caller error in a dry run with execute: the variables or
// the document's time range cannot be used. It is reported as a 400.
type dryRunInputError struct{ message string }

func (e *dryRunInputError) Error() string { return e.message }

// dryRunOutcome is what executing a document's queries reports: the data.*
// findings and one state per widget, in document order.
type dryRunOutcome struct {
	findings []*insightsv1.CheckFinding
	widgets  []*insightsv1.WidgetDataState
}

// executeDryRun answers a dry run that asks for execute. set is the report of the
// document's schema and lint checks. A document with a schema or error-severity lint
// finding is not executed, because it could not be saved; each of its widgets reports
// not_run. Otherwise every distinct query runs once, through the same path
// query_dashboard uses, under the same budget and a dry-run query slot.
func (s *Server) executeDryRun(w http.ResponseWriter, r *http.Request, request *checkRequest, set *findingSet) {
	if set.hasErrors() {
		states, omitted := notRunStates(request.Document)
		writeDryRunReport(w, set.report(), states, omitted)
		return
	}
	release, ok := s.admitDryRunQuery(w)
	if !ok {
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(r.Context(), DashboardQueryBudget)
	defer cancel()
	outcome, err := s.dryRunData(r.WithContext(ctx), request.Document, request.Variables)
	if err != nil {
		var input *dryRunInputError
		if errors.As(err, &input) {
			writeError(w, http.StatusBadRequest, input.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "dashboard validation failed")
		return
	}
	for _, finding := range outcome.findings {
		set.add(finding)
	}
	writeDryRunReport(w, set.report(), outcome.widgets, 0)
}

// dryRunData plans the document's widgets and runs their queries with the shared
// dashboard path, then reports what each returned. It reads the document and
// the query providers only; it never writes.
func (s *Server) dryRunData(r *http.Request, document Dashboard, variables map[string]variablevalue.Value) (dryRunOutcome, error) {
	var doc dashboardReadDocument
	if err := json.Unmarshal(document, &doc); err != nil {
		return dryRunOutcome{}, fmt.Errorf("decode dry-run document: %w", err)
	}
	if len(variables) > checkwire.MaxDryRunVariables {
		return dryRunOutcome{}, &dryRunInputError{message: "variables must contain at most 20 string values"}
	}
	values, err := dashboardVariableValues(doc.Variables, variables)
	if err != nil {
		return dryRunOutcome{}, &dryRunInputError{message: err.Error()}
	}
	now := time.Now().UTC()
	queryRange, start, end, err := dashboardQueryTimeRange(&dashboardQueryRequest{}, &doc, now)
	if err != nil {
		return dryRunOutcome{}, &dryRunInputError{message: err.Error()}
	}
	saved, err := s.dashboardSavedQuerySnapshot(doc.Widgets, doc.Variables)
	if err != nil {
		return dryRunOutcome{}, err
	}
	result := DashboardQueryResult{
		SchemaVersion: 1, Dashboard: DashboardQueryDocument{ID: doc.ID, Title: doc.Title},
		ObservedAt: now.Format(time.RFC3339Nano), Range: queryRange, Variables: values,
		Widgets: make([]DashboardQueryWidget, 0, len(doc.Widgets)), SavedQueries: []DashboardQueryDocument{}, Signals: []DashboardSignal{}, State: "empty",
	}
	s.runDashboardPlan(r, &result, doc.Widgets, saved, doc.Variables, doc.AnnotationSource, start, end, dryRunSummaryOptions)
	return dryRunWidgets(&doc, &result, saved), nil
}

// dryRunWidgets joins each planned widget to its executed query and derives the
// data.* findings and per-widget states. Planned widgets keep the document's
// order, so result.Widgets[i] is the widget at /widgets/i.
func dryRunWidgets(doc *dashboardReadDocument, result *DashboardQueryResult, saved map[string]dashboardSavedSnapshot) dryRunOutcome {
	signals := make(map[string]*DashboardSignal, len(result.Signals))
	for i := range result.Signals {
		signals[result.Signals[i].ID] = &result.Signals[i]
	}
	widgets := make([]dataWidget, 0, len(result.Widgets))
	for i := range result.Widgets {
		planned := &result.Widgets[i]
		declared := &doc.Widgets[i]
		widget := dataWidget{
			index: i, id: planned.ID, title: planned.Title, widgetType: declared.Type, pluginID: declared.PluginID, unit: planned.Unit,
			queryRef: declared.QueryRef != nil, expression: dryRunExpression(declared, saved),
			options: dataOptionsOf(declared), failure: planned.Error, annotation: planned.AnnotationError,
			signal: signals[planned.SignalID], freshness: dryRunWidgetSample(planned, signals[planned.SignalID]),
		}
		if widget.failure == nil && widget.signal != nil {
			widget.failure = widget.signal.Error
		}
		widgets = append(widgets, widget)
	}
	states := make([]*insightsv1.WidgetDataState, 0, len(widgets))
	for i := range widgets {
		states = append(states, widgetDataState(&widgets[i]))
	}
	return dryRunOutcome{findings: dataFindings(widgets, dryRunVariables(doc, result)), widgets: states}
}

// dryRunVariables pairs each declared variable with the value the run used and the resolution of its source.
// Index i is the variable at /variables/i of the document.
func dryRunVariables(doc *dashboardReadDocument, result *DashboardQueryResult) []dataVariable {
	variables := make([]dataVariable, 0, len(doc.Variables))
	for i := range doc.Variables {
		name := doc.Variables[i].Name
		value, hasValue := result.Variables[name]
		variable := dataVariable{index: i, name: name, value: value, hasValue: hasValue}
		if i < len(result.variableSources) {
			variable.outcome = result.variableSources[i]
		}
		variables = append(variables, variable)
	}
	return variables
}

// dryRunWidgetSample is the sample a widget's data state and data.stale read: the query
// path's judgement, shared by both, so the dry run and the query cannot disagree.
func dryRunWidgetSample(planned *DashboardQueryWidget, signal *DashboardSignal) *DashboardSample {
	if signal == nil {
		return nil
	}
	return planned.Sample
}

// dryRunExpression is the query text a widget reads: its own, or its saved query's.
func dryRunExpression(declared *dashboardReadWidget, saved map[string]dashboardSavedSnapshot) string {
	if declared.QueryRef != nil {
		return saved[declared.QueryRef.ID].Query.Query
	}
	return declared.Query
}

// dataOptionsOf reads the declared options the data rules compare with.
func dataOptionsOf(declared *dashboardReadWidget) dataOptions {
	options := dataOptions{showSparkline: declared.Options.ShowSparkline, min: declared.Options.Min, max: declared.Options.Max}
	var colors []json.RawMessage
	if json.Unmarshal(declared.Options.SeriesColors, &colors) == nil {
		options.seriesColors = len(colors)
	}
	for _, threshold := range declared.Options.Thresholds {
		options.thresholds = append(options.thresholds, threshold.Value)
	}
	return options
}

// widgetDataState reports one widget's data for the dry-run report.
func widgetDataState(widget *dataWidget) *insightsv1.WidgetDataState {
	state := &insightsv1.WidgetDataState{
		WidgetId: boundedWidgetID(widget.id),
		Pointer:  widgetBase(widget.index),
		State:    dataStateOf(widget),
	}
	if widget.signal != nil && widget.signal.SeriesReturned != nil {
		state.SeriesReturned = checkwire.Count(*widget.signal.SeriesReturned)
	}
	if failure := widget.failure; failure != nil {
		state.ErrorCode = failureCode(failure.Code)
	}
	return state
}

// failureCode returns a query error code the report may carry. Codes are fixed
// names; anything else is reported as a generic failure.
func failureCode(code string) string {
	if _, known := queryCodeText[code]; known {
		return code
	}
	return "provider_error"
}

// notRunStates reports the bounded not-run widget states and the number omitted.
// Each widget is reported on its own, so an id that is not a string only blanks that
// widget's id. Documents beyond the widget limit already fail schema validation;
// widgetsOmitted discloses the states beyond the bound rather than hiding them.
func notRunStates(document Dashboard) (states []*insightsv1.WidgetDataState, omitted int) {
	var head struct {
		Widgets json.RawMessage `json:"widgets"`
	}
	states = []*insightsv1.WidgetDataState{}
	if json.Unmarshal(document, &head) != nil {
		return states, 0
	}
	widgets, total, err := boundedArray(head.Widgets, maxDashboardWidgets)
	if err != nil {
		return states, 0
	}
	for i, widget := range widgets {
		states = append(states, &insightsv1.WidgetDataState{WidgetId: boundedWidgetID(widgetIDOf(widget)), Pointer: widgetBase(i), State: insightsv1.DataState_DATA_STATE_NOT_RUN})
	}
	return states, total - len(widgets)
}

// writeDryRunReport writes a dry run that executed, or was asked to. The report
// bytes are the same CheckReport a dry run writes, with the per-widget states
// added after its members, so the list shape stays what clients already read.
func writeDryRunReport(w http.ResponseWriter, report *insightsv1.CheckReport, widgets []*insightsv1.WidgetDataState, widgetsOmitted int) {
	body, err := checkwire.Marshal(report)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "dashboard validation failed")
		return
	}
	var out bytes.Buffer
	out.Write(body[:len(body)-1])
	out.WriteString(`,"widgets":[`)
	for i, state := range widgets {
		encoded, err := checkwire.Marshal(state)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "dashboard validation failed")
			return
		}
		if i > 0 {
			out.WriteByte(',')
		}
		out.Write(encoded)
	}
	out.WriteString("]")
	if widgetsOmitted > 0 {
		out.WriteString(`,"widgetsOmitted":`)
		out.WriteString(strconv.Itoa(widgetsOmitted))
	}
	out.WriteString("}")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(out.Bytes()); err != nil {
		slog.Debug("could not write insights dry run report")
	}
}
