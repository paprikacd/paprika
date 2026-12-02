package apiserver

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	pipelines "github.com/benebsworth/paprika/api/pipelines/v1alpha1"
	v1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/observability"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestWorkerTraceSurvivesApplyAndRollback(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() { require.NoError(t, tp.Shutdown(context.Background())) })
	tracer := tp.Tracer("test")
	c := newApplyBundleClient(t)
	server := NewPaprikaServer(c, nil)
	for i, id := range []string{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "cccccccccccccccccccccccccccccccc"} {
		incoming := "00-" + id + "-bbbbbbbbbbbbbbbb-01"
		ctx := propagation.TraceContext{}.Extract(context.Background(), propagation.MapCarrier{"traceparent": incoming})
		ctx, apiSpan := tracer.Start(ctx, "request")
		if i == 0 {
			_, err := server.ApplyBundle(ctx, connect.NewRequest(&v1.ApplyBundleRequest{Namespace: "ns", Name: "app", Manifests: sampleManifests()}))
			require.NoError(t, err)
		} else {
			var app pipelines.Application
			require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: "ns", Name: "app"}, &app))
			_, err := server.RollbackRelease(ctx, connect.NewRequest(&v1.RollbackReleaseRequest{Namespace: "ns", Name: app.Status.ReleaseRef}))
			require.NoError(t, err)
		}
		var releases pipelines.ReleaseList
		require.NoError(t, c.List(ctx, &releases))
		require.Len(t, releases.Items, 1)
		ctx, queue := tracer.Start(context.Background(), "queue")
		next, end := observability.ReleaseProcessSpan(ctx, releases.Items[0].Annotations, "ns", releases.Items[0].Name)
		require.Equal(t, id, trace.SpanContextFromContext(next).TraceID().String())
		end(nil)
		finished := recorder.Ended()
		require.Equal(t, apiSpan.SpanContext().SpanID(), finished[len(finished)-1].Parent().SpanID())
		queue.End()
		apiSpan.End()
	}
}
