package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// serveObserveAnalyticsRecords returns rich, simulator-correlated dataframe.Frame
// payloads for all demoset record-chart families (pipeline-topology, record-table,
// lock-tree, record-list, scatter-quadrant, histogram, box-plot, record-treemap,
// record-matrix, connection-map, geo-heatmap, incident-calendar, and annotationSource).
func (t *localTelemetryServer) serveObserveAnalyticsRecords(w http.ResponseWriter, query string) {
	q := strings.ToLower(query)
	routes := []struct {
		keys  []string
		build func() map[string]any
	}{
		{[]string{"service_topology", "topology"}, t.buildServiceTopologyFrame},
		{[]string{"span_operations", "operations"}, t.buildSpanOperationsFrame},
		{[]string{"lock_contention", "lock_tree", "locks"}, t.buildLockContentionFrame},
		{[]string{"incident_feed", "advisories"}, t.buildIncidentFeedFrame},
		{[]string{"incident_history", "calendar"}, t.buildIncidentCalendarFrame},
		{[]string{"latency_outliers", "quadrant"}, t.buildLatencyOutliersFrame},
		{[]string{"span_histogram", "histogram"}, t.buildSpanHistogramFrame},
		{[]string{"service_spread", "box_plot"}, t.buildServiceSpreadFrame},
		{[]string{"error_budget_treemap", "treemap"}, t.buildErrorBudgetTreemapFrame},
		{[]string{"region_latency_matrix", "matrix"}, t.buildRegionLatencyMatrixFrame},
		{[]string{"edge_pops", "locations", "geo"}, t.buildEdgePoPsFrame},
		{[]string{"timeline_events", "annotations"}, t.buildTimelineAnnotationsFrame},
	}
	frame := t.buildSpanOperationsFrame()
	for _, rt := range routes {
		if containsAny(q, rt.keys) {
			frame = rt.build()
			break
		}
	}
	writeJSONResp(w, http.StatusOK, map[string]any{"state": "OK", "data": frame})
}

func containsAny(haystack string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}

func (t *localTelemetryServer) buildServiceTopologyFrame() map[string]any {
	checkout, _ := t.sim.GetApp("commerce", "checkout-api")
	payments, _ := t.sim.GetApp("payments", "payments-ledger")
	search, _ := t.sim.GetApp("search", "search-indexer")
	cart, _ := t.sim.GetApp("commerce", "cart-service")

	checkoutStatus := "ok"
	dbStatus := "ok"
	if !checkout.Healthy {
		checkoutStatus = "critical"
		dbStatus = "critical"
	}
	searchStatus := "ok"
	if !search.Healthy || search.P99LatencyMs > 120 {
		searchStatus = "warning"
	}
	checkoutTrend := mustSparklineJSON([]float64{62, 68, 74, 180, 410, 580, checkout.P99LatencyMs})
	if checkout.Healthy {
		checkoutTrend = mustSparklineJSON([]float64{64, 61, 66, 63, 62, 65, checkout.P99LatencyMs})
	}
	searchTrend := mustSparklineJSON([]float64{82, 88, 95, 134, 162, 185, search.P99LatencyMs})

	return recordFrame(
		[]frameCol{
			{"source", "string"}, {"target", "string"}, {"value", "number"}, {"status", "string"},
			{"latency_ms", "number"}, {"error_pct", "number"}, {"trend", "string"},
		},
		[][]any{
			{"edge-gateway", "checkout-api", checkout.BaseRPS, checkoutStatus, checkout.P99LatencyMs, checkout.ErrorRatePct, checkoutTrend},
			{"edge-gateway", "cart-service", cart.BaseRPS, "ok", cart.P99LatencyMs, cart.ErrorRatePct, mustSparklineJSON([]float64{38, 41, 40, 44, 42, 39, cart.P99LatencyMs})},
			{"edge-gateway", "search-indexer", search.BaseRPS, searchStatus, search.P99LatencyMs, search.ErrorRatePct, searchTrend},
			{"checkout-api", "cart-service", checkout.BaseRPS * 0.92, "ok", 18.4, 0.08, mustSparklineJSON([]float64{16, 17, 19, 18, 17, 18, 18.4})},
			{"checkout-api", "inventory-worker", checkout.BaseRPS * 0.85, "ok", 22.1, 0.11, mustSparklineJSON([]float64{20, 21, 22, 23, 21, 22, 22.1})},
			{"checkout-api", "postgres-primary", checkout.BaseRPS * 0.98, dbStatus, checkout.P99LatencyMs * 0.84, checkout.ErrorRatePct, checkoutTrend},
			{"checkout-api", "payments-ledger", checkout.BaseRPS * 0.78, "ok", payments.P99LatencyMs, payments.ErrorRatePct, mustSparklineJSON([]float64{42, 44, 41, 43, 45, 42, payments.P99LatencyMs})},
			{"cart-service", "redis-cart-cache", cart.BaseRPS * 1.4, "ok", 3.2, 0.01, mustSparklineJSON([]float64{2.9, 3.1, 3.0, 3.3, 3.2, 3.1, 3.2})},
			{"search-indexer", "search-shard-3", search.BaseRPS * 0.35, searchStatus, search.P99LatencyMs * 0.9, search.ErrorRatePct, searchTrend},
			{"payments-ledger", "ledger-db", payments.BaseRPS * 1.1, "ok", 19.5, 0.02, mustSparklineJSON([]float64{18, 19, 20, 19, 20, 19, 19.5})},
		},
	)
}

