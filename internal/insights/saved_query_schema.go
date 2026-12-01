package insights

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/benebsworth/paprika/internal/insights/variablevalue"
)

const maxSavedQueryBytes = 32 << 10

type SavedQuery struct {
	SchemaVersion int                   `json:"schemaVersion"`
	ID            string                `json:"id"`
	Name          string                `json:"name"`
	Description   string                `json:"description,omitempty"`
	ImageURL      string                `json:"imageUrl,omitempty"`
	Tags          []string              `json:"tags,omitempty"`
	Metadata      map[string]string     `json:"metadata,omitempty"`
	ProviderID    string                `json:"providerId"`
	Kind          string                `json:"kind"`
	Query         string                `json:"query"`
	Parameters    []SavedQueryParameter `json:"parameters,omitempty"`
}

type SavedQueryParameter struct {
	Name  string `json:"name"`
	Label string `json:"label,omitempty"`
	Type  string `json:"type"`
	// Multi makes a string parameter take a list of values. Its default is a list, and an empty list is All.
	Multi        bool            `json:"multi,omitempty"`
	DefaultValue json.RawMessage `json:"defaultValue,omitempty"`
}

// templateKind is the kind a parameter's value fills in a query template: "strings" for a list of values,
// otherwise its type. The template validator and the resolver both key on it.
func (p *SavedQueryParameter) templateKind() string {
	if p.Multi {
		return "strings"
	}
	return p.Type
}

func validateSavedQuery(id string, raw json.RawMessage) (SavedQuery, error) {
	var query SavedQuery
	if !validID.MatchString(id) || len(raw) > maxSavedQueryBytes {
		return query, errors.New("saved query id or size is invalid")
	}
	fields, err := requireObjectShape(raw, []string{"schemaVersion", "id", "name", "providerId", "kind", "query"}, []string{"description", "imageUrl", "tags", "metadata", "parameters"})
	if err != nil {
		return query, err
	}
	if decodeErr := decodeSavedQuery(raw, id, &query); decodeErr != nil {
		return query, decodeErr
	}
	if metadataErr := validateSavedQueryPresentation(fields, &query); metadataErr != nil {
		return query, metadataErr
	}
	types, err := savedQueryParameterTypes(fields)
	if err != nil {
		return query, err
	}
	if err := validateSavedQueryTemplate(trimJS(query.Query), types); err != nil {
		return query, err
	}
	return query, nil
}

// CheckSavedQuery reports the error a save would give a saved query document. The
// document's own id is the one a save validates it under, so a document that is
// missing an id, or holds a non-string one, is refused before any other check.
func CheckSavedQuery(document json.RawMessage) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(document, &fields); err != nil || fields == nil {
		return errors.New("a saved query is a JSON object")
	}
	var id string
	if err := json.Unmarshal(fields["id"], &id); err != nil {
		return errors.New("saved query id must be a string")
	}
	_, err := validateSavedQuery(id, document)
	return err
}

