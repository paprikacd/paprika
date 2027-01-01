// Package pyroscope implements a bounded, authorized connector.Connector for
// Grafana Pyroscope's HTTP render API (/pyroscope/render), decoding validated
// Flamebearer v1 responses into a canonical dataframe.Frame on SignalRecords
// without assuming unsettled OTel Profiles Alpha wire formats.
package pyroscope

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/benebsworth/paprika/internal/dataframe"
	"github.com/benebsworth/paprika/internal/observabilitygateway/connector"
	"github.com/benebsworth/paprika/internal/observabilitygateway/connector/httphelp"
)

const (
	// ProviderName identifies this authorized live profile source.
	ProviderName = connector.ProviderPyroscope

	pathRender       = "/pyroscope/render"
	defaultMaxNodes  = 1024
	minMaxNodes      = 64
	maxAllowedNodes  = 4096
	maxQueryWindow   = 24 * time.Hour
	defaultProbeSpan = 5 * time.Minute
	maxResponseBytes = 4 << 20 // 4 MiB hard bound against unbounded profile fetches
)

// Pyroscope is a stateless authorized profile connector.
type Pyroscope struct {
	// Transport optionally overrides the HTTP RoundTripper (used in unit tests).
	Transport http.RoundTripper
}

// New returns a Pyroscope connector.
func New() connector.Connector { return Pyroscope{} }

// Descriptor advertises this connector's capabilities.
func (Pyroscope) Descriptor() connector.Descriptor {
	return connector.Descriptor{
		Name:        connector.ProviderPyroscope,
		Signals:     []connector.Signal{connector.SignalRecords},
		NeedsEgress: true,
	}
}

// ValidateConfig checks endpoint/header config using the shared httphelp schema.
func (Pyroscope) ValidateConfig(config json.RawMessage) error {
	if err := httphelp.ValidateConfig(config); err != nil {
		return fmt.Errorf("validate config: %w", err)
	}
	return nil
}

// Query runs a bounded, authorized Pyroscope profile render fetch and returns
// a validated dataframe.Frame so gateway records checks and Insights both
// consume identical typed profile stack rows.
//
//nolint:gocritic // QueryRequest travels by value by design.
func (p Pyroscope) Query(ctx context.Context, req connector.QueryRequest) (*connector.QueryResult, error) {
	if req.Signal != connector.SignalRecords {
		return unsupported("pyroscope connector supplies bounded profile records only")
	}
	cfg, err := httphelp.ParseConfig(req.Config)
	if err != nil {
		return nil, fmt.Errorf("pyroscope: %w", err)
	}
	query := strings.TrimSpace(req.Query)
	if query == "" {
		return unsupported("a Pyroscope profile selector query is required")
	}
	start, end, rangeErr := resolveProfileWindow(req.Range)
	if rangeErr != "" {
		return unsupported(rangeErr)
	}

	params := url.Values{
		"query":     []string{query},
		"from":      []string{strconv.FormatInt(start.Unix(), 10)},
		"until":     []string{strconv.FormatInt(end.Unix(), 10)},
		"format":    []string{"json"},
		"max-nodes": []string{strconv.Itoa(clampMaxNodes(req.Limit))},
	}
	raw, state, reason := p.fetchBounded(ctx, cfg, params, req.Credentials)
	if state != connector.StateOK {
		return &connector.QueryResult{State: state, Reason: reason}, nil
	}
	return encodeProfileResult(raw, start, end, req.Limit), nil
}

func resolveProfileWindow(rng connector.TimeRange) (start, end time.Time, reason string) {
	start, end = rng.Start, rng.End
	if start.IsZero() && end.IsZero() {
		// Health probes omit explicit range bounds; bound to trailing 5m.
		end = time.Now().UTC()
		start = end.Add(-defaultProbeSpan)
		return start, end, ""
	}
	if start.IsZero() || end.IsZero() || !end.After(start) {
		return time.Time{}, time.Time{}, "a valid non-empty time range is required for profile queries"
	}
	if end.Sub(start) > maxQueryWindow {
		return time.Time{}, time.Time{}, "profile query window exceeds the 24h maximum bound"
	}
	return start, end, ""
}