func (t *localTelemetryServer) buildSpanOperationsFrame() map[string]any {
	now := time.Now().UTC()
	checkout, _ := t.sim.GetApp("commerce", "checkout-api")
	payments, _ := t.sim.GetApp("payments", "payments-ledger")
	search, _ := t.sim.GetApp("search", "search-indexer")
	cart, _ := t.sim.GetApp("commerce", "cart-service")

	checkoutStatus := "Healthy"
	if !checkout.Healthy {
		checkoutStatus = "Critical"
	}
	searchStatus := "Healthy"
	if !search.Healthy || search.P99LatencyMs > 120 {
		searchStatus = "Degraded"
	}

	return recordFrame(
		[]frameCol{
			{"operation", "string"}, {"service", "string"}, {"status", "string"},
			{"error_pct", "number"}, {"p95_ms", "number"}, {"calls_per_sec", "number"},
			{"trace_id", "string"}, {"trend", "string"}, {"observed_at", "timestamp"}, {"duration_ms", "number"},
		},
		[][]any{
			{"pgxpool.Acquire (orders)", "checkout-api", checkoutStatus, checkout.ErrorRatePct, checkout.P99LatencyMs * 0.84, checkout.BaseRPS * 0.98, "4bf92f3577b34da6a3ce929d0e0e4736", mustTimedSparklineJSON(now, []float64{42, 48, 95, 290, 480, checkout.P99LatencyMs * 0.84}), now.Add(-2 * time.Minute).Format(time.RFC3339), checkout.P99LatencyMs},
			{"POST /api/v2/checkout", "checkout-api", checkoutStatus, checkout.ErrorRatePct, checkout.P99LatencyMs, checkout.BaseRPS, "4bf92f3577b34da6a3ce929d0e0e4736", mustTimedSparklineJSON(now, []float64{64, 68, 140, 360, 560, checkout.P99LatencyMs}), now.Add(-2 * time.Minute).Format(time.RFC3339), checkout.P99LatencyMs},
			{"POST /api/v2/checkout/authorize", "checkout-api", checkoutStatus, checkout.ErrorRatePct * 0.9, checkout.P99LatencyMs * 0.92, checkout.BaseRPS * 0.65, "7ac81e2466a23cb5b2bd818c1f1f5847", mustTimedSparklineJSON(now, []float64{58, 63, 128, 320, 510, checkout.P99LatencyMs * 0.92}), now.Add(-4 * time.Minute).Format(time.RFC3339), checkout.P99LatencyMs * 0.92},
			{"SearchShard.Query(shard=3)", "search-indexer", searchStatus, search.ErrorRatePct, search.P99LatencyMs, search.BaseRPS * 0.35, "c4d218ef92a14b60883e19a044b51e93", mustTimedSparklineJSON(now, []float64{78, 84, 108, 148, 174, search.P99LatencyMs}), now.Add(-5 * time.Minute).Format(time.RFC3339), search.P99LatencyMs},
			{"POST /v1/ledger/settle", "payments-ledger", "Healthy", payments.ErrorRatePct, payments.P99LatencyMs, payments.BaseRPS, "9de70d1355912ba4c1ac707b2e2e6958", mustTimedSparklineJSON(now, []float64{42, 41, 44, 43, 45, payments.P99LatencyMs}), now.Add(-6 * time.Minute).Format(time.RFC3339), payments.P99LatencyMs},
			{"PATCH /api/v2/cart/items", "cart-service", "Healthy", cart.ErrorRatePct, cart.P99LatencyMs, cart.BaseRPS, "e6f43a01b4c36d82aa503bc266d73ab5", mustTimedSparklineJSON(now, []float64{38, 40, 41, 39, 42, cart.P99LatencyMs}), now.Add(-9 * time.Minute).Format(time.RFC3339), cart.P99LatencyMs},
			{"REDIS HGETALL cart:session", "redis-cart-cache", "Healthy", 0.01, 3.2, cart.BaseRPS * 1.4, "e6f43a01b4c36d82aa503bc266d73ab5", mustTimedSparklineJSON(now, []float64{2.9, 3.1, 3.2, 3.0, 3.1, 3.2}), now.Add(-9 * time.Minute).Format(time.RFC3339), 3.2},
		},
	)
}

