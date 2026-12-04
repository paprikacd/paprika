package agentclient

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	agentserver "github.com/benebsworth/paprika/internal/agent/server"
	"github.com/benebsworth/paprika/internal/observability"
)

func TestApplyContinuesWorkloadTraceAndRecordsProviderOutcome(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdk.NewTracerProvider(sdk.WithSpanProcessor(recorder))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() {
		otel.SetTracerProvider(previous)
		_ = tp.Shutdown(context.Background())
	})
	rpc, root := tp.Tracer("test").Start(context.Background(), "create workload")
	defer root.End()
	reconcile := observability.WorkloadTraceContext(context.Background(), observability.WorkloadTraceAnnotations(rpc))
	for _, tc := range []struct {
		name       string
		code       int
		body       string
		wantStatus codes.Code
	}{
		{"success", 200, `{"applied":1}`, codes.Unset},
		{"agent rejected manifest", 200, `{"errors":["invalid manifest"]}`, codes.Error},
		{"provider unavailable", 503, `unavailable`, codes.Error},
	} {
		t.Run(tc.name, func(t *testing.T) {
			received := make(chan trace.SpanContext, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ctx := propagation.TraceContext{}.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
				received <- trace.SpanContextFromContext(ctx)
				w.WriteHeader(tc.code)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			_, err := NewControllerClient(server.URL, server.Client()).Apply(reconcile, &agentserver.ApplyRequest{})
			if (err != nil) != (tc.code != http.StatusOK) {
				t.Fatalf("unexpected apply result: %v", err)
			}
			ended := recorder.Ended()
			span := ended[len(ended)-1]
			if wire := <-received; !wire.IsRemote() || !wire.Equal(span.SpanContext().WithRemote(true)) ||
				span.Parent().SpanID() != root.SpanContext().SpanID() || span.Name() != "sandbox.provider.apply" ||
				span.SpanKind() != trace.SpanKindClient || span.Status().Code != tc.wantStatus {
				t.Fatalf("incorrect provider span or propagated parent: %v status=%v", wire, span.Status())
			}
			attrs := span.Attributes()
			if len(attrs) != 1 || attrs[0].Key != "http.response.status_code" || attrs[0].Value.AsInt64() != int64(tc.code) {
				t.Fatalf("unexpected provider attributes: %v", attrs)
			}
		})
	}
}
