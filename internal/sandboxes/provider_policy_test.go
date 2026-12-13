package sandboxes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	sandboxv1alpha1 "github.com/benebsworth/paprika/api/sandboxes/v1alpha1"
)

func newAgent37ContractServer(secret string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "unauthorized Bearer "+secret, http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/sandboxes":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "a37-1", "region": "us-east", "state": "ready", "capabilities": []string{"egress:restricted"}})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/sandboxes/a37-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "a37-1", "region": "us-east", "state": "ready"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/sandboxes":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{{"id": "a37-1", "sandboxUid": "uid-1", "namespace": "team-a", "name": "sb-1"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/sandboxes/a37-1/exec":
			code := int32(0)
			_ = json.NewEncoder(w).Encode(map[string]any{"executionId": "exec-1", "state": "succeeded", "exitCode": code})
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/sandboxes/a37-1":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestAgent37ProviderVerificationAuthAndSecretRedaction(t *testing.T) {
	secret := "sk-super-secret-agent37-token-999"

	// Unverified API support blocks live dispatch.
	unverified := NewAgent37Provider(Agent37Config{Endpoint: "https://example.invalid", APIToken: secret, VerifiedAPISupport: false})
	if _, err := unverified.EnsureSandbox(context.Background(), &EnsureSandboxRequest{OperationKey: "op-1"}); !errors.Is(err, ErrAPISupportUnverified) {
		t.Fatalf("expected ErrAPISupportUnverified, got %v", err)
	}

	ts := newAgent37ContractServer(secret)
	defer ts.Close()

	p := NewAgent37Provider(Agent37Config{Endpoint: ts.URL, APIToken: secret, VerifiedAPISupport: true, HTTPClient: ts.Client()})
	info, err := p.EnsureSandbox(context.Background(), &EnsureSandboxRequest{
		OperationKey: "sb-uid-1", SandboxUID: "uid-1", Namespace: "team-a", Name: "sb-1",
		Spec: sandboxv1alpha1.SandboxSpec{Runtime: sandboxv1alpha1.SandboxRuntime{Image: "ghcr.io/paprikacd/sandbox-base:v1", CPU: intstr.FromString("1"), Memory: intstr.FromString("1Gi")}},
	})
	if err != nil || info.InstanceID != "a37-1" {
		t.Fatalf("ensure agent37 sandbox failed: err=%v info=%+v", err, info)
	}
	owned, err := p.ListOwnedSandboxes(context.Background(), "cp-1")
	if err != nil || len(owned) != 1 {
		t.Fatalf("list owned failed: err=%v owned=%+v", err, owned)
	}
	res, err := p.Exec(context.Background(), &ExecRequest{InstanceID: "a37-1", ExecutionID: "exec-1", Command: []string{"echo", "ok"}, Timeout: time.Minute})
	if err != nil || res.ExitCode == nil || *res.ExitCode != 0 {
		t.Fatalf("exec failed: err=%v res=%+v", err, res)
	}
	if err := p.DeleteSandbox(context.Background(), "a37-1", "sb-uid-1"); err != nil {
		t.Fatalf("delete failed: %v", err)
	}

	// Verify secret redaction when auth fails and provider echoes token.
	bad := NewAgent37Provider(Agent37Config{Endpoint: ts.URL, APIToken: "wrong-token", VerifiedAPISupport: true, HTTPClient: ts.Client()})
	_, authErr := bad.InspectSandbox(context.Background(), "a37-1")
	if authErr == nil || strings.Contains(authErr.Error(), secret) {
		t.Fatalf("expected redacted auth error, got %v", authErr)
	}
}

func TestAppProjectSandboxPolicyQuotasAndCrossTenantDenial(t *testing.T) {
	enforcer := NewPolicyEnforcer(ProjectSandboxPolicy{
		Project:                "team-a",
		AllowedNamespaces:      []string{"team-a-ns"},
		AllowedProviders:       []string{"fake-sandbox"},
		AllowedEgressPolicies:  []string{"restricted", "deny"},
		MaxConcurrentSandboxes: 2,
		MaxTotalCPU:            resource.MustParse("4"),
		MaxTotalMemory:         resource.MustParse("8Gi"),
		MaxBudgetMicros:        1_000_000,
		RequireDenyIngress:     true,
	})
	offer := NewFaultInjectingFakeProvider("fake-sandbox").Offer()
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

	validSB := &sandboxv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "sb-1", Namespace: "team-a-ns"},
		Spec: sandboxv1alpha1.SandboxSpec{
			ProjectRef: "team-a",
			Runtime:    sandboxv1alpha1.SandboxRuntime{Image: "alpine:3.20", CPU: intstr.FromString("1"), Memory: intstr.FromString("2Gi")},
			Network:    &sandboxv1alpha1.SandboxNetwork{EgressPolicy: "restricted"},
		},
	}
	if err := enforcer.AuthorizeSandbox(validSB, &offer, &TenantUsageSnapshot{ActiveSandboxes: 1}, now); err != nil {
		t.Fatalf("expected valid sandbox authorized, got %v", err)
	}

	// Cross-tenant namespace denial.
	crossNS := validSB.DeepCopy()
	crossNS.Namespace = "team-b-ns"
	if err := enforcer.AuthorizeSandbox(crossNS, &offer, nil, now); !errors.Is(err, ErrCrossTenantDenied) {
		t.Fatalf("expected ErrCrossTenantDenied, got %v", err)
	}

	// Quota exceeded denial.
	if err := enforcer.AuthorizeSandbox(validSB, &offer, &TenantUsageSnapshot{ActiveSandboxes: 2}, now); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded, got %v", err)
	}

	// Budget exceeded denial.
	if err := enforcer.AuthorizeSandbox(validSB, &offer, &TenantUsageSnapshot{AccruedMicros: 1_000_000}, now); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded, got %v", err)
	}

	// Unenforceable egress policy denial.
	weakOffer := offer
	weakOffer.EgressPolicies = []string{"deny"}
	if err := enforcer.AuthorizeSandbox(validSB, &weakOffer, nil, now); !errors.Is(err, ErrNetworkPolicyUnenforced) {
		t.Fatalf("expected ErrNetworkPolicyUnenforced, got %v", err)
	}

	// Cross-namespace credential secret read blocked.
	if err := ValidateCredentialRef("team-a-ns", "kube-system", "provider-creds"); !errors.Is(err, ErrCredentialCrossTenant) {
		t.Fatalf("expected ErrCredentialCrossTenant, got %v", err)
	}
}
