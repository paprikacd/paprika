package insights

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const maxMetadataValues = 1000
const metadataCacheBytes = 256 << 10
const metadataTTL = 30 * time.Second

var validPromLabel = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,127}$`)
var validPromMetric = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]{0,255}$`)
var validTempoTag = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_.-]{0,127}$`)

type metadataCacheEntry struct {
	result  MetadataResult
	expires time.Time
	bytes   int
}

// metadataQuery is one metadata lookup. Start and End are Unix seconds. Both zero means the trailing
// 24 hours, and a window is cached at 60 second resolution.
type metadataQuery struct {
	Kind     string
	Label    string
	Metric   string
	Selector string
	Start    int64
	End      int64
}

// maxMetadataWindow bounds how far back a label lookup may reach, so one request cannot ask a provider for a
// whole retention period of series.
const maxMetadataWindow = 31 * 24 * time.Hour

// validSeriesSelector accepts a bare metric name or one brace-enclosed matcher list. A selector is a fixed
// template with values already quoted, so it carries no other syntax.
var validSeriesSelector = regexp.MustCompile(`^(?:[A-Za-z_:][A-Za-z0-9_:]*)?\{[^{}]*\}$|^[A-Za-z_:][A-Za-z0-9_:]*$`)

//nolint:cyclop // dispatches each supported metadata kind with explicit provider guards
func (p *providerClient) metadata(ctx context.Context, q *metadataQuery) (MetadataResult, error) {
	if p.remote == nil && p.public.Type != "prometheus" && p.public.Type != "tempo" {
		return MetadataResult{}, errors.New("metric label discovery is unavailable for this provider; use its documented operations or SQL schema")
	}
	if q.Selector != "" && p.public.Type != "prometheus" {
		return MetadataResult{}, errors.New("a series selector needs a Prometheus provider")
	}
	now := time.Now()
	start, end, window, err := metadataWindow(q, now)
	if err != nil {
		return MetadataResult{}, err
	}
	key := q.Kind + "\x00" + q.Label + "\x00" + q.Metric + "\x00" + q.Selector + "\x00" + window
	if cached, ok := p.cachedMetadata(key, now); ok {
		return cached, nil
	}
	if q.Kind == "series" {
		series, seriesErr := p.metricSeries(ctx, q.Metric, now)
		if seriesErr == nil {
			p.cacheMetadata(key, series, now)
		}
		return series, seriesErr
	}
	if q.Kind == "metric_metadata" {
		info, infoErr := p.metricInfo(ctx, q.Metric)
		if infoErr == nil {
			p.cacheMetadata(key, info, now)
		}
		return info, infoErr
	}
	result, err := p.fetchMetadata(ctx, q, start, end)
	if err != nil {
		return MetadataResult{}, err
	}
	p.cacheMetadata(key, result, now)
	return result, nil
}

// cachedMetadata returns a live cache entry for key, as a copy.
func (p *providerClient) cachedMetadata(key string, now time.Time) (MetadataResult, bool) {
	p.metadataMu.Lock()
	defer p.metadataMu.Unlock()
	if entry, ok := p.metadataCache[key]; ok && now.Before(entry.expires) {
		return cloneMetadata(entry.result), true
	}
	return MetadataResult{}, false
}

// fetchMetadata asks the provider for one label's values over the window.
func (p *providerClient) fetchMetadata(ctx context.Context, q *metadataQuery, start, end int64) (MetadataResult, error) {
	path, params, err := p.metadataRequestFor(q)
	if err != nil {
		return MetadataResult{}, err
	}
	params.Set("start", strconv.FormatInt(start, 10))
	params.Set("end", strconv.FormatInt(end, 10))
	body, err := p.fetchPrometheusWithLimitFallback(ctx, path, params, 1<<20, nil)
	if err != nil {
		return MetadataResult{}, err
	}
	values, truncated, err := decodeMetadata(body, p.public.Type, q.Kind)
	if err != nil {
		return MetadataResult{}, err
	}
	return normalizeMetadata(values, truncated), nil
}

func (p *providerClient) metadataRequestFor(q *metadataQuery) (string, url.Values, error) {
	if p.remote != nil && p.public.Type != "prometheus" && p.public.Type != "tempo" {
		return gatewayMetadataRequest(q.Kind, q.Label, q.Metric)
	}
	return metadataRequest(p.public.Type, q.Kind, q.Label, q.Metric, q.Selector)
}

func (p *providerClient) cacheMetadata(key string, result MetadataResult, now time.Time) {
	data, err := json.Marshal(result)
	if err != nil || len(data) > metadataCacheBytes {
		return
	}
	p.metadataMu.Lock()
	defer p.metadataMu.Unlock()
	total := len(data)
	for cached, entry := range p.metadataCache {
		if cached == key || !now.Before(entry.expires) {
			delete(p.metadataCache, cached)
		} else {
			total += entry.bytes
		}
	}
	// Bound the cache even when clients explore arbitrary label combinations.
	for total > metadataCacheBytes || len(p.metadataCache) >= 32 {
		for cached, entry := range p.metadataCache {
			delete(p.metadataCache, cached)
			total -= entry.bytes
			break
		}
	}
	p.metadataCache[key] = metadataCacheEntry{result: cloneMetadata(result), expires: now.Add(metadataTTL), bytes: len(data)}
}

func cloneMetadata(result MetadataResult) MetadataResult {
	result.Values = slices.Clone(result.Values)
	if result.Series != nil {
		series := *result.Series
		series.Labels = slices.Clone(series.Labels)
		for i := range series.Labels {
			series.Labels[i].Values = slices.Clone(series.Labels[i].Values)
		}
		result.Series = &series
	}
	if result.MetricInfo != nil {
		info := *result.MetricInfo
		result.MetricInfo = &info
	}
	return result
}

// metricInfo fetches observed metric type, unit, and help from Prometheus /api/v1/metadata
// or a gateway-backed connector serving ExploreMetricMetadata (e.g. GCP Cloud Monitoring).
func (p *providerClient) metricInfo(ctx context.Context, metricName string) (MetadataResult, error) {
	if p.remote == nil && p.public.Type != "prometheus" {
		return MetadataResult{}, errors.New("metric metadata requires a Prometheus provider")
	}
	if p.public.Type == "prometheus" {
		if !validPromMetric.MatchString(metricName) {
			return MetadataResult{}, errors.New("select a valid metric name")
		}
	} else if !validGatewayMetricName(metricName) {
		return MetadataResult{}, errors.New("select a valid metric name")
	}
	family := metricName
	if p.public.Type == "prometheus" {
		family = prometheusMetricFamily(metricName)
	}
	params := url.Values{"metric": {family}, "limit": {"5"}}
	body, err := p.fetchPrometheusWithLimitFallback(ctx, "/api/v1/metadata", params, 64<<10, nil)
	if err != nil {
		return MetadataResult{}, err
	}
	info, err := decodeMetricInfo(body, metricName, family, p.public.Type)
	if err != nil {
		return MetadataResult{}, err
	}
	return MetadataResult{Values: []string{}, MetricInfo: info}, nil
}

func validGatewayMetricName(name string) bool {
	trimmed := strings.TrimSpace(name)
	return trimmed != "" && len(trimmed) <= 256 && !strings.ContainsAny(trimmed, " \t\r\n\x00")
}

func decodeMetricInfo(body []byte, requestedMetric, family, providerType string) (*PrometheusMetricInfo, error) {
	if info, err := decodePrometheusMetricInfo(body, requestedMetric, family); err == nil {
		return info, nil
	}
	if providerType == "prometheus" {
		return nil, errUpstream
	}
	return decodeCloudMetricDescriptor(body, requestedMetric)
}

func decodeCloudMetricDescriptor(body []byte, requestedMetric string) (*PrometheusMetricInfo, error) {
	var desc struct {
		Type        string `json:"type"`
		MetricKind  string `json:"metricKind"`
		ValueType   string `json:"valueType"`
		Unit        string `json:"unit"`
		Description string `json:"description"`
	}
	if json.Unmarshal(body, &desc) != nil || (desc.Type == "" && desc.MetricKind == "" && desc.Description == "") {
		return nil, errUpstream
	}
	kind := mapCloudMetricKind(desc.MetricKind)
	help := truncateMetricString(strings.TrimSpace(desc.Description), 256, true)
	unit := truncateMetricString(strings.TrimSpace(desc.Unit), 32, false)
	metric := desc.Type
	if metric == "" {
		metric = requestedMetric
	}
	return &PrometheusMetricInfo{Metric: metric, Type: kind, Unit: unit, Help: help}, nil
}

func mapCloudMetricKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "cumulative", "delta":
		return "counter"
	case "gauge":
		return "gauge"
	default:
		return "unknown"
	}
}

func truncateMetricString(s string, maxRunes int, ellipsis bool) string {
	if runes := []rune(s); len(runes) > maxRunes {
		if ellipsis {
			return string(runes[:maxRunes]) + "…"
		}
		return string(runes[:maxRunes])
	}
	return s
}

func prometheusMetricFamily(metricName string) string {
	for _, suffix := range []string{"_bucket", "_sum", "_count", "_total"} {
		if strings.HasSuffix(metricName, suffix) && len(metricName) > len(suffix) {
			return strings.TrimSuffix(metricName, suffix)
		}
	}
	return metricName
}

func decodePrometheusMetricInfo(body []byte, requestedMetric, family string) (*PrometheusMetricInfo, error) {
	var response struct {
		Status string `json:"status"`
		Data   map[string][]struct {
			Type string `json:"type"`
			Help string `json:"help"`
			Unit string `json:"unit"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &response) != nil || response.Status != "success" {
		return nil, errUpstream
	}
	entries := response.Data[requestedMetric]
	if len(entries) == 0 {
		entries = response.Data[family]
	}
	if len(entries) == 0 {
		return &PrometheusMetricInfo{Metric: requestedMetric, Type: "unknown"}, nil
	}
	first := entries[0]
	kind := strings.ToLower(strings.TrimSpace(first.Type))
	switch kind {
	case "counter", "gauge", "histogram", "summary", "info", "stateset", "gaugehistogram":
	default:
		kind = "unknown"
	}
	help := strings.TrimSpace(first.Help)
	if runes := []rune(help); len(runes) > 256 {
		help = string(runes[:256]) + "…"
	}
	unit := strings.TrimSpace(first.Unit)
	if len(unit) > 32 {
		unit = unit[:32]
	}
	return &PrometheusMetricInfo{
		Metric: requestedMetric,
		Type:   kind,
		Unit:   unit,
		Help:   help,
	}, nil
}

