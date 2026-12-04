package observability

import (
	"context"

	"go.opentelemetry.io/otel/propagation"
)

const workloadTraceParent = "observability.paprika.io/traceparent"

// WorkloadTraceAnnotations carries the creating RPC across the asynchronous
// reconciliation boundary. Persist only the W3C parent, never request baggage.
func WorkloadTraceAnnotations(ctx context.Context) map[string]string {
	h := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, h)
	if parent := h.Get("traceparent"); parent != "" {
		return map[string]string{workloadTraceParent: parent}
	}
	return nil
}

func WorkloadTraceContext(ctx context.Context, annotations map[string]string) context.Context {
	return propagation.TraceContext{}.Extract(ctx, propagation.MapCarrier{"traceparent": annotations[workloadTraceParent]})
}
