package observability

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// ReleaseTraceParent is management metadata. Keeping it on the Release avoids
// changing the Deployment pod-template hash or storing baggage in Kubernetes.
const ReleaseTraceParent = "observability.paprika.io/traceparent"

func StampReleaseTrace(ctx context.Context, annotations map[string]string) {
	delete(annotations, ReleaseTraceParent)
	if !trace.SpanFromContext(ctx).IsRecording() {
		return
	}
	carrier := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, carrier)
	if parent := carrier.Get("traceparent"); parent != "" {
		annotations[ReleaseTraceParent] = parent
	}
}

func ReleaseProcessSpan(ctx context.Context, annotations map[string]string, namespace, release string) (context.Context, func(error)) {
	parent := annotations[ReleaseTraceParent]
	remote := propagation.TraceContext{}.Extract(context.Background(), propagation.MapCarrier{"traceparent": parent})
	sc := trace.SpanContextFromContext(remote)
	if !sc.IsValid() {
		return ctx, func(error) {}
	}
	queueSpan := trace.SpanFromContext(ctx)
	tracer := queueSpan.TracerProvider().Tracer("paprika/controller")
	ctx, span := tracer.Start(trace.ContextWithRemoteSpanContext(ctx, sc), "Release.process",
		trace.WithLinks(trace.Link{SpanContext: queueSpan.SpanContext()}),
		trace.WithAttributes(attribute.String("k8s.namespace.name", namespace), attribute.String("paprika.release", release)))
	return ctx, func(err error) {
		if err != nil {
			span.SetStatus(codes.Error, "release reconciliation failed")
		}
		span.End()
	}
}
