// Package opencost implements a bounded, authorized connector.Connector for
// OpenCost's /allocation/compute API, emitting interval-aware reconciled cost
// allocation rows as a validated dataframe.Frame on SignalRecords.
//
// Bounded interval totals (e.g. 24h) are NEVER stored in monthlyAmount or
// silently rescaled, and __idle__ / __unallocated__ entries remain explicitly
// labelled "unallocated" rather than redistributed across cohorts.
package opencost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/benebsworth/paprika/internal/dataframe"
	"github.com/benebsworth/paprika/internal/observabilitygateway/connector"
	"github.com/benebsworth/paprika/internal/observabilitygateway/connector/httphelp"
)

const (
	pathAllocation   = "/allocation/compute"
	maxWindowHours   = 24 * 7
	maxResponseBytes = 4 << 20
)

var (
	windowHoursPattern = regexp.MustCompile(`^([1-9]\d{0,2})h$`)
	safeAggregate      = regexp.MustCompile(`^(namespace|pod|controller|service|node|cluster|label:[a-zA-Z0-9_./-]{1,64})$`)
	safeCurrency       = regexp.MustCompile(`^[A-Z]{3}$`)
)

// OpenCost is a stateless authorized OpenCost allocation connector.
type OpenCost struct {
	Transport http.RoundTripper
}

// New returns an OpenCost connector.
func New() connector.Connector { return OpenCost{} }

// Descriptor advertises OpenCost's gateway capabilities.
func (OpenCost) Descriptor() connector.Descriptor {
	return connector.Descriptor{
		Name:        connector.ProviderOpenCost,
		Signals:     []connector.Signal{connector.SignalRecords},
		NeedsEgress: true,
	}
}

// ValidateConfig validates endpoint/headers/TLS via httphelp.
func (OpenCost) ValidateConfig(config json.RawMessage) error {
	if err := httphelp.ValidateConfig(config); err != nil {
		return fmt.Errorf("validate config: %w", err)
	}
	return nil
}

type allocationQuerySpec struct {
	Window     string `json:"window"`
	Aggregate  string `json:"aggregate,omitempty"`
	Currency   string `json:"currency,omitempty"`
	ControlKey string `json:"controlKey,omitempty"`
	CanaryKey  string `json:"canaryKey,omitempty"`
}

func parseQuerySpec(raw string, rng connector.TimeRange) (spec allocationQuerySpec, hours int, reason string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return allocationQuerySpec{}, 0, "an OpenCost allocation window or JSON query is required"
	}
	spec, reason = decodeAllocationSpec(trimmed)
	if reason != "" {
		return allocationQuerySpec{}, 0, reason
	}
	hours, reason = resolveWindowHours(&spec, rng)
	if reason != "" {
		return allocationQuerySpec{}, 0, reason
	}
	if reason = normalizeSpecDimensions(&spec); reason != "" {
		return allocationQuerySpec{}, 0, reason
	}
	return spec, hours, ""
}

func decodeAllocationSpec(trimmed string) (spec allocationQuerySpec, reason string) {
	if !strings.HasPrefix(trimmed, "{") {
		spec.Window = trimmed
		return spec, ""
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&spec); err != nil {
		return allocationQuerySpec{}, "invalid OpenCost JSON query specification"
	}
	return spec, ""
}

func resolveWindowHours(spec *allocationQuerySpec, rng connector.TimeRange) (hours int, reason string) {
	if spec.Window == "" && !rng.Start.IsZero() && !rng.End.IsZero() && rng.End.After(rng.Start) {
		h := max(int(math.Ceil(rng.End.Sub(rng.Start).Hours())), 1)
		spec.Window = fmt.Sprintf("%dh", h)
	}
	match := windowHoursPattern.FindStringSubmatch(spec.Window)
	if len(match) != 2 {
		return 0, "window must be an explicit bounded hour span such as 24h"
	}
	parsed, err := strconv.Atoi(match[1])
	if err != nil || parsed <= 0 || parsed > maxWindowHours {
		return 0, fmt.Sprintf("window must be between 1h and %dh", maxWindowHours)
	}
	return parsed, ""
}

func normalizeSpecDimensions(spec *allocationQuerySpec) string {
	if spec.Aggregate == "" {
		spec.Aggregate = "label:version"
	}
	if !safeAggregate.MatchString(spec.Aggregate) {
		return "aggregate must be an allowlisted OpenCost dimension"
	}
	if spec.Currency == "" {
		spec.Currency = "USD"
	}
	spec.Currency = strings.ToUpper(strings.TrimSpace(spec.Currency))
	if !safeCurrency.MatchString(spec.Currency) {
		return "currency must be a 3-letter ISO code"
	}
	return ""
}

