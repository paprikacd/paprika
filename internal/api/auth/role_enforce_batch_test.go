package auth

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
)

type countingReader struct {
	client.Reader
	gets atomic.Int32
}

func (r *countingReader) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	r.gets.Add(1)
	return r.Reader.Get(ctx, key, obj, opts...)
}

func TestEnforcingAuthorizerApplicationScopesSingleFetchParity(t *testing.T) {
	t.Parallel()

	project := &corev1alpha1.AppProject{
		ObjectMeta: metav1.ObjectMeta{Namespace: "prod", Name: "payments"},
		Spec: corev1alpha1.AppProjectSpec{
			Roles: []corev1alpha1.AppProjectRole{
				{
					Name:         "viewer-all",
					Subjects:     []string{"alice"},
					Role:         "viewer",
					Applications: nil,
				},
				{
					Name:         "deployer-checkout",
					Subjects:     []string{"alice"},
					Role:         "deployer",
					Applications: []string{"checkout-*"},
				},
			},
		},
	}

	base := fake.NewClientBuilder().WithObjects(project).Build()
	counting := &countingReader{Reader: base}
	authz := &enforcingAuthorizer{
		model: newRoleModel(nil, nil, NewProjectAuthorizer(counting)),
	}

	perms := []Permission{
		PermissionApplicationsView,
		PermissionApplicationsSync,
		PermissionReleasesRollback,
		PermissionGatesApprove,
		PermissionRolloutsControl,
		PermissionApplicationsPatch,
		PermissionApplicationsEdit,
	}
	principal := &Principal{Subject: "alice"}
	ref := ProjectRef{Namespace: "prod", Name: "payments"}

	got, err := authz.ApplicationScopes(context.Background(), principal, ref, perms)
	require.NoError(t, err)
	require.Len(t, got, len(perms))
	// All 7 permissions must be evaluated from a single AppProject Get.
	require.Equal(t, int32(1), counting.gets.Load())

	// Verify exact 1:1 parity against per-permission ApplicationScope.
	for i, perm := range perms {
		want, singleErr := authz.ApplicationScope(context.Background(), principal, perm, ref)
		require.NoError(t, singleErr)
		require.Equal(t, want, got[i], "mismatch for permission %s", perm)
	}
}
