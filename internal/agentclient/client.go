package agentclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"connectrpc.com/connect"

	agentserver "github.com/benebsworth/paprika/internal/agent/server"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/api/paprika/v1/v1connect"
	"github.com/benebsworth/paprika/internal/httpx"
)

// ControllerClient calls a remote agent from the controller manager.
type ControllerClient struct {
	baseURL string
	client  *http.Client
}

const (
	maxAgentErrorBodyBytes    = 64 << 10
	maxAgentResponseBodyBytes = 4 << 20
)

// NewControllerClient creates a client for the agent at baseURL.
// If client is nil, a pooled h2c-capable transport is used (cleartext
// in-cluster agents speak prior-knowledge HTTP/2 via the agent listener's
// h2c wrapper).
func NewControllerClient(baseURL string, client *http.Client) *ControllerClient {
	if client == nil {
		client = &http.Client{
			Transport: httpx.ConnectTransport(baseURL),
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &ControllerClient{
		baseURL: baseURL,
		client:  client,
	}
}

// Health checks the agent health endpoint.
func (c *ControllerClient) Health(ctx context.Context) error {
	cli := v1connect.NewPaprikaServiceClient(c.client, c.baseURL)
	_, err := cli.ListPipelines(ctx, connect.NewRequest(&paprikav1.ListPipelinesRequest{}))
	if err != nil && connect.CodeOf(err) != connect.CodeUnimplemented {
		return fmt.Errorf("agent health check failed: %w", err)
	}
	return nil
}

// Apply sends manifests to the agent for server-side application.
func (c *ControllerClient) Apply(ctx context.Context, req *agentserver.ApplyRequest) (reply *agentserver.ApplyResponse, callErr error) {
	ctx, span := otel.Tracer("paprika.agentclient").Start(ctx, "sandbox.provider.apply", trace.WithSpanKind(trace.SpanKindClient))
	defer func() {
		if callErr != nil || (reply != nil && len(reply.Errors) > 0) {
			span.SetStatus(codes.Error, "")
		}
		span.End()
	}()
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal apply request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/apply", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build apply request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(httpReq.Header))
	resp, err := c.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("apply request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }() //nolint:errcheck // best-effort body close

	span.SetAttributes(attribute.Int("http.response.status_code", resp.StatusCode))
	if resp.StatusCode != http.StatusOK {
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxAgentErrorBodyBytes))
		if err != nil {
			return nil, fmt.Errorf("apply returned status %d: %w", resp.StatusCode, err)
		}
		return nil, fmt.Errorf("apply returned status %d: %s", resp.StatusCode, string(data))
	}

	var applyResp agentserver.ApplyResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAgentResponseBodyBytes)).Decode(&applyResp); err != nil {
		return nil, fmt.Errorf("decode apply response: %w", err)
	}
	return &applyResp, nil
}

// Enabled returns true if the client has a non-empty base URL.
func (c *ControllerClient) Enabled() bool { return c != nil && c.baseURL != "" }
