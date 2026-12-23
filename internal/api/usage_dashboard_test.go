package apiserver

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/api/auth"
)

func TestUsageDashboardRequiresObservabilityReader(t *testing.T) {
	var collectorCalls atomic.Int32
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		collectorCalls.Add(1)
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.URL.RawQuery != "" {
			t.Error("collector received caller-controlled credentials or query")
		}
		_, _ = w.Write([]byte(`{"observedAt":42}`))
	}))
	defer collector.Close()

	authenticator, err := auth.NewSelfSignedAuthenticatorForAudience([]byte("test"), auth.ConsoleAPIAudience, "")
	require.NoError(t, err)
	authorizer := auth.NewRBACAuthorizer([]auth.RBACRule{{
		Subjects: []string{"reader"}, Actions: []string{"read"},
		Resources: []string{"observabilityproviders"}, Namespaces: []string{"tautau"},
	}})
	handler := usageDashboardHandler(authenticator, authorizer, collector.URL, "tautau")
	for _, tt := range []struct {
		name    string
		method  string
		subject string
		code    int
	}{
		{"anonymous", http.MethodGet, "", http.StatusUnauthorized},
		{"other user", http.MethodGet, "other", http.StatusForbidden},
		{"mutating method", http.MethodPost, "reader", http.StatusMethodNotAllowed},
		{"observability reader", http.MethodGet, "reader", http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequestWithContext(t.Context(), tt.method, TautauDashboardPath+"?collector=other", http.NoBody)
			request.AddCookie(&http.Cookie{
				Name:     "session",
				Value:    "test",
				Secure:   true,
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
			})
			if tt.subject != "" {
				token, err := auth.IssueTokenWithOptions(auth.TokenOptions{Subject: tt.subject, Audience: auth.ConsoleAPIAudience, Secret: []byte("test")})
				require.NoError(t, err)
				request.Header.Set("Authorization", "Bearer "+token)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			require.Equal(t, tt.code, response.Code)
			require.Equal(t, "private, no-store", response.Header().Get("Cache-Control"))
			if tt.code == http.StatusOK {
				require.JSONEq(t, `{"observedAt":42}`, response.Body.String())
			}
		})
	}
	require.EqualValues(t, 1, collectorCalls.Load())
}