func (p *providerClient) testConnection(ctx context.Context) error {
	if p.remote != nil {
		if p.public.supports("records") {
			expression := map[string]string{
				"shorted":    `{"operation":"top_shorts","args":{"limit":1}}`,
				"uptime":     `{"operation":"services","args":{"limit":1}}`,
				"postgresql": "SELECT 1 AS value",
				"pyroscope":  "process_cpu:cpu:nanoseconds:cpu:nanoseconds{}",
				"opencost":   "1h",
			}[p.public.Type]
			now := float64(time.Now().Unix())
			_, err := p.query(ctx, &Query{ProviderID: p.public.ID, Kind: "records", Query: expression, Start: now - 60, End: now, Step: 1})
			return err
		}
		_, err := p.metadata(ctx, &metadataQuery{Kind: "labels"})
		return err
	}
	path := "/api/echo"
	params := url.Values{}
	if p.public.Type == "prometheus" {
		path = "/api/v1/query"
		params.Set("query", "vector(1)")
		params.Set("timeout", "10s")
	}
	body, err := p.fetch(ctx, path, params, 64<<10)
	if err != nil {
		return err
	}
	if p.public.Type == "prometheus" {
		var response struct {
			Status string `json:"status"`
		}
		if json.Unmarshal(body, &response) != nil || response.Status != "success" {
			return errUpstream
		}
	} else if strings.TrimSpace(string(body)) != "echo" {
		return errUpstream
	}
	return nil
}

