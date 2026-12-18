package stream

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestEnrichRecordMetadata_StructuredJSONPodLog(t *testing.T) {
	raw := `2026-12-18T04:18:52.563942Z {"ts":"2026-12-18T04:18:52.563942Z","level":"error","service":"checkout-api","pod":"checkout-api-canary-1","image":"ghcr.io/acme/checkout-api:v2.15.0-rc2","method":"POST","path":"/api/v2/checkout","status":503,"latency_ms":640.5,"db_pool":"exhausted","msg":"pgxpool acquire timeout after 500ms (max_conns=20 active=20 waiting=48)","trace_id":"4bf92f3577b34da6a3ce929d6b24b430","span_id":"00f067aa9e3fca74"}`
	entity := EntityKey{
		Cluster: "local-k8s", Namespace: "commerce", Application: "checkout-api",
		Kind: "Pod", Name: "checkout-api-canary-1", Pod: "checkout-api-canary-1", Container: "checkout",
	}

	rec := parseLogLine(raw, &entity, time.Now().UTC())
	require.Equal(t, SeverityError, rec.Severity)
	require.Equal(t, "pgxpool acquire timeout after 500ms (max_conns=20 active=20 waiting=48)", rec.Summary)
	require.Equal(t, "4bf92f3577b34da6a3ce929d6b24b430", rec.TraceID)
	require.InDelta(t, 640.5, rec.SpanDurationMs, 0.01)
	require.Equal(t, "POST", rec.Labels["http.method"])
	require.Equal(t, "/api/v2/checkout", rec.Labels["http.path"])
	require.Equal(t, "503", rec.Labels["http.status"])
	require.Equal(t, "640.5ms", rec.Labels["latency_ms"])
	require.Equal(t, "00f067aa9e3fca74", rec.Labels["span_id"])
	require.Equal(t, "exhausted", rec.Labels["db_pool"])
	require.Equal(t, "v2.15.0-rc2", rec.Labels["image_tag"])
	require.NotContains(t, rec.Labels, "ts")
	require.NotContains(t, rec.Labels, "msg")
}

func TestEnrichRecordMetadata_LogfmtPlainTextAndK8sObject(t *testing.T) {
	eng := NewEngine(&Config{})
	defer eng.Close()

	stored, _ := eng.Ingest(&Record{
		Signal:   SignalLog,
		Severity: SeverityError,
		Entity: EntityKey{
			Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api",
			Kind: "Pod", Name: "checkout-api-canary-1",
		},
		Summary: "ERROR 503 pgxpool acquire timeout calling postgres-primary:5432 on /api/v2/checkout (pool_active=64/64) after 520ms canary v2.15.0-rc2",
	})

	require.Equal(t, "503", stored.Labels["http.status"])
	require.Equal(t, "/api/v2/checkout", stored.Labels["http.path"])
	require.Equal(t, "postgres-primary:5432", stored.Labels["upstream"])
	require.Equal(t, "64/64", stored.Labels["pool_active"])
	require.Equal(t, "v2.15.0-rc2", stored.Labels["revision"])
	require.Equal(t, "canary", stored.Labels["role"])
	require.InDelta(t, 520, stored.SpanDurationMs, 0.01)

	crdStored, _ := eng.Ingest(&Record{
		Signal:   SignalRollout,
		Severity: SeverityWarning,
		Entity: EntityKey{
			Cluster: "prod-eu", Namespace: "commerce", Application: "checkout-api",
			Kind: "Rollout", Name: "checkout-api-rollout", APIVersion: "rollouts.paprika.io/v1",
		},
		Summary: "Rollout commerce/checkout-api paused at canary 25%",
		Object: map[string]any{
			"metadata": map[string]any{
				"annotations": map[string]string{"owner": "checkout-team", "paprika.io/tier": "tier-0"},
			},
			"spec": map[string]any{"replicas": int64(4)},
			"status": map[string]any{
				"phase":             "Paused",
				"currentStepWeight": int64(25),
				"readyReplicas":     int64(3),
				"conditions": []any{
					map[string]any{"type": "Healthy", "status": "False", "reason": "CanaryDegraded"},
				},
			},
		},
	})

	require.Equal(t, "Paused", crdStored.Labels["phase"])
	require.Equal(t, "25%", crdStored.Labels["weight"])
	require.Equal(t, "3/4", crdStored.Labels["replicas"])
	require.Equal(t, "CanaryDegraded", crdStored.Labels["reason"])
	require.Equal(t, "Healthy=False", crdStored.Labels["condition"])
	require.Equal(t, "checkout-team", crdStored.Labels["owner"])
	require.Equal(t, "tier-0", crdStored.Labels["tier"])
}

func TestEnrichRecordMetadata_SynthesizesSummaryWhenJSONHasNoMsg(t *testing.T) {
	raw := `{"level":"error","method":"POST","path":"/api/v2/pay","status":502,"latency_ms":1240}`
	rec := parseLogLine(raw, &EntityKey{Cluster: "c1", Namespace: "payments", Kind: "Pod", Name: "pay-1", Pod: "pay-1"}, time.Now().UTC())
	require.Equal(t, "POST /api/v2/pay → HTTP 502 (1.24s)", rec.Summary)
	require.Equal(t, "502", rec.Labels["http.status"])
	require.Equal(t, "1.24s", rec.Labels["latency_ms"])
}
