package main

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type mockTraceSummary struct {
	TraceID           string
	RootServiceName   string
	RootTraceName     string
	Age               time.Duration
	DurationMs        int
	HasError          bool
	Services          []string
	Canary            bool
	ErrorSummary      string
	PodName           string
	ServiceVersion    string
	DownstreamBottlen string
}

func (t *localTelemetryServer) buildTraceCatalog() []mockTraceSummary {
	checkout, _ := t.sim.GetApp("commerce", "checkout-api")
	payments, _ := t.sim.GetApp("payments", "payments-ledger")
	search, _ := t.sim.GetApp("search", "search-indexer")
	cart, _ := t.sim.GetApp("commerce", "cart-service")
	edge, _ := t.sim.GetApp("platform", "edge-gateway")

	all := buildIncidentTraceCatalog(&checkout, &search)
	return append(all, buildBaselineTraceCatalog(&checkout, &payments, &cart, &edge)...)
}

func buildIncidentTraceCatalog(checkout, search *AppTelemetryProfile) []mockTraceSummary {
	checkoutErr := !checkout.Healthy
	checkoutDur := int(max(68.0, checkout.P99LatencyMs))
	searchErr := !search.Healthy || search.P99LatencyMs > 120
	searchDur := int(max(95.0, search.P99LatencyMs))
	return []mockTraceSummary{
		{
			TraceID:           "4bf92f3577b34da6a3ce929d0e0e4736",
			RootServiceName:   "edge-gateway",
			RootTraceName:     "POST /api/v2/checkout",
			Age:               2 * time.Minute,
			DurationMs:        checkoutDur,
			HasError:          checkoutErr,
			Services:          []string{"edge-gateway", "auth-middleware", "checkout-api", "cart-service", "redis-cart-cache", "inventory-worker", "postgres-primary", "payments-ledger"},
			Canary:            true,
			ErrorSummary:      checkout.DegradedReason,
			PodName:           "checkout-api-canary-6d9a2e1f8-z8q1",
			ServiceVersion:    "v2.15.0-rc2",
			DownstreamBottlen: "pgxpool.Acquire",
		},
		{
			TraceID:           "7ac81e2466a23cb5b2bd818c1f1f5847",
			RootServiceName:   "checkout-api",
			RootTraceName:     "POST /api/v2/checkout/authorize",
			Age:               4 * time.Minute,
			DurationMs:        int(float64(checkoutDur) * 0.92),
			HasError:          checkoutErr,
			Services:          []string{"checkout-api", "postgres-primary", "payments-ledger"},
			Canary:            true,
			ErrorSummary:      "pgxpool acquire retry exhausted after 3 attempts; circuit_breaker=open",
			PodName:           "checkout-api-canary-6d9a2e1f8-z8q1",
			ServiceVersion:    "v2.15.0-rc2",
			DownstreamBottlen: "pgxpool.Acquire (retry #3)",
		},
		{
			TraceID:           "a1e409bc31d84e5aa9b03f2177d42c10",
			RootServiceName:   "edge-gateway",
			RootTraceName:     "POST /api/v2/checkout/confirm",
			Age:               7 * time.Minute,
			DurationMs:        int(float64(checkoutDur) * 1.08),
			HasError:          checkoutErr,
			Services:          []string{"edge-gateway", "checkout-api", "inventory-worker", "postgres-primary"},
			Canary:            true,
			ErrorSummary:      "HTTP 503 upstream timeout waiting for postgres-primary connection slot",
			PodName:           "checkout-api-canary-6d9a2e1f8-z8q1",
			ServiceVersion:    "v2.15.0-rc2",
			DownstreamBottlen: "INSERT INTO orders",
		},
		{
			TraceID:           "c4d218ef92a14b60883e19a044b51e93",
			RootServiceName:   "edge-gateway",
			RootTraceName:     "GET /api/v2/search?q=espresso",
			Age:               5 * time.Minute,
			DurationMs:        searchDur,
			HasError:          searchErr,
			Services:          []string{"edge-gateway", "search-indexer", "search-shard-0", "search-shard-3", "redis-cart-cache"},
			Canary:            true,
			ErrorSummary:      "shard-3 segment compaction stall exceeded 250ms fanout deadline",
			PodName:           "search-indexer-2",
			ServiceVersion:    "v1.9.4-canary",
			DownstreamBottlen: "SearchShard.Query(shard=3)",
		},
		{
			TraceID:           "d5e329f0a3b25c71994f2ab155c62fa4",
			RootServiceName:   "search-indexer",
			RootTraceName:     "GRPC /search.v1.Index/Fanout",
			Age:               11 * time.Minute,
			DurationMs:        int(float64(searchDur) * 0.88),
			HasError:          searchErr,
			Services:          []string{"search-indexer", "search-shard-1", "search-shard-3"},
			Canary:            true,
			ErrorSummary:      "deadline exceeded on shard-3 merge cursor",
			PodName:           "search-indexer-2",
			ServiceVersion:    "v1.9.4-canary",
			DownstreamBottlen: "SearchShard.MergePostings",
		},
		{
			TraceID:           "18265c23d6e58fa4cc725de488f95cd7",
			RootServiceName:   "edge-gateway",
			RootTraceName:     "POST /api/v2/checkout",
			Age:               16 * time.Minute,
			DurationMs:        int(float64(checkoutDur) * 0.96),
			HasError:          checkoutErr,
			Services:          []string{"edge-gateway", "auth-middleware", "checkout-api", "cart-service", "postgres-primary"},
			Canary:            true,
			ErrorSummary:      "pgxpool acquire timeout after 500ms (active=12/12, waiting=41)",
			PodName:           "checkout-api-canary-6d9a2e1f8-z8q1",
			ServiceVersion:    "v2.15.0-rc2",
			DownstreamBottlen: "pgxpool.Acquire",
		},
	}
}