func (t *localTelemetryServer) buildLockContentionFrame() map[string]any {
	checkout, _ := t.sim.GetApp("commerce", "checkout-api")
	waitMs := 512.0
	blockerStatus := "critical"
	waiterStatus := "warning"
	if checkout.Healthy {
		waitMs = 14.0
		blockerStatus = "ok"
		waiterStatus = "ok"
	}
	return recordFrame(
		[]frameCol{
			{"id", "string"}, {"parent", "string"}, {"label", "string"}, {"mode", "string"},
			{"value", "number"}, {"detail", "string"}, {"table", "string"}, {"status", "string"},
		},
		[][]any{
			{"pg-pid-4812", "", "pid 4812 · checkout-api-canary (pool max_conns=12)", "AccessExclusiveLock", waitMs, "Long-running tx holding connection slot during canary v2.15.0-rc2", "public.orders", blockerStatus},
			{"pg-pid-4891", "pg-pid-4812", "pid 4891 · POST /api/v2/checkout (trace 4bf92f35)", "RowExclusiveLock", waitMs * 0.94, "Blocked in pgxpool.Acquire waiting for free connection", "public.orders", blockerStatus},
			{"pg-pid-4903", "pg-pid-4812", "pid 4903 · POST /api/v2/checkout/authorize (trace 7ac81e24)", "RowExclusiveLock", waitMs * 0.87, "Retry #3 timed out after 500ms acquire budget", "public.orders", blockerStatus},
			{"pg-pid-4918", "pg-pid-4891", "pid 4918 · POST /api/v2/checkout/confirm (trace a1e409bc)", "ShareRowExclusive", waitMs * 0.78, "Queued behind order insert lock", "public.order_items", waiterStatus},
			{"pg-pid-4932", "pg-pid-4891", "pid 4932 · Inventory.ReserveSKU", "RowShareLock", waitMs * 0.55, "Waiting on order reservation confirmation", "public.inventory_holds", waiterStatus},
			{"pg-pid-4940", "pg-pid-4903", "pid 4940 · Ledger.Authorize", "RowShareLock", waitMs * 0.42, "Aborted due to upstream checkout rollback", "public.payment_intents", waiterStatus},
		},
	)
}