func encodeProfileResult(raw []byte, start, end time.Time, limit int) *connector.QueryResult {
	decoded, err := DecodeRenderResponse(raw)
	if err != nil {
		return &connector.QueryResult{
			State:  connector.StateError,
			Reason: "invalid Pyroscope profile payload: " + err.Error(),
		}
	}
	durationSec := max(int(end.Sub(start).Seconds()), 1)
	frame, err := EncodeDecodedProfileAsFrame(decoded, durationSec, limit)
	if err != nil {
		return &connector.QueryResult{
			State:  connector.StateError,
			Reason: "unable to normalize Pyroscope profile into bounded records",
		}
	}
	encoded, err := json.Marshal(frame)
	if err != nil {
		return &connector.QueryResult{
			State:  connector.StateError,
			Reason: "unable to encode Pyroscope record frame",
		}
	}
	return &connector.QueryResult{State: connector.StateOK, Data: encoded}
}

func clampMaxNodes(requested int) int {
	if requested <= 0 {
		return defaultMaxNodes
	}
	if requested < minMaxNodes {
		return minMaxNodes
	}
	if requested > maxAllowedNodes {
		return maxAllowedNodes
	}
	return requested
}

func (p Pyroscope) fetchBounded(
	ctx context.Context,
	cfg httphelp.Config,
	params url.Values,
	creds []byte,
) (raw json.RawMessage, state connector.State, reason string) {
	httpReq, reqReason := buildPyroscopeRequest(ctx, cfg, params, creds)
	if reqReason != "" {
		return nil, connector.StateError, reqReason
	}

	client := &http.Client{
		Transport:     p.Transport,
		Timeout:       30 * time.Second,
		CheckRedirect: httphelp.RejectRedirect,
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, connector.StateError, classifyProfileTransportErr(err)
	}
	defer func() { _ = resp.Body.Close() }() //nolint:errcheck // best-effort close after bounded response read

	if st, statusReason := classifyProfileHTTPStatus(resp.StatusCode); st != connector.StateOK {
		return nil, st, statusReason
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, connector.StateError, "failed reading profile response body"
	}
	if len(body) > maxResponseBytes {
		return nil, connector.StateError, "profile response exceeded 4 MiB bound"
	}
	return json.RawMessage(body), connector.StateOK, ""
}

func buildPyroscopeRequest(ctx context.Context, cfg httphelp.Config, params url.Values, creds []byte) (req *http.Request, reason string) {
	base, err := url.Parse(strings.TrimRight(cfg.Endpoint, "/") + pathRender)
	if err != nil {
		return nil, "invalid Pyroscope endpoint configuration"
	}
	base.RawQuery = params.Encode()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String(), http.NoBody)
	if err != nil {
		return nil, "unable to build Pyroscope request"
	}
	httpReq.Header.Set("Accept", "application/json")
	for k, v := range cfg.Headers {
		httpReq.Header.Set(k, v)
	}
	applyProfileAuth(httpReq, creds)
	return httpReq, ""
}

func applyProfileAuth(req *http.Request, creds []byte) {
	token := strings.TrimSpace(string(creds))
	if token == "" {
		return
	}
	lower := strings.ToLower(token)
	if strings.HasPrefix(lower, "bearer ") || strings.HasPrefix(lower, "basic ") {
		req.Header.Set("Authorization", token)
		return
	}
	req.Header.Set("Authorization", "Bearer "+token)
}

func classifyProfileTransportErr(err error) string {
	if errors.Is(err, context.Canceled) {
		return "profile query cancelled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "profile query timed out"
	}
	return "profile backend request failed"
}

func classifyProfileHTTPStatus(code int) (state connector.State, reason string) {
	if code == http.StatusUnauthorized || code == http.StatusForbidden {
		return connector.StateForbidden, "profile backend refused credentials"
	}
	if code == http.StatusNotFound {
		return connector.StateNotAvailable, "requested profile was not found"
	}
	if code < 200 || code >= 300 {
		return connector.StateError, fmt.Sprintf("profile backend returned status %d", code)
	}
	return connector.StateOK, ""
}

