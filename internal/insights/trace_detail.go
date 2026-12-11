package insights

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const maxTraceSpans = 500

type tempoAttribute struct {
	Key   string `json:"key"`
	Value struct {
		String string          `json:"stringValue"`
		Int    json.RawMessage `json:"intValue"`
		Array  struct {
			Values []struct {
				String string `json:"stringValue"`
			} `json:"values"`
		} `json:"arrayValue"`
	} `json:"value"`
}
type tempoSpan struct {
	TraceID    string           `json:"traceId"`
	SpanID     string           `json:"spanId"`
	Parent     string           `json:"parentSpanId"`
	Kind       json.RawMessage  `json:"kind"`
	Name       string           `json:"name"`
	Attributes []tempoAttribute `json:"attributes"`
	Start      string           `json:"startTimeUnixNano"`
	End        string           `json:"endTimeUnixNano"`
	Status     struct {
		Code json.RawMessage `json:"code"`
	} `json:"status"`
}
type tempoBatch struct {
	Resource struct {
		Attributes []tempoAttribute `json:"attributes"`
	} `json:"resource"`
	Scopes []struct {
		Spans []tempoSpan `json:"spans"`
	} `json:"scopeSpans"`
}

// Only low-cardinality semantic dimensions are forwarded. Traces can contain
// authorization headers, SQL literals, user identifiers and other secrets;
// neither arbitrary keys nor unbounded values belong in the dashboard API.
var safeSpanDimensions = map[string]bool{
	"node_type": true, "provider": true,
	"http.request.method": true, "http.method": true,
	"http.response.status_code": true, "http.status_code": true,
	"http.flavor": true, "network.protocol.version": true,
	"rpc.grpc.status_code": true,
	"db.system":            true, "db.system.name": true, "db.operation.name": true,
	"rpc.system":       true,
	"peer.service":     true,
	"messaging.system": true, "messaging.operation.type": true,
	"network.protocol.name": true, "network.transport": true,
	"paprika.probe.outcome": true, "process.exit.code": true,
	"paprika.pod.status_write": true, "paprika.pod.readiness": true,
	"paprika.pods.desired": true, "paprika.reconcile.wake": true,
	"micropod.cache.tools": true, "micropod.cache.outcomes": true,
	"micropod.cache.reason": true, "micropod.mount.count": true,
}

