package insights

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestEventsWebhookIngestAndAuth(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	const serviceToken = "test-service-token-0123456789abcdef01"
	const webhookSecret = "whsec_test_shared_secret_9a8b7c6d" //nolint:gosec // test fixture HMAC secret
	srv, err := NewServer(Config{
		Token:               serviceToken,
		EventsWebhookSecret: webhookSecret,
	}, store)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	handler := srv.Handler()

	// 1. Valid signed single-event push succeeds with 201 Created
	payload := []byte(`{
		"title": "Deploy checkout v2.19.0",
		"category": "deployment",
		"severity": "info",
		"service": "checkout",
		"tags": ["deploy", "production", "canary"],
		"description": "Rolled out commit 8f3a1c2 via GitHub Actions"
	}`)
	nowSec := time.Now().UTC().Unix()
	sig := SignEventsWebhookPayload(webhookSecret, nowSec, payload)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/events/ingest", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(eventTimestampHeader, strconv.FormatInt(nowSec, 10))
	req.Header.Set(eventSignatureHeader, sig)
	req.Header.Set(eventDeliveryIDHeader, "gha-run-98124")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Ingested int           `json:"ingested"`
		Events   []StoredEvent `json:"events"`
	}
	if decodeErr := json.Unmarshal(rec.Body.Bytes(), &resp); decodeErr != nil {
		t.Fatalf("decode response: %v", decodeErr)
	}
	if resp.Ingested != 1 || len(resp.Events) != 1 || resp.Events[0].ID != "gha-run-98124" || resp.Events[0].Source != "webhook" {
		t.Fatalf("unexpected ingest response: %+v", resp)
	}

	// 2. Invalid signature is rejected with 401
	badSigReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/events/ingest", bytes.NewReader(payload))
	badSigReq.Header.Set(eventTimestampHeader, strconv.FormatInt(nowSec, 10))
	badSigReq.Header.Set(eventSignatureHeader, SignEventsWebhookPayload("wrong-secret", nowSec, payload))
	badSigRec := httptest.NewRecorder()
	handler.ServeHTTP(badSigRec, badSigReq)
	if badSigRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong secret, got %d", badSigRec.Code)
	}

	// 3. Stale timestamp outside replay window is rejected with 401
	oldSec := time.Now().UTC().Add(-10 * time.Minute).Unix()
	staleReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/events/ingest", bytes.NewReader(payload))
	staleReq.Header.Set(eventTimestampHeader, strconv.FormatInt(oldSec, 10))
	staleReq.Header.Set(eventSignatureHeader, SignEventsWebhookPayload(webhookSecret, oldSec, payload))
	staleRec := httptest.NewRecorder()
	handler.ServeHTTP(staleRec, staleReq)
	if staleRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for replayed timestamp, got %d", staleRec.Code)
	}

	// 4. Batch ingest succeeds and GET /api/events returns persisted events
	batchPayload := []byte(`{"events":[
		{"id":"inc-1","title":"Payments pool saturation","category":"incident","severity":"critical","timestamp":"2026-12-14T05:00:00Z","endTimestamp":"2026-12-14T05:08:00Z","service":"payments"},
		{"id":"rel-1","title":"Pool max_conns increased","category":"release","severity":"info","timestamp":"2026-12-14T05:09:00Z","service":"payments"}
	]}`)
	batchReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/events/ingest", bytes.NewReader(batchPayload))
	batchReq.Header.Set(eventTimestampHeader, strconv.FormatInt(nowSec, 10))
	batchReq.Header.Set(eventSignatureHeader, SignEventsWebhookPayload(webhookSecret, nowSec, batchPayload))
	batchRec := httptest.NewRecorder()
	handler.ServeHTTP(batchRec, batchReq)
	if batchRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for batch, got %d: %s", batchRec.Code, batchRec.Body.String())
	}

	// 5. Authenticated list returns all 3 events and survives reopening the store
	reopened, err := openEventStore(dir)
	if err != nil {
		t.Fatalf("reopen event store: %v", err)
	}
	if got := len(reopened.list("", "", "", 0, 0, 100)); got != 3 {
		t.Fatalf("expected 3 persisted events after reopen, got %d", got)
	}

	listReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/events?category=incident", nil)
	listReq.Header.Set("Authorization", "Bearer "+serviceToken)
	listRec := httptest.NewRecorder()
	handler.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on list, got %d", listRec.Code)
	}
	var listResp struct {
		Events []StoredEvent `json:"events"`
	}
	if decodeErr := json.Unmarshal(listRec.Body.Bytes(), &listResp); decodeErr != nil {
		t.Fatalf("decode list response: %v", decodeErr)
	}
	if len(listResp.Events) != 1 || listResp.Events[0].ID != "inc-1" {
		t.Fatalf("expected filtered incident event, got %+v", listResp.Events)
	}

	// 6. Delete works via authenticated endpoint
	delReq := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/events/inc-1", nil)
	delReq.Header.Set("Authorization", "Bearer "+serviceToken)
	delRec := httptest.NewRecorder()
	handler.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 on delete, got %d", delRec.Code)
	}
}

func TestEventsWebhookFailsClosedWithoutSecret(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	srv, err := NewServer(Config{Token: "service-token-0123456789abcdef0123456"}, store)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/events/ingest", bytes.NewReader([]byte(`{"title":"Unsigned"}`)))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when webhook secret is unconfigured, got %d", rec.Code)
	}
}