func unsupported(reason string) (*connector.QueryResult, error) {
	return &connector.QueryResult{
		State:  connector.StateNotAvailable,
		Reason: reason,
	}, fmt.Errorf("%w: %s", connector.ErrUnsupported, reason)
}

// DecodedStack is one validated exclusive leaf stack decoded from a Pyroscope wire response.
type DecodedStack struct {
	Stack            []string `json:"stack"`
	ExclusiveSamples int64    `json:"exclusiveSamples"`
	RawAddress       string   `json:"rawAddress,omitempty"`
}

// DecodedProfile is the validated wire-level profile extracted from Flamebearer v1 JSON.
type DecodedProfile struct {
	AppName      string         `json:"appName"`
	SpyName      string         `json:"spyName"`
	ProfileType  string         `json:"profileType"`
	Units        string         `json:"units"`
	SampleRate   float64        `json:"sampleRate"`
	TotalTicks   int64          `json:"totalTicks"`
	Partial      bool           `json:"partial"`
	PartialNote  string         `json:"partialNote,omitempty"`
	BuildID      string         `json:"buildId,omitempty"`
	SymbolStatus string         `json:"symbolStatus"`
	Stacks       []DecodedStack `json:"stacks"`
}

// EncodeDecodedProfileAsFrame projects a validated Pyroscope profile into the
// canonical gateway dataframe.Frame contract (<= 1000 bounded scalar rows).
func EncodeDecodedProfileAsFrame(decoded *DecodedProfile, durationSeconds, rowLimit int) (*dataframe.Frame, error) {
	if decoded == nil {
		return nil, errors.New("decoded profile is required")
	}
	limit := dataframe.MaxRows
	if rowLimit > 0 && rowLimit < limit {
		limit = rowLimit
	}
	truncated := decoded.Partial
	stacks := decoded.Stacks
	if len(stacks) > limit {
		stacks = stacks[:limit]
		truncated = true
	}

	rows := make([][]any, 0, len(stacks))
	for _, s := range stacks {
		leaf := ""
		if len(s.Stack) > 0 {
			leaf = s.Stack[len(s.Stack)-1]
		}
		rows = append(rows, []any{
			strings.Join(s.Stack, ";"),
			leaf,
			s.RawAddress,
			float64(s.ExclusiveSamples),
			decoded.SampleRate,
			decoded.ProfileType,
			decoded.Units,
			decoded.BuildID,
			decoded.SymbolStatus,
			decoded.Partial || truncated,
			float64(durationSeconds),
		})
	}

	frame := &dataframe.Frame{
		Columns: []dataframe.Column{
			{Key: "call_path", Label: "Call path", Type: "string"},
			{Key: "frame", Label: "Frame", Type: "string"},
			{Key: "raw_address", Label: "Raw address", Type: "string"},
			{Key: "exclusive_samples", Label: "Exclusive samples", Type: "number", Unit: decoded.Units},
			{Key: "sample_rate_hz", Label: "Sample rate", Type: "number", Unit: "Hz"},
			{Key: "profile_type", Label: "Profile type", Type: "string"},
			{Key: "unit", Label: "Unit", Type: "string"},
			{Key: "build_id", Label: "Build ID", Type: "string"},
			{Key: "symbol_status", Label: "Symbol status", Type: "string"},
			{Key: "partial", Label: "Partial", Type: "boolean"},
			{Key: "duration_seconds", Label: "Duration", Type: "number", Unit: "s"},
		},
		Rows:      rows,
		Truncated: truncated,
	}
	if err := dataframe.Validate(frame); err != nil {
		return nil, fmt.Errorf("validate pyroscope frame: %w", err)
	}
	return frame, nil
}