func buildBaselineTraceCatalog(_, payments, cart, edge *AppTelemetryProfile) []mockTraceSummary {
	paymentsDur := int(max(38.0, payments.P99LatencyMs))
	cartDur := int(max(42.0, cart.P99LatencyMs))
	edgeDur := int(max(24.0, edge.P99LatencyMs))
	return []mockTraceSummary{
		{
			TraceID:           "b2f510cd42e95f6bb0c14a3288e53d21",
			RootServiceName:   "edge-gateway",
			RootTraceName:     "POST /api/v2/checkout",
			Age:               3 * time.Minute,
			DurationMs:        64,
			HasError:          false,
			Services:          []string{"edge-gateway", "auth-middleware", "checkout-api", "cart-service", "redis-cart-cache", "postgres-primary", "payments-ledger"},
			Canary:            false,
			PodName:           "checkout-api-7f8c9b4d5-k4m2",
			ServiceVersion:    "v2.14.3",
			DownstreamBottlen: "SELECT FOR UPDATE inventory",
		},
		{
			TraceID:           "9de70d1355912ba4c1ac707b2e2e6958",
			RootServiceName:   "payments-ledger",
			RootTraceName:     "POST /v1/ledger/settle",
			Age:               6 * time.Minute,
			DurationMs:        paymentsDur,
			HasError:          !payments.Healthy,
			Services:          []string{"edge-gateway", "payments-ledger", "fraud-scorer", "ledger-db", "stripe-webhook"},
			Canary:            false,
			PodName:           "payments-ledger-preview-5c4d-p9w2",
			ServiceVersion:    "v4.8.1",
			DownstreamBottlen: "ledger-db.CommitBatch",
		},
		{
			TraceID:           "e6f43a01b4c36d82aa503bc266d73ab5",
			RootServiceName:   "cart-service",
			RootTraceName:     "PATCH /api/v2/cart/items",
			Age:               9 * time.Minute,
			DurationMs:        cartDur,
			HasError:          false,
			Services:          []string{"edge-gateway", "cart-service", "redis-cart-cache", "inventory-worker"},
			Canary:            false,
			PodName:           "cart-service-6c7d8e9f0-m3n1",
			ServiceVersion:    "v3.2.1",
			DownstreamBottlen: "redis.HSET cart:session",
		},
		{
			TraceID:           "f7054b12c5d47e93bb614cd377e84bc6",
			RootServiceName:   "edge-gateway",
			RootTraceName:     "GET /api/v2/catalog/featured",
			Age:               13 * time.Minute,
			DurationMs:        edgeDur,
			HasError:          false,
			Services:          []string{"edge-gateway", "search-indexer", "redis-cart-cache"},
			Canary:            false,
			PodName:           "edge-gateway-8a9b0c1d2-x7y4",
			ServiceVersion:    "v5.1.0",
			DownstreamBottlen: "redis.MGET catalog:featured",
		},
		{
			TraceID:           "29376d34e7f690b5dd836ef5990a6de8",
			RootServiceName:   "payments-ledger",
			RootTraceName:     "POST /v1/ledger/reconcile",
			Age:               21 * time.Minute,
			DurationMs:        paymentsDur + 14,
			HasError:          false,
			Services:          []string{"payments-ledger", "ledger-db", "stripe-webhook"},
			Canary:            false,
			PodName:           "payments-ledger-active-4b3a-q1v8",
			ServiceVersion:    "v4.8.0",
			DownstreamBottlen: "ledger-db.VerifyHashChain",
		},
		{
			TraceID:           "3a487e45f807a1c6ee947f06aa1b7ef9",
			RootServiceName:   "edge-gateway",
			RootTraceName:     "POST /api/v2/checkout",
			Age:               27 * time.Minute,
			DurationMs:        58,
			HasError:          false,
			Services:          []string{"edge-gateway", "checkout-api", "cart-service", "redis-cart-cache", "postgres-primary"},
			Canary:            false,
			PodName:           "checkout-api-7f8c9b4d5-n7p9",
			ServiceVersion:    "v2.14.3",
			DownstreamBottlen: "pgxpool.Acquire",
		},
	}
}