func validSavedQueryImageURL(value string) bool {
	if value == "" || stringUnits(value) > 2048 {
		return false
	}
	if !validImageURLCharacters(value) {
		return false
	}
	if strings.HasPrefix(value, "/") {
		return !strings.HasPrefix(value, "//")
	}
	if !strings.HasPrefix(value, "https://") {
		return false
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil {
		return false
	}
	return validImageURLPort(parsed.Port())
}

// validateListLiteral checks a default for a parameter of several values: a list of bounded, unique strings.
func validateListLiteral(raw json.RawMessage) error {
	var list variablevalue.Value
	if json.Unmarshal(raw, &list) != nil || !list.List || list.Validate() != nil {
		return errors.New("query list values must be arrays of up to 100 unique bounded strings")
	}
	return nil
}

func validateQueryLiteral(raw json.RawMessage, kind string) error {
	if kind == "strings" {
		return validateListLiteral(raw)
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return errors.New("query values must be bounded strings or finite numbers")
	}
	switch v := value.(type) {
	case string:
		if kind != "number" && stringUnits(v) <= 1024 {
			return nil
		}
	case float64:
		if kind != "string" && finite(v) {
			return nil
		}
	}
	return errors.New("query values must match their parameter type: strings up to 1024 characters or finite numbers")
}

// Mirror the frontend literal interpolator: placeholders cannot occur in quoted
// strings, comments, or token fragments, and numeric literals allow @ adjacency.
// This validates template structure; it neither executes nor parses PromQL/TraceQL.
type queryTemplateState struct {
	quote   rune
	comment string
	escaped bool
}

func validateSavedQueryTemplate(query string, types map[string]string) error {
	text := []rune(query)
	state := queryTemplateState{}
	for i := 0; i < len(text); i++ {
		char := text[i]
		var next rune
		if i+1 < len(text) {
			next = text[i+1]
		}
		if char == '{' && next == '{' {
			end, err := validateTemplatePlaceholder(text, i, types, state)
			if err != nil {
				return err
			}
			i = end + 1
			continue
		}
		if state.advance(char, next) {
			i++
		}
	}
	return nil
}

func validateTemplatePlaceholder(text []rune, start int, types map[string]string, state queryTemplateState) (int, error) {
	end := placeholderEnd(text, start)
	if end+1 >= len(text) {
		return 0, errors.New("finish the query parameter placeholder with }}")
	}
	name := string(text[start+2 : end])
	if !validVariableName(name) || types[name] == "" {
		return 0, fmt.Errorf("query placeholder %q must name a declared parameter", name)
	}
	if state.quote != 0 || state.comment != "" {
		return 0, errors.New("query parameters must be whole unquoted literals outside comments")
	}
	if !validPlaceholderBoundaries(text, start, end, types[name]) {
		return 0, errors.New("query parameters must be complete literal values, not token fragments")
	}
	if err := validateListPlaceholder(text, start, name, types[name]); err != nil {
		return 0, err
	}
	return end, nil
}

// placeholderEnd returns the index of the first closing brace of the placeholder that opens at start.
func placeholderEnd(text []rune, start int) int {
	end := start + 2
	for end+1 < len(text) && (text[end] != '}' || text[end+1] != '}') {
		end++
	}
	return end
}

// validateListPlaceholder refuses a list-valued placeholder outside a regex, negated regex or array position.
func validateListPlaceholder(text []rune, start int, name, kind string) error {
	if kind != "strings" || placeholderContext(text, start) != contextNone {
		return nil
	}
	return listPlaceholderError(name, string(text[:start]))
}

// listContext says where a list-valued placeholder sits. A list of values needs a regex or negated-regex
// operator before it, or an element position in a SQL parameters array. It is not valid anywhere else.
type listContext int

const (
	contextNone listContext = iota
	contextRegex
	contextNegated
	contextArray
)

// listContextBefore classifies the template text that precedes a placeholder. Trailing ASCII whitespace is
// ignored. The TypeScript interpolator (drilldown.ts placeholderContext) applies the same rules.
func listContextBefore(before string) listContext {
	trimmed := strings.TrimRight(before, " \t\n\r\f\v")
	switch {
	case strings.HasSuffix(trimmed, "=~"), strings.HasSuffix(trimmed, "|~"):
		return contextRegex
	case strings.HasSuffix(trimmed, "!~"):
		return contextNegated
	case strings.HasSuffix(trimmed, "["), strings.HasSuffix(trimmed, ","):
		return contextArray
	}
	return contextNone
}

func placeholderContext(text []rune, start int) listContext {
	return listContextBefore(string(text[:start]))
}

func listPlaceholderError(name, before string) error {
	if strings.HasSuffix(strings.TrimRight(before, " \t\n\r\f\v"), "=") {
		return fmt.Errorf("variable “%s” holds several values; use =~ or !~ before {{%s}}, not =", name, name)
	}
	return fmt.Errorf("use {{%s}} after =~ or !~, or as an element of a SQL parameters array", name)
}

func validPlaceholderBoundaries(text []rune, start, end int, kind string) bool {
	before := "[(=~!<>:,|&"
	if kind == "number" {
		before += "+-*/%^@"
	}
	return (start == 0 || literalBoundary(text[start-1], before)) && (end+2 >= len(text) || literalBoundary(text[end+2], ",})]|&!<>=:+-*/%^"))
}

func (s *queryTemplateState) advance(char, next rune) bool {
	switch s.comment {
	case "line":
		if char == '\n' || char == '\r' {
			s.comment = ""
		}
		return false
	case "block":
		if char == '*' && next == '/' {
			s.comment = ""
			return true
		}
		return false
	}
	if s.quote != 0 {
		s.advanceQuote(char)
		return false
	}
	return s.startLiteral(char, next)
}

func (s *queryTemplateState) advanceQuote(char rune) {
	if s.quote != '`' && s.escaped {
		s.escaped = false
	} else if s.quote != '`' && char == '\\' {
		s.escaped = true
	} else if char == s.quote {
		s.quote = 0
	}
}

func (s *queryTemplateState) startLiteral(char, next rune) bool {
	if char == '"' || char == '\'' || char == '`' {
		s.quote = char
	} else if char == '#' || (char == '/' && next == '/') {
		s.comment = "line"
	} else if char == '/' && next == '*' {
		s.comment = "block"
		return true
	}
	return false
}

func literalBoundary(char rune, punctuation string) bool {
	// ECMAScript \s also includes BOM, but excludes Unicode NEL.
	return char == '\ufeff' || (char != '\u0085' && unicode.IsSpace(char)) || strings.ContainsRune(punctuation, char)
}

func validateQueryReference(raw json.RawMessage, tooltip bool) error {
	fields, err := requireObjectShape(raw, []string{"id"}, []string{"bindings"})
	if err != nil {
		return err
	}
	var id string
	if json.Unmarshal(fields["id"], &id) != nil || !validID.MatchString(id) {
		return fieldErr("id", "saved query references require a valid id")
	}
	if rawBindings, ok := fields["bindings"]; ok {
		return in("bindings", validateQueryBindings(rawBindings, tooltip))
	}
	return nil
}

func validateSavedQueryTags(tags json.RawMessage) error {
	var values []any
	if json.Unmarshal(tags, &values) != nil || values == nil || len(values) > 12 {
		return errors.New("saved query tags must be an array of at most 12 unique strings")
	}
	seen := map[string]bool{}
	for _, item := range values {
		value, ok := item.(string)
		if !ok || value == "" || value != trimJS(value) || stringUnits(value) > 32 || seen[value] {
			return errors.New("saved query tags require unique trimmed strings of 1–32 characters")
		}
		seen[value] = true
	}
	return nil
}

func validateSavedQueryMetadata(metadata json.RawMessage) error {
	var values map[string]any
	if json.Unmarshal(metadata, &values) != nil || values == nil || len(values) > 12 {
		return errors.New("saved query metadata must be an object of at most 12 string entries")
	}
	for key, item := range values {
		value, ok := item.(string)
		if !ok || !validSavedQueryMetadataEntry(key, value) {
			return errors.New("saved query metadata requires trimmed keys up to 64 characters and string values up to 256 characters, without reserved keys")
		}
	}
	return nil
}

func savedQueryParameterTypes(fields map[string]json.RawMessage) (map[string]string, error) {
	types := map[string]string{}
	parameters, ok := fields["parameters"]
	if !ok {
		return types, nil
	}
	var items []json.RawMessage
	if json.Unmarshal(parameters, &items) != nil || items == nil || len(items) > 20 {
		return nil, errors.New("saved query parameters must be an array of at most 20 entries")
	}
	for _, item := range items {
		if err := validateSavedQueryParameter(item, types); err != nil {
			return nil, err
		}
	}
	return types, nil
}

func validateSavedQueryParameter(item json.RawMessage, types map[string]string) error {
	fields, err := requireObjectShape(item, []string{"name", "type"}, []string{"label", "defaultValue", "multi"})
	if err != nil {
		return err
	}
	var parameter SavedQueryParameter
	if json.Unmarshal(item, &parameter) != nil || !validVariableName(parameter.Name) || types[parameter.Name] != "" || textLength(parameter.Label) > 80 || (parameter.Type != "string" && parameter.Type != "number") {
		return errors.New("saved query parameters require unique valid names, bounded labels, and string or number types")
	}
	if err := validateSeveralValues(&parameter); err != nil {
		return err
	}
	if err := validateParameterDefault(fields, &parameter); err != nil {
		return err
	}
	types[parameter.Name] = parameter.templateKind()
	return nil
}

// validateSeveralValues allows a several-values flag only on a string parameter.
func validateSeveralValues(parameter *SavedQueryParameter) error {
	if parameter.Multi && parameter.Type != "string" {
		return errors.New("only a string parameter can take several values")
	}
	return nil
}

// validateParameterDefault checks a parameter's default when it has one, in the parameter's template kind.
func validateParameterDefault(fields map[string]json.RawMessage, parameter *SavedQueryParameter) error {
	value, ok := fields["defaultValue"]
	if !ok {
		return nil
	}
	return validateQueryLiteral(value, parameter.templateKind())
}

func decodeSavedQuery(raw json.RawMessage, id string, query *SavedQuery) error {
	if json.Unmarshal(raw, query) != nil || query.SchemaVersion != 1 || query.ID != id || !validID.MatchString(query.ProviderID) || (query.Kind != "metrics" && query.Kind != "traces" && query.Kind != "records") {
		return errors.New("saved query requires schemaVersion 1, matching id, provider ID, and metrics, traces or records kind")
	}
	return validateSavedQueryText(query)
}

func validImageURLCharacters(value string) bool {
	for _, char := range value {
		if char <= 0x20 || char == 0x7f || char == '\\' || literalBoundary(char, "") {
			return false
		}
	}
	return true
}

func validImageURLPort(port string) bool {
	if port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number > 65535 {
			return false
		}
	}
	return true
}

