package insights

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/benebsworth/paprika/internal/dataframe"
	"github.com/benebsworth/paprika/internal/observabilitygateway/connector"
)

const (
	defaultLogQueryLimit = 100
	maxLogQueryLimit     = 500
	maxLogQueryWindow    = 24 * time.Hour
	maxLogQueryBytes     = 2048
	maxProfileWindow     = 24 * time.Hour
)

type logQueryHTTPRequest struct {
	ProviderID string `json:"providerId,omitempty"`
	Query      string `json:"query"`
	StartMs    int64  `json:"startMs"`
	EndMs      int64  `json:"endMs"`
	Limit      int    `json:"limit,omitempty"`
}

type logExplorerEntry struct {
	ID          string         `json:"id"`
	TimestampMs int64          `json:"timestampMs"`
	Timestamp   string         `json:"timestamp"`
	Level       string         `json:"level"`
	Service     string         `json:"service"`
	Region      string         `json:"region"`
	Message     string         `json:"message"`
	TraceID     string         `json:"traceId,omitempty"`
	SpanID      string         `json:"spanId,omitempty"`
	Attributes  map[string]any `json:"attributes"`
}

type logQueryHTTPResponse struct {
	Entries    []logExplorerEntry `json:"entries"`
	ProviderID string             `json:"providerId,omitempty"`
	Truncated  bool               `json:"truncated,omitempty"`
}

// queryLogs serves POST /api/logs/query by resolving an authorized gateway log
// provider (explicit providerId or the caller's first Loki provider), running a
// bounded LogQL query over /observe/api/query (signal="logs"), and returning
// normalized entries matching the LogExplorerView LogEntry contract.
func (s *Server) queryLogs(w http.ResponseWriter, r *http.Request) {
	var req logQueryHTTPRequest
	if err := decodeBody(w, r, &req, maxWorkbenchRequestBytes); err != nil {
		writeError(w, http.StatusBadRequest, "invalid log query request")
		return
	}
	limit, err := validateLogQueryRequest(&req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.observe == nil {
		writeError(w, http.StatusServiceUnavailable, "observability gateway is not configured for log queries")
		return
	}
	token, err := delegatedObserveToken(r)
	if err != nil {
		writeProviderError(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.queryBudget)
	defer cancel()

	release, err := s.acquireQuery(ctx)
	if err != nil {
		writeProviderError(w, err)
		return
	}
	defer release()

	s.executeLogExplorerQuery(ctx, w, token, &req, limit)
}

func validateLogQueryRequest(req *logQueryHTTPRequest) (int, error) {
	req.Query = strings.TrimSpace(req.Query)
	if req.Query == "" || len(req.Query) > maxLogQueryBytes {
		return 0, errors.New("a non-empty log query up to 2048 characters is required")
	}
	if req.StartMs <= 0 || req.EndMs <= req.StartMs {
		return 0, errors.New("endMs must be after startMs")
	}
	if time.Duration(req.EndMs-req.StartMs)*time.Millisecond > maxLogQueryWindow {
		return 0, errors.New("log query window may span at most 24 hours")
	}
	limit := req.Limit
	if limit <= 0 {
		limit = defaultLogQueryLimit
	}
	if limit > maxLogQueryLimit {
		limit = maxLogQueryLimit
	}
	return limit, nil
}

func (s *Server) executeLogExplorerQuery(
	ctx context.Context,
	w http.ResponseWriter,
	token string,
	req *logQueryHTTPRequest,
	limit int,
) {
	listing, err := s.observe.providers(ctx, token)
	if err != nil {
		writeProviderError(w, err)
		return
	}
	ref := resolveLogExplorerProviderRef(listing, req.ProviderID)
	if ref == "" {
		writeError(w, http.StatusNotFound, "no authorized log provider found")
		return
	}
	raw, err := s.observe.queryLogs(ctx, token, ref, req.Query, req.StartMs, req.EndMs, limit+1)
	if err != nil {
		writeProviderError(w, err)
		return
	}
	entries, err := DecodeLokiLogEntries(raw)
	if err != nil {
		writeError(w, http.StatusBadGateway, "upstream log provider returned an unreadable payload")
		return
	}
	truncated := len(entries) > limit
	if truncated {
		entries = entries[:limit]
	}
	out := make([]logExplorerEntry, 0, len(entries))
	for i, e := range entries {
		out = append(out, toLogExplorerEntry(i, &e))
	}
	writeJSON(w, http.StatusOK, logQueryHTTPResponse{
		Entries:    out,
		ProviderID: observeProviderID(ref),
		Truncated:  truncated,
	})
}

func resolveLogExplorerProviderRef(listing sharedListing, requested string) string {
	if strings.TrimSpace(requested) != "" {
		return resolveAuthorizedLogProviderRef(listing, requested)
	}
	for _, p := range listing.unsupported {
		if p.Type == connector.ProviderLoki {
			return p.Name
		}
	}
	for i := range listing.providers {
		if listing.providers[i].Type == connector.ProviderLoki {
			return listing.providers[i].ProviderRef
		}
	}
	return ""
}

func toLogExplorerEntry(idx int, e *RawLogEntry) logExplorerEntry {
	level := normalizeLogExplorerLevel(e.Level)
	svc := strings.TrimSpace(e.Service)
	if svc == "" {
		svc = "unknown"
	}
	attrs := map[string]any{}
	if e.TraceID != "" {
		attrs["trace_id"] = e.TraceID
	}
	if e.SpanID != "" {
		attrs["span_id"] = e.SpanID
	}
	return logExplorerEntry{
		ID:          "log-" + strconv.FormatInt(e.TimestampMs, 10) + "-" + strconv.Itoa(idx),
		TimestampMs: e.TimestampMs,
		Timestamp:   time.UnixMilli(e.TimestampMs).UTC().Format(time.RFC3339Nano),
		Level:       level,
		Service:     svc,
		Region:      "",
		Message:     e.Message,
		TraceID:     e.TraceID,
		SpanID:      e.SpanID,
		Attributes:  attrs,
	}
}

func normalizeLogExplorerLevel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug", "trace":
		return "debug"
	case "warn", "warning":
		return "warn"
	case "error", "err", "fatal", "critical", "panic":
		return "error"
	default:
		return "info"
	}
}