func (t *localTelemetryServer) handleTempoTags(w http.ResponseWriter, _ *http.Request) {
	writeJSONResp(w, http.StatusOK, map[string]any{
		"tagNames": []string{"service.name", "http.status_code", "k8s.namespace.name", "k8s.pod.name", "service.version", "canary", "status"},
	})
}

func (t *localTelemetryServer) handleTempoTagValues(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/search/tag/")
	tag := strings.TrimSuffix(path, "/values")
	var vals []string
	switch tag {
	case "status":
		vals = []string{"error", "ok"}
	case "canary":
		vals = []string{"true", "false"}
	default:
		vals = append(t.promLabelValues("service"), "postgres-primary", "redis-cart-cache", "auth-middleware", "search-shard-3")
	}
	writeJSONResp(w, http.StatusOK, map[string]any{"tagValues": vals})
}

func (t *localTelemetryServer) handleTempoSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	queryText := strings.ToLower(strings.TrimSpace(q.Get("q") + " " + q.Get("tags")))
	minDurMs := parseDurationParamMs(q.Get("minDuration"))
	maxDurMs := parseDurationParamMs(q.Get("maxDuration"))
	limit := 20
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 100 {
			limit = n
		}
	}

	now := time.Now().UTC()
	catalog := t.buildTraceCatalog()
	traces := make([]map[string]any, 0, len(catalog))
	for i := range catalog {
		item := &catalog[i]
		if !traceMatchesSearch(item, queryText, minDurMs, maxDurMs) {
			continue
		}
		traces = append(traces, map[string]any{
			"traceID":           item.TraceID,
			"rootServiceName":   item.RootServiceName,
			"rootTraceName":     item.RootTraceName,
			"startTimeUnixNano": strconv.FormatInt(now.Add(-item.Age).UnixNano(), 10),
			"durationMs":        item.DurationMs,
			"spanSet": map[string]any{
				"matched": len(item.Services),
				"spans": []map[string]any{{
					"spanID":            "00f067aa0ba902b7",
					"startTimeUnixNano": strconv.FormatInt(now.Add(-item.Age).UnixNano(), 10),
					"durationNanos":     strconv.FormatInt(int64(item.DurationMs)*1e6, 10),
					"attributes": []map[string]any{
						{"key": "service.version", "value": map[string]string{"stringValue": item.ServiceVersion}},
						{"key": "k8s.pod.name", "value": map[string]string{"stringValue": item.PodName}},
						{"key": "status", "value": map[string]string{"stringValue": boolStatusWord(item.HasError)}},
					},
				}},
			},
		})
		if len(traces) >= limit {
			break
		}
	}
	writeJSONResp(w, http.StatusOK, map[string]any{"traces": traces})
}