func normalizeMetadata(values []string, truncated bool) MetadataResult {
	result := MetadataResult{Values: make([]string, 0, min(len(values), maxMetadataValues)), Truncated: truncated}
	seen := make(map[string]bool)
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		if len(value) > 256 || len(result.Values) >= maxMetadataValues {
			result.Truncated = true
			continue
		}
		result.Values = append(result.Values, value)
	}
	sort.Strings(result.Values)
	return result
}

func metadataRequest(providerType, kind, label, metricName, selector string) (string, url.Values, error) {
	params := url.Values{"limit": {strconv.Itoa(maxMetadataValues + 1)}}
	if providerType != "prometheus" {
		path, err := tempoMetadataPath(kind, label)
		return path, params, err
	}
	path, err := prometheusMetadataPath(kind, label)
	if err != nil {
		return "", nil, err
	}
	if selector != "" {
		params.Set("match[]", selector)
		return path, params, nil
	}
	if metricName != "" {
		if !validPromMetric.MatchString(metricName) {
			return "", nil, errors.New("select a valid metric name")
		}
		params.Set("match[]", metricName)
	}
	return path, params, nil
}

// metadataWindow returns the window a lookup covers, its cache key part and any refusal. A selector needs a
// Prometheus provider and cannot be combined with a metric, and an explicit window must be ordered and bounded.
func metadataWindow(q *metadataQuery, now time.Time) (start, end int64, window string, err error) {
	if q.Selector != "" {
		if q.Metric != "" {
			return 0, 0, "", errors.New("use a metric or a selector, not both")
		}
		if len(q.Selector) > 1024 || !validSeriesSelector.MatchString(q.Selector) {
			return 0, 0, "", errors.New("select a valid series selector")
		}
	}
	if q.Start == 0 && q.End == 0 {
		end = now.Unix()
		return now.Add(-24 * time.Hour).Unix(), end, "24h", nil
	}
	if q.Start <= 0 || q.End <= q.Start || time.Duration(q.End-q.Start)*time.Second > maxMetadataWindow {
		return 0, 0, "", errors.New("the metadata window must end after it starts and span at most 31 days")
	}
	return q.Start, q.End, strconv.FormatInt(q.Start/60, 10) + "-" + strconv.FormatInt(q.End/60, 10), nil
}

