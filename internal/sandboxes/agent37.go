package sandboxes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/types"

	"github.com/benebsworth/paprika/internal/compute"
)

// Agent37Config configures the authenticated Agent37 provider adapter (#282).
type Agent37Config struct {
	Endpoint           string
	APIToken           string
	ControlPlaneID     string
	VerifiedAPISupport bool
	HTTPClient         *http.Client
	Offer              *compute.SandboxOffer
}

// Agent37Provider implements the Paprika sandbox Provider SPI for Agent37 with secret redaction
// and verified-API capability gating.
type Agent37Provider struct {
	cfg    Agent37Config
	client *http.Client
	offer  compute.SandboxOffer
}

// NewAgent37Provider constructs an Agent37 provider adapter.
func NewAgent37Provider(cfg Agent37Config) *Agent37Provider {
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	offer := defaultAgent37Offer()
	if cfg.Offer != nil {
		offer = *cfg.Offer
	}
	return &Agent37Provider{cfg: cfg, client: hc, offer: offer}
}

func defaultAgent37Offer() compute.SandboxOffer {
	return compute.SandboxOffer{
		Adapter:        "agent37",
		Images:         []string{"ghcr.io/paprikacd/sandbox-base:v1", "ghcr.io/example/agent-runtime:latest"},
		EgressPolicies: []string{"restricted", "deny"},
		MaxCPU:         resource.MustParse("8"),
		MaxMemory:      resource.MustParse("16Gi"),
		IdleExpiry:     true,
		GuestAgent:     true,
	}
}

// Name returns the canonical adapter identifier.
func (a *Agent37Provider) Name() string { return "agent37" }

// Offer returns Agent37's verified capability offer.
func (a *Agent37Provider) Offer() compute.SandboxOffer { return a.offer }

// EnsureSandbox idempotently provisions an Agent37 sandbox keyed by OperationKey.
func (a *Agent37Provider) EnsureSandbox(ctx context.Context, req *EnsureSandboxRequest) (InstanceInfo, error) {
	if err := a.requireVerifiedSupport(); err != nil {
		return InstanceInfo{}, err
	}
	payload := map[string]any{
		"operationKey": req.OperationKey,
		"sandboxUid":   string(req.SandboxUID),
		"namespace":    req.Namespace,
		"name":         req.Name,
		"project":      req.Project,
		"image":        req.Spec.Runtime.Image,
		"cpu":          req.Spec.Runtime.CPU.String(),
		"memory":       req.Spec.Runtime.Memory.String(),
		"tags":         req.OwnerTags,
	}
	var resp agent37InstancePayload
	if err := a.doJSON(ctx, http.MethodPost, "/v1/sandboxes", req.OperationKey, payload, &resp); err != nil {
		return InstanceInfo{}, err
	}
	return resp.toInstanceInfo(), nil
}

// InspectSandbox retrieves current non-secret instance status and usage metrics.
func (a *Agent37Provider) InspectSandbox(ctx context.Context, instanceID string) (InstanceInfo, error) {
	if err := a.requireVerifiedSupport(); err != nil {
		return InstanceInfo{}, err
	}
	var resp agent37InstancePayload
	if err := a.doJSON(ctx, http.MethodGet, "/v1/sandboxes/"+url.PathEscape(instanceID), "", nil, &resp); err != nil {
		return InstanceInfo{}, err
	}
	return resp.toInstanceInfo(), nil
}

// DeleteSandbox deletes an Agent37 sandbox idempotently; HTTP 404 is treated as confirmed absence.
func (a *Agent37Provider) DeleteSandbox(ctx context.Context, instanceID, operationKey string) error {
	if err := a.requireVerifiedSupport(); err != nil {
		return err
	}
	err := a.doJSON(ctx, http.MethodDelete, "/v1/sandboxes/"+url.PathEscape(instanceID), operationKey, nil, nil)
	if err != nil && !isNotFoundErr(err) {
		return err
	}
	return nil
}

// ListOwnedSandboxes enumerates provider instances tagged with this control plane's owner ID.
func (a *Agent37Provider) ListOwnedSandboxes(ctx context.Context, controlPlaneID string) ([]OwnedInstance, error) {
	if err := a.requireVerifiedSupport(); err != nil {
		return nil, err
	}
	owner := controlPlaneID
	if owner == "" {
		owner = a.cfg.ControlPlaneID
	}
	var resp struct {
		Items []struct {
			ID         string    `json:"id"`
			SandboxUID string    `json:"sandboxUid"`
			Namespace  string    `json:"namespace"`
			Name       string    `json:"name"`
			CreatedAt  time.Time `json:"createdAt"`
		} `json:"items"`
	}
	path := "/v1/sandboxes?owner=" + url.QueryEscape(owner)
	if err := a.doJSON(ctx, http.MethodGet, path, "", nil, &resp); err != nil {
		return nil, err
	}
	out := make([]OwnedInstance, 0, len(resp.Items))
	for i := range resp.Items {
		item := &resp.Items[i]
		out = append(out, OwnedInstance{
			Adapter:    a.Name(),
			InstanceID: item.ID,
			SandboxUID: types.UID(item.SandboxUID),
			Namespace:  item.Namespace,
			Name:       item.Name,
			CreatedAt:  item.CreatedAt,
		})
	}
	return out, nil
}