func traceMatchesSearch(item *mockTraceSummary, queryText string, minDurMs, maxDurMs int) bool {
	if (minDurMs > 0 && item.DurationMs < minDurMs) || (maxDurMs > 0 && item.DurationMs > maxDurMs) {
		return false
	}
	wantErr := strings.Contains(queryText, "status=error") || strings.Contains(queryText, "status = error")
	if wantErr && !item.HasError {
		return false
	}
	if svc := queryRequestedService(queryText); svc != "" {
		return traceIncludesService(item, svc)
	}
	return true
}

func queryRequestedService(queryText string) string {
	for _, svc := range []string{"checkout-api", "payments-ledger", "search-indexer", "cart-service", "edge-gateway", "inventory-worker"} {
		if strings.Contains(queryText, svc) {
			return svc
		}
	}
	return ""
}

func traceIncludesService(item *mockTraceSummary, target string) bool {
	if item.RootServiceName == target {
		return true
	}
	for _, s := range item.Services {
		if s == target {
			return true
		}
	}
	return false
}

func parseDurationParamMs(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if d, err := time.ParseDuration(raw); err == nil {
		return int(d.Milliseconds())
	}
	if n, err := strconv.Atoi(raw); err == nil {
		return n
	}
	return 0
}

func boolStatusWord(hasError bool) string {
	if hasError {
		return "error"
	}
	return "ok"
}

func (t *localTelemetryServer) handleTempoTraceDetail(w http.ResponseWriter, r *http.Request) {
	traceID := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/traces/"))
	catalog := t.buildTraceCatalog()
	selected := catalog[0]
	for i := range catalog {
		if catalog[i].TraceID == traceID {
			selected = catalog[i]
			break
		}
	}
	if traceID != "" {
		selected.TraceID = traceID
	}
	writeJSONResp(w, http.StatusOK, map[string]any{
		"batches": buildRichTraceBatches(&selected),
	})
}

func buildRichTraceBatches(item *mockTraceSummary) []map[string]any {
	startNs := time.Now().UTC().Add(-item.Age).UnixNano()
	totalMs := int64(max(30, item.DurationMs))
	switch {
	case strings.Contains(item.RootTraceName, "search") || item.RootServiceName == "search-indexer":
		return buildSearchFanoutBatches(item, startNs, totalMs)
	case item.RootServiceName == "payments-ledger":
		return buildPaymentsSettlementBatches(item, startNs, totalMs)
	default:
		return buildCheckoutWaterfallBatches(item, startNs, totalMs)
	}
}

