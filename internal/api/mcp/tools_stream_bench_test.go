package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	apiextfake "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset/fake"

	apiserver "github.com/benebsworth/paprika/internal/api"
	"github.com/benebsworth/paprika/internal/api/paprika/stream/v1/streamv1connect"
	"github.com/benebsworth/paprika/internal/stream"
)

func setupStreamMCPBench(b *testing.B, records int) (*Registry, func()) {
	b.Helper()
	eng := stream.NewEngine(&stream.Config{
		DisableMetrics: true,
		MaxRecords:     4096,
		FlightRecorder: stream.FlightRecorderConfig{Dir: b.TempDir()},
	})
	eng.SchemaCatalog().RegisterCluster("prod-eu", apiextfake.NewClientset(newTestCertificateCRD()))

	now := time.Now().UTC()
	for i := range records {
		if i%25 == 0 {
			eng.Ingest(&stream.Record{
				Timestamp: now.Add(time.Duration(i) * time.Millisecond),
				Signal:    stream.SignalK8sResource,
				Severity:  stream.SeverityError,
				Entity:    stream.EntityKey{Cluster: "prod-eu", Namespace: "edge", Kind: "Certificate", Name: "api-tls", APIVersion: "cert-manager.io/v1"},
				Summary:   "Certificate edge/api-tls not ready",
				Object: map[string]any{
					"metadata": map[string]any{"annotations": map[string]any{"owner": "secops"}},
					"status":   map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "False"}}},
				},
			})
			continue
		}
		eng.Ingest(&stream.Record{
			Timestamp: now.Add(time.Duration(i) * time.Millisecond),
			Signal:    stream.SignalMetric,
			Severity:  stream.SeverityInfo,
			Entity:    stream.EntityKey{Cluster: "prod-eu", Namespace: "commerce", Kind: "Service", Name: "cart-service"},
			Summary:   "http_rps steady",
		})
	}

	paprikaSrv := apiserver.NewPaprikaServer(nil, nil, apiserver.WithStreamEngine(eng))
	mux := http.NewServeMux()
	apiserver.StreamMuxRegistrar(paprikaSrv)(mux)
	streamClient := streamv1connect.NewStreamServiceClient(
		&http.Client{Transport: NewInProcessTransport(mux)},
		"http://mcp-in-process",
	)
	reg := NewRegistry()
	if err := RegisterStreamTools(reg, streamClient); err != nil {
		b.Fatalf("RegisterStreamTools: %v", err)
	}
	return reg, eng.Close
}

func BenchmarkMCP_GetTriggerSchema_FilteredVsFull(b *testing.B) {
	reg, cleanup := setupStreamMCPBench(b, 500)
	defer cleanup()
	tool, _ := reg.Lookup("get_recording_trigger_schema")
	ctx := context.Background()

	b.Run("directory_omit_fields", func(b *testing.B) {
		args := json.RawMessage(`{"omit_fields":true}`)
		_, _ = tool.Invoke(ctx, nil, args)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, err := tool.Invoke(ctx, nil, args); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("single_kind_Certificate", func(b *testing.B) {
		args := json.RawMessage(`{"kind":"Certificate"}`)
		_, _ = tool.Invoke(ctx, nil, args)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, err := tool.Invoke(ctx, nil, args); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("full_catalog", func(b *testing.B) {
		args := json.RawMessage(`{}`)
		_, _ = tool.Invoke(ctx, nil, args)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, err := tool.Invoke(ctx, nil, args); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkMCP_ValidateAndDryRunTrigger_1000Records(b *testing.B) {
	reg, cleanup := setupStreamMCPBench(b, 1000)
	defer cleanup()
	tool, _ := reg.Lookup("test_recording_trigger")
	ctx := context.Background()
	args := json.RawMessage(`{"expression":"kind == \"Certificate\" && has(status.conditions) && status.conditions.exists(c, c.type == \"Ready\" && c.status == \"False\")","limit":1000}`)
	_, _ = tool.Invoke(ctx, nil, args)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := tool.Invoke(ctx, nil, args); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMCP_QueryStream_CELFilter_1000Records(b *testing.B) {
	reg, cleanup := setupStreamMCPBench(b, 1000)
	defer cleanup()
	tool, _ := reg.Lookup("query_stream")
	ctx := context.Background()
	args := json.RawMessage(`{"cel_expression":"kind == \"Certificate\" && has(status.conditions) && status.conditions.exists(c, c.type == \"Ready\" && c.status == \"False\")","limit":20}`)
	_, _ = tool.Invoke(ctx, nil, args)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := tool.Invoke(ctx, nil, args); err != nil {
			b.Fatal(err)
		}
	}
}
