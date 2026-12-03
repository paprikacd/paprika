package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/benebsworth/paprika/internal/insights"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type traceRoundTrip func(*http.Request) (*http.Response, error)

func (f traceRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDashboardRequestCrossesProxyWithOnlyTraceContext(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	old := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() { otel.SetTracerProvider(old) })
	const token = "test-service-token-with-at-least-32-characters"
	store, err := insights.OpenStore(t.TempDir())
	require.NoError(t, err)
	s, err := insights.NewServer(insights.Config{Token: token}, store)
	require.NoError(t, err)
	handler := s.Handler()
	proxy, err := insightsReverseProxy(&url.URL{Scheme: "http", Host: "insights.test"}, token)
	require.NoError(t, err)
	proxy.Transport = traceRoundTrip(func(r *http.Request) (*http.Response, error) {
		require.NotEmpty(t, r.Header.Get("traceparent"))
		require.Empty(t, r.Header.Get("baggage"))
		require.Empty(t, r.Header.Get("Cookie"))
		require.Equal(t, "Bearer "+token, r.Header.Get("Authorization"))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r.Clone(context.Background()))
		return w.Result(), nil
	})
	const traceID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const webID = "bbbbbbbbbbbbbbbb"
	req := httptest.NewRequestWithContext(t.Context(), "GET", "/api/insights/dashboards", http.NoBody)
	req.Header.Set("traceparent", "00-"+traceID+"-"+webID+"-01")
	req.Header.Set("baggage", "private=value")
	req.Header.Set("Authorization", "Bearer browser")
	w := httptest.NewRecorder()
	otelhttp.NewHandler(proxy, "api", otelhttp.WithPropagators(propagation.TraceContext{})).ServeHTTP(w, req)
	require.Equal(t, 200, w.Code)
	spans := recorder.Ended()
	require.Len(t, spans, 2)
	require.Equal(t, webID, spans[1].Parent().SpanID().String())
	require.Equal(t, traceID, spans[0].SpanContext().TraceID().String())
	require.Equal(t, spans[1].SpanContext().SpanID(), spans[0].Parent().SpanID())
	require.True(t, spans[0].Parent().IsRemote())
}