func prometheusMetadataPath(kind, label string) (string, error) {
	switch kind {
	case "metrics":
		return "/api/v1/label/__name__/values", nil
	case "labels":
		return "/api/v1/labels", nil
	case "values":
		if !validPromLabel.MatchString(label) {
			return "", errors.New("select a valid label name")
		}
		return "/api/v1/label/" + label + "/values", nil
	default:
		return "", errors.New("metadata kind must be metrics, labels, values, or series")
	}
}

func tempoMetadataPath(kind, label string) (string, error) {
	switch kind {
	case "labels":
		return "/api/search/tags", nil
	case "values":
		if !validTempoTag.MatchString(label) {
			return "", errors.New("select a valid trace tag name")
		}
		return "/api/search/tag/" + label + "/values", nil
	default:
		return "", errors.New("tempo metadata supports labels and values")
	}
}

func gatewayMetadataRequest(kind, label, metricName string) (string, url.Values, error) {
	params := url.Values{"limit": {strconv.Itoa(maxMetadataValues + 1)}}
	var path string
	switch kind {
	case "metrics":
		path = "/api/v1/label/__name__/values"
	case "labels":
		path = "/api/v1/labels"
	case "values":
		if !validTempoTag.MatchString(label) {
			return "", nil, errors.New("select a valid label name")
		}
		path = "/api/v1/label/" + label + "/values"
	default:
		return "", nil, errors.New("metadata kind must be metrics, labels, values, series, or metric_metadata")
	}
	if metricName != "" {
		if !validGatewayMetricName(metricName) {
			return "", nil, errors.New("select a valid metric name")
		}
		params.Set("match[]", metricName)
	}
	return path, params, nil
}

func decodeMetadata(body []byte, providerType, kind string) (values []string, truncated bool, err error) {
	if providerType == "tempo" {
		return decodeTempoMetadata(body, kind)
	}
	var response struct {
		Status    string   `json:"status"`
		Data      []string `json:"data"`
		Truncated bool     `json:"truncated"`
		Warnings  []string `json:"warnings"`
	}
	if json.Unmarshal(body, &response) == nil && response.Status == "success" {
		return response.Data, response.Truncated || len(response.Warnings) > 0, nil
	}
	if providerType != "prometheus" {
		return decodeTempoMetadata(body, kind)
	}
	return nil, false, errUpstream
}

func decodeTempoMetadata(body []byte, kind string) (values []string, truncated bool, err error) {
	var response struct {
		TagNames  []string        `json:"tagNames"`
		TagValues []string        `json:"tagValues"`
		Error     json.RawMessage `json:"error"`
		Truncated bool            `json:"truncated"`
		Warnings  []string        `json:"warnings"`
	}
	if json.Unmarshal(body, &response) != nil || len(response.Error) > 0 || strings.TrimSpace(string(body)) == "null" {
		return nil, false, errUpstream
	}
	values = response.TagValues
	if kind == "labels" {
		values = response.TagNames
	}
	if values == nil {
		return nil, false, errUpstream
	}
	return values, response.Truncated || len(response.Warnings) > 0, nil
}