func (t *localTelemetryServer) buildIncidentFeedFrame() map[string]any {
	checkout, _ := t.sim.GetApp("commerce", "checkout-api")
	checkoutStatus := "ok"
	if !checkout.Healthy {
		checkoutStatus = "critical"
	}
	return recordFrame(
		[]frameCol{
			{"title", "string"}, {"subtitle", "string"}, {"body", "string"},
			{"metric", "string"}, {"status", "string"}, {"url", "string"}, {"emoji", "string"},
		},
		[][]any{
			{
				"Checkout Trace Waterfall: pgxpool.Acquire Span Error Burst",
				"Alert firing · commerce/checkout-api · Trace 4bf92f35",
				"Canary v2.15.0-rc2 lowered pgxpool max_conns to 12, causing 510ms acquire waits and 503 cascades.",
				fmt.Sprintf("%.1f%% span err", checkout.ErrorRatePct),
				checkoutStatus,
				"/dashboard/insights/?panel=alerts&alert=checkout-trace-db-span-errors",
				"🔥",
			},
			{
				"Canary Rollout v2.15.0-rc2 Held at Step 1 (25%)",
				"Deployment correlation · PR #418 (commit a93f1c2)",
				"Automated canary analysis failed error_rate & p99 latency checks; stable v2.14.3 unaffected at 64ms.",
				fmt.Sprintf("%.0fms p99", checkout.P99LatencyMs),
				checkoutStatus,
				"/dashboard/application/?namespace=commerce&name=checkout-api&tab=health",
				"🚀",
			},
			{
				"Search Indexer Shard 3 Fan-out Latency Spike",
				"Alert firing · search/search-indexer · Trace c4d218ef",
				"Segment compaction on search-indexer-2 elevated shard-3 fan-out spans past 180ms.",
				"192ms p99",
				"warning",
				"/dashboard/insights/?panel=alerts&alert=search-shard-trace-fanout",
				"🔎",
			},
			{
				"Payments Ledger v4.8.1 Preview Verified (0 Span Errors)",
				"Release · payments/payments-ledger · Trace 9de70d13",
				"Blue-green preview passed all settlement traces at 44ms p99 with zero failed spans.",
				"0.02% err",
				"ok",
				"/dashboard/insights/?dashboard=payments-ledger-overview",
				"✅",
			},
		},
	)
}

func (t *localTelemetryServer) buildIncidentCalendarFrame() map[string]any {
	today := time.Now().UTC()
	rows := make([][]any, 0, 28)
	counts := []int{0, 1, 0, 0, 2, 0, 1, 0, 0, 0, 1, 0, 3, 1, 0, 0, 1, 0, 0, 2, 0, 1, 0, 0, 1, 2, 1, 4}
	for i, c := range counts {
		d := today.AddDate(0, 0, -(len(counts) - 1 - i))
		status := "ok"
		label := "Nominal operations"
		if c >= 3 {
			status = "critical"
			label = "Checkout DB pool exhaustion & alert burst"
		} else if c >= 1 {
			status = "warning"
			label = "Transient canary / shard latency alerts"
		}
		rows = append(rows, []any{d.Format("2006-01-02"), c, label, status})
	}
	return recordFrame(
		[]frameCol{{"date", "string"}, {"count", "number"}, {"label", "string"}, {"status", "string"}},
		rows,
	)
}

func (t *localTelemetryServer) buildLatencyOutliersFrame() map[string]any {
	apps := t.sim.AllApps()
	rows := make([][]any, 0, len(apps))
	for i := range apps {
		a := &apps[i]
		status := "ok"
		if !a.Healthy {
			status = "critical"
		} else if a.P99LatencyMs > 120 {
			status = "warning"
		}
		rows = append(rows, []any{a.Name, a.P99LatencyMs, a.ErrorRatePct, a.BaseRPS, a.Namespace, status})
	}
	return recordFrame(
		[]frameCol{
			{"service", "string"}, {"p99_ms", "number"}, {"error_pct", "number"},
			{"rps", "number"}, {"project", "string"}, {"status", "string"},
		},
		rows,
	)
}