func buildCheckoutWaterfallBatches(item *mockTraceSummary, startNs, totalMs int64) []map[string]any {
	statusCode := 1
	httpCode := "200"
	statusMsg := ""
	if item.HasError {
		statusCode = 2
		httpCode = "503"
		statusMsg = item.ErrorSummary
	}
	dbStart := startNs + 34*1e6
	dbDur := max(int64(18), totalMs-46)
	return []map[string]any{
		otelBatch("edge-gateway", "platform", "v5.1.0", "edge-gateway-8a9b0c1d2-x7y4", []map[string]any{
			otelSpan(item.TraceID, "00f067aa0ba902b7", "", item.RootTraceName, startNs, startNs+totalMs*1e6, statusCode, statusMsg,
				map[string]string{"http.method": "POST", "http.route": "/api/v2/checkout", "http.status_code": httpCode, "net.peer.region": "us-east-1"}, nil),
		}),
		otelBatch("auth-middleware", "platform", "v2.4.0", "auth-middleware-4f1a-b2c3", []map[string]any{
			otelSpan(item.TraceID, "01a167bb1cb013c8", "00f067aa0ba902b7", "JWT.VerifyAndAttachClaims", startNs+2*1e6, startNs+8*1e6, 1, "",
				map[string]string{"auth.issuer": "paprika-oidc", "auth.tenant": "storefront"}, nil),
		}),
		otelBatch("checkout-api", "commerce", item.ServiceVersion, item.PodName, []map[string]any{
			otelSpan(item.TraceID, "11a178bb1cb013c8", "00f067aa0ba902b7", "checkout.HandleOrder", startNs+9*1e6, startNs+(totalMs-5)*1e6, statusCode, statusMsg,
				map[string]string{"http.status_code": httpCode, "canary": strconv.FormatBool(item.Canary), "k8s.pod.name": item.PodName, "service.version": item.ServiceVersion},
				buildCheckoutSpanEvents(item, dbStart+dbDur*1e6)),
		}),
		otelBatch("cart-service", "commerce", "v3.2.1", "cart-service-6c7d8e9f0-m3n1", []map[string]any{
			otelSpan(item.TraceID, "12b289cc2dc124d9", "11a178bb1cb013c8", "GRPC /cart.v1.Cart/GetSnapshot", startNs+12*1e6, startNs+26*1e6, 1, "",
				map[string]string{"rpc.system": "grpc", "cart.items": "4"}, nil),
		}),
		otelBatch("redis-cart-cache", "commerce", "7.2.4", "redis-cart-0", []map[string]any{
			otelSpan(item.TraceID, "13c39add3ed235ea", "12b289cc2dc124d9", "REDIS HGETALL cart:usr_9481", startNs+14*1e6, startNs+19*1e6, 1, "",
				map[string]string{"db.system": "redis", "cache.hit": "true"}, nil),
		}),
		otelBatch("inventory-worker", "commerce", "v1.6.2", "inventory-worker-5d4c3b2a1-r8t2", []map[string]any{
			otelSpan(item.TraceID, "14d4abef4fe346fb", "11a178bb1cb013c8", "Inventory.ReserveSKU", startNs+27*1e6, startNs+33*1e6, 1, "",
				map[string]string{"inventory.warehouse": "us-east-dc2", "inventory.skus": "4"}, nil),
		}),
		otelBatch("postgres-primary", "commerce", "16.4", "postgres-primary-0", []map[string]any{
			otelSpan(item.TraceID, "22b289cc2dc124d9", "11a178bb1cb013c8", item.DownstreamBottlen, dbStart, dbStart+dbDur*1e6, statusCode, statusMsg,
				map[string]string{"db.system": "postgresql", "db.name": "checkout_prod", "db.statement": "INSERT INTO orders (id, cart_id, total_cents) VALUES ($1,$2,$3)", "db.pool.max_conns": "12", "db.pool.waiting": "41"},
				buildDBSpanEvents(item, dbStart, dbDur)),
		}),
		otelBatch("payments-ledger", "payments", "v4.8.1", "payments-ledger-preview-5c4d-p9w2", []map[string]any{
			otelSpan(item.TraceID, "33c39add3ed235ea", "11a178bb1cb013c8", "GRPC /ledger.v1.Ledger/Authorize", startNs+(totalMs-12)*1e6, startNs+(totalMs-6)*1e6, statusCode,
				conditionalString(item.HasError, "aborted: upstream db transaction rolled back", ""),
				map[string]string{"rpc.system": "grpc", "ledger.currency": "USD"}, nil),
		}),
	}
}

