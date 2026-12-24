package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/benebsworth/paprika/internal/metrics"
)

func TestDebugRuntimeEndpoint(t *testing.T) {
	mux := newPprofMux()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/debug/runtime", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /debug/runtime status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}

	var snap metrics.RuntimeFootprint
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode /debug/runtime JSON: %v (body=%s)", err, rec.Body.String())
	}
	if snap.HeapInuseBytes == 0 {
		t.Fatalf("expected non-zero heap_inuse_bytes, got %+v", snap)
	}
	if snap.Goroutines == 0 {
		t.Fatalf("expected non-zero goroutines, got %+v", snap)
	}
	if snap.GOMAXPROCSCount == 0 {
		t.Fatalf("expected non-zero gomaxprocs, got %+v", snap)
	}
}