func (t *localTelemetryServer) buildSpanHistogramFrame() map[string]any {
	checkout, _ := t.sim.GetApp("commerce", "checkout-api")
	slowTail := 42
	verySlow := 18
	if !checkout.Healthy {
		slowTail = 610
		verySlow = 340
	}
	return recordFrame(
		[]frameCol{{"bucket", "string"}, {"lower", "number"}, {"upper", "number"}, {"count", "number"}, {"baseline", "number"}},
		[][]any{
			{"0-25ms", 0, 25, 420, 480},
			{"25-50ms", 25, 50, 960, 1120},
			{"50-100ms", 50, 100, 740, 810},
			{"100-250ms", 100, 250, 310, 220},
			{"250-500ms", 250, 500, slowTail, 48},
			{"500-1000ms", 500, 1000, verySlow, 14},
		},
	)
}

func (t *localTelemetryServer) buildServiceSpreadFrame() map[string]any {
	checkout, _ := t.sim.GetApp("commerce", "checkout-api")
	search, _ := t.sim.GetApp("search", "search-indexer")
	payments, _ := t.sim.GetApp("payments", "payments-ledger")
	cart, _ := t.sim.GetApp("commerce", "cart-service")

	cMax := checkout.P99LatencyMs * 1.12
	cStatus := "ok"
	if !checkout.Healthy {
		cStatus = "critical"
	}
	return recordFrame(
		[]frameCol{
			{"service", "string"}, {"min", "number"}, {"q1", "number"}, {"median", "number"},
			{"q3", "number"}, {"max", "number"}, {"mean", "number"}, {"status", "string"}, {"count", "number"},
		},
		[][]any{
			{"checkout-api", 18, 52, checkout.P99LatencyMs * 0.34, checkout.P99LatencyMs * 0.78, cMax, checkout.P99LatencyMs * 0.45, cStatus, 4820},
			{"search-indexer", 24, 58, search.P99LatencyMs * 0.42, search.P99LatencyMs * 0.76, search.P99LatencyMs * 1.15, search.P99LatencyMs * 0.51, "warning", 3190},
			{"payments-ledger", 12, 22, 31, 41, payments.P99LatencyMs * 1.08, 33, "ok", 2640},
			{"cart-service", 8, 16, 24, 34, cart.P99LatencyMs * 1.1, 26, "ok", 5120},
		},
	)
}

func (t *localTelemetryServer) buildErrorBudgetTreemapFrame() map[string]any {
	apps := t.sim.AllApps()
	rows := make([][]any, 0, len(apps))
	for i := range apps {
		a := &apps[i]
		rows = append(rows, []any{a.Name, a.Namespace, a.BaseRPS * 60, a.ErrorRatePct})
	}
	return recordFrame(
		[]frameCol{{"service", "string"}, {"project", "string"}, {"requests", "number"}, {"error_pct", "number"}},
		rows,
	)
}

func (t *localTelemetryServer) buildRegionLatencyMatrixFrame() map[string]any {
	checkout, _ := t.sim.GetApp("commerce", "checkout-api")
	search, _ := t.sim.GetApp("search", "search-indexer")
	payments, _ := t.sim.GetApp("payments", "payments-ledger")
	cart, _ := t.sim.GetApp("commerce", "cart-service")
	return recordFrame(
		[]frameCol{{"service", "string"}, {"region", "string"}, {"p95_ms", "number"}},
		[][]any{
			{"checkout-api", "us-east-1", checkout.P99LatencyMs * 0.95},
			{"checkout-api", "eu-west-1", checkout.P99LatencyMs * 0.88},
			{"checkout-api", "ap-southeast-2", checkout.P99LatencyMs * 1.04},
			{"search-indexer", "us-east-1", search.P99LatencyMs * 0.92},
			{"search-indexer", "eu-west-1", search.P99LatencyMs * 0.85},
			{"search-indexer", "ap-southeast-2", search.P99LatencyMs * 1.05},
			{"payments-ledger", "us-east-1", payments.P99LatencyMs * 0.9},
			{"payments-ledger", "eu-west-1", payments.P99LatencyMs * 0.95},
			{"payments-ledger", "ap-southeast-2", payments.P99LatencyMs * 1.02},
			{"cart-service", "us-east-1", cart.P99LatencyMs * 0.85},
			{"cart-service", "eu-west-1", cart.P99LatencyMs * 0.92},
			{"cart-service", "ap-southeast-2", cart.P99LatencyMs * 0.98},
		},
	)
}