// Exec runs a fenced argv vector inside the Agent37 sandbox.
func (a *Agent37Provider) Exec(ctx context.Context, req *ExecRequest) (ExecResult, error) {
	if err := a.requireVerifiedSupport(); err != nil {
		return ExecResult{}, err
	}
	payload := map[string]any{
		"executionId":   req.ExecutionID,
		"leaseEpoch":    req.LeaseEpoch,
		"attempt":       req.Attempt,
		"command":       req.Command,
		"timeoutSec":    int(req.Timeout.Seconds()),
		"artifactPaths": req.ArtifactPaths,
	}
	var resp agent37ExecPayload
	path := fmt.Sprintf("/v1/sandboxes/%s/exec", url.PathEscape(req.InstanceID))
	if err := a.doJSON(ctx, http.MethodPost, path, req.ExecutionID, payload, &resp); err != nil {
		return ExecResult{}, err
	}
	return resp.toExecResult(), nil
}

// InspectExec queries an in-flight or previously dispatched execution by ExecutionID.
func (a *Agent37Provider) InspectExec(ctx context.Context, instanceID, executionID string) (ExecResult, error) {
	if err := a.requireVerifiedSupport(); err != nil {
		return ExecResult{}, err
	}
	var resp agent37ExecPayload
	path := fmt.Sprintf("/v1/sandboxes/%s/exec/%s", url.PathEscape(instanceID), url.PathEscape(executionID))
	if err := a.doJSON(ctx, http.MethodGet, path, "", nil, &resp); err != nil {
		return ExecResult{}, err
	}
	return resp.toExecResult(), nil
}

func (a *Agent37Provider) requireVerifiedSupport() error {
	if !a.cfg.VerifiedAPISupport {
		return ErrAPISupportUnverified
	}
	if strings.TrimSpace(a.cfg.Endpoint) == "" {
		return fmt.Errorf("%w: agent37 endpoint not configured", ErrProviderUnavailable)
	}
	return nil
}

func (a *Agent37Provider) buildJSONRequest(ctx context.Context, method, path, idempotencyKey string, body any) (*http.Request, error) {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("marshal agent37 request: %w", err)
		}
		bodyReader = bytes.NewReader(raw)
	}
	fullURL := strings.TrimRight(a.cfg.Endpoint, "/") + path
	httpReq, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("build agent37 request: %w", err)
	}
	httpReq.Header.Set("Accept", "application/json")
	if body != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	if a.cfg.APIToken != "" {
		httpReq.Header.Set("Authorization", "Bearer "+a.cfg.APIToken)
	}
	if idempotencyKey != "" {
		httpReq.Header.Set("Idempotency-Key", idempotencyKey)
	}
	return httpReq, nil
}

func (a *Agent37Provider) doJSON(ctx context.Context, method, path, idempotencyKey string, body, out any) error {
	httpReq, err := a.buildJSONRequest(ctx, method, path, idempotencyKey, body)
	if err != nil {
		return err
	}
	resp, err := a.client.Do(httpReq)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrOutcomeUncertain, RedactSecrets(err.Error(), a.cfg.APIToken))
	}
	respBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	closeErr := resp.Body.Close()
	if readErr != nil {
		return fmt.Errorf("%w: read response: %s", ErrOutcomeUncertain, RedactSecrets(readErr.Error(), a.cfg.APIToken))
	}
	if closeErr != nil {
		return fmt.Errorf("%w: close response: %s", ErrOutcomeUncertain, RedactSecrets(closeErr.Error(), a.cfg.APIToken))
	}
	if resp.StatusCode == http.StatusNotFound {
		return ErrInstanceNotFound
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("%w: agent37 HTTP %d: %s", ErrProviderUnavailable, resp.StatusCode, RedactSecrets(string(respBytes), a.cfg.APIToken))
	}
	if out != nil && len(respBytes) > 0 {
		if err := json.Unmarshal(respBytes, out); err != nil {
			return fmt.Errorf("decode agent37 response: %w", err)
		}
	}
	return nil
}

func isNotFoundErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), ErrInstanceNotFound.Error())
}

type agent37InstancePayload struct {
	ID              string    `json:"id"`
	Region          string    `json:"region"`
	State           string    `json:"state"`
	Capabilities    []string  `json:"capabilities"`
	LastHeartbeat   time.Time `json:"lastHeartbeat"`
	CPUMillicores   *int64    `json:"cpuMillicores,omitempty"`
	MemoryBytes     *int64    `json:"memoryBytes,omitempty"`
	AccruedMicros   *int64    `json:"accruedMicros,omitempty"`
	Currency        string    `json:"currency,omitempty"`
	GuestAgentReady bool      `json:"guestAgentReady"`
}

func (p *agent37InstancePayload) toInstanceInfo() InstanceInfo {
	return InstanceInfo{
		Adapter:         "agent37",
		InstanceID:      p.ID,
		Region:          p.Region,
		State:           p.State,
		Capabilities:    p.Capabilities,
		LastHeartbeat:   p.LastHeartbeat,
		CPUMillicores:   p.CPUMillicores,
		MemoryBytes:     p.MemoryBytes,
		AccruedMicros:   p.AccruedMicros,
		Currency:        p.Currency,
		GuestAgentReady: p.GuestAgentReady,
	}
}

type agent37ExecPayload struct {
	ExecutionID   string    `json:"executionId"`
	State         string    `json:"state"`
	ExitCode      *int32    `json:"exitCode,omitempty"`
	StartedAt     time.Time `json:"startedAt"`
	FinishedAt    time.Time `json:"finishedAt"`
	LogExcerpt    string    `json:"logExcerpt"`
	ExportedPaths []string  `json:"exportedPaths"`
}

func (p *agent37ExecPayload) toExecResult() ExecResult {
	return ExecResult{
		ExecutionID:   p.ExecutionID,
		State:         p.State,
		ExitCode:      p.ExitCode,
		StartedAt:     p.StartedAt,
		FinishedAt:    p.FinishedAt,
		LogExcerpt:    p.LogExcerpt,
		ExportedPaths: p.ExportedPaths,
	}
}