func validateQueryBindings(rawBindings json.RawMessage, tooltip bool) error {
	var bindings []json.RawMessage
	if json.Unmarshal(rawBindings, &bindings) != nil || bindings == nil || len(bindings) > 20 {
		return errors.New("saved query bindings must be an array of at most 20 entries")
	}
	seen := map[string]bool{}
	for i, rawBinding := range bindings {
		if err := validateQueryBinding(rawBinding, tooltip, seen); err != nil {
			return in(strconv.Itoa(i), err)
		}
	}
	return nil
}

type queryBinding struct {
	Parameter string `json:"parameter"`
	Source    string `json:"source"`
	Variable  string `json:"variable"`
	Label     string `json:"label"`
	Field     string `json:"field"`
}

func validateQueryBinding(rawBinding json.RawMessage, tooltip bool, seen map[string]bool) error {
	var binding queryBinding
	if err := decodeMember(rawBinding, &binding, "saved query bindings require unique valid parameter names"); err != nil {
		return err
	}
	if !validVariableName(binding.Parameter) || seen[binding.Parameter] {
		return fieldErr("parameter", "saved query bindings require unique valid parameter names")
	}
	seen[binding.Parameter] = true
	member, err := queryBindingMember(&binding, tooltip)
	if err != nil {
		return err
	}
	fields, err := requireObjectShape(rawBinding, []string{"parameter", "source", member}, nil)
	if err != nil {
		return err
	}
	if member == "value" {
		if err := validateQueryLiteral(fields[member], ""); err != nil {
			return in(member, err)
		}
	}
	return nil
}