func buildSearchFanoutBatches(item *mockTraceSummary, startNs, totalMs int64) []map[string]any {
	statusCode := 1
	statusMsg := ""
	if item.HasError {
		statusCode = 2
		statusMsg = item.ErrorSummary
	}
	shard3Dur := max(int64(85), totalMs-24)
	return []map[string]any{
		otelBatch("edge-gateway", "platform", "v5.1.0", "edge-gateway-8a9b0c1d2-x7y4", []map[string]any{
			otelSpan(item.TraceID, "aa00112233445566", "", item.RootTraceName, startNs, startNs+totalMs*1e6, statusCode, statusMsg,
				map[string]string{"http.method": "GET", "http.route": "/api/v2/search"}, nil),
		}),
		otelBatch("search-indexer", "search", item.ServiceVersion, item.PodName, []map[string]any{
			otelSpan(item.TraceID, "bb11223344556677", "aa00112233445566", "Search.FanoutCoordinator", startNs+5*1e6, startNs+(totalMs-4)*1e6, statusCode, statusMsg,
				map[string]string{"search.shards": "4", "k8s.pod.name": item.PodName}, nil),
		}),
		otelBatch("search-shard-0", "search", item.ServiceVersion, "search-indexer-0", []map[string]any{
			otelSpan(item.TraceID, "cc22334455667788", "bb11223344556677", "SearchShard.Query(shard=0)", startNs+8*1e6, startNs+32*1e6, 1, "",
				map[string]string{"shard.id": "0", "docs.scanned": "14200"}, nil),
		}),
		otelBatch("search-shard-1", "search", item.ServiceVersion, "search-indexer-1", []map[string]any{
			otelSpan(item.TraceID, "dd33445566778899", "bb11223344556677", "SearchShard.Query(shard=1)", startNs+9*1e6, startNs+37*1e6, 1, "",
				map[string]string{"shard.id": "1", "docs.scanned": "15100"}, nil),
		}),
		otelBatch("search-shard-3", "search", item.ServiceVersion, "search-indexer-2", []map[string]any{
			otelSpan(item.TraceID, "ee445566778899aa", "bb11223344556677", item.DownstreamBottlen, startNs+10*1e6, startNs+(10+shard3Dur)*1e6, statusCode, statusMsg,
				map[string]string{"shard.id": "3", "compaction.active": "true", "docs.scanned": "48900"},
				conditionalEvents(item.HasError, startNs+(10+shard3Dur-12)*1e6, "shard.compaction.stall", item.ErrorSummary)),
		}),
	}
}

func buildPaymentsSettlementBatches(item *mockTraceSummary, startNs, totalMs int64) []map[string]any {
	return []map[string]any{
		otelBatch("edge-gateway", "platform", "v5.1.0", "edge-gateway-8a9b0c1d2-x7y4", []map[string]any{
			otelSpan(item.TraceID, "f100112233445566", "", item.RootTraceName, startNs, startNs+totalMs*1e6, 1, "",
				map[string]string{"http.method": "POST", "http.status_code": "200"}, nil),
		}),
		otelBatch("payments-ledger", "payments", item.ServiceVersion, item.PodName, []map[string]any{
			otelSpan(item.TraceID, "f211223344556677", "f100112233445566", "Ledger.SettleBatch", startNs+4*1e6, startNs+(totalMs-3)*1e6, 1, "",
				map[string]string{"rollout.slot": "preview", "service.version": item.ServiceVersion}, nil),
		}),
		otelBatch("fraud-scorer", "payments", "v2.1.0", "fraud-scorer-7a8b-c1d2", []map[string]any{
			otelSpan(item.TraceID, "f322334455667788", "f211223344556677", "FraudModel.ScoreTx", startNs+7*1e6, startNs+19*1e6, 1, "",
				map[string]string{"fraud.risk_score": "0.04", "fraud.decision": "allow"}, nil),
		}),
		otelBatch("ledger-db", "payments", "16.4", "ledger-postgres-0", []map[string]any{
			otelSpan(item.TraceID, "f433445566778899", "f211223344556677", item.DownstreamBottlen, startNs+20*1e6, startNs+(totalMs-10)*1e6, 1, "",
				map[string]string{"db.system": "postgresql", "db.isolation": "serializable"}, nil),
		}),
		otelBatch("stripe-webhook", "payments", "v1.3.0", "stripe-relay-9c0d-e2f1", []map[string]any{
			otelSpan(item.TraceID, "f5445566778899aa", "f211223344556677", "HTTP POST api.stripe.com/v1/captures", startNs+(totalMs-9)*1e6, startNs+(totalMs-4)*1e6, 1, "",
				map[string]string{"http.status_code": "200"}, nil),
		}),
	}
}