type profileCompareHTTPRequest struct {
	// Live gateway mode fields (Pyroscope provider via observability gateway).
	ProviderID      string `json:"providerId,omitempty"`
	Service         string `json:"service,omitempty"`
	Environment     string `json:"environment,omitempty"`
	ControlSelector string `json:"controlSelector,omitempty"`
	CanarySelector  string `json:"canarySelector,omitempty"`
	RangeStartISO   string `json:"rangeStartIso,omitempty"`
	RangeEndISO     string `json:"rangeEndIso,omitempty"`
	MaxNodes        int    `json:"maxNodes,omitempty"`
	ControlRequests *int64 `json:"controlRequests,omitempty"`
	CanaryRequests  *int64 `json:"canaryRequests,omitempty"`

	// Direct/imported mode fields (optional pre-fetched Pyroscope dataframe.Frames
	// or NormalizedProfileCaptures).
	ControlFrame *dataframe.Frame          `json:"controlFrame,omitempty"`
	CanaryFrame  *dataframe.Frame          `json:"canaryFrame,omitempty"`
	Control      *NormalizedProfileCapture `json:"control,omitempty"`
	Canary       *NormalizedProfileCapture `json:"canary,omitempty"`
}

type profileCompareSummary struct {
	Compatible              bool     `json:"compatible"`
	Issues                  []string `json:"issues,omitempty"`
	ControlExclusiveSamples int64    `json:"controlExclusiveSamples"`
	CanaryExclusiveSamples  int64    `json:"canaryExclusiveSamples"`
	DeltaExclusiveSamples   int64    `json:"deltaExclusiveSamples"`
	RelativeChangePercent   *float64 `json:"relativeChangePercent"`
}

