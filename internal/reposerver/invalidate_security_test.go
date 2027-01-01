package reposerver

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/benebsworth/paprika/internal/cache"
)

func TestHandleInvalidate_RejectsOversizedBody(t *testing.T) {
	t.Parallel()

	srv := &Server{invalidator: &cache.Invalidator{}}
	body := append([]byte(`{"sourceType":"git","sourceUrl":"`), bytes.Repeat([]byte("a"), maxInvalidateBodyBytes+64)...)
	body = append(body, []byte(`"}`)...)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/invalidate", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.handleInvalidate(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("POST /invalidate with >64 KiB body status = %d, want 413", rec.Code)
	}
}