func buildCheckoutSpanEvents(item *mockTraceSummary, eventNs int64) []map[string]any {
	if !item.HasError {
		return nil
	}
	return []map[string]any{
		{
			"timeUnixNano": strconv.FormatInt(eventNs, 10),
			"name":         "exception",
			"attributes": []map[string]any{
				{"key": "exception.type", "value": map[string]string{"stringValue": "context.DeadlineExceeded"}},
				{"key": "exception.message", "value": map[string]string{"stringValue": item.ErrorSummary}},
			},
		},
	}
}

func buildDBSpanEvents(item *mockTraceSummary, dbStart, dbDur int64) []map[string]any {
	if !item.HasError {
		return nil
	}
	return []map[string]any{
		{
			"timeUnixNano": strconv.FormatInt(dbStart+(dbDur/2)*1e6, 10),
			"name":         "db.pool.wait_timeout",
			"attributes": []map[string]any{
				{"key": "db.pool.active", "value": map[string]string{"stringValue": "12"}},
				{"key": "db.pool.max", "value": map[string]string{"stringValue": "12"}},
				{"key": "db.pool.queue_depth", "value": map[string]string{"stringValue": "41"}},
			},
		},
		{
			"timeUnixNano": strconv.FormatInt(dbStart+(dbDur-3)*1e6, 10),
			"name":         "circuit_breaker.open",
			"attributes": []map[string]any{
				{"key": "detail", "value": map[string]string{"stringValue": fmt.Sprintf("tripped after %dms acquire stall", dbDur)}},
			},
		},
	}
}

func conditionalEvents(enabled bool, tsNs int64, name, detail string) []map[string]any {
	if !enabled {
		return nil
	}
	return []map[string]any{{
		"timeUnixNano": strconv.FormatInt(tsNs, 10),
		"name":         name,
		"attributes":   []map[string]any{{"key": "detail", "value": map[string]string{"stringValue": detail}}},
	}}
}

func conditionalString(cond bool, whenTrue, whenFalse string) string {
	if cond {
		return whenTrue
	}
	return whenFalse
}

func otelBatch(service, namespace, version, pod string, spans []map[string]any) map[string]any {
	return map[string]any{
		"resource": map[string]any{
			"attributes": []map[string]any{
				{"key": "service.name", "value": map[string]string{"stringValue": service}},
				{"key": "k8s.namespace.name", "value": map[string]string{"stringValue": namespace}},
				{"key": "service.version", "value": map[string]string{"stringValue": version}},
				{"key": "k8s.pod.name", "value": map[string]string{"stringValue": pod}},
			},
		},
		"scopeSpans": []map[string]any{{"spans": spans}},
	}
}

func otelSpan(
	traceID, spanID, parentSpanID, name string,
	startNs, endNs int64,
	statusCode int,
	statusMsg string,
	attrs map[string]string,
	events []map[string]any,
) map[string]any {
	attrList := make([]map[string]any, 0, len(attrs))
	for k, v := range attrs {
		attrList = append(attrList, map[string]any{
			"key":   k,
			"value": map[string]string{"stringValue": v},
		})
	}
	span := map[string]any{
		"traceId":           traceID,
		"spanId":            spanID,
		"name":              name,
		"startTimeUnixNano": strconv.FormatInt(startNs, 10),
		"endTimeUnixNano":   strconv.FormatInt(endNs, 10),
		"status":            map[string]any{"code": statusCode, "message": statusMsg},
		"attributes":        attrList,
	}
	if parentSpanID != "" {
		span["parentSpanId"] = parentSpanID
	}
	if len(events) > 0 {
		span["events"] = events
	}
	return span
}
