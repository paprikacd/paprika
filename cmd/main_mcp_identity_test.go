package main

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/benebsworth/paprika/internal/api/auth"
)

func identitySecretClient(t *testing.T, update func(context.Context, client.WithWatch, client.Object, ...client.UpdateOption) error) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: "paprika", Name: "identities"},
		Data:       map[string][]byte{"resource": []byte("https://paprika.example/mcp-identities")},
	}).WithInterceptorFuncs(interceptor.Funcs{Update: update}).Build()
}

func TestSharedMCPIdentityStoreRequiresCompleteConfigurationAndExactResource(t *testing.T) {
	objects := identitySecretClient(t, nil)
	secret := []byte("test-signing-secret")
	cfg := &cliConfig{MCPPublicURL: "https://paprika.example/", MCPSignInMaxAge: time.Hour}

	store, err := newSharedMCPIdentityStore(t.Context(), cfg, objects, secret)
	require.NoError(t, err)
	assert.Nil(t, store, "unconfigured, each surface keeps its own")

	cfg.MCPIdentitySecret = "identities"
	_, err = newSharedMCPIdentityStore(t.Context(), cfg, objects, secret)
	require.Error(t, err)
	cfg.MCPIdentityNamespace = "paprika"
	store, err = newSharedMCPIdentityStore(t.Context(), cfg, objects, secret)
	require.NoError(t, err)
	require.NotNil(t, store)

	cfg.MCPPublicURL = "https://other.example"
	_, err = newSharedMCPIdentityStore(t.Context(), cfg, objects, secret)
	require.Error(t, err)
}

// Someone signing in must not be held up, or turned away, because the identity
// store is having a bad time.
func TestRecordSignInsNeverFailsASignIn(t *testing.T) {
	assert.Nil(t, recordSignIns(nil))

	attempts, down, recordDeadline := 0, false, false
	objects := identitySecretClient(t, func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
		if !down {
			return c.Update(ctx, obj, opts...)
		}
		attempts++
		_, recordDeadline = ctx.Deadline()
		return assert.AnError
	})
	cfg := &cliConfig{
		MCPPublicURL: "https://paprika.example", MCPSignInMaxAge: time.Hour,
		MCPIdentitySecret: "identities", MCPIdentityNamespace: "paprika",
	}
	store, err := newSharedMCPIdentityStore(t.Context(), cfg, objects, []byte("test-signing-secret"))
	require.NoError(t, err)
	down = true

	ctx, cancel := context.WithCancel(t.Context())
	cancel() // the browser has gone; what it told us still counts
	recordSignIns(store)(ctx, &auth.Principal{Subject: "alice", Groups: []string{"readers"}})
	assert.Positive(t, attempts)
	assert.True(t, recordDeadline)
}