// safeDimensionValues lists the values each text dimension may show. Restrict values as well as keys: an
// instrumentation bug can put a token into a normally safe key. Unknown values are omitted rather than guessed.
var safeDimensionValues = func() map[string][]string {
	values := map[string][]string{
		"node_type":                {"sandbox", "kubernetes-host"},
		"provider":                 {"agent37", "sail", "boat", "micropod-local"},
		"paprika.probe.outcome":    {"ready", "connection_refused", "http_error", "timeout", "command_failed"},
		"paprika.pod.status_write": {"patched", "stale"},
		"paprika.pod.readiness":    {"ready", "pending"},
		"paprika.reconcile.wake":   {"pod_watch", "timer"},
		"micropod.cache.reason":    {"policy-off", "label-off", "env-off", "image-off", "rootless", "no-scope", "cache-disk-unavailable", "scope-not-allowed", "probe-failed"},
		"http.request.method":      {"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "TRACE", "CONNECT", "_OTHER"},
		"db.system":                {"postgresql", "mysql", "mariadb", "redis", "mongodb", "mssql", "sqlite", "cassandra", "elasticsearch", "dynamodb", "oracle", "other_sql"},
		"db.operation.name":        {"SELECT", "INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "ALTER", "GET", "SET", "MGET", "MSET"},
		"rpc.system":               {"grpc", "connect_rpc", "java_rmi", "dotnet_wcf", "apache_dubbo"},
		"messaging.system":         {"kafka", "rabbitmq", "pulsar", "nats", "aws_sqs", "gcp_pubsub", "activemq"},
		"messaging.operation.type": {"create", "send", "receive", "process", "settle"},
		"network.protocol.name":    {"http", "grpc", "tcp", "udp", "dns", "amqp", "mqtt"},
		"network.protocol.version": {"1.0", "1.1", "2", "2.0", "3", "3.0"},
		"network.transport":        {"tcp", "udp", "pipe", "unix", "quic"},
	}
	// Older semantic-convention names share the current names' values.
	values["http.method"] = values["http.request.method"]
	values["db.system.name"] = values["db.system"]
	values["http.flavor"] = values["network.protocol.version"]
	return values
}()

func safeDimensionText(key, value string) bool {
	return slices.Contains(safeDimensionValues[key], value)
}

// safeSpanCodeRanges bounds each numeric dimension. A key missing here is an HTTP status code.
var safeSpanCodeRanges = map[string][2]int{
	"rpc.grpc.status_code": {0, 16},
	"process.exit.code":    {-64, 255},
	"paprika.pods.desired": {0, 12},
	"micropod.mount.count": {0, 128},
}

var (
	safeCacheTools   = []string{"gomod", "gobuild", "golangci", "npm", "nextjs", "pnpm", "yarn", "yarnberry", "pip", "uv", "cargo", "corepack", "maven", "gradle", "bun", "playwright"}
	safeCacheResults = []string{"env", "path", "skipped", "attached", "busy-exclusive", "store-failed", "cache-disk-unavailable", "no-store-to-read", "shared-store-retired"}
)

var safePeerServicePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

func safeSpanAttributeValue(attribute *tempoAttribute) (string, bool) {
	switch attribute.Key {
	case "peer.service":
		value := strings.TrimSpace(attribute.Value.String)
		return value, safePeerServicePattern.MatchString(value)
	case "micropod.cache.tools", "micropod.cache.outcomes":
		return safeCacheListValue(attribute)
	case "http.response.status_code", "http.status_code", "rpc.grpc.status_code", "process.exit.code", "paprika.pods.desired", "micropod.mount.count":
		return safeSpanCodeValue(attribute)
	default:
		value := attribute.Value.String
		return value, safeDimensionText(attribute.Key, value)
	}
}

// safeCacheListValue keeps at most 24 known tool:result cache entries, from an array attribute or the JSON text the
// Micropod flight recorder writes for slice attributes.
func safeCacheListValue(attribute *tempoAttribute) (string, bool) {
	value := attribute.Value.String
	listed := attribute.Value.Array.Values[:min(len(attribute.Value.Array.Values), 24)]
	values := make([]string, 0, len(listed))
	for _, entry := range listed {
		values = append(values, entry.String)
	}
	// The Micropod flight recorder encodes slice attributes as JSON text.
	if len(values) == 0 && len(value) <= 1024 && strings.HasPrefix(value, "[") {
		if json.Unmarshal([]byte(value), &values) != nil {
			return "", false
		}
	}
	var entries []string
	for _, entry := range values[:min(len(values), 24)] {
		tool, result, ok := strings.Cut(entry, ":")
		if ok && slices.Contains(safeCacheTools, tool) && slices.Contains(safeCacheResults, result) {
			entries = append(entries, entry)
		}
	}
	return strings.Join(entries, ", "), len(entries) > 0
}

// safeSpanCodeValue reads a numeric dimension, from its integer or string form, within the range its key allows.
func safeSpanCodeValue(attribute *tempoAttribute) (string, bool) {
	value := attribute.Value.String
	if len(attribute.Value.Int) > 0 {
		value = strings.Trim(string(attribute.Value.Int), `"`)
	}
	code, err := strconv.Atoi(value)
	bounds, ok := safeSpanCodeRanges[attribute.Key]
	if !ok {
		bounds = [2]int{100, 599}
	}
	return strconv.Itoa(code), err == nil && code >= bounds[0] && code <= bounds[1]
}

func safeSpanAttributes(input []tempoAttribute) (output []TraceAttribute, omitted int) {
	const maxAttributes = 8
	seen := make(map[string]bool)
	for _, attribute := range input {
		if !safeSpanDimensions[attribute.Key] || seen[attribute.Key] || len(output) == maxAttributes {
			omitted++
			continue
		}
		value, valid := safeSpanAttributeValue(&attribute)
		if !valid {
			omitted++
			continue
		}
		seen[attribute.Key] = true
		output = append(output, TraceAttribute{Key: attribute.Key, Value: value})
	}
	return output, omitted
}

func tempoID(value string, size int) (string, bool) {
	if raw, err := hex.DecodeString(value); err == nil && len(raw) == size {
		return strings.ToLower(value), true
	}
	raw, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(raw) != size {
		return "", false
	}
	return hex.EncodeToString(raw), true
}

func traceText(value string) string {
	runes := []rune(value)
	if len(runes) > 160 {
		return string(runes[:160])
	}
	return value
}

func tempoService(batch *tempoBatch) string {
	for _, attribute := range batch.Resource.Attributes {
		if attribute.Key == "service.name" {
			return traceText(attribute.Value.String)
		}
	}
	return ""
}

func tempoSpanStatus(code json.RawMessage) string {
	switch string(code) {
	case `"STATUS_CODE_OK"`, `1`:
		return "ok"
	case `"STATUS_CODE_ERROR"`, `2`:
		return "error"
	default:
		return "unknown"
	}
}

func tempoSpanKind(kind json.RawMessage) string {
	switch strings.TrimSpace(string(kind)) {
	case `"SPAN_KIND_INTERNAL"`, `1`:
		return "internal"
	case `"SPAN_KIND_SERVER"`, `2`:
		return "server"
	case `"SPAN_KIND_CLIENT"`, `3`:
		return "client"
	case `"SPAN_KIND_PRODUCER"`, `4`:
		return "producer"
	case `"SPAN_KIND_CONSUMER"`, `5`:
		return "consumer"
	default:
		return ""
	}
}

func normalizeTempoSpan(span *tempoSpan, requested string) (TraceSpan, error) {
	traceID, valid := tempoID(span.TraceID, 16)
	id, idValid := tempoID(span.SpanID, 8)
	parent, parentValid := "", true
	if span.Parent != "" {
		parent, parentValid = tempoID(span.Parent, 8)
	}
	start, startErr := strconv.ParseUint(span.Start, 10, 64)
	end, endErr := strconv.ParseUint(span.End, 10, 64)
	if !valid || !strings.EqualFold(traceID, requested) || !idValid || !parentValid {
		return TraceSpan{}, errUpstream
	}
	if startErr != nil || endErr != nil || end < start {
		return TraceSpan{}, errUpstream
	}
	return TraceSpan{SpanID: id, ParentSpanID: parent, StartTime: float64(start) / 1e6, DurationMs: float64(end-start) / 1e6}, nil
}

func appendTempoBatch(result *QueryResult, batch *tempoBatch, requested string, seen map[string]bool) error {
	service := tempoService(batch)
	for i := range batch.Scopes {
		scope := &batch.Scopes[i]
		for j := range scope.Spans {
			raw := &scope.Spans[j]
			span, err := normalizeTempoSpan(raw, requested)
			if err != nil || seen[span.SpanID] {
				return errUpstream
			}
			seen[span.SpanID] = true
			if len(result.Spans) >= maxTraceSpans {
				result.Truncated = true
				continue
			}
			span.Service = service
			span.Kind = tempoSpanKind(raw.Kind)
			span.Operation = traceText(raw.Name)
			span.Status = tempoSpanStatus(raw.Status.Code)
			span.Attributes, span.AttributesOmitted = safeSpanAttributes(raw.Attributes)
			result.Spans = append(result.Spans, span)
		}
	}
	return nil
}

func decodeTempoDetail(body []byte, requested string) (QueryResult, error) {
	var response struct {
		Batches   []tempoBatch `json:"batches"`
		Resources []tempoBatch `json:"resourceSpans"`
	}
	if json.Unmarshal(body, &response) != nil {
		return QueryResult{}, errUpstream
	}
	response.Batches = append(response.Batches, response.Resources...)
	if response.Batches == nil {
		return QueryResult{}, errUpstream
	}
	result := QueryResult{Spans: make([]TraceSpan, 0)}
	seen := make(map[string]bool)
	for i := range response.Batches {
		if err := appendTempoBatch(&result, &response.Batches[i], requested, seen); err != nil {
			return QueryResult{}, err
		}
	}
	return result, nil
}
