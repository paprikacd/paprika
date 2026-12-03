package observability

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCollectorEndpointAndServiceIdentity(t *testing.T) {
	t.Setenv("OTEL_SERVICE_NAME", "")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "https://collector.example/org")
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf")
	cfg := ServiceConfigFromEnv("paprika-agent")
	require.NoError(t, cfg.normalizeEndpoint())
	require.Equal(t, "http", cfg.Protocol)
	require.Equal(t, "collector.example", cfg.OTLPEndpoint)
	require.Equal(t, "/org", cfg.endpointURL.Path)
	require.False(t, cfg.Insecure)
	require.Equal(t, "paprika-agent", cfg.ServiceName)
	t.Setenv("OTEL_SERVICE_NAME", "custom")
	require.Equal(t, "custom", ServiceConfigFromEnv("paprika-agent").ServiceName)
	for _, endpoint := range []string{"https://user@collector.example", "https://collector.example?key=x", "ftp://collector.example"} {
		cfg.OTLPEndpoint = endpoint
		require.Error(t, cfg.normalizeEndpoint())
	}
}