type flamebearerEnvelope struct {
	Version     int `json:"version"`
	Flamebearer struct {
		Names    []string  `json:"names"`
		Levels   [][]int64 `json:"levels"`
		NumTicks int64     `json:"numTicks"`
	} `json:"flamebearer"`
	Metadata struct {
		Format     string  `json:"format"`
		AppName    string  `json:"appName"`
		Name       string  `json:"name"`
		SpyName    string  `json:"spyName"`
		Units      string  `json:"units"`
		SampleRate float64 `json:"sampleRate"`
		BuildID    string  `json:"buildId"`
		Truncated  bool    `json:"truncated"`
	} `json:"metadata"`
}

type flamebearerFrameNode struct {
	start  int64
	total  int64
	self   int64
	label  string
	parent *flamebearerFrameNode
}

// DecodeRenderResponse validates and decodes a Pyroscope Flamebearer v1 single profile.
func DecodeRenderResponse(raw []byte) (*DecodedProfile, error) {
	var env flamebearerEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("malformed JSON: %w", err)
	}
	if err := validateFlamebearerEnvelope(&env); err != nil {
		return nil, err
	}

	stacks, sumExclusive, rawAddrCount, symbolizedCount, err := decodeFlamebearerLevels(env.Flamebearer.Levels, env.Flamebearer.Names)
	if err != nil {
		return nil, err
	}
	if env.Flamebearer.NumTicks > 0 && sumExclusive != env.Flamebearer.NumTicks {
		return nil, fmt.Errorf("exclusive sample total (%d) does not reconcile with numTicks (%d)", sumExclusive, env.Flamebearer.NumTicks)
	}

	profileType, unit := classifyPyroscopeUnit(env.Metadata.Units)
	sampleRate := env.Metadata.SampleRate
	if sampleRate <= 0 {
		sampleRate = 100
	}
	appName := env.Metadata.AppName
	if appName == "" {
		appName = env.Metadata.Name
	}

	partial := env.Metadata.Truncated
	partialNote := ""
	if partial {
		partialNote = "Pyroscope truncated nodes to max-nodes limit."
	}

	return &DecodedProfile{
		AppName:      appName,
		SpyName:      env.Metadata.SpyName,
		ProfileType:  profileType,
		Units:        unit,
		SampleRate:   sampleRate,
		TotalTicks:   env.Flamebearer.NumTicks,
		Partial:      partial,
		PartialNote:  partialNote,
		BuildID:      env.Metadata.BuildID,
		SymbolStatus: classifySymbolStatus(rawAddrCount, symbolizedCount),
		Stacks:       stacks,
	}, nil
}

func validateFlamebearerEnvelope(env *flamebearerEnvelope) error {
	if env.Version != 0 && env.Version != 1 {
		return fmt.Errorf("unsupported flamebearer version %d", env.Version)
	}
	if env.Metadata.Format != "" && env.Metadata.Format != "single" {
		return fmt.Errorf("only single flamebearer profiles are supported (got %q)", env.Metadata.Format)
	}
	if len(env.Flamebearer.Names) == 0 && env.Flamebearer.NumTicks > 0 {
		return errors.New("non-zero profile missing symbol table")
	}
	if len(env.Flamebearer.Names) > 20000 {
		return errors.New("profile exceeds 20,000 symbol bound")
	}
	if len(env.Flamebearer.Levels) > 129 {
		return errors.New("profile exceeds 128 stack depth bound")
	}
	return nil
}

type flamebearerLevelResult struct {
	row             []*flamebearerFrameNode
	stacks          []DecodedStack
	sumExclusive    int64
	rawAddrCount    int
	symbolizedCount int
}

func decodeFlamebearerLevels(levels [][]int64, names []string) (stacks []DecodedStack, sumExclusive int64, rawAddrCount, symbolizedCount int, err error) {
	perDepth := make([][]*flamebearerFrameNode, len(levels))
	for depth, level := range levels {
		var parentRow []*flamebearerFrameNode
		if depth > 0 {
			parentRow = perDepth[depth-1]
		}
		res, rowErr := decodeFlamebearerLevel(depth, level, names, parentRow)
		if rowErr != nil {
			return nil, 0, 0, 0, rowErr
		}
		perDepth[depth] = res.row
		stacks = append(stacks, res.stacks...)
		sumExclusive += res.sumExclusive
		rawAddrCount += res.rawAddrCount
		symbolizedCount += res.symbolizedCount
	}
	return stacks, sumExclusive, rawAddrCount, symbolizedCount, nil
}

