package agentclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	agentserver "github.com/benebsworth/paprika/internal/agent/server"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type handlerTransport struct{ handler http.Handler }

func (t handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	t.handler.ServeHTTP(w, r.Clone(context.Background()))
	return w.Result(), nil
}

func TestControllerAndAgentShareApplyTrace(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() { otel.SetTracerProvider(previous) })
	ctx, parent := tp.Tracer("test").Start(t.Context(), "Release.process")
	defer parent.End()
	client := NewControllerClient("http://agent", &http.Client{Transport: handlerTransport{(&agentserver.Server{}).Handler()}})
	resp, err := client.Apply(ctx, &agentserver.ApplyRequest{Manifests: []byte("invalid: [")})
	require.NoError(t, err)
	require.NotEmpty(t, resp.Errors)
	spans := rec.Ended()
	require.Len(t, spans, 3)
	require.Equal(t, "agent.apply.manifests", spans[0].Name())
	require.Equal(t, "controller.agent.apply", spans[2].Name())
	require.Equal(t, parent.SpanContext().SpanID(), spans[2].Parent().SpanID())
	require.Equal(t, spans[2].SpanContext().SpanID(), spans[1].Parent().SpanID())
	require.True(t, spans[1].Parent().IsRemote())
	require.Equal(t, spans[1].SpanContext().SpanID(), spans[0].Parent().SpanID())
	for _, s := range spans {
		require.Equal(t, parent.SpanContext().TraceID(), s.SpanContext().TraceID())
	}
	require.Equal(t, codes.Error, spans[0].Status().Code)
	require.Equal(t, codes.Error, spans[2].Status().Code)
}