type profileCompareHTTPResponse struct {
	Control    *NormalizedProfileCapture `json:"control"`
	Canary     *NormalizedProfileCapture `json:"canary"`
	ProviderID string                    `json:"providerId,omitempty"`
	Summary    profileCompareSummary     `json:"summary"`
}

// compareProfiles serves POST /api/profiles/compare (read-only). It supports both
// authorized live Pyroscope profile queries through the observability gateway and
// direct/imported dataframe.Frame or capture normalization and reconciliation.
func (s *Server) compareProfiles(w http.ResponseWriter, r *http.Request) {
	var req profileCompareHTTPRequest
	if err := decodeBody(w, r, &req, maxWorkbenchRequestBytes); err != nil {
		writeError(w, http.StatusBadRequest, "invalid profile comparison request")
		return
	}
	control, canary, status, msg := s.resolveProfilePair(r, &req)
	if msg != "" {
		writeError(w, status, msg)
		return
	}
	writeJSON(w, http.StatusOK, profileCompareHTTPResponse{
		Control:    control,
		Canary:     canary,
		ProviderID: req.ProviderID,
		Summary:    summarizeProfilePair(control, canary),
	})
}

func (s *Server) resolveProfilePair(
	r *http.Request,
	req *profileCompareHTTPRequest,
) (control, canary *NormalizedProfileCapture, errStatus int, errMsg string) {
	if req.Control != nil && req.Canary != nil {
		return req.Control, req.Canary, 0, ""
	}
	if req.ControlFrame != nil && req.CanaryFrame != nil {
		return decodeSuppliedProfileFrames(req)
	}
	return s.fetchLiveProfilePair(r, req)
}

func decodeSuppliedProfileFrames(req *profileCompareHTTPRequest) (control, canary *NormalizedProfileCapture, errStatus int, errMsg string) {
	svc := strings.TrimSpace(req.Service)
	if svc == "" {
		svc = "service"
	}
	ctrl, err := DecodeProfileFrame(req.ControlFrame, "control", "control", "Control · "+svc, req.ProviderID, 600, req.ControlRequests)
	if err != nil {
		return nil, nil, http.StatusBadRequest, err.Error()
	}
	can, err := DecodeProfileFrame(req.CanaryFrame, "canary", "canary", "Canary · "+svc, req.ProviderID, 600, req.CanaryRequests)
	if err != nil {
		return nil, nil, http.StatusBadRequest, err.Error()
	}
	return ctrl, can, 0, ""
}

func (s *Server) fetchLiveProfilePair(
	r *http.Request,
	req *profileCompareHTTPRequest,
) (control, canary *NormalizedProfileCapture, errStatus int, errMsg string) {
	start, end, err := validateLiveProfileCompareRequest(req)
	if err != nil {
		return nil, nil, http.StatusBadRequest, err.Error()
	}
	provider, err := s.resolveProvider(r, req.ProviderID)
	if err != nil {
		status, msg := providerErrorResponse(err)
		return nil, nil, status, msg
	}
	if !provider.public.supports("records") {
		return nil, nil, http.StatusBadRequest, "selected provider does not support profile record queries"
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.queryBudget)
	defer cancel()

	release, err := s.acquireQuery(ctx)
	if err != nil {
		status, msg := providerErrorResponse(err)
		return nil, nil, status, msg
	}
	defer release()

	ctrl, err := queryAndDecodeProfileCapture(ctx, provider, req, "control", req.ControlSelector, start, end, req.ControlRequests)
	if err != nil {
		status, msg := providerErrorResponse(err)
		return nil, nil, status, msg
	}
	can, err := queryAndDecodeProfileCapture(ctx, provider, req, "canary", req.CanarySelector, start, end, req.CanaryRequests)
	if err != nil {
		status, msg := providerErrorResponse(err)
		return nil, nil, status, msg
	}
	return ctrl, can, 0, ""
}

