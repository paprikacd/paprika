package insights

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAlertEvaluatorLifecycleChartEventsAndWebhooks(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	promValue := "0.08" // breaches > 0.05
	promSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		v := promValue
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data": map[string]any{
				"resultType": "matrix",
				"result": []map[string]any{
					{
						"metric": map[string]string{"__name__": "http_error_ratio", "service": "api"},
						"values": [][]any{{float64(1700000000), v}},
					},
				},
			},
		})
	}))
	defer promSrv.Close()

	var webhookPayloads []map[string]any
	var webhookSigs []string
	var slackTexts []string
	const testSignKey = "alert-webhook-signing-test-key"

	webhookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/slack" {
			var p map[string]string
			_ = json.Unmarshal(body, &p)
			slackTexts = append(slackTexts, p["text"])
		} else {
			var p map[string]any
			_ = json.Unmarshal(body, &p)
			webhookPayloads = append(webhookPayloads, p)
			webhookSigs = append(webhookSigs, r.Header.Get(eventSignatureHeader))
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer webhookSrv.Close()

	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	nowFn := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	store, err := OpenStore(t.TempDir())
	require.NoError(t, err)
	s, err := NewServer(Config{
		InsecureDev: true,
		Providers: []ProviderConfig{
			{ID: "prom", Name: "Prometheus", Type: "prometheus", URL: promSrv.URL},
		},
		Alerting: &AlertingConfig{
			WebhookURL:      webhookSrv.URL + "/hook",
			SlackWebhookURL: webhookSrv.URL + "/slack",
			WebhookSecret:   testSignKey,
			HTTPClient:      webhookSrv.Client(),
			Now:             nowFn,
		},
	}, store)
	require.NoError(t, err)

	rule := AlertRule{
		ID:              "api-error-rate",
		Name:            "API 5xx ratio high",
		ProviderID:      "prom",
		Query:           "http_error_ratio",
		Kind:            "metrics",
		Operator:        ">",
		Threshold:       0.05,
		Unit:            "ratio",
		ForMinutes:      5,
		Severity:        "critical",
		Channels:        []string{"webhook", "slack"},
		EmitChartEvents: true,
		Enabled:         true,
		State:           "normal",
		Service:         "api",
		DashboardID:     "fleet-overview",
	}

	// 1. Read-only POST /api/alert-rules/test does not persist or send webhooks.
	testBody, _ := json.Marshal(rule)
	rec := request(t, s.Handler(), http.MethodPost, "/api/alert-rules/test", testBody, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var testReport AlertRuleTestReport
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &testReport))
	require.True(t, testReport.Outcome.Breached)
	require.Equal(t, "pending", testReport.Outcome.State)
	require.Len(t, testReport.SeriesBreakdown, 1)
	require.Empty(t, webhookPayloads)

	// 2. Save rule via PUT /api/alert-rules/{id}.
	rec = request(t, s.Handler(), http.MethodPut, "/api/alert-rules/api-error-rate", testBody, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// 3. First evaluate -> pending (forMinutes=5 not yet elapsed; no webhook/chart event yet).
	rec = request(t, s.Handler(), http.MethodPost, "/api/alert-rules/api-error-rate/evaluate", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var evaluated AlertRule
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &evaluated))
	require.Equal(t, "pending", evaluated.State)
	require.NotEmpty(t, evaluated.FiringSince)
	require.Len(t, evaluated.Occurrences, 1)
	require.Empty(t, webhookPayloads)
	require.Empty(t, s.events.list("", "", "", 0, 0, 50))

	// 4. Advance 6 minutes -> transitions to firing, emits chart event + signed webhook + Slack.
	advance(6 * time.Minute)
	rec = request(t, s.Handler(), http.MethodPost, "/api/alert-rules/api-error-rate/evaluate", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &evaluated))
	require.Equal(t, "firing", evaluated.State)
	require.Equal(t, 2, evaluated.Occurrences[0].Count)

	mu.Lock()
	require.Len(t, webhookPayloads, 1)
	require.Equal(t, "insights.alert.firing", webhookPayloads[0]["event"])
	require.NotEmpty(t, webhookSigs[0])
	require.Len(t, slackTexts, 1)
	require.Contains(t, slackTexts[0], "API 5xx ratio high")
	mu.Unlock()

	events := s.events.list("", "", "", 0, 0, 50)
	require.Len(t, events, 1)
	require.Equal(t, "alert", events[0].Category)
	require.Contains(t, events[0].Title, "Alert firing")

	// 5. Re-evaluating immediately deduplicates webhook notifications within repeat window.
	advance(1 * time.Minute)
	rec = request(t, s.Handler(), http.MethodPost, "/api/alert-rules/api-error-rate/evaluate", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	mu.Lock()
	require.Len(t, webhookPayloads, 1, "duplicate firing notification must be deduplicated")
	mu.Unlock()

	// 6. GET /api/alert-rules/instances returns active firing instance.
	rec = request(t, s.Handler(), http.MethodGet, "/api/alert-rules/instances", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var instResp struct {
		Instances []AlertInstanceView `json:"instances"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &instResp))
	require.Len(t, instResp.Instances, 1)
	require.Equal(t, "api-error-rate", instResp.Instances[0].RuleID)

	// 7. Silence rule via POST /api/alert-rules/{id}/silence and then clear silence.
	rec = request(t, s.Handler(), http.MethodPost, "/api/alert-rules/api-error-rate/silence", []byte(`{"minutes":30,"actor":"oncall"}`), nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &evaluated))
	require.Equal(t, "silenced", evaluated.State)
	require.NotEmpty(t, evaluated.SilencedUntil)

	rec = request(t, s.Handler(), http.MethodPost, "/api/alert-rules/api-error-rate/silence", []byte(`{"minutes":null}`), nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &evaluated))
	require.Equal(t, "firing", evaluated.State)

	// 8. Metric recovers below threshold -> transitions to normal, emits resolved chart event & webhook.
	mu.Lock()
	promValue = "0.01"
	mu.Unlock()
	advance(2 * time.Minute)
	rec = request(t, s.Handler(), http.MethodPost, "/api/alert-rules/api-error-rate/evaluate", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	evaluated = AlertRule{}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &evaluated))
	require.Equal(t, "normal", evaluated.State)
	require.Empty(t, evaluated.Occurrences)

	mu.Lock()
	require.Len(t, webhookPayloads, 2)
	require.Equal(t, "insights.alert.resolved", webhookPayloads[1]["event"])
	mu.Unlock()
	require.Len(t, s.events.list("", "", "", 0, 0, 50), 2)
}

func TestAlertEvaluatorBackgroundLoopAndHMACSignature(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var gotBody []byte
	var gotSig string
	doneCh := make(chan struct{}, 1)

	promSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"__name__":"up"},"values":[[1700000000,"0"]]}]}}`)
	}))
	defer promSrv.Close()

	const secret = "hmac-test-secret"
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		gotBody = b
		gotSig = r.Header.Get(eventSignatureHeader)
		mu.Unlock()
		select {
		case doneCh <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer hookSrv.Close()

	store, err := OpenStore(t.TempDir())
	require.NoError(t, err)
	s, err := NewServer(Config{
		InsecureDev: true,
		Providers:   []ProviderConfig{{ID: "prom", Name: "Prom", Type: "prometheus", URL: promSrv.URL}},
		Alerting: &AlertingConfig{
			EvalInterval:  25 * time.Millisecond,
			WebhookURL:    hookSrv.URL,
			WebhookSecret: secret,
			HTTPClient:    hookSrv.Client(),
		},
	}, store)
	require.NoError(t, err)
	require.NoError(t, s.alertRules.upsert(&AlertRule{
		ID:         "target-down",
		Name:       "Target Down",
		ProviderID: "prom",
		Query:      "up",
		Kind:       "metrics",
		Operator:   "<",
		Threshold:  1,
		ForMinutes: 0,
		Severity:   "critical",
		Channels:   []string{"webhook"},
		Enabled:    true,
		State:      "normal",
		Labels:     map[string]string{},
	}))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.StartAlertEvaluator(ctx)

	select {
	case <-doneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for scheduled alert evaluation webhook")
	}
	cancel()

	mu.Lock()
	bodyCopy := bytes.Clone(gotBody)
	sigCopy := gotSig
	mu.Unlock()

	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(bodyCopy)
	require.Equal(t, "sha256="+hex.EncodeToString(mac.Sum(nil)), sigCopy)
}