func validateFlamebearerFrame(depth int, total, self, nameIdx int64, namesLen int) error {
	if total < 0 || self < 0 || self > total {
		return fmt.Errorf("invalid frame accounting at depth %d", depth)
	}
	if nameIdx < 0 || int(nameIdx) >= namesLen {
		return fmt.Errorf("symbol index %d out of range", nameIdx)
	}
	return nil
}

func decodeFlamebearerLevel(
	depth int,
	level []int64,
	names []string,
	parentRow []*flamebearerFrameNode,
) (flamebearerLevelResult, error) {
	if len(level)%4 != 0 {
		return flamebearerLevelResult{}, fmt.Errorf("level %d must have 4 integers per frame", depth)
	}
	var prevEnd int64
	res := flamebearerLevelResult{
		row: make([]*flamebearerFrameNode, 0, len(level)/4),
	}
	for i := 0; i < len(level); i += 4 {
		delta, total, self, nameIdx := level[i], level[i+1], level[i+2], level[i+3]
		if frameErr := validateFlamebearerFrame(depth, total, self, nameIdx, len(names)); frameErr != nil {
			return flamebearerLevelResult{}, frameErr
		}
		start := prevEnd + delta
		prevEnd = start + total
		parent, parentErr := findContainingParent(depth, parentRow, start, total, names[nameIdx])
		if parentErr != nil {
			return flamebearerLevelResult{}, parentErr
		}
		node := &flamebearerFrameNode{start: start, total: total, self: self, label: names[nameIdx], parent: parent}
		res.row = append(res.row, node)
		if self <= 0 {
			continue
		}
		rawAddr := ""
		if strings.HasPrefix(node.label, "0x") {
			rawAddr = node.label
			res.rawAddrCount++
		} else {
			res.symbolizedCount++
		}
		res.stacks = append(res.stacks, DecodedStack{Stack: buildStackPath(node), ExclusiveSamples: self, RawAddress: rawAddr})
		res.sumExclusive += self
	}
	return res, nil
}

func findContainingParent(depth int, parentRow []*flamebearerFrameNode, start, total int64, name string) (*flamebearerFrameNode, error) {
	if depth == 0 {
		return nil, nil
	}
	for _, cand := range parentRow {
		if start >= cand.start && start+total <= cand.start+cand.total {
			return cand, nil
		}
	}
	return nil, fmt.Errorf("frame %q at depth %d has no containing parent", name, depth)
}

func classifySymbolStatus(rawAddrCount, symbolizedCount int) string {
	if rawAddrCount > 0 && symbolizedCount > 0 {
		return "partial_symbols"
	}
	if rawAddrCount > 0 {
		return "raw_addresses"
	}
	return "symbolized"
}

func buildStackPath(leaf *flamebearerFrameNode) []string {
	var rev []string
	for cur := leaf; cur != nil; cur = cur.parent {
		rev = append(rev, cur.label)
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	// Strip synthetic flamebearer "total" wrapper if present so call path starts at root frame.
	if len(rev) > 1 && rev[0] == "total" {
		return rev[1:]
	}
	return rev
}

func classifyPyroscopeUnit(rawUnit string) (profileType, canonicalUnit string) {
	switch strings.ToLower(strings.TrimSpace(rawUnit)) {
	case "", "samples", "cpu", "nanoseconds", "milliseconds":
		return "cpu", "samples"
	case "bytes":
		return "alloc_space", "bytes"
	case "objects":
		return "alloc_objects", "objects"
	case "goroutines":
		return "goroutines", "samples"
	default:
		return "cpu", strings.ToLower(strings.TrimSpace(rawUnit))
	}
}
