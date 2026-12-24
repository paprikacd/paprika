package observabilitygateway

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

func consentResponse(t *testing.T, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	ConsentHandler().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, target, nil))
	return rec
}

func TestConsentHandlerRequiresRid(t *testing.T) {
	t.Parallel()
	require.Equal(t, http.StatusBadRequest, consentResponse(t, http.MethodGet, "/observe/consent").Code)
}

func TestConsentHandlerRejectsPost(t *testing.T) {
	t.Parallel()
	require.Equal(t, http.StatusMethodNotAllowed, consentResponse(t, http.MethodPost, "/observe/consent?rid=abc").Code)
}

func TestConsentHandlerHandsTheRequestToTheConsole(t *testing.T) {
	t.Parallel()
	// A rid can hold anything a caller typed. None of it may change where the
	// browser goes, or add to what is passed on.
	for _, rid := range []string{"abc123", `//evil.example/?x=1&surface=fleet#f`, `</script><script>alert(1)</script>`, "a\r\nSet-Cookie: x=1"} {
		rec := consentResponse(t, http.MethodGet, "/observe/consent?scope=paprika:insights:write&rid="+url.QueryEscape(rid))
		require.Equal(t, http.StatusFound, rec.Code)
		require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		require.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))

		location, err := url.Parse(rec.Header().Get("Location"))
		require.NoError(t, err)
		require.Empty(t, location.Scheme)
		require.Empty(t, location.Host)
		require.Empty(t, location.Fragment)
		require.Equal(t, "/mcp/consent/", location.Path)
		require.Equal(t, url.Values{"surface": {"observe"}, "rid": {rid}}, location.Query())
	}
}