// queryBindingMember names the member a binding source requires. A failure
// points at the member the source needs, or at source when the source is unknown.
func queryBindingMember(binding *queryBinding, tooltip bool) (string, error) {
	var member string
	switch binding.Source {
	case "variable":
		member = "variable"
		if !validVariableName(binding.Variable) {
			return "", fieldErr("variable", "saved query variable bindings require a valid dashboard variable name")
		}
	case "constant":
		member = "value"
	case "label":
		if !validTooltipQueryLabel(tooltip, binding.Label) {
			return "", fieldErr("label", "tooltip label bindings require a label of 1–128 characters")
		}
		member = "label"
	case "field":
		if !validTooltipQueryField(tooltip, binding.Field) {
			return "", fieldErr("field", "tooltip field bindings require value, timestamp, or series")
		}
		member = "field"
	default:
		return "", fieldErr("source", "unsupported saved query binding source")
	}
	return member, nil
}

func validateSavedQueryPresentation(fields map[string]json.RawMessage, query *SavedQuery) error {
	if _, present := fields["imageUrl"]; present && !validSavedQueryImageURL(query.ImageURL) {
		return errors.New("saved query imageUrl requires an HTTPS URL or root-relative path without credentials, up to 2048 characters")
	}
	if raw, present := fields["tags"]; present {
		if err := validateSavedQueryTags(raw); err != nil {
			return err
		}
	}
	if raw, present := fields["metadata"]; present {
		if err := validateSavedQueryMetadata(raw); err != nil {
			return err
		}
	}
	return nil
}

func validSavedQueryMetadataEntry(key, value string) bool {
	return key != "" && key == trimJS(key) && stringUnits(key) <= 64 && stringUnits(value) <= 256 && !reservedObjectKey(key)
}

func validateSavedQueryText(query *SavedQuery) error {
	if trimJS(query.Name) == "" || textLength(trimJS(query.Name)) > 120 || textLength(query.Description) > 500 || trimJS(query.Query) == "" || textLength(trimJS(query.Query)) > 8192 {
		return errors.New("saved query name, description, or query exceeds its bounds")
	}
	return nil
}

func validTooltipQueryLabel(tooltip bool, label string) bool {
	return tooltip && label != "" && textLength(label) <= 128
}
func validTooltipQueryField(tooltip bool, field string) bool {
	return tooltip && slices.Contains([]string{"value", "timestamp", "series"}, field)
}