type openCostEnvelope struct {
	Code int `json:"code"`
	Data []map[string]struct {
		CPUCost          float64 `json:"cpuCost"`
		RAMCost          float64 `json:"ramCost"`
		GPUCost          float64 `json:"gpuCost"`
		PVCost           float64 `json:"pvCost"`
		NetworkCost      float64 `json:"networkCost"`
		LoadBalancerCost float64 `json:"loadBalancerCost"`
		SharedCost       float64 `json:"sharedCost"`
		ExternalCost     float64 `json:"externalCost"`
	} `json:"data"`
}

type cohortCategorySums struct {
	compute float64
	db      float64
	net     float64
	obs     float64
}

// Query fetches a bounded OpenCost allocation pool and returns a validated
// dataframe.Frame keeping unallocated/idle spend explicitly separated.
//
//nolint:gocritic // QueryRequest travels by value by design.
func (o OpenCost) Query(ctx context.Context, req connector.QueryRequest) (*connector.QueryResult, error) {
	if req.Signal != connector.SignalRecords {
		return unsupported("opencost connector supplies bounded allocation records only")
	}
	cfg, err := httphelp.ParseConfig(req.Config)
	if err != nil {
		return nil, fmt.Errorf("opencost: %w", err)
	}
	spec, hours, reason := parseQuerySpec(req.Query, req.Range)
	if reason != "" {
		return unsupported(reason)
	}

	params := url.Values{
		"window":      []string{spec.Window},
		"aggregate":   []string{spec.Aggregate},
		"includeIdle": []string{"true"},
	}
	raw, state, errReason := o.fetchBounded(ctx, cfg, params, req.Credentials)
	if state != connector.StateOK {
		return &connector.QueryResult{State: state, Reason: errReason}, nil
	}

	var env openCostEnvelope
	if unmarshalErr := json.Unmarshal(raw, &env); unmarshalErr != nil {
		return &connector.QueryResult{State: connector.StateError, Reason: "malformed OpenCost allocation response"}, nil
	}

	cohorts := aggregateAllocations(&env, &spec)
	frame := buildAllocationFrame(cohorts, &spec, hours, req.Limit)
	if valErr := dataframe.Validate(frame); valErr != nil {
		return &connector.QueryResult{State: connector.StateError, Reason: "OpenCost record frame exceeded bounds"}, nil
	}
	encoded, marshalErr := json.Marshal(frame)
	if marshalErr != nil {
		return &connector.QueryResult{State: connector.StateError, Reason: "unable to encode OpenCost record frame"}, nil
	}
	return &connector.QueryResult{State: connector.StateOK, Data: encoded}, nil
}

func aggregateAllocations(env *openCostEnvelope, spec *allocationQuerySpec) map[string]*cohortCategorySums {
	cohorts := make(map[string]*cohortCategorySums)
	for _, bucket := range env.Data {
		for rawName, entry := range bucket {
			cohort := classifyCohort(rawName, spec.ControlKey, spec.CanaryKey)
			s, ok := cohorts[cohort]
			if !ok {
				s = &cohortCategorySums{}
				cohorts[cohort] = s
			}
			s.compute += sanitizeCost(entry.CPUCost) + sanitizeCost(entry.RAMCost) + sanitizeCost(entry.GPUCost)
			s.db += sanitizeCost(entry.PVCost) + sanitizeCost(entry.ExternalCost)
			s.net += sanitizeCost(entry.NetworkCost) + sanitizeCost(entry.LoadBalancerCost)
			s.obs += sanitizeCost(entry.SharedCost)
		}
	}
	return cohorts
}

