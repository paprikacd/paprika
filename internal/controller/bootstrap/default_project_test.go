package bootstrap_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	corev1alpha1 "github.com/benebsworth/paprika/api/core/v1alpha1"
	"github.com/benebsworth/paprika/internal/api/auth"
	"github.com/benebsworth/paprika/internal/controller/bootstrap"
)

// Everyone can use the default project until roles are enforced. From then on
// they can look, whether it was made with a role or before there were any.
func TestDefaultProjectForEveryone(t *testing.T) {
	t.Parallel()
	scheme := runtime.NewScheme()
	require.NoError(t, corev1alpha1.AddToScheme(scheme))
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	require.NoError(t, bootstrap.EnsureDefaultAppProject(t.Context(), c, "new"))
	var made corev1alpha1.AppProject
	require.NoError(t, c.Get(t.Context(), client.ObjectKey{Namespace: "new", Name: "default"}, &made))
	require.Equal(t, "viewer", made.Spec.Roles[0].Role)

	before := made.DeepCopy()
	before.Namespace, before.ResourceVersion, before.Spec.Roles[0].Role = "before", "", ""
	require.NoError(t, c.Create(t.Context(), before))
	require.NoError(t, bootstrap.EnsureDefaultAppProject(t.Context(), c, "before"))
	var kept corev1alpha1.AppProject
	require.NoError(t, c.Get(t.Context(), client.ObjectKeyFromObject(before), &kept))
	require.Equal(t, before.Spec, kept.Spec, "one that exists is left alone")

	rules := []auth.RBACRule{{Subjects: []string{"*"}, Actions: []string{"*"}, Resources: []string{"*"}, Namespaces: []string{"*"}}}
	for mode, changes := range map[auth.Mode]bool{auth.ModeLegacy: true, auth.ModeReport: true, auth.ModeEnforce: false} {
		authorizer, err := auth.BuildAuthorizer(auth.Config{RBACRules: rules, Roles: &auth.RoleConfig{Mode: mode, Owners: []string{"owner"}}}, c)
		require.NoError(t, err)
		for _, namespace := range []string{"new", "before"} {
			can := func(subject string, action auth.Action) bool {
				return authorizer.Authorize(t.Context(), &auth.Principal{Subject: subject}, action, auth.ResourceApplications, namespace, "default") == nil
			}
			require.True(t, can("someone", auth.ActionRead), "%s in %s", mode, namespace)
			require.Equal(t, changes, can("someone", auth.ActionWrite), "%s in %s", mode, namespace)
			require.True(t, can("owner", auth.ActionWrite), "%s in %s", mode, namespace)
		}
	}
}
