package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestBasicLoginHandlerBodyLimitsAndValidation(t *testing.T) {
	t.Parallel()
	hash, err := bcrypt.GenerateFromPassword([]byte("s3cr3t-pass"), bcrypt.MinCost)
	require.NoError(t, err)

	handler := BasicLoginHandler(
		BasicAuthConfig{Username: "admin", PasswordHash: string(hash)},
		[]byte("0123456789abcdef0123456789abcdef"),
		nil,
	)

	// Oversized request body must be rejected with 413 Request Entity Too Large.
	bigBody := `{"username":"admin","password":"` + strings.Repeat("a", maxAuthRequestSize+1024) + `"}`
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/auth/basic-login", strings.NewReader(bigBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)

	// Trailing JSON tokens must be rejected with 400 Bad Request.
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/auth/basic-login", strings.NewReader(`{"username":"admin","password":"s3cr3t-pass"}{"extra":true}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)

	// Wrong username returns 401.
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/auth/basic-login", strings.NewReader(`{"username":"wrong","password":"s3cr3t-pass"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)

	// Valid credentials return 200 with no-store.
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/auth/basic-login", strings.NewReader(`{"username":"admin","password":"s3cr3t-pass"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
}
