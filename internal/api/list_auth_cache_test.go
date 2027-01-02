package apiserver

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	rolloutsv1alpha1 "github.com/benebsworth/paprika/api/rollouts/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	paprikav1 "github.com/benebsworth/paprika/internal/api/paprika/v1"
	"github.com/benebsworth/paprika/internal/audit"
	"github.com/benebsworth/paprika/internal/engine"
)

type countingProjectAuthorizer struct {
	calls        atomic.Int32
	allowedProjs map[string]bool
}

func (c *countingProjectAuthorizer) Authorize(
	_ context.Context,
	_ *auth.Principal,
	_ auth.Action,
	_ auth.Resource,
	namespace, project string,
) error {
	c.calls.Add(1)
	if c.allowedProjs[namespace+"/"+project] {
		return nil
	}
	return auth.ErrUnauthorized
}

func (c *countingProjectAuthorizer) AuthorizedProjects(
	_ context.Context,
	_ *auth.Principal,
	_ auth.Action,
	_ auth.Resource,
	candidates []auth.ProjectRef,
) ([]auth.ProjectRef, error) {
	out := make([]auth.ProjectRef, 0, len(candidates))
	for _, cand := range candidates {
		if c.allowedProjs[cand.Namespace+"/"+cand.Name] {
			out = append(out, cand)
		}
	}
	return out, nil
}

func TestListReadAuthCacheDeduplicatesWithinRequestAndIsolatesProjects(t *testing.T) {
	authz := &countingProjectAuthorizer{
		allowedProjs: map[string]bool{
			"ns-a/proj-1": true,
			"ns-a/proj-2": false,
		},
	}
	srv := NewPaprikaServer(nil, nil, WithAuthorizer(authz))
	ctx := auth.WithPrincipal(context.Background(), &auth.Principal{Subject: "alice"})

	cache := srv.newListReadAuthCache(auth.ResourceRollouts)
	for i := range 20 {
		allowedObj := &rolloutsv1alpha1.Rollout{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "ns-a",
				Name:      "ok",
				Labels: map[string]string{
					projectLabelKey:                "proj-1",
					engine.ApplicationNameLabelKey: "app-a",
				},
			},
		}
		deniedObj := &rolloutsv1alpha1.Rollout{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "ns-a",
				Name:      "no",
				Labels: map[string]string{
					projectLabelKey:                "proj-2",
					engine.ApplicationNameLabelKey: "app-b",
				},
			},
		}
		require.True(t, cache.allowsLabeled(ctx, allowedObj), "iter %d", i)
		require.False(t, cache.allowsLabeled(ctx, deniedObj), "iter %d", i)
	}
	// 40 item checks across 2 projects should invoke Authorize exactly twice.
	require.Equal(t, int32(2), authz.calls.Load())
}

type noopResponseWriter struct {
	header http.Header
}

func (n *noopResponseWriter) Header() http.Header         { return n.header }
func (n *noopResponseWriter) Write(p []byte) (int, error) { return len(p), nil }
func (n *noopResponseWriter) WriteHeader(int)             {}

func TestAuditInterceptorAndMetricsMiddlewareZeroAllocHotPath(t *testing.T) {
	interceptor := NewAuditInterceptor(audit.NoopAuditor{}, nil)
	next := interceptor(func(_ context.Context, _ connect.AnyRequest) (connect.AnyResponse, error) {
		return nil, nil
	})
	req := connect.NewRequest(&paprikav1.GetSystemStatusRequest{})
	ctx := context.Background()
	_, _ = next(ctx, req) // warm cache

	auditAllocs := testing.AllocsPerRun(50, func() {
		_, _ = next(ctx, req)
	})
	require.Equal(t, 0.0, auditAllocs, "AuditInterceptor read fast path should allocate 0 objects")

	handler := MetricsMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "/paprika.v1.PaprikaService/QueryApplications", http.NoBody)
	require.NoError(t, err)
	rw := &noopResponseWriter{header: make(http.Header)}
	handler.ServeHTTP(rw, httpReq) // warm handle cache & pool

	metricsAllocs := testing.AllocsPerRun(50, func() {
		handler.ServeHTTP(rw, httpReq)
	})
	require.Equal(t, 0.0, metricsAllocs, "MetricsMiddleware hot path should allocate 0 objects")
}