func buildAllocationFrame(cohorts map[string]*cohortCategorySums, spec *allocationQuerySpec, hours, reqLimit int) *dataframe.Frame {
	names := make([]string, 0, len(cohorts))
	for name := range cohorts {
		names = append(names, name)
	}
	sort.Strings(names)

	categories := []struct {
		name string
		rule string
		pick func(*cohortCategorySums) float64
	}{
		{"Compute", "OpenCost CPU+RAM+GPU allocation", func(s *cohortCategorySums) float64 { return s.compute }},
		{"Database", "OpenCost persistent volume & external DB allocation", func(s *cohortCategorySums) float64 { return s.db }},
		{"Network", "OpenCost network & load-balancer allocation", func(s *cohortCategorySums) float64 { return s.net }},
		{"Observability", "OpenCost shared telemetry & overhead allocation", func(s *cohortCategorySums) float64 { return s.obs }},
	}

	limit := dataframe.MaxRows
	if reqLimit > 0 && reqLimit < limit {
		limit = reqLimit
	}
	rows := make([][]any, 0, min(len(names)*len(categories), limit))
	truncated := false
	for _, cohort := range names {
		s := cohorts[cohort]
		for _, cat := range categories {
			if len(rows) >= limit {
				truncated = true
				break
			}
			rows = append(rows, []any{
				cohort,
				cat.name,
				math.Round(cat.pick(s)*1_000_000) / 1_000_000,
				spec.Currency,
				float64(hours),
				"list_price_allocation",
				cat.rule,
			})
		}
		if truncated {
			break
		}
	}

	return &dataframe.Frame{
		Columns: []dataframe.Column{
			{Key: "cohort", Label: "Cohort", Type: "string"},
			{Key: "category", Label: "Category", Type: "string"},
			{Key: "amount", Label: "Amount", Type: "number", Unit: spec.Currency},
			{Key: "currency", Label: "Currency", Type: "string"},
			{Key: "interval_hours", Label: "Interval hours", Type: "number", Unit: "h"},
			{Key: "basis", Label: "Basis", Type: "string"},
			{Key: "allocation_rule", Label: "Allocation rule", Type: "string"},
		},
		Rows:      rows,
		Truncated: truncated,
	}
}

func classifyCohort(rawName, controlKey, canaryKey string) string {
	if rawName == "" || rawName == "__idle__" || rawName == "__unallocated__" {
		return "unallocated"
	}
	if controlKey != "" && rawName == controlKey {
		return "control"
	}
	if canaryKey != "" && rawName == canaryKey {
		return "canary"
	}
	if controlKey != "" || canaryKey != "" {
		// Unmatched cohorts never silently fold into control or canary.
		return "unallocated"
	}
	return rawName
}

func sanitizeCost(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return v
}

func (o OpenCost) fetchBounded(
	ctx context.Context,
	cfg httphelp.Config,
	params url.Values,
	creds []byte,
) (raw json.RawMessage, state connector.State, reason string) {
	httpReq, reqReason := buildOpenCostRequest(ctx, cfg, params, creds)
	if reqReason != "" {
		return nil, connector.StateError, reqReason
	}

	client := &http.Client{
		Transport:     o.Transport,
		Timeout:       30 * time.Second,
		CheckRedirect: httphelp.RejectRedirect,
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, connector.StateError, classifyTransportError(err)
	}
	defer func() { _ = resp.Body.Close() }() //nolint:errcheck // best-effort close after bounded response read

	if st, statusReason := classifyStatusCode(resp.StatusCode); st != connector.StateOK {
		return nil, st, statusReason
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, connector.StateError, "failed reading OpenCost response"
	}
	if len(body) > maxResponseBytes {
		return nil, connector.StateError, "OpenCost response exceeded 4 MiB bound"
	}
	return json.RawMessage(body), connector.StateOK, ""
}

func buildOpenCostRequest(ctx context.Context, cfg httphelp.Config, params url.Values, creds []byte) (req *http.Request, reason string) {
	u, err := url.Parse(strings.TrimRight(cfg.Endpoint, "/") + pathAllocation)
	if err != nil {
		return nil, "invalid OpenCost endpoint configuration"
	}
	u.RawQuery = params.Encode()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return nil, "unable to build OpenCost request"
	}
	httpReq.Header.Set("Accept", "application/json")
	for k, v := range cfg.Headers {
		httpReq.Header.Set(k, v)
	}
	applyAuthHeader(httpReq, creds)
	return httpReq, ""
}

func applyAuthHeader(req *http.Request, creds []byte) {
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

func classifyTransportError(err error) string {
	if errors.Is(err, context.Canceled) {
		return "cost allocation query cancelled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "cost allocation query timed out"
	}
	return "cost backend request failed"
}

func classifyStatusCode(code int) (state connector.State, reason string) {
	if code == http.StatusUnauthorized || code == http.StatusForbidden {
		return connector.StateForbidden, "cost backend refused credentials"
	}
	if code == http.StatusNotFound {
		return connector.StateNotAvailable, "OpenCost allocation endpoint not found"
	}
	if code < 200 || code >= 300 {
		return connector.StateError, fmt.Sprintf("cost backend returned status %d", code)
	}
	return connector.StateOK, ""
}

func unsupported(reason string) (*connector.QueryResult, error) {
	return &connector.QueryResult{
		State:  connector.StateNotAvailable,
		Reason: reason,
	}, fmt.Errorf("%w: %s", connector.ErrUnsupported, reason)
}
