package main

import (
	"context"
	"encoding/json"
	"os"
	"sync"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdk "go.opentelemetry.io/otel/sdk/trace"
)

// The browser reads only completed spans. Synchronous export here is confined
// to the disposable acceptance lab. Only the numeric HTTP response code is copied.
type captureExporter struct {
	mu   sync.Mutex
	file *os.File
}

func (e *captureExporter) ExportSpans(_ context.Context, spans []sdk.ReadOnlySpan) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	enc := json.NewEncoder(e.file)
	for _, s := range spans {
		status := "ok"
		if s.Status().Code == codes.Error {
			status = "error"
		}
		row := map[string]any{
			"traceId": s.SpanContext().TraceID().String(), "spanId": s.SpanContext().SpanID().String(),
			"parentSpanId": s.Parent().SpanID().String(), "operation": s.Name(), "service": s.InstrumentationScope().Name,
			"startTime":  float64(s.StartTime().UnixNano()) / 1e6,
			"durationMs": float64(s.EndTime().Sub(s.StartTime()).Nanoseconds()) / 1e6, "status": status,
		}
		for _, a := range s.Attributes() {
			if a.Key == "http.response.status_code" && a.Value.Type() == attribute.INT64 {
				row["httpStatus"] = a.Value.AsInt64()
			}
		}
		if err := enc.Encode(row); err != nil {
			return err
		}
	}
	return nil
}
func (e *captureExporter) Shutdown(context.Context) error { return e.file.Close() }
func startTraceCapture(path string) (*sdk.TracerProvider, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	tp := sdk.NewTracerProvider(sdk.WithSampler(sdk.ParentBased(sdk.NeverSample())), sdk.WithSyncer(&captureExporter{file: f}))
	otel.SetTracerProvider(tp)
	return tp, nil
}