func validateLiveProfileCompareRequest(req *profileCompareHTTPRequest) (start, end time.Time, err error) {
	if strings.TrimSpace(req.ProviderID) == "" {
		return time.Time{}, time.Time{}, errors.New("providerId is required for live profile comparison")
	}
	if strings.TrimSpace(req.ControlSelector) == "" || strings.TrimSpace(req.CanarySelector) == "" {
		return time.Time{}, time.Time{}, errors.New("controlSelector and canarySelector are required")
	}
	start, err = time.Parse(time.RFC3339, req.RangeStartISO)
	if err != nil {
		return time.Time{}, time.Time{}, errors.New("rangeStartIso must be RFC3339")
	}
	end, err = time.Parse(time.RFC3339, req.RangeEndISO)
	if err != nil || !end.After(start) {
		return time.Time{}, time.Time{}, errors.New("rangeEndIso must be RFC3339 and after rangeStartIso")
	}
	if end.Sub(start) > maxProfileWindow {
		return time.Time{}, time.Time{}, errors.New("profile comparison window may span at most 24 hours")
	}
	return start, end, nil
}

func queryAndDecodeProfileCapture(
	ctx context.Context,
	provider *providerClient,
	req *profileCompareHTTPRequest,
	role, selector string,
	start, end time.Time,
	requests *int64,
) (*NormalizedProfileCapture, error) {
	res, err := provider.query(ctx, &Query{
		ProviderID: provider.public.ID,
		Kind:       "records",
		Query:      selector,
		Start:      float64(start.Unix()),
		End:        float64(end.Unix()),
		Step:       1,
	})
	if err != nil {
		return nil, err
	}
	if res.Records == nil {
		return nil, errUpstream
	}
	rawFrame, err := json.Marshal(res.Records)
	if err != nil {
		return nil, errUpstream
	}
	frame, err := dataframe.Decode(rawFrame)
	if err != nil {
		return nil, errUpstream
	}
	svc := strings.TrimSpace(req.Service)
	if svc == "" {
		svc = provider.public.Name
	}
	label := fmt.Sprintf("%s · %s", strings.ToUpper(role[:1])+role[1:], svc)
	durationSec := max(int(end.Sub(start).Seconds()), 1)
	return DecodeProfileFrame(frame, provider.public.ID+":"+role, role, label, provider.public.ID, durationSec, requests)
}

func summarizeProfilePair(control, canary *NormalizedProfileCapture) profileCompareSummary {
	var issues []string
	compatible := true
	if control.ProfileType != canary.ProfileType {
		compatible = false
		issues = append(issues, fmt.Sprintf("profile type mismatch (%s vs %s)", control.ProfileType, canary.ProfileType))
	}
	if control.Unit != canary.Unit {
		compatible = false
		issues = append(issues, fmt.Sprintf("unit mismatch (%s vs %s)", control.Unit, canary.Unit))
	}
	var ctrlSum, canSum int64
	for _, st := range control.Stacks {
		ctrlSum += st.ExclusiveSamples
	}
	for _, st := range canary.Stacks {
		canSum += st.ExclusiveSamples
	}
	delta := canSum - ctrlSum
	var rel *float64
	if ctrlSum > 0 {
		pct := math.Round((float64(delta)/float64(ctrlSum))*10000) / 100
		rel = &pct
	}
	return profileCompareSummary{
		Compatible:              compatible,
		Issues:                  issues,
		ControlExclusiveSamples: ctrlSum,
		CanaryExclusiveSamples:  canSum,
		DeltaExclusiveSamples:   delta,
		RelativeChangePercent:   rel,
	}
}