func (t *localTelemetryServer) buildEdgePoPsFrame() map[string]any {
	checkout, _ := t.sim.GetApp("commerce", "checkout-api")
	usEastStatus := "ok"
	if !checkout.Healthy {
		usEastStatus = "critical"
	}
	return recordFrame(
		[]frameCol{{"latitude", "number"}, {"longitude", "number"}, {"location", "string"}, {"requests", "number"}, {"status", "string"}},
		[][]any{
			{39.0438, -77.4874, "Ashburn (us-east-1)", 1420, usEastStatus},
			{37.3382, -121.8863, "San Jose (us-west-1)", 980, "ok"},
			{51.5074, -0.1278, "London (eu-west-2)", 1140, "ok"},
			{50.1109, 8.6821, "Frankfurt (eu-central-1)", 890, "warning"},
			{1.3521, 103.8198, "Singapore (ap-southeast-1)", 760, "ok"},
			{-33.8688, 151.2093, "Sydney (ap-southeast-2)", 640, "ok"},
			{35.6762, 139.6503, "Tokyo (ap-northeast-1)", 820, "ok"},
		},
	)
}

func (t *localTelemetryServer) buildTimelineAnnotationsFrame() map[string]any {
	now := time.Now().UTC()
	return recordFrame(
		[]frameCol{{"timestamp", "string"}, {"end_timestamp", "string"}, {"label", "string"}, {"severity", "string"}},
		[][]any{
			{now.Add(-42 * time.Minute).Format(time.RFC3339), nil, "Deploy: canary v2.15.0-rc2 (25%)", "info"},
			{now.Add(-38 * time.Minute).Format(time.RFC3339), now.Format(time.RFC3339), "Incident: pgxpool exhaustion & span error storm", "critical"},
			{now.Add(-36 * time.Minute).Format(time.RFC3339), nil, "Alert: pgxpool.Acquire span errors > 2%", "critical"},
			{now.Add(-28 * time.Minute).Format(time.RFC3339), nil, "SRE Triage: rollout held at step 1", "warning"},
			{now.Add(-18 * time.Minute).Format(time.RFC3339), now.Add(-4 * time.Minute).Format(time.RFC3339), "Incident: search shard-3 compaction spike", "warning"},
			{now.Add(-12 * time.Minute).Format(time.RFC3339), nil, "Release: payments-ledger v4.8.1 verified", "info"},
		},
	)
}

type frameCol struct {
	key, typ string
}

func recordFrame(cols []frameCol, rows [][]any) map[string]any {
	colDefs := make([]map[string]string, 0, len(cols))
	for _, c := range cols {
		colDefs = append(colDefs, map[string]string{"key": c.key, "type": c.typ})
	}
	return map[string]any{
		"columns": colDefs,
		"rows":    rows,
	}
}

func mustSparklineJSON(values []float64) string {
	raw, err := json.Marshal(values)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func mustTimedSparklineJSON(now time.Time, values []float64) string {
	pts := make([]map[string]any, 0, len(values))
	for i, v := range values {
		ts := now.Add(-time.Duration((len(values)-1-i)*5) * time.Minute).Format(time.RFC3339)
		pts = append(pts, map[string]any{"timestamp": ts, "value": v})
	}
	raw, err := json.Marshal(pts)
	if err != nil {
		return "[]"
	}
	return string(raw)
}
